using System.Net.Http;
using System.Net.Http.Json;
using Microsoft.Extensions.Configuration;

namespace Storefront;

public interface IOrdersClient
{
    Task<string> GetAsync(string id);
}

public sealed class OrdersGateway
{
    private readonly HttpClient _http;
    private readonly IOrdersClient _orders;

    public OrdersGateway(HttpClient http, IOrdersClient orders, IConfiguration config)
    {
        _http = http;
        _orders = orders;
        _http.BaseAddress = new Uri(config["Services:Orders"]);
    }

    public Task<string> Details(int id) => _http.GetStringAsync($"orders/details/{id}");

    public Task Cancel(int id) => _http.PostAsync($"orders/cancel/{id}", null);

    public Task<Item?> Stock(string sku) => _http.GetFromJsonAsync<Item>($"api/inventory/{sku}");

    public Task<string> Track(string number) =>
        _http.SendAsync(new HttpRequestMessage(HttpMethod.Get, $"track/{number}")).ContinueWith(_ => "");

    public Task<string> Report(int year) => _http.GetStringAsync($"admin/reports/monthly/{year}");

    // Not HTTP: IOrdersClient.GetAsync.
    public Task<string> Cached(string id) => _orders.GetAsync(id);
}

public sealed class WidgetsGateway(HttpClient client)
{
    // legacy serves /api/Widgets/list (Express, case-sensitive): no link.
    public Task<string> List() => client.GetStringAsync("api/widgets/list");
}

public record Item(string Sku);
