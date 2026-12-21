using System.Net.Http;
using System.Threading.Tasks;
namespace Client;

public class CatalogClient : ClientBase
{
    private readonly ItemPaths _paths = new ItemPaths();
    private readonly IOrderRoutes _orders;
    public CatalogClient(HttpClient http, IOrderRoutes orders) : base(http) { _orders = orders; }

    public Task<object> ViaWrapper(string t) => SendGetAsync<object>(_paths.Items(t));
    public Task<object> ViaLocal(string t) { var url = _paths.Items(t); return SendGetAsync<object>(url); }
    public Task<object> Paged(string t) => SendGetAsync<object>(_paths.Paged(t));
    public Task<object> LiteralArg(string t) => SendGetAsync<object>(_paths.Named(t, "archived"));
    public Task<object> Suffix(string t) => SendGetAsync<object>($"{_paths.Items(t)}/archived");
    public Task<object> ViaInterface(string t) => SendGetAsync<object>(_orders.For(t));
    public Task<object> Either(string t) => SendGetAsync<object>(_paths.Either(t, false));
    public Task<object> Built(string t) => SendGetAsync<object>(_paths.Built(t));
    public Task<object> Loop(string t) => SendGetAsync<object>(_paths.Loop(t));
}

public class DirectClient
{
    private readonly HttpClient _http;
    private readonly string _baseUrl;
    private readonly ItemPaths _paths = new ItemPaths();
    public DirectClient(HttpClient http, string baseUrl) { _http = http; _baseUrl = baseUrl; }

    public Task<string> Direct(string t, string id) => _http.GetStringAsync(_paths.Item(t, id));
    public Task Remove(string t, string id) => _http.SendAsync(new HttpRequestMessage(HttpMethod.Delete, _paths.Item(t, id)));
    public Task<string> AfterBase(string t) => _http.GetStringAsync($"{_baseUrl}{_paths.Items(t)}/archived");
    public async Task ByArity(string t, string id)
    {
        await _http.GetStringAsync(_paths.Any(t));
        await _http.DeleteAsync(_paths.Any(t, id));
    }
    // Two types' Items in one method: the static one is told apart by name,
    // the call through the field is not.
    public async Task TwoTypes(string t)
    {
        await _http.GetStringAsync(OrderPaths.Items(t));
        await _http.GetStringAsync(_paths.Items(t));
    }
}
