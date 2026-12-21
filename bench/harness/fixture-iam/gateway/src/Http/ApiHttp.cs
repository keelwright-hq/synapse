using System.Net.Http;
using System.Net.Http.Json;
using System.Threading.Tasks;
namespace Brightwater.Gateway;
public class Converter {}
public class ApiResponse {}
public class ApiHttp
{
    private readonly HttpClient _http;
    public ApiHttp(HttpClient http) { _http = http; }
    public async Task<T> GetJsonAsync<T>(string url, string token, string op = "", Converter c = null, string src = null)
    {
        return await _http.GetFromJsonAsync<T>(url);
    }
    public async Task<ApiResponse> GetJsonAsync(string url, string token, string op = "", string src = null)
    {
        await _http.GetAsync(url);
        return new ApiResponse();
    }
    public async Task<ApiResponse> PostJsonAsync(string url, object body, string token, string op = "", string src = null)
    {
        await _http.PostAsJsonAsync(url, body);
        return new ApiResponse();
    }
    public async Task<ApiResponse> PostJsonAsync(string url, object body, string token, bool allTypes, string op = "", string src = null)
    {
        await _http.PostAsJsonAsync(url, body);
        return new ApiResponse();
    }
}
