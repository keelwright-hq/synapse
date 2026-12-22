#!/usr/bin/env python3
"""Tests for report_to_fixture.py. Standard library only.

  python3 -m unittest bench/harness/test_report_to_fixture.py
"""
import io
import json
import os
import sys
import tempfile
import unittest
from contextlib import redirect_stdout

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import report_to_fixture as rtf  # noqa: E402

CARD = {"kind": "unlinked_call", "member": "member#1", "lang": "C#", "where": "member#1/…/File#3.cs:40",
        "reason": "dynamic_path", "shape": "C#: GET /api/{param} via wrapper SendAsync(HttpMethod, path)"}

REPORT = {
    "header": {"format": "synapse.feedback.coverage/1", "version": "v0.7.0", "commit": "abc1234",
               "os": "linux", "arch": "amd64", "date": "2026-12-20", "mode": "workspace",
               "members": 2, "names": False, "snippets": True},
    "members": [{"name": "member#1",
                 "corpus": {"parse_errors": [{"kind": "parse_error", "member": "member#1", "lang": "Python",
                                              "where": "member#1/File#9.py", "reason": "parse",
                                              "shape": "Python: file failed at step parse"}]},
                 "abstract_methods": {"cards": []}}],
    "http": {
        "unlinked_cards": [CARD, dict(CARD, where="member#1/…/File#4.cs:7", snippet=["var secret = 1;"])],
        "routes_not_linked": [{"member": "member#2", "cards": [
            {"kind": "route_not_linked", "member": "member#2", "lang": "Clojure", "where": "member#2/File#1.clj:3",
             "reason": "could not link", "shape": "Clojure: route GET /api/{seg}, no call | in the set links to it"}]}],
    },
    "precision_hints": [{"kind": "same_name_types", "member": "member#2", "lang": "", "reason": "type link made by name",
                         "shape": "type Type#2 declared 3 times"}],
}


def write_report(d, rep=REPORT):
    p = os.path.join(d, "synapse-feedback.json")
    with open(p, "w") as f:
        json.dump(rep, f)
    return p


def run(argv):
    buf = io.StringIO()
    with redirect_stdout(buf):
        rc = rtf.main(argv)
    return rc, buf.getvalue()


