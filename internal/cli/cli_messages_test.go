package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/cli"
	"github.com/keelwright-hq/synapse/internal/rank"
)

// runCLIErr runs the CLI with the flags these tests set reset to their
// defaults, and returns stdout, stderr and the error.
func runCLIErr(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	cmd := cli.RootCommand()
	resetPersistentFlags(t, cmd)
	reset := func() {
		for _, sub := range [][]string{{"index"}, {"query", "neighborhood"}, {"query", "affected"}, {"query", "dependencies"}, {"query", "path"}, {"query", "services"}} {
			c, _, err := cmd.Find(sub)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"pick", "json", "verbose", "endpoint", "consumers-of", "calls-from", "root", "entry-points"} {
				if fl := c.Flags().Lookup(f); fl != nil {
					_ = fl.Value.Set(fl.DefValue)
					fl.Changed = false
				}
			}
		}
	}
	reset()
	defer reset() // other tests share the root command
	stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), stderr.String(), err
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// messagesWorkspace is a two-member C# workspace: api serves GET items and
// stores them, web calls it. It also holds files Synapse does not read.
func messagesWorkspace(t *testing.T) (ws, data string) {
	t.Helper()
	ws = writeTree(t, map[string]string{
		"synapse.yaml": "version: 1\nrepos:\n  - name: api\n    path: api\n  - name: web\n    path: web\n",
		"api/src/Store.cs": `namespace Shop;

public interface IStore
{
    string All(string tenant);
    string Find(string id);
    string Find(string id, int max);
}
`,
		"api/src/ItemsController.cs": `using Microsoft.AspNetCore.Mvc;
namespace Shop;

[ApiController]
[Route("api/v1/items")]
public class ItemsController : ControllerBase
{
    private readonly IStore _store;

    [HttpGet("all")]
    public string List(string tenant)
    {
        var t = tenant.Trim();
        return _store.All(t);
    }
}
`,
		"api/README.md":     "# Items\n",
		"api/db/q.sql":      "select 1;\n",
		"api/deploy/a.yaml": "kind: Deployment\n",
		"api/deploy/b.yml":  "kind: Service\n",
		"web/src/Mailer.cs": `namespace Web;

public class Mailer
{
    private readonly MailClient _mail;
    public void Send() { _mail.Deliver("x"); }
}
`,
		"web/db/r.sql": "select 2;\n",
	})
	return ws, t.TempDir()
}

func TestIndexLogAndSummary(t *testing.T) {
	ws, data := messagesWorkspace(t)
	out, logs, err := runCLIErr(t, "index", "--workspace", ws, "--data-dir", data)
	if err != nil {
		t.Fatalf("%v\n%s", err, logs)
	}
	if strings.Contains(logs, "index processed") {
		t.Errorf("per-file lines should need --verbose:\n%s", logs)
	}
	for _, want := range []string{
		`msg="index started" repo=api files=3`,
		" route_client_edges=",
		" typed_client_edges=",
		"client_type_callers=1 proto_rpcs=0 links=0 note=\"no .proto service indexed in this repo",
	} {
		if !strings.Contains(logs, want) {
			t.Errorf("log misses %q:\n%s", want, logs)
		}
	}
	if strings.Contains(logs, " client_edges=") {
		t.Errorf("client_edges names two different counts:\n%s", logs)
	}
	// One total across members, after the summary line.
	want := "not indexed (not source code): sql (2 .sql files), yaml (2 .yaml/.yml files)\n"
	if i := strings.Index(out, "workspace index complete:"); i < 0 || !strings.Contains(out[i:], want) {
		t.Errorf("summary misses %q:\n%s", want, out)
	}

	_, logs, err = runCLIErr(t, "index", "--workspace", ws, "--data-dir", t.TempDir(), "--verbose")
	if err != nil || strings.Count(logs, `msg="index processed"`) != 4 {
		t.Errorf("--verbose should log each of the 4 files (err %v):\n%s", err, logs)
	}

	rep, md, _ := runCoverage(t, "--workspace", ws, "--data-dir", data, "--names")
	for _, c := range rep.Members[0].Corpus.Files {
		if c.Name == "other" {
			t.Errorf("Markdown files should not be labelled other: %+v", rep.Members[0].Corpus.Files)
		}
	}
	if !strings.Contains(md, "Markdown docs 1") || !strings.Contains(md, "**Not read (not source code):** yaml 2, sql 1") {
		t.Errorf("coverage report should name docs and unread files:\n%s", md)
	}
}

// An OpenAPI spec is YAML that is read, so it is not counted as left out.
func TestIndexSummaryLeavesOutReadSpecs(t *testing.T) {
	root := writeTree(t, map[string]string{
		"main.go":      "package main\n\nfunc main() {}\n",
		"openapi.yaml": "openapi: 3.0.0\ninfo:\n  title: t\n  version: '1'\npaths: {}\n",
		"ci.yaml":      "on: push\n",
	})
	out, _, err := runCLIErr(t, "index", root, "--data-dir", t.TempDir(), "--repo", "solo")
	if err != nil || !strings.Contains(out, "not indexed (not source code): yaml (1 .yaml file)\n") {
		t.Fatalf("err %v:\n%s", err, out)
	}
}

