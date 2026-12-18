namespace OrdersApi.Pricing
{
    public class LoyaltyDiscount : DiscountPolicy
    {
        public override decimal Apply(decimal subtotal)
        {
            return subtotal * 0.95m;
        }
    }
}
