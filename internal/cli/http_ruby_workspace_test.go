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
