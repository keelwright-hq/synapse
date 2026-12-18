export async function loadOrders() {
  return fetch('/api/orders');
}

export async function loadSummary() {
  return fetch('/api/orders/summary');
}
