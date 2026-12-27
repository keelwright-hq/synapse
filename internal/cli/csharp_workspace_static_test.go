package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Bitwarden: `FullCipherAccess.ForCiphers(ids)` is declared in Core and called
// from another project, and `affected` listed no caller.
func TestWorkspaceCSharpStaticCallsIntoOtherMembers(t *testing.T) {
	ws := t.TempDir()
	for rel, src := range map[string]string{
		"synapse.yaml": "version: 1\nrepos:\n  - name: core\n    path: core\n  - name: api\n    path: api\n",
		"core/src/Access.cs": `namespace Core.Vault;
public class AccessBase { public static int Count(string s) => 0; }
public class Access : AccessBase
{
    public static Access For(string id) => null;
    public static Access For(string id, int n) => null;
    public Access Narrow(string id) => null;
}
`,
		"core/src/Hidden.cs": `namespace Core.Hidden;
public class Secret { public static void Open() { } }
`,
		"api/src/Gate.cs": `using Core.Vault;
namespace Api;
public class Local { public static void Go() { } }
public class Gate
{
    public Access One(string id) { return Access.For(id); }
    public Access Two(string id) { return Access.For(id, 2); }
    public int Inherited(string id) { return Access.Count(id); }
    public void Own() { Local.Go(); }
    public void NotImported() { Secret.Open(); }
}
public class Holder
{
    public Access Access { get; set; }
    public Access Both(string id) { return Access.Narrow(id); }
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
	const access = "repo://core/src/Access.cs#method:"
	for run := 0; run < 2; run++ {
		runCLI(t, "index", "--workspace", yaml, "--data-dir", data)
		for sym, want := range map[string]string{
			access + "Access.For(string)":                    "api Gate.One",
			access + "Access.For(string,int)":                "api Gate.Two",
			access + "AccessBase.Count(string)":              "api Gate.Inherited",
			access + "Access.Narrow(string)":                 "api Holder.Both",
			"repo://api/src/Gate.cs#method:Local.Go()":       "api Gate.Own",
			"repo://core/src/Hidden.cs#method:Secret.Open()": "",
		} {
			if got := strings.Join(affectedSymbols(t, yaml, data, sym), "\n"); got != want {
				t.Errorf("run %d: affected %s:\n%s\nwant:\n%s", run, sym, got, want)
			}
		}
	}
}
