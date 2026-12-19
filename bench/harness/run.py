#!/usr/bin/env python3
"""Token-cost benchmark: grep/read vs Graphify vs Synapse on scripted code questions.

Each task in tasks.json lists the fixed command sequence an agent would run for
each approach. The harness runs every command in the target repo, captures
stdout+stderr, and estimates the tokens an agent would read: the command text
plus its output, at 4 characters per token. No LLM is called, so runs are
deterministic for a given repo commit and tool versions.

An approach "answers" a task when every expected item (any alias) appears in
its combined output. When it does not, the grep/read approach's cost is added
as the fallback an agent would need to finish the job. A task may also list
"unexpected" items (same shape): a wrong answer, such as a caller that does not
call the route. Any unexpected item in the output makes the answer incomplete,
and the result records it under "wrong". Tasks without the key are scored as
before, and their results have no "wrong" fields.

Usage:
  run.py --repo PATH --graph PATH/graphify-out/graph.json \
         --synapse PATH/synapse --data-dir PATH [--tasks tasks.example.json] \
         [--out results.json] [--raw-dir DIR] [--approaches grep,synapse]

--approaches picks which approaches to run (default: all three). grep is
always required, because it is the fallback. --graph is only required when
graphify runs.

Raw command outputs may contain source code; they are written only to
--raw-dir (if given), never to results.json.
"""
import argparse
import json
import math
import os
import shlex
import subprocess
import sys

CHARS_PER_TOKEN = 4
APPROACHES = ("grep", "graphify", "synapse")


def est_tokens(text):
    return math.ceil(len(text) / CHARS_PER_TOKEN)


def run_step(cmd, cwd):
    p = subprocess.run(["bash", "-c", cmd], cwd=cwd, capture_output=True, text=True, errors="replace")
    return p.stdout + p.stderr, p.returncode


def score(expected, text):
    hit = [any(a in text for a in aliases) for aliases in expected]
    return sum(hit), len(hit), [aliases[0] for aliases, ok in zip(expected, hit) if not ok]


def wrong_items(unexpected, text):
    return [aliases[0] for aliases in unexpected if any(a in text for a in aliases)]


