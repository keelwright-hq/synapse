package cli_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// SYN-173: a client library in the repo of the service it calls. Its calls
// link to its own member's routes, and the endpoint lists the members that
// use it. Tests, forwarded requests and paths a sibling also serves don't.
func TestWorkspaceOwnClientLibrary(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-own-client")
	data := t.TempDir()
	// Twice: an unchanged rerun must give the same links.
	for run := 0; run < 2; run++ {
		runCLI(t, "index", "--workspace", ws, "--data-dir", data)
		for _, c := range []struct{ endpoint, linked, unlinked string }{
			// FirstAsync reaches the route through ListAsync.
			{
				"GET /api/v1/tenants/{t}/orders",
				"billing:InvoiceJob.RunAll client_method OrdersClient.ListAsync, billing:InvoiceJob.RunFirst client_method OrdersClient.FirstAsync, orders:OrdersClient.ListAsync own_member ",
				"orders:OrdersApiTests.ListsOrders",
			},
			{
				"GET /api/v1/tenants/{t}/orders/{id}",
				"billing:InvoiceJob.RunOne client_method OrdersClient.GetAsync, orders:OrdersClient.GetAsync own_member ",
				"",
			},
			// The route's own handler makes the call: an upstream's route.
			{"GET /api/v1/warehouses/{id}/stock", "", "gateway:StockUpstream.FetchStock"},
			// mirror serves the same path.
			{"GET /api/v1/carts/{id}/lines", "", "shop:CartClient.LinesAsync"},
		} {
			out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--json", "--endpoint", c.endpoint)
			var res rank.EndpointResult
			if err := json.Unmarshal(out, &res); err != nil {
				t.Fatalf("decode: %v\n%s", err, out)
			}
			var linked, unlinked []string
			for _, p := range res.Providers {
				for _, l := range p.Consumers {
					for _, s := range l.Sites {
						linked = append(linked, s.Repo+":"+s.Symbol+" "+s.Match+" "+s.Via)
					}
				}
			}
			for _, s := range res.Unlinked {
				unlinked = append(unlinked, s.Repo+":"+s.Symbol)
			}
			if got := strings.Join(linked, ", "); got != c.linked {
				t.Errorf("run %d: %s linked:\n%s\nwant:\n%s", run, c.endpoint, got, c.linked)
			}
			if got := strings.Join(unlinked, ", "); got != c.unlinked {
				t.Errorf("run %d: %s unlinked: %s, want %s", run, c.endpoint, got, c.unlinked)
			}
		}
	}

	text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "GET /api/v1/tenants/{t}/orders"))
	if !strings.Contains(text, "InvoiceJob.RunAll via OrdersClient.ListAsync [client_method]") {
		t.Errorf("endpoint text:\n%s", text)
	}
	// Only a client type links billing to orders: no calls=0.
	text = string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--consumers-of", "orders"))
	if !strings.Contains(text, "billing client_type_sites=1 clients=IOrdersClient\n") || strings.Contains(text, "calls=0") {
		t.Errorf("consumers text:\n%s", text)
	}
	text = string(runCLI(t, "query", "path", "InvoiceJob.RunAll", "OrdersController.List", "--workspace", ws, "--data-dir", data))
	if !strings.Contains(text, "handled_by") || !strings.Contains(text, "(3 hops") {
		t.Errorf("path text:\n%s", text)
	}
}
