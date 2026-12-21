package index_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// C# calls with explicit type arguments, overloads that differ in optional
// parameters or generic arity, locals of built-in types, overloads that
// still tie (linked to each, marked tied_overload), `this.M()` to a base
// type, and locals typed by generic factories (ADR-012).
func TestIndexerCSharpGenericsAndTiedOverloads(t *testing.T) {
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
	write("src/net/Http.cs", `using System.Threading.Tasks;
namespace Demo.Net;
public class Parser {}
public class Reply {}
public class Http {
    public Task<T> GetAsync<T>(string url, string token, string op = "", Parser p = null, string src = null) => default;
    public Task<Reply> GetAsync(string url, string token, string op = "", string src = null) => default;
    public Task<Reply> PostAsync(string url, object body, string token, string op = "", string src = null) => default;
    public Task<Reply> PostAsync(string url, object body, string token, bool all, string op = "", string src = null) => default;
    public T Map<T, U>(U value) => default;
    public T Map<T>(object value) => default;
    public void Send(string url, string op = "") {}
    public void Send(string url, int retries = 0) {}
}
public interface IQueue { void Put(string key, string tag = ""); void Put(string key, int prio = 0); }
public class Queue : IQueue { public void Put(string key, string tag = "") {} public void Put(string key, int prio = 0) {} }
`)
	write("src/app/Repo.cs", `using System;
using System.Threading.Tasks;
using Demo.Net;
namespace Demo.App;
public class Repo {
    private readonly Http _http;
    private readonly IQueue _queue;
    private const string tok = "t";
    public Repo(Http http, IQueue queue) { _http = http; _queue = queue; }
    string Lookup() => "x";
    public async Task<int> CountGeneric(string t) => await _http.GetAsync<int>($"/api/{t}/count", tok);
    public async Task<Reply> CountPlain(string t) => await _http.GetAsync($"/api/{t}/count", tok);
    public async Task SaveVar(object o) { var id = Lookup(); await _http.PostAsync("/api/x", o, tok, id); }
    public async Task SaveString(object o) { string id = Lookup(); await _http.PostAsync("/api/x", o, tok, id); }
    public async Task SaveBool(object o) { await _http.PostAsync("/api/x", o, tok, true); }
    public async Task SaveUnknown(object o, Guid g) { await _http.PostAsync("/api/x", o, tok, g.Thing); }
    public int MapOne(object v) => _http.Map<int>(v);
    public int MapTwo(string v) => _http.Map<int, string>(v);
    public void SendTie(string u) { _http.Send(u); }
    public void SendPick(string u) { _http.Send(u, 3); }
    public void PutTie(string k) { _queue.Put(k); }
}
`)
	write("src/base/Base.cs", `namespace Demo.Core;
public abstract class Base {
    protected string SendGet(string url) => url;
    protected T SendGetT<T>(string url) => default;
}
`)
	write("src/app/Derived.cs", `using Demo.Core;
namespace Demo.App;
public class Derived : Base {
    public string A() => SendGet("/a");
    public string B() => this.SendGet("/b");
    public int C() => SendGetT<int>("/c");
}
`)
	write("src/app/Locals.cs", `using System;
using Microsoft.Extensions.DependencyInjection;
namespace Demo.App;
public interface IItems { void List(); }
public class Items : IItems { public void List() {} }
public class Context { public T Get<T>() => default; }
public class Locals {
    private readonly Context _ctx;
    private readonly IServiceProvider _sp;
    public void ByRepoGeneric() { var c = _ctx.Get<IItems>(); c.List(); }
    public void ByContainer() { var c = _sp.GetRequiredService<IItems>(); c.List(); }
}
`)

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	calls := func(id graph.NodeID) string {
		t.Helper()
		if _, err := store.GetNode(id); err != nil {
			t.Fatalf("node %s: %v", id, err)
		}
		es, err := store.OutEdges(id, "calls")
		if err != nil {
			t.Fatal(err)
		}
		var to []string
		for _, e := range es {
			s := string(e.To)
			if e.Props["dispatch"] != "" {
				s += " (impl)"
			}
			if e.Props["match"] == "tied_overload" {
				s += " (tied)"
			}
			to = append(to, s)
		}
		sort.Strings(to)
		return strings.Join(to, "\n")
	}
	j := func(xs ...string) string { sort.Strings(xs); return strings.Join(xs, "\n") }
	const (
		n = "method:src/net/Http.cs#"
		r = "method:src/app/Repo.cs#"
		d = "method:src/app/Derived.cs#"
		b = "method:src/base/Base.cs#"
		l = "method:src/app/Locals.cs#"
	)
	getT := n + "Http.GetAsync(string,string,string,Parser,string)"
	get := n + "Http.GetAsync(string,string,string,string)"
	postOp := n + "Http.PostAsync(string,object,string,string,string)"
	postAll := n + "Http.PostAsync(string,object,string,bool,string,string)"
	for _, c := range []struct {
		caller graph.NodeID
		want   string
	}{
		// `<int>` picks the generic overload; no type arguments rule out a
		// generic method whose T appears in no parameter.
		{r + "Repo.CountGeneric(string)", j(getT)},
		{r + "Repo.CountPlain(string)", j(get)},
		// A string local (declared, or `var` from a method returning
		// string) picks the string overload, not the bool one.
		{r + "Repo.SaveVar(object)", j(postOp, r+"Repo.Lookup()")},
		{r + "Repo.SaveString(object)", j(postOp, r+"Repo.Lookup()")},
		{r + "Repo.SaveBool(object)", j(postAll)},
		// An argument of unknown type fits both: linked to each, marked.
		{r + "Repo.SaveUnknown(object,Guid)", j(postOp+" (tied)", postAll+" (tied)")},
		// The type-argument count picks between generic overloads.
		{r + "Repo.MapOne(object)", j(n + "Http.Map(object)")},
		{r + "Repo.MapTwo(string)", j(n + "Http.Map(U)")},
		// Send(u) fits both optional-parameter overloads equally.
		{r + "Repo.SendTie(string)", j(n+"Http.Send(string,string)"+" (tied)", n+"Http.Send(string,int)"+" (tied)")},
		{r + "Repo.SendPick(string)", j(n + "Http.Send(string,int)")},
		// A tie through an interface also reaches each implementation.
		{r + "Repo.PutTie(string)", j(n+"IQueue.Put(string,string) (tied)", n+"IQueue.Put(string,int) (tied)", n+"Queue.Put(string,string) (impl) (tied)", n+"Queue.Put(string,int) (impl) (tied)")},
		// Base type in another directory: bare, `this.` and generic calls.
		{d + "Derived.A()", j(b + "Base.SendGet(string)")},
		{d + "Derived.B()", j(b + "Base.SendGet(string)")},
		{d + "Derived.C()", j(b + "Base.SendGetT(string)")},
		// `T Get<T>()` in the repo, and a container lookup from a library.
		{l + "Locals.ByRepoGeneric()", j(l+"Context.Get()", l+"IItems.List()", l+"Items.List() (impl)")},
		{l + "Locals.ByContainer()", j(l+"IItems.List()", l+"Items.List() (impl)", "symbol:_sp.GetRequiredService")},
	} {
		if got := calls(c.caller); got != c.want {
			t.Errorf("%s calls\n got:\n%s\nwant:\n%s", c.caller, got, c.want)
		}
	}
}
