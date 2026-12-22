# Feedback coverage report

`synapse feedback coverage` reads an indexed graph and writes a report of
what Synapse could not link, and why. It is meant to be sent to the Synapse
maintainers so a gap in your code can be rebuilt on a synthetic fixture
without your code. It makes no network call and uploads nothing.

```bash
# one repo
synapse --repo myapp index . && synapse feedback coverage

# repos that work together: an existing workspace
synapse index --workspace synapse.yaml && synapse feedback coverage --workspace synapse.yaml

# sibling folders with no synapse.yaml yet: indexes them as one workspace
# under .synapse/feedback-workspace and writes synapse.suggested.yaml
synapse feedback coverage ~/code/web ~/code/orders-api ~/code/billing
```

Output, in `--out` (default `.`): `synapse-feedback.md`,
`synapse-feedback.json` and, for sibling folders, `synapse.suggested.yaml`.
`--max-items` caps the items listed per section (default 25).

## Redaction

On by default. Read the file before you share it.

- Members, files, symbols and env vars become stable placeholders:
  `member#2/…/File#41.cs`, `Type#3.Method#7`, `ENV#4`, `Var#2`, `host#1`.
  One name gets the same placeholder everywhere in one report.
- Routes keep only their shape: generic segments (`api`, `v1`, `health`)
  stay, parameters become `{param}` and other literals `{seg}`.
- Language names are kept.
- `--names` keeps real names. `--snippets` adds up to 5 source lines around
  each item. The report header says which were used.
- `synapse.suggested.yaml` is for your machine and keeps real names and
  paths. The draft inside the report is redacted.

## Sections

Per member:

| Section | Content |
|---|---|
| Files by language | File nodes in the graph. Markdown and API specs are listed as `Markdown docs`, `OpenAPI`, `GraphQL` and `Protobuf` |
| Not indexed (no parser), not read (not source code), files that failed | From the last `index` run (`index-stats.json` beside the graph). The step that failed, never the source |
| Routes by language | Code routes, and routes in test or mock code |
| Client call sites | Direct calls to an HTTP client, and calls through a wrapper function. Library names are not recorded yet |
| Wrapper call sites | Calls that pass a URL path to a function that may send the request, by what became of them. The parts add up to the total (below) |
| Edges by kind | Out edges per kind |
| Interface and abstract methods | C#, Swift and Clojure only. Methods with no `calls` edge in, and those whose type nothing inherits from |

Across members:

| Section | Content |
|---|---|
| Service map | Member → member links: call sites (HTTP, gRPC, base-URL env reads, client types) with how each matched (`declared_env`, `path_suffix`, `whole_path`, `host`, `env_read`, `client_type`, gRPC), and message sites (MediatR, event bus) counted apart |
| Calls that linked to no route | Count per reason, and one item per call with its shape |
| Routes no call links to | Per member. Labelled "could not link": many are called from outside the set |
| Env vars and hosts | Env vars read for a base URL that no member declares in `http.base_env`, absolute-URL calls, base hosts that name no member |
| Contracts and shared types | OpenAPI, Protobuf and GraphQL operations, bound and bound from another member; type edges between members; external type stubs |
| Precision hints | Links that are probably wrong (below) |
| Suggested synapse.yaml | Several members only |

### Wrapper call sites

Synapse records any call given a path-like string, because the function it
calls may be an HTTP helper. Most such calls can turn out not to be requests,
so the total is not a count of missed calls.

| Part | Meaning |
|---|---|
| became a client call | The helper was followed. The call is in the HTTP client calls section, linked or with an unlinked reason |
| pass on the caller's own path parameter | One helper calling another. The outer call is counted where the path is given |
| declare a route | `app.MapGet("/items", …)` |
| call a name that does not read like a request | `page.goto("/login")`. A helper named `LoadUsers` lands here too |
| `wrapper_unresolved` | The called name reads like a request (get, post, send, fetch), but the call became no client call. It is in no other count. Some may send no request |

Reasons for `wrapper_unresolved`. The called name is not reported, even with
`--names`.

| Reason | Meaning |
|---|---|
| `not_declared` | No function in this member has the called name: a library, or another member |
| `call_unresolved` | A function of that name exists in this member, but the call did not link to it |
| `no_request_found` | The called function was found, but no HTTP request in it |
| `other_argument` | The called function sends a request, but takes its path from another parameter |
| `url_unresolved` | The URL is built from a constant or helper method that could not be read |

C#, JS/TS, Python and Ruby only. C# calls whose URL is only a string
parameter passed on, or only a helper method's result, are left out unless
they became a client call. A graph built before this version reports
`unknown_reindex`: index again.

### Unlinked reasons

The binder records the reason on the calling symbol at index time (prop
`http_unlinked`), following the same steps it took: exact path for a
root-relative call, suffix inference, then the exact path for an absolute
URL. A graph built before this version has none: the report
counts those calls as `unknown_reindex`.

