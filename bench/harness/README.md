# Benchmark harness

This is the harness behind the Synapse benchmark write-ups: grep and file reads,
Graphify and Synapse answering the same scripted code questions, scored against
hand-written answer keys. It is published so you can rerun the protocol on
your own repos, or on the small synthetic fixture here.

| File | What it is |
|---|---|
| `run.py` | The runner. Python 3 standard library only. |
| `tasks.example.json` | 9 synthetic tasks against the fixture, each with an answer key |
| `fixture/` | A tiny Python shop: products, a cart, discount rules, tax, receipts, a test and a doc |
| `make_fixture.sh` | Copies `fixture/` to a new folder and replays a fixed git history, so co-change questions work |
| `synapse.example.yaml` | Example workspace file for the cross-service round, with placeholder names |
| `fixture-mesh/` | A small service mesh: a C# ASP.NET Core `orders-api`, and `web` and `mobile` TypeScript clients with MSW and Express mocks |
| `make_mesh_fixture.sh` | Copies `fixture-mesh/` to a new folder and commits it once |
| `tasks.mesh.json` | 11 tasks against the mesh: C# type and interface questions, and which code serves or calls an HTTP route |
| `tasks.mesh-endpoint.json` | 3 more mesh tasks that ask HTTP questions with `query services --endpoint`: two repeat `http-route-by-path` and `http-consumers`, and one asks for both the handler and the client of `GET /api/orders/{id}` (added after `tasks.mesh.json`, kept separate so its totals stay comparable across runs) |
| `fixture-mesh-retest/` | A second mesh from the v0.6.0 retest: a Padrino-style Ruby `suggest-svc`, a Python `service-b` with f-string clients, a generic helper and `mock_server.py`, C# `identity` and `edge` members (an interface shared across members, and one from a NuGet package), and a C# `people` service that `edge` reaches only through that package's client |
| `make_mesh_retest_fixture.sh` | Copies `fixture-mesh-retest/` to a new folder and commits it once |
| `tasks.mesh-retest.json` | 8 tasks against the retest mesh: which code serves or calls a Ruby route, which members and functions call it, C# types used across members or from a package, and which files call a service through a generated client. Two tasks list wrong callers as `unexpected` |
| `fixture-iam/`, `make_iam_fixture.sh`, `tasks.iam.json` | A C#-first workspace from two v0.6.2 agent runs, rebuilt from scratch: overloaded and generic HTTP helpers, type seeds, `using` aliases, URL prefixes from constants in other files, URLs returned by helper methods, JS and Python paths with no leading `/`, a client library in the repo of its service, two Python classes with one name, and HTTP helpers that take the verb as an argument. 17 tasks; each names the Jira issue that should complete it (`fixed_by`) |
| `agent_run.py` | Real-agent check: Claude Code answers the mesh and eShop tasks with and without the Synapse MCP server; scores correct answers, wrong items and Synapse-sufficient runs. Python 3 standard library only |
| `make_eshop_fixture.sh`, `tasks.eshop.json` | dotnet/eShop cloned at f75cb1d with one workspace member per project, and 15 tasks where plain search is easy to get wrong or the answer is long |
| `make_bitwarden_fixture.sh`, `tasks.bitwarden.json` | bitwarden/server fetched at 416c90a with one workspace member per project, and 10 tasks on a 9,160-file C# repo where plain search is easy to get wrong. Not in the default task list |
| `make_dispatch_fixture.sh`, `tasks.dispatch.json`, `score_reach.py` | Netflix/dispatch fetched at dd2837e, 12 questions on which route handlers can reach a function, and the scorer that asks for exactly the right set. Not in the default task list |
| `test_agent_run.py` | Tests for `agent_run.py` (no Claude Code or network needed): `python3 -m unittest test_agent_run.py` |
| `report_to_fixture.py` | Turns a shared `synapse feedback coverage` report (`synapse-feedback.json`) into a fixture skeleton: one stub file per shape card, a README and a `tasks.<report-id>.json` stub. Python 3 standard library only; see [docs/feedback.md](../../docs/feedback.md) |
| `test_report_to_fixture.py` | Tests for `report_to_fixture.py`: `python3 -m unittest test_report_to_fixture.py` |
| `results/` | Recorded runs, named by fixture and Synapse commit |

