package index_test

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// Same-named C# types, as in eShop: a domain Order and a read-model Order,
// both brought in by global usings. A file that also says
// `using ...Domain.Orders;` means the domain one; a file in the read-model
// namespace, or with `using Order = ...Queries.Order;`, means the read model.
const (
	csDomainOrder = `namespace Shop.Domain.Orders;
public class Order { public static Order NewDraft() => new Order(); }
`
	csReadOrder = `namespace Shop.Api.Queries;
public record Order { public int Id { get; init; } }
`
	csGlobalUsings = `global using Shop.Api.Queries;
global using Shop.Domain.Orders;
`
	csCreateHandler = `namespace Shop.Api.Commands;

using Shop.Domain.Orders;

public class CreateHandler
{
    public void Handle() { var order = new Order(); }
    public static Order Draft() => Order.NewDraft();
}
`
	csOrderQueries = `namespace Shop.Api.Queries;

public class OrderQueries
{
    public Order Get(int id) => new Order();
}
`
	// A using at the top of the file ranks with the global usings, so this
	// file sees both Orders at one rank (eShop's WebApp Extensions.cs, whose
	// `using eShop.Basket.API.Grpc;` names its own generated gRPC code): the
	// member keeps its own type.
	csTopUsing = `using Shop.Domain.Orders;

public static class Setup
{
    public static void Register(Order o) { }
}
`
	csOrdersApi = `using Order = Shop.Api.Queries.Order;

public static class OrdersApi
{
    public static Order GetOrder(int id) => null;
}
`
)

func edgeTargets(t *testing.T, s graph.Store, from graph.NodeID, typ graph.EdgeType) map[graph.NodeID]bool {
	t.Helper()
	out, err := s.OutEdges(from, typ)
	if err != nil {
		t.Fatal(err)
	}
	got := map[graph.NodeID]bool{}
	for _, e := range out {
		got[e.To] = true
	}
	return got
}

// One repository: both Orders are in the member's own index.
func TestCSharpSameNameTypesByUsingScope(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "Domain/Order.cs", csDomainOrder)
	writeFile(t, root, "Api/Queries/OrderViewModel.cs", csReadOrder)
	writeFile(t, root, "Api/GlobalUsings.cs", csGlobalUsings)
	writeFile(t, root, "Api/Commands/CreateHandler.cs", csCreateHandler)
	writeFile(t, root, "Api/Queries/OrderQueries.cs", csOrderQueries)
	writeFile(t, root, "Api/OrdersApi.cs", csOrdersApi)
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2, Repo: "shop"}); err != nil {
		t.Fatal(err)
	}
	const (
		domain = graph.NodeID("type:Domain/Order.cs#Order")
		read   = graph.NodeID("type:Api/Queries/OrderViewModel.cs#Order")
	)
	for _, c := range []struct {
		from      graph.NodeID
		want, not graph.NodeID
	}{
		{"method:Api/Commands/CreateHandler.cs#CreateHandler.Handle()", domain, read},
		{"method:Api/Commands/CreateHandler.cs#CreateHandler.Draft()", domain, read},
		{"method:Api/Queries/OrderQueries.cs#OrderQueries.Get(int)", read, domain},
		{"method:Api/OrdersApi.cs#OrdersApi.GetOrder(int)", read, domain},
	} {
		got := edgeTargets(t, store, c.from, parse.EdgeReferences)
		if !got[c.want] || got[c.not] {
			t.Errorf("%s references %v, want %s and not %s", c.from, got, c.want, c.not)
		}
	}
}

