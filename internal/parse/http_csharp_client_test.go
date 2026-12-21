package parse

import (
	"sort"
	"strings"
	"testing"
)

// httpProps lists every node's HTTP client props as "id prop value".
func httpProps(t *testing.T, path, src string) []string {
	t.Helper()
	res, err := ParseSource(nil, path, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range res.Nodes {
		for _, k := range []string{PropHTTPCalls, PropHTTPWrapper, PropEnvReads} {
			if v := n.Props[k]; v != "" {
				out = append(out, string(n.ID)+" "+k+" "+v)
			}
		}
	}
	sort.Strings(out)
	return out
}

func TestHTTPCSharpClientCalls(t *testing.T) {
	src := `
using System.Net.Http;
using System.Net.Http.Json;

namespace Edge;

public static class Routes { public const string Orders = "api/orders"; }

public sealed class OrdersGateway
{
    private readonly HttpClient _http;
    private readonly IOrdersClient _orders;
    private static readonly string Health = "/health/deep";

    public OrdersGateway(HttpClient http, IOrdersClient orders, IConfiguration config)
    {
        _http = http;
        _orders = orders;
        _http.BaseAddress = new Uri(config["Services:Orders"]);
    }

    public Task<Order?> Get(int id) => _http.GetFromJsonAsync<Order>($"{Routes.Orders}/{id}?expand=lines");
    public Task<HttpResponseMessage> Create(Order o) => this._http.PostAsJsonAsync(Routes.Orders, o);
    public Task<string> Other(string id) => _orders.GetAsync(id);
    public Task Ping() => _http.GetAsync(Health);

    public async Task Cancel(int id)
    {
        var req = new HttpRequestMessage(HttpMethod.Post, $"api/orders/{id}/cancel");
        await _http.SendAsync(req);
        await _http.SendAsync(new HttpRequestMessage { Method = HttpMethod.Delete, RequestUri = new Uri($"api/orders/{id}", UriKind.Relative) });
    }
}

public class Shipping(HttpClient client)
{
    public Task<string> Rates() => client.GetStringAsync("rates/current");
}

public class Billing
{
    private readonly HttpClient _c = new HttpClient { BaseAddress = new Uri("https://billing.internal/api/v1/") };
    private readonly IHttpClientFactory _factory;

    public Task Invoices() => _c.GetAsync("invoices");
    public Task Root() => _c.DeleteAsync("/admin/cache");
    public Task Abs() => _c.GetAsync("https://other.example.com/api/things/1");

    public async Task Env()
    {
        using var c = new HttpClient();
        c.BaseAddress = new Uri(Environment.GetEnvironmentVariable("PEOPLE_URL"));
        await c.PutAsync("api/people/sync", null);
        var named = _factory.CreateClient("search");
        await named.GetAsync("api/search/suggest");
    }

    private Task<T?> GetJson<T>(string path) => _c.GetFromJsonAsync<T>(path);
    public Task<Invoice?> One(string id) => GetJson<Invoice>($"invoices/{id}");
}
`
	want := []string{
		// An absolute URL stands alone; a literal base joins as HttpClient does.
		"method:Edge/Gateway.cs#Billing.Abs() http_calls direct|||GET|//|/api/things/1||47",
		"method:Edge/Gateway.cs#Billing.Env() env_reads PEOPLE_URL",
		// CreateClient("search") with no AddHttpClient("search") here: no base.
		"method:Edge/Gateway.cs#Billing.Env() http_calls direct|||PUT|PEOPLE_URL|/api/people/sync||53,direct|||GET||/api/search/suggest||55",
		"method:Edge/Gateway.cs#Billing.GetJson(string) http_wrapper 0|GET|",
		"method:Edge/Gateway.cs#Billing.Invoices() http_calls direct|||GET|//|/api/v1/invoices||45",
		"method:Edge/Gateway.cs#Billing.One(string) http_calls wrapper|GetJson|0|GET||/invoices/{}||59",
		"method:Edge/Gateway.cs#Billing.Root() http_calls direct|||DELETE|//|/admin/cache||46",
		"method:Edge/Gateway.cs#OrdersGateway.Cancel(int) http_calls direct|||POST|SERVICES__ORDERS|/api/orders/{}/cancel||30,direct|||DELETE|SERVICES__ORDERS|/api/orders/{}||31",
		"method:Edge/Gateway.cs#OrdersGateway.Create(Order) http_calls direct|||POST|SERVICES__ORDERS|/api/orders||23",
		"method:Edge/Gateway.cs#OrdersGateway.Get(int) http_calls direct|||GET|SERVICES__ORDERS|/api/orders/{}||22",
		// A string parameter passed on: a call only if GetAsync proves to be a wrapper.
		"method:Edge/Gateway.cs#OrdersGateway.Other(string) http_calls wrapper|GetAsync|0|GET|||0|24",
		"method:Edge/Gateway.cs#OrdersGateway.Ping() http_calls direct|||GET|SERVICES__ORDERS|/health/deep||25",
		// A primary-constructor HttpClient with no base: not same-origin.
		"method:Edge/Gateway.cs#Shipping.Rates() http_calls direct|||GET|TYPEDCLIENT_SHIPPING|/rates/current||37",
		"module:Edge/Gateway.cs env_reads SERVICES__ORDERS,PEOPLE_URL",
	}
	// _orders.GetAsync(id) (IOrdersClient) is not an HTTP call.
	got := httpProps(t, "Edge/Gateway.cs", src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestHTTPCSharpClientRegistrations(t *testing.T) {
	src := `
var builder = WebApplication.CreateBuilder(args);
builder.Services.AddHttpClient("search", c => c.BaseAddress = new Uri(builder.Configuration["SEARCH_URL"]));
builder.Services.AddHttpClient<CatalogClient>(client =>
{
    client.BaseAddress = new Uri("https://catalog.internal/");
});
var app = builder.Build();
var http = new HttpClient();
await http.GetAsync("https://status.example.com/api/status/now");
app.Run();

public class CatalogClient
{
    private readonly HttpClient _http;
    private readonly IHttpClientFactory _f;
    public CatalogClient(HttpClient http, IHttpClientFactory f) { _http = http; _f = f; }
    public Task Items() => _http.GetAsync("api/items/featured");
    public Task Find() => _f.CreateClient("search").GetAsync("api/search/items");
}
`
	want := []string{
		"method:Program.cs#CatalogClient.Find() http_calls direct|||GET|SEARCH_URL|/api/search/items||19",
		"method:Program.cs#CatalogClient.Items() http_calls direct|||GET|//|/api/items/featured||18",
		"module:Program.cs env_reads SEARCH_URL",
		"module:Program.cs http_calls direct|||GET|//|/api/status/now||10",
	}
	got := httpProps(t, "Program.cs", src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Locals of a lambda or local function are their own: a `url` declared in
// one does not replace the method's `url`, and a lambda parameter hides it.
func TestHTTPCSharpClientNestedScopes(t *testing.T) {
	src := `
public class Jobs
{
    private readonly HttpClient _http;

    public async Task Run(IEnumerable<string> ids)
    {
        var url = "api/orders/open";
        var names = ids.Select(i => { var url = "x/y"; return url; });
        string Local() { var url = "a/b"; return url; }
        await _http.GetAsync(url);
        await Task.Run(async () => { var path = "api/jobs/run"; await _http.PostAsync(path, null); });
        await Task.WhenAll(ids.Select(url => _http.DeleteAsync(url)));
        await Task.WhenAll(ids.Select(async (string url) => await _http.PutAsync(url, null)));
    }
}
`
	want := []string{
		"method:Jobs.cs#Jobs.Run(IEnumerable<string>) http_calls direct|||GET|TYPEDCLIENT_JOBS|/api/orders/open||11,direct|||POST|TYPEDCLIENT_JOBS|/api/jobs/run||12",
	}
	got := httpProps(t, "Jobs.cs", src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A readonly instance field belongs to its class: two typed clients in one
// file that both name remoteServiceBaseUrl keep their own paths.
func TestHTTPCSharpClientReadonlyFieldPerClass(t *testing.T) {
	src := `namespace WebApp;
public class OrderingService(HttpClient httpClient)
{
    private readonly string remoteServiceBaseUrl = "/api/Orders/";
    public Task List() => httpClient.GetAsync(remoteServiceBaseUrl);
}
public class BasketService(HttpClient httpClient)
{
    private readonly string remoteServiceBaseUrl = "/api/Basket/";
    public Task Get() => httpClient.GetAsync(this.remoteServiceBaseUrl);
}
`
	want := []string{
		"method:Services.cs#BasketService.Get() http_calls direct|||GET|TYPEDCLIENT_BASKETSERVICE;TYPEDCLIENT__ROOTED|/api/Basket||10",
		"method:Services.cs#OrderingService.List() http_calls direct|||GET|TYPEDCLIENT_ORDERINGSERVICE;TYPEDCLIENT__ROOTED|/api/Orders||5",
	}
	got := httpProps(t, "Services.cs", src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
