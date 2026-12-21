using Microsoft.AspNetCore.Mvc;
using Brightwater.Catalog.Repo;
namespace Brightwater.Catalog.Controllers;

[ApiController]
[Route("api/v1/tenants/{tenant}/items")]
public class ItemsController : ControllerBase
{
    private readonly IItemRepository _repo;
    public ItemsController(IItemRepository repo) { _repo = repo; }

    [HttpGet]
    public IActionResult List(string tenant) => Ok(_repo.All(tenant));

    [HttpGet("{id}")]
    public IActionResult Get(string tenant, string id) => Ok(_repo.Find(tenant, id));

    [HttpGet("count")]
    public IActionResult Count(string tenant) => Ok(_repo.All(tenant).Length);
}
