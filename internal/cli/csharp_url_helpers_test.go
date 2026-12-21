package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// C# client URLs returned by helper methods (workspace-csharp-url-helpers).
// Not linked: a helper with two returns (Either), one that reassigns its
// variable (Built), one that calls itself (Loop), and TwoTypes' call through
// a field, since the method also calls another type's helper of that name.
func TestWorkspaceCSharpURLHelpers(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-url-helpers")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)
	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", "client", "--sites", "50", "--json")
	var res rank.ServiceResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	var got []string
	for _, s := range res.Services {
		for _, site := range s.Sites {
			got = append(got, site.Symbol+" -> "+site.Route+" "+site.Match)
		}
	}
	sort.Strings(got)
	want := []string{
		"CatalogClient.LiteralArg -> GET /api/v1/tenants/{}/items/archived path_suffix",
		"CatalogClient.Paged -> GET /api/v1/tenants/{}/items path_suffix",
		"CatalogClient.Suffix -> GET /api/v1/tenants/{}/items/archived path_suffix",
		"CatalogClient.ViaInterface -> GET /api/v1/tenants/{}/orders path_suffix",
		"CatalogClient.ViaLocal -> GET /api/v1/tenants/{}/items path_suffix",
		"CatalogClient.ViaWrapper -> GET /api/v1/tenants/{}/items path_suffix",
		"DirectClient.AfterBase -> GET /api/v1/tenants/{}/items/archived path_suffix",
		"DirectClient.ByArity -> DELETE /api/v1/tenants/{}/items/{} path_suffix",
		"DirectClient.ByArity -> GET /api/v1/tenants/{}/items path_suffix",
		"DirectClient.Direct -> GET /api/v1/tenants/{}/items/{} path_suffix",
		"DirectClient.Remove -> DELETE /api/v1/tenants/{}/items/{} path_suffix",
		"DirectClient.TwoTypes -> GET /api/v1/tenants/{}/orders path_suffix",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
