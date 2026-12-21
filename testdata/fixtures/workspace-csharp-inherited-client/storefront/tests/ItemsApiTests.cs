using System.Threading.Tasks;

namespace Demo.Storefront.Tests;

public class ItemsApiTests : ApiTestBase
{
    public async Task ReservesItem()
    {
        var client = CreateHttpClient("1.0");
        await client.PostAsync("/api/items/7/reserve", null);
    }
}
