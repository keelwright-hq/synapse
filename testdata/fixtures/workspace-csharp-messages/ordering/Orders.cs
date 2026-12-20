namespace Ordering;

public record OrderPaidIntegrationEvent(int OrderId) : IntegrationEvent;
public record OrderShippedNotification(int OrderId) : INotification;
public record ShipCommand(int OrderId) : IRequest<bool>;

public class OrderService {
    private readonly IOrderingIntegrationEventService _events;
    private readonly IMediator _mediator;

    public async Task MarkPaid(int id) {
        var evt = new OrderPaidIntegrationEvent(id);
        await _events.AddAndSaveEventAsync(evt);
    }

    public async Task Ship(int id) {
        await _mediator.Send(new ShipCommand(id));
        await _mediator.Publish(new OrderShippedNotification(id));
    }
}

public class ShipCommandHandler : IRequestHandler<ShipCommand, bool> {
    public Task<bool> Handle(ShipCommand c, CancellationToken t) => Task.FromResult(true);
}
