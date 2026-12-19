using System.Threading.Tasks;
using Contracts.Audit;
using Orders.Client;

namespace Edge;

public sealed class OrderLookup
{
    private readonly IOrdersClient _orders;
    private readonly IAuditClient _audit;

    public OrderLookup(IOrdersClient orders, IAuditClient audit)
    {
        _orders = orders;
        _audit = audit;
    }

    public Task<string> FindAsync(string id) => _orders.GetAsync(id);
}
