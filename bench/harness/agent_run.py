#!/usr/bin/env python3
"""Real-agent quality check: Claude Code answering the bench tasks with and without Synapse MCP.

run.py replays fixed command sequences and estimates tokens at 4 characters per
token. This script asks a live agent instead. For every task it runs

  claude -p "<prompt>" --output-format stream-json --verbose --model MODEL ...

twice, in the fixture's workspace directory:

  off  built-in read-only tools only (Read, Grep, Glob); no MCP server
  on   the same tools plus the Synapse MCP server (`synapse mcp --workspace`)

Both modes get the same prompt and the same model. It records the token counts
Claude Code reports (input, output, cache creation, cache read), the estimated
cost, turns, the tools the agent called, and whether each expected item from
the task's answer key appears in the final answer. Matching is the same as
run.py: an item is found when any of its aliases appears in the text; any
"unexpected" item makes the answer incomplete.

Quality comes first: the main result is correct runs (every expected item and
no unexpected one), with recall and wrong-item counts beside it. The second
result is the Synapse-sufficient rate: the share of on-runs that call Synapse
and then no Read or Grep. Tokens are a guardrail: on should cost no more than
off. tasks.eshop.json asks questions about dotnet/eShop at a pinned commit
where plain search is easy to get wrong (names declared in several services,
cross-service HTTP and gRPC, MediatR and event dispatch, test doubles); its
fixture is a git clone, so building it needs network access.
tasks.bitwarden.json (10 tasks on bitwarden/server at a pinned commit) is not
in the default list: pass it with --tasks. Indexing it takes about 4 minutes.

It needs a signed-in Claude Code (`claude`), a `synapse` binary, git and bash.
It does not need or read an API key. Runs spend your Claude usage.

Usage:
  agent_run.py --model sonnet [--runs 3] [--dry-run]
               [--tasks tasks.mesh.json,tasks.mesh-endpoint.json,tasks.mesh-retest.json,tasks.eshop.json]
               [--work-dir /tmp/synapse-agent-bench] [--out results/agent-<commit>-<date>.json]

--dry-run builds nothing and calls nothing: it prints the commands it would run.
Answers can quote fixture code; they go to --raw-dir only, never to the results file.
"""
import argparse
import datetime
import json
import os
import shlex
import shutil
import statistics
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
from run import check_commit, score, wrong_items  # noqa: E402  same matching as run.py

DEFAULT_TASKS = ("tasks.mesh.json", "tasks.mesh-endpoint.json", "tasks.mesh-retest.json", "tasks.eshop.json")
MODES = ("off", "on")
BUILTIN_TOOLS = "Read,Grep,Glob"
MCP_NAME = "synapse"
# Tools that go back to the files. A Synapse-on run is "Synapse-sufficient" when
# it calls none of these after its first Synapse call.
FILE_TOOLS = ("Read", "Grep")

# Fixture builder and workspace file for each task file's "repo".
FIXTURES = {
    "mesh": "make_mesh_fixture.sh",
    "mesh-retest": "make_mesh_retest_fixture.sh",
    "eshop": "make_eshop_fixture.sh",  # clones dotnet/eShop (needs network)
    "bitwarden": "make_bitwarden_fixture.sh",  # fetches bitwarden/server (needs network)
    "dispatch": "make_dispatch_fixture.sh",  # fetches Netflix/dispatch (needs network)
}

PROMPT = (
    "You are in the root of a code workspace with these member repositories: {members}.\n"
    "Question: {question}\n"
    "Answer from the code only. Do not edit files.\n"
    "End your reply with a line that says exactly ANSWER: and below it one item per line: "
    "every file path (relative to the current directory), every function, method or class, "
    "and every service (workspace member) that is part of the answer. "
    "List nothing there that is not part of the answer."
)
ANSWER_MARK = "ANSWER:"

USAGE_KEYS = ("input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens")
# modelUsage entries use camelCase names for the same counts.
MODEL_USAGE_KEYS = {
    "input_tokens": "inputTokens",
    "output_tokens": "outputTokens",
    "cache_creation_input_tokens": "cacheCreationInputTokens",
    "cache_read_input_tokens": "cacheReadInputTokens",
}


