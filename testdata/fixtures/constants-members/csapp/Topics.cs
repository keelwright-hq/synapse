namespace Shop.Events;

public static class Topics
{
    public const string OrderCreated = "orders.created";
    public static readonly string OrderPaid = "orders.paid";
    public static string Mutable = "not.const";           // not readonly: not a constant
    public const int Retries = 3;                          // not a string
    public static readonly string Interp = $"x{Retries}"; // interpolated
    public const string Verbatim = @"C:\shop";
}

public class Routes
{
    public const string Orders = "/api/orders";
    public string Instance = "instance";                   // instance field
}

public class Order
{
    // A property with a constant's name: bare uses of it are not Topics.OrderCreated.
    public string OrderCreated { get; set; }
    public string Describe() { return OrderCreated; }
}
