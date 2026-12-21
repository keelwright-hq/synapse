using Microsoft.AspNetCore.Mvc;
namespace Catalog;

[ApiController]
[Route("api/v1/tenants/{tenant}/items")]
public class ItemsController : ControllerBase
{
    [HttpGet]
    public IActionResult List(string tenant) => Ok();

    [HttpGet("{id}")]
    public IActionResult Get(string tenant, string id) => Ok();

    [HttpDelete("{id}")]
    public IActionResult Remove(string tenant, string id) => Ok();

    [HttpGet("archived")]
    public IActionResult Archived(string tenant) => Ok();
}

[ApiController]
[Route("api/v1/tenants/{tenant}/orders")]
public class OrdersController : ControllerBase
{
    [HttpGet]
    public IActionResult List(string tenant) => Ok();
}
