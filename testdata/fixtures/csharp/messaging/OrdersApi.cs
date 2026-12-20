using MediatR;

namespace Shop.Ordering;

public class OrdersApi
{
    private readonly IMediator _mediator;

    public async Task<bool> CreateOrder(string userId, System.Guid requestId)
    {
        var command = new CreateOrderCommand(userId);
        var request = new IdentifiedCommand<CreateOrderCommand, bool>(command, requestId);
        return await _mediator.Send(request);
    }

    public Task<bool> CancelOrder(CancelOrderCommand command) => _mediator.Send(command);

    public Task<bool> CancelInline(int n) => _mediator.Send(new CancelOrderCommand(n));
}
