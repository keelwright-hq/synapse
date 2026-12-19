using System.Collections.Generic;

namespace Identity.Tenants;

public sealed class SqlTenantStore : ITenantStore
{
    private readonly Dictionary<string, Tenant> _rows = new();

    public Tenant? Find(string tenantId) =>
        _rows.TryGetValue(tenantId, out var t) ? t : null;

    public void Save(Tenant tenant) => _rows[tenant.Id] = tenant;
}
