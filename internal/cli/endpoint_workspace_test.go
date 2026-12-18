package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// v0.5.2 feedback items 3 and 4: list who serves and who calls one endpoint,
// and find a route by its path, with mocks kept apart from the provider.
func TestServicesEndpointAndRouteLookup(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-mocks")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--json", "--endpoint", "get /api/orders/summary/")
	var res rank.EndpointResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(res.Providers) != 1 {
		t.Fatalf("providers = %+v", res.Providers)
	}
	p := res.Providers[0]
	if p.Repo != "api" || p.Route != "GET /api/orders/summary" || len(p.Handlers) != 1 || p.Handlers[0].Symbol != "OrdersController.Summary" {
		t.Fatalf("provider = %+v", p)
	}
	var callers []string
	for _, l := range p.Consumers {
		for _, s := range l.Sites {
			callers = append(callers, l.Repo+":"+s.Symbol)
		}
	}
	sort.Strings(callers)
	if got := strings.Join(callers, ","); got != "mobile:fetchSummary,web:loadSummary" {
		t.Fatalf("callers = %s", got)
	}
	var mocks []string
	for _, m := range res.Mocks {
		mocks = append(mocks, m.Repo+":"+m.Path)
	}
	if got := strings.Join(mocks, ","); got != "api:Orders.Api.Tests/FakeOrdersController.cs,mobile:test/server.js,web:src/mocks/handlers.ts" {
		t.Fatalf("mocks = %s", got)
	}

	text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "GET /api/orders/summary"))
	for _, want := range []string{
		"1 provider route(s), 3 mock route(s)",
		"handled by OrdersController.Summary",
		"web:src/orders.ts:",
		"mocks (test or mock code, not providers):",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("text output lacks %q:\n%s", want, text)
		}
	}

	// A bare path finds the route; the production controller beats the mocks.
	nb := string(runCLI(t, "query", "neighborhood", "--workspace", ws, "--data-dir", data, "/api/orders/summary"))
	if !strings.HasPrefix(nb, "seed=operation:Controllers/OrdersController.cs#GET /api/orders/summary ") {
		t.Fatalf("neighborhood /api/orders/summary:\n%s", nb)
	}
}
