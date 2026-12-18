using Microsoft.AspNetCore.Mvc;

[Route("api/orders")]
public class FakeOrdersController : ControllerBase
{
    [HttpGet("summary")]
    public IActionResult Summary() => Ok();
}
