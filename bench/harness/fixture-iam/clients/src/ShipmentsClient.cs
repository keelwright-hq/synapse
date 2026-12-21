using System.Net.Http;
using System.Net.Http.Json;
using System.Threading;
using System.Threading.Tasks;
namespace Brightwater.Clients;
public class ShipmentsClient
{
    private readonly HttpClient _http;
    private readonly ShipmentPaths _paths = new ShipmentPaths();
    public ShipmentsClient(HttpClient http) { _http = http; }

    public Task<object[]> FetchShipments(string tenant) => SendGetAsync<object[]>(_paths.Shipments(tenant));
    public Task<string> ExportShipments(string tenant)
    {
        var url = _paths.Shipments(tenant);
        return _http.GetStringAsync(url);
    }
    public Task<object> FetchOne(string tenant, string id) => SendGetAsync<object>(_paths.Shipment(tenant, id));
    public Task CancelOne(string tenant, string id) => _http.DeleteAsync(_paths.Shipment(tenant, id));

    private Task<T> SendGetAsync<T>(string url) => SendGetAsync<T>(url, CancellationToken.None);
    private Task<T> SendGetAsync<T>(string url, CancellationToken ct) => _http.GetFromJsonAsync<T>(url, ct);
}
