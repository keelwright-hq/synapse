using Microsoft.AspNetCore.Mvc;
namespace Brightwater.Catalog.Controllers;

[ApiController]
[Route("api/v1/tenants/{tenant}/shipments")]
public class ShipmentsController : ControllerBase
{
    [HttpGet]
    public IActionResult Shipments(string tenant) => Ok(tenant);

    [HttpGet("{id}")]
    public IActionResult Shipment(string tenant, string id) => Ok(id);

    [HttpDelete("{id}")]
    public IActionResult Cancel(string tenant, string id) => Ok(id);
}
