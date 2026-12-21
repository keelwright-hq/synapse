using System.Threading.Tasks;
namespace Brightwater.Gateway;
public class CatalogGateway
{
    private readonly ApiHttp _http;
    private readonly string _baseUrl;
    private const string Token = "t";
    public CatalogGateway(ApiHttp http, string baseUrl) { _http = http; _baseUrl = baseUrl; }
    string NextOp() => "op";

    public Task<int> CountForTenant(string tenant) =>
        _http.GetJsonAsync<int>($"{_baseUrl}{Paths.TenantPrefix}{tenant}/items/count", Token);
    public Task<ApiResponse> ItemsForTenant(string tenant) =>
        _http.GetJsonAsync($"{_baseUrl}{Paths.TenantPrefix}{tenant}/items", Token);
    public Task<object> UserByName(string name) =>
        _http.GetJsonAsync<object>($"{_baseUrl}{Paths.Users}/by-name/{name}", Token);

    public async Task SaveWithVar(object user) { var op = NextOp(); await _http.PostJsonAsync($"{_baseUrl}{Paths.Users}", user, Token, op); }
    public async Task SaveWithString(object user) { string op = NextOp(); await _http.PostJsonAsync($"{_baseUrl}{Paths.Users}", user, Token, op); }
    public async Task SaveAllTypes(object user) { await _http.PostJsonAsync($"{_baseUrl}{Paths.Users}", user, Token, true); }
    public async Task SaveShort(object user) { await _http.PostJsonAsync($"{_baseUrl}{Paths.Users}", user, Token); }
}
