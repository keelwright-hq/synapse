# MCP server

`synapse mcp` speaks the [Model Context Protocol](https://modelcontextprotocol.io/) over stdin/stdout.

## Prerequisites

```bash
make build
# --data-dir defaults to /path/to/repo/.synapse when omitted
./synapse index /path/to/repo --repo myrepo
# equivalent explicit form:
./synapse index /path/to/repo --data-dir /path/to/repo/.synapse --repo myrepo
```

`--repo` sets the `{repo}` segment in canonical [`repo://` URIs](repo-uri.md). If omitted, Synapse uses the basename of the index/query root.

For cross-repo tools, index a [workspace](workspace.md) first:

```bash
./synapse index --workspace /path/to/workspace --data-dir /path/to/workspace/.synapse
```

## Cursor

### Single repo

Add to Cursor MCP settings (`.cursor/mcp.json` or global MCP config):

```json
{
  "mcpServers": {
    "synapse": {
      "command": "/absolute/path/to/synapse",
      "args": ["mcp", "--data-dir", "/absolute/path/to/repo/.synapse", "--root", "/absolute/path/to/repo", "--repo", "myrepo"]
    }
  }
}
```

### Workspace (cross-repo)

```json
{
  "mcpServers": {
    "synapse": {
      "command": "/absolute/path/to/synapse",
      "args": [
        "mcp",
        "--workspace", "/absolute/path/to/workspace",
        "--data-dir", "/absolute/path/to/workspace/.synapse"
      ]
    }
  }
}
```

Pass `--repo NAME` to scope the federated view to one member shard. Soft-fail warnings (missing shards, no overlay) are included in tool JSON when present. See [federation.md](federation.md).

## Claude Desktop

In `claude_desktop_config.json` (single-repo example):

```json
{
  "mcpServers": {
    "synapse": {
      "command": "/absolute/path/to/synapse",
      "args": ["mcp", "--data-dir", "/absolute/path/to/repo/.synapse", "--root", "/absolute/path/to/repo", "--repo", "myrepo"]
    }
  }
}
```

For cross-repo, use the same `--workspace` / `--data-dir` args as the Cursor workspace example above.

## Tools

The server sends short instructions at `initialize` that say which tool
answers which question and when to use Grep instead. Claude Code and other
clients put them in the model's system prompt. All tools are annotated
read-only.

| Tool | Answers |
|------|---------|
| `affected` | Who calls, uses or breaks if a symbol or route changes: callers (also over HTTP), event senders, references, subclasses and implementers, grouped by file (a type includes its members; a nested function's use also counts for the function that defines it) |
| `dependencies` | What a symbol or route calls (also over HTTP), sends events to, references, inherits or implements, grouped by file (a function includes its nested functions and closures) |
| `shortest_path` | Fewest-hop chain from one symbol to another |
| `get_neighborhood` | Ranked callers, callees and related code with optional depth/budget/`explain`. Unresolved calls (builtins, library calls) are named in `external`, not listed as hits, unless `include_external` is true |
| `resolve_api` | Handlers (`providers`) and callers (`consumers`) of an API operation: HTTP routes found in code, OpenAPI, GraphQL, gRPC |
| `search_graph` | Substring search over node ids/names |
| `get_symbol` | One node by name, `repo://` URI or id |
| `docs_for_symbol` | Doc edges + `props.doc` snippets for a symbol, route path or constant value; Markdown that quotes the value counts (`source: "text"` when found by text search, which also covers other workspace members) |
| `co_changes` | Top git `co_committed` neighbors for a file/symbol (Phase 3) |
| `hot_paths` | Runtime `observed_calls` hot paths (Phase 3) |

Removed in this release: `find_references` (use `affected` with the default
`depth` 1, which returns the same callers plus other uses, grouped by file),
and `list_providers` / `list_consumers` (use `resolve_api`, which returns
both sides). Each tool definition costs tokens on every agent run whether
or not it is called; `internal/mcp/definitions_test.go` caps the total.

What these three walk, and how Swift calls through typed values resolve:
[impact-queries.md](impact-queries.md).

Every `symbol`, `from` and `to` argument also takes a route (`/api/orders`,
`GET /api/orders/{id}`, a full URL) or a string constant's value. When a name
matches several nodes and none is the only production match, the tool returns
an error listing up to 10 ranked candidates with their `repo://` IDs; pass one
back. See [impact-queries.md](impact-queries.md#what-a-seed-stands-for).

### Reviewer workflow (Phase 3)

1. `synapse index .` (recomputes co-change + docs links after bind).
2. Optionally `synapse otel ingest traces.json` for runtime edges.
3. In IDE chat: `co_changes`, `hot_paths`, `docs_for_symbol`, or neighborhood with `explain=true`.
4. Offline CLI mirrors: `synapse query co-changes|hot-paths|docs|affected|dependencies|path`.

See [phase3.md](phase3.md) and [otel.md](otel.md).

Tool inputs accept legacy Phase-1 ids (`func:path#Name`) **or** canonical `repo://` URIs. Returned nodes include `props.repo_uri` when assigned.

Cross-repo tools also accept operation queries such as `GET /users`, an `operationId`, a gRPC `repo://…#operation:Service.Method` URI, or a `grpc_path`.

### `resolve_api` workflow

1. Index the workspace (`synapse index --workspace …`) so OpenAPI / GraphQL / gRPC ops and binder edges exist.
2. Start MCP with `--workspace` pointing at that `synapse.yaml`.
3. Call `resolve_api` with a disambiguating query (prefer `repo://` or `GET /path` when names collide across specs).
4. Read `providers` / `consumers`: each hit includes `repo_uri`, `match` (`operation_id` or `path_literal`), and a human `note`.

Example (fixture workspace):

```text
resolve_api query="GET /users"
→ providers: repo://api/svc/handler.go#func:ListUsers (operation_id)
→ consumers: repo://worker/svc/handler.go#func:FetchUsers (path_literal)
```


## Resources

- `synapse://file/{path}` — file node JSON
- `synapse://symbol/{id}` — symbol/function/type node JSON (Phase-1 id)

See [repo-uri.md](repo-uri.md) for the full URI grammar and conflict rules.
