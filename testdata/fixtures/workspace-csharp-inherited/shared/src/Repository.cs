using System;
using System.Threading.Tasks;

namespace Shop.Data;

public interface IRepository<T, TId> where TId : IEquatable<TId>
{
    Task<T> GetByIdAsync(TId id);
    Task CreateAsync(T item);
    Task DeleteAsync(T item);
}

public abstract class BaseStore
{
    protected object OpenContext() { return null; }
}