## Run it on the fixture

Prerequisites: `git`, `bash`, Python 3, Graphify (`uv tool install graphifyy`, the
write-ups used 0.9.45) and a `synapse` binary on `PATH`.

```bash
cd bench/harness
./make_fixture.sh /tmp/bench/shop

(cd /tmp/bench/shop && graphify . --code-only)
synapse --repo shop --data-dir /tmp/bench/syn index /tmp/bench/shop

python3 run.py --repo /tmp/bench/shop --repo-name shop \
  --graph /tmp/bench/shop/graphify-out/graph.json \
  --synapse "$(command -v synapse)" --data-dir /tmp/bench/syn \
  --tasks tasks.example.json --out /tmp/bench/results.json --raw-dir /tmp/bench/raw
```

`make_fixture.sh` uses a fixed author and fixed dates, so the fixture's HEAD is
`fbb0c2f` on every machine. The fixture's `.gitignore` covers `graphify-out/`,
so Synapse does not index Graphify's output.

`run.py` prints a table of estimated tokens and items found per task and
approach, and writes the details to `--out`. `--raw-dir` keeps each approach's
full output, which can contain source code; `results.json` never does.

To check that a rerun is identical, run it twice and compare:

```bash
python3 run.py ... --out /tmp/bench/results-2.json
diff /tmp/bench/results.json /tmp/bench/results-2.json && echo identical
```

## Run it on your own repos

Write a `tasks.json` in the same shape as `tasks.example.json`, index the repo
with both tools, and pass the repo and task file to `run.py`.

- **Working directory:** each command runs with the target repo as its working directory.
- **Placeholders:** `{graph}` is the Graphify `graph.json`, `{syn}` is the Synapse
  binary with its `--repo` (or `--workspace`) and `--data-dir` flags, and `{root}` is the repo path.
- **Answer keys:** `expected` is a list of items. Each item is a list of aliases,
  and the item counts as found when any alias appears in the approach's output.
- **Commit:** set `repo_commit` to the commit you wrote the keys against (at least
  7 characters). `run.py` stops if `--repo` is at another commit or has changes.

For the cross-service round, list the repos in a workspace file (start from
`synapse.example.yaml`), index it, and pass `--workspace`:

```bash
synapse index --workspace synapse.yaml --data-dir /tmp/bench/ws
python3 run.py --repo /path/to/one-member --workspace synapse.yaml \
  --graph /path/to/merged-graph.json --synapse "$(command -v synapse)" \
  --data-dir /tmp/bench/ws --tasks tasks-multi.json --out results-multi.json
```

With `--workspace`, `{syn}` runs Synapse over the whole workspace instead of one
repo. The `http` block tells Synapse which env vars reach each member; see
[docs/http-linking.md](../../docs/http-linking.md). The mesh fixture below ships
cross-service tasks.

## Run it on the mesh fixture (C# and multi-service)

The mesh has no Graphify round; `--approaches grep,synapse` skips it, and
`--graph` is then not needed.

```bash
cd bench/harness
./make_mesh_fixture.sh /tmp/bench/mesh        # HEAD is fe904c8 on every machine
(cd /tmp/bench/mesh && synapse index --workspace synapse.yaml --data-dir /tmp/bench/ws)

python3 run.py --repo /tmp/bench/mesh --workspace /tmp/bench/mesh/synapse.yaml \
  --synapse "$(command -v synapse)" --data-dir /tmp/bench/ws \
  --tasks tasks.mesh.json --approaches grep,synapse --out /tmp/bench/mesh.json
```

For the endpoint tasks, run the same command with
`--tasks tasks.mesh-endpoint.json`.

The questions follow the shapes an outside tester reported on a C# and
TypeScript workspace: who uses an interface (implementations, DI
registration, constructor injection, Moq mocks), which classes extend a base
class, a class name shared with its constructor and file, and which code
serves or calls a route when client repos also hold mock servers.

- The three members live in one git repo, so a single commit pins the keys.
  Real meshes are separate repos.
- `orders-api` declares `base_env: [ORDERS_API_URL]`; `web` reads it, and
  `mobile` calls an absolute URL with no declared env var.
- Mocks are not penalized: a task is complete when the real code is named,
  even if a mock is named too. A wrong provider shows up as a missing item.
