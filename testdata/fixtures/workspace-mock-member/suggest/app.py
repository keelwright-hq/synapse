from flask import Flask
app = Flask(__name__)

@app.get("/api/v1/widgets/suggest")
def suggest():
    return {"items": ["a"]}

@app.get("/api/v1/widgets/<widget_id>")
def get_widget(widget_id):
    return {}
