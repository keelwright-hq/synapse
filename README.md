[![Synapse: how it finds code](https://img.youtube.com/vi/IyLAM20jICw/maxresdefault.jpg)](https://youtu.be/IyLAM20jICw)

# Synapse

Synapse is a local code graph that gives AI agents the right code in fewer tokens. On 8 questions about a private Swift app, v0.6.7 answered all 8 using an estimated 3,530 tokens, where grep and git answered all 8 using 13,125. On 60 questions across 9 other repos, a build from before v0.5.0 answered 53 completely using 21,848, where grep and git answered all 60 using 221,856; that test has not been rerun since. Public beta (v0.6.7), Apache-2.0.

- Video: https://youtu.be/IyLAM20jICw
- Website, full benchmarks and their limits: https://www.keelwright.ca/synapse

Synapse indexes your repositories with tree-sitter, stores a code graph in an embedded database on your machine, and serves ranked context to your IDE or agent over the [Model Context Protocol](https://modelcontextprotocol.io/) (MCP), as a single self-contained binary.

## Three reasons to try it

1. **It spends far fewer tokens on questions about how code connects.** On a private Swift app (8 questions), finding the callers of a function across files cost grep 5,713 estimated tokens and Synapse 239. A type's dependencies cost 4,751 and 288. With a live agent (Claude Code, claude-sonnet-5-5), 12 questions on which routes can reach a function in [Netflix/dispatch](https://github.com/Netflix/dispatch) cost $0.74 with Synapse and $4.77 with plain search; each got 10 of 12 exactly right. That is one Python repo and one run each, with limits listed below.
2. **It follows links that grep cannot follow cheaply.** It records calls, imports, type edges, git co-changes and doc links, and links HTTP routes to client calls across repos. On 8 cross-service questions, a build from before v0.5.0 answered 8 of 8 with base-URL env vars declared and 3 of 8 with nothing declared. In a random sample of 30 links, all 30 were correct.
3. **It runs where your code is.** One binary for macOS and Linux, a graph stored in your repo's `.synapse` folder, no server to host.

## Where grep still wins, and how to read these numbers

- grep was cheaper on plain text patterns (docs that mention a name: 17 tokens against 43; files that mention a type: 285 against 1,297) and on a well-built git log (138 against 549).
- On a large C# repo Synapse answers one more question than grep, but uses more tokens and finds fewer items. On 10 questions about [bitwarden/server](https://github.com/bitwarden/server) (commit 416c90a, 9,160 files), chosen because plain search gets them wrong easily, v0.6.7 fully answered 5 and grep 4. Synapse found 21 of the 25 expected items and grep 24; Synapse named 6 wrong items and grep 11. Counting a grep fallback for incomplete answers, Synapse used 10,167 tokens and grep 9,011. v0.6.6 also answered 5, with 4 wrong items and 10,012 tokens. The C# rules added in v0.6.6 and v0.6.7 were tuned on this repo, so expect a smaller gain on other code. You can rerun this one: see [bench/harness](bench/harness/README.md#bitwarden-tasks).
- The live-agent test is a tie on quality, not a win: Synapse found 228 of 230 route handlers and named 1 extra item, plain search found 226 and named none. It ran on 2026-12-28 on commit 6c4cfbc, before its changes were released in v0.6.7, and has not been rerun on the release. Before that commit Synapse, queried without an agent, answered 1 of the 12 exactly, because functions handed to background tasks were not linked; the gap was found on these same questions. The repo calls functions through imported modules, which suits Synapse. A Python repo built from service classes would do worse. In TypeScript, Synapse cannot answer this kind of question yet: on n8n and immich it linked about 2% of the method calls made on another object. You can rerun the test: see [bench/harness](bench/harness/README.md#dispatch-tasks).
- In the cross-service test grep used 557 tokens against Synapse's 1,570, because its commands already knew the env var names.
- The author wrote the questions, the answer keys and the fixes, and wrote the fixes after seeing the results. An independent task set would be a better test.
- The Swift app and the 9 repos are private, so you cannot reproduce those runs. The harness in `bench/harness` ships with small synthetic fixtures and scripts that fetch two public C# repos and one Python repo.
- Except in the live-agent test, tokens are estimated as characters divided by 4 and no live agent ran.
- Type edges exist for Swift, JavaScript, TypeScript, Python, C#, Go, Java and Kotlin. Go, Java, Kotlin, Ruby, PHP, C, C++ and Clojure are not benchmarked.
- The Swift and Bitwarden numbers were measured on v0.6.7 (37139c2) on 2026-12-29 with `bench/harness/run.py`. The 60-question and cross-service numbers were measured on 2026-11-03, on d94e09f and 99e6f00, before the v0.5.0 tag.

It also indexes **OpenAPI 3.x**, **GraphQL SDL**, and **Protobuf / gRPC** specs into the
graph and links handlers/clients across repos with `implements` / `consumes` edges.
Without spec files, it links HTTP routes to client calls found in code: Express, Hono,
FastAPI, Flask, Next.js, ASP.NET Core, Rails, Sinatra, Padrino and Grape routes, and
`fetch`, axios, got, ky, httpx, requests, C# `HttpClient`, Faraday, Net::HTTP and HTTParty
clients. Routes in test and mock code (MSW handlers, test servers) are not used as providers.

In C# it also links MediatR sends, event-bus publishes and gRPC client calls to the code
that handles them, across workspace members. gRPC links need the `.proto` file in the
workspace. Events are matched by class name, not by topic. Details:
[docs/impact-queries.md](docs/impact-queries.md).

## Requirements

- Go 1.27+ (`go.mod` asks for 1.27.0; Go 1.21 to 1.26 downloads that toolchain by itself unless `GOTOOLCHAIN=local` is set)
- A C toolchain (**CGO required** for tree-sitter grammars — see [docs/tree-sitter.md](docs/tree-sitter.md))

Supported source languages: **Go**, **JavaScript/JSX**, **TypeScript/TSX**, **Python**, **Swift**, **Java**, **Kotlin**, **Ruby**, **PHP**, **C**, **C++**, **C#**, and **Clojure** (`.clj`, `.cljc`, `.cljs`). Extension map, grammar packages, and extractor completeness: [docs/tree-sitter.md](docs/tree-sitter.md).

## Language support

| Language | Calls and imports | Type edges (`inherits`, `references`) | HTTP route and client linking |
|---|---|---|---|
| Swift | Yes; calls through typed values resolve by type | Yes | No |
| JavaScript, TypeScript | Yes; relative imports resolve to files | Yes | Express, Hono, Next.js routes; `fetch`, axios, got, ky clients |
| Python | Yes; local imports resolve to files | Yes | FastAPI, Flask routes; httpx, requests clients |
| C# | See [docs/tree-sitter.md](docs/tree-sitter.md) | Yes, from type positions and base lists, also to a type in another workspace member whose namespace the file imports; a type no file declares (a NuGet interface) gets one external node; `Foo.Bar()` receivers are a guess; attributes, generic constraints and `nameof(Type)` count, but not a fully qualified `nameof(Ns.Type)` | ASP.NET Core attribute, minimal-API and conventional (`MapControllerRoute`) routes, matched case-insensitively; `HttpClient` calls, with a `BaseAddress` set in the same file, in a base class, or where the typed client is registered in the same member (`Program.cs`; string literals only). Not read: the base path under a wrapper's URL parameter, Refit, RestSharp and Flurl. Conventional routes need `*Controller` and a `public` action; class visibility is not checked and a partial class is judged per file |
| Ruby | See [docs/tree-sitter.md](docs/tree-sitter.md) | Not yet | Sinatra, Padrino, Grape routes under `config.ru`, `Padrino.mount` and `mount` prefixes, and Rails `routes.rb` (verbs, `namespace`/`scope`, `resources`), with each Rails route linked to its controller method; Faraday, Net::HTTP, HTTParty clients (same-file connections only) |
| Go | See [docs/tree-sitter.md](docs/tree-sitter.md) | `references` from field, embedded, parameter and result types, composite literals, type assertions, generic arguments and conversions, to a type in the same directory or in a repo directory the file imports by path; not the method's own receiver type, dot imports, type aliases, a package-level `var` using a type of its own package, or types outside the repo; no `inherits` | Not yet |
| Java, Kotlin | See [docs/tree-sitter.md](docs/tree-sitter.md) | Yes, from type positions, `new` and Kotlin constructor calls, generic arguments, static receivers (`Status.PAID`) and `extends` / `implements` / `: Base()`; Java and Kotlin link to each other. A name links only to a type in scope: same file, import, same package, wildcard import. Not Kotlin import aliases, nested types inherited from a supertype, annotations, or types in another workspace member | Not yet |
| PHP, C, C++ | See [docs/tree-sitter.md](docs/tree-sitter.md) | Not yet | Not yet |
| Clojure | Yes; `alias/name`, `:refer` and `:refer :all` calls resolve by namespace, and requires resolve to files. Read by a built-in reader, not tree-sitter. Macros other than the `def` forms are not expanded | Record and protocol names only | Not yet |

Benchmarked on v0.6.7: Swift (one app) and C# (bitwarden/server). Benchmarked before
v0.5.0 and not rerun: JavaScript, TypeScript, React, Python and Next.js. Python was also
tested with a live agent on one repo (Netflix/dispatch, commit 6c4cfbc). Not benchmarked
yet: Go, Java, Kotlin, Ruby, PHP, C, C++ and Clojure.

## Install

Install once, then run `synapse` from any repository.

### Go install (recommended)

Requires Go 1.27+ (see [Requirements](#requirements)) and a C toolchain (CGO / tree-sitter — see [docs/tree-sitter.md](docs/tree-sitter.md)).

```bash
go install github.com/keelwright-hq/synapse/cmd/synapse@latest
```

Ensure Go’s bin directory is on your `PATH`. For zsh on macOS:

```bash
echo 'export PATH="$HOME/go/bin:$PATH"' >> ~/.zshrc
source ~/.zshrc
```

Verify:

```bash
synapse version
```

`go install` embeds the module version from build info (not release ldflags). Tagged
[GitHub Release](https://github.com/keelwright-hq/synapse/releases) binaries stamp
`Version` / `Commit` / `Date` explicitly via ldflags.

Upgrade by re-running the same `go install …@latest` command.

### Prebuilt binaries

Download versioned archives for macOS (arm64 / amd64) and Linux (amd64 / arm64) from
[GitHub Releases](https://github.com/keelwright-hq/synapse/releases). Unpack the archive
for your OS/arch, place `synapse` on your `PATH`, then run `synapse version`.

### Homebrew (macOS only)

```bash
brew install keelwright-hq/synapse/synapse
synapse version
```

Or:

```bash
brew tap keelwright-hq/synapse
brew install synapse
```

Uninstall:

```bash
brew uninstall synapse
```

Tap repo: [keelwright-hq/homebrew-synapse](https://github.com/keelwright-hq/homebrew-synapse)
(prebuilt macOS binaries from GitHub Releases; not compiled from source during install).
Linux Homebrew is not supported — use `go install` or a release tarball above.

### Installed more than one way?

If you installed with both `go install` and Homebrew, run `which -a synapse` and keep
one: the first match on your `PATH` wins. A `go install` build reports `commit: none` in
`synapse version`, because it embeds the module version rather than release build flags.


### Development (from source)

For contributors working in this repo:

```bash
git clone https://github.com/keelwright-hq/synapse.git
cd synapse
make build
./synapse version
```

Ordinary usage does **not** require cloning or rebuilding from source.

## First run

From any target repository (with `synapse` on your `PATH`):

```bash
synapse --help
synapse version

# 1. Index the current repository (writes Badger DB under ./.synapse)
synapse --repo synapse index .

# 2. (Optional) Also emit human-readable reports under ./.synapse-out/latest/
synapse --repo synapse index . --report

# 3. Query ranked neighborhood around a symbol
synapse query neighborhood main --root . --json

# 4. Query git co-changes, inline/Markdown docs, or runtime hot paths
synapse query co-changes cmd/synapse/main.go --root . --json
synapse query docs main --root . --json

# 5. Impact and dependency questions (grouped by file), and call paths
synapse query affected Store --root .
synapse query dependencies Indexer --root .
synapse query path Run resolveCalls --root .

# 6. Start the MCP server over stdio for your IDE
synapse mcp --root . --repo synapse
```

Single-repo `index` writes an embedded Badger graph database under
`<repo>/.synapse/graph` by default. During indexing, Synapse respects root and
nested `.gitignore` files (including `!` negation rules) and automatically skips
`vendor`, `node_modules`, `third_party`, `.git`, `.synapse`, and `.synapse-out`.

Override the storage path with `--data-dir /tmp/synapse-test` for disposable
runs. If you indexed from outside the repo or used a custom `--data-dir`, pass
the same `--data-dir` (or `--root`) to subsequent `query`, `otel`, `graph`, and
`mcp` commands.

`synapse mcp` counts its tool calls (tool name, outcome, answer size; no
queries, names or paths) in `<data-dir>/usage.json` and sends them nowhere.
Turn it off with `--no-usage` or `SYNAPSE_USAGE=off`; see
[docs/feedback.md](docs/feedback.md#agent-tool-calls).

`affected`, `dependencies` and `path` group results by file and list every
symbol. A function includes the functions and closures nested in it, and Swift
calls through a typed value resolve to that type's method. Details:
[docs/impact-queries.md](docs/impact-queries.md).

Pass `--report` to also write readable dry-run artifacts under
`<repo>/.synapse-out/` (`manifest.json`, `graph.json`, `GRAPH_REPORT.md`,
`graph.html`). Open `.synapse-out/latest/graph.html` in a browser for an
interactive view; dated subfolders keep history. Details:
[docs/report.md](docs/report.md).

## Semantic queries & runtime signals

Beyond static AST edges (`calls`, `imports`, `implements`, `contains`), Synapse fuses three additional signal families into neighborhood ranking and dedicated CLI / MCP tools:

| Signal family | How it is populated | CLI command | MCP tool |
|---|---|---|---|
| **Git co-change** (`co_committed`) | Automatically computed from git history during `synapse index` | `synapse query co-changes <path> --json` | `co_changes` |
| **Documentation** (`props.doc` + `documents`) | Extracted inline doc comments (Go, TS/JS, Python, Swift, Java, Kotlin, Ruby, PHP, C/C++, C#) + Markdown/ADR links during `synapse index`, including Markdown that quotes a string constant's value or a route path (value 5+ characters, no spaces, with one of `/ . : @ -`; whole-token match) | `synapse query docs <symbol\|path\|value> --json` | `docs_for_symbol` |
| **Runtime traces** (`observed_calls`) | Ingested from OTLP/JSON traces via `synapse otel ingest <traces.json>` | `synapse query hot-paths <symbol> --json` | `hot_paths` |

`synapse mcp` does not list these three MCP tools by default. Start it with
`synapse mcp --all-tools` so an agent can see them.

Inspect per-family score contributions on any neighborhood query with `--explain`:

```bash
synapse query neighborhood Handle --explain --json
```

Details: [docs/reviewer-workflows.md](docs/reviewer-workflows.md), [docs/phase3.md](docs/phase3.md), and [docs/otel.md](docs/otel.md).

## Multi-repo workspace

List members in `synapse.yaml`, then index and query with `--workspace`:

```yaml
version: 1
repos:
  - name: api
    path: ./api
  - name: worker
    path: ./worker
```

```bash
synapse index --workspace . --data-dir .synapse
synapse query neighborhood Handle --workspace . --data-dir .synapse --repo api --json
synapse query neighborhood 'repo://worker/svc/handler.go#func:Handle' \
  --workspace . --data-dir .synapse --json
synapse mcp --workspace . --data-dir .synapse
```

Details: [docs/workspace.md](docs/workspace.md). Cross-repo MCP tool (`resolve_api`): [docs/mcp.md](docs/mcp.md).

## Cross-service HTTP linking (beta)

Synapse matches server routes to client calls across the repos in a workspace, without
needing API spec files. For best results, declare how other services reach each member
in `synapse.yaml`:

```yaml
  - name: api
    path: ./api
    http:
      base_env: [API_URL]        # env vars other members read to reach api
      gateway_prefix: /api-svc   # optional: stripped from client paths
```

With nothing declared, a call links only when exactly one other service matches. Ties
are left unlinked on purpose. Then ask who calls a service, or whom it calls:

```bash
synapse query services --workspace . --consumers-of api --sites 5
synapse query services --workspace . --calls-from web
synapse query services --workspace . --consumers-of api --depth 2
synapse query services --workspace . --endpoint 'GET /api/orders/{id}'
```

`--endpoint` lists the route that serves one endpoint, its handler, and the
call sites linked to it; routes in test or mock code are listed apart as mocks.
Any query that takes a symbol also takes a route (`/api/orders`) or a string
constant's value.

Details: [docs/http-linking.md](docs/http-linking.md).

## OpenAPI contracts

On index, Synapse content-sniffs `.yaml` / `.yml` / `.json` for OpenAPI 3.x, creates `operation` / `schema` nodes, then heuristically binds:

- **implements** — handler whose name matches `operationId` (same repo as the spec)
- **consumes** — client call sites (path string literals or cross-repo `operationId` match)

Cross-repo links are stored under `{data-dir}/overlay/` and show up in federated workspace queries.

Example with the bundled fixture:

```bash
synapse index --workspace testdata/fixtures/workspace --data-dir /tmp/synapse-ws
synapse query neighborhood 'repo://api/openapi.yaml#operation:GET /users' \
  --workspace testdata/fixtures/workspace --data-dir /tmp/synapse-ws --json
synapse query neighborhood 'repo://worker/svc/handler.go#func:FetchUsers' \
  --workspace testdata/fixtures/workspace --data-dir /tmp/synapse-ws --json
```

Details: [docs/openapi.md](docs/openapi.md).

## GraphQL contracts

On index, Synapse content-sniffs `.graphql` / `.gql` / `.graphqls` for SDL,
creates `type` / `field` / `operation` nodes, then heuristically binds resolvers
(same-repo `implements`, cross-repo `consumes`) using field-name folds plus
common variants (`Resolve{Field}`, `Get{Field}`, `{Root}_{Field}`).

```bash
synapse index --workspace testdata/fixtures/workspace --data-dir /tmp/synapse-ws
synapse query neighborhood 'repo://api/schema.graphql#operation:query users' \
  --workspace testdata/fixtures/workspace --data-dir /tmp/synapse-ws --json
```

Details: [docs/graphql.md](docs/graphql.md).

## Protobuf / gRPC contracts

On index, Synapse content-sniffs `.proto` for proto3, creates `service` /
`operation` / `schema` / `field` nodes (resolving imports against the repo
root), then binds stubs with `implements` / `consumes` (method-name folds,
`{Service}_{Method}`, and `grpc_path` literals).

```bash
synapse index --workspace testdata/fixtures/workspace --data-dir /tmp/synapse-ws
synapse query neighborhood 'repo://api/users.proto#operation:UserService.ListUsers' \
  --workspace testdata/fixtures/workspace --data-dir /tmp/synapse-ws --json
```

Details: [docs/protobuf.md](docs/protobuf.md).

## Federation / snapshots

Move single-repo stores or workspace graph shards between machines with NDJSON snapshots (no cloud required):

```bash
# Export a single-repo store or workspace member shard
synapse graph export --data-dir .synapse --repo api -o api.ndjson

# Import into another data-dir (preserves single-repo vs. workspace shard layout)
synapse graph import --data-dir /tmp/shards --repo api api.ndjson

# Import under a different logical name (rewrites props.repo_uri)
synapse graph import --data-dir /tmp/shards --repo renamed --rewrite-repo api.ndjson
```

A mismatched `--repo` fails by default so stores never keep another repo’s
`repo_uri`. Pass `--rewrite-repo` to remap `props.repo_uri` (and URI-keyed
overlay endpoints) to the target name. When importing into an empty `--data-dir`,
Synapse preserves the exported layout (`single` at `{data-dir}/graph` or `shard`
at `{data-dir}/repos/{repo}/graph`) so subsequent `query`, `otel ingest`, and
`mcp` commands read the imported store directly.

Federated workspace queries soft-fail missing shards (partial results + warnings).
Details: [docs/federation.md](docs/federation.md).

### Makefile targets

| Target       | Description                                      |
|--------------|--------------------------------------------------|
| `make build` | Build `./synapse` with version ldflags           |
| `make test`  | Run `go test ./...`                              |
| `make cross` | Native CGO build into `dist/` (same OS/arch only)  |
| `make clean` | Remove `synapse` and `dist/`                     |

## Docs

| Doc | Topic |
|-----|--------|
| [docs/tree-sitter.md](docs/tree-sitter.md) | Tree-sitter / CGO |
| [docs/report.md](docs/report.md) | Readable dry-run artifacts (`--report`) |
| [docs/repo-uri.md](docs/repo-uri.md) | Global `repo://` identifiers |
| [docs/impact-queries.md](docs/impact-queries.md) | `affected`, `dependencies` and `path` queries |
| [docs/workspace.md](docs/workspace.md) | Polyrepo workspace |
| [docs/openapi.md](docs/openapi.md) | OpenAPI contracts and edges |
| [docs/graphql.md](docs/graphql.md) | GraphQL SDL contracts and edges |
| [docs/protobuf.md](docs/protobuf.md) | Protobuf / gRPC contracts and edges |
| [docs/http-linking.md](docs/http-linking.md) | HTTP route and client linking across services |
| [docs/federation.md](docs/federation.md) | Federated shards and NDJSON snapshots |
| [docs/mcp.md](docs/mcp.md) | MCP IDE wiring |
| [docs/phase3.md](docs/phase3.md) | Phase 3 semantic extraction |
| [docs/reviewer-workflows.md](docs/reviewer-workflows.md) | Reviewer workflows (co-changes, hot paths, docs) |
| [docs/otel.md](docs/otel.md) | OpenTelemetry ingest |
| [docs/benchmarks.md](docs/benchmarks.md) | Graph store speed benchmarks |
| [keelwright.ca/synapse](https://www.keelwright.ca/synapse) | Benchmarks against grep and Graphify, with limits |
| [CHANGELOG.md](CHANGELOG.md) | Release notes |

## Testing the beta

Synapse is v0.6.7, a public beta. If it misses something or links the wrong service,
please [open an issue](https://github.com/keelwright-hq/synapse/issues). Notes on how you
ran it (stack, number of repos, what you asked) help most.

`synapse feedback share` opens a GitHub issue form with a one-line summary of your
coverage report. You attach the report yourself, or email it. Synapse uploads nothing.

## License

Apache License 2.0 — see [LICENSE](LICENSE).
