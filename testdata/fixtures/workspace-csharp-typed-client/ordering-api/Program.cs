var app = WebApplication.CreateBuilder(args).Build();
app.MapGet("/api/orders", ListOrders);
app.MapPost("/api/orders", CreateOrder);
app.Run();

static IResult ListOrders() => Results.Ok();
static IResult CreateOrder() => Results.Ok();
