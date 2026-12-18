var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();

var shipping = app.MapGroup("/api/shipping").WithTags("shipping");
shipping.MapGet("/rates", ShippingHandlers.Rates);
shipping.MapPost("/labels/{orderId}", CreateLabel);
app.MapGroup("/api").MapGet("/health/deep", () => Results.Ok());
app.MapMethods("/api/ping", new[] { "GET", "HEAD" }, () => Results.Ok());

app.Run();

static IResult CreateLabel(string orderId) => Results.Ok();

static class ShippingHandlers
{
    public static IResult Rates() => Results.Ok();
}
