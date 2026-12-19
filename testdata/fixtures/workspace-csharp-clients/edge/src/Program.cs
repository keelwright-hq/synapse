using Acme.People.Client;
using Microsoft.AspNetCore.Builder;

var builder = WebApplication.CreateBuilder(args);
builder.Services.AddPeopleClient();

var app = builder.Build();
app.Run();
