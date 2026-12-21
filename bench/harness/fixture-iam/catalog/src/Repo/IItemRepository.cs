namespace Brightwater.Catalog.Repo;
public interface IItemRepository
{
    object[] All(string tenant);
    object Find(string tenant, string id);
}
