namespace WebApp;

public record OrderPaidIntegrationEvent(int OrderId) : IntegrationEvent;

public class OrderPaidUiHandler {
    public Task Handle(OrderPaidIntegrationEvent e) => Task.CompletedTask;
}
