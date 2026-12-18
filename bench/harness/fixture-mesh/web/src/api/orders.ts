const ORDERS_API = process.env.ORDERS_API_URL;

export interface OrderSummary {
  count: number;
  revenue: number;
}

export async function loadOrderSummary(): Promise<OrderSummary> {
  const res = await fetch(`${ORDERS_API}/api/orders/summary`);
  return res.json();
}

export async function submitOrder(customerId: string, lines: unknown[]) {
  const res = await fetch(`${ORDERS_API}/api/orders`, {
    method: "POST",
    body: JSON.stringify({ customerId, lines }),
  });
  return res.json();
}
