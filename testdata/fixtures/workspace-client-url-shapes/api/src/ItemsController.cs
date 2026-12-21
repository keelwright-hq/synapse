using Microsoft.AspNetCore.Mvc;
namespace Api;

[ApiController]
[Route("api/v1/tenants/{tenant}/items")]
public class ItemsController : ControllerBase
{
    [HttpGet]
    public IActionResult List(string tenant) => Ok();

    [HttpGet("count")]
    public IActionResult Count(string tenant) => Ok();
}

[ApiController]
[Route("api/v1/users")]
public class UsersController : ControllerBase
{
    [HttpGet("by-name/{name}")]
    public IActionResult ByName(string name) => Ok();

    [HttpPost]
    public IActionResult Create([FromBody] object body) => Ok();

    [HttpPost("invite")]
    public IActionResult Invite([FromBody] object body) => Ok();
}
