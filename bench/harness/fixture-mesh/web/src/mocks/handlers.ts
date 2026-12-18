import { http, HttpResponse } from "msw";

export const handlers = [
  http.get("/api/orders/summary", () => HttpResponse.json({ count: 3, revenue: 42 })),
  http.post("/api/orders", () => HttpResponse.json({ id: "o1" })),
];
