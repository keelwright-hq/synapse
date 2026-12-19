import os

import httpx

SHOP_URL = os.environ["SHOP_URL"]


def suggest(query):
    return httpx.get(f"{SHOP_URL}/api/v1/widgets/suggest", params={"q": query})


def stats():
    return httpx.get(f"{SHOP_URL}/admin/stats")


def invoice(invoice_id):
    return httpx.get(f"{SHOP_URL}/billing/invoices/{invoice_id}")
