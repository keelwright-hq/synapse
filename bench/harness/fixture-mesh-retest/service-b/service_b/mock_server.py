"""Local stand-in for suggest-svc, for running service-b without it.

Run with: uvicorn service_b.mock_server:app --port 9292
"""
from fastapi import FastAPI

app = FastAPI()


@app.get("/api/v1/widgets/suggest")
def mock_suggest(q: str = "") -> list[dict]:
    return [{"id": "w1", "name": "Gauge"}] if q else []
