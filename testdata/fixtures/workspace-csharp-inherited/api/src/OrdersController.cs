using System;
using System.Threading.Tasks;
using Shop.Orders;

namespace Shop.Api;

public static class ApiExtensions
{
    // Only Order in another member has a Barcode extension; this one is for
    // strings.
    public static string Shorten(this string value, int length) { return value; }
}

public class OrdersController
{
    private readonly IOrderRepository _orders;

    public async Task Remove(Guid id) { await _orders.GetByIdAsync(id); }
    public async Task Add(Order order) { await _orders.CreateAsync(order); }
    public async Task AddLines(Order order, Guid[] lines) { await _orders.CreateAsync(order, lines); }
    public string Print(Order order) { return order.Label(); }
    public string Bill(Invoice invoice) { return invoice.Label(); }
    public string Scan(Order order) { return order.Barcode(3).Shorten(8); }
}
