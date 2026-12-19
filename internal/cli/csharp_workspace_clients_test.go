package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// serviceSites runs `query services --calls-from member` and returns, per
// called member, "path client match" lines.
func serviceSites(t *testing.T, ws, data, member string) map[string][]string {
	t.Helper()
	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", member, "--json")
	var res rank.ServiceResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	got := map[string][]string{}
	for _, l := range res.Services {
		for _, s := range l.Sites {
			got[l.Repo] = append(got[l.Repo], s.Path+" "+s.Client+" "+s.Match)
		}
		sort.Strings(got[l.Repo])
	}
	return got
}

// The v0.6.0 retest: edge reaches people only through a generated client
// from a NuGet package (IPeopleClient, services.AddPeopleClient()), with no
// URL in edge's code, so no member link existed.
func TestWorkspaceCSharpClientMapping(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-clients")
	data := t.TempDir()
	// Twice: an unchanged rerun must give the same links.
	for run := 0; run < 2; run++ {
		runCLI(t, "index", "--workspace", ws, "--data-dir", data)
		got := serviceSites(t, ws, data, "edge")
		want := map[string][]string{
			// people lists IPeopleClient and AddPeopleClient under http.clients.
			// Program.cs calls AddPeopleClient in top-level statements.
			"people": {
				"src/PeopleRepository.cs IPeopleClient client_type",
				"src/Program.cs AddPeopleClient client_type",
				"src/ServiceSetup.cs AddPeopleClient client_type",
			},
			// No config: orders declares IOrdersClient and serves routes.
			// contracts declares IAuditClient but serves none: not listed.
			"orders": {"src/OrderLookup.cs IOrdersClient client_type"},
		}
		if len(got) != len(want) {
			t.Fatalf("run %d: edge calls %v, want %v", run, got, want)
		}
		for member, sites := range want {
			if strings.Join(got[member], "\n") != strings.Join(sites, "\n") {
				t.Fatalf("run %d: edge -> %s:\n%s\nwant:\n%s", run, member, strings.Join(got[member], "\n"), strings.Join(sites, "\n"))
			}
		}
		// billing declares its own IPeopleClient: not the people service's.
		if got := serviceSites(t, ws, data, "billing"); len(got) != 0 {
			t.Fatalf("run %d: billing calls %v, want none", run, got)
		}
	}
}
