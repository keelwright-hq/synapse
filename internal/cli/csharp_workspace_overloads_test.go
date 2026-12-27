package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Bitwarden: overloads of one interface method, two interfaces with one name
// told apart by a namespace alias, and callers in another project than both.
func TestWorkspaceCSharpOverloadsAndAliasedNamespaces(t *testing.T) {
	ws := t.TempDir()
	for rel, src := range map[string]string{
		"synapse.yaml": "version: 1\nrepos:\n  - name: core\n    path: core\n  - name: api\n    path: api\n",
		"core/src/Query.cs": `namespace Core.Auth;
public interface IHolder { }
public class User : IHolder { public Guid Id { get; set; } }
public class Request { public User User { get; set; } }
public interface IUsers { Task<User> LoadAsync(int id); }
public interface IQuery
{
    Task<bool> EnabledAsync(IEnumerable<Guid> ids);
    Task<bool> EnabledAsync(IHolder user);
}
public class Query : IQuery
{
    public Task<bool> EnabledAsync(IEnumerable<Guid> ids) => null;
    public Task<bool> EnabledAsync(IHolder user) => null;
}
`,
		"core/src/V1.cs": `namespace Core.Pam;
public interface IEnableCommand { Task RunAsync(int id); }
public class EnableCommand : IEnableCommand { public Task RunAsync(int id) => null; }
`,
		"core/src/V2.cs": `namespace Core.Pam.V2;
public interface IEnableCommand { Task RunAsync(int id); }
public class EnableCommand : IEnableCommand { public Task RunAsync(int id) => null; }
`,
		"api/src/Gate.cs": `using Core.Auth;
using Core.Pam;
using Next = Core.Pam.V2;
namespace Api;
public class Gate
{
    private readonly IQuery _query;
    private readonly IUsers _users;
    private readonly IEnableCommand _old;
    private readonly Next.IEnableCommand _new;
    public async Task Local() { var user = await _users.LoadAsync(1); await _query.EnabledAsync(user); }
    public Task Member(Request request) => _query.EnabledAsync(request.User);
    public Task Ids(IEnumerable<User> users) => _query.EnabledAsync(users.Select(u => u.Id));
    public Task Old() => _old.RunAsync(1);
    public Task New() => _new.RunAsync(1);
}
`,
	} {
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	yaml, data := filepath.Join(ws, "synapse.yaml"), t.TempDir()
	const query = "repo://core/src/Query.cs#method:"
	for run := 0; run < 2; run++ {
		runCLI(t, "index", "--workspace", yaml, "--data-dir", data)
		for sym, want := range map[string]string{
			query + "IQuery.EnabledAsync(IHolder)":                      "api Gate.Local\napi Gate.Member\ncore Query.EnabledAsync",
			query + "Query.EnabledAsync(IHolder)":                       "api Gate.Local\napi Gate.Member",
			query + "IQuery.EnabledAsync(IEnumerable<Guid>)":            "api Gate.Ids\ncore Query.EnabledAsync",
			query + "Query.EnabledAsync(IEnumerable<Guid>)":             "api Gate.Ids",
			"repo://core/src/V1.cs#method:IEnableCommand.RunAsync(int)": "api Gate.Old\ncore EnableCommand.RunAsync",
			"repo://core/src/V1.cs#method:EnableCommand.RunAsync(int)":  "api Gate.Old",
			"repo://core/src/V2.cs#method:IEnableCommand.RunAsync(int)": "api Gate.New\ncore EnableCommand.RunAsync",
			"repo://core/src/V2.cs#method:EnableCommand.RunAsync(int)":  "api Gate.New",
		} {
			if got := strings.Join(affectedSymbols(t, yaml, data, sym), "\n"); got != want {
				t.Errorf("run %d: affected %s:\n%s\nwant:\n%s", run, sym, got, want)
			}
		}
	}
}
