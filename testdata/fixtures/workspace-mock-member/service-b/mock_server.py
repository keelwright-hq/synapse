from flask import Flask
app = Flask(__name__)

@app.get("/api/v1/widgets/suggest")
def mock_suggest():
    return {"items": []}
