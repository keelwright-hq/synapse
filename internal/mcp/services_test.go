package mcpserver_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/index"
	mcpserver "github.com/keelwright-hq/synapse/internal/mcp"
	"github.com/keelwright-hq/synapse/internal/store/federated"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// The services tool answers "which events does ordering publish and who
// handles them" (direction calls) and "who sends ordering events" (callers)
// in one call, with absolute handler paths.
func TestMCPServicesMessages(t *testing.T) {
	ws := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ordering/Events.cs", `namespace Ordering;
public record OrderPaidIntegrationEvent(int OrderId) : IntegrationEvent;
public class PaidHandler {
    private readonly IOrderingIntegrationEventService _events;
    public async Task Handle(int id) {
        var evt = new OrderPaidIntegrationEvent(id);
        await _events.AddAndSaveEventAsync(evt);
    }
}`)
	write("catalog/Handlers.cs", `namespace Catalog;
public record OrderPaidIntegrationEvent(int OrderId) : IntegrationEvent;
public class OrderPaidHandler : IIntegrationEventHandler<OrderPaidIntegrationEvent> {
    public Task Handle(OrderPaidIntegrationEvent e) => Task.CompletedTask;
}`)
	roots := map[string]string{"ordering": filepath.Join(ws, "ordering"), "catalog": filepath.Join(ws, "catalog")}
	var members []index.WorkspaceMember
	var fedMembers []federated.Member
	for _, name := range []string{"ordering", "catalog"} {
		st := memory.New()
		if _, err := index.New(st).Run(roots[name], index.Options{Repo: name}); err != nil {
			t.Fatal(err)
		}
		members = append(members, index.WorkspaceMember{Name: name, Store: st})
		fedMembers = append(fedMembers, federated.Member{Name: name, Store: st})
	}
	overlay := memory.New()
	if _, err := index.LinkWorkspaceMessages(members, overlay); err != nil {
		t.Fatal(err)
	}
	fed, err := federated.NewWithOverlay(fedMembers, overlay)
	if err != nil {
		t.Fatal(err)
	}
	s := mcpserver.New(mcpserver.Options{Federated: fed, RootDir: ws, RepoRoots: roots})
	call := func(args map[string]any) string {
		t.Helper()
		resp := s.HandleMessage(context.Background(), []byte(mustJSON(t, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "services", "arguments": args},
		})))
		b, _ := json.Marshal(resp)
		return string(b)
	}

	out := call(map[string]any{"member": "ordering"})
	handlerFile := filepath.ToSlash(filepath.Join(ws, "catalog", "Handlers.cs"))
	for _, want := range []string{`\"repo\":\"catalog\"`, "OrderPaidIntegrationEvent", "OrderPaidHandler.Handle", handlerFile} {
		if !strings.Contains(out, want) {
			t.Errorf("services ordering: missing %s in %s", want, out)
		}
	}
	// A message site has no route file: it stays out of the JSON.
	if strings.Contains(out, "route_file") {
		t.Errorf("message site gained a route_file: %s", out)
	}
	out = call(map[string]any{"member": "catalog", "direction": "callers"})
	for _, want := range []string{`\"repo\":\"ordering\"`, "PaidHandler.Handle", filepath.ToSlash(filepath.Join(ws, "ordering", "Events.cs")), handlerFile} {
		if !strings.Contains(out, want) {
			t.Errorf("services catalog callers: missing %s in %s", want, out)
		}
	}
	if out := call(map[string]any{"member": "billing"}); !strings.Contains(out, "catalog, ordering") || !strings.Contains(out, `"isError":true`) {
		t.Errorf("unknown member should list members: %s", out)
	}
}
