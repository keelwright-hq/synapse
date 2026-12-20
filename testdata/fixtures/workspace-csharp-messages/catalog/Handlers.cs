namespace Catalog;

public record OrderPaidIntegrationEvent(int OrderId) : IntegrationEvent;
public record OrderShippedNotification(int OrderId) : INotification;

public class OrderPaidHandler : IIntegrationEventHandler<OrderPaidIntegrationEvent> {
    public Task Handle(OrderPaidIntegrationEvent e) => Task.CompletedTask;
}

public class OrderShippedHandler : INotificationHandler<OrderShippedNotification> {
    public Task Handle(OrderShippedNotification n, CancellationToken t) => Task.CompletedTask;
}
