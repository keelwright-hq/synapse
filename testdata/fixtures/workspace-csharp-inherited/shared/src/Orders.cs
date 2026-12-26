using System;
using System.Collections.Generic;
using System.Threading.Tasks;
using Shop.Data;

namespace Shop.Orders;

public class Order
{
    public string Number { get; set; }
}

public class Invoice
{
    // The same name as OrderExtensions.Label.
    public string Label() { return ""; }
}

public interface IOrderRepository : IRepository<Order, Guid>
{
    // Two parameters: a call with one goes to IRepository.CreateAsync.
    Task CreateAsync(Order order, IEnumerable<Guid> lines);
    Task<IReadOnlyList<Order>> GetManyByUserIdAsync(Guid userId);
}

public static class OrderExtensions
{
    public static string Label(this Order order) { return order.Number; }
    public static string Barcode(this Order order, int width) { return ""; }
}
