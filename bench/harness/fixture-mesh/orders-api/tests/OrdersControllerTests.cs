using Moq;
using OrdersApi.Controllers;
using OrdersApi.Models;
using OrdersApi.Services;
using Xunit;

namespace OrdersApi.Tests
{
    public class OrdersControllerTests
    {
        [Fact]
        public void SummaryComesFromTheService()
        {
            var orders = new Mock<IOrderService>();
            orders.Setup(s => s.Summarize()).Returns(new OrderSummary(1, 5m));
            var controller = new OrdersController(orders.Object);
            Assert.Equal(1, controller.GetSummary().Value.Count);
        }
    }
}
