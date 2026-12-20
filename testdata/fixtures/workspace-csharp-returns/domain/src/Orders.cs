namespace Shop.Domain.Orders;

public interface IOrderRepository
{
    Task<Order> GetAsync(int orderId);
    Order? Find(int orderId);
}

public class Order
{
    public void SetPaidStatus() { }
    public void Ship() { }
    public OrderLine FirstLine() => new OrderLine();
}

public class OrderLine
{
    public void Cancel() { }

    public static OrderLine Create() => new OrderLine();
}
