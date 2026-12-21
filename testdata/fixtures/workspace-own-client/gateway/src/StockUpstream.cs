using System.Net.Http;
using System.Threading.Tasks;
namespace Acme.Gateway;

public interface IStockUpstream { Task<string> FetchStock(string id); }

public class StockUpstream : IStockUpstream
{
    private readonly HttpClient _http;
    public StockUpstream(HttpClient http) { _http = http; }
    public Task<string> FetchStock(string id) => _http.GetStringAsync($"/api/v1/warehouses/{id}/stock");
}
