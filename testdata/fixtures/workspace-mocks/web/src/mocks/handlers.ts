import { http, HttpResponse } from 'msw';

export const handlers = [
  http.get('/api/orders/summary', () => HttpResponse.json({ total: 3 })),
  http.get('/api/orders', () => HttpResponse.json([])),
];
