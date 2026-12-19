import requests


def rel_widget(widget_id):
    return requests.get(f"/api/v1/widgets/{widget_id}?content=true")


def rel_entity(entity_type, entity_id):
    return requests.get(f"/api/v1/{entity_type}/{entity_id}")


def rel_thing():
    return requests.get("/api/v1/local/thing")