| Reason | Meaning |
|---|---|
| `no_route` | No route in the indexed set serves the path. With one repo, every call to another service lands here |
| `dynamic_path` | Too few specific literal segments to pick a target. Suffix inference needs two; an absolute URL with one links only when one other member serves that exact path. The members with a route that ends with the path are named |
| `tie_members` | Two or more other members serve the path |
| `tie_routes` | One member serves it with routes that tie |
| `own_member` | Only the caller's own member serves the path, and the call is in test code, is made by that route's own handler, ties between routes, or has one specific literal |
| `same_origin_suffix` | A root-relative call whose own member serves a longer path ending with it (`/orders/summary` against `/api/orders/summary`). Same-origin needs the exact path, and inference stops because its own member serves it |
| `own_and_other` | The caller's own member and another one serve it |
| `mock_only` | Only a route in test or mock code serves it |
| `base_prefix` | A route ends with the path, but the part before it is not a prefix the member's routes share |
| `same_origin_tie` | A root-relative call its own member serves with routes that tie |
| `declared_no_route` | The base URL reads a member's `base_env`, but none of its routes match |
| `host_no_route` | The base URL's host names a member, but none of its routes match |
| `several_envs` | The base URL reads the `base_env` of more than one member |
| `any_method_param` | The call's HTTP method is unknown, and the route found takes a parameter where the call has a literal (`/users/active` against `GET /users/{id}`), so it may be another method's route |

### Precision hints

For triage, not verdicts. The report does not otherwise find links Synapse
made wrongly. Each kind lists at most `--max-items`; the count per kind is
always given.

- A spec operation bound as implemented by more than 3 symbols.
- A client, or code in a test or mock path, bound as `implements` to a spec
  operation.
- A type name declared more than once that type references or inherits
  point at, where the link was made by name: from another member, or in a
  language without scoped type resolution (Go, Java and Kotlin resolve by
  scope and are left out).
- A `path_suffix` link where a third member has a route that differs from
  the call's path only in its first segment.

### Suggested synapse.yaml

- `base_env`: an env var the calling code reads (`env_reads` or a settings
  alias) whose calls match routes of exactly one other member, for at least
  half of its calls, and none of another member.
- `gateway_prefix`: calls through a member's `base_env` that match its
  routes only once one leading prefix (one or two segments) is removed, for
  at least two calls, all with the same prefix.

Each guess carries its evidence as a comment. Nothing is applied.

## Agent tool calls

`synapse mcp` counts its own tool calls in `<data-dir>/usage.json`
(`.synapse/usage.json` for one repo, the workspace `--data-dir` for a
workspace). `feedback coverage` adds them up from its data dir and from
`<member>/.synapse/usage.json` of each member, and writes one row per tool:

| Column | Meaning |
|---|---|
| Calls | Tool calls |
| Answered | Answers with items for the name as given |
| Empty | Answers with no items (no callers, no hits, no path steps) |
| Answered a picked match | The name matched several symbols, copies of one declaration, or none and the closest declaration was used; the answer says which |
| Errors | Error results, listed below the table by kind: `error_not_found`, `error_ambiguous`, `error_no_path`, `error_args`, `error_other` |
| After an error | The agent's next Synapse call within 5 minutes: the same tool (and how many of those did not fail), another Synapse tool, or none |

The file holds tool names, outcome counts, answer sizes in buckets
(`<1k` to `>=64k` characters), session count and the first and last day
counted. It holds no query text, names or paths. Synapse sends it nowhere;
it leaves the machine only inside a report you share.

```bash
synapse feedback usage            # print the counts for the repo in .
synapse feedback usage --reset    # delete them
synapse feedback coverage --no-usage   # leave them out; the report says so
synapse mcp --no-usage            # or SYNAPSE_USAGE=off: do not count
```

The server sees only Synapse calls, so "none" after an error means the
agent used another tool, such as Grep, or stopped; the counts cannot tell
which.

## Sharing a report

```bash
synapse feedback share                        # reads ./synapse-feedback.json
synapse feedback share out/                   # or a folder, or the .json path
synapse feedback share --no-open              # print the link only
```

`share` prints the path of `synapse-feedback.json` to attach, the path of
`synapse-feedback.md` to read first, and a one-line summary (version, OS,
languages, member count, client calls linked to no route). It then opens
the new-issue page of keelwright-hq/synapse with the `feedback.yml` form
and the summary filled in. Attach the `.json` to the issue: GitHub's upload
field does not take `.md` files. Or email the report if you would rather
not post it. Synapse uploads
nothing; nothing is sent until you submit the form. The issue is public,
so `share` warns when the report was made with `--names` or `--snippets`.

What happens to a shared report: `bench/harness/report_to_fixture.py`
turns its `.json` into a fixture skeleton, one stub file per shape card
and a `tasks.<report-id>.json` stub. A maintainer writes synthetic code
with each card's shape; no code from your repos goes into the fixture. A
card counts as reproduced when its task fails for the reason the report
gives.

## Not covered yet

- Library and framework names.
- Receivers left unresolved, by syntax (lambda parameter, `var` from an
  awaited call, field of interface type).
- Interface methods outside C#, Swift and Clojure.
