using Identity.Tenants;
using Microsoft.AspNetCore.Builder;
using Microsoft.Extensions.DependencyInjection;

var builder = WebApplication.CreateBuilder(args);
builder.Services.AddSingleton<ITenantStore, SqlTenantStore>();

var app = builder.Build();
app.MapGet("/tenants/{id}", (string id, ITenantStore store) => store.Find(id));
app.Run();
