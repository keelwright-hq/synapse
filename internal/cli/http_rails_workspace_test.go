package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// A Python client in one member calls routes a Rails app declares in
// config/routes.rb: resources and a collection route under nested
// namespaces and an optional locale scope, a namespaced verb, and an
// engine's resources served where routes.rb mounts the engine. Each route's
// handler is the controller method, and the request spec's `get` is not a
// route.
func TestWorkspaceRailsRoutes(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-rails")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", "reports", "--json")
	var res rank.ServiceResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(res.Services) != 1 || res.Services[0].Repo != "shop" {
		t.Fatalf("reports calls = %+v", res.Services)
	}
	var got []string
	for _, s := range res.Services[0].Sites {
		got = append(got, s.Path+" "+s.Symbol+" -> "+s.Route+" "+s.RouteFile)
	}
	sort.Strings(got)
	want := []string{
		"client.py invoice -> GET /billing/invoices/{} engines/billing/config/routes.rb",
		"client.py stats -> GET /admin/stats config/routes.rb",
		"client.py suggest -> GET /api/v1/widgets/suggest config/routes.rb",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	for endpoint, handler := range map[string]string{
		"/api/v1/widgets/suggest":  "handled by WidgetsController.suggest (app/controllers/api/v1/widgets_controller.rb:12)",
		"GET /api/v1/widgets/{id}": "handled by WidgetsController.show (app/controllers/api/v1/widgets_controller.rb:8)",
		"/admin/stats":             "handled by Admin::DashboardController.stats (app/controllers/admin/dashboard_controller.rb:2)",
		"/billing/invoices/{id}":   "handled by InvoicesController.show (engines/billing/app/controllers/billing/invoices_controller.rb:3)",
	} {
		text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", endpoint))
		if !strings.Contains(text, "1 provider route(s), 0 mock route(s)") || !strings.Contains(text, handler) || strings.Contains(text, "spec/") {
			t.Errorf("endpoint %s:\n%s\nwant %q", endpoint, text, handler)
		}
	}
}
