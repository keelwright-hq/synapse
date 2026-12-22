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

// clientCalls lists the client calls of every C# method in store, without
// their lines: "ItemsClient.List GET [tokens] /api/items". The placeholder
// of a typed client that is registered nowhere is left out.
func clientCalls(t *testing.T, store graph.Store) []string {
	t.Helper()
	var out []string
	if err := store.ForEachNode(func(n graph.Node) bool {
		for _, rec := range parse.DecodeRecords(n.Props[parse.PropHTTPClients]) {
			id := string(n.ID)
			id = id[strings.Index(id, "#")+1:]
			id, _, _ = strings.Cut(id, "(")
			var tokens []string
			for _, tok := range parse.SplitTokens(rec[1]) {
				if !strings.HasPrefix(tok, parse.TypedClientPrefix) {
					tokens = append(tokens, tok)
				}
			}
			out = append(out, id+" "+rec[0]+" ["+parse.JoinTokens(tokens)+"] "+rec[2])
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func wantCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("client calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const inheritedClientBase = `using System.Net.Http;
namespace Shop.Shared;
public abstract class ApiClientBase
{
    protected readonly HttpClient _http;
    protected ApiClientBase(HttpClient http) { _http = http; }
}
`

// Calls through an HttpClient that a base class in another file declares are
// client calls (SYN-182): directly, two levels up, through a generic base,
// with this. and base., and where the URL is the method's parameter.
func TestCSharpInheritedHttpClient(t *testing.T) {
	store := indexSources(t, map[string]string{
		"Shared/ApiClientBase.cs": inheritedClientBase,
		"Shared/Mid.cs": `namespace Shop.Shared;
public abstract class Mid<T> : ApiClientBase { protected Mid(HttpClient h) : base(h) { } }
`,
		"Clients/ItemsClient.cs": `using Shop.Shared;
namespace Shop.Clients;
public class ItemsClient : ApiClientBase
{
    public ItemsClient(HttpClient http) : base(http) { }
    public Task<string> List() => _http.GetStringAsync("api/items");
    public Task Add(Item i) => this._http.PostAsJsonAsync($"/api/items/{i.Id}", i);
    public Task Drop(int id) => base._http.DeleteAsync($"/api/items/{id}");
    public Task Send() => _http.SendAsync(new HttpRequestMessage(HttpMethod.Put, "/api/items/all"));
    private Task<string> Raw(string url) => _http.GetStringAsync(url);
    public Task<string> Two() => Raw("/api/raw");
}
`,
		"Clients/DeepClient.cs": `using Shop.Shared;
namespace Shop.Clients;
public class DeepClient(HttpClient h) : Mid<Item>(h)
{
    public async Task<string> Deep() => await _http.GetStringAsync("/api/deep");
}
`,
	})
	wantCalls(t, clientCalls(t, store),
		"DeepClient.Deep GET [] /api/deep",
		"ItemsClient.Add POST [] /api/items/{}",
		"ItemsClient.Drop DELETE [] /api/items/{}",
		"ItemsClient.List GET [] /api/items",
		"ItemsClient.Send PUT [] /api/items/all",
		"ItemsClient.Two GET [] /api/raw",
	)
}

// Another part of a partial class may declare the client, even privately.
func TestCSharpPartialClassHttpClient(t *testing.T) {
	store := indexSources(t, map[string]string{
		"A.cs":     "namespace Shop;\npublic partial class Api { private readonly HttpClient _http; }\n",
		"B.cs":     "namespace Shop;\npublic partial class Api { public Task List() => _http.GetAsync(\"/api/items\"); }\n",
		"Other.cs": "namespace Billing;\npublic partial class Api { public Task Not() => _http.GetAsync(\"/api/other\"); }\n",
	})
	wantCalls(t, clientCalls(t, store), "Api.List GET [] /api/items")
}

// Receivers that are not the inherited HttpClient record no client call.
func TestCSharpInheritedMemberNotHttpClient(t *testing.T) {
	store := indexSources(t, map[string]string{
		"Base.cs": `namespace Shop;
public class Root { protected HttpClient _api; private HttpClient _hidden; protected IStore _store; }
public class Near : Root { protected IStore _api; }
`,
		"Use.cs": `namespace Shop;
public class Use : Near
{
    public Task Hidden() => _hidden.GetAsync("/api/private");
    public Task Nearer() => _api.GetAsync("/api/nearer");
    public Task Store() => _store.GetAsync("/api/store");
    public Task Unknown() => _nowhere.GetAsync("/api/unknown");
}
public class Own : Root
{
    private readonly IStore _api;
    public Task Field() => _api.GetAsync("/api/field");
    public Task Param(IStore _api) => _api.GetAsync("/api/param");
}
public class Free { public Task None() => _api.GetAsync("/api/none"); }
`,
	})
	wantCalls(t, clientCalls(t, store))
}

// The BaseAddress comes from the class that sets it: the derived class, else
// the base class, else the typed-client registration of the derived class.
func TestCSharpInheritedHttpClientBase(t *testing.T) {
	store := indexSources(t, map[string]string{
		"Bases.cs": `namespace Shop;
public class LiteralBase { protected HttpClient Client; public LiteralBase(HttpClient c) { Client = c; Client.BaseAddress = new Uri("http://orders/v1/"); } }
public class ConfigBase { protected HttpClient Client; public ConfigBase(HttpClient c, IConfiguration config) { Client = c; Client.BaseAddress = new Uri(config["Services:Orders"]); } }
public class PlainBase { protected HttpClient Client { get; } }
`,
		"Uses.cs": `namespace Shop;
public class A : LiteralBase
{
    public Task Rel() => Client.GetAsync("items");
    public Task Rooted() => Client.GetAsync("/items");
}
public class B : ConfigBase { public Task Get() => Client.GetAsync("/items"); }
public class C : PlainBase { public Task Get() => Client.GetAsync("/items"); }
public class D : LiteralBase
{
    public D() { Client.BaseAddress = new Uri("http://billing"); }
    public Task Get() => Client.GetAsync("/items");
}
public class E : LiteralBase { public Task Abs() => Client.GetAsync("https://x.example/items"); }
`,
		"Program.cs": `services.AddHttpClient<C>(c => c.BaseAddress = new Uri("https+http://catalog-api"));
`,
	})
	wantCalls(t, clientCalls(t, store),
		"A.Rel GET [//;HOST_ORDERS] /v1/items",
		"A.Rooted GET [//;HOST_ORDERS] /items",
		"B.Get GET [SERVICES__ORDERS] /items",
		"C.Get GET [//;HOST_CATALOG_API] /items",
		"D.Get GET [//] /items",
		"E.Abs GET [//] /items",
	)
}

// A local, or a receiver, that a repo method returns as HttpClient is one.
func TestCSharpHttpClientFromMethod(t *testing.T) {
	store := indexSources(t, map[string]string{
		"Fixture.cs": `namespace Shop;
public abstract class Fixture
{
    protected HttpClient CreateHttpClient(int version) => new HttpClient();
    protected Task<HttpClient> OpenAsync() => null;
    protected IStore OpenStore() => null;
}
`,
		"Tests.cs": `namespace Shop;
public class Tests : Fixture
{
    public async Task Local() { var client = CreateHttpClient(1); await client.GetAsync("/api/items"); }
    public async Task Awaited() { var client = await OpenAsync(); await client.PostAsync("/api/items", null); }
    public async Task Inline() { await CreateHttpClient(2).GetStringAsync("/api/inline"); }
    public async Task Store() { var s = OpenStore(); await s.GetAsync("/api/store"); }
    public async Task Library() { var c = Lib.Open(); await c.GetAsync("/api/library"); }
}
`,
	})
	wantCalls(t, clientCalls(t, store),
		"Tests.Awaited POST [] /api/items",
		"Tests.Inline GET [] /api/inline",
		"Tests.Local GET [] /api/items",
	)
}

// Changing only the base class's file changes the calls in derived classes.
func TestCSharpInheritedHttpClientReindex(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, rel), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store := memory.New()
	run := func() []string {
		t.Helper()
		if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
			t.Fatal(err)
		}
		return clientCalls(t, store)
	}
	write("Base.cs", inheritedClientBase)
	write("Items.cs", "using Shop.Shared;\npublic class Items : ApiClientBase { public Task List() => _http.GetAsync(\"/api/items\"); }\n")
	wantCalls(t, run(), "Items.List GET [] /api/items")
	write("Base.cs", strings.ReplaceAll(inheritedClientBase, "HttpClient", "IStore"))
	wantCalls(t, run())
	write("Base.cs", inheritedClientBase)
	wantCalls(t, run(), "Items.List GET [] /api/items")
}
