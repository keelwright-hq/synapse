using System.Threading.Tasks;

namespace Orders.Client;

// The client other services use; built into a package from this repo.
public interface IOrdersClient
{
    Task<string> GetAsync(string id);
}
