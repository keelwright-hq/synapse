using System;
using Microsoft.AspNetCore.Mvc;
using OrdersApi.Models;
using OrdersApi.Services;

namespace OrdersApi.Controllers
{
    [ApiController]
    [Route("api/orders")]
    public class OrdersController : ControllerBase
    {
        private readonly IOrderService _orders;

        public OrdersController(IOrderService orders)
        {
            _orders = orders;
        }

        [HttpGet("summary")]
        public ActionResult<OrderSummary> GetSummary()
        {
            return _orders.Summarize();
        }

        [HttpGet("{id}")]
        public ActionResult<Order> GetById(Guid id)
        {
            var order = _orders.GetOrder(id);
            return order == null ? NotFound() : order;
        }

        [HttpPost]
        public ActionResult<Order> Create(CreateOrderRequest request)
        {
            return _orders.PlaceOrder(request.CustomerId, request.Lines);
        }
    }
}
