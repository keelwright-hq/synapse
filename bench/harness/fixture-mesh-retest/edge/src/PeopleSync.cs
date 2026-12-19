using System.Threading.Tasks;
using Acme.People.Client;

namespace Edge;

public sealed class PeopleSync
{
    private readonly IPeopleClient _people;
    private readonly TenantAdapter _tenants;

    public PeopleSync(IPeopleClient people, TenantAdapter tenants)
    {
        _people = people;
        _tenants = tenants;
    }

    public async Task<int> SyncAsync(string tenantId)
    {
        var page = await _people.ListAsync(tenantId);
        return page.Count;
    }
}
