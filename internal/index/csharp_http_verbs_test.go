package index_test

import "testing"

// The HTTP method of a call through a C# wrapper is the one its request is
// sent with (SYN-184): a verb passed as an argument, through any number of
// wrappers, then the request's own verb, then a verb in the wrapper's name.
func TestCSharpWrapperVerbs(t *testing.T) {
	store := indexSources(t, map[string]string{
		"src/Api.cs": `using System.Net.Http;
namespace Shop;
public class Api
{
    private readonly HttpClient _http;
    public Api(HttpClient http) { _http = http; }
    public Task HttpPostAsync(string url, object body) => SendMiddle(url, HttpMethod.Post);
    private Task SendMiddle(string url, HttpMethod verb) => SendCore(verb, url);
    private Task SendCore(HttpMethod m, string url) => _http.SendAsync(new HttpRequestMessage(m, url));
    public Task GetResponseAsync(string url, HttpMethod m) => SendCore(m, url);
    public Task GetTokenAsync(string url) => _http.PostAsync(url, null);
    public Task HttpDeletePickedAsync(string url) => _http.SendAsync(new HttpRequestMessage(Pick(), url));
    public Task SendPickedAsync(string url) => _http.SendAsync(new HttpRequestMessage(Pick(), url));
    public Task SendEither(string url, bool write)
    {
        if (write) return _http.PostAsync(url, null);
        return _http.GetAsync(url);
    }
    public Task SendEitherCore(string url, bool write) =>
        write ? SendCore(HttpMethod.Post, url) : SendCore(HttpMethod.Get, url);
    private HttpMethod Pick() => HttpMethod.Get;
}
`,
		"src/Base.cs": `using System.Net.Http;
namespace Shop;
public abstract class ApiBase
{
    protected readonly HttpClient _client;
}
`,
		"src/Derived.cs": `using System.Net.Http;
namespace Shop;
public class Derived : ApiBase
{
    public Task SendVia(string url, HttpMethod m) => _client.SendAsync(new HttpRequestMessage(m, url));
}
`,
		"src/Caller.cs": `using System.Net.Http;
namespace Shop;
public class Caller
{
    private readonly Api _api;
    private readonly Derived _derived;
    public Task Chain() => _api.HttpPostAsync("/api/items/chain", null);
    public Task Passed() => _api.GetResponseAsync("/api/items/passed", HttpMethod.Put);
    public Task Unread(HttpMethod m) => _api.GetResponseAsync("/api/items/unread", m);
    public Task Token() => _api.GetTokenAsync("/api/items/token");
    public Task Named() => _api.HttpDeletePickedAsync("/api/items/named");
    public Task Picked() => _api.SendPickedAsync("/api/items/picked");
    public Task Either() => _api.SendEither("/api/items/either", true);
    public Task EitherCore() => _api.SendEitherCore("/api/items/eithercore", true);
    public Task Inherited() => _derived.SendVia("/api/items/inherited", HttpMethod.Patch);
}
`,
	})
	wantCalls(t, clientCalls(t, store),
		"Caller.Chain POST [] /api/items/chain",
		"Caller.Passed PUT [] /api/items/passed",
		"Caller.Unread * [] /api/items/unread",
		"Caller.Token POST [] /api/items/token",
		"Caller.Named DELETE [] /api/items/named",
		"Caller.Picked * [] /api/items/picked",
		"Caller.Either * [] /api/items/either",
		"Caller.EitherCore * [] /api/items/eithercore",
		"Caller.Inherited PATCH [] /api/items/inherited",
	)
}
