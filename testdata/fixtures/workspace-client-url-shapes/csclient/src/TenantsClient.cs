using System.Net.Http;
using System.Net.Http.Json;
using System.Threading.Tasks;
namespace Shop.Client;
public class TenantsClient
{
    private readonly HttpClient _http;
    private readonly string _baseUrl;
    public TenantsClient(HttpClient http, string baseUrl) { _http = http; _baseUrl = baseUrl; }

    public Task<string> List(string t) => _http.GetStringAsync($"{Routes.ItemsBase}/{t}/items");
    public Task<string> Count(string t) => Fetch($"{_baseUrl}{Routes.TenantPrefix}{t}/items/count");
    public Task<string> External(string t) => _http.GetStringAsync($"{Routes.Elsewhere}/{t}/items");
    public Task<string> Unknown(string t) => _http.GetStringAsync($"{Settings.Missing}/{t}/items");

    private async Task<string> Fetch(string url) => await _http.GetStringAsync(url);
}
