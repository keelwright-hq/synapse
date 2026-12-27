package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Bitwarden: IProviderService is declared in Core and implemented in another
// project, so `affected ProviderService.InviteUserAsync` listed no caller,
// while the callers go through the interface in a third member.
func TestWorkspaceCSharpCallsReachImplementationsInOtherMembers(t *testing.T) {
	ws := t.TempDir()
	files := map[string]string{
		"synapse.yaml": "version: 1\nrepos:\n  - name: core\n    path: core\n  - name: licensed\n    path: licensed\n  - name: api\n    path: api\n",
		"core/src/IProviders.cs": `namespace Core.Services;
public interface IProviders { void Invite(string mail); void Invite(string mail, int seats); }
public class Signup
{
    private readonly IProviders _providers;
    public void Finish(string mail) => _providers.Invite(mail);
}
`,
		// Two interfaces inherit one method; each has its own class.
		"core/src/Stores.cs": `namespace Core.Services;
public interface IStore<T> { void Save(T item); }
public class Order { }
public class User { }
public interface IOrderStore : IStore<Order> { }
public interface IUserStore : IStore<User> { }
public interface IHub { void Ping(); }
`,
		"licensed/src/Providers.cs": `using Core.Services;
namespace Licensed;
public class Providers : IProviders
{
    public void Invite(string mail) { }
    public void Invite(string mail, int seats) { }
}
public class OrderStore : IOrderStore { public void Save(Order item) { } }
public class UserStore : IUserStore { public void Save(User item) { } }
public class LicensedJobs
{
    private readonly IProviders _providers;
    public void Nightly() => _providers.Invite("a");
}
`,
		"licensed/tests/FakeProviders.cs": `using Core.Services;
namespace Licensed.Tests;
public class FakeProviders : IProviders
{
    public void Invite(string mail) { }
    public void Invite(string mail, int seats) { }
}
`,
		"api/src/Controllers.cs": `using Core.Services;
namespace Api;
public class ProvidersController
{
    private readonly IProviders _providers;
    private readonly IOrderStore _orders;
    private readonly IUserStore _users;
    private readonly IHub _hub;
    public void Post(string mail) => _providers.Invite(mail);
    public void PostSeats(string mail) => _providers.Invite(mail, 3);
    public void SaveOrder(Order o) => _orders.Save(o);
    public void SaveUser(User u) => _users.Save(u);
    public void Ping() => _hub.Ping();
}
`,
	}
	// More implementations than one call links to.
	var hubs strings.Builder
	hubs.WriteString("using Core.Services;\nnamespace Licensed;\n")
	for i := 0; i < 17; i++ {
		fmt.Fprintf(&hubs, "public class Hub%d : IHub { public void Ping() { } }\n", i)
	}
	files["licensed/src/Hubs.cs"] = hubs.String()
	for rel, src := range files {
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	yaml := filepath.Join(ws, "synapse.yaml")
	data := t.TempDir()
	const impl = "repo://licensed/src/Providers.cs#method:"
	want := map[string][]string{
		impl + "Providers.Invite(string)":                                            {"api ProvidersController.Post", "core Signup.Finish", "licensed LicensedJobs.Nightly"},
		impl + "Providers.Invite(string,int)":                                        {"api ProvidersController.PostSeats"},
		impl + "OrderStore.Save(Order)":                                              {"api ProvidersController.SaveOrder"},
		impl + "UserStore.Save(User)":                                                {"api ProvidersController.SaveUser"},
		"repo://licensed/tests/FakeProviders.cs#method:FakeProviders.Invite(string)": nil,
		"repo://licensed/src/Hubs.cs#method:Hub3.Ping()":                             nil,
	}
	// Twice: the second run has no changed files and must give the same graph.
	for run := 0; run < 2; run++ {
		runCLI(t, "index", "--workspace", yaml, "--data-dir", data)
		for sym, callers := range want {
			if got := affectedSymbols(t, yaml, data, sym); strings.Join(got, "\n") != strings.Join(callers, "\n") {
				t.Errorf("run %d: affected %s:\n%s\nwant:\n%s", run, sym, strings.Join(got, "\n"), strings.Join(callers, "\n"))
			}
		}
		out := string(runCLI(t, "query", "affected", "--workspace", yaml, "--data-dir", data, impl+"Providers.Invite(string,int)"))
		if !strings.Contains(out, "calls_impl") {
			t.Errorf("run %d: the call is not labelled calls_impl:\n%s", run, out)
		}
	}
}
