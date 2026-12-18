package index_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// A C# call through an interface or base type also reaches the overrides and
// implementations on types that inherit it, labelled as dispatch; fields and
// methods declared on a base type resolve.
func TestIndexerCSharpDispatchAndBaseReceivers(t *testing.T) {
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
	write("src/Contracts.cs", `namespace Shop {
public interface IOrderService { Order PlaceOrder(string c); void Save(); }
public interface IRepository<T> { void Add(T item); }
public abstract class Notifier { public abstract void Send(string m); public void Log() {} }
}`)
	write("src/Impl.cs", `namespace Shop {
public class OrderService : IOrderService {
    public Order PlaceOrder(string c) { return null; }
    public void Save() {}
    public void Save(int n) {}
}
public class AuditedOrderService : OrderService {
    public new Order PlaceOrder(string c) { return null; }
}
public class OrderRepository : IRepository<Order> { public void Add(Order item) {} }
public class EmailNotifier : Notifier { public override void Send(string m) {} }
public class SmsNotifier : Notifier { public override void Send(string m) {} }
}`)
	write("src/Controllers.cs", `namespace Shop {
public class BaseController {
    protected readonly IOrderService _orders;
    protected Notifier Notify { get; }
}
public class OrdersController : BaseController {
    public void Create() { _orders.PlaceOrder("c"); }
    public void SaveOne() { _orders.Save(); }
    public void Ping() { Notify.Send("hi"); }
    public void LogIt() { Notify.Log(); }
    public void Direct(OrderService s, IOrderService i) { i.PlaceOrder("a"); s.PlaceOrder("b"); }
    public void Repo(IRepository<Order> r) { r.Add(null); }
}
public class EmailNotifierUser {
    public void Use(EmailNotifier e) { e.Log(); }
}
}`)
	// A test double implements the interface: test callers reach it,
	// production callers do not.
	write("tests/Fakes.cs", `namespace Shop.Tests {
public class FakeOrderService : IOrderService {
    public Order PlaceOrder(string? c) { return null; }
    public void Save() {}
}
public class ControllerTests { public void Run(IOrderService s) { s.Save(); } }
}`)
	// A hub interface with more implementations than the cap.
	var hub strings.Builder
	hub.WriteString("namespace Hub {\npublic interface IHandler { void Handle(); }\n")
	for i := 0; i < 17; i++ {
		fmt.Fprintf(&hub, "public class H%d : IHandler { public void Handle() {} }\n", i)
	}
	hub.WriteString("public class Bus { public void Run(IHandler h) { h.Handle(); } }\n}")
	write("src/Hub.cs", hub.String())

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	type out struct{ to, via string }
	calls := func(id graph.NodeID) []out {
		t.Helper()
		if _, err := store.GetNode(id); err != nil {
			t.Fatalf("node %s: %v", id, err)
		}
		es, err := store.OutEdges(id, "calls")
		if err != nil {
			t.Fatal(err)
		}
		var o []out
		for _, e := range es {
			via := ""
			if e.Props["dispatch"] != "" {
				via = e.Props["via"]
				if e.Props["dispatch"] != "implementation" || via == "" {
					t.Errorf("%s -> %s: dispatch=%q via=%q", id, e.To, e.Props["dispatch"], via)
				}
			}
			o = append(o, out{string(e.To), via})
		}
		sort.Slice(o, func(i, j int) bool { return o[i].to < o[j].to })
		return o
	}
	const (
		ctl  = "method:src/Controllers.cs#OrdersController."
		ifP  = "method:src/Contracts.cs#IOrderService.PlaceOrder(string)"
		ifS  = "method:src/Contracts.cs#IOrderService.Save()"
		impP = "method:src/Impl.cs#OrderService.PlaceOrder(string)"
		audP = "method:src/Impl.cs#AuditedOrderService.PlaceOrder(string)"
		impS = "method:src/Impl.cs#OrderService.Save()"
		send = "method:src/Contracts.cs#Notifier.Send(string)"
		log  = "method:src/Contracts.cs#Notifier.Log()"
	)
	for _, c := range []struct {
		caller graph.NodeID
		want   []out
	}{
		// Field declared on the base controller; the interface method plus
		// both implementations (transitively through OrderService).
		{ctl + "Create()", []out{{ifP, ""}, {audP, ifP}, {impP, ifP}}},
		// OrderService overloads Save: the parameter list picks Save(), not Save(int).
		{ctl + "SaveOne()", []out{{ifS, ""}, {impS, ifS}}},
		// Abstract base method through an inherited property.
		{ctl + "Ping()", []out{{send, ""}, {"method:src/Impl.cs#EmailNotifier.Send(string)", send}, {"method:src/Impl.cs#SmsNotifier.Send(string)", send}}},
		// Non-overridden base method: no dispatch edges.
		{ctl + "LogIt()", []out{{log, ""}}},
		// A direct call keeps its plain edge even when another call dispatches
		// to it. AuditedOrderService hides PlaceOrder with `new`, which the
		// index does not see: a known false dispatch edge.
		{ctl + "Direct(OrderService,IOrderService)", []out{{ifP, ""}, {audP, ifP}, {impP, ""}}},
		// Generic interface: Add(T) is implemented as Add(Order).
		{ctl + "Repo(IRepository<Order>)", []out{{"method:src/Contracts.cs#IRepository.Add(T)", ""}, {"method:src/Impl.cs#OrderRepository.Add(Order)", "method:src/Contracts.cs#IRepository.Add(T)"}}},
		// Method declared on the base type of the receiver's type.
		{"method:src/Controllers.cs#EmailNotifierUser.Use(EmailNotifier)", []out{{log, ""}}},
		{"method:tests/Fakes.cs#ControllerTests.Run(IOrderService)", []out{{ifS, ""}, {impS, ifS}, {"method:tests/Fakes.cs#FakeOrderService.Save()", ifS}}},
		// Over the cap: the interface method only.
		{"method:src/Hub.cs#Bus.Run(IHandler)", []out{{"method:src/Hub.cs#IHandler.Handle()", ""}}},
	} {
		got := calls(c.caller)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s calls\n got %v\nwant %v", c.caller, got, c.want)
		}
	}

	// affected on an implementation reaches the controller, labelled calls_impl.
	res, err := rank.Affected(store, impP, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range res.Files {
		for _, s := range f.Symbols {
			if s.ID == ctl+"Create()" {
				found = true
				if s.Edge != rank.EdgeCallsImpl {
					t.Errorf("Create reached through %q, want %q", s.Edge, rank.EdgeCallsImpl)
				}
			}
		}
	}
	if !found {
		t.Errorf("affected %s misses OrdersController.Create: %+v", impP, res.Files)
	}
}
