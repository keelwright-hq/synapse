namespace Shop.Orders;
public class OrderService : BaseService, IOrderService {
    private readonly List<Order> _orders = new List<Order>();
    public Order Get(int id) { return new Order(id, 0m); }
}
