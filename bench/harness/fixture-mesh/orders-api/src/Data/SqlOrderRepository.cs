using System;
using System.Collections.Generic;
using System.Linq;
using OrdersApi.Models;

namespace OrdersApi.Data
{
    public class SqlOrderRepository : IOrderRepository
    {
        private readonly Dictionary<Guid, Order> _rows = new Dictionary<Guid, Order>();

        public Order Find(Guid id)
        {
            return _rows.TryGetValue(id, out var order) ? order : null;
        }

        public IList<Order> All()
        {
            return _rows.Values.ToList();
        }

        public void Save(Order order)
        {
            _rows[order.Id] = order;
        }
    }
}
