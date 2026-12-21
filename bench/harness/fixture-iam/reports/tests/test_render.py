from tests.fakes.store import ReportStore


def test_render_empty():
    assert ReportStore().save([]) == 0
