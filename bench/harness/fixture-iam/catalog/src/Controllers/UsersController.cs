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

    [HttpGet("sessions/{sessionId}")]
    public IActionResult FindSession(string sessionId) => Ok(sessionId);

    [HttpPost("sessions/{sessionId}")]
    public IActionResult ExtendSession(string sessionId) => Ok(sessionId);

    [HttpGet("invites/{inviteId}")]
    public IActionResult FindInvite(string inviteId) => Ok(inviteId);
}
