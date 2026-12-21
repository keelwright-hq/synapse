using System;
using Microsoft.Extensions.Configuration;
namespace Client;

public static class Segments
{
    public const string Api = "/api/v1";
}

public class ItemPaths
{
    // A constant from another type, and helpers calling helpers.
    public string Base(string tenant) => $"{Segments.Api}/tenants/{Uri.EscapeDataString(tenant)}";
    public string Items(string tenant) => $"{Base(tenant)}/items";
    public string Item(string tenant, string id) => Items(tenant) + "/" + id;
    public string Named(string tenant, string name) => $"{Items(tenant)}/{name}";

    // One return after a guard and a local.
    public string Paged(string tenant, int page = 1)
    {
        if (tenant == null) throw new ArgumentNullException(nameof(tenant));
        var root = Items(tenant);
        return $"{root}?page={page}&sort=name asc";
    }

    // Overloads that take different numbers of arguments.
    public string Any(string tenant) => Items(tenant);
    public string Any(string tenant, string id) => Item(tenant, id);

    // Not evaluated: two returns, a reassigned variable, itself.
    public string Either(string tenant, bool old)
    {
        if (old) return $"{Items(tenant)}/archived";
        return Items(tenant);
    }
    public string Built(string tenant)
    {
        var url = Items(tenant);
        url += "/archived";
        return url;
    }
    public string Loop(string tenant) => Loop(tenant) + "/tenants/items";
}

public static class OrderPaths
{
    public static string Items(string tenant) => $"/api/v1/tenants/{tenant}/orders";
}

public interface IOrderRoutes
{
    string For(string tenant);
}

public class OrderRoutes : IOrderRoutes
{
    private readonly IConfiguration _config;
    public OrderRoutes(IConfiguration config) { _config = config; }
    private string Root() => _config["Catalog:Url"];
    public string For(string tenant) => $"{Root()}/api/v1/tenants/{tenant}/orders";
}
