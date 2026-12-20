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

// Mesh bench task cs-callers: `_orders.PlaceOrder()` through a field typed as
// the interface, and `service.PlaceOrder()` through `var service = new
// OrderService(...)`, resolved to nothing because two methods share the name.
func TestIndexerCSharpCallsThroughTypedReceivers(t *testing.T) {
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
	write("src/IOrderService.cs", `namespace Shop {
public interface IOrderService { Order PlaceOrder(string c); void Save(); }
}`)
	write("src/OrderService.cs", `namespace Shop {
public class OrderService : IOrderService {
    public Order PlaceOrder(string c) { return null; }
    public void Save() {}
}
public class Audit { public void Save() {} public void Save(int x) {} }
}`)
	write("src/OrdersController.cs", `namespace Shop {
public class OrdersController {
    private readonly IOrderService _orders;
    public IOrderService Orders { get; }
    public Audit Log;
    public OrdersController(IOrderService orders) { _orders = orders; }
    public Order Create(string c) { return _orders.PlaceOrder(c); }
    public void ViaThis() { this._orders.Save(); }
    public void ViaProp() { Orders.Save(); }
    public void Overloaded() { Log.Save(); }
    public void Param(IOrderService svc) { svc.PlaceOrder("x"); }
    public void Lambda(IOrderService svc) { Run((Audit svc) => 1); svc.Save(); }
    void Run(System.Func<Audit, int> f) {}
}
public class Primary(IOrderService repo) {
    public void Go() { repo.Save(); }
}
}`)
	write("tests/OrderServiceTests.cs", `namespace Shop.Tests {
public class OrderServiceTests {
    public void Places() {
        var service = new OrderService();
        service.PlaceOrder("c1");
        IOrderService typed = Make();
        typed.Save();
        var cast = (OrderService)Make();
        cast.Save();
        var unknown = Make();
        unknown.Save();
    }
    IOrderService Make() { return null; }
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
		out, err := store.OutEdges(id, "calls")
		if err != nil {
			t.Fatal(err)
		}
		var to []string
		for _, e := range out {
			to = append(to, string(e.To))
		}
		sort.Strings(to)
		return strings.Join(to, ",")
	}
	const (
		ifPlace   = "method:src/IOrderService.cs#IOrderService.PlaceOrder(string)"
		ifSave    = "method:src/IOrderService.cs#IOrderService.Save()"
		implPlace = "method:src/OrderService.cs#OrderService.PlaceOrder(string)"
		implSave  = "method:src/OrderService.cs#OrderService.Save()"
		ctl       = "method:src/OrdersController.cs#OrdersController."
		test      = "method:tests/OrderServiceTests.cs#OrderServiceTests."
	)
	for _, c := range []struct {
		caller graph.NodeID
		want   string
	}{
		{ctl + "Create(string)", ifPlace + "," + implPlace},       // field typed as the interface, and its implementation
		{ctl + "ViaThis()", ifSave + "," + implSave},              // this.field
		{ctl + "ViaProp()", ifSave + "," + implSave},              // property
		{ctl + "Param(IOrderService)", ifPlace + "," + implPlace}, // parameter
		// A lambda parameter named like the method's does not shadow it.
		{ctl + "Lambda(IOrderService)", ifSave + "," + implSave + ",method:src/OrdersController.cs#OrdersController.Run(System.Func<Audit,int>)"},
		{"method:src/OrdersController.cs#Primary.Go()", ifSave + "," + implSave}, // primary constructor parameter
		// Audit declares two Save overloads: the empty argument list picks Save().
		{ctl + "Overloaded()", "method:src/OrderService.cs#Audit.Save()"},
	} {
		if got := calls(c.caller); got != c.want {
			t.Errorf("%s calls\n got %s\nwant %s", c.caller, got, c.want)
		}
	}
	// var x = new T(), T x = ..., var x = (T)y, and `var x = Make()` through
	// Make's return type.
	got := calls(test + "Places()")
	if strings.Contains(got, "symbol:unknown.Save") {
		t.Errorf("Places() calls %s: unknown.Save should resolve through Make()", got)
	}
	for _, want := range []string{implPlace, ifSave, implSave} {
		if !strings.Contains(","+got+",", ","+want+",") {
			t.Errorf("Places() calls %s, missing %s", got, want)
		}
	}
}

// A call through `?.` resolves like the same call through `.`: before, the
// callee was named `x?.Save` and never matched a method.
func TestIndexerCSharpNullConditionalCalls(t *testing.T) {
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
	write("src/Repo.cs", `namespace Shop {
public class Repo { public void Save() {} public Items First() { return null; } public Items Items { get; } public System.Threading.Tasks.Task<int> CountAsync() { return null; } }
public class Items { public void Find(int id) {} }
public class Audit { public void Save() {} }
}`)
	write("src/Service.cs", `namespace Shop {
public class Service {
    private readonly Repo _repo;
    public Audit Log;
    public void Field() { _repo?.Save(); }
    public void ViaThis() { this._repo?.Save(); }
    public void Param(Repo r) { r?.Save(); }
    public void Local() { var r = new Repo(); r?.Save(); }
    public void Chain() { _repo?.Items?.Find(1); }
    public void Mixed() { _repo?.Items.Find(2); }
    public async System.Threading.Tasks.Task Awaited() { await _repo?.CountAsync(); }
    public void Other() { Log?.Save(); }
    public void Returned() { var it = _repo?.First(); it.Find(3); }
}
}`)
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	calls := func(id graph.NodeID) string {
		t.Helper()
		out, err := store.OutEdges(id, "calls")
		if err != nil {
			t.Fatal(err)
		}
		var to []string
		for _, e := range out {
			to = append(to, string(e.To))
		}
		sort.Strings(to)
		return strings.Join(to, ",")
	}
	const (
		svc   = "method:src/Service.cs#Service."
		save  = "method:src/Repo.cs#Repo.Save()"
		find  = "method:src/Repo.cs#Items.Find(int)"
		count = "method:src/Repo.cs#Repo.CountAsync()"
	)
	for _, c := range []struct {
		caller graph.NodeID
		want   string
	}{
		{svc + "Field()", save},
		{svc + "ViaThis()", save},
		{svc + "Param(Repo)", save},
		{svc + "Local()", save},
		{svc + "Chain()", find},
		{svc + "Mixed()", find},
		{svc + "Awaited()", count},
		{svc + "Other()", "method:src/Repo.cs#Audit.Save()"},
		// `var it = _repo?.First()` is typed from First's return type.
		{svc + "Returned()", find + ",method:src/Repo.cs#Repo.First()"},
	} {
		if got := calls(c.caller); got != c.want {
			t.Errorf("%s calls\n got %s\nwant %s", c.caller, got, c.want)
		}
	}
}
