namespace Brightwater.Clients;
public class ShipmentPaths
{
    public string Base(string tenant) => $"/api/v1/tenants/{tenant}";
    public string Shipments(string tenant) => $"{Base(tenant)}/shipments";
    public string Shipment(string tenant, string id)
    {
        return $"{Shipments(tenant)}/{id}";
    }
}
