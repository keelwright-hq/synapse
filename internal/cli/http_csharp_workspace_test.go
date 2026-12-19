package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// C# HttpClient calls in storefront link to orders: conventional routes from
// MapControllerRoute, MapAreaControllerRoute and MapDefaultControllerRoute,
// and an attribute route declared as api/Inventory that the client calls in
// lower case. The base address reads config["Services:Orders"], which
// ASP.NET Core loads from SERVICES__ORDERS, orders' base_env. A call on an
// IOrdersClient (GetAsync) is not HTTP, and legacy's Express route
// /api/Widgets/list does not match a call to /api/widgets/list: only
// ASP.NET Core routes compare case-insensitively.
func TestWorkspaceCSharpHttpClientsAndConventionalRoutes(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-http")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", "storefront", "--json")
	var res rank.ServiceResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(res.Services) != 1 || res.Services[0].Repo != "orders" {
		t.Fatalf("storefront calls = %+v", res.Services)
	}
	var got []string
	for _, s := range res.Services[0].Sites {
		if s.Route == "" {
			continue // the env read
		}
		got = append(got, s.Symbol+" -> "+s.Route+" "+s.RouteFile)
	}
	sort.Strings(got)
	want := []string{
		"OrdersGateway.Cancel -> POST /orders/cancel/{} src/Controllers/OrdersController.cs",
		"OrdersGateway.Details -> * /orders/details/{} src/Controllers/OrdersController.cs",
		"OrdersGateway.Report -> * /admin/reports/monthly/{} src/Areas/Admin/Controllers/ReportsController.cs",
		"OrdersGateway.Stock -> GET /api/Inventory/{} src/Controllers/OrdersController.cs",
		"OrdersGateway.Track -> * /track/{} src/Controllers/OrdersController.cs",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	for endpoint, handler := range map[string]string{
		"/orders":            "handled by OrdersController.Index (src/Controllers/OrdersController.cs:7)",
		"/orders/index/{id}": "handled by OrdersController.Index (src/Controllers/OrdersController.cs:7)",
		"/orders/export":     "handled by OrdersController.ExportCsvAsync (src/Controllers/OrdersController.cs:14)",
		"/shipments/track":   "handled by ShipmentsController.Track (src/Controllers/OrdersController.cs:23)",
		"/api/inventory/{x}": "handled by InventoryController.Get (src/Controllers/OrdersController.cs:30)",
	} {
		text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", endpoint))
		if !strings.Contains(text, "1 provider route(s)") || !strings.Contains(text, handler) {
			t.Errorf("endpoint %s:\n%s\nwant %q", endpoint, text, handler)
		}
	}
	// Not routes: a [NonAction], Monthly as the area's default action, and
	// /orders/{id} (the default pattern has no such shape).
	for _, endpoint := range []string{"/orders/helper", "/admin/reports", "/orders/{id}"} {
		text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", endpoint))
		if !strings.Contains(text, "0 provider route(s)") {
			t.Errorf("endpoint %s:\n%s\nwant no provider", endpoint, text)
		}
	}
	text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "/api/Widgets/list"))
	if !strings.Contains(text, "legacy GET /api/Widgets/list") || !strings.Contains(text, "called from 0 site(s)") {
		t.Errorf("legacy route:\n%s", text)
	}
}
