using Microsoft.AspNetCore.Mvc;

namespace Orders.Areas.Admin.Controllers;

[Area("Admin")]
public class ReportsController : Controller
{
    public IActionResult Monthly(int year) => View();
}
