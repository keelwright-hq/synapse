using System;
using System.Collections.Generic;
using System.Threading.Tasks;
using Shop.Data;
using Shop.Orders;

namespace Shop.Storage;

public class Repository<T, TId> : BaseStore, IRepository<T, TId> where TId : IEquatable<TId>
{
    public Task<T> GetByIdAsync(TId id) { OpenContext(); return null; }
    public virtual Task CreateAsync(T item) { return null; }
    public Task DeleteAsync(T item) { return null; }
}

public class OrderRepository : Repository<Order, Guid>, IOrderRepository
{
    public Task CreateAsync(Order order, IEnumerable<Guid> lines) { return null; }
    public Task<IReadOnlyList<Order>> GetManyByUserIdAsync(Guid userId) { return null; }
}