def members_of(workspace_yaml):
    """Member names from a synapse.yaml, without a YAML parser: lines '  - name: X'."""
    names = []
    with open(workspace_yaml) as f:
        for line in f:
            s = line.strip()
            if s.startswith("- name:"):
                names.append(s.split(":", 1)[1].strip().strip("'\""))
    return names


def mcp_config(synapse, workspace_yaml, data_dir, root):
    return {"mcpServers": {MCP_NAME: {
        "command": synapse,
        "args": ["mcp", "--workspace", workspace_yaml, "--data-dir", data_dir, "--root", root],
    }}}


def claude_cmd(claude, model, prompt, mode, mcp_config_path=None, max_budget_usd=None):
    """The claude -p command for one run. Same flags in both modes except the MCP server."""
    allowed = BUILTIN_TOOLS.replace(",", " ")
    cmd = [claude, "-p", prompt,
           "--output-format", "stream-json", "--verbose",
           "--model", model,
           "--tools", BUILTIN_TOOLS,
           "--permission-mode", "dontAsk",
           "--setting-sources", "project",
           "--no-session-persistence",
           "--strict-mcp-config"]
    if mode == "on":
        cmd += ["--mcp-config", mcp_config_path]
        allowed += " mcp__" + MCP_NAME
    cmd += ["--allowedTools", allowed]
    if max_budget_usd is not None:
        cmd += ["--max-budget-usd", str(max_budget_usd)]
    return cmd


def parse_stream(text):
    """Read claude's stream-json output: the last result event and the tools called.

    Returns a dict with answer, token counts, cost, turns, tool calls and errors.
    Token counts come from modelUsage (whole run, every model, subagents
    included); 'usage' is kept as a cross-check. Raises ValueError when there is
    no result event or it carries no token counts.
    """
    result, tools, init, sequence = None, {}, None, []
    for line in text.splitlines():
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            ev = json.loads(line)
        except json.JSONDecodeError:
            continue
        t = ev.get("type")
        if t == "system" and ev.get("subtype") == "init":
            init = ev
        elif t == "assistant":
            for block in (ev.get("message") or {}).get("content") or []:
                if isinstance(block, dict) and block.get("type") == "tool_use":
                    name = block.get("name", "?")
                    tools[name] = tools.get(name, 0) + 1
                    sequence.append(name)
        elif t == "result":
            result = ev
    if result is None:
        raise ValueError("no result event in claude output")

    model_usage = result.get("modelUsage") or {}
    usage = result.get("usage") or {}
    if model_usage:
        tokens = {k: sum(int(m.get(v) or 0) for m in model_usage.values()) for k, v in MODEL_USAGE_KEYS.items()}
        source = "modelUsage"
    elif any(k in usage for k in USAGE_KEYS):
        tokens = {k: int(usage.get(k) or 0) for k in USAGE_KEYS}
        source = "usage"
    else:
        raise ValueError("result event has no token usage (no modelUsage or usage)")
    tokens["total_tokens"] = sum(tokens[k] for k in USAGE_KEYS)

    mcp_servers = None
    if init is not None:
        mcp_servers = {s.get("name"): s.get("status") for s in init.get("mcp_servers") or []}
    return {
        "answer": result.get("result") or "",
        "subtype": result.get("subtype"),
        "is_error": bool(result.get("is_error")),
        "num_turns": result.get("num_turns"),
        "duration_ms": result.get("duration_ms"),
        "cost_usd": result.get("total_cost_usd"),
        "tokens": tokens,
        "token_source": source,
        "usage_main_loop": {k: usage.get(k) for k in USAGE_KEYS if k in usage},
        "models": sorted(model_usage),
        "tool_calls": sum(tools.values()),
        "tools": dict(sorted(tools.items())),
        "synapse_calls": sum(n for name, n in tools.items() if is_synapse(name)),
        **sufficiency(sequence),
        "permission_denials": len(result.get("permission_denials") or []),
        "mcp_servers": mcp_servers,
    }


def is_synapse(tool):
    return tool.startswith("mcp__" + MCP_NAME + "__")


