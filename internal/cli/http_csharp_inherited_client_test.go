package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// Calls through an HttpClient field of a base class in another file, and
// through a local that a base class's method returns, link to the service's
// routes (SYN-182). The same method name on an inherited field of another
// type (IItemCache.GetAsync) does not.
func TestWorkspaceCSharpInheritedHttpClient(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-inherited-client")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", "storefront", "--json")
	var res rank.ServiceResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(res.Services) != 1 || res.Services[0].Repo != "catalog" {
		t.Fatalf("storefront calls = %+v", res.Services)
	}
	var got []string
	for _, s := range res.Services[0].Sites {
		if s.Route == "" {
			continue // the env read
		}
		got = append(got, s.Symbol+" -> "+s.Route)
	}
	sort.Strings(got)
	want := []string{
		"ItemsApiTests.ReservesItem -> POST /api/items/{}/reserve",
		"ItemsClient.List -> GET /api/items",
		"ItemsClient.Reserve -> POST /api/items/{}/reserve",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "/api/items"))
	if !strings.Contains(text, "ItemsClient.List") {
		t.Errorf("endpoint /api/items does not name ItemsClient.List:\n%s", text)
	}
}