class ReportToFixture(unittest.TestCase):
    def test_skeleton(self):
        with tempfile.TemporaryDirectory() as d:
            out = os.path.join(d, "fx")
            rc, stdout = run([write_report(d), "--out", out, "--id", "r1"])
            self.assertEqual(rc, 0)
            self.assertIn("4 shape card(s) from 5 item(s)", stdout)
            cards = sorted(os.listdir(os.path.join(out, "cards")))
            self.assertEqual(cards, ["01-parse-error.py", "02-unlinked-call.cs", "03-route-not-linked.clj",
                                     "04-same-name-types.txt"])
            cs = open(os.path.join(out, "cards", "02-unlinked-call.cs")).read()
            self.assertIn("// shape: C#: GET /api/{param} via wrapper SendAsync(HttpMethod, path)", cs)
            self.assertIn("seen 2 time(s)", cs)
            self.assertIn("File#4.cs:7", cs)
            clj = open(os.path.join(out, "cards", "03-route-not-linked.clj")).read()
            self.assertTrue(clj.startswith(";; card 03"))
            py = open(os.path.join(out, "cards", "01-parse-error.py")).read()
            self.assertTrue(py.startswith("# card 01"))

            tasks = json.load(open(os.path.join(out, "tasks.r1.json")))
            self.assertEqual(tasks["repo"], "report-r1")
            self.assertEqual(tasks["source_report"]["version"], "v0.7.0")
            self.assertEqual([t["id"] for t in tasks["tasks"]], ["r1-01", "r1-02", "r1-03", "r1-04"])
            self.assertEqual(tasks["tasks"][1]["card"], "cards/02-unlinked-call.cs")
            self.assertEqual(tasks["tasks"][1]["reason"], "dynamic_path")

            readme = open(os.path.join(out, "README.md")).read()
            self.assertIn("| [02](cards/02-unlinked-call.cs) | unlinked_call | C# | dynamic_path | 2 |", readme)
            self.assertIn("no call \\| in the set", readme)  # pipes escaped in the table

    def test_wrapper_unresolved_cards(self):
        with tempfile.TemporaryDirectory() as d:
            rep = json.loads(json.dumps(REPORT))
            rep["members"][0]["wrapper_calls"] = {"wrapper_unresolved_cards": [
                dict(CARD, kind="wrapper_unresolved", reason="not_declared")]}
            out = os.path.join(d, "fx")
            _, stdout = run([write_report(d, rep), "--out", out])
            self.assertIn("5 shape card(s) from 6 item(s)", stdout)
            cs = open(os.path.join(out, "cards", "02-wrapper-unresolved.cs")).read()
            self.assertIn("reason: not_declared", cs)
            self.assertIn("became no client call", cs)

    def test_snippets_never_copied(self):
        with tempfile.TemporaryDirectory() as d:
            out = os.path.join(d, "fx")
            run([write_report(d), "--out", out])
            for root, _, files in os.walk(out):
                for f in files:
                    self.assertNotIn("secret", open(os.path.join(root, f)).read(), f)

    def test_default_id_is_content_hash(self):
        with tempfile.TemporaryDirectory() as d:
            p = write_report(d)
            rid = rtf.report_id(open(p, "rb").read())
            self.assertEqual(len(rid), 10)
            cwd = os.getcwd()
            os.chdir(d)
            try:
                run([p])
            finally:
                os.chdir(cwd)
            self.assertTrue(os.path.isfile(os.path.join(d, f"fixture-report-{rid}", f"tasks.{rid}.json")))

    def test_refuses_names_without_flag(self):
        with tempfile.TemporaryDirectory() as d:
            rep = json.loads(json.dumps(REPORT))
            rep["header"]["names"] = True
            p = write_report(d, rep)
            with self.assertRaises(SystemExit) as e:
                run([p, "--out", os.path.join(d, "fx")])
            self.assertIn("--allow-names", str(e.exception.code))
            rc, _ = run([p, "--out", os.path.join(d, "fx"), "--allow-names"])
            self.assertEqual(rc, 0)

    def test_refuses_other_json_and_nonempty_out(self):
        with tempfile.TemporaryDirectory() as d:
            p = write_report(d, {"header": {"format": "other"}})
            with self.assertRaises(SystemExit) as e:
                run([p])
            self.assertIn("not a coverage report", str(e.exception.code))
            p = write_report(d)
            out = os.path.join(d, "fx")
            os.makedirs(out)
            open(os.path.join(out, "keep"), "w").close()
            with self.assertRaises(SystemExit) as e:
                run([p, "--out", out])
            self.assertIn("--force", str(e.exception.code))

    def test_force_clears_old_card_stubs(self):
        with tempfile.TemporaryDirectory() as d:
            out = os.path.join(d, "fx")
            run([write_report(d), "--out", out, "--id", "r1"])
            self.assertEqual(len(os.listdir(os.path.join(out, "cards"))), 4)
            smaller = dict(REPORT, http={}, precision_hints=[])
            rc, _ = run([write_report(d, smaller), "--out", out, "--id", "r1", "--force"])
            self.assertEqual(rc, 0)
            self.assertEqual(sorted(os.listdir(os.path.join(out, "cards"))), ["01-parse-error.py"])
            self.assertEqual(len(json.load(open(os.path.join(out, "tasks.r1.json")))["tasks"]), 1)

    def test_rejects_unsafe_id(self):
        with tempfile.TemporaryDirectory() as d:
            with self.assertRaises(SystemExit):
                run([write_report(d), "--id", "../x"])

    def test_empty_report(self):
        with tempfile.TemporaryDirectory() as d:
            rep = {"header": REPORT["header"]}
            out = os.path.join(d, "fx")
            rc, stdout = run([write_report(d, rep), "--out", out, "--id", "e"])
            self.assertEqual(rc, 0)
            self.assertIn("0 shape card(s)", stdout)
            self.assertEqual(json.load(open(os.path.join(out, "tasks.e.json")))["tasks"], [])


if __name__ == "__main__":
    unittest.main()
