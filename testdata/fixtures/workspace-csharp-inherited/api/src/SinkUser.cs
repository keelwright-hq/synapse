using Shop.Sinks;

namespace Shop.Api;

public class SinkUser
{
    public void Tie(ISink sink, string key, int n) { sink.Put(key, n); }
    public void Pick(IBoth both, string text) { both.Send(text); }
}
