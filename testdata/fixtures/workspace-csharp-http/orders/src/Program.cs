var builder = WebApplication.CreateBuilder(args);
builder.Services.AddControllersWithViews();

var app = builder.Build();
app.MapAreaControllerRoute(name: "admin", areaName: "Admin", pattern: "admin/{controller=Dashboard}/{action=Index}/{id?}");
app.MapControllerRoute("track", "track/{number}", defaults: new { controller = "Shipments", action = "Track" });
app.MapDefaultControllerRoute();
app.Run();
