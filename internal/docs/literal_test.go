package docs_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/keelwright-hq/synapse/internal/docs"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func TestLiteralTokens(t *testing.T) {
	got := docs.LiteralTokens("Call `POST /api/v1/run`, see https://h.io/api/x?y=1 or \"orders.created\".")
	want := []string{"Call", "POST", "/api/v1/run", "see", "https://h.io/api/x?y=1", "/api/x?y=1", "/api/x", "or", "orders.created"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens = %q, want %q", got, want)
	}
	if got := docs.LiteralTokens("GET /api/widgets/{id}"); got[1] != "/api/widgets/{id}" {
		t.Fatalf("path parameter braces trimmed: %q", got)
	}
}

func TestLinkableLiteral(t *testing.T) {
	for v, want := range map[string]bool{
		"/api/v1/run":    true,
		"orders.created": true,
		"assistant-svc":  true,
		"enabled":        false, // plain word
		"/api":           false, // too short
		"a b/c.d":        false, // whitespace
	} {
		if got := docs.LinkableLiteral(v); got != want {
			t.Errorf("LinkableLiteral(%q) = %v, want %v", v, got, want)
		}
	}
}

// TestDocsByConstantValueAndPath covers the v0.6.0 retest (S8): Markdown that
// quotes a constant's value or a route path, but never names the constant.
func TestDocsByConstantValueAndPath(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docs/assistant.md", "# Assistant\n\nRequests go to `POST /api/v1/ai/assistant-service/run`.\n")
	write("docs/events.md", "# Events\n\nNot this: /api/v1/ai/assistant-service/run/v2 or orders.created.v2.\nPublishes \"orders.created\".\n")
	write("docs/items.md", "# Items\n\nThe client reads `ITEM_PATH` for item lookups.\n")
	write("docs/widgets.md", "# Widgets\n\nGET https://example.com/api/v1/widgets/{id}?full=true\nLegacy: /api/v0/legacy-export.\nAll enabled.\n")

	store := memory.New()
	for _, rel := range []string{"docs/assistant.md", "docs/events.md", "docs/items.md", "docs/widgets.md"} {
		res, err := docs.ParseFile(filepath.Join(root, rel), rel)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range res.Nodes {
			if err := store.PutNode(n); err != nil {
				t.Fatal(err)
			}
		}
		for _, e := range res.Edges {
			if err := store.PutEdge(e); err != nil {
				t.Fatal(err)
			}
		}
	}
	consts := map[string]string{
		"ASSISTANT_ENDPOINT": "/api/v1/ai/assistant-service/run",
		"ORDERS_TOPIC":       "orders.created",
		"LABEL":              "enabled",
		"ITEM_PATH":          "/api/v2/items/<int:item_id>",
	}
	for name, v := range consts {
		_ = store.PutNode(graph.Node{ID: graph.NodeID("const:src/client.ts#" + name), Kind: parse.KindConstant, Name: name, Path: "src/client.ts",
			Props: map[string]string{parse.PropConstValue: v}})
	}
	_ = store.PutNode(graph.Node{ID: "op:src/server.py#GET /api/v1/widgets/{}", Kind: parse.KindOperation, Name: "GET /api/v1/widgets/<int:widget_id>", Path: "src/server.py",
		Props: map[string]string{"method": "GET", "path": "/api/v1/widgets/<int:widget_id>"}})

	if _, err := docs.Link(docs.LinkOptions{Root: root, Store: store, Repo: "demo"}); err != nil {
		t.Fatal(err)
	}

	type want struct {
		path, source string
		line         int
	}
	cases := []struct {
		seed string
		want []want
	}{
		{"ASSISTANT_ENDPOINT", []want{{"docs/assistant.md", "edge", 3}}},
		{"/api/v1/ai/assistant-service/run", []want{{"docs/assistant.md", "edge", 3}}},
		{"POST /api/v1/ai/assistant-service/run", []want{{"docs/assistant.md", "edge", 3}}},
		{"ORDERS_TOPIC", []want{{"docs/events.md", "edge", 4}}},
		{"orders.created", []want{{"docs/events.md", "edge", 4}}},
		// Route written with another parameter style, inside a full URL.
		{"/api/v1/widgets/:id", []want{{"docs/widgets.md", "edge", 3}}},
		// A constant written with another parameter style, documented by name.
		{"/api/v2/items/{id}", []want{{"docs/items.md", "edge", 3}}},
		// No route or constant holds it: Markdown text only.
		{"/api/v0/legacy-export", []want{{"docs/widgets.md", "text", 4}}},
	}
	for _, c := range cases {
		hits, err := rank.DocsForSymbolWithRoots(store, c.seed, root, nil, 10)
		if err != nil {
			t.Errorf("%s: %v", c.seed, err)
			continue
		}
		var got []want
		for _, h := range hits {
			got = append(got, want{h.Path, h.Source, h.Line})
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: hits = %+v, want %+v", c.seed, got, c.want)
		}
	}
	// A plain-word value ("enabled") is too common to link by value.
	for _, seed := range []string{"LABEL", "/api/nothing/here"} {
		if _, err := rank.DocsForSymbolWithRoots(store, seed, root, nil, 10); !errors.Is(err, graph.ErrNotFound) {
			t.Errorf("%s: err = %v, want not found", seed, err)
		}
	}
}

// TestDocsValueSeedKeepsAmbiguityAndStoreErrors: a dotted or dashed name
// looks like a value, but an ambiguous match must still list its candidates,
// and a store failure must not read as "no docs".
func TestDocsValueSeedKeepsAmbiguityAndStoreErrors(t *testing.T) {
	store := memory.New()
	for _, p := range []string{"a.go", "b.go"} {
		_ = store.PutNode(graph.Node{ID: graph.NodeID("func:" + p + "#Foo.Bar"), Kind: parse.KindFunction, Name: "Foo.Bar", Path: p})
	}
	var amb *rank.AmbiguousError
	if _, err := rank.DocsForSymbolWithRoots(store, "Foo.Bar", t.TempDir(), nil, 10); !errors.As(err, &amb) {
		t.Fatalf("Foo.Bar: err = %v, want ambiguous candidates", err)
	}

	_ = store.PutNode(graph.Node{ID: "const:c.ts#TOPIC", Kind: parse.KindConstant, Name: "TOPIC", Path: "c.ts",
		Props: map[string]string{parse.PropConstValue: "orders.created"}})
	failing := inEdgesFails{Store: store}
	for _, seed := range []string{"TOPIC", "orders.created"} {
		_, err := rank.DocsForSymbolWithRoots(failing, seed, t.TempDir(), nil, 10)
		if !errors.Is(err, errStoreDown) {
			t.Errorf("%s: err = %v, want the store error", seed, err)
		}
	}
}

var errStoreDown = errors.New("store down")

type inEdgesFails struct{ graph.Store }

func (inEdgesFails) InEdges(graph.NodeID, graph.EdgeType) ([]graph.Edge, error) {
	return nil, errStoreDown
}