def check_commit(repo, want):
    """Exit unless repo is a clean git checkout at the commit the tasks were keyed against."""
    def git(*a):
        p = subprocess.run(["git", "-C", repo, *a], capture_output=True, text=True)
        if p.returncode != 0:
            sys.exit(f"run.py: {repo} is not a git checkout: {p.stderr.strip()}")
        return p.stdout.strip()
    head = git("rev-parse", "HEAD")
    if len(want) < 7 or not head.startswith(want):
        sys.exit(f"run.py: {repo} is at {head[:12]}, but the tasks were keyed against {want}")
    if git("status", "--porcelain"):
        sys.exit(f"run.py: {repo} has uncommitted or untracked changes; results would not match {want}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--repo", required=True)
    ap.add_argument("--graph", default=None, help="Graphify graph.json (required when graphify runs)")
    ap.add_argument("--synapse", required=True)
    ap.add_argument("--data-dir", required=True)
    ap.add_argument("--repo-name", default=None, help="synapse --repo name (default: tasks.json repo)")
    ap.add_argument("--tasks", default=os.path.join(os.path.dirname(os.path.abspath(__file__)), "tasks.example.json"))
    ap.add_argument("--out", default="results.json")
    ap.add_argument("--raw-dir", default=None)
    ap.add_argument("--workspace", default=None, help="synapse.yaml: run Synapse federated over a workspace instead of one repo")
    ap.add_argument("--approaches", default=",".join(APPROACHES), help="comma-separated subset of grep,graphify,synapse; grep is required")
    args = ap.parse_args()

    picked = {a.strip() for a in args.approaches.split(",") if a.strip()}
    approaches = tuple(a for a in APPROACHES if a in picked)
    unknown = picked - set(APPROACHES)
    if unknown or "grep" not in approaches:
        sys.exit(f"run.py: --approaches must be a subset of {','.join(APPROACHES)} that includes grep")
    if "graphify" in approaches and not args.graph:
        sys.exit("run.py: --graph is required when graphify runs")

    spec = json.load(open(args.tasks))
    repo = os.path.abspath(args.repo)
    check_commit(repo, spec["repo_commit"])
    name = args.repo_name or spec["repo"]
    scope = ["--workspace", os.path.abspath(args.workspace)] if args.workspace else ["--repo", name]
    syn = " ".join(shlex.quote(x) for x in [os.path.abspath(args.synapse), *scope, "--data-dir", os.path.abspath(args.data_dir)])
    subs = {"{syn}": syn, "{root}": shlex.quote(repo)}
    if args.graph:
        subs["{graph}"] = shlex.quote(os.path.abspath(args.graph))
    if args.raw_dir:
        os.makedirs(args.raw_dir, exist_ok=True)

    results = []
    for task in spec["tasks"]:
        row = {"id": task["id"], "question": task["question"], "approaches": {}}
        for appr in approaches:
            text, chars, steps = "", 0, []
            for tmpl in task["approaches"][appr]:
                cmd = tmpl
                for k, v in subs.items():
                    cmd = cmd.replace(k, v)
                out, rc = run_step(cmd, repo)
                # The agent reads the command it wrote (as the template, not
                # machine-specific paths) and the full output.
                read = tmpl + "\n" + out
                text += read
                chars += len(read)
                steps.append({"command": tmpl, "exit": rc, "output_bytes": len(out.encode()), "output_lines": out.count("\n")})
            found, total, missing = score(task["expected"], text)
            row["approaches"][appr] = {
                "steps": steps,
                "tool_calls": len(steps),
                "chars_read": chars,
                "est_tokens": math.ceil(chars / CHARS_PER_TOKEN),
                "found": found,
                "expected": total,
                "missing": missing,
                "complete": found == total,
            }
            if "unexpected" in task:
                wrong = wrong_items(task["unexpected"], text)
                a = row["approaches"][appr]
                a["wrong"] = len(wrong)
                a["wrong_items"] = wrong
                a["complete"] = a["complete"] and not wrong
            if args.raw_dir:
                with open(os.path.join(args.raw_dir, f"{task['id']}.{appr}.txt"), "w") as f:
                    f.write(text)
        base = row["approaches"]["grep"]
        for appr in approaches:
            a = row["approaches"][appr]
            a["fallback_to_grep"] = not a["complete"] and appr != "grep"
            a["est_tokens_to_answer"] = a["est_tokens"] + (base["est_tokens"] if a["fallback_to_grep"] else 0)
            a["tool_calls_to_answer"] = a["tool_calls"] + (base["tool_calls"] if a["fallback_to_grep"] else 0)
        results.append(row)

    totals = {}
    for appr in approaches:
        rows = [r["approaches"][appr] for r in results]
        totals[appr] = {
            "est_tokens": sum(a["est_tokens"] for a in rows),
            "est_tokens_to_answer": sum(a["est_tokens_to_answer"] for a in rows),
            "tool_calls_to_answer": sum(a["tool_calls_to_answer"] for a in rows),
            "tasks_complete": sum(1 for a in rows if a["complete"]),
            "items_found": sum(a["found"] for a in rows),
            "items_expected": sum(a["expected"] for a in rows),
        }
        if any("wrong" in a for a in rows):
            totals[appr]["items_wrong"] = sum(a.get("wrong", 0) for a in rows)

    out = {
        "repo": spec["repo"],
        "repo_commit": spec["repo_commit"],
        "token_estimate": f"ceil(characters / {CHARS_PER_TOKEN}); command text + full stdout/stderr",
        "tasks": results,
        "totals": totals,
    }
    with open(args.out, "w") as f:
        json.dump(out, f, indent=1)
        f.write("\n")

    w = sys.stdout.write
    iw = max([13] + [len(r["id"]) + 2 for r in results])
    w(f"{'task':<{iw}}" + "".join(f"{a + ' tok':>14}{'found':>8}" for a in approaches) + "\n")
    for r in results:
        w(f"{r['id']:<{iw}}")
        for appr in approaches:
            a = r["approaches"][appr]
            mark = "!" if a.get("wrong") else "" if a["complete"] else "*"
            w(f"{a['est_tokens']:>14,}{str(a['found']) + '/' + str(a['expected']) + mark:>8}")
        w("\n")
    w(f"{'total':<{iw}}" + "".join(f"{totals[a]['est_tokens']:>14,}{str(totals[a]['tasks_complete']) + '/' + str(len(results)):>8}" for a in approaches) + "\n")
    w(f"{'to answer':<{iw}}" + "".join(f"{totals[a]['est_tokens_to_answer']:>14,}{'':>8}" for a in approaches) + "\n")
    w("* incomplete answer; 'to answer' adds the grep/read cost as fallback\n")
    if any("wrong" in a for r in results for a in r["approaches"].values()):
        w("! output names an unexpected (wrong) item; counted as incomplete\n")


if __name__ == "__main__":
    main()
