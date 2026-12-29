package index_test

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// `[Audited]` links to the repo type AuditedAttribute, or to Audited when no
// AuditedAttribute exists; `nameof(Order.Total)` links to Order. Framework
// attributes and names no repo type declares get no external stub.
func TestIndexerCSharpAttributeAndNameofRefs(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Attrs.cs", `namespace Shop;
public sealed class AuditedAttribute : Attribute { }
public sealed class Audited { }
public sealed class Tagged : Attribute { }
public sealed class DupAttribute : Attribute { }
public sealed class Dup { }
`)
	write("Dup2.cs", "namespace Other;\npublic sealed class DupAttribute : Attribute { }\n")
	write("Order.cs", "namespace Shop;\npublic class Order { public decimal Total { get; set; } }\npublic class Total { }\n")
	write("OrdersController.cs", `namespace Shop;
[Audited, Authorize, ApiController, Route("orders")]
public class OrdersController : ControllerBase {
    [HttpGet, Tagged, Dup]
    public string Get() => nameof(Order.Total) + nameof(GetAll) + nameof(Missing);
    public string GetAll() => "";
}
`)
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 1, Repo: "shop"}); err != nil {
		t.Fatal(err)
	}
	refs := func(from graph.NodeID) []string {
		t.Helper()
		out, err := store.OutEdges(from, parse.EdgeReferences)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range out {
			ids = append(ids, string(e.To))
		}
		sort.Strings(ids)
		return ids
	}
	ctl := graph.NodeID("type:OrdersController.cs#OrdersController")
	if got := refs(ctl); len(got) != 1 || got[0] != "type:Attrs.cs#AuditedAttribute" {
		t.Errorf("controller refs = %v, want only AuditedAttribute", got)
	}
	// Tagged has no TaggedAttribute; DupAttribute is declared twice, which
	// stops the lookup before Dup; Order, not its property name Total.
	get := graph.NodeID("method:OrdersController.cs#OrdersController.Get()")
	want := []string{"type:Attrs.cs#Tagged", "type:Order.cs#Order"}
	if got := refs(get); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("Get refs = %v, want %v", got, want)
	}
	for _, name := range []string{"Authorize", "AuthorizeAttribute", "HttpGet", "ApiController", "Route", "Missing", "GetAll"} {
		if _, err := store.GetNode(index.ExternalTypeID(name)); err != graph.ErrNotFound {
			t.Errorf("%s: want no external node, got err=%v", name, err)
		}
	}
}

// `[Attrs.Audited]` after `using Attrs = Shop.Meta;` is Shop.Meta's
// AuditedAttribute, as `[Audited]` is after a plain using. A type called
// Audited in the same namespace does not take its place.
func TestCSharpAttributeThroughNamespaceAlias(t *testing.T) {
	store := indexSources(t, map[string]string{
		"Meta.cs": `namespace Shop.Meta;
public sealed class AuditedAttribute : Attribute { }
public sealed class Audited { }
public sealed class Tagged : Attribute { }
`,
		"Orders.cs": `using Attrs = Shop.Meta;
namespace Shop.Api;
public class Orders
{
    [Attrs.Audited] public void Short() { }
    [Attrs.AuditedAttribute] public void Long() { }
    [Attrs.Tagged] public void NoSuffix() { }
    public void Parameter([Attrs.Audited] int id) { }
}
`,
	})
	wantOnly(t, "AuditedAttribute", edgesInto(t, store, "type:Meta.cs#AuditedAttribute"),
		"method:Orders.cs#Orders.Short()", "method:Orders.cs#Orders.Long()", "method:Orders.cs#Orders.Parameter(int)")
	wantOnly(t, "Tagged", edgesInto(t, store, "type:Meta.cs#Tagged"), "method:Orders.cs#Orders.NoSuffix()")
	wantOnly(t, "Audited", edgesInto(t, store, "type:Meta.cs#Audited"))
}
