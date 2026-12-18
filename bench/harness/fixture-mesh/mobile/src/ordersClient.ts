const BASE = "https://orders.example.com";

export async function fetchOrder(id: string) {
  const res = await fetch(`${BASE}/api/orders/${id}`);
  return res.json();
}

export async function fetchOrderSummary() {
  const res = await fetch(`${BASE}/api/orders/summary`);
  return res.json();
}
