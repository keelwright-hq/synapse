"""Exact-set scoring of tasks.dispatch.json: python3 score_reach.py TASKS RAW_DIR...
Reads the ANSWER part of each saved run. Prints names, no answer text."""
import json, os, re, sys
spec = json.load(open(sys.argv[1])); helpers = set(spec["ignored_helpers"]); rows = []
for t in spec["tasks"]:
    key = {e[0] for e in t["expected"]}
    for d in sys.argv[2:]:
        for f in sorted(os.listdir(d)):
            if not f.startswith(t["id"] + "."): continue
            r = None; tools = {}
            for l in open(os.path.join(d, f)):
                try: e = json.loads(l)
                except ValueError: continue
                if e.get("type") == "result": r = e
                if e.get("type") == "assistant":
                    for b in e["message"].get("content") or []:
                        if isinstance(b, dict) and b.get("type") == "tool_use": tools[b["name"]] = tools.get(b["name"], 0) + 1
            if not r: print(t["id"], f, "NO RESULT"); rows.append(dict(id=t["id"], exact=False, hit=0, key=len(key), extra=[], cost=0)); continue
            text = r.get("result") or ""; marked = "ANSWER:" in text
            got = {(re.sub(r"^(src/)?(dispatch/)?", "", p) + ":" + n) for p, n in re.findall(r"([\w/]+/\w+\.py)`?\s*(?:::|[:#.])\s*`?(\w+)", text.rsplit("ANSWER:", 1)[-1])}
            got = got - helpers
            u = r.get("modelUsage") or {}; tok = sum(v.get(k, 0) for v in u.values() for k in ("inputTokens", "outputTokens", "cacheReadInputTokens", "cacheCreationInputTokens"))
            row = dict(id=t["id"], file=os.path.join(os.path.basename(d.rstrip("/")), f), exact=got == key, hit=len(got & key), key=len(key), missing=sorted(key - got), extra=sorted(got - key), cost=r.get("total_cost_usd", 0), turns=r.get("num_turns"), secs=round(r.get("duration_ms", 0) / 1000), tokens=tok, tools=tools, status=r.get("subtype"), marked=marked)
            rows.append(row); print(json.dumps(row))
n = len(rows); h = sum(r["hit"] for r in rows); k = sum(r["key"] for r in rows); x = sum(len(r["extra"]) for r in rows)
print(f"runs {n}, exact {sum(r['exact'] for r in rows)}, recall {h}/{k}, extra {x}, cost ${sum(r['cost'] for r in rows):.2f}")
