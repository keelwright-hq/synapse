using Microsoft.Extensions.Hosting;
using Shop.Hosting;

namespace Shop.Api;

public class Startup
{
    public void Configure(IHostApplicationBuilder builder) { builder.AddServices(); }
}
