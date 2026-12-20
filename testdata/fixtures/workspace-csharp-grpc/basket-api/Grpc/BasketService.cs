namespace Shop.Basket.API.Grpc;

public class BasketService(IBasketRepository repository) : Basket.BasketBase
{
    public override async Task<BasketResponse> GetBasket(GetBasketRequest request, ServerCallContext context)
    {
        await repository.GetBasketAsync("u");
        return new();
    }

    public override async Task<DeleteBasketResponse> DeleteBasket(DeleteBasketRequest request, ServerCallContext context)
    {
        await repository.DeleteBasketAsync("u");
        return new();
    }
}

public interface IBasketRepository
{
    Task GetBasketAsync(string id);
    Task DeleteBasketAsync(string id);
}

public class RedisBasketRepository : IBasketRepository
{
    public Task GetBasketAsync(string id) => Task.CompletedTask;
    public Task DeleteBasketAsync(string id) => Task.CompletedTask;
}