func TestQueryMessages(t *testing.T) {
	ws, data := messagesWorkspace(t)
	if _, logs, err := runCLIErr(t, "index", "--workspace", ws, "--data-dir", data); err != nil {
		t.Fatalf("%v\n%s", err, logs)
	}
	query := func(args ...string) (string, error) {
		t.Helper()
		out, _, err := runCLIErr(t, append(append([]string{"query"}, args...), "--workspace", ws, "--data-dir", data)...)
		return out, err
	}
	mustFail := func(want []string, args ...string) {
		t.Helper()
		out, err := query(args...)
		if err == nil {
			t.Fatalf("%v: want an error, got:\n%s", args, out)
		}
		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%v: error misses %q:\n%v", args, w, err)
			}
		}
	}
	const store = "repo://api/src/Store.cs#method:IStore."

	// The declaration line and the line of the call.
	out, err := query("affected", "IStore.All")
	if err != nil || !strings.Contains(out, "[calls] ItemsController.List L10 at L14\n") {
		t.Errorf("affected should print the call line (err %v):\n%s", err, out)
	}
	// In dependencies the use is in the caller, not in the listed file.
	if out, err = query("dependencies", "ItemsController.List"); err != nil || strings.Contains(out, " at L") {
		t.Errorf("dependencies should print declaration lines only (err %v):\n%s", err, out)
	}

	// A repo:// URI without its parameter list.
	if out, err = query("path", "ItemsController.List", store+"All"); err != nil || !strings.Contains(out, "(1 hops") {
		t.Errorf("URI without a signature (err %v):\n%s", err, out)
	}
	mustFail([]string{"<to>: ", "ambiguous symbol", store + "Find(string)", store + "Find(string,int)"},
		"path", "ItemsController.List", store+"Find")
	// A URI that matches nothing names the argument and the candidates.
	mustFail([]string{"<from>: ", "Gone.cs", "\n  1. " + store + "All(string)"},
		"path", "repo://api/src/Gone.cs#method:IStore.All", "ItemsController.List")
	mustFail([]string{"<to>: ", store + "All(string)"},
		"path", "ItemsController.List", store+"All(int)")
	mustFail([]string{`is in member "api", but --repo is "web"`},
		"affected", store+"All", "--repo", "web")

	// No path: say when the other direction has one.
	mustFail([]string{"no dependency path", "the other direction has a path (1 hops): synapse query path 'ItemsController.List' 'IStore.All'"},
		"path", "IStore.All", "ItemsController.List")
	mustFail([]string{"no path in the other direction either", "synapse query affected 'Mailer.Send'"},
		"path", "IStore.All", "Mailer.Send")

	// --pick N uses the Nth candidate the error lists.
	mustFail([]string{"ambiguous symbol", "1. " + store + "Find(string)", "add --pick N"}, "affected", "IStore.Find")
	for _, cmd := range []string{"affected", "dependencies", "neighborhood"} {
		if out, err = query(cmd, "IStore.Find", "--pick", "2"); err != nil || !strings.HasPrefix(out, "seed=method:src/Store.cs#IStore.Find(string,int)") {
			t.Errorf("%s --pick 2 (err %v):\n%s", cmd, err, out)
		}
	}
	mustFail([]string{"lists 2 candidates"}, "affected", "IStore.Find", "--pick", "3")
	mustFail([]string{"matches one symbol"}, "affected", "IStore.All", "--pick", "2")
	mustFail([]string{"must be 1 or more"}, "affected", "IStore.Find", "--pick", "-1")
}

func TestEndpointNamesOtherMethods(t *testing.T) {
	ws, data := messagesWorkspace(t)
	if _, logs, err := runCLIErr(t, "index", "--workspace", ws, "--data-dir", data); err != nil {
		t.Fatalf("%v\n%s", err, logs)
	}
	out, _, err := runCLIErr(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "POST /api/v1/items/all")
	if err != nil || !strings.Contains(out, "0 provider route(s), 0 mock route(s)\n1 route at this path with another method:\n  api GET /api/v1/items/all (src/ItemsController.cs:10)\n") {
		t.Errorf("err %v:\n%s", err, out)
	}
	out, _, err = runCLIErr(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "POST /api/v1/items/all", "--json")
	var res rank.EndpointResult
	if err != nil || json.Unmarshal([]byte(out), &res) != nil || len(res.OtherMethods) != 1 || res.OtherMethods[0].Method != "GET" {
		t.Errorf("err %v:\n%s", err, out)
	}
	out, _, err = runCLIErr(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "GET /api/v1/items/all")
	if err != nil || strings.Contains(out, "another method") {
		t.Errorf("a served endpoint needs no hint (err %v):\n%s", err, out)
	}
}
