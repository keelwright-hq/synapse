using Microsoft.AspNetCore.Mvc;

namespace Orders.Controllers;

public class OrdersController : Controller
{
    public IActionResult Index() => View();

    public IActionResult Details(int id) => View();

    [HttpPost]
    public IActionResult Cancel(int id) => RedirectToAction(nameof(Index));

    [ActionName("Export")]
    public Task<IActionResult> ExportCsvAsync() => Task.FromResult<IActionResult>(Ok());

    [NonAction]
    public string Helper() => "";
}

public class ShipmentsController : Controller
{
    public IActionResult Track(string number) => View();
}

[ApiController]
[Route("api/Inventory")]
public class InventoryController : ControllerBase
{
    [HttpGet("{sku}")]
    public IActionResult Get(string sku) => Ok();
}