// Workspace: the read model's member links its own Order; the workspace
// pass moves the edge to the domain member's Order where the file's using
// directive outranks the global using.
func TestLinkWorkspaceTypesPrefersUsingOverOwnSameNameType(t *testing.T) {
	domainRoot, apiRoot := t.TempDir(), t.TempDir()
	writeFile(t, domainRoot, "Order.cs", csDomainOrder)
	writeFile(t, apiRoot, "Queries/OrderViewModel.cs", csReadOrder)
	writeFile(t, apiRoot, "GlobalUsings.cs", csGlobalUsings)
	writeFile(t, apiRoot, "Commands/CreateHandler.cs", csCreateHandler)
	writeFile(t, apiRoot, "Queries/OrderQueries.cs", csOrderQueries)
	writeFile(t, apiRoot, "OrdersApi.cs", csOrdersApi)
	writeFile(t, apiRoot, "Setup.cs", csTopUsing)
	var members []index.WorkspaceMember
	for _, m := range []struct{ name, root string }{{"domain", domainRoot}, {"api", apiRoot}} {
		s := memory.New()
		if _, err := index.New(s).Run(m.root, index.Options{Repo: m.name}); err != nil {
			t.Fatal(err)
		}
		members = append(members, index.WorkspaceMember{Name: m.name, Store: s})
	}
	api := members[1].Store
	overlay := memory.New()
	for run := 0; run < 2; run++ { // a rerun gives the same edges
		if _, err := index.LinkWorkspaceTypes(members, overlay); err != nil {
			t.Fatal(err)
		}
		const (
			read   = graph.NodeID("type:Queries/OrderViewModel.cs#Order")
			domain = graph.NodeID("repo://domain/Order.cs#type:Order")
		)
		handle := graph.NodeID("method:Commands/CreateHandler.cs#CreateHandler.Handle()")
		if got := edgeTargets(t, api, handle, parse.EdgeReferences); got[read] {
			t.Errorf("run %d: Handle still references the read-model Order: %v", run, got)
		}
		overlayOut := edgeTargets(t, overlay, "repo://api/Commands/CreateHandler.cs#method:CreateHandler.Handle()", parse.EdgeReferences)
		if !overlayOut[domain] {
			t.Errorf("run %d: no overlay edge Handle -> domain Order: %v", run, overlayOut)
		}
		for _, keep := range []graph.NodeID{
			"method:Queries/OrderQueries.cs#OrderQueries.Get(int)",
			"method:OrdersApi.cs#OrdersApi.GetOrder(int)",
			"method:Setup.cs#Setup.Register(Order)",
		} {
			if got := edgeTargets(t, api, keep, parse.EdgeReferences); !got[read] {
				t.Errorf("run %d: %s lost its read-model Order edge: %v", run, keep, got)
			}
		}
	}
}

// Without a repo:// URI the user gets no overlay edge, so it keeps its own.
func TestLinkWorkspaceTypesKeepsOwnEdgeWithoutURI(t *testing.T) {
	domainRoot, apiRoot := t.TempDir(), t.TempDir()
	writeFile(t, domainRoot, "Order.cs", csDomainOrder)
	writeFile(t, apiRoot, "Queries/OrderViewModel.cs", csReadOrder)
	writeFile(t, apiRoot, "GlobalUsings.cs", csGlobalUsings)
	writeFile(t, apiRoot, "Commands/CreateHandler.cs", csCreateHandler)
	var members []index.WorkspaceMember
	for _, m := range []struct{ name, root string }{{"domain", domainRoot}, {"api", apiRoot}} {
		s := memory.New()
		if _, err := index.New(s).Run(m.root, index.Options{Repo: m.name}); err != nil {
			t.Fatal(err)
		}
		members = append(members, index.WorkspaceMember{Name: m.name, Store: s})
	}
	api := members[1].Store
	handle := graph.NodeID("method:Commands/CreateHandler.cs#CreateHandler.Handle()")
	n, err := api.GetNode(handle)
	if err != nil {
		t.Fatal(err)
	}
	delete(n.Props, "repo_uri")
	if err := api.PutNode(n); err != nil {
		t.Fatal(err)
	}
	if _, err := index.LinkWorkspaceTypes(members, memory.New()); err != nil {
		t.Fatal(err)
	}
	if got := edgeTargets(t, api, handle, parse.EdgeReferences); !got["type:Queries/OrderViewModel.cs#Order"] {
		t.Fatalf("edge dropped with no overlay replacement: %v", got)
	}
}
