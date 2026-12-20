package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

func servicesJSON(t *testing.T, ws, data string, args ...string) rank.ServiceResult {
	t.Helper()
	out := runCLI(t, append([]string{"query", "services", "--workspace", ws, "--data-dir", data, "--json"}, args...)...)
	var res rank.ServiceResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	return res
}

// messageLines returns, per linked member, "symbol -> handler [event match]"
// for its message sites.
func messageLines(res rank.ServiceResult) map[string][]string {
	got := map[string][]string{}
	for _, l := range res.Services {
		for _, s := range l.Sites {
			if s.Handler == "" {
				continue
			}
			got[l.Repo] = append(got[l.Repo], s.Symbol+" -> "+s.Handler+" ["+s.Event+" "+s.Match+"]")
		}
		sort.Strings(got[l.Repo])
	}
	return got
}

// The eShop breadth tasks: services --calls-from and --consumers-of follow
// message links (event bus and MediatR) between members, not only HTTP.
func TestServicesFollowMessages(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-messages")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	calls := servicesJSON(t, ws, data, "--calls-from", "ordering")
	want := map[string][]string{
		"catalog": {
			"OrderService.MarkPaid -> OrderPaidHandler.Handle [OrderPaidIntegrationEvent cs_message]",
			"OrderService.Ship -> OrderShippedHandler.Handle [OrderShippedNotification cs_message]",
		},
		// ShipCommand is handled inside ordering: not a service link.
		"webapp": {"OrderService.MarkPaid -> OrderPaidUiHandler.Handle [OrderPaidIntegrationEvent cs_message]"},
	}
	assertMessageLines(t, "calls-from ordering", messageLines(calls), want)
	for _, l := range calls.Services {
		if l.Repo == "catalog" && (l.Messages != 2 || strings.Join(l.Events, ",") != "OrderPaidIntegrationEvent,OrderShippedNotification") {
			t.Errorf("catalog link: messages=%d events=%v", l.Messages, l.Events)
		}
	}

	cons := servicesJSON(t, ws, data, "--consumers-of", "webapp")
	assertMessageLines(t, "consumers-of webapp", messageLines(cons), map[string][]string{
		"ordering": {"OrderService.MarkPaid -> OrderPaidUiHandler.Handle [OrderPaidIntegrationEvent cs_message]"},
	})

	// Text output names the event and the handler.
	out := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", "ordering", "--sites", "5"))
	for _, s := range []string{
		"ordering calls 2 member(s)",
		"catalog messages=2 events=OrderPaidIntegrationEvent,OrderShippedNotification",
		"OrderService.MarkPaid -> OrderPaidHandler.Handle (Handlers.cs) event OrderPaidIntegrationEvent [cs_message]",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("text output lacks %q:\n%s", s, out)
		}
	}
}

func assertMessageLines(t *testing.T, label string, got, want map[string][]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %v, want %v", label, got, want)
		return
	}
	for m, lines := range want {
		if strings.Join(got[m], "\n") != strings.Join(lines, "\n") {
			t.Errorf("%s -> %s:\n%s\nwant:\n%s", label, m, strings.Join(got[m], "\n"), strings.Join(lines, "\n"))
		}
	}
}
