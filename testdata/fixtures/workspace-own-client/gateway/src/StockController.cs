using System.Threading.Tasks;
using Microsoft.AspNetCore.Mvc;
namespace Acme.Gateway;

[ApiController]
[Route("api/v1/warehouses/{id}/stock")]
public class StockController : ControllerBase
{
    private readonly IStockUpstream _upstream;
    public StockController(IStockUpstream upstream) { _upstream = upstream; }

    [HttpGet]
    public async Task<IActionResult> Stock(string id) => Ok(await _upstream.FetchStock(id));
}
