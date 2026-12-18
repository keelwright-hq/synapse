import { fetchOrder } from "./ordersClient";

export async function showOrder(id: string) {
  const order = await fetchOrder(id);
  return `Order ${order.id}`;
}
