"""Clients for suggest-svc. Three ways of building the same URL."""
import os

import httpx

SUGGEST_BASE = os.environ["SUGGEST_SERVICE_URL"]
SUGGEST_PATH = "/api/v1/widgets/suggest"


def fetch_suggestions(query: str) -> list[dict]:
    resp = httpx.get(f"{SUGGEST_BASE}/api/v1/widgets/suggest", params={"q": query})
    resp.raise_for_status()
    return resp.json()


def rank_suggestions(query: str, limit: int = 5) -> list[dict]:
    resp = httpx.get(SUGGEST_BASE + SUGGEST_PATH, params={"q": query})
    resp.raise_for_status()
    return resp.json()[:limit]


def warm_suggest_cache(prefixes: list[str]) -> int:
    warmed = 0
    for prefix in prefixes:
        resp = httpx.get(SUGGEST_BASE + "/api/v1/widgets/suggest", params={"q": prefix})
        if resp.status_code == 200:
            warmed += 1
    return warmed
