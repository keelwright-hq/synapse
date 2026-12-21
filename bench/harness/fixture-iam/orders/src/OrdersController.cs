using Microsoft.AspNetCore.Mvc;
namespace Brightwater.Orders.Controllers;

[ApiController]
[Route("api/v1/tenants/{tenant}/orders")]
public class OrdersController : ControllerBase
{
    [HttpGet]
    public IActionResult List(string tenant) => Ok(tenant);

    [HttpGet("{id}")]
    public IActionResult Get(string tenant, string id) => Ok(id);

    [HttpPost]
    public IActionResult Create(string tenant, [FromBody] object body) => Ok(body);
}
