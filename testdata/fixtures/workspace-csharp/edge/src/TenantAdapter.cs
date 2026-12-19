using Identity.Tenants;

namespace Edge;

public sealed class TenantAdapter
{
    private readonly ITenantStore _store;

    public TenantAdapter(ITenantStore store)
    {
        _store = store;
    }

    public string DisplayName(string tenantId) =>
        _store.Find(tenantId)?.Name ?? "unknown tenant";
}
