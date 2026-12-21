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

// An attribute declared in another workspace member links through the
// overlay, with the Attribute suffix tried first.
func TestLinkWorkspaceTypesAttributeRefs(t *testing.T) {
	put := func(s graph.Store, n graph.Node) {
		t.Helper()
		if err := s.PutNode(n); err != nil {
			t.Fatal(err)
		}
	}
	shared, app := memory.New(), memory.New()
	put(shared, graph.Node{ID: "package:src/AuditedAttribute.cs#Shared.Audit", Kind: parse.KindPackage, Name: "Shared.Audit", Path: "src/AuditedAttribute.cs"})
	attr := graph.Node{ID: "type:src/AuditedAttribute.cs#AuditedAttribute", Kind: parse.KindType, Name: "AuditedAttribute", Path: "src/AuditedAttribute.cs",
		Props: map[string]string{uri.PropKey: "repo://shared/src/AuditedAttribute.cs#type:AuditedAttribute"}}
	put(shared, attr)
	put(shared, graph.Node{ID: "type:src/Audited.cs#Audited", Kind: parse.KindType, Name: "Audited", Path: "src/Audited.cs",
		Props: map[string]string{uri.PropKey: "repo://shared/src/Audited.cs#type:Audited"}})

	put(app, graph.Node{ID: "import:src/Svc.cs#Shared.Audit", Kind: parse.KindImport, Name: "Shared.Audit", Path: "src/Svc.cs"})
	user := graph.Node{ID: "type:src/Svc.cs#Svc", Kind: parse.KindType, Name: "Svc", Path: "src/Svc.cs",
		Props: map[string]string{parse.PropAttrRefs: "Audited,HttpGet", uri.PropKey: "repo://app/src/Svc.cs#type:Svc"}}
	put(app, user)

	overlay := memory.New()
	stats, err := LinkWorkspaceTypes([]WorkspaceMember{{Name: "shared", Store: shared}, {Name: "app", Store: app}}, overlay)
	if err != nil {
		t.Fatal(err)
	}
	if stats.TypeEdges != 1 {
		t.Fatalf("type edges = %d, want 1", stats.TypeEdges)
	}
	if _, err := app.GetNode(ExternalTypeID("HttpGet")); err != graph.ErrNotFound {
		t.Fatalf("HttpGet stub: err=%v", err)
	}
	var to []string
	all, err := overlay.OutEdges(graph.NodeID(user.Props[uri.PropKey]), parse.EdgeReferences)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range all {
		to = append(to, string(e.To))
	}
	if want := attr.Props[uri.PropKey]; len(to) != 1 || to[0] != want {
		t.Fatalf("overlay refs = %v, want %s", to, want)
	}
}

// A container lookup through a member chain (ctx.RequestServices) types the
// local by its type argument across members, like one through a parameter.
func TestLinkWorkspaceCallsFactoryLocalThroughMemberChain(t *testing.T) {
	put := func(s graph.Store, n graph.Node) {
		t.Helper()
		if err := s.PutNode(n); err != nil {
			t.Fatal(err)
		}
	}
	lib, app := memory.New(), memory.New()
	put(lib, graph.Node{ID: "package:src/Items.cs#Shop.Client", Kind: parse.KindPackage, Name: "Shop.Client", Path: "src/Items.cs"})
	put(lib, graph.Node{ID: "type:src/Items.cs#IItemsClient", Kind: parse.KindType, Name: "IItemsClient", Path: "src/Items.cs",
		Props: map[string]string{parse.PropTypeKind: "interface", uri.PropKey: "repo://lib/src/Items.cs#type:IItemsClient"}})
	fetch := graph.Node{ID: "method:src/Items.cs#IItemsClient.Fetch(string)", Kind: parse.KindMethod, Name: "Fetch", Path: "src/Items.cs",
		Props: map[string]string{uri.PropKey: "repo://lib/src/Items.cs#method:IItemsClient.Fetch(string)"}}
	put(lib, fetch)

	put(app, graph.Node{ID: "import:src/Handler.cs#Shop.Client", Kind: parse.KindImport, Name: "Shop.Client", Path: "src/Handler.cs"})
	put(app, graph.Node{ID: "type:src/Handler.cs#Handler", Kind: parse.KindType, Name: "Handler", Path: "src/Handler.cs"})
	for _, c := range []struct{ id, varCall string }{
		{"ViaSp(IServiceProvider)", "c=sp.GetRequiredService<IItemsClient>"},
		{"ViaCtx(HttpContext)", "c=ctx.RequestServices.GetRequiredService<IItemsClient>"},
	} {
		put(app, graph.Node{ID: graph.NodeID("method:src/Handler.cs#Handler." + c.id), Kind: parse.KindMethod, Path: "src/Handler.cs",
			Props: map[string]string{propCallees: "c.Fetch", parse.PropVarCalls: c.varCall,
				uri.PropKey: "repo://app/src/Handler.cs#method:Handler." + c.id}})
	}
	overlay := memory.New()
	if _, err := LinkWorkspaceTypes([]WorkspaceMember{{Name: "lib", Store: lib}, {Name: "app", Store: app}}, overlay); err != nil {
		t.Fatal(err)
	}
	in, err := overlay.InEdges(graph.NodeID(fetch.Props[uri.PropKey]), parse.EdgeCalls)
	if err != nil {
		t.Fatal(err)
	}
	got := map[graph.NodeID]bool{}
	for _, e := range in {
		got[e.From] = true
	}
	for _, id := range []graph.NodeID{"repo://app/src/Handler.cs#method:Handler.ViaSp(IServiceProvider)", "repo://app/src/Handler.cs#method:Handler.ViaCtx(HttpContext)"} {
		if !got[id] {
			t.Errorf("no call edge from %s: %v", id, got)
		}
	}
}
