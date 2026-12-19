package index

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// The local `symbol:_store.Find` placeholder goes only once the call has an
// overlay edge. A caller with no repo:// URI cannot get one, so it keeps the
// placeholder rather than losing its only edge.
func TestLinkWorkspaceCallsKeepsPlaceholderWithoutOverlayEdge(t *testing.T) {
	put := func(s graph.Store, n graph.Node) {
		t.Helper()
		if err := s.PutNode(n); err != nil {
			t.Fatal(err)
		}
	}
	identity, edge := memory.New(), memory.New()
	put(identity, graph.Node{ID: "package:src/ITenantStore.cs#Identity.Tenants", Kind: parse.KindPackage, Name: "Identity.Tenants", Path: "src/ITenantStore.cs"})
	put(identity, graph.Node{ID: "type:src/ITenantStore.cs#ITenantStore", Kind: parse.KindType, Name: "ITenantStore", Path: "src/ITenantStore.cs",
		Props: map[string]string{parse.PropTypeKind: "interface", uri.PropKey: "repo://identity/src/ITenantStore.cs#type:ITenantStore"}})
	put(identity, graph.Node{ID: "method:src/ITenantStore.cs#ITenantStore.Find(string)", Kind: parse.KindMethod, Name: "Find", Path: "src/ITenantStore.cs",
		Props: map[string]string{uri.PropKey: "repo://identity/src/ITenantStore.cs#method:ITenantStore.Find(string)"}})

	caller := graph.Node{ID: "method:src/TenantAdapter.cs#TenantAdapter.DisplayName(string)", Kind: parse.KindMethod, Name: "DisplayName", Path: "src/TenantAdapter.cs",
		Props: map[string]string{propCallees: "_store.Find"}}
	put(edge, graph.Node{ID: "import:src/TenantAdapter.cs#Identity.Tenants", Kind: parse.KindImport, Name: "Identity.Tenants", Path: "src/TenantAdapter.cs"})
	put(edge, graph.Node{ID: "type:src/TenantAdapter.cs#TenantAdapter", Kind: parse.KindType, Name: "TenantAdapter", Path: "src/TenantAdapter.cs",
		Props: map[string]string{parse.PropVarTypes: "_store:ITenantStore"}})
	put(edge, caller)
	sym := graph.Node{ID: "symbol:_store.Find", Kind: parse.KindSymbol, Name: "_store.Find"}
	put(edge, sym)
	if err := edge.PutEdge(graph.Edge{From: caller.ID, To: sym.ID, Type: parse.EdgeCalls}); err != nil {
		t.Fatal(err)
	}
	members := []WorkspaceMember{{Name: "identity", Store: identity}, {Name: "edge", Store: edge}}

	overlay := memory.New()
	stats, err := LinkWorkspaceTypes(members, overlay)
	if err != nil {
		t.Fatal(err)
	}
	if stats.CallEdges != 0 {
		t.Fatalf("call edges without a caller URI = %d", stats.CallEdges)
	}
	if out, _ := edge.OutEdges(caller.ID, parse.EdgeCalls); len(out) != 1 || out[0].To != sym.ID {
		t.Fatalf("placeholder edge dropped: %+v", out)
	}

	// With a URI the overlay edge is written and the placeholder goes.
	caller.Props[uri.PropKey] = "repo://edge/src/TenantAdapter.cs#method:TenantAdapter.DisplayName(string)"
	put(edge, caller)
	overlay = memory.New()
	if stats, err = LinkWorkspaceTypes(members, overlay); err != nil || stats.CallEdges != 1 {
		t.Fatalf("stats = %+v, err = %v", stats, err)
	}
	if out, _ := edge.OutEdges(caller.ID, parse.EdgeCalls); len(out) != 0 {
		t.Fatalf("placeholder kept after overlay edge: %+v", out)
	}
	if _, err := edge.GetNode(sym.ID); err != graph.ErrNotFound {
		t.Fatalf("orphan placeholder kept: err=%v", err)
	}
}
