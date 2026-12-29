#!/usr/bin/env python3
"""Tests for agent_run.py. Standard library only; no claude and no network.

  python3 -m unittest bench/harness/test_agent_run.py
"""
import io
import json
import os
import stat
import sys
import tempfile
import unittest
from contextlib import redirect_stdout, redirect_stderr

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import agent_run  # noqa: E402

RESULT = {
    "type": "result", "subtype": "success", "is_error": False, "num_turns": 4, "duration_ms": 1200,
    "result": "Callers are fetch_suggestions and rank_suggestions. fetch_entity does not call it.\n"
              "ANSWER:\nservice_b/client.py\nfetch_suggestions\nrank_suggestions\n",
    "total_cost_usd": 0.0123,
    "usage": {"input_tokens": 10, "output_tokens": 50, "cache_creation_input_tokens": 1000, "cache_read_input_tokens": 3000},
    "modelUsage": {
        "claude-sonnet-x": {"inputTokens": 12, "outputTokens": 60, "cacheCreationInputTokens": 1000, "cacheReadInputTokens": 3000, "costUSD": 0.012},
        "claude-haiku-x": {"inputTokens": 100, "outputTokens": 5, "cacheCreationInputTokens": 0, "cacheReadInputTokens": 0, "costUSD": 0.0003},
    },
    "permission_denials": [],
}


def stream(result=RESULT, mcp_status="connected", tools=("Grep", "mcp__synapse__affected", "Read")):
    evs = [{"type": "system", "subtype": "init", "mcp_servers": [{"name": "synapse", "status": mcp_status}] if mcp_status else []}]
    for t in tools:
        evs.append({"type": "assistant", "message": {"content": [{"type": "tool_use", "name": t, "input": {}}]}})
    if result is not None:
        evs.append(result)
    return "\n".join(json.dumps(e) for e in evs) + "\n"


class ParseStream(unittest.TestCase):
    def test_tokens_from_model_usage(self):
        r = agent_run.parse_stream(stream())
        self.assertEqual(r["token_source"], "modelUsage")
        self.assertEqual(r["tokens"]["input_tokens"], 112)
        self.assertEqual(r["tokens"]["output_tokens"], 65)
        self.assertEqual(r["tokens"]["total_tokens"], 112 + 65 + 1000 + 3000)
        self.assertEqual(r["cost_usd"], 0.0123)
        self.assertEqual(r["num_turns"], 4)
        self.assertEqual(r["tool_calls"], 3)
        self.assertEqual(r["synapse_calls"], 1)
        self.assertEqual(r["mcp_servers"], {"synapse": "connected"})

    def test_falls_back_to_usage(self):
        res = dict(RESULT)
        del res["modelUsage"]
        r = agent_run.parse_stream(stream(res))
        self.assertEqual(r["token_source"], "usage")
        self.assertEqual(r["tokens"]["total_tokens"], 4060)

    def test_no_usage_is_an_error(self):
        res = {k: v for k, v in RESULT.items() if k not in ("modelUsage", "usage")}
        with self.assertRaisesRegex(ValueError, "no token usage"):
            agent_run.parse_stream(stream(res))

    def test_no_result_is_an_error(self):
        with self.assertRaisesRegex(ValueError, "no result event"):
            agent_run.parse_stream("not json\n" + stream(None))


class Score(unittest.TestCase):
    task = {"expected": [["fetch_suggestions"], ["rank_suggestions"], ["warm_suggest_cache"]],
            "unexpected": [["fetch_entity"], ["get_widget_content"]]}

    def test_scores_answer_block_only(self):
        r = agent_run.score_answer(self.task, RESULT["result"])
        self.assertTrue(r["answer_block"])
        self.assertEqual((r["found"], r["expected"], r["wrong"]), (2, 3, 0))
        self.assertEqual(r["missing"], ["warm_suggest_cache"])
        self.assertFalse(r["complete"])

    def test_wrong_item_in_block(self):
        r = agent_run.score_answer(self.task, "ANSWER:\nfetch_suggestions\nrank_suggestions\nwarm_suggest_cache\nfetch_entity")
        self.assertEqual(r["wrong_items"], ["fetch_entity"])
        self.assertFalse(r["complete"])

    def test_whole_answer_without_block(self):
        r = agent_run.score_answer({"expected": [["a.cs"]]}, "It is in src/a.cs")
        self.assertFalse(r["answer_block"])
        self.assertTrue(r["complete"])
        self.assertNotIn("wrong", r)


