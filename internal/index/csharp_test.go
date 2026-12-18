package index_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// The v0.5.2 tester report: on a C# service, affected IOrderService returned
// 0 files and OrdersController was ambiguous with its own constructor.
func TestIndexerCSharpTypeEdgesAndAffected(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "fixtures", "csharp", "orders")
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	has := func(from, to graph.NodeID, typ graph.EdgeType) bool {
		out, err := store.OutEdges(from, typ)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range out {
			if e.To == to {
				return true
			}
		}
		return false
	}
	const (
		iface = graph.NodeID("type:src/Orders/IOrderService.cs#IOrderService")
		impl  = graph.NodeID("type:src/Orders/OrderService.cs#OrderService")
		base  = graph.NodeID("type:src/Orders/Order.cs#BaseService")
		order = graph.NodeID("type:src/Orders/Order.cs#Order")
	)
	for _, c := range []struct {
		from, to graph.NodeID
		typ      graph.EdgeType
	}{
		{impl, iface, parse.EdgeInherits},
		{impl, base, parse.EdgeInherits},
		// Constructor injection and a property type.
		{"method:src/Orders/OrdersController.cs#OrdersController.OrdersController(IOrderService)", iface, parse.EdgeReferences},
		{"type:src/Orders/OrdersController.cs#OrdersController", iface, parse.EdgeReferences},
		// AddScoped<IOrderService, OrderService>() in top-level statements.
		{"module:src/Program.cs", iface, parse.EdgeReferences},
		{"module:src/Program.cs", impl, parse.EdgeReferences},
		// new Mock<IOrderService>() and typeof(Order) in a test.
		{"method:tests/OrdersControllerTests.cs#OrdersControllerTests.Shows()", iface, parse.EdgeReferences},
		{"method:tests/OrdersControllerTests.cs#OrdersControllerTests.Shows()", order, parse.EdgeReferences},
		// Return types, including an interface member without a body.
		{"method:src/Orders/IOrderService.cs#IOrderService.Get(int)", order, parse.EdgeReferences},
		{"method:src/Orders/OrdersController.cs#OrdersController.Show(int)", order, parse.EdgeReferences},
	} {
		if !has(c.from, c.to, c.typ) {
			t.Errorf("missing %s edge %s -> %s", c.typ, c.from, c.to)
		}
	}

	seed, err := rank.ResolveSeed(store, "IOrderService")
	if err != nil {
		t.Fatal(err)
	}
	aff, err := rank.Affected(store, seed, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range aff.Files {
		paths = append(paths, f.Path)
	}
	want := "src/Orders/OrderService.cs,src/Orders/OrdersController.cs,src/Program.cs,tests/OrdersControllerTests.cs"
	if got := strings.Join(paths, ","); got != want {
		t.Fatalf("affected IOrderService = %s\n want %s", got, want)
	}

	// A class with a constructor resolves to the class, not "ambiguous".
	if got, err := rank.ResolveSeed(store, "OrdersController"); err != nil || got != "type:src/Orders/OrdersController.cs#OrdersController" {
		t.Fatalf("ResolveSeed(OrdersController) = %q, %v", got, err)
	}
}
