using System.Net.Http;
using System.Threading.Tasks;
namespace Brightwater.Orders.Sdk;

public interface IOrdersClient
{
    Task<string> ListAsync(string tenant);
    Task<string> GetAsync(string tenant, string id);
    Task<string> FirstAsync(string tenant);
}

public class OrdersClient : IOrdersClient
{
    private readonly HttpClient _http;
    public OrdersClient(HttpClient http) { _http = http; }

    public Task<string> ListAsync(string tenant) => _http.GetStringAsync($"/api/v1/tenants/{tenant}/orders");

    public Task<string> GetAsync(string tenant, string id) => _http.GetStringAsync($"/api/v1/tenants/{tenant}/orders/{id}");

    public Task<string> FirstAsync(string tenant) => ListAsync(tenant);
}
