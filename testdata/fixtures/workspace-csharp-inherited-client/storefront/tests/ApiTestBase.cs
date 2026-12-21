using System.Net.Http;

namespace Demo.Storefront.Tests;

public abstract class ApiTestBase
{
    protected HttpClient CreateHttpClient(string version) => new HttpClient();
}
