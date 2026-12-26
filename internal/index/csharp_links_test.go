package index_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func writeCS(t *testing.T, root, rel, src string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

// linksOf lists from's edges of one type as "Target" or "Target [match]",
// the target being the part of its ID after '#', or the placeholder.
func linksOf(t *testing.T, s graph.Store, from graph.NodeID, typ graph.EdgeType) string {
	t.Helper()
	if _, err := s.GetNode(from); err != nil {
		t.Fatalf("node %s: %v", from, err)
	}
	edges, err := s.OutEdges(from, typ)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range edges {
		to := string(e.To)
		to = to[strings.LastIndexByte(to, '#')+1:]
		if m := e.Props[parse.PropMatch]; m != "" {
			to += " [" + m + "]"
		}
		out = append(out, to)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// A method links to the interface method it implements: by parameter list
// among overloads, through type arguments, from a base class, and as an
// override. Nothing links by name alone.
func TestCSharpInterfaceMemberImplementations(t *testing.T) {
	root := t.TempDir()
	writeCS(t, root, "src/Contracts.cs", `namespace Shop;
public interface IStore<T> { void Save(T item); void Save(T item, bool flush); System.Collections.Generic.IEnumerable<T> All(); }
public interface INamed { string Name(string? prefix); }
public interface IOrderStore : IStore<Order>, INamed { void Close(); }
`)
	writeCS(t, root, "src/Stores.cs", `namespace Shop;
public class StoreBase { public void Close() {} public void Unrelated() {} }
public class OrderStore : StoreBase, IOrderStore {
    public void Save(Order item) {}
    public void Save(Order item, bool flush) {}
    public void Save(string raw, string path) {}
    public System.Collections.Generic.IEnumerable<Order> All() { return null; }
    public virtual string Name(System.String prefix) { return ""; }
    public void Extra() {}
}
public class NamedStore : OrderStore { public override string Name(string prefix) { return ""; } }
public class HidingStore : OrderStore { public new void Close() {} }
public class Lookalike { public void Close() {} public string Name(string prefix) { return ""; } }
`)
	store := memory.New()
	ix := index.New(store)
	if _, err := ix.Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	const m = " [interface_member]"
	for id, want := range map[string]string{
		"OrderStore.Save(Order)":         "IStore.Save(T)" + m,
		"OrderStore.Save(Order,bool)":    "IStore.Save(T,bool)" + m,
		"OrderStore.Save(string,string)": "",
		"OrderStore.All()":               "IStore.All()" + m,
		"OrderStore.Name(System.String)": "INamed.Name(string?)" + m,
		"OrderStore.Extra()":             "",
		"StoreBase.Close()":              "IOrderStore.Close()" + m,
		"StoreBase.Unrelated()":          "",
		"NamedStore.Name(string)":        "INamed.Name(string?)" + m,
		"HidingStore.Close()":            "",
		"Lookalike.Close()":              "",
		"Lookalike.Name(string)":         "",
	} {
		if got := linksOf(t, store, graph.NodeID("method:src/Stores.cs#"+id), parse.EdgeImplements); got != want {
			t.Errorf("%s implements %q, want %q", id, got, want)
		}
	}

	// Once the interface drops the method, the link goes.
	writeCS(t, root, "src/Contracts.cs", `namespace Shop;
public interface IStore<T> { void Save(T item); }
public interface INamed { }
public interface IOrderStore : IStore<Order>, INamed { void Close(); }
`)
	writeCS(t, root, "src/Stores.cs", `namespace Shop;
public class StoreBase { public void Close() {} }
public class OrderStore : StoreBase { public void Save(Order item) {} }
`)
	if _, err := ix.Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"OrderStore.Save(Order)", "StoreBase.Close()"} {
		if got := linksOf(t, store, graph.NodeID("method:src/Stores.cs#"+id), parse.EdgeImplements); got != "" {
			t.Errorf("%s still implements %q", id, got)
		}
	}
}

// A call through a receiver links to an extension method when the file
// imports its namespace, the arguments fit and the receiver can be of the
// extended type.
func TestCSharpExtensionMethodCalls(t *testing.T) {
	root := t.TempDir()
	writeCS(t, root, "src/Ext.cs", `namespace Shop.Ext;
public static class OrderExtensions {
    public static string Label(this IOrder order) { return ""; }
    public static string Pad(this string s, int width) { return s; }
    public static string Pad(this string s, int width, char fill = ' ') { return s; }
    public static void Audit<T>(this T item) {}
    public static void Archive(this Order order) {}
    public static bool TryGetValue(this ICache cache, string key) { return false; }
    public static int Size(this System.Collections.Generic.IEnumerable<Order> orders) { return 0; }
    public static void Pick(this Order o, object x) {}
    public static void Pick(this Order o, dynamic x) {}
}
`)
	writeCS(t, root, "src/Hidden.cs", `namespace Shop.Hidden;
public static class HiddenExtensions { public static void Secret(this Order order) {} }
`)
	writeCS(t, root, "src/Types.cs", `namespace Shop;
public interface IOrder {}
public class Order : IOrder { public void Close() {} }
public class Parcel { }
public class Box { public void Archive() {} }
`)
	writeCS(t, root, "src/Use.cs", `using Shop.Ext;
namespace Shop.App;
public class Use {
    public void Base(Order o) { o.Label(); }
    public void Unrelated(Parcel p) { p.Label(); }
    public void Own(Box b) { b.Archive(); }
    public void NotImported(Order o) { o.Secret(); }
    public void Generic(Parcel p) { p.Audit(); }
    public void WrongArgs(Order o) { o.Label(1, 2); }
    public void Chain(Order o) { o.Label().Pad(3, 'x'); }
    public void UnknownButTaken(dynamic d) { Load().Archive(); }
    public void Common(System.Collections.Generic.Dictionary<string, int> d) { d.TryGetValue("k"); Load().TryGetValue("k"); }
    public void Many(System.Collections.Generic.List<Order> os) { os.Size(); }
    public void Tie(Order o, object x) { o.Pick(Load()); }
    public void Static(Order o) { OrderExtensions.Archive(o); }
    object Load() { return null; }
}
`)
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	const x = " [cs_extension]"
	for id, want := range map[string]string{
		"Base(Order)":        "OrderExtensions.Label(IOrder)" + x,
		"Unrelated(Parcel)":  "symbol:p.Label",
		"Own(Box)":           "Box.Archive()",
		"NotImported(Order)": "symbol:o.Secret",
		"Generic(Parcel)":    "OrderExtensions.Audit(T)" + x,
		"WrongArgs(Order)":   "symbol:o.Label",
		"Chain(Order)":       "OrderExtensions.Label(IOrder)" + x + " OrderExtensions.Pad(string,int,char)" + x,
		// Box has an Archive of its own, so an unknown receiver may be a Box.
		"UnknownButTaken(dynamic)":                                  "Use.Load() symbol:Load.Archive",
		"Common(System.Collections.Generic.Dictionary<string,int>)": "Use.Load() symbol:Load.TryGetValue symbol:d.TryGetValue",
		"Many(System.Collections.Generic.List<Order>)":              "OrderExtensions.Size(System.Collections.Generic.IEnumerable<Order>)" + x,
		"Tie(Order,object)":                                         "OrderExtensions.Pick(Order,dynamic) [tied_overload] OrderExtensions.Pick(Order,object) [tied_overload] Use.Load()",
		"Static(Order)":                                             "OrderExtensions.Archive(Order)",
	} {
		if got := linksOf(t, store, graph.NodeID("method:src/Use.cs#Use."+id), parse.EdgeCalls); got != want {
			t.Errorf("%s calls\n  %q, want\n  %q", id, got, want)
		}
	}
}

// Three overloads that fit a call equally are a three-way tie, not a win
// for the last one; a static call links to each too.
func TestCSharpThreeWayOverloadTie(t *testing.T) {
	root := t.TempDir()
	writeCS(t, root, "src/Mapper.cs", `namespace Shop;
public class Card {} public class Bank {} public class Wallet {}
public class Mapper {
    public static string From(Card c) { return ""; }
    public static string From(Bank b) { return ""; }
    public static string From(Wallet w) { return ""; }
}
`)
	writeCS(t, root, "app/Use.cs", `namespace Shop.App;
public class Use { public void Run(dynamic d) { Mapper.From(d.Source); } }
`)
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	want := "Mapper.From(Bank) [tied_overload] Mapper.From(Card) [tied_overload] Mapper.From(Wallet) [tied_overload]"
	if got := linksOf(t, store, "method:app/Use.cs#Use.Run(dynamic)", parse.EdgeCalls); got != want {
		t.Errorf("calls %q, want %q", got, want)
	}
}

// Only the overloads with the best type score tie. One that merely accepts
// the arguments (object parameters) is not linked next to them.
func TestCSharpOverloadTieKeepsOnlyBestFit(t *testing.T) {
	root := t.TempDir()
	writeCS(t, root, "src/Sink.cs", `namespace Shop;
public class Sink {
    public void Put(object key, object value) {}
    public void Put(string key, int value, bool flush = false) {}
    public void Put(string key, int value, string tag = "") {}
    public void Put(object key, object value, object extra = null) {}
}
`)
	writeCS(t, root, "app/Use.cs", `namespace Shop.App;
public class Use { public void Run(Sink sink, string key, int n) { sink.Put(key, n); } }
`)
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	want := "Sink.Put(string,int,bool) [tied_overload] Sink.Put(string,int,string) [tied_overload]"
	if got := linksOf(t, store, "method:app/Use.cs#Use.Run(Sink,string,int)", parse.EdgeCalls); got != want {
		t.Errorf("calls %q, want %q", got, want)
	}
}
