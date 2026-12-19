"""Generic entity helpers. These do not call the suggest endpoint."""
import httpx


def fetch_entity(entity_type: str, entity_id: str) -> dict:
    resp = httpx.get(f"/api/v1/{entity_type}/{entity_id}")
    resp.raise_for_status()
    return resp.json()


def get_widget_content(widget_id: str) -> dict:
    resp = httpx.get(f"/api/v1/widgets/{widget_id}?content=true")
    resp.raise_for_status()
    return resp.json()
