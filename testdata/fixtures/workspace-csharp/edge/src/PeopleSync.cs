using System.Threading.Tasks;
using Acme.People.Client;
using Microsoft.Extensions.Logging;

namespace Edge;

public sealed class PeopleSync
{
    private readonly IPeopleClient _people;
    private readonly ILogger<PeopleSync> _log;

    public PeopleSync(IPeopleClient people, ILogger<PeopleSync> log)
    {
        _people = people;
        _log = log;
    }

    public async Task<int> SyncAsync(string tenantId)
    {
        var page = await _people.ListAsync(tenantId);
        return page.Count;
    }
}
