using Shop.Domain.Orders;

namespace Shop.Api.Commands;

public class PaidHandler
{
    private readonly IOrderRepository _orders;
    private readonly Shop.Api.BuyerLookup _buyers;

    public PaidHandler(IOrderRepository orders, Shop.Api.BuyerLookup buyers)
    {
        _orders = orders;
        _buyers = buyers;
    }

    public async Task<bool> Handle(int orderNumber)
    {
        var order = await _orders.GetAsync(orderNumber);
        if (order == null)
        {
            return false;
        }
        order.SetPaidStatus();
        var line = order.FirstLine();
        line.Cancel();
        return true;
    }

    public void ShipNow(int orderNumber)
    {
        var found = _orders.Find(orderNumber);
        found.Ship();
    }

    public void ShipPending(int orderNumber)
    {
        // Not awaited: pending is a Task, not an Order.
        var pending = _orders.GetAsync(orderNumber);
        pending.Ship();
    }

    public void NewLine()
    {
        // A static factory on another member's type.
        var line = OrderLine.Create();
        line.Cancel();
    }

    public void VerifyBuyer(string id)
    {
        var buyer = _buyers.Find(id);
        buyer.Verify();
    }
}
