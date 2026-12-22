using Microsoft.AspNetCore.Mvc;

namespace Demo.Catalog;

[ApiController]
[Route("api/items")]
public class ItemsController : ControllerBase
{
    [HttpGet]
    public IActionResult List() => Ok();

    [HttpGet("{id}")]
    public IActionResult Get(int id) => Ok();

    [HttpPost("{id}/reserve")]
    public IActionResult Reserve(int id) => Ok();
}
