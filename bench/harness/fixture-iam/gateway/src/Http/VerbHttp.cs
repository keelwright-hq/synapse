using System.Net.Http;
using System.Threading.Tasks;
namespace Brightwater.Gateway;
public class VerbHttp
{
    private readonly HttpClient _http;
    public VerbHttp(HttpClient http) { _http = http; }

    public Task<HttpResponseMessage> HttpGetAsync(string url, string token) =>
        SendCore(HttpMethod.Get, url, token);
    public Task<HttpResponseMessage> HttpPostAsync(string url, object body, string token) =>
        SendCore(HttpMethod.Post, url, token);
    private Task<HttpResponseMessage> SendCore(HttpMethod method, string url, string token)
    {
        var request = new HttpRequestMessage(method, url);
        return _http.SendAsync(request);
    }

    public Task<HttpResponseMessage> HttpPostSignedAsync(string url, string token)
    {
        var request = new HttpRequestMessage(PickVerb(token), url);
        return _http.SendAsync(request);
    }
    public Task<HttpResponseMessage> ForwardAsync(string url, string token) =>
        _http.SendAsync(new HttpRequestMessage(PickVerb(token), url));
    private static HttpMethod PickVerb(string token) => token == "" ? HttpMethod.Get : HttpMethod.Post;
}
