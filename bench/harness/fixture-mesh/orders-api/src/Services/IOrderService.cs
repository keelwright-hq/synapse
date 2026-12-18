using System;
using System.Collections.Generic;
using OrdersApi.Models;

namespace OrdersApi.Services
{
    public interface IOrderService
    {
        Order GetOrder(Guid id);
        Order PlaceOrder(string customerId, IList<OrderLine> lines);
        OrderSummary Summarize();
    }
}