- Where Synapse answers "ambiguous symbol", the next command uses the URI it
  suggested, as the protocol says. After a fix that resolves the name, that
  retry still runs and is still counted.

## Run it on the retest mesh (Ruby routes, Python clients, C# across members)

```bash
cd bench/harness
./make_mesh_retest_fixture.sh /tmp/bench/retest    # HEAD is 2aac307 on every machine
(cd /tmp/bench/retest && synapse index --workspace synapse.yaml --data-dir /tmp/bench/rws)

python3 run.py --repo /tmp/bench/retest --workspace /tmp/bench/retest/synapse.yaml \
  --synapse "$(command -v synapse)" --data-dir /tmp/bench/rws \
  --tasks tasks.mesh-retest.json --approaches grep,synapse --out /tmp/bench/retest.json
```

The questions follow the shapes a tester reported on v0.6.0, rebuilt from
scratch: no code comes from their repos.

- No member declares `base_env`, so `service-b`'s calls can only be linked by
  path inference.
- `suggest-svc` declares `/v1/widgets/suggest`; `config/apps.rb` mounts the app
  at `/api`. The Ruby DSL is a guess at the tester's (Padrino `get :name, map:`).
- `service_b/mock_server.py` serves the same route and is not in a test folder.
  As in the first mesh, naming the mock is not penalized.
- `fetch_entity` (`/api/v1/{entity_type}/{entity_id}`) and `get_widget_content`
  (`/api/v1/widgets/{widget_id}`) do not call the suggest route. They are
  listed as `unexpected` in the two caller tasks.
- `IPeopleClient` is declared in no member: it stands for a NuGet package type.
- `people` serves the routes that `IPeopleClient` calls. Its `http.clients` in
  `synapse.yaml` names the client, since no URL is in `edge`'s code. Before
  `2aac307` the fixture had no `people` member (HEAD `f687e5a`); results
  recorded at `f687e5a` have 7 tasks.

## Run it on fixture-iam (C# overloads, type seeds, client URL shapes)

```bash
cd bench/harness
./make_iam_fixture.sh /tmp/bench/iam    # HEAD is b3c7e65 on every machine
(cd /tmp/bench/iam && synapse index --workspace synapse.yaml --data-dir /tmp/bench/iws)

python3 run.py --repo /tmp/bench/iam --workspace /tmp/bench/iam/synapse.yaml \
  --synapse "$(command -v synapse)" --data-dir /tmp/bench/iws \
  --tasks tasks.iam.json --approaches grep,synapse --out /tmp/bench/iam.json
```

- No member declares `base_env`, so client calls link only by path suffix.
- The JS UI is its own member (`admin-ui`): a call that its own member also
  serves is not inferred.
- `fixed_by` on each task names the issue whose fix should complete it;
  `run.py` ignores it. Tasks marked with more than one issue need all of them.
- Where Synapse answers "ambiguous symbol" for an overloaded helper, the next
  commands pass each URI it listed, as in the mesh protocol.
- Seven tasks list wrong items as `unexpected`: the item-by-id and count
  calls for the list route, a page-relative HTML template load, the
  one-shipment calls for the shipments list, the test that uses a fake
  class with the real one's name, and calls with another HTTP verb than the
  route's (three tasks).
- Before 3c4337c the fixture had no `orders` and `billing` members; results
  recorded at 1933eaf have 10 tasks. Before 4c37aa6 it had no shipments
  controller, client or path helper; results recorded at 3c4337c have 12. Before
  bfbb58c `reports` had no `ReportStore` classes; results recorded at 4c37aa6
  have 13. Before b3c7e65 the gateway had no `VerbHttp` and `SessionGateway`,
  and the catalog no session and invite routes; results recorded at bfbb58c
  have 14.
- Baseline at 4d280c5 (main before batch 1, fixture 1933eaf): grep 10/10, Synapse 0/10,
  `results/iam-baseline-4d280c5.json`.

## Real-agent check: Claude Code with and without Synapse MCP

`run.py` replays scripted commands and estimates tokens; no agent chooses
anything. `agent_run.py` asks a live agent. For each task in
`tasks.mesh.json`, `tasks.mesh-endpoint.json`, `tasks.mesh-retest.json` and
`tasks.eshop.json` it builds and indexes the fixture, then runs `claude -p` in the fixture's root
twice per run, with the same prompt and the same `--model`:

