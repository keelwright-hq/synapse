using Microsoft.AspNetCore.Mvc;
namespace Brightwater.Catalog.Controllers;

[ApiController]
[Route("api/v1/tenants/{tenant}/orders")]
public class OrdersController : ControllerBase
{
    [HttpGet]
    public IActionResult Orders(string tenant) => Ok(tenant);

    [HttpGet("{id}")]
    public IActionResult Order(string tenant, string id) => Ok(id);

    [HttpDelete("{id}")]
    public IActionResult Cancel(string tenant, string id) => Ok(id);
}
