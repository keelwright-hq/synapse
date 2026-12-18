export async function fetchSummary() {
  return fetch('https://orders.example.com/api/orders/summary');
}

export async function shippingRates() {
  return fetch('https://orders.example.com/api/shipping/rates');
}
