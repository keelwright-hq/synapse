using Microsoft.AspNetCore.Mvc;
namespace Acme.Mirror;

[ApiController]
[Route("api/v1/carts/{id}/lines")]
public class CartController : ControllerBase
{
    [HttpGet]
    public IActionResult Lines(string id) => Ok(id);
}
