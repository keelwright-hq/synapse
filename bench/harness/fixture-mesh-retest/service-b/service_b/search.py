from service_b.clients.suggest import fetch_suggestions, rank_suggestions


def search_page(query: str) -> dict:
    return {"query": query, "top": rank_suggestions(query), "all": fetch_suggestions(query)}