| Mode | Tools the agent has |
|---|---|
| `off` | Read, Grep, Glob. No MCP server (`--strict-mcp-config`) |
| `on` | Read, Grep, Glob and the Synapse MCP server (`synapse mcp --workspace`) |

Bash is not given in either mode, so the `off` agent cannot call the
`synapse` CLI. Both modes use `--permission-mode dontAsk`,
`--setting-sources project` (the fixture has no project settings, so your
user settings, hooks and MCP servers are not loaded) and
`--no-session-persistence`.

Prerequisites: a signed-in Claude Code (`claude`), a `synapse` binary, git,
bash and Python 3. No API key is read. Every run spends your Claude usage:
74 runs per pass (37 tasks, two modes). The eShop fixture is a `git clone` of
github.com/dotnet/eShop, so the first step needs network access.

```bash
cd bench/harness
python3 agent_run.py --model sonnet --dry-run          # print every command; build and run nothing
python3 agent_run.py --model sonnet --runs 3 --raw-dir /tmp/agent-raw
```

It writes `results/agent-<synapse commit>-<date>.json` and prints a table:
median total tokens per task and mode, items found, and Synapse MCP calls,
then per mode the quality lines below.

What counts, in order:

1. **Correct runs:** every expected item and no `unexpected` item in the
   `ANSWER:` block. Beside it: recall (items found over items expected) and
   how many keyed runs (tasks with `unexpected` items) named a wrong item.
   Per task kind (`ambiguous-name`, `cross-service-http`, `cross-service-grpc`,
   `dispatch`, `mocks`, `breadth`, `chain`; older tasks by task file).
2. **Synapse-sufficient rate (`on` only):** runs that call Synapse and then no
   Read or Grep, over all `on` runs; a run that never calls Synapse counts
   against it. Also printed: how many of those runs are correct, and how many
   Read or Grep calls came after the first Synapse call. An extra file read
   after Synapse means its answer was thin, noisy or wrong, not only that the
   run cost more.
3. **Tokens, as a guardrail:** `on` should cost no more than `off`.
`--only` picks task ids, `--synapse` picks the binary (build the branch with
`make build` and pass `--synapse ../../synapse`), `--max-budget-usd` caps each
run, and `--work-dir` (default `/tmp/synapse-agent-bench`, which must not
exist yet) holds the fixtures and graph data.

What it records per run, from the `result` event of
`--output-format stream-json`:

- **Tokens:** `modelUsage` summed over models: input, output, cache write and
  cache read, and their total. The main-loop `usage` is kept as a cross-check.
  If Claude Code reports no token usage, the script stops.
- **Cost:** `total_cost_usd`, Claude Code's client-side estimate at list
  prices. On a subscription it is not what you pay.
- **Turns, tool calls by name, Synapse MCP calls**, and whether the `on` run's
  MCP server connected (a run where it did not is marked failed).
- **Tool order:** whether the run called Read or Grep after its first Synapse
  call (`synapse_sufficient`, `file_calls_after_synapse`). Tool names only;
  no inputs.
- **Items found:** the prompt asks the agent to end with an `ANSWER:` block,
  one item per line: file paths, functions, methods or classes, and services
  (workspace members). Expected and `unexpected` items are matched in that block
  with `run.py`'s alias matching, so "fetch_entity does not call it" in the
  explanation does not count as a wrong item. When the block is missing, the
  whole reply is scored and `answer_block` is false.

`--raw-dir` keeps each run's full stream-json output, which quotes fixture
code; the results file never holds answers or code.

Limits of this check:

- **LLM runs vary.** Token counts and answers change between runs with the
  same model. Use `--runs 3` or more and read the medians, not one run.
- **Cache reads dominate the total.** Claude Code's system prompt and tool
  definitions are read from cache on every turn, and the `on` mode adds the
  Synapse tool definitions (about 7.6 KB of JSON for 13 tools). The total
  counts all of it, because the agent pays for all of it; compare input and
  output on their own too.