class Sufficiency(unittest.TestCase):
    def test_no_file_tools_after_synapse(self):
        r = agent_run.sufficiency(["Glob", "Grep", "mcp__synapse__affected", "mcp__synapse__resolve_api", "Glob"])
        self.assertEqual(r, {"synapse_sufficient": True, "file_calls_after_synapse": 0, "file_calls_before_synapse": 1})

    def test_read_after_synapse(self):
        r = agent_run.sufficiency(["mcp__synapse__affected", "Read", "Grep"])
        self.assertFalse(r["synapse_sufficient"])
        self.assertEqual(r["file_calls_after_synapse"], 2)

    def test_never_called_synapse(self):
        self.assertIsNone(agent_run.sufficiency(["Grep", "Read"])["synapse_sufficient"])

    def test_parse_stream_records_it(self):
        r = agent_run.parse_stream(stream(tools=("Grep", "mcp__synapse__affected", "Read")))
        self.assertFalse(r["synapse_sufficient"])
        self.assertEqual((r["file_calls_before_synapse"], r["file_calls_after_synapse"]), (1, 1))

    def test_totals(self):
        runs = [
            {"synapse_sufficient": True, "file_calls_after_synapse": 0, "complete": True},
            {"synapse_sufficient": True, "file_calls_after_synapse": 0, "complete": False},
            {"synapse_sufficient": False, "file_calls_after_synapse": 3, "complete": True},
            {"synapse_sufficient": None, "file_calls_after_synapse": 0, "complete": True},
        ]
        t = agent_run.sufficient_totals(runs)
        self.assertEqual((t["synapse_runs"], t["synapse_sufficient_runs"], t["synapse_sufficient_correct_runs"]), (3, 2, 1))
        self.assertEqual(t["synapse_sufficient_rate"], 0.5)
        self.assertEqual(t["file_calls_after_synapse"], 3)


class Precision(unittest.TestCase):
    def test_wrong_free_rate_over_keyed_runs(self):
        runs = [{"found": 2, "expected": 2, "wrong": 0}, {"found": 2, "expected": 2, "wrong": 1},
                {"found": 1, "expected": 2}]
        p = agent_run.precision(runs)
        self.assertEqual((p["keyed_runs"], p["wrong_runs"], p["wrong_free_rate"]), (2, 1, 0.5))
        self.assertEqual(p["recall"], round(5 / 6, 4))


def load(name):
    with open(os.path.join(agent_run.HERE, name)) as f:
        return json.load(f)


