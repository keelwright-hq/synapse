using GrpcBasketClient = Shop.Basket.API.Grpc.Basket.BasketClient;

namespace Shop.WebApp.Services;

public class BasketService(GrpcBasketClient basketClient, HttpClient http)
{
    public async Task DeleteBasketAsync()
    {
        await basketClient.DeleteBasketAsync(new DeleteBasketRequest());
    }

    public Task<string> Ping() => http.GetStringAsync("/ping");

    // Not an RPC of the Basket service: no link.
    public Task Other() => basketClient.WithHost("x");
}
