using System.Threading.Tasks;
namespace Brightwater.Gateway;
public class SessionGateway
{
    private readonly VerbHttp _http;
    private readonly string _baseUrl;
    public SessionGateway(VerbHttp http, string baseUrl) { _http = http; _baseUrl = baseUrl; }

    public async Task ReadSession(string id, string token)
    {
        await _http.HttpGetAsync($"{_baseUrl}/api/v1/users/sessions/{id}", token);
    }
    public async Task RenewSession(string id, object body, string token)
    {
        await _http.HttpPostAsync($"{_baseUrl}/api/v1/users/sessions/{id}", body, token);
    }
    public async Task ReadInvite(string id, string token)
    {
        await _http.HttpGetAsync($"{_baseUrl}/api/v1/users/invites/{id}", token);
    }
    // No route in the workspace serves the three calls below: GET
    // /users/invites/{inviteId} does not.
    public async Task ResendInvites(object body, string token)
    {
        var url = $"{_baseUrl}/api/v1/users/invites/resend";
        await _http.HttpPostAsync(url, body, token);
    }
    public async Task SignInvites(string token)
    {
        await _http.HttpPostSignedAsync($"{_baseUrl}/api/v1/users/invites/sign", token);
    }
    public async Task ForwardInvites(string token)
    {
        await _http.ForwardAsync($"{_baseUrl}/api/v1/users/invites/forward", token);
    }
}
