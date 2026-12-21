package index_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func indexSources(t *testing.T, files map[string]string) graph.Store {
	t.Helper()
	root := t.TempDir()
	for rel, src := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	return store
}

// affectedIDs returns the symbol IDs `affected` lists for seed.
func affectedIDs(t *testing.T, store graph.Store, seed graph.NodeID, depth int) map[graph.NodeID]bool {
	t.Helper()
	res, err := rank.Affected(store, seed, depth, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[graph.NodeID]bool{}
	for _, f := range res.Files {
		for _, s := range f.Symbols {
			out[s.ID] = true
		}
	}
	return out
}

// SYN-170: C# and Java attach methods to the module, so `affected <Type>`
// missed callers of the type's methods and `path X <Type>` found no path.
func TestTypeSeedIncludesMethodsCSharp(t *testing.T) {
	store := indexSources(t, map[string]string{
		"src/Repo/IItemRepository.cs": `namespace Shop.Repo;
public interface IItemRepository
{
    object[] All(string tenant);
}
`,
		"src/Controllers/ItemsController.cs": `namespace Shop.Controllers;
public class ItemsController
{
    private readonly IItemRepository _repo;
    public ItemsController(IItemRepository repo) { _repo = repo; }
    public object List(string tenant) => _repo.All(tenant);
}
public class Facade
{
    private readonly ItemsController _c;
    public object Show(string t) => _c.List(t);
}
`,
		"src/Outer.cs": `namespace Shop;
public class Outer
{
    public void Top() {}
    public class Inner { public void Deep() {} }
}
public class InnerUser
{
    public void Use(Outer.Inner i) { i.Deep(); }
}
`,
		"src/WidgetA.cs": `namespace Shop;
public partial class Widget { public void Draw() {} }
`,
		"src/WidgetB.cs": `namespace Shop;
public partial class Widget { public void Render() {} }
public class WidgetUser
{
    public void Paint(Widget w) { w.Render(); }
}
`,
	})

	const (
		repoType = graph.NodeID("type:src/Repo/IItemRepository.cs#IItemRepository")
		list     = graph.NodeID("method:src/Controllers/ItemsController.cs#ItemsController.List(string)")
		show     = graph.NodeID("method:src/Controllers/ItemsController.cs#Facade.Show(string)")
	)
	got := affectedIDs(t, store, repoType, 1)
	if !got[list] {
		t.Errorf("affected IItemRepository misses the caller of IItemRepository.All: %v", got)
	}
	if got[show] {
		t.Errorf("depth 1 reached a depth-2 caller: %v", got)
	}
	if got := affectedIDs(t, store, repoType, 2); !got[show] {
		t.Errorf("depth 2 misses Facade.Show: %v", got)
	}

	p, err := rank.ShortestPath(store, list, repoType, 0)
	if err != nil {
		t.Fatalf("path List -> IItemRepository: %v", err)
	}
	if n := len(p.Steps); n != 2 || p.Steps[1].ID != "method:src/Repo/IItemRepository.cs#IItemRepository.All(string)" {
		t.Errorf("path steps = %+v", p.Steps)
	}

	// A nested type's methods belong to the nested type only.
	if got := affectedIDs(t, store, "type:src/Outer.cs#Outer", 1); got["method:src/Outer.cs#InnerUser.Use(Outer.Inner)"] {
		t.Errorf("affected Outer lists a caller of Outer.Inner.Deep: %v", got)
	}
	if got := affectedIDs(t, store, "type:src/Outer.cs#Inner", 1); !got["method:src/Outer.cs#InnerUser.Use(Outer.Inner)"] {
		t.Errorf("affected Inner misses the caller of Deep: %v", got)
	}

	// The parts of a partial type share their methods across files.
	if got := affectedIDs(t, store, "type:src/WidgetA.cs#Widget", 1); !got["method:src/WidgetB.cs#WidgetUser.Paint(Widget)"] {
		t.Errorf("affected Widget (part A) misses the caller of Render in part B: %v", got)
	}
}

// Partial parts are one type only in the same namespace (review of PR 108).
func TestTypeSeedPartialNeedsSameNamespace(t *testing.T) {
	store := indexSources(t, map[string]string{
		"a/WidgetA1.cs": `namespace A;
public partial class Widget { public void Draw() {} }
`,
		"a/WidgetA2.cs": `namespace A
{
    public partial class Widget { public void Render() {} }
    public class AUser { public void Paint(Widget w) { w.Render(); } }
}
`,
		"b/WidgetB.cs": `namespace B;
public partial class Widget { public void Blink() {} }
public class BUser { public void Flash(Widget w) { w.Blink(); } }
`,
	})
	got := affectedIDs(t, store, "type:a/WidgetA1.cs#Widget", 1)
	if !got["method:a/WidgetA2.cs#AUser.Paint(Widget)"] {
		t.Errorf("A.Widget misses the caller of its other part's Render: %v", got)
	}
	res, err := rank.Affected(store, "type:a/WidgetA1.cs#Widget", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Files {
		for _, s := range f.Symbols {
			if s.ID == "method:b/WidgetB.cs#BUser.Flash(Widget)" && s.Edge == "calls" {
				t.Errorf("A.Widget lists a caller of B.Widget.Blink: %+v", s)
			}
		}
	}
}

// Same-named types that are not partial do not share methods.
func TestTypeSeedSameNameNotPartial(t *testing.T) {
	store := indexSources(t, map[string]string{
		"a/Thing.cs": `namespace A;
public class Thing { public void Go() {} }
public class AUser { public void Run(Thing t) { t.Go(); } }
`,
		"b/Thing.cs": `namespace B;
public class Thing { public void Stop() {} }
public class BUser { public void Run(Thing t) { t.Stop(); } }
`,
	})
	got := affectedIDs(t, store, "type:a/Thing.cs#Thing", 1)
	if !got["method:a/Thing.cs#AUser.Run(Thing)"] {
		t.Errorf("affected a/Thing misses its own caller: %v", got)
	}
	for id := range got {
		if id == "method:b/Thing.cs#BUser.Run(Thing)" {
			// BUser references a Thing by name; only a calls edge to b's Stop
			// would come from member expansion.
			res, _ := rank.Affected(store, "type:a/Thing.cs#Thing", 1, 0)
			for _, f := range res.Files {
				for _, s := range f.Symbols {
					if s.ID == id && s.Edge == "calls" {
						t.Errorf("a/Thing lists a caller of b/Thing.Stop: %+v", s)
					}
				}
			}
		}
	}
}

// Java resolves calls to inherited and static methods; a caller of Base's
// method is now in `affected Base`. Calls through a field or parameter of
// an interface type are not linked in Java yet, so they are not tested here.
func TestTypeSeedIncludesMethodsJava(t *testing.T) {
	store := indexSources(t, map[string]string{
		"src/main/java/shop/Base.java": `package shop;
public class Base { protected Object helper() { return null; } }
`,
		"src/main/java/shop/Child.java": `package shop;
public class Child extends Base { public Object run() { return helper(); } }
`,
	})
	const (
		typ = graph.NodeID("type:src/main/java/shop/Base.java#Base")
		run = graph.NodeID("method:src/main/java/shop/Child.java#Child.run()")
	)
	if got := affectedIDs(t, store, typ, 1); !got[run] {
		t.Errorf("affected Base misses Child.run: %v", got)
	}
	p, err := rank.ShortestPath(store, run, typ, 0)
	if err != nil {
		t.Fatalf("path Child.run -> Base: %v", err)
	}
	if n := len(p.Steps); n != 2 || p.Steps[1].ID != "method:src/main/java/shop/Base.java#Base.helper()" {
		t.Errorf("path steps = %+v", p.Steps)
	}
}

// SYN-174: `using Alias = Ns.Type;` uses resolve to the type.
func TestCSharpUsingAlias(t *testing.T) {
	store := indexSources(t, map[string]string{
		"src/Items.cs": `using System.Threading.Tasks;
namespace Shop.Client;
public interface IItemsClient
{
    Task<object[]> ListAsync(string tenant);
    Task<object> GetAsync(string tenant, string id);
}
`,
		"src/AliasUser.cs": `using System.Threading.Tasks;
using IItems = Shop.Client.IItemsClient;
namespace Shop.Consumer
{
    using Other = global::Shop.Client.IItemsClient;
    public class AliasUser
    {
        private readonly IItems _items;
        public AliasUser(IItems items) { _items = items; }
        public Task Run() => _items.GetAsync("t1", "42");
        public Task Local(Other o) { return o.ListAsync("t"); }
    }
    public class AliasChild : IItems
    {
        public Task<object[]> ListAsync(string tenant) => null;
        public Task<object> GetAsync(string tenant, string id) => null;
    }
}
`,
	})
	if got := affectedIDs(t, store, "method:src/Items.cs#IItemsClient.GetAsync(string,string)", 1); !got["method:src/AliasUser.cs#AliasUser.Run()"] {
		t.Errorf("call through a field typed by an alias is not linked: %v", got)
	}
	if got := affectedIDs(t, store, "method:src/Items.cs#IItemsClient.ListAsync(string)", 1); !got["method:src/AliasUser.cs#AliasUser.Local(Other)"] {
		t.Errorf("call through a namespace-scoped global:: alias is not linked: %v", got)
	}
	got := affectedIDs(t, store, "type:src/Items.cs#IItemsClient", 1)
	for _, want := range []graph.NodeID{"type:src/AliasUser.cs#AliasChild", "type:src/AliasUser.cs#AliasUser"} {
		if !got[want] {
			t.Errorf("affected IItemsClient misses %s: %v", want, got)
		}
	}
	mod, err := store.GetNode("module:src/AliasUser.cs")
	if err != nil {
		t.Fatal(err)
	}
	if v := mod.Props["cs_aliases"]; v != "IItems=Shop.Client.IItemsClient,Other=Shop.Client.IItemsClient" {
		t.Errorf("cs_aliases = %q", v)
	}
}

// An alias pins the type it names: a file that also sees another type of
// the target's name still links the alias to its target (review of PR 108).
func TestCSharpUsingAliasPinsTarget(t *testing.T) {
	store := indexSources(t, map[string]string{
		"src/Client.cs": `namespace Shop.Client;
public interface IItemsClient { object GetAsync(string id); }
`,
		"src/Legacy.cs": `namespace Shop.Consumer;
public interface IItemsClient { object GetAsync(string id); }
`,
		"src/Pinned.cs": `using IItems = Shop.Client.IItemsClient;
namespace Shop.Consumer;
public class Pinned
{
    private readonly IItems _items;
    public object Run() => _items.GetAsync("42");
}
`,
		"src/External.cs": `using IFoo = Vendor.Sdk.IItemsClient;
namespace Other;
public class UsesVendor
{
    private readonly IFoo _foo;
    public object Run() => _foo.GetAsync("1");
}
`,
	})
	if got := affectedIDs(t, store, "type:src/Client.cs#IItemsClient", 1); !got["type:src/Pinned.cs#Pinned"] {
		t.Errorf("alias target misses Pinned: %v", got)
	}
	if got := affectedIDs(t, store, "method:src/Client.cs#IItemsClient.GetAsync(string)", 1); !got["method:src/Pinned.cs#Pinned.Run()"] {
		t.Errorf("alias target method misses Pinned.Run: %v", got)
	}
	legacy := affectedIDs(t, store, "type:src/Legacy.cs#IItemsClient", 1)
	legacyM := affectedIDs(t, store, "method:src/Legacy.cs#IItemsClient.GetAsync(string)", 1)
	for _, id := range []graph.NodeID{"type:src/Pinned.cs#Pinned", "method:src/Pinned.cs#Pinned.Run()"} {
		if legacy[id] || legacyM[id] {
			t.Errorf("same-namespace IItemsClient took the alias use %s", id)
		}
	}
	// An alias of a type no indexed file declares links to no repo type.
	client := affectedIDs(t, store, "type:src/Client.cs#IItemsClient", 1)
	for _, id := range []graph.NodeID{"type:src/External.cs#UsesVendor", "method:src/External.cs#UsesVendor.Run()"} {
		if client[id] || legacy[id] {
			t.Errorf("alias of Vendor.Sdk.IItemsClient linked to a repo type: %s", id)
		}
	}
}
