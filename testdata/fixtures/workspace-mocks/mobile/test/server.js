const express = require('express');

const app = express();
app.get('/api/orders/summary', (req, res) => res.json({ total: 1 }));
app.listen(4000);
