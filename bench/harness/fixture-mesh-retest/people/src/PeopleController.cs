using Microsoft.AspNetCore.Mvc;

namespace People.Api;

// The people service. Its generated client (IPeopleClient,
// AddPeopleClient) ships as a NuGet package; edge uses that package.
[ApiController]
[Route("api/people")]
public sealed class PeopleController : ControllerBase
{
    [HttpGet]
    public IActionResult List(string tenantId) => Ok(tenantId);
}