- **Small synthetic meshes.** 22 tasks on two fixtures, written by the same
  person as the answer keys and the Synapse fixes; grep answers most of them.
  The 15 eShop tasks are on a real repo, but the questions and keys were still
  written by us, after reading the code, and one repo is one C# codebase.
- **Precision is only as good as the `unexpected` keys.** A wrong item that is
  not in the key is not caught. Extra items that are neither expected nor
  unexpected are not penalized.
- **Name matching.** An item counts when any alias appears in the answer
  block; a path written another way (an absolute path, another separator) is
  missed.
- **Settings.** `--setting-sources project` keeps your user settings out, but
  auto-memory and managed settings may still apply, the same in both modes.

### eShop tasks

`tasks.eshop.json` asks about github.com/dotnet/eShop at f75cb1d.
`make_eshop_fixture.sh` clones it, checks out that commit and writes a
`synapse.yaml` with one member per folder under `src/` (named after the Aspire
resource where AppHost declares one, e.g. `catalog-api`) plus `tests`. The
file is listed in `.git/info/exclude`, so the checkout stays clean for the
commit check.

| Kind | Tasks | What makes it hard for plain search |
|---|---|---|
| `ambiguous-name` | 2 | `Order` is both a read-model record and the domain aggregate in Ordering.API; `ICatalogService` is declared twice |
| `cross-service-http` | 3 | Relative URLs in typed clients (`/api/Orders/` vs `api/orders`), `items/by?ids=` vs `items/by/{name}`, a same-named Razor page in HybridApp |
| `cross-service-grpc` | 1 | Three `BasketService` classes, and `DeleteBasketAsync` is also called by an event handler |
| `dispatch` | 3 | MediatR `IdentifiedCommand` wrapping, integration events copied into each service |
| `mocks` | 1 | A test double registered in place of the production service |
| `breadth` | 3 | 3 to 12 items: every service that handles Ordering.API's events, who publishes the events it consumes, every user of `IBuyerRepository` (not `IOrderRepository`) |
| `chain` | 2 | Paths across services: the two ways checkout deletes a basket (gRPC and an integration event), and what leads to `Order.SetPaidStatus` back to PaymentProcessor |

Every eShop task has `unexpected` items. The same tasks run with `run.py`:

```bash
./make_eshop_fixture.sh /tmp/eshop
(cd /tmp/eshop && synapse index --workspace synapse.yaml --data-dir /tmp/eshop-data)
python3 run.py --repo /tmp/eshop --workspace /tmp/eshop/synapse.yaml --synapse synapse \
  --data-dir /tmp/eshop-data --tasks tasks.eshop.json --approaches grep,synapse
```

In `run.py` the grep commands print every match, so grep often shows an
`unexpected` name; that replay checks the keys' spelling, not precision.

### Bitwarden tasks

`tasks.bitwarden.json` asks about github.com/bitwarden/server at 416c90a
(2026-12-18). It is a small pinned bench for regressions and public numbers,
not a growing suite. `make_bitwarden_fixture.sh` fetches that one commit
(depth 1, so co-change is not available) and writes a `synapse.yaml` with one
member per project folder under `src/` and `bitwarden_license/src/` (folder
name in lower case, dots as dashes, e.g. `infrastructure-dapper`), plus
`test`, `license-test` and `util`. `src/Sql` is left out: `.sql` files are not
indexed. Bitwarden's code is AGPL-3.0 and Bitwarden License; it is fetched for
a local run and never copied into this repository.

It is not in `agent_run.py`'s default list, so pass it by name. Indexing takes
about 4 minutes (4m14s on a 4-core container at 5a74ec1).

```bash
python3 agent_run.py --model sonnet --runs 3 --tasks tasks.bitwarden.json --raw-dir /tmp/agent-raw-bw
```

