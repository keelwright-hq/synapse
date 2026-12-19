using Microsoft.AspNetCore.Mvc;

namespace Orders.Api;

[ApiController]
[Route("api/orders")]
public sealed class OrdersController : ControllerBase
{
    [HttpGet("{id}")]
    public IActionResult Get(string id) => Ok(id);
}
