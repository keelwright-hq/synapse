using System;
using System.Collections.Generic;
using Moq;
using OrdersApi.Data;
using OrdersApi.Models;
using OrdersApi.Pricing;
using OrdersApi.Services;
using Xunit;

namespace OrdersApi.Tests
{
    public class OrderServiceTests
    {
        [Fact]
        public void PlaceOrderSavesTheOrder()
        {
            var repository = new Mock<IOrderRepository>();
            var service = new OrderService(repository.Object, new SeasonalDiscount());
            var order = service.PlaceOrder("c1", new List<OrderLine> { new OrderLine { Sku = "a", Quantity = 2, UnitPrice = 60m } });
            repository.Verify(r => r.Save(order));
            Assert.Equal(110m, order.Total);
        }
    }
}
