using System.Threading.Tasks;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.DependencyInjection;
using Brightwater.Clients;
namespace Brightwater.Worker;

public class AuthFilter
{
    public Task CheckAsync(HttpContext ctx)
    {
        var client = ctx.RequestServices.GetRequiredService<IItemsClient>();
        return client.ListAsync("t1");
    }
    public Task CheckExplicit(HttpContext ctx)
    {
        IItemsClient client = ctx.RequestServices.GetRequiredService<IItemsClient>();
        return client.ListAsync("t2");
    }
}
