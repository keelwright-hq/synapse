import { loadOrderSummary } from "../api/orders";

export async function renderDashboard(el: { textContent: string }) {
  const summary = await loadOrderSummary();
  el.textContent = `${summary.count} orders`;
}
