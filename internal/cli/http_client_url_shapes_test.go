package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// Client URLs that need more than the calling file to read
// (workspace-client-url-shapes): a C# path prefix from a constant in another
// file, after a runtime base too, and JS and Python paths with no leading
// '/'. Every call links by path suffix. Not linked: a constant whose value is
// an absolute URL, a name no indexed constant has, and POST api/v1/users
// (one specific segment is too little to infer a route from).
func TestWorkspaceClientURLShapes(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-client-url-shapes")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	var got []string
	for _, member := range []string{"csclient", "ui", "pyclient"} {
		out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", member, "--sites", "20", "--json")
		var res rank.ServiceResult
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("decode: %v\n%s", err, out)
		}
		for _, s := range res.Services {
			for _, site := range s.Sites {
				if site.Route != "" {
					got = append(got, member+" "+site.Symbol+" -> "+site.Route+" "+site.Match)
				}
			}
		}
	}
	sort.Strings(got)
	want := []string{
		"csclient TenantsClient.Count -> GET /api/v1/tenants/{}/items/count path_suffix",
		"csclient TenantsClient.List -> GET /api/v1/tenants/{}/items path_suffix",
		"pyclient find_user -> GET /api/v1/users/by-name/{} path_suffix",
		"ui inviteUser -> POST /api/v1/users/invite path_suffix",
		"ui lookupUser -> GET /api/v1/users/by-name/{} path_suffix",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sites:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "POST /api/v1/users"))
	if !strings.Contains(text, "called from 0 site(s)") || !strings.Contains(text, "ui:src/users.js:10 createUser") {
		t.Errorf("POST /api/v1/users:\n%s\nwant createUser as an unlinked caller", text)
	}
}
