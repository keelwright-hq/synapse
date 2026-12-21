using System.Net.Http;
using System.Threading.Tasks;
namespace Acme.Orders.Tests;

public class OrdersApiTests
{
    private readonly HttpClient _http = new HttpClient();
    public Task<string> ListsOrders(string tenant) => _http.GetStringAsync($"/api/v1/tenants/{tenant}/orders");
}
