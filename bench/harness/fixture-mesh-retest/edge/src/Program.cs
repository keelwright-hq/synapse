using Acme.People.Client;
using Edge;
using Microsoft.AspNetCore.Builder;
using Microsoft.Extensions.DependencyInjection;

var builder = WebApplication.CreateBuilder(args);
builder.Services.AddHttpClient<IPeopleClient, PeopleClient>();
builder.Services.AddSingleton<TenantAdapter>();
builder.Services.AddScoped<PeopleSync>();

var app = builder.Build();
app.MapPost("/sync/{tenantId}", (string tenantId, PeopleSync sync) => sync.SyncAsync(tenantId));
app.Run();
