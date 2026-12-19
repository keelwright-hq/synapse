from flask import Flask

app = Flask(__name__)


@app.get("/api/v1/local/thing")
def thing():
    return {}
