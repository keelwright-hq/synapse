using System.Net.Http;
using System.Threading;
using System.Threading.Tasks;
namespace Client;

public abstract class ClientBase
{
    protected readonly HttpClient _http;
    protected ClientBase(HttpClient http) { _http = http; }

    protected Task<T> SendGetAsync<T>(string url) => SendGetAsync<T>(url, CancellationToken.None);
    protected async Task<T> SendGetAsync<T>(string url, CancellationToken ct)
    {
        await _http.GetAsync(url, ct);
        return default;
    }
}
