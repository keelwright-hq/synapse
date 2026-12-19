package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// A Python client in one member calls Padrino routes in another. The routes
// are declared in a controllers file and served under the /api prefix that
// Padrino.mount(...).to('/api') adds; the request spec's `get` is not a route.
func TestWorkspaceRubyRoutes(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-ruby")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", "reports", "--json")
	var res rank.ServiceResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(res.Services) != 1 || res.Services[0].Repo != "widgets" {
		t.Fatalf("reports calls = %+v", res.Services)
	}
	var got []string
	for _, s := range res.Services[0].Sites {
		got = append(got, s.Path+" "+s.Symbol+" -> "+s.Route+" "+s.RouteFile)
	}
	sort.Strings(got)
	want := []string{
		"client.py suggest -> GET /api/v1/widgets/suggest app/controllers/widgets.rb",
		"client.py widget -> GET /api/widgets/show/{} app/controllers/widgets.rb",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "/api/v1/widgets/suggest"))
	if !strings.Contains(text, "1 provider route(s), 0 mock route(s)") || strings.Contains(text, "spec/") {
		t.Fatalf("endpoint:\n%s", text)
	}
}

// Ruby clients in the storefront member: a Faraday connection (a relative
// path under its /api/v1 base, and a '/'-path through a wrapper method), a
// Net::HTTP call inferred to widgets, and an HTTParty class whose base_uri
// reads ORDERS_URL, which the orders member declares.
func TestWorkspaceRubyClients(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-ruby")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", "storefront", "--json")
	var res rank.ServiceResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	var got []string
	for _, s := range res.Services {
		for _, site := range s.Sites {
			if site.Route == "" {
				continue // the env_read edge
			}
			got = append(got, s.Repo+": "+site.Path+" "+site.Symbol+" -> "+site.Route+" "+site.Match)
		}
	}
	sort.Strings(got)
	want := []string{
		"orders: lib/orders_api.rb OrdersApi.lines -> GET /api/v2/orders/{}/lines declared_env",
		"orders: lib/orders_api.rb OrdersApi.recent -> GET /api/v2/orders declared_env",
		"widgets: lib/inventory.rb Inventory.suggestions -> GET /api/v1/widgets/suggest path_suffix",
		"widgets: lib/widgets_client.rb WidgetsClient.suggest -> GET /api/v1/widgets/suggest path_suffix",
		"widgets: lib/widgets_client.rb WidgetsClient.widget -> GET /api/widgets/show/{} path_suffix",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
