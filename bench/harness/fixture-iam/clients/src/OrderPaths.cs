namespace Brightwater.Clients;
public class OrderPaths
{
    public string Base(string tenant) => $"/api/v1/tenants/{tenant}";
    public string Orders(string tenant) => $"{Base(tenant)}/orders";
    public string Order(string tenant, string id)
    {
        return $"{Orders(tenant)}/{id}";
    }
}
