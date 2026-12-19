using Acme.People.Client;
using Microsoft.Extensions.DependencyInjection;

namespace Edge;

public static class ServiceSetup
{
    public static IServiceCollection AddEdge(this IServiceCollection services)
    {
        services.AddPeopleClient();
        services.AddScoped<PeopleRepository>();
        return services;
    }
}
