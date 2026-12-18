using Microsoft.AspNetCore.Mvc;

namespace Orders.Api.Controllers;

[ApiController]
[Route("api/[controller]")]
public class OrdersController : ControllerBase
{
    [HttpGet]
    public IActionResult List() => Ok();

    [HttpGet("summary")]
    public IActionResult Summary() => Ok();

    [HttpGet("{id:int}")]
    public IActionResult Get(int id) => Ok();

    [HttpPost]
    public IActionResult Create() => Ok();

    [HttpDelete("~/admin/orders/{id}")]
    public IActionResult Purge(int id) => Ok();

    [NonAction]
    [HttpGet("hidden")]
    public IActionResult Hidden() => Ok();
}
