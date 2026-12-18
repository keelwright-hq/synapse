using System;
using System.Collections.Generic;

namespace OrdersApi.Models
{
    public class Order
    {
        public Guid Id { get; set; }
        public string CustomerId { get; set; }
        public List<OrderLine> Lines { get; set; } = new List<OrderLine>();
        public decimal Total { get; set; }
    }

    public class OrderLine
    {
        public string Sku { get; set; }
        public int Quantity { get; set; }
        public decimal UnitPrice { get; set; }
    }
}
