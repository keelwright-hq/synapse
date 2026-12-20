package rank_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// csharpCatalog is two C# files that each declare ICatalogService in a
// different namespace, plus a CatalogServiceTests class.
func csharpCatalog(t *testing.T) *memory.Store {
	t.Helper()
	s := memory.New()
	for _, f := range []struct{ path, ns string }{
		{"WebAppComponents/Services/ICatalogService.cs", "eShop.WebAppComponents.Services"},
		{"Legacy/ICatalogService.cs", "eShop.Legacy"},
	} {
		mod := graph.NodeID("module:" + f.path)
		pkg := graph.NodeID("package:" + f.path + "#" + f.ns)
		typ := graph.NodeID("type:" + f.path + "#ICatalogService")
		m := graph.NodeID("method:" + f.path + "#ICatalogService.GetCatalogItems(int)")
		mustPut(t, s, graph.Node{ID: mod, Kind: parse.KindModule, Name: "ICatalogService.cs", Path: f.path})
		mustPut(t, s, graph.Node{ID: pkg, Kind: parse.KindPackage, Name: f.ns, Path: f.path})
		mustPut(t, s, graph.Node{ID: typ, Kind: parse.KindType, Name: "ICatalogService", Path: f.path,
			Props: map[string]string{"start_line": "3", "git_commits": strings.Repeat("9", 500), "call_args": "x"}})
		mustPut(t, s, graph.Node{ID: m, Kind: parse.KindMethod, Name: "GetCatalogItems", Path: f.path})
		mustEdge(t, s, graph.Edge{From: mod, To: pkg, Type: parse.EdgeContains})
		mustEdge(t, s, graph.Edge{From: mod, To: typ, Type: parse.EdgeContains})
	}
	mustPut(t, s, graph.Node{ID: "type:tests/CatalogServiceTests.cs#CatalogServiceTests", Kind: parse.KindType,
		Name: "CatalogServiceTests", Path: "tests/CatalogServiceTests.cs"})
	return s
}

func TestResolveSeedNamespaceQualified(t *testing.T) {
	s := csharpCatalog(t)
	for q, want := range map[string]graph.NodeID{
		"eShop.WebAppComponents.Services.ICatalogService":                 "type:WebAppComponents/Services/ICatalogService.cs#ICatalogService",
		"Services.ICatalogService":                                        "type:WebAppComponents/Services/ICatalogService.cs#ICatalogService",
		"eShop.Legacy.ICatalogService":                                    "type:Legacy/ICatalogService.cs#ICatalogService",
		"eShop.WebAppComponents.Services.ICatalogService.GetCatalogItems": "method:WebAppComponents/Services/ICatalogService.cs#ICatalogService.GetCatalogItems(int)",
	} {
		got, err := rank.ResolveSeed(s, q)
		if err != nil || got != want {
			t.Errorf("ResolveSeed(%q) = %q, %v; want %q", q, got, err, want)
		}
	}
	// Two declarations: ambiguous, with both listed.
	_, err := rank.ResolveSeed(s, "ICatalogService")
	var amb *rank.AmbiguousError
	if !errors.As(err, &amb) || amb.Total != 2 {
		t.Fatalf("bare name: want ambiguity over 2, got %v", err)
	}
}

func TestResolveSeedNotFoundSuggests(t *testing.T) {
	s := csharpCatalog(t)
	_, err := rank.ResolveSeed(s, "eShop.Wrong.ICatalogService")
	var nf *rank.NotFoundError
	if !errors.As(err, &nf) || !errors.Is(err, graph.ErrNotFound) {
		t.Fatalf("want NotFoundError wrapping ErrNotFound, got %v", err)
	}
	if len(nf.Suggestions) != 2 || !strings.Contains(err.Error(), "ICatalogService.cs") {
		t.Fatalf("want both ICatalogService declarations suggested, got %v", err)
	}
	// Case-insensitive name.
	_, err = rank.ResolveSeed(s, "icatalogservice")
	if !errors.As(err, &nf) || len(nf.Suggestions) != 2 {
		t.Fatalf("lower-case name: %v", err)
	}
	// Nothing alike: no suggestions.
	_, err = rank.ResolveSeed(s, "Nope")
	if !errors.As(err, &nf) || len(nf.Suggestions) != 0 {
		t.Fatalf("unknown name: %v", err)
	}
}

