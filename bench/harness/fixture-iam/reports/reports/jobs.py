from reports.store import ReportStore


def nightly_export(cfg, rows):
    store = ReportStore(cfg.dsn)
    return store.save(rows)
