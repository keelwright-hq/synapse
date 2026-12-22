package index_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// A C# method passed as an argument (`Execute(_client.FindAsync, id)`) links
// the caller to it, marked method_group; a property, field, local or unknown
// receiver in the same position links nothing.
func TestIndexerCSharpMethodGroups(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("src/lib/Client.cs", `using System.Threading.Tasks;
namespace Demo.Lib;
public class ClientBase { public Task<string> PingAsync(string id) => null; public string Label() => ""; }
public class Client : ClientBase {
    public string Name { get; set; }
    public string Label { get; set; }
    public Task<string> FindAsync(string id) => null;
    public Task<T> LoadAsync<T>(string id) => null;
    public string Pick(string id) => id;
    public string Pick(int id) => "";
}
public interface IStore { string Read(string key); }
public class FileStore : IStore { public string Read(string key) => key; }
public static class Parser { public static int Parse(string s) => 0; }
// Declares methods with the names of Client's properties, so a name-only
// match would link here.
public class Decoy { public string Name() => ""; public void FindAsync() {} public void Total() {} }
`)
	write("src/app/BaseLookup.cs", `namespace Demo.App;
public class BaseLookup { protected string Shared(string s) => s; }
`)
	write("src/app/Lookup.cs", `using System;
using System.Threading.Tasks;
using Demo.Lib;
using P = Demo.Lib.Parser;
namespace Demo.App;
public class Lookup : BaseLookup {
    private readonly Client _client;
    private readonly IStore _store;
    private int Total;
    static T Execute<T>(Func<string, T> fn, string arg) => fn(arg);
    static void Show(object o) {}
    string Local(string s) => s;
    public object Field(string id) => Execute(_client.FindAsync, id);
    public object ViaThis(string id) => Execute(this._client.FindAsync, id);
    public object Param(Client c, string id) => Execute(c.FindAsync, id);
    public object Named(string id) => Execute(arg: id, fn: _client.FindAsync);
    public object Cast(string id) => Execute((Func<string, Task<string>>)_client.FindAsync, id);
    public object Generic(string id) => Execute(_client.LoadAsync<int>, id);
    public object Inherited(string id) => Execute(_client.PingAsync, id);
    public object Overloaded(string id) => Execute(_client.Pick, id);
    public object Interface(string id) => Execute(_store.Read, id);
    public object Static(string id) => Execute(Parser.Parse, id);
    public object StaticAlias(string id) => Execute(P.Parse, id);
    public object Bare(string id) => Execute(Local, id);
    public object BareThis(string id) => Execute(this.Local, id);
    public object BareBase(string id) => Execute(Shared, id);
    public object Created() => new Lazy<string>(Local);
    public async Task<object> Both(string id) { await _client.FindAsync(id); return Execute(_client.FindAsync, id); }
    public void Property() { Show(_client.Name); }
    public void HidingProperty() { Show(_client.Label); }
    public void OwnField() { Show(Total); }
    public void ShadowedByLocal() { Func<string, string> Local = null; Show(Local); }
    public void Unknown(dynamic d) { var x = External.Make(); Show(x.FindAsync); Show(External.FindAsync); Show(Get().FindAsync); }
    Client Get() => null;
}
public class Lazies {
    static readonly Lazy<int> Other = new Lazy<int>(Parser.Parse);
    static readonly Lazy<string> Own = new Lazy<string>(Make);
    static string Make() => "";
}
// A property here with the name of a Client method hides nothing.
public class Result { public string FindAsync { get; set; } }
`)

	store := memory.New()
	edges := func(caller graph.NodeID) string {
		out, err := store.OutEdges(caller, parse.EdgeCalls)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range out {
			to := string(e.To)
			if strings.HasPrefix(to, "symbol:") || strings.Contains(to, "Lookup.Execute") || strings.Contains(to, "Lookup.Show") || strings.Contains(to, "Lookup.Get(") {
				continue
			}
			_, sym, _ := strings.Cut(to, "#")
			if e.Props[parse.PropMatch] != "" {
				sym += " " + e.Props[parse.PropMatch]
			}
			if e.Props[parse.PropDispatch] != "" {
				sym += " impl"
			}
			got = append(got, sym)
		}
		sort.Strings(got)
		return strings.Join(got, "; ")
	}
	const find = "Client.FindAsync(string) method_group"
	want := map[string]string{
		"Field(string)":        find,
		"ViaThis(string)":      find,
		"Param(Client,string)": find,
		"Named(string)":        find,
		"Cast(string)":         find,
		"Generic(string)":      "Client.LoadAsync(string) method_group",
		"Inherited(string)":    "ClientBase.PingAsync(string) method_group",
		"Overloaded(string)":   "Client.Pick(int) tied_overload; Client.Pick(string) tied_overload",
		"Interface(string)":    "FileStore.Read(string) method_group impl; IStore.Read(string) method_group",
		"Static(string)":       "Parser.Parse(string) method_group",
		"StaticAlias(string)":  "Parser.Parse(string) method_group",
		"Bare(string)":         "Lookup.Local(string) method_group",
		"BareThis(string)":     "Lookup.Local(string) method_group",
		"BareBase(string)":     "BaseLookup.Shared(string) method_group",
		"Created()":            "Lookup.Local(string) method_group",
		// Called by name too: the plain call edge wins.
		"Both(string)":      "Client.FindAsync(string)",
		"Property()":        "",
		"HidingProperty()":  "",
		"OwnField()":        "",
		"ShadowedByLocal()": "",
		"Unknown(dynamic)":  "",
	}
	// Twice: the second run has no changed files and must give the same graph.
	for run := 0; run < 2; run++ {
		if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
			t.Fatal(err)
		}
		for m, w := range want {
			if got := edges(graph.NodeID("method:src/app/Lookup.cs#Lookup." + m)); got != w {
				t.Errorf("run %d: %s calls %q, want %q", run, m, got, w)
			}
		}
		// A field initializer belongs to the type; its own methods are not
		// linked yet.
		if got := edges("type:src/app/Lookup.cs#Lazies"); got != "Parser.Parse(string) method_group" {
			t.Errorf("run %d: Lazies calls %q", run, got)
		}
	}
}
