using System.Net.Http;
using System.Net.Http.Json;
using System.Threading;
using System.Threading.Tasks;
namespace Brightwater.Clients;
public class OrdersClient
{
    private readonly HttpClient _http;
    private readonly OrderPaths _paths = new OrderPaths();
    public OrdersClient(HttpClient http) { _http = http; }

    public Task<object[]> FetchOrders(string tenant) => SendGetAsync<object[]>(_paths.Orders(tenant));
    public Task<string> ExportOrders(string tenant)
    {
        var url = _paths.Orders(tenant);
        return _http.GetStringAsync(url);
    }
    public Task<object> FetchOne(string tenant, string id) => SendGetAsync<object>(_paths.Order(tenant, id));
    public Task CancelOne(string tenant, string id) => _http.DeleteAsync(_paths.Order(tenant, id));

    private Task<T> SendGetAsync<T>(string url) => SendGetAsync<T>(url, CancellationToken.None);
    private Task<T> SendGetAsync<T>(string url, CancellationToken ct) => _http.GetFromJsonAsync<T>(url, ct);
}
