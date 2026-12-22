using System.Net.Http;

namespace Demo.Storefront.Shared;

public abstract class ApiClientBase
{
    protected readonly HttpClient _http;
    protected readonly IItemCache _cache;

    protected ApiClientBase(HttpClient http, IItemCache cache, IConfiguration config)
    {
        _http = http;
        _http.BaseAddress = new Uri(config["Services:Catalog"]);
        _cache = cache;
    }
}
