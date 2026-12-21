package index_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// C# members hidden with `new` (or by a same-signature method under a
// non-virtual one) get no dispatch edges; `var x = Factory()` locals take the
// factory's return type; overloaded methods resolve by argument list.
func TestIndexerCSharpHidingFactoriesOverloads(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("src/Hiding.cs", `namespace Shop {
public class Base { public virtual void Run() {} public void Plain() {} }
public class Over : Base { public override void Run() {} }
public class Hider : Base { public new void Run() {} public void Plain() {} }
public class UnderHider : Hider { public override void Run() {} }
public class Sealer : Base { public sealed override void Run() {} }
public class UnderSealer : Sealer { public new void Run() {} }
public class NewVirtual : Base { public new virtual void Run() {} }

public interface IJob { void Exec(); }
public class Job : IJob { public void Exec() {} }
public class HiddenJob : Job { public new void Exec() {} }
public class ReJob : Job, IJob { public new void Exec() {} }
public class VJob : IJob { public virtual void Exec() {} }
public class SubVJob : VJob { public override void Exec() {} }
public interface ZJob : IJob {}
public class DiamondJob : Job, ZJob { public new void Exec() {} }

public class HidingUser {
    public void ViaBase(Base b) { b.Run(); }
    public void ViaPlain(Base b) { b.Plain(); }
    public void ViaJob(IJob j) { j.Exec(); }
}
}`)
	write("src/Factories.cs", `using System.Threading.Tasks;
namespace Shop {
public class Order { public void Ship() {} public Line Next() { return null; } }
public class Line { public void Price() {} }
public class OrderFactory {
    public static Order Create() { return null; }
    public Task<Order> LoadAsync(int id) { return null; }
    public T Make<T>() { return default; }
}
public class FactoryUser {
    private readonly OrderFactory _factory;
    Order Build() { return null; }
    public async Task Use() {
        var a = OrderFactory.Create();
        a.Ship();
        var b = Build();
        var line = b.Next();
        line.Price();
        var c = await _factory.LoadAsync(1);
        c.Ship();
        var t = _factory.LoadAsync(2);
        t.Wait();
    }
}
}`)
	write("src/Overloads.cs", `namespace Shop {
public class Customer {}
public class VipCustomer : Customer {}
public class Repo {
    public void Get(int id) {}
    public void Get(string name) {}
    public void Get(Customer c) {}
    public void Find(Order o) {}
    public void Find(Customer c) {}
    public void Save() {}
    public void Save(Order o, bool flush = false) {}
    public void Log(string m) {}
    public void Log(string m, params object[] args) {}
}
public interface IStore { void Put(int n); void Put(string s); }
public class Store : IStore { public void Put(int n) {} public void Put(string s) {} }
public class OverloadUser {
    private readonly Repo _repo;
    private readonly IStore _store;
    public void ByLiteral() { _repo.Get(42); _repo.Get("bob"); }
    public void ByLocal(VipCustomer v) { _repo.Get(v); }
    public void ByArity(Order o) { _repo.Save(); _repo.Save(o); _repo.Save(o, true); }
    public void Ambiguous() { _repo.Find(null); }
    public void Params() { _repo.Log("a", 1, 2); }
    public void Dispatch() { _store.Put(3); }
}
public class SelfOverloads {
    void Add(int x) {}
    void Add(string s) {}
    public void Go() { Add(1); this.Add("x"); }
}
}`)

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	calls := func(id graph.NodeID) string {
		t.Helper()
		if _, err := store.GetNode(id); err != nil {
			t.Fatalf("node %s: %v", id, err)
		}
		es, err := store.OutEdges(id, "calls")
		if err != nil {
			t.Fatal(err)
		}
		var to []string
		for _, e := range es {
			s := string(e.To)
			if e.Props["dispatch"] != "" {
				s += " (impl)"
			}
			to = append(to, s)
		}
		sort.Strings(to)
		return strings.Join(to, "\n")
	}
	j := func(xs ...string) string { sort.Strings(xs); return strings.Join(xs, "\n") }
	const (
		h = "method:src/Hiding.cs#"
		f = "method:src/Factories.cs#"
		o = "method:src/Overloads.cs#"
	)
	for _, c := range []struct {
		caller graph.NodeID
		want   string
	}{
		// Over overrides; Hider hides (and UnderHider overrides Hider's slot);
		// Sealer's sealed override counts, UnderSealer's `new` does not;
		// `new virtual` starts a new slot.
		{h + "HidingUser.ViaBase(Base)", j(h+"Base.Run()", h+"Over.Run() (impl)", h+"Sealer.Run() (impl)")},
		// A non-virtual method dispatches nowhere.
		{h + "HidingUser.ViaPlain(Base)", j(h + "Base.Plain()")},
		// Job implements; HiddenJob hides; ReJob lists IJob again and
		// re-implements; SubVJob overrides VJob's virtual implementation.
		// DiamondJob hides Job.Exec but re-implements through ZJob : IJob (walked after Job),
		// whichever path the walk reaches it by first.
		{h + "HidingUser.ViaJob(IJob)", j(h+"IJob.Exec()", h+"DiamondJob.Exec() (impl)", h+"Job.Exec() (impl)", h+"ReJob.Exec() (impl)", h+"SubVJob.Exec() (impl)", h+"VJob.Exec() (impl)")},
		// Static factory, own-type factory, a factory-typed local's factory,
		// an awaited Task<T>; an un-awaited Task is not an Order.
		{f + "FactoryUser.Use()", j(f+"OrderFactory.Create()", f+"Order.Ship()", f+"FactoryUser.Build()", f+"Order.Next()", f+"Line.Price()", f+"OrderFactory.LoadAsync(int)", "symbol:t.Wait")},
		{o + "OverloadUser.ByLiteral()", j(o+"Repo.Get(int)", o+"Repo.Get(string)")},
		// A subtype argument picks the base-typed parameter.
		{o + "OverloadUser.ByLocal(VipCustomer)", j(o + "Repo.Get(Customer)")},
		// Optional parameter: Save(o) and Save(o, true) both reach Save(Order,bool).
		{o + "OverloadUser.ByArity(Order)", j(o+"Repo.Save()", o+"Repo.Save(Order,bool)")},
		// null fits both Find overloads equally: linked to each, marked
		// tied_overload (ADR-012; csharp_generics_test.go checks the mark).
		{o + "OverloadUser.Ambiguous()", j(o+"Repo.Find(Customer)", o+"Repo.Find(Order)")},
		{o + "OverloadUser.Params()", j(o + "Repo.Log(string,object[])")},
		// The overload picked on the interface also picks the implementation.
		{o + "OverloadUser.Dispatch()", j(o+"IStore.Put(int)", o+"Store.Put(int) (impl)")},
		{o + "SelfOverloads.Go()", j(o+"SelfOverloads.Add(int)", o+"SelfOverloads.Add(string)")},
	} {
		if got := calls(c.caller); got != c.want {
			t.Errorf("%s calls\n got:\n%s\nwant:\n%s", c.caller, got, c.want)
		}
	}
}
