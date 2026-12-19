const express = require('express');
const app = express();

app.get('/api/Widgets/list', function listWidgets(req, res) {
  res.json([]);
});

app.listen(3000);
