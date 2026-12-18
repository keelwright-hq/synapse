using System;
using System.Collections.Generic;
using OrdersApi.Models;

namespace OrdersApi.Data
{
    public interface IOrderRepository
    {
        Order Find(Guid id);
        IList<Order> All();
        void Save(Order order);
    }
}
