package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A method of another member's type passed as an argument
// (`Execute(_client.FindUserAsync, name)`) links to that method, and
// `affected` labels it calls_method_group.
func TestWorkspaceCSharpMethodGroups(t *testing.T) {
	ws, data := t.TempDir(), t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("synapse.yaml", "version: 1\nrepos:\n  - name: clients\n    path: clients\n  - name: worker\n    path: worker\n")
	write("clients/src/UsersClient.cs", `using System.Threading.Tasks;
namespace Demo.Clients;
public class UsersClient {
    public string Region { get; set; }
    public Task<object> FindUserAsync(string name) => null;
}
`)
	write("worker/src/Lookup.cs", `using System;
using System.Threading.Tasks;
using Demo.Clients;
namespace Demo.Worker;
public class Lookup {
    private readonly UsersClient _client;
    static Task<T> Execute<T>(Func<string, Task<T>> fn, string arg) => fn(arg);
    public Task<object> ByGroup(string name) => Execute(_client.FindUserAsync, name);
    public void ByProperty() => Console.WriteLine(_client.Region);
}
`)
	for run := 0; run < 2; run++ {
		runCLI(t, "index", "--workspace", ws, "--data-dir", data)
		out := string(runCLI(t, "query", "affected", "--workspace", ws, "--data-dir", data, "UsersClient.FindUserAsync"))
		if !strings.Contains(out, "[calls_method_group] Lookup.ByGroup L8") || strings.Contains(out, "ByProperty") {
			t.Fatalf("run %d:\n%s", run, out)
		}
	}
}
