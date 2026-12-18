package index_test

import (
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// v0.5.2 feedback item 4: string constants (a Python topic, a Go edge kind)
// were not nodes, so neither their name nor their value could be looked up.
func TestIndexerStringConstants(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "fixtures", "constants")
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}

	consts := map[string]string{}
	_ = store.ForEachNode(func(n graph.Node) bool {
		if n.Kind == parse.KindConstant {
			consts[string(n.ID)] = n.Props[parse.PropConstValue]
		}
		return true
	})
	want := map[string]string{
		"const:pyapp/topics.py#ORDERS_TOPIC":        "orders.created",
		"const:web/src/events.ts#ORDER_EVENT":       "order/created",
		"const:web/src/events.ts#apiBase":           "/api",
		"const:goapp/topics/topics.go#OrderCreated": "orders.created.v2",
		"const:goapp/topics/topics.go#Paid":         "billing.paid",
		"const:goapp/topics/topics.go#internal":     "internal.only",
	}
	for id, v := range want {
		if consts[id] != v {
			t.Errorf("constant %s = %q, want %q", id, consts[id], v)
		}
	}
	// Not string literals, not module level, or interpolated: no node.
	for _, id := range []string{
		"const:pyapp/topics.py#RETRY_LIMIT", "const:pyapp/topics.py#greeting",
		"const:pyapp/topics.py#INNER", "const:web/src/events.ts#dynamic",
		"const:goapp/topics/topics.go#Count", "const:web/src/events.ts#BLOCKED",
	} {
		if _, ok := consts[id]; ok {
			t.Errorf("unexpected constant %s", id)
		}
	}

	affected := func(q string) string {
		t.Helper()
		seed, err := rank.ResolveSeed(store, q)
		if err != nil {
			t.Fatalf("ResolveSeed(%s): %v", q, err)
		}
		aff, err := rank.Affected(store, seed, 1, 0)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range aff.Files {
			out = append(out, f.Path)
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	for q, want := range map[string]string{
		"ORDERS_TOPIC":      "pyapp/publisher.py",
		"ORDER_EVENT":       "web/src/send.ts",
		"OrderCreated":      "goapp/worker/worker.go",
		"Paid":              "goapp/worker/worker.go", // package-level var initializer
		`"order/created"`:   "web/src/send.ts",        // by value, quoted
		"orders.created.v2": "goapp/worker/worker.go",
	} {
		if got := affected(q); got != want {
			t.Errorf("affected %s = %q, want %q", q, got, want)
		}
	}
	// An unexported constant is used in its own package only. A parameter
	// or struct key with its name is not a use; a map key is.
	if got := affected("internal"); got != "goapp/topics/shadow.go,goapp/topics/topics.go" {
		t.Errorf("affected internal = %q", got)
	}
	refs, err := store.InEdges("const:goapp/topics/topics.go#internal", parse.EdgeReferences)
	if err != nil {
		t.Fatal(err)
	}
	var from []string
	for _, e := range refs {
		from = append(from, string(e.From))
	}
	sort.Strings(from)
	if got := strings.Join(from, ","); got != "func:goapp/topics/shadow.go#MapKey,func:goapp/topics/topics.go#Internal" {
		t.Errorf("references to internal from %s", got)
	}
	// A bare literal in a call (unrelated.py) is not a constant; the value
	// resolves to the Go constant that holds it.
	if id, err := rank.ResolveSeed(store, "billing.paid"); err != nil || id != "const:goapp/topics/topics.go#Paid" {
		t.Fatalf("billing.paid = %s, %v", id, err)
	}
	if _, err := rank.ResolveSeed(store, "no.such.topic"); !errors.Is(err, graph.ErrNotFound) {
		t.Fatalf("unknown value: %v", err)
	}
}
