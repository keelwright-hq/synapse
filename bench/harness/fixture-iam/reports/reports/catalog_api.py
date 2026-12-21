import os

import httpx

client = httpx.Client(base_url=os.environ.get("CATALOG_URL", "http://localhost:5000/"))


def find_user(name):
    return client.get(f"api/v1/users/by-name/{name}").json()


def tenant_items(tenant):
    return client.get(f"api/v1/tenants/{tenant}/items").json()
