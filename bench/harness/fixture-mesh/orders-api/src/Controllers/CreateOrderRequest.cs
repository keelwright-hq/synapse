using System.Collections.Generic;
using OrdersApi.Models;

namespace OrdersApi.Controllers
{
    public class CreateOrderRequest
    {
        public string CustomerId { get; set; }
        public List<OrderLine> Lines { get; set; }
    }
}
