using System.Threading.Tasks;
using Items = Brightwater.Clients.IItemsClient;
namespace Brightwater.Worker;

public class AliasUser
{
    private readonly Items _items;
    public AliasUser(Items items) { _items = items; }
    public Task Run() => _items.FetchAsync("t1", "42");
}