func TestSearchRankedExactFirst(t *testing.T) {
	s := csharpCatalog(t)
	nodes, total, err := rank.SearchRanked(s, "CatalogService", 3)
	if err != nil {
		t.Fatal(err)
	}
	if total < 5 || len(nodes) != 3 {
		t.Fatalf("total=%d len=%d", total, len(nodes))
	}
	// The two ICatalogService types contain the query; CatalogServiceTests
	// starts with it and ranks first. Files and modules come after types.
	if nodes[0].Name != "CatalogServiceTests" || nodes[1].Name != "ICatalogService" || nodes[2].Name != "ICatalogService" {
		t.Fatalf("order: %s, %s, %s", nodes[0].ID, nodes[1].ID, nodes[2].ID)
	}
	nodes, _, err = rank.SearchRanked(s, "ICatalogService", 1)
	if err != nil || nodes[0].Kind != parse.KindType {
		t.Fatalf("exact name should rank the type first: %v %v", nodes, err)
	}
	nodes, _, err = rank.SearchRanked(s, "eShop.Legacy.ICatalogService", 5)
	if err != nil || len(nodes) == 0 || nodes[0].ID != "type:Legacy/ICatalogService.cs#ICatalogService" {
		t.Fatalf("qualified name should rank its declaration first: %v %v", nodes, err)
	}
}

func TestBriefDropsIndexProps(t *testing.T) {
	s := csharpCatalog(t)
	n, err := s.GetNode("type:Legacy/ICatalogService.cs#ICatalogService")
	if err != nil {
		t.Fatal(err)
	}
	b := rank.Brief(n, rank.WorkspacePaths("/ws", map[string]string{"": "/ws/src/WebApp"}))
	if b.Props != nil || b.Line != 3 || b.Ref != string(n.ID) {
		t.Fatalf("brief: %+v", b)
	}
}

func TestWorkspacePaths(t *testing.T) {
	m := rank.WorkspacePaths("/ws", map[string]string{"webapp": "/ws/src/WebApp", "root": "/ws", "far": "/other/x"})
	for _, c := range []struct{ repo, in, want string }{
		{"webapp", "Services/CatalogService.cs", "src/WebApp/Services/CatalogService.cs"},
		{"root", "a.go", "a.go"},
		{"far", "b.go", "/other/x/b.go"},
		{"unknown", "c.go", "c.go"},
	} {
		if got := m.Map(c.repo, c.in); got != c.want {
			t.Errorf("Map(%s, %s) = %s; want %s", c.repo, c.in, got, c.want)
		}
	}
	if rank.WorkspacePaths("/ws", nil) != nil {
		t.Fatal("no roots: want nil mapper")
	}
}

func TestResolveAPIAmbiguousListsCandidates(t *testing.T) {
	s := memory.New()
	for _, p := range []string{"Catalog.API/Apis/CatalogApi.cs", "Catalog.API/Apis/CatalogApiV2.cs"} {
		mustPut(t, s, graph.Node{ID: graph.NodeID("operation:" + p + "#GET /api/catalog/items/facets"), Kind: parse.KindOperation,
			Name: "GET /api/catalog/items/facets", Path: p,
			Props: map[string]string{"method": "GET", "path": "/api/catalog/items/facets"}})
	}
	_, err := rank.ResolveAPI(s, "GET /api/catalog/items/facets")
	var amb *rank.AmbiguousError
	if !errors.As(err, &amb) || amb.Total != 2 {
		t.Fatalf("want ambiguity listing 2 operations, got %v", err)
	}
	if !strings.Contains(err.Error(), "CatalogApiV2.cs") {
		t.Fatalf("candidates missing: %v", err)
	}
}

func TestAbsolutePaths(t *testing.T) {
	m := rank.AbsolutePaths("/ws", map[string]string{"webapp": "/ws/src/WebApp", "root": "/ws"})
	for _, c := range []struct{ repo, in, want string }{
		{"webapp", "Services/CatalogService.cs", "/ws/src/WebApp/Services/CatalogService.cs"},
		{"root", "a.go", "/ws/a.go"},
		{"unknown", "c.go", "c.go"},
		{"webapp", "/abs/d.go", "/abs/d.go"},
	} {
		if got := m.Map(c.repo, c.in); got != c.want {
			t.Errorf("Map(%s, %s) = %s; want %s", c.repo, c.in, got, c.want)
		}
	}
	// Single repo: every path under root.
	if got := rank.AbsolutePaths("/repo", nil).Map("", "x/y.go"); got != "/repo/x/y.go" {
		t.Fatalf("single repo: %s", got)
	}
}