def sufficiency(sequence):
    """Whether the run went back to the files after its first Synapse call.

    synapse_sufficient is True when the run called Synapse and then no Read or
    Grep; False when it called Read or Grep after Synapse; None when it never
    called Synapse. file_calls_after_synapse counts those Read and Grep calls.
    """
    first = next((i for i, name in enumerate(sequence) if is_synapse(name)), None)
    if first is None:
        return {"synapse_sufficient": None, "file_calls_after_synapse": 0, "file_calls_before_synapse": 0}
    after = sum(1 for name in sequence[first + 1:] if name in FILE_TOOLS)
    before = sum(1 for name in sequence[:first] if name in FILE_TOOLS)
    return {"synapse_sufficient": after == 0, "file_calls_after_synapse": after, "file_calls_before_synapse": before}


def answer_block(answer):
    """The text after the last ANSWER: line, or None when the reply has none.

    Scoring only this block keeps an explanation such as "fetch_entity does not
    call it" from counting as a wrong item.
    """
    i = answer.rfind(ANSWER_MARK)
    return answer[i + len(ANSWER_MARK):] if i >= 0 else None


def score_answer(task, answer):
    block = answer_block(answer)
    text = answer if block is None else block
    found, total, missing = score(task["expected"], text)
    row = {"found": found, "expected": total, "missing": missing, "complete": found == total,
           "answer_block": block is not None, "answer_chars": len(answer)}
    if "unexpected" in task:
        wrong = wrong_items(task["unexpected"], text)
        row["wrong"] = len(wrong)
        row["wrong_items"] = wrong
        row["complete"] = row["complete"] and not wrong
    return row


def git_short(path):
    p = subprocess.run(["git", "-C", path, "rev-parse", "--short", "HEAD"], capture_output=True, text=True)
    return p.stdout.strip() if p.returncode == 0 else "unknown"


def tool_version(cmd):
    try:
        p = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
        return (p.stdout or p.stderr).strip().splitlines()[0] if (p.stdout or p.stderr).strip() else "unknown"
    except (OSError, subprocess.TimeoutExpired):
        return "unknown"


def show(cmd):
    return " ".join(shlex.quote(c) for c in cmd)


def summarize(results, modes):
    """Totals per mode: token sums, items found, tasks complete (all runs)."""
    totals = {}
    for mode in modes:
        runs = [r for t in results for r in t["modes"].get(mode, [])]
        tok = {k: sum(r["tokens"][k] for r in runs) for k in (*USAGE_KEYS, "total_tokens")}
        totals[mode] = {
            "runs": len(runs),
            "failed_runs": sum(1 for r in runs if r.get("error")),
            **tok,
            "cost_usd": round(sum(r.get("cost_usd") or 0 for r in runs), 6),
            "turns": sum(r.get("num_turns") or 0 for r in runs),
            "tool_calls": sum(r.get("tool_calls", 0) for r in runs),
            "synapse_calls": sum(r.get("synapse_calls", 0) for r in runs),
            "items_found": sum(r["found"] for r in runs),
            "items_expected": sum(r["expected"] for r in runs),
            "items_wrong": sum(r.get("wrong", 0) for r in runs),
            "complete_runs": sum(1 for r in runs if r["complete"]),
            "runs_without_answer_block": sum(1 for r in runs if not r.get("answer_block")),
        }
        totals[mode].update(precision(runs))
        totals[mode].update(sufficient_totals(runs))
        totals[mode]["by_kind"] = by_kind(results, mode)
    return totals


def precision(runs):
    """Recall and wrong-item counts. Only tasks with "unexpected" keys can show a
    wrong item, so the wrong-free rate is over those runs (keyed_runs)."""
    keyed = [r for r in runs if "wrong" in r]
    exp = sum(r["expected"] for r in runs)
    return {
        "recall": round(sum(r["found"] for r in runs) / exp, 4) if exp else None,
        "keyed_runs": len(keyed),
        "wrong_runs": sum(1 for r in keyed if r["wrong"]),
        "wrong_free_rate": round(sum(1 for r in keyed if not r["wrong"]) / len(keyed), 4) if keyed else None,
    }


def sufficient_totals(runs):
    """Synapse-sufficient runs: called Synapse, then no Read or Grep. The rate is
    over all runs of the mode, so a run that never calls Synapse counts against it."""
    used = [r for r in runs if r.get("synapse_sufficient") is not None]
    ok = [r for r in used if r["synapse_sufficient"]]
    return {
        "synapse_runs": len(used),
        "synapse_sufficient_runs": len(ok),
        "synapse_sufficient_correct_runs": sum(1 for r in ok if r["complete"]),
        "synapse_sufficient_rate": round(len(ok) / len(runs), 4) if runs else None,
        "file_calls_after_synapse": sum(r.get("file_calls_after_synapse", 0) for r in used),
    }


