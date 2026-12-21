class ReportStore:
    def __init__(self, dsn):
        self.dsn = dsn

    def save(self, rows):
        return len(rows)
