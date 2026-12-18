using Microsoft.AspNetCore.Builder;
using Microsoft.Extensions.DependencyInjection;
using OrdersApi.Data;
using OrdersApi.Pricing;
using OrdersApi.Services;

var builder = WebApplication.CreateBuilder(args);
builder.Services.AddControllers();
builder.Services.AddSingleton<IOrderRepository, SqlOrderRepository>();
builder.Services.AddSingleton<DiscountPolicy, LoyaltyDiscount>();
builder.Services.AddScoped<IOrderService, OrderService>();

var app = builder.Build();
app.MapControllers();
app.MapGet("/health", () => "ok");
app.Run();