def by_kind(results, mode):
    """Complete runs per task kind (tasks without a kind are grouped by task file)."""
    out = {}
    for t in results:
        k = t.get("kind") or t["task_file"]
        runs = t["modes"].get(mode, [])
        a = out.setdefault(k, {"runs": 0, "complete_runs": 0, "wrong_runs": 0})
        a["runs"] += len(runs)
        a["complete_runs"] += sum(1 for r in runs if r["complete"])
        a["wrong_runs"] += sum(1 for r in runs if r.get("wrong"))
    return dict(sorted(out.items()))


def table(results, totals, modes):
    lines = []
    iw = max([10] + [len(t["id"]) + 2 for t in results])
    lines.append(f"{'task':<{iw}}" + "".join(f"{m + ' tok':>12}{'found':>9}{'syn':>5}" for m in modes))
    for t in results:
        row = f"{t['id']:<{iw}}"
        for m in modes:
            runs = t["modes"].get(m, [])
            if not runs:
                row += f"{'-':>12}{'-':>9}{'-':>5}"
                continue
            tok = int(statistics.median(r["tokens"]["total_tokens"] for r in runs))
            found = sum(r["found"] for r in runs)
            exp = sum(r["expected"] for r in runs)
            mark = "!" if any(r.get("wrong") for r in runs) else "" if all(r["complete"] for r in runs) else "*"
            if any(r.get("error") for r in runs):
                mark += "e"
            syn = sum(r.get("synapse_calls", 0) for r in runs)
            row += f"{tok:>12,}{f'{found}/{exp}{mark}':>9}{syn:>5}"
        lines.append(row)
    row = f"{'total':<{iw}}"
    for m in modes:
        a = totals[m]
        row += f"{a['total_tokens']:>12,}{str(a['complete_runs']) + '/' + str(a['runs']):>9}{a['synapse_calls']:>5}"
    lines.append(row)
    for m in modes:
        a = totals[m]
        wf = "-" if a["wrong_free_rate"] is None else f"{a['wrong_free_rate']:.0%}"
        lines.append(f"{m}: correct {a['complete_runs']}/{a['runs']} runs; recall {a['items_found']}/{a['items_expected']}; "
                     f"named a wrong item in {a['wrong_runs']}/{a['keyed_runs']} keyed runs (wrong-free {wf})")
        if m == "on":
            lines.append(f"on: Synapse-sufficient {a['synapse_sufficient_runs']}/{a['runs']} runs "
                         f"(called Synapse in {a['synapse_runs']}; sufficient and correct {a['synapse_sufficient_correct_runs']}; "
                         f"Read/Grep calls after the first Synapse call {a['file_calls_after_synapse']})")
        kinds = ", ".join(f"{k} {v['complete_runs']}/{v['runs']}" for k, v in a["by_kind"].items())
        lines.append(f"{m} by kind (correct/runs): {kinds}")
    for m in modes:
        a = totals[m]
        lines.append(f"{m}: input {a['input_tokens']:,}, cache write {a['cache_creation_input_tokens']:,}, "
                     f"cache read {a['cache_read_input_tokens']:,}, output {a['output_tokens']:,}; "
                     f"est. cost ${a['cost_usd']:.4f}; turns {a['turns']}; tool calls {a['tool_calls']}; "
                     f"items {a['items_found']}/{a['items_expected']}")
    lines.append("tok: median total tokens per run (input + cache write + cache read + output), from Claude Code's modelUsage")
    lines.append("found: items found over all runs; total row counts complete runs. * incomplete, ! names a wrong item, e a run failed")
    lines.append("syn: calls to Synapse MCP tools")
    lines.append("correct: every expected item and no unexpected (wrong) item. "
                 "Synapse-sufficient: called Synapse, then no Read or Grep; rate over all on-runs")
    return "\n".join(lines)


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--model", required=True, help="model for both modes, e.g. sonnet or a full model name")
    ap.add_argument("--tasks", default=",".join(DEFAULT_TASKS), help="comma-separated task files (relative to this folder or absolute)")
    ap.add_argument("--only", default=None, help="comma-separated task ids to run")
    ap.add_argument("--modes", default=",".join(MODES), help="off,on (default both)")
    ap.add_argument("--runs", type=int, default=1, help="runs per task and mode (default 1)")
    ap.add_argument("--work-dir", default=os.path.join("/tmp", "synapse-agent-bench"), help="where fixtures and graph data go; must not exist yet")
    ap.add_argument("--synapse", default="synapse")
    ap.add_argument("--claude", default="claude")
    ap.add_argument("--max-budget-usd", type=float, default=None, help="passed to each claude run")
    ap.add_argument("--timeout", type=int, default=900, help="seconds per claude run (default 900)")
    ap.add_argument("--out", default=None, help="default results/agent-<synapse commit>-<date>.json")
    ap.add_argument("--raw-dir", default=None, help="keep each run's full stream-json output and answer here")
    ap.add_argument("--dry-run", action="store_true", help="print the commands; build and run nothing")
    args = ap.parse_args(argv)

    modes = tuple(m for m in MODES if m in {x.strip() for x in args.modes.split(",")})
    if not modes:
        ap.error("--modes must include off, on or both")
    if args.runs < 1:
        ap.error("--runs must be at least 1")

    task_files = []
    for name in args.tasks.split(","):
        name = name.strip()
        path = name if os.path.isabs(name) else os.path.join(HERE, name)
        spec = json.load(open(path))
        if spec["repo"] not in FIXTURES:
            ap.error(f"{name}: no fixture builder for repo {spec['repo']!r}")
        task_files.append((os.path.basename(path), spec))
    only = {x.strip() for x in args.only.split(",")} if args.only else None

    # Absolute paths: the index and MCP commands run from the fixture, so a
    # relative --synapse such as ../../synapse would point elsewhere there.
    def resolve(tool):
        found = shutil.which(tool) or tool
        return os.path.abspath(found) if os.sep in found else found
    synapse = resolve(args.synapse)
    claude = resolve(args.claude)
    if not args.dry_run:
        for tool, label in ((synapse, "--synapse"), (claude, "--claude")):
            if not shutil.which(tool):
                sys.exit(f"agent_run.py: {label} {tool!r} not found")
        if os.path.exists(args.work_dir):
            sys.exit(f"agent_run.py: {args.work_dir} already exists; remove it or pass another --work-dir")
    work = os.path.abspath(args.work_dir)
    say = print if args.dry_run else (lambda *a: print(*a, file=sys.stderr))

    # Build and index each fixture once.
    fixtures = {}
    for _, spec in task_files:
        repo = spec["repo"]
        if repo in fixtures:
            continue
        root = os.path.join(work, repo)
        data = os.path.join(work, repo + "-data")
        ws = os.path.join(root, "synapse.yaml")
        cfg = os.path.join(work, repo + "-mcp.json")
        build = ["bash", os.path.join(HERE, FIXTURES[repo]), root]
        index = [synapse, "index", "--workspace", ws, "--data-dir", data]
        say(f"# fixture {repo}")
        say(show(build))
        say(f"(cd {shlex.quote(root)} && {show(index)})")
        say(f"# MCP config {cfg}: {json.dumps(mcp_config(synapse, ws, data, root))}")
        if not args.dry_run:
            os.makedirs(work, exist_ok=True)
            built = subprocess.run(build, check=True, capture_output=True, text=True)
            say(built.stdout.strip())
            check_commit(root, spec["repo_commit"])
            subprocess.run(index, cwd=root, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            with open(cfg, "w") as f:
                json.dump(mcp_config(synapse, ws, data, root), f, indent=1)
            members = members_of(ws)
        else:
            local = os.path.join(HERE, "fixture-" + repo, "synapse.yaml")
            members = members_of(local) if os.path.exists(local) else ["<members from the built synapse.yaml>"]
        fixtures[repo] = {"root": root, "cfg": cfg, "members": members}

    if args.raw_dir and not args.dry_run:
        os.makedirs(args.raw_dir, exist_ok=True)

    results = []
    for fname, spec in task_files:
        fx = fixtures[spec["repo"]]
        for task in spec["tasks"]:
            if only and task["id"] not in only:
                continue
            prompt = PROMPT.format(members=", ".join(fx["members"]), question=task["question"])
            row = {"id": task["id"], "task_file": fname, "kind": task.get("kind"), "repo": spec["repo"], "repo_commit": spec["repo_commit"],
                   "question": task["question"], "modes": {}}
            for mode in modes:
                cmd = claude_cmd(claude, args.model, prompt, mode, fx["cfg"], args.max_budget_usd)
                runs = []
                for i in range(args.runs):
                    if args.dry_run:
                        say(f"# {task['id']} {mode} run {i + 1}")
                        say(f"(cd {shlex.quote(fx['root'])} && {show(cmd)})")
                        continue
                    say(f"{task['id']} {mode} run {i + 1}/{args.runs} ...")
                    try:
                        p = subprocess.run(cmd, cwd=fx["root"], capture_output=True, text=True,
                                           errors="replace", timeout=args.timeout, stdin=subprocess.DEVNULL)
                        out, rc = p.stdout, p.returncode
                    except subprocess.TimeoutExpired as e:
                        out, rc = (e.stdout or b"").decode(errors="replace") if isinstance(e.stdout, bytes) else (e.stdout or ""), "timeout"
                    if args.raw_dir:
                        with open(os.path.join(args.raw_dir, f"{task['id']}.{mode}.{i + 1}.jsonl"), "w") as f:
                            f.write(out)
                    try:
                        run = parse_stream(out)
                    except ValueError as e:
                        if rc != "timeout" and "no token usage" in str(e):
                            sys.exit(f"agent_run.py: claude output has no token usage ({task['id']} {mode}); "
                                     "this check cannot measure tokens with this Claude Code version")
                        err = p.stderr.strip()[-500:] if rc != "timeout" else "timed out"
                        if rc != "timeout" and not results and not runs and all(not r for r in row["modes"].values()):
                            # The very first run produced nothing: claude is not signed in, the
                            # model name is wrong, or a flag is not supported. Stop before
                            # repeating it for every task.
                            sys.exit(f"agent_run.py: first claude run failed ({e}; exit {rc}):\n{err}")
                        run = {"answer": "", "tokens": {k: 0 for k in (*USAGE_KEYS, "total_tokens")},
                               "error": f"{e}; exit {rc}; {err}"}
                    run["exit"] = rc
                    if rc != 0 and "error" not in run:
                        run["error"] = f"exit {rc}"
                    if mode == "on" and run.get("mcp_servers") is not None and run["mcp_servers"].get(MCP_NAME) != "connected":
                        run["error"] = (run.get("error", "") + f" synapse MCP status {run['mcp_servers'].get(MCP_NAME)}").strip()
                    run.update(score_answer(task, run.pop("answer")))
                    runs.append(run)
                row["modes"][mode] = runs
            results.append(row)

    if args.dry_run:
        return 0

    commit = git_short(os.path.join(HERE, "..", ".."))
    date = datetime.date.today().isoformat()
    out_path = args.out or os.path.join(HERE, "results", f"agent-{commit}-{date}.json")
    totals = summarize(results, modes)
    doc = {
        "kind": "agent-run",
        "date": date,
        "synapse_commit": commit,
        "synapse_version": tool_version([synapse, "version"]),
        "claude_version": tool_version([claude, "--version"]),
        "model": args.model,
        "runs_per_task": args.runs,
        "modes": {"off": f"built-in tools {BUILTIN_TOOLS}, no MCP server",
                  "on": f"built-in tools {BUILTIN_TOOLS} + Synapse MCP (synapse mcp --workspace)"},
        "prompt_template": PROMPT,
        "token_source": "result.modelUsage summed over models; cost is Claude Code's client-side estimate",
        "scoring": "run.py alias matching on the final answer's ANSWER: block (whole answer when the block is missing); tool output is not scored. "
                   "A run is complete (correct) when it has every expected item and no unexpected item",
        "synapse_sufficient": f"on-runs that call Synapse and then none of {', '.join(FILE_TOOLS)}",
        "tasks": results,
        "totals": totals,
    }
    # A missing --out folder must not lose a run that took hours.
    os.makedirs(os.path.dirname(os.path.abspath(out_path)), exist_ok=True)
    with open(out_path, "w") as f:
        json.dump(doc, f, indent=1)
        f.write("\n")
    print(table(results, totals, modes))
    print(f"wrote {out_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
