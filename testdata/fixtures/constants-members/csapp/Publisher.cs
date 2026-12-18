using Shop.Events;

namespace Shop.App;

public class Publisher
{
    private const string Own = "publisher.own";

    [Route(Routes.Orders)]
    public void Publish(IBus bus)
    {
        bus.Send(Topics.OrderCreated);
        bus.Send(Own);
    }

    public void Paid(IBus bus) { bus.Send(Topics.OrderPaid); }

    // Parameter, local, lambda parameter and foreach variable named like the
    // constant: none of these is a use of Publisher.Own.
    public void ShadowParam(IBus bus, string Own) { bus.Send(Own); }
    public void ShadowLocal(IBus bus) { var Own = "x"; bus.Send(Own); }
    public void ShadowLambda(IBus bus, string[] xs) { Array.ForEach(xs, Own => bus.Send(Own)); }
    public void ShadowLoop(IBus bus, string[] xs) { foreach (var Own in xs) { bus.Send(Own); } }

    public void LocalConst(IBus bus)
    {
        const string Hidden = "local.only";                // local const: not a node
        bus.Send(Hidden);
    }
}
