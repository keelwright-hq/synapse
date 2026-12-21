using Microsoft.AspNetCore.Mvc;
using System.Threading.Tasks;
namespace Brightwater.Gateway;

[ApiController]
[Route("api/v1/admin/users")]
public class UsersAdminController : ControllerBase
{
    private readonly CatalogGateway _gw;
    public UsersAdminController(CatalogGateway gw) { _gw = gw; }

    [HttpGet("{name}")]
    public async Task<IActionResult> Lookup(string name) => Ok(await _gw.UserByName(name));

    [HttpPost]
    public async Task<IActionResult> Create([FromBody] object body) { await _gw.SaveShort(body); return Ok(); }
}
