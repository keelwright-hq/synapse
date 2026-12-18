namespace OrdersApi.Pricing
{
    public sealed class SeasonalDiscount : DiscountPolicy
    {
        public override decimal Apply(decimal subtotal)
        {
            return subtotal > 100m ? subtotal - 10m : subtotal;
        }
    }
}
