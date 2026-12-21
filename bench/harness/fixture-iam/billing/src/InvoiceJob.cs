using System.Threading.Tasks;
using Brightwater.Orders.Sdk;
namespace Brightwater.Billing;

public class InvoiceJob
{
    private readonly IOrdersClient _orders;
    public InvoiceJob(IOrdersClient orders) { _orders = orders; }

    public Task<string> RunAll(string tenant) => _orders.ListAsync(tenant);

    public Task<string> RunFirst(string tenant) => _orders.FirstAsync(tenant);

    public Task<string> RunOne(string tenant, string id) => _orders.GetAsync(tenant, id);
}
