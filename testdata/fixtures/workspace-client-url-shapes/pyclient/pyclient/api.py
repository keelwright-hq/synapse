import os

import httpx

client = httpx.Client(base_url=os.environ["API_URL"])


def find_user(name):
    return client.get(f"api/v1/users/by-name/{name}").json()
