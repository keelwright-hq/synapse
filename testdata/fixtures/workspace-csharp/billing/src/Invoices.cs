namespace Billing;

public sealed class Invoices : ITenantStore
{
    private readonly IPeopleClient _people;

    public Invoices(IPeopleClient people)
    {
        _people = people;
    }

    public Tenant? Find(string tenantId) => null;

    public void Save(Tenant tenant) { }
}
