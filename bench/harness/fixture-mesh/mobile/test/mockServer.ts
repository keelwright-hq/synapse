import express from "express";

const app = express();
app.get("/api/orders/:id", (req, res) => res.json({ id: req.params.id }));
app.get("/api/orders/summary", (_req, res) => res.json({ count: 0, revenue: 0 }));

export default app;
