namespace Edge.Audit;

// Tenant here is this service's own audit record type from a package, not
// Identity.Tenants.Tenant: the file does not import that namespace.
public sealed class AuditEntry
{
    public Tenant? Subject { get; init; }
}
