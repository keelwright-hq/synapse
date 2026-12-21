using System.Net.Http;
using System.Threading.Tasks;
namespace Acme.Shop;

public class CartClient
{
    private readonly HttpClient _http;
    public CartClient(HttpClient http) { _http = http; }
    public Task<string> LinesAsync(string id) => _http.GetStringAsync($"/api/v1/carts/{id}/lines");
}
