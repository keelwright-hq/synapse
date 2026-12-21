using System.Net.Http;
using System.Threading.Tasks;
namespace Brightwater.Clients;
public class DirectClient
{
    private readonly HttpClient _http;
    private const string Local = "/api/v1/tenants";
    public DirectClient(HttpClient http) { _http = http; }
    public Task<string> ListSameFile(string t) => _http.GetStringAsync($"{Local}/{t}/items");
    public Task<string> ListOtherFile(string t) => _http.GetStringAsync($"{Routes.ItemsBase}/{t}/items");
    public Task<string> ListRelative(string t) => _http.GetStringAsync($"api/v1/tenants/{t}/items");
    public Task<string> GetItem(string t, string id) => _http.GetStringAsync($"{Routes.ItemsBase}/{t}/items/{id}");
}
