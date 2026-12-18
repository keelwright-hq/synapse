using Moq;
using Shop.Orders;
public class OrdersControllerTests {
    public void Shows() {
        var mock = new Mock<IOrderService>();
        var c = new OrdersController(mock.Object);
        var t = typeof(Order);
    }
}
