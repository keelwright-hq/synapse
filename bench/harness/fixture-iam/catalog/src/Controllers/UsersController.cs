using Microsoft.AspNetCore.Mvc;
namespace Brightwater.Catalog.Controllers;

[ApiController]
[Route("api/v1/users")]
public class UsersController : ControllerBase
{
    [HttpGet("by-name/{name}")]
    public IActionResult FindByName(string name) => Ok(name);

    [HttpPost]
    public IActionResult Create([FromBody] object body) => Ok(body);
}
