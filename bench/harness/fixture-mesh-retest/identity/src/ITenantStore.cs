namespace Identity.Tenants;

public interface ITenantStore
{
    Tenant? Find(string tenantId);
    void Save(Tenant tenant);
}

public record Tenant(string Id, string Name);
