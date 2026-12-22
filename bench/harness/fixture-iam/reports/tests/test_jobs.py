from reports import jobs, store as store_mod


def test_nightly_export_saves(mocker, cfg):
    save = mocker.patch.object(store_mod.ReportStore, "save")
    jobs.nightly_export(cfg, [1])
    save.assert_called_once()
