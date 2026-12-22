package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// SYN-174 follow-up: a `using Items = Lib.Clients.IItemsClient;` alias in one
// workspace member linked nothing to the type another member declares,
// because cross-member visibility looked only at namespace usings.
func TestWorkspaceCSharpUsingAliasAcrossMembers(t *testing.T) {
	ws := t.TempDir()
	files := map[string]string{
		"synapse.yaml": "version: 1\nrepos:\n  - name: lib\n    path: lib\n  - name: app\n    path: app\n",
		"lib/src/IItemsClient.cs": `namespace Lib.Clients;
public interface IItemsClient { object Fetch(); }
`,
		// The app member declares its own IItemsClient in its own namespace:
		// the alias still means the library's.
		"app/src/Own.cs": `namespace App;
public interface IItemsClient { object Fetch(); }
public class W
{
    private readonly IItemsClient _own;
    public object Run() => _own.Fetch();
}
`,
		"app/src/U.cs": `using Items = Lib.Clients.IItemsClient;
namespace App;
public class U
{
    private readonly Items _i;
    public U(Items i) { _i = i; }
    public object Run() => _i.Fetch();
}
`,
		"app/src/V.cs": `namespace App
{
    using Other = global::Lib.Clients.IItemsClient;
    public class V
    {
        private readonly Other _o;
        public object Run() => _o.Fetch();
    }
}
`,
	}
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
	runCLI(t, "index", "--workspace", yaml, "--data-dir", data)

	check := func(sym string, want ...string) {
		t.Helper()
		if got := affectedSymbols(t, yaml, data, sym); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("affected %s:\n%s\nwant:\n%s", sym, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	check("repo://lib/src/IItemsClient.cs#method:IItemsClient.Fetch()", "app U.Run", "app V.Run")
	check("repo://app/src/Own.cs#method:IItemsClient.Fetch()", "app W.Run")
	check("repo://lib/src/IItemsClient.cs#type:IItemsClient", "app U", "app U.Run", "app U.U", "app V", "app V.Run")
}

// An alias of one library type leaves the file's other uses of that name
// alone, across members: through a using, and through a namespace alias.
func TestWorkspaceCSharpUsingAliasLeavesOtherTypes(t *testing.T) {
	ws := t.TempDir()
	files := map[string]string{
		"synapse.yaml": "version: 1\nrepos:\n  - name: core\n    path: core\n  - name: ef\n    path: ef\n  - name: app\n    path: app\n",
		"core/User.cs": "namespace Core.Entities;\npublic class User { public void SetId() {} }\n",
		"ef/User.cs":   "namespace Ef.Models;\npublic class User { public void Track() {} }\n",
		"core/V1.cs":   "namespace Core.Revoke.V1;\npublic interface IRevoke { void One(); }\n",
		"core/V2.cs":   "namespace Core.Revoke.V2;\npublic interface IRevoke { void Two(); }\n",
		"app/Seeder.cs": `using Core.Entities;
using EfUser = Ef.Models.User;
namespace App;
public class Seeder
{
    public void Plain(User u) { u.SetId(); }
    public void Aliased(EfUser u) { u.Track(); }
}
`,
		"app/Controller.cs": `using V1Revoke = Core.Revoke.V1.IRevoke;
using V2 = Core.Revoke.V2;
namespace App;
public class Controller
{
    public void Old(V1Revoke r) { r.One(); }
    public void New(V2.IRevoke r) { r.Two(); }
}
`,
	}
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
	runCLI(t, "index", "--workspace", yaml, "--data-dir", data)
	for sym, want := range map[string]string{
		"repo://core/User.cs#type:User":           "app Seeder.Plain",
		"repo://ef/User.cs#type:User":             "app Seeder.Aliased",
		"repo://core/User.cs#method:User.SetId()": "app Seeder.Plain",
		"repo://ef/User.cs#method:User.Track()":   "app Seeder.Aliased",
		"repo://core/V1.cs#type:IRevoke":          "app Controller.Old",
		"repo://core/V2.cs#type:IRevoke":          "app Controller.New",
		"repo://core/V1.cs#method:IRevoke.One()":  "app Controller.Old",
		"repo://core/V2.cs#method:IRevoke.Two()":  "app Controller.New",
	} {
		if got := strings.Join(affectedSymbols(t, yaml, data, sym), ", "); got != want {
			t.Errorf("affected %s: %q, want %q", sym, got, want)
		}
	}
}

// A class that names a library type and, through an alias, its own member's
// type of the same name keeps both links: Repository<Plan, EfPlan>.
func TestWorkspaceCSharpAliasOfOwnTypeKeepsItsLink(t *testing.T) {
	ws := t.TempDir()
	files := map[string]string{
		"synapse.yaml":  "version: 1\nrepos:\n  - name: core\n    path: core\n  - name: ef\n    path: ef\n",
		"core/Plan.cs":  "namespace Core.Entities;\npublic class Plan { }\n",
		"ef/Plan.cs":    "namespace Ef.Models;\npublic class Plan { }\n",
		"ef/Generic.cs": "namespace Ef.Repositories;\npublic class Repository<T, TEntity> { }\n",
		"ef/PlanRepository.cs": `using Core.Entities;
using EfPlan = Ef.Models.Plan;
namespace Ef.Repositories;
public class PlanRepository : Repository<Plan, EfPlan>
{
    public Plan Get() { return null; }
    public void Copy(Plan from, EfPlan to) { }
}
`,
	}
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
	runCLI(t, "index", "--workspace", yaml, "--data-dir", data)
	for sym, want := range map[string]string{
		"repo://core/Plan.cs#type:Plan": "ef PlanRepository, ef PlanRepository.Copy, ef PlanRepository.Get",
		"repo://ef/Plan.cs#type:Plan":   "ef PlanRepository, ef PlanRepository.Copy",
	} {
		if got := strings.Join(affectedSymbols(t, yaml, data, sym), ", "); got != want {
			t.Errorf("affected %s: %q, want %q", sym, got, want)
		}
	}
}
