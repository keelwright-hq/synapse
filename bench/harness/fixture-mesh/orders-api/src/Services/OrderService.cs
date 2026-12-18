using System;
using System.Collections.Generic;
using System.Linq;
using OrdersApi.Data;
using OrdersApi.Models;
using OrdersApi.Pricing;

namespace OrdersApi.Services
{
    public class OrderService : IOrderService
    {
        private readonly IOrderRepository _repository;
        private readonly DiscountPolicy _discount;

        public OrderService(IOrderRepository repository, DiscountPolicy discount)
        {
            _repository = repository;
            _discount = discount;
        }

        public Order GetOrder(Guid id)
        {
            return _repository.Find(id);
        }

        public Order PlaceOrder(string customerId, IList<OrderLine> lines)
        {
            var order = new Order { Id = Guid.NewGuid(), CustomerId = customerId, Lines = lines.ToList() };
            order.Total = _discount.Apply(lines.Sum(l => l.UnitPrice * l.Quantity));
            _repository.Save(order);
            return order;
        }

        public OrderSummary Summarize()
        {
            var all = _repository.All();
            return new OrderSummary(all.Count, all.Sum(o => o.Total));
        }
    }
}
