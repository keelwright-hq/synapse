package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// The tester's shape (v0.5.2 feedback item 2): an ASP.NET Core provider, a
// web client with MSW handlers for the same paths, and a mobile client with
// an express mock server under test/. Mocks must not serve client calls.
func TestWorkspaceHTTPSkipsMocksAndLinksASPNet(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-mocks")

	consumers := func(data, member string) map[string][]string {
		t.Helper()
		out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--json", "--consumers-of", member)
		var res rank.ServiceResult
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("decode: %v\n%s", err, out)
		}
		got := map[string][]string{}
		for _, s := range res.Services {
			for _, site := range s.Sites {
				if site.Route != "" {
					got[s.Repo] = append(got[s.Repo], site.Symbol+" -> "+site.Route+" "+site.RouteFile+" "+site.Match)
				}
			}
			sort.Strings(got[s.Repo])
		}
		return got
	}

	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)
	got := consumers(data, "api")
	wantMobile := []string{
		"fetchSummary -> GET /api/orders/summary Controllers/OrdersController.cs path_suffix",
		"shippingRates -> GET /api/shipping/rates Program.cs path_suffix",
	}
	if strings.Join(got["mobile"], "\n") != strings.Join(wantMobile, "\n") {
		t.Fatalf("mobile -> api:\n%s\nwant:\n%s", strings.Join(got["mobile"], "\n"), strings.Join(wantMobile, "\n"))
	}
	// web's own MSW handler no longer captures its same-origin call.
	wantWeb := []string{"loadSummary -> GET /api/orders/summary Controllers/OrdersController.cs path_suffix"}
	if strings.Join(got["web"], "\n") != strings.Join(wantWeb, "\n") {
		t.Fatalf("web -> api: %v", got["web"])
	}
	for _, member := range []string{"web", "mobile"} {
		if g := consumers(data, member); len(g) != 0 {
			t.Fatalf("%s serves mocked routes to %v", member, g)
		}
	}

	// --include-test-routes restores the old behaviour: the mocks compete.
	data = t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data, "--include-test-routes")
	if g := consumers(data, "api"); len(g["web"]) != 0 {
		t.Fatalf("with test routes, web's MSW handler should win same-origin: %v", g)
	}
}
