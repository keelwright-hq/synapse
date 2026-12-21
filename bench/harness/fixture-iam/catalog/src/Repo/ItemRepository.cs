namespace Brightwater.Catalog.Repo;
public class ItemRepository : IItemRepository
{
    public object[] All(string tenant) => new object[0];
    public object Find(string tenant, string id) => null;
}
