from .store import ReportStore as Store


def backfill_month(cfg, months):
    store = Store(cfg.dsn)
    return [store.save(m) for m in months]
