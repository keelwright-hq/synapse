using System.Net.Http;
using System.Threading.Tasks;
using Demo.Storefront.Shared;

namespace Demo.Storefront.Clients;

public class ItemsClient : ApiClientBase
{
    public ItemsClient(HttpClient http, IItemCache cache, IConfiguration config) : base(http, cache, config) { }

    public Task<string> List() => _http.GetStringAsync("api/items");

    public Task Reserve(int id) => _http.PostAsync($"api/items/{id}/reserve", null);

    // Not HTTP: the inherited field is a cache.
    public Task<string> Cached(int id) => _cache.GetAsync($"/api/items/{id}");
}
