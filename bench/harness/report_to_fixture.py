#!/usr/bin/env python3
"""Turn a shared `synapse feedback coverage` report into a fixture skeleton.

Python 3 standard library only.

  python3 report_to_fixture.py synapse-feedback.json --out fixture-report-<id>

It writes, under --out:

  README.md                 the report header and one row per shape card
  cards/NN-<kind>.<ext>     one stub source file per distinct shape card, with
                            the card as a comment and a TODO for the synthetic
                            code that reproduces it
  tasks.<report-id>.json    a run.py task file with one stub task per card

Identical cards (same kind, language, reason and shape) share one file; the
file lists every place the report saw them. --force writes into a folder
that has files and deletes every file under its cards/ first. Fixtures are public: they hold
synthetic code only. Source lines from --snippets are never copied, and a
report made with --names is refused unless --allow-names is passed (check the
names are fine to publish first). The report id is the first 10 hex digits of
the SHA-256 of the report file unless --id is given.

A card counts as reproduced once its task fails on the synthetic code for the
same reason the report gives.
"""
import argparse
import hashlib
import json
import os
import re
import sys

FORMAT_PREFIX = "synapse.feedback.coverage/"

# Language labels as the report writes them -> (extension, line comment).
LANGS = {
    "Go": (".go", "//"), "JS": (".js", "//"), "JSX": (".jsx", "//"), "TS": (".ts", "//"),
    "TSX": (".tsx", "//"), "Python": (".py", "#"), "Swift": (".swift", "//"),
    "Java": (".java", "//"), "Kotlin": (".kt", "//"), "Ruby": (".rb", "#"), "PHP": (".php", "//"),
    "C": (".c", "//"), "C++": (".cpp", "//"), "C#": (".cs", "//"), "Clojure": (".clj", ";;"),
}

# What a task for each card kind should check, for the person writing it.
KIND_HINTS = {
    "unlinked_call": "a client call that links to no route; the task asks which code serves the call (or which code calls the route) and expects the route handler",
    "wrapper_unresolved": "a call that passes a path to a function and became no client call; the task asks which code serves the path and expects the route handler. Skip it if the function sends no request",
    "route_not_linked": "a route no call links to; the task asks which code calls the route and expects the client call",
    "abstract_no_callers": "an interface or abstract method with no callers; the task asks who calls or implements it",
    "parse_error": "a file that failed to parse; the task asks for a symbol declared after the failing construct",
    "many_implementers": "a spec operation bound to too many implementers (precision); list the wrong ones as unexpected",
    "client_or_mock_implements": "a client or mock bound as implements (precision); list it as unexpected",
    "same_name_types": "a type link made by bare name where several types share it (precision); list the wrong type as unexpected",
    "path_suffix_near_miss": "a path_suffix link with a near match in a third member (precision); list the wrong member as unexpected",
}


def report_id(data):
    return hashlib.sha256(data).hexdigest()[:10]


def collect_cards(rep):
    """Every card in the report, in report order, with the section it came from."""
    out = []
    for m in rep.get("members") or []:
        for c in (m.get("corpus") or {}).get("parse_errors") or []:
            out.append(("corpus", c))
        for c in (m.get("wrapper_calls") or {}).get("wrapper_unresolved_cards") or []:
            out.append(("wrapper_calls", c))
        for c in (m.get("abstract_methods") or {}).get("cards") or []:
            out.append(("abstract_methods", c))
    http = rep.get("http") or {}
    for c in http.get("unlinked_cards") or []:
        out.append(("http.unlinked", c))
    for u in http.get("routes_not_linked") or []:
        for c in u.get("cards") or []:
            out.append(("http.routes_not_linked", c))
    for c in rep.get("precision_hints") or []:
        out.append(("precision_hints", c))
    return out


def group_cards(cards):
    """Merge identical cards; keep first-seen order."""
    groups, index = [], {}
    for section, c in cards:
        key = (c.get("kind", ""), c.get("lang", ""), c.get("reason", ""), c.get("shape", ""))
        if key not in index:
            index[key] = len(groups)
            groups.append({"section": section, "kind": key[0], "lang": key[1], "reason": key[2],
                           "shape": key[3], "seen": []})
        g = groups[index[key]]
        where = c.get("where") or ""
        member = c.get("member") or ""
        g["seen"].append(f"{member} {where}".strip())
    return groups


def slug(s):
    return re.sub(r"[^a-z0-9]+", "-", s.lower()).strip("-") or "card"


def card_file(i, g):
    ext, comment = LANGS.get(g["lang"], (".txt", ""))
    name = f"cards/{i:02d}-{slug(g['kind'])}{ext}"
    pre = (comment + " ") if comment else ""
    lines = [
        f"card {i:02d}: {g['kind']} ({g['section']})",
        f"lang: {g['lang'] or 'unknown'}",
        f"reason: {g['reason'] or '-'}",
        f"shape: {g['shape']}",
        f"seen {len(g['seen'])} time(s) in the report:",
    ]
    lines += [f"  {s}" for s in g["seen"][:10]]
    if len(g["seen"]) > 10:
        lines.append(f"  … and {len(g['seen']) - 10} more")
    lines += [
        "",
        "TODO: replace this file with synthetic code that has the shape above.",
        "Write it from scratch. Never copy code from the reporter's repos.",
        "What the task should check: " + KIND_HINTS.get(g["kind"], "see the card kind in docs/feedback.md"),
    ]
    body = "\n".join((pre + l).rstrip() for l in lines) + "\n"
    return name, body