class TaskFiles(unittest.TestCase):
    """Every task file: an answer that lists the first alias of each expected
    item is complete and names no unexpected item, so the keys do not contradict
    each other (an expected alias must not contain an unexpected one)."""

    def test_keys_are_consistent(self):
        for name in agent_run.DEFAULT_TASKS:
            spec = load(name)
            self.assertIn(spec["repo"], agent_run.FIXTURES, name)
            for task in spec["tasks"]:
                answer = "ANSWER:\n" + "\n".join(aliases[0] for aliases in task["expected"])
                r = agent_run.score_answer(task, answer)
                self.assertTrue(r["complete"], (name, task["id"], r))

    def test_eshop_tasks_are_keyed_for_precision(self):
        spec = load("tasks.eshop.json")
        self.assertGreaterEqual(len(spec["tasks"]), 8)
        for task in spec["tasks"]:
            self.assertTrue(task.get("unexpected"), task["id"])
            self.assertIn(task.get("kind"), {"ambiguous-name", "cross-service-http", "cross-service-grpc", "dispatch", "mocks", "breadth", "chain"}, task["id"])

    def test_dispatch_tasks_have_keys_and_a_fixture(self):
        spec = load("tasks.dispatch.json")
        self.assertIn(spec["repo"], agent_run.FIXTURES)
        self.assertNotIn("tasks.dispatch.json", agent_run.DEFAULT_TASKS)
        self.assertEqual(len({t["id"] for t in spec["tasks"]}), 12)
        self.assertEqual(sum(len(t["expected"]) for t in spec["tasks"]), 230)

    def test_bitwarden_tasks_are_keyed_for_precision(self):
        spec = load("tasks.bitwarden.json")
        self.assertIn(spec["repo"], agent_run.FIXTURES)
        self.assertNotIn("tasks.bitwarden.json", agent_run.DEFAULT_TASKS)
        self.assertEqual(len(spec["tasks"]), 10)
        self.assertEqual(len({t["id"] for t in spec["tasks"]}), 10)
        for task in spec["tasks"]:
            self.assertTrue(task.get("unexpected"), task["id"])
            answer = "ANSWER:\n" + "\n".join(aliases[0] for aliases in task["expected"])
            r = agent_run.score_answer(task, answer)
            self.assertTrue(r["complete"], (task["id"], r))
            # No expected alias may contain an unexpected one: a right answer
            # must never score as wrong.
            for aliases in task["expected"]:
                for a in aliases:
                    for bad in task["unexpected"]:
                        self.assertFalse(any(b in a for b in bad), (task["id"], a, bad))

    def test_service_names_allowed_in_answer(self):
        # retest-calls-from is keyed by a service name; the prompt must ask for services.
        self.assertIn("every service", agent_run.PROMPT)
        spec = load("tasks.mesh-retest.json")
        task = next(t for t in spec["tasks"] if t["id"] == "retest-calls-from")
        self.assertTrue(agent_run.score_answer(task, "service-b calls it over HTTP.\nANSWER:\nsuggest-svc\n")["complete"])


class Command(unittest.TestCase):
    def test_modes_differ_only_in_mcp(self):
        off = agent_run.claude_cmd("claude", "sonnet", "q", "off", "/x/mcp.json")
        on = agent_run.claude_cmd("claude", "sonnet", "q", "on", "/x/mcp.json")
        self.assertNotIn("--mcp-config", off)
        self.assertEqual(on[on.index("--mcp-config") + 1], "/x/mcp.json")
        self.assertIn("--strict-mcp-config", off)
        self.assertEqual(off[off.index("--model") + 1], "sonnet")
        self.assertEqual(off[off.index("--allowedTools") + 1], "Read Grep Glob")
        self.assertEqual(on[on.index("--allowedTools") + 1], "Read Grep Glob mcp__synapse")
        strip = lambda c: [x for x in c if x not in ("--mcp-config", "/x/mcp.json") and not x.startswith("Read Grep Glob")]
        self.assertEqual(strip(off), strip(on))
        self.assertNotIn("Bash", " ".join(on))

    def test_members(self):
        here = os.path.dirname(os.path.abspath(__file__))
        self.assertEqual(agent_run.members_of(os.path.join(here, "fixture-mesh", "synapse.yaml")), ["orders-api", "web", "mobile"])


FAKE_CLAUDE = r'''#!/usr/bin/env python3
import json, sys
mcp = "--mcp-config" in sys.argv
if "--version" in sys.argv:
    print("9.9.9 (fake)"); sys.exit(0)
print(json.dumps({"type": "system", "subtype": "init", "mcp_servers": [{"name": "synapse", "status": "connected"}] if mcp else []}))
print(json.dumps({"type": "assistant", "message": {"content": [{"type": "tool_use", "name": "mcp__synapse__affected" if mcp else "Grep", "input": {}}]}}))
ans = "ANSWER:\norders-api/src/Services/OrderService.cs\norders-api/src/Controllers/OrdersController.cs\norders-api/src/Program.cs\n"
if mcp:
    ans += "orders-api/tests/OrdersControllerTests.cs\n"
n = 100 if mcp else 300
print(json.dumps({"type": "result", "subtype": "success", "num_turns": 2, "result": ans, "total_cost_usd": 0.01,
                  "usage": {}, "modelUsage": {"m": {"inputTokens": n, "outputTokens": 10, "cacheCreationInputTokens": 0, "cacheReadInputTokens": 0}}}))
'''


