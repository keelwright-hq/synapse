using System.Net.Http;
using System.Net.Http.Json;
using System.Threading.Tasks;
namespace Brightwater.Clients;
public interface IItemsClient
{
    Task<object[]> ListAsync(string tenant);
    Task<object> FetchAsync(string tenant, string id);
}
public class ItemsClient : IItemsClient
{
    private readonly HttpClient _http;
    public ItemsClient(HttpClient http) { _http = http; }
    public Task<object[]> ListAsync(string tenant) => _http.GetFromJsonAsync<object[]>($"/api/v1/tenants/{tenant}/items");
    public Task<object> FetchAsync(string tenant, string id) => _http.GetFromJsonAsync<object>($"/api/v1/tenants/{tenant}/items/{id}");
}
