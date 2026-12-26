namespace Shop.Tools;

public class LabelPrinter
{
    // No using for Shop.Orders: OrderExtensions is not visible here.
    public string Print(dynamic order) { return order.Barcode(2); }
}
