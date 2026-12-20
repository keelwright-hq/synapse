using MediatR;

namespace Shop.Ordering;

public record CreateOrderCommand(string UserId) : IRequest<bool>;
public record CancelOrderCommand(int OrderNumber) : IRequest<bool>;
public record OrderPlacedNotification(int OrderNumber) : INotification;

public class IdentifiedCommand<T, R> : IRequest<R> where T : IRequest<R>
{
    public IdentifiedCommand(T command, System.Guid id) { Command = command; Id = id; }
    public T Command { get; }
    public System.Guid Id { get; }
}
