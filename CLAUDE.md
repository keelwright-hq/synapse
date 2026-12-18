# Synapse

Synapse is a local code graph that gives AI agents the right code in fewer tokens.
It indexes repos with tree-sitter, stores the graph in an embedded Badger database
under `.synapse/`, and serves ranked context over a CLI and an MCP server. One Go
binary, Apache-2.0, public beta.

Who it is for, in order: AI agents (MCP tools, token cost per answer), developers
(CLI queries, impact and dependency answers), and product or engineering leads
(cross-service maps, reports, what a change touches).

## Build and test

CGO is required: the tree-sitter grammars are C. Go version is pinned in `go.mod`.

```bash
make build                     # ./synapse with version ldflags
make test                      # go test ./...
go test -race ./internal/index/ ./internal/store/...   # CI also runs this
go vet ./...
```

- CI (`.github/workflows/ci.yml`) runs `go test ./...`, the race test above and a
  release-path build smoke. Run `make test`, the race test and `go vet ./...`
  before calling work done.
- Golden files: `internal/rank/testdata/*.golden.json` and the parse goldens at
  `testdata/fixtures/<lang>/sample/*.golden.json`.
  Regenerate with `UPDATE_GOLDEN=1 go test ./internal/rank/ ./internal/parse/`,
  then read the diff. A golden change is a behaviour change: say so in the PR.
- Dogfood on this repo: `./synapse --repo synapse index .` then
  `./synapse --repo synapse query neighborhood <symbol>` (or `affected`,
  `dependencies`, `path`). Use Synapse to answer "who calls this" before grep.

## Layout

| Path | What it holds |
|---|---|
| `cmd/synapse` | `main.go` only |
| `internal/cli` | Cobra commands: `index`, `query …` (including `query services`), `mcp`, `graph export` / `graph import`, `otel ingest`, `version` |
| `internal/parse` | Tree-sitter registry (`registry.go`), extractors in `extract_<lang>.go` (C++ shares `extract_c.go`, JSX `extract_javascript.go`, TSX `extract_typescript.go`), edge kinds in `kinds.go`, HTTP and event detection |
| `internal/index` | Indexer and cross-file resolution: calls, imports, HTTP routes to clients, Inngest events |
| `internal/rank` | Neighborhood ranking, `affected` / `dependencies` / `path`, API resolution |
| `internal/graph` | `Node`, `Edge`, `NodeID`, `EdgeType`, store interface, analysis, NDJSON snapshots |
| `internal/config` | Workspace file (`synapse.yaml`) |
| `internal/report` | `index --report` output: `GRAPH_REPORT.md`, `graph.html`, `graph.json` |
| `internal/uri` | Global `repo://` identifiers |
| `internal/buildinfo` | Version, commit and date stamped by ldflags |
| `internal/store` | `badger` (default), `memory`, `federated` (workspace shards) |
| `internal/contract` | OpenAPI, GraphQL, Protobuf specs and `implements` / `consumes` binding |
| `internal/mcp` | MCP server; tools are registered in `server.go` |
| `internal/git`, `internal/docs`, `internal/otel` | Co-change, doc links, runtime hot paths |
| `testdata/fixtures` | One fixture per language, plus `workspace` and `workspace-http` |
| `bench/harness` | Benchmark runner (Python stdlib) and a synthetic fixture |
| `third_party` | Vendored Swift and Kotlin grammars. Each keeps its upstream `LICENSE`; copy it again when refreshing sources (see each folder's README) |

## How to change things

- New language feature: extend the language's extractor in `internal/parse`,
  add a case under `testdata/fixtures/<lang>`, and assert the edges in a test.
  Update the language table in `README.md` and `docs/tree-sitter.md` if support
  changes.
- New edge kind: add the constant to `internal/parse/kinds.go`, add it to the
  walked edges in `internal/rank/impact.go` and give it a weight in
  `internal/rank/rank.go` if queries should follow it, and document it in
  `docs/impact-queries.md`. `EdgeTriggers` is a complete recent example.
- New MCP tool: register it in `internal/mcp/server.go`, cover it in
  `server_test.go` or `e2e_test.go`, and list it in `docs/mcp.md`.
- Every user-visible change gets a `CHANGELOG.md` entry under `## Unreleased`,
  written for users: what now works, with one example, and what still does not.

## Claims and numbers

The README states benchmark numbers and their limits ("Where grep still wins").
Keep that standard:

- Never change a benchmark number, token count or accuracy claim without a rerun
  that produced it. Say which harness, which repos and which commit.
- Every new capability claim names its limits: which languages, which frameworks,
  what is not linked yet.
- No marketing words. Plain sentences, numbers over adjectives.

## Conventions

- Commits and PR titles: Conventional Commits with a scope, e.g.
  `feat(index): …`, `fix(parse): …`, `docs(readme): …`. Note the languages a
  change affects in brackets, e.g. `(JS/TS)`.
- Branch from `main`. One topic per PR.
- `.synapse/` and `.synapse-out/` are local graph output and are git-ignored.
- Releases are cut by pushing a `v*` tag (`.github/workflows/release.yml`), and
  the Homebrew tap lives in `keelwright-hq/homebrew-synapse`. Only the
  maintainer tags releases.
