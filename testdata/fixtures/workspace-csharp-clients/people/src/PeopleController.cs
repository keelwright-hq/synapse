using Microsoft.AspNetCore.Mvc;

namespace People.Api;

[ApiController]
[Route("api/people")]
public sealed class PeopleController : ControllerBase
{
    [HttpGet("{id}")]
    public IActionResult Get(string id) => Ok(id);

    [HttpGet]
    public IActionResult List(string tenantId) => Ok(tenantId);
}