def readme(rid, rep, groups, files):
    h = rep.get("header") or {}
    out = [
        f"# Fixture from coverage report {rid}",
        "",
        f"Report: Synapse {h.get('version', '?')} ({h.get('commit', '?')}), {h.get('os', '?')}/{h.get('arch', '?')}, "
        f"{h.get('date', '?')}, mode {h.get('mode', '?')}, {h.get('members', '?')} member(s), "
        f"names {'kept' if h.get('names') else 'redacted'}, snippets {'included (not copied here)' if h.get('snippets') else 'off'}.",
        "",
        "Synthetic code only. Each file under `cards/` is a stub for one shape card;",
        "replace it with code that has that shape, then fill in its task in",
        f"`tasks.{rid}.json`. A card is reproduced when its task fails for the reason",
        "the report gives.",
        "",
        "| Card | Kind | Lang | Reason | Seen | Shape |",
        "|---|---|---|---|---|---|",
    ]
    for (i, g), f in zip(enumerate(groups, 1), files):
        shape = g["shape"].replace("|", "\\|")
        out.append(f"| [{i:02d}]({f}) | {g['kind']} | {g['lang'] or '-'} | {g['reason'] or '-'} | {len(g['seen'])} | {shape} |")
    if not groups:
        out.append("| - | no cards in the report | | | | |")
    return "\n".join(out) + "\n"


def tasks(rid, rep, groups, files):
    h = rep.get("header") or {}
    return {
        "repo": f"report-{rid}",
        "repo_commit": "TODO",
        "source_report": {"id": rid, "format": h.get("format"), "version": h.get("version"),
                          "commit": h.get("commit"), "date": h.get("date"), "members": h.get("members")},
        "tasks": [
            {"id": f"{rid}-{i:02d}", "card": f, "kind": g["kind"], "reason": g["reason"], "shape": g["shape"],
             "question": "TODO", "expected": [],
             "approaches": {"grep": [], "synapse": []}}
            for (i, g), f in zip(enumerate(groups, 1), files)
        ],
    }


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n\n")[0])
    ap.add_argument("report", help="synapse-feedback.json from a shared report")
    ap.add_argument("--out", help="output folder (default: fixture-report-<id>)")
    ap.add_argument("--id", help="report id (default: first 10 hex of the file's SHA-256)")
    ap.add_argument("--allow-names", action="store_true",
                    help="accept a report made with --names (only after checking the names are fine to publish)")
    ap.add_argument("--force", action="store_true",
                    help="write into a folder that already has files; deletes every file under its cards/ first")
    a = ap.parse_args(argv)

    with open(a.report, "rb") as f:
        data = f.read()
    try:
        rep = json.loads(data)
    except ValueError as e:
        sys.exit(f"report_to_fixture: {a.report} is not JSON: {e}")
    fmt = (rep.get("header") or {}).get("format", "") if isinstance(rep, dict) else ""
    if not str(fmt).startswith(FORMAT_PREFIX):
        sys.exit(f"report_to_fixture: {a.report} is not a coverage report (format {fmt!r})")
    if rep["header"].get("names") and not a.allow_names:
        sys.exit("report_to_fixture: the report keeps real names (--names). Fixtures are public; "
                 "check the names, then pass --allow-names")

    rid = a.id or report_id(data)
    if not re.fullmatch(r"[A-Za-z0-9._-]+", rid):
        sys.exit(f"report_to_fixture: report id {rid!r} may hold only letters, digits, '.', '_' and '-'")
    out = a.out or f"fixture-report-{rid}"
    if os.path.isdir(out) and os.listdir(out) and not a.force:
        sys.exit(f"report_to_fixture: {out} is not empty; pass --force to write into it")
    cards_dir = os.path.join(out, "cards")
    if a.force and os.path.isdir(cards_dir):
        # Stubs from an earlier run would no longer match README.md and the
        # task file, so start cards/ empty.
        for name in os.listdir(cards_dir):
            p = os.path.join(cards_dir, name)
            if os.path.isfile(p) or os.path.islink(p):
                os.remove(p)
    os.makedirs(cards_dir, exist_ok=True)

    groups = group_cards(collect_cards(rep))
    files = []
    for i, g in enumerate(groups, 1):
        name, body = card_file(i, g)
        with open(os.path.join(out, name), "w", encoding="utf-8") as f:
            f.write(body)
        files.append(name)
    with open(os.path.join(out, "README.md"), "w", encoding="utf-8") as f:
        f.write(readme(rid, rep, groups, files))
    tpath = os.path.join(out, f"tasks.{rid}.json")
    with open(tpath, "w", encoding="utf-8") as f:
        json.dump(tasks(rid, rep, groups, files), f, indent=1, ensure_ascii=False)
        f.write("\n")
    print(f"report {rid}: {len(groups)} shape card(s) from {sum(len(g['seen']) for g in groups)} item(s)")
    print(f"wrote {out}/README.md, {len(files)} card stub(s) under {out}/cards, {tpath}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
