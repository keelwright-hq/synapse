namespace Shop.Orders;
public class OrdersController {
    private readonly IOrderService _svc;
    public IOrderService Service { get; }
    public OrdersController(IOrderService svc) { _svc = svc; }
    public Order Show(int id) => _svc.Get(id);
}
