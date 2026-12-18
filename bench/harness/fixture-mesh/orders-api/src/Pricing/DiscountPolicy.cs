namespace OrdersApi.Pricing
{
    public abstract class DiscountPolicy
    {
        public abstract decimal Apply(decimal subtotal);
    }
}