class EndToEnd(unittest.TestCase):
    def test_dry_run_runs_nothing(self):
        with tempfile.TemporaryDirectory() as d:
            work = os.path.join(d, "work")
            buf = io.StringIO()
            with redirect_stdout(buf):
                agent_run.main(["--model", "sonnet", "--dry-run", "--work-dir", work, "--only", "cs-interface-impact"])
            out = buf.getvalue()
            self.assertIn("make_mesh_fixture.sh", out)
            self.assertIn("--mcp-config", out)
            self.assertEqual(out.count("-p "), 2)
            self.assertFalse(os.path.exists(work))

    def test_dry_run_eshop_clones(self):
        with tempfile.TemporaryDirectory() as d:
            buf = io.StringIO()
            with redirect_stdout(buf):
                agent_run.main(["--model", "sonnet", "--dry-run", "--work-dir", os.path.join(d, "w"),
                                "--tasks", "tasks.eshop.json", "--only", "eshop-mock-grant-url"])
            out = buf.getvalue()
            self.assertIn("make_eshop_fixture.sh", out)
            self.assertEqual(out.count("-p "), 2)

    def test_dry_run_bitwarden_fetches(self):
        with tempfile.TemporaryDirectory() as d:
            buf = io.StringIO()
            with redirect_stdout(buf):
                agent_run.main(["--model", "sonnet", "--dry-run", "--work-dir", os.path.join(d, "w"),
                                "--tasks", "tasks.bitwarden.json", "--only", "bw-revoke-v2-users"])
            out = buf.getvalue()
            self.assertIn("make_bitwarden_fixture.sh", out)
            self.assertEqual(out.count("-p "), 2)

    def test_relative_synapse_becomes_absolute(self):
        with tempfile.TemporaryDirectory() as d:
            buf = io.StringIO()
            with redirect_stdout(buf):
                agent_run.main(["--model", "sonnet", "--dry-run", "--work-dir", os.path.join(d, "w"),
                                "--synapse", "../../synapse", "--only", "cs-interface-impact"])
            self.assertIn(json.dumps(os.path.abspath("../../synapse")), buf.getvalue())

    def test_fake_claude_run(self):
        with tempfile.TemporaryDirectory() as d:
            fake = os.path.join(d, "claude")
            with open(fake, "w") as f:
                f.write(FAKE_CLAUDE)
            os.chmod(fake, os.stat(fake).st_mode | stat.S_IEXEC)
            out_path = os.path.join(d, "res.json")
            buf = io.StringIO()
            with redirect_stdout(buf), redirect_stderr(io.StringIO()):
                agent_run.main(["--model", "sonnet", "--claude", fake, "--synapse", "true",
                                "--tasks", "tasks.mesh.json", "--only", "cs-interface-impact",
                                "--work-dir", os.path.join(d, "work"), "--out", out_path, "--runs", "2"])
            doc = json.load(open(out_path))
            t = doc["totals"]
            self.assertEqual(t["off"]["runs"], 2)
            self.assertEqual(t["off"]["total_tokens"], 620)
            self.assertEqual(t["on"]["total_tokens"], 220)
            self.assertEqual((t["off"]["complete_runs"], t["on"]["complete_runs"]), (0, 2))
            self.assertEqual(t["on"]["synapse_calls"], 2)
            self.assertEqual((t["on"]["synapse_sufficient_runs"], t["on"]["synapse_sufficient_rate"]), (2, 1.0))
            self.assertEqual(t["off"]["synapse_runs"], 0)
            self.assertIn("Synapse-sufficient 2/2", buf.getvalue())
            self.assertEqual(doc["claude_version"], "9.9.9 (fake)")
            self.assertNotIn("answer", doc["tasks"][0]["modes"]["on"][0])
            self.assertIn("cs-interface-impact", buf.getvalue())


if __name__ == "__main__":
    unittest.main()
