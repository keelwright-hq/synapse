import os

import httpx

WIDGETS_URL = os.environ["WIDGETS_URL"]


def suggest(query):
    return httpx.get(f"{WIDGETS_URL}/api/v1/widgets/suggest", params={"q": query})


def widget(widget_id):
    return httpx.get(f"{WIDGETS_URL}/api/widgets/show/{widget_id}")
