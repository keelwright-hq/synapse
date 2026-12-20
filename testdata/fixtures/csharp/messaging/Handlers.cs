using MediatR;

namespace Shop.Ordering;

// A generic base handler: it forwards the wrapped command to the mediator.
public abstract class IdentifiedCommandHandler<T, R> : IRequestHandler<IdentifiedCommand<T, R>, R>
    where T : IRequest<R>
{
    private readonly IMediator _mediator;

    public async Task<R> Handle(IdentifiedCommand<T, R> message, CancellationToken cancellationToken)
    {
        var command = message.Command;
        return await _mediator.Send(command, cancellationToken);
    }
}

public class CreateOrderIdentifiedCommandHandler : IdentifiedCommandHandler<CreateOrderCommand, bool>
{
}

public class CreateOrderCommandHandler : IRequestHandler<CreateOrderCommand, bool>
{
    private readonly IMediator _mediator;

    public async Task<bool> Handle(CreateOrderCommand message, CancellationToken cancellationToken)
    {
        await _mediator.Publish(new OrderPlacedNotification(1), cancellationToken);
        return true;
    }
}

public class CancelOrderCommandHandler : IRequestHandler<CancelOrderCommand, bool>
{
    public Task<bool> Handle(CancelOrderCommand message, CancellationToken cancellationToken) => Task.FromResult(true);
}

public class EmailOnOrderPlaced : INotificationHandler<OrderPlacedNotification>
{
    public Task Handle(OrderPlacedNotification n, CancellationToken cancellationToken) => Task.CompletedTask;
}

public class AuditOnOrderPlaced : INotificationHandler<OrderPlacedNotification>
{
    public Task Handle(OrderPlacedNotification n, CancellationToken cancellationToken) => Task.CompletedTask;
}
