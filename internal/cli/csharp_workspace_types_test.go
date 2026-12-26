package cli_test

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/cli"
	"github.com/keelwright-hq/synapse/internal/rank"
)

// affectedFiles runs `query affected` in the workspace and returns
// "member path" pairs.
func affectedFiles(t *testing.T, ws, data, symbol string) []string {
	t.Helper()
	out := runCLI(t, "query", "affected", "--workspace", ws, "--data-dir", data, symbol, "--json")
	var res rank.ImpactResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode %s: %v\n%s", symbol, err, out)
	}
	var got []string
	for _, f := range res.Files {
		got = append(got, f.Repo+" "+f.Path)
	}
	sort.Strings(got)
	return got
}

// The v0.6.0 retest: a C# type declared in one member and used in another
// had no edge, and an interface from a NuGet package (IPeopleClient) had no
// node, so `affected` missed or could not find them.
func TestWorkspaceCSharpCrossMemberTypes(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp")
	data := t.TempDir()
	// Twice: the second run has no changed files and must give the same graph.
	for run := 0; run < 2; run++ {
		runCLI(t, "index", "--workspace", ws, "--data-dir", data)

		want := map[string][]string{
			// edge imports Identity.Tenants; billing has a global using.
			"ITenantStore": {"billing src/Invoices.cs", "edge src/TenantAdapter.cs", "identity src/SqlTenantStore.cs"},
			// Declared in no member: one node, users in two members.
			"IPeopleClient": {"billing src/Invoices.cs", "edge src/PeopleSync.cs"},
			// Audit.cs does not import Identity.Tenants, so its Tenant is not this one.
			"Tenant": {"billing src/Invoices.cs", "identity src/ITenantStore.cs", "identity src/SqlTenantStore.cs"},
			// A call through a field typed with another member's interface, and
			// the methods that implement it, in both members.
			"repo://identity/src/ITenantStore.cs#method:ITenantStore.Find(string)": {"billing src/Invoices.cs", "edge src/TenantAdapter.cs", "identity src/SqlTenantStore.cs"},
			// ... also reaches that member's implementation.
			"repo://identity/src/SqlTenantStore.cs#method:SqlTenantStore.Find(string)": {"edge src/TenantAdapter.cs"},
		}
		for sym, files := range want {
			if got := affectedFiles(t, ws, data, sym); strings.Join(got, "\n") != strings.Join(files, "\n") {
				t.Fatalf("run %d: affected %s:\n%s\nwant:\n%s", run, sym, strings.Join(got, "\n"), strings.Join(files, "\n"))
			}
		}
	}

	// Common framework types get no node.
	cmd := cli.RootCommand()
	cmd.SetOut(new(bytes.Buffer))
	cmd.SetErr(new(bytes.Buffer))
	resetPersistentFlags(t, cmd)
	cmd.SetArgs([]string{"query", "affected", "--workspace", ws, "--data-dir", data, "ILogger"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("ILogger should have no node, got err=%v", err)
	}
}
