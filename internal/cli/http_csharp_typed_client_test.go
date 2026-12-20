package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// A typed client registered in another file with an Aspire service
// reference (AddHttpClient<OrderingService>(o => o.BaseAddress =
// new("https+http://ordering-api"))) links to the member named by the host,
// though billing-api serves the same paths. The URL comes from a readonly
// field; one call sends an HttpRequestMessage with SendAsync.
func TestWorkspaceCSharpTypedClientHost(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-typed-client")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", "webapp", "--json")
	var res rank.ServiceResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(res.Services) != 1 || res.Services[0].Repo != "ordering-api" {
		t.Fatalf("webapp calls = %+v", res.Services)
	}
	var got []string
	for _, s := range res.Services[0].Sites {
		got = append(got, s.Symbol+" -> "+s.Route)
	}
	sort.Strings(got)
	want := []string{
		"OrderingService.CreateOrder -> POST /api/orders",
		"OrderingService.GetOrders -> GET /api/orders",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
