import os
import requests

BASE = os.environ["SERVICE_BASE_URL"]
SUGGEST_PATH = "/api/v1/widgets/suggest"

def fetch_widget(widget_id):
    return requests.get(f"{BASE}/api/v1/widgets/{widget_id}?content=true")

def fetch_entity(entity_type, entity_id):
    return requests.get(f"{BASE}/api/v1/{entity_type}/{entity_id}")

def suggest_fstring(q):
    return requests.get(f"{BASE}/api/v1/widgets/suggest", params={"q": q})

def suggest_const(q):
    return requests.get(BASE + SUGGEST_PATH, params={"q": q})


def fetch_weekly():
    return requests.get(f"{BASE}/api/v1/reports/weekly")
