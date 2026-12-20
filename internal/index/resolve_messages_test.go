package index_test

import (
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

// MediatR: Send and Publish link to the Handle method of the class that
// handles the message type, including a request wrapped in a generic
// IdentifiedCommand<T, R> whose base handler forwards the inner command.
func TestIndexerCSharpMediatR(t *testing.T) {
	store := memory.New()
	if _, err := index.New(store).Run("../../testdata/fixtures/csharp/messaging", index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	triggers := func(from string) []string {
		t.Helper()
		es, err := store.OutEdges(graph.NodeID(from), "triggers")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es {
			out = append(out, string(e.To)+" ["+e.Props["event"]+" "+e.Props["via"]+"]")
		}
		sort.Strings(out)
		return out
	}
	const (
		createIdentified = "type:Handlers.cs#CreateOrderIdentifiedCommandHandler"
		createHandle     = "method:Handlers.cs#CreateOrderCommandHandler.Handle(CreateOrderCommand,CancellationToken)"
		cancelHandle     = "method:Handlers.cs#CancelOrderCommandHandler.Handle(CancelOrderCommand,CancellationToken)"
	)
	cases := []struct {
		from string
		want []string
	}{
		{"method:OrdersApi.cs#OrdersApi.CreateOrder(string,System.Guid)", []string{createIdentified + " [IdentifiedCommand<CreateOrderCommand,bool> send]"}},
		{createIdentified, []string{createHandle + " [CreateOrderCommand send:inherited]"}},
		{"method:OrdersApi.cs#OrdersApi.CancelOrder(CancelOrderCommand)", []string{cancelHandle + " [CancelOrderCommand send]"}},
		{"method:OrdersApi.cs#OrdersApi.CancelInline(int)", []string{cancelHandle + " [CancelOrderCommand send]"}},
		{createHandle, []string{
			"method:Handlers.cs#AuditOnOrderPlaced.Handle(OrderPlacedNotification,CancellationToken) [OrderPlacedNotification publish]",
			"method:Handlers.cs#EmailOnOrderPlaced.Handle(OrderPlacedNotification,CancellationToken) [OrderPlacedNotification publish]",
		}},
		// The open generic base sends T: no handler, no edge.
		{"method:Handlers.cs#IdentifiedCommandHandler.Handle(IdentifiedCommand<T,R>,CancellationToken)", nil},
	}
	for _, c := range cases {
		if got := triggers(c.from); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("triggers from %s:\n got %q\nwant %q", c.from, got, c.want)
		}
	}

	// dependencies follows the chain from the endpoint method to the
	// inner command's handler.
	res, err := rank.Dependencies(store, "method:OrdersApi.cs#OrdersApi.CreateOrder(string,System.Guid)", 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range res.Files {
		for _, s := range f.Symbols {
			if string(s.ID) == createHandle && s.Edge == "triggers" {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("dependencies CreateOrder --depth 2 does not reach %s: %+v", createHandle, res.Files)
	}
}

// In a workspace, a notification published in one member reaches handlers in
// another; a request handled in the sender's own member stays there.
func TestLinkWorkspaceMessages(t *testing.T) {
	domain, api := t.TempDir(), t.TempDir()
	writeFile(t, domain, "Order.cs", `namespace Shop.Domain;
public record OrderShipped(int Id) : INotification;
public record Ping() : IRequest<bool>;
public class Order {
    private readonly IMediator _m;
    public void Ship() { _m.Publish(new OrderShipped(1)); }
    public void PingIt() { _m.Send(new Ping()); }
}
public class LocalPing : IRequestHandler<Ping, bool> { public Task<bool> Handle(Ping p, CancellationToken c) => null; }`)
	writeFile(t, api, "Handlers.cs", `namespace Shop.Api;
public class NotifyBuyer : INotificationHandler<OrderShipped> { public Task Handle(OrderShipped e, CancellationToken c) => null; }
public class RemotePing : IRequestHandler<Ping, bool> { public Task<bool> Handle(Ping p, CancellationToken c) => null; }`)

	var members []index.WorkspaceMember
	for _, m := range []struct{ name, root string }{{"domain", domain}, {"api", api}} {
		s := memory.New()
		if _, err := index.New(s).Run(m.root, index.Options{Repo: m.name}); err != nil {
			t.Fatal(err)
		}
		members = append(members, index.WorkspaceMember{Name: m.name, Store: s})
	}
	overlay := memory.New()
	n, err := index.LinkWorkspaceMessages(members, overlay)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("cross-member message edges = %d, want 1", n)
	}
	es, err := overlay.OutEdges("repo://domain/Order.cs#method:Order.Ship()", "triggers")
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 1 || es[0].To != "repo://api/Handlers.cs#method:NotifyBuyer.Handle(OrderShipped,CancellationToken)" {
		t.Errorf("Ship triggers %+v", es)
	}
	local, err := members[0].Store.OutEdges("method:Order.cs#Order.PingIt()", "triggers")
	if err != nil {
		t.Fatal(err)
	}
	if len(local) != 1 || local[0].To != "method:Order.cs#LocalPing.Handle(Ping,CancellationToken)" {
		t.Errorf("PingIt triggers %+v", local)
	}
}

// Event bus: building an integration event publishes it to handlers in other
// members, found by IIntegrationEventHandler<T> or AddSubscription<T, H>();
// each member declares its own copy of the event type. Constructing a
// request does not link it.
func TestLinkWorkspaceEventBus(t *testing.T) {
	ordering, catalog, webapp := t.TempDir(), t.TempDir(), t.TempDir()
	writeFile(t, ordering, "Events.cs", `namespace Ordering;
public record OrderPaidIntegrationEvent(int OrderId) : IntegrationEvent;
public record ShipCommand(int OrderId) : IRequest<bool>;
public class PaidHandler {
    private readonly IOrderingIntegrationEventService _events;
    public async Task Handle(int id) {
        var evt = new OrderPaidIntegrationEvent(id);
        await _events.AddAndSaveEventAsync(evt);
        var cmd = new ShipCommand(id);
    }
}`)
	writeFile(t, catalog, "Handlers.cs", `namespace Catalog;
public record OrderPaidIntegrationEvent(int OrderId) : IntegrationEvent;
public class OrderPaidHandler : IIntegrationEventHandler<OrderPaidIntegrationEvent> {
    public Task Handle(OrderPaidIntegrationEvent e) => Task.CompletedTask;
}
public class ShipHandler : IRequestHandler<ShipCommand, bool> {
    public Task<bool> Handle(ShipCommand c, CancellationToken t) => null;
}`)
	writeFile(t, webapp, "Program.cs", `builder.AddEventBus("bus")
    .AddSubscription<OrderPaidIntegrationEvent, OrderPaidUiHandler>();`)
	writeFile(t, webapp, "OrderPaidUiHandler.cs", `namespace WebApp;
public record OrderPaidIntegrationEvent(int OrderId) : IntegrationEvent;
public class OrderPaidUiHandler {
    public Task Handle(OrderPaidIntegrationEvent e) => Task.CompletedTask;
}`)

	var members []index.WorkspaceMember
	for _, m := range []struct{ name, root string }{{"ordering", ordering}, {"catalog", catalog}, {"webapp", webapp}} {
		s := memory.New()
		if _, err := index.New(s).Run(m.root, index.Options{Repo: m.name}); err != nil {
			t.Fatal(err)
		}
		members = append(members, index.WorkspaceMember{Name: m.name, Store: s})
	}
	overlay := memory.New()
	if _, err := index.LinkWorkspaceMessages(members, overlay); err != nil {
		t.Fatal(err)
	}
	es, err := overlay.OutEdges("repo://ordering/Events.cs#method:PaidHandler.Handle(int)", "triggers")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range es {
		got = append(got, string(e.To)+" "+e.Props["via"])
	}
	sort.Strings(got)
	want := []string{
		"repo://catalog/Handlers.cs#method:OrderPaidHandler.Handle(OrderPaidIntegrationEvent) new",
		"repo://webapp/OrderPaidUiHandler.cs#method:OrderPaidUiHandler.Handle(OrderPaidIntegrationEvent) new",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("PaidHandler.Handle triggers\n got %q\nwant %q", got, want)
	}
	// affected on the publisher's event type lists the remote handlers.
	in, err := overlay.InEdges("repo://ordering/Events.cs#type:OrderPaidIntegrationEvent", "references")
	if err != nil {
		t.Fatal(err)
	}
	if len(in) != 2 {
		t.Errorf("references to ordering's OrderPaidIntegrationEvent = %+v, want the 2 handlers", in)
	}
}

// Sends match handler kind: Send reaches request handlers only, Publish
// reaches notification handlers only. A local INotificationHandler<Ping>
// must not capture a Send whose request handler is in another member.
func TestLinkWorkspaceMessagesByKind(t *testing.T) {
	app, handlers := t.TempDir(), t.TempDir()
	writeFile(t, app, "App.cs", `namespace App;
public record Ping() : IRequest<bool>, INotification;
public class Pinger {
    private readonly IMediator _m;
    public void SendIt() { _m.Send(new Ping()); }
    public void PublishIt() { _m.Publish(new Ping()); }
}
public class LocalPingListener : INotificationHandler<Ping> { public Task Handle(Ping p, CancellationToken c) => null; }`)
	writeFile(t, handlers, "PingHandler.cs", `namespace Handlers;
public class PingHandler : IRequestHandler<Ping, bool> { public Task<bool> Handle(Ping p, CancellationToken c) => null; }`)

	var members []index.WorkspaceMember
	for _, m := range []struct{ name, root string }{{"app", app}, {"handlers", handlers}} {
		s := memory.New()
		if _, err := index.New(s).Run(m.root, index.Options{Repo: m.name}); err != nil {
			t.Fatal(err)
		}
		members = append(members, index.WorkspaceMember{Name: m.name, Store: s})
	}
	overlay := memory.New()
	if _, err := index.LinkWorkspaceMessages(members, overlay); err != nil {
		t.Fatal(err)
	}
	local := func(from string) []string {
		t.Helper()
		es, err := members[0].Store.OutEdges(graph.NodeID(from), "triggers")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es {
			out = append(out, string(e.To))
		}
		return out
	}
	remote := func(from string) []string {
		t.Helper()
		es, err := overlay.OutEdges(graph.NodeID(from), "triggers")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es {
			out = append(out, string(e.To))
		}
		return out
	}
	if got := local("method:App.cs#Pinger.SendIt()"); len(got) != 0 {
		t.Errorf("Send reaches local notification handler: %v", got)
	}
	if got := remote("repo://app/App.cs#method:Pinger.SendIt()"); strings.Join(got, ",") != "repo://handlers/PingHandler.cs#method:PingHandler.Handle(Ping,CancellationToken)" {
		t.Errorf("Send cross-member = %v, want PingHandler.Handle", got)
	}
	if got := local("method:App.cs#Pinger.PublishIt()"); strings.Join(got, ",") != "method:App.cs#LocalPingListener.Handle(Ping,CancellationToken)" {
		t.Errorf("Publish local = %v, want LocalPingListener.Handle", got)
	}
	if got := remote("repo://app/App.cs#method:Pinger.PublishIt()"); len(got) != 0 {
		t.Errorf("Publish reaches request handler: %v", got)
	}
}

func writeFile(t *testing.T, root, rel, src string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A MassTransit IConsumer<E> receives E in Consume, not in a method that
// happens to be named Handle. A method that both builds an event for the
// bus and sends a message of the same type keeps the construction: only
// the `new` passed straight to Send is the send.
func TestLinkWorkspaceConsumerAndMixedSends(t *testing.T) {
	ordering, billing := t.TempDir(), t.TempDir()
	writeFile(t, ordering, "Paid.cs", `namespace Ordering;
public record OrderPaid(int OrderId) : IntegrationEvent;
public class PaidFlow {
    private readonly IOrderingIntegrationEventService _events;
    private readonly IMediator _m;
    public async Task Both(int id) {
        var evt = new OrderPaid(id);
        await _events.AddAndSaveEventAsync(evt);
        await _m.Send(new OrderPaid(id));
    }
    public async Task SendOnly(int id) {
        await _m.Send(new OrderPaid(id));
    }
}`)
	writeFile(t, billing, "PaidConsumer.cs", `namespace Billing;
public record OrderPaid(int OrderId) : IntegrationEvent;
public class PaidConsumer : IConsumer<OrderPaid> {
    public Task Consume(ConsumeContext<OrderPaid> ctx) => Task.CompletedTask;
    public void Handle(int unrelated) { }
}`)

	var members []index.WorkspaceMember
	for _, m := range []struct{ name, root string }{{"ordering", ordering}, {"billing", billing}} {
		s := memory.New()
		if _, err := index.New(s).Run(m.root, index.Options{Repo: m.name}); err != nil {
			t.Fatal(err)
		}
		members = append(members, index.WorkspaceMember{Name: m.name, Store: s})
	}
	overlay := memory.New()
	if _, err := index.LinkWorkspaceMessages(members, overlay); err != nil {
		t.Fatal(err)
	}
	targets := func(from string) []string {
		t.Helper()
		es, err := overlay.OutEdges(graph.NodeID(from), "triggers")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range es {
			out = append(out, string(e.To)+" "+e.Props["via"])
		}
		sort.Strings(out)
		return out
	}
	want := []string{"repo://billing/PaidConsumer.cs#method:PaidConsumer.Consume(ConsumeContext<OrderPaid>) new"}
	if got := targets("repo://ordering/Paid.cs#method:PaidFlow.Both(int)"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("Both triggers\n got %q\nwant %q", got, want)
	}
	if got := targets("repo://ordering/Paid.cs#method:PaidFlow.SendOnly(int)"); len(got) != 0 {
		t.Errorf("SendOnly: Send(new E()) must not count as a construction for the bus, got %q", got)
	}
}
