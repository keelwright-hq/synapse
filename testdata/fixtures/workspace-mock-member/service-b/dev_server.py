from flask import Flask

dev = Flask(__name__)


# Stands in for the reports service during local development.
@dev.get("/api/v1/reports/weekly")
def mock_weekly_report():
    return {"rows": []}