| Kind | Tasks | What makes it hard for plain search |
|---|---|---|
| `cross-service-http` | 3 | Two `/send` endpoints (Notifications `POST /send`, Api `POST /push/send`) and a product feature named Send; the engines call an inherited `SendAsync` with a relative path and a `BaseAddress` set in a base class; Identity calls SSO through the named client `InternalSso` |
| `dispatch` | 1 | Which `IPushEngine` implementations run is chosen by config in `AddPush` |
| `queue` | 1 | Two classes named `AzureQueueHostedService` (Notifications and EventsProcessor); the queue name is a string |
| `chain` | 1 | Event logging through an Azure queue: the queue name comes from config, and three classes are named `EventRepository` |
| `ambiguous-name` | 2 | 33 declarations of `GetManyByUserIdAsync` with Dapper and Entity Framework twins; two interfaces named `IRevokeOrganizationUserCommand` (v1, v2), one used through a `using` alias |
| `sql-by-name` | 1 | The stored procedure name is built at runtime (`$"[{Schema}].[{Table}_ReadById]"`), so no `.cs` file contains it |
| `extension-method` | 1 | `PushSyncSendUpdateAsync` is an extension method on `IPushNotificationService` |

What Synapse answered from the CLI at 5a74ec1, before any agent run
(`run.py` replay plus manual `query` calls on the indexed fixture,
2026-12-20). "Full" means one or two Synapse queries return every expected
item and no unexpected one.

The scripted replay on v0.6.7 (37139c2, 2026-12-29): Synapse 5/10 complete (21 of 25
items, 6 wrong items, 8,624 tokens, 10,167 with the grep fallback), grep 4/10 (24 of 25,
11 wrong, 9,011 tokens): `results/bitwarden-v0.6.7-37139c2.json`. On v0.6.6 (efacc71,
2026-12-26) Synapse had 5/10 (21 of 25 items, 4 wrong, 8,469 tokens, 10,012 with the
fallback). The two extra wrong items are both in `bw-event-queue-chain`: the output now
names the Dapper and Entity Framework `EventRepository` classes, and the right answer is
the table storage one. On v0.6.5 (d5e15aa, 2026-12-23) Synapse had 3/10 (16 of 25 items,
8,067 tokens, 15,466 with the fallback). The C# rules added in v0.6.6 and v0.6.7 were
tuned on this repo. The table below is the older
per-task state at 5a74ec1; since then `bw-org-repo-getmanybyuserid`,
`bw-revoke-v2-users` and `bw-send-update-push` are answered in full.

| Task | Synapse | What is missing |
|---|---|---|
| `bw-identity-sso-prevalidate` | Full | |
| `bw-push-relay-endpoint` | Full from the route | No edge from `RelayPushEngine` to `POST /push/send`: the inherited `SendAsync(HttpMethod.Post, "push/send", …)` call is not linked |
| `bw-push-selfhosted-endpoint` | Endpoint only | Same gap: `NotificationsApiPushEngine.PushAsync` has no edge to `BaseIdentityClientService.SendAsync` or to `POST /send` |
| `bw-push-engines-cloud` | All 5 implementations | Which ones are registered depends on `AddPush`'s config branches, which Synapse does not model; `affected IPushEngine.PushAsync` returns 0 (the caller is a lambda over `IEnumerable<IPushEngine>`) |
| `bw-event-queue-chain` | 3 of 4 items | No queue edges, so the hop from `AzureQueueEventWriteService` to EventsProcessor is missing; its `CreateManyAsync` is inherited from `AzureQueueService<T>` and is not listed as an implementation |
| `bw-revoke-v2-users` | 2 of 3 | Misses Scim's `UsersController`, which names the type through `using IRevokeOrganizationUserCommandV2 = …` |
| `bw-org-repo-getmanybyuserid` | Callers only (2 of 4) | `affected` on the interface method does not list the Dapper and EF implementations in other members |
| `bw-notifications-queue-reader` | None | No queue edges |
| `bw-org-readbyid-proc` | None | `.sql` files are not indexed, and the built procedure name is not resolved |
| `bw-send-update-push` | None | `affected PushSyncSendUpdateAsync` returns 0: calls to C# extension methods are not linked |

### Dispatch tasks

12 questions of one kind on [Netflix/dispatch](https://github.com/Netflix/dispatch)
(Python, FastAPI, Apache-2.0, commit dd2837e, 880 files indexed): which route
handlers can end up running a given function, over any number of calls. The keys
hold 230 handlers. They were built twice without Synapse, with jedi and with a
script that follows imports, and both agree. Plugins and FastAPI dependencies are
out of scope.

It is not in `agent_run.py`'s default list, so pass it by name. `agent_run.py`
asks for every expected item; `score_reach.py` also counts extra handlers, and is
the score quoted below. Give each mode its own raw folder:

```bash
for m in off on; do
  python3 agent_run.py --model claude-sonnet-5-5 --runs 1 --modes $m --tasks tasks.dispatch.json \
    --work-dir /tmp/dispatch-$m --raw-dir /tmp/dispatch-raw/$m --out /tmp/dispatch-$m.json
done
python3 score_reach.py tasks.dispatch.json /tmp/dispatch-raw/off
python3 score_reach.py tasks.dispatch.json /tmp/dispatch-raw/on
```

Result on 2026-12-28, one run per question and mode, Synapse 6c4cfbc (PR #147),
Claude Code 2.1.352. The pass rule was set before the run.

| Mode | Exact | Handlers found | Extra | Cost | Tokens |
|---|---|---|---|---|---|
| `off` (plain search) | 10/12 | 226/230 | 0 | $4.77 | 7,493,367 |
| `on` (Synapse) | 10/12 | 228/230 | 1 | $0.74 | 541,875 |

- Before PR #147, Synapse queried without an agent answered 1 of the 12 exactly
  (144 of 230): functions handed to `background_tasks.add_task` were not linked.
  That gap was found on these questions, so they are not an independent test of
  the fix.
- The repo suits Synapse: it calls functions through imported modules. Calls on
  typed Python objects are mostly not linked, so a repo built from service classes
  would do worse.
- Most tokens are cache reads. The transcripts are not published.

## Protocol

- **Hand-written answer keys.** Every task has a key written by hand from the
  source and git history at a fixed commit.
- **Complete means every item.** An answer is complete only when every expected
  item is found. Extra items in the output are not penalized, unless the task
  lists them as `unexpected`: a wrong answer (a caller that does not call the
  route) makes the answer incomplete, is counted under `wrong`, and is marked
  `!` in the table. Unexpected items match by name, like expected ones.
- **Scripted command sequences.** Each approach runs a fixed list of commands,
  the ones an agent would run. No live agent chooses them.
- **Failed attempts are kept.** When a lookup fails or comes back ambiguous, the
  next command uses what the tool suggested, and the failed call is still paid for.
- **Token estimate.** Tokens = characters / 4, over each command's template and its
  full stdout and stderr. The template is counted as written in the task file,
  with `{syn}`, `{graph}` and `{root}` left as placeholders, not the expanded
  command that ran. That keeps counts the same across machines, and makes them
  a little smaller than the command an agent would actually send. No tokenizer
  is used and no LLM is called.
- **Reruns are byte-identical.** With the same repo commit and tool versions,
  `results.json` is the same on every run. `run.py` checks that `--repo` is a
  clean git checkout whose HEAD matches the task file's `repo_commit`, and stops
  if it is not.
- **Fallback cost.** When a graph tool's answer is incomplete, "tokens to answer"
  adds the grep approach's cost, because an agent would still have to finish
  the job with grep.

## Limits

- **One author.** The same person wrote the questions, the answer keys and the
  Synapse fixes. An independent task set would be a better test.
- **grep is a best case.** The grep commands were written knowing the answers:
  the right file, the right line range, the right `git log` pipeline.
- **The published numbers cannot be reproduced from this folder.** The original
  runs used one private Swift app and nine private repos. Their task files hold
  real names, so they are not published. This folder reproduces the protocol, not
  those results.
- **No held-out run yet.** The Synapse fixes were written after seeing the
  questions. A run on questions written after the fixes is still to do.
- **grep's callers cost in the Swift run is inflated.** That run's grep callers
  command used `grep -C 30`, which prints 30 lines around every match, so grep's
  token count on that question is higher than a tighter command would need.
  The fixture's callers task uses `-B 5`.
- **Matching is by name.** An item counts as found if any alias appears anywhere
  in the output, including the command text. A tool that mentions a file for an
  unrelated reason still gets credit, and a command that spells out an expected
  name credits itself. Keep expected names out of commands where you can.
- **`--workspace` changes `{syn}` only.** Every command, in every approach, still
  runs with `--repo` as its working directory. A cross-service grep command sees
  only that one member unless the task writes paths to the other members. No
  cross-service tasks ship here yet.
- **Small fixture.** The synthetic tasks show how the harness works. Results on
  a 12-file repo say little about results on a real one.
