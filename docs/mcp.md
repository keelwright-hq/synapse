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

`synapse mcp` lists `affected`, `dependencies`, `search_graph`, `resolve_api`
and, with a workspace, `services`. The other tools below still answer when
called by name. `synapse mcp --all-tools` lists them all.

| Tool | Answers |
|------|---------|
| `affected` | Who calls, uses or breaks if a symbol or route changes: callers (also over HTTP), handlers of an event or command and its senders, references, subclasses and implementers, grouped by file (a type includes its members; a nested function's use also counts for the function that defines it) |
| `dependencies` | What a symbol or route calls (also over HTTP), sends events to, references, inherits or implements, grouped by file (a function includes its nested functions and closures) |
| `shortest_path` | Fewest-hop chain from one symbol to another |
| `get_neighborhood` | Ranked callers, callees and related code with optional depth/budget/`explain`. Unresolved calls (builtins, library calls) are named in `external`, not listed as hits, unless `include_external` is true |
| `resolve_api` | Handlers (`providers`) and callers (`consumers`) of an API operation: HTTP routes found in code, OpenAPI, GraphQL, gRPC. Nodes come in the short form below |
| `services` | Workspace mode only. The members a member calls (`direction: calls`, the default) or that call it (`callers`) over HTTP, gRPC, events and MediatR messages, with each site: caller file and line, route, event and handler file (absolute paths). Same answer as `synapse query services --calls-from` / `--consumers-of` with every site. Depth 1 only; `--endpoint` has no MCP form yet |
| `search_graph` | Nodes whose name (any case) or id contains a substring, best match first: `{results, total, truncated}`. Nodes come in the short form below |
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
matches several nodes (up to 10), or none but a close declaration, the tool
answers instead of failing. Copies of one type in several members (same name
and same base types) are merged for `affected` and `dependencies`; methods are
never merged. Otherwise the answer is for one match: production before tests,
types before their constructors and files, then the match with the most
dependency edges. A text block before the JSON names the match used and lists
the others with their `repo://` refs and the call to make. `shortest_path`
tries up to 3 matches per end and names the ones its path uses. With more than
10 matches, or no close declaration, the tool returns an error that lists
candidates, or names that contain the query.
In a workspace, a name can say which member it means: `webapp:CheckoutAsync`,
or a member or project folder name in front (`WebApp.CheckoutAsync`,
`Ordering.API.CreateOrderAsync`; case, dots and dashes are ignored, and a
name two members share after that, such as `web-app` and `webapp`, names
neither). The
`member:Name` form is looked up in that member first; a dotted prefix is
used only when the whole name does not resolve, since it may be a namespace.
Within the member the rules above apply. In the q5 eShop bench the most
connected match was another app's copy in 2 of 3 ambiguous lookups where
the question named the app (`CheckoutAsync` in ClientApp instead of WebApp).
An agent that passes only the bare name still gets the most connected match.
A name can carry its namespace or package (`eShop.Services.ICatalogService`,
or the end of it, `Services.ICatalogService`): it matches a declaration whose
file declares that namespace (C#, Java, Kotlin, Go, PHP; a namespace split
over nested blocks matches by its innermost part only). See
[impact-queries.md](impact-queries.md#what-a-seed-stands-for).

**Paths.** Every `path` in `affected`, `dependencies`, `get_neighborhood`,
`search_graph`, `resolve_api`, `get_symbol` and in error candidates is
absolute: under the member's directory with `--workspace`, under `--root`
otherwise. In the eShop agent bench, agents given `"repo":"webapp"` and a
root-relative `"path":"src/WebApp/..."` read `webapp/src/WebApp/...`; an
absolute path leaves nothing to join. `repo` still names the member; node IDs
and `repo://` URIs keep member-relative paths. `shortest_path` steps still
print member-relative paths.

**Use sites.** Each symbol in `affected` and `dependencies` has `line` (where
it is declared) and, when the use is written by name, `at` and `code`: the
line of the call, reference or message send and its text (trimmed, at most
160 bytes). In `affected` the line is in the listed symbol; in `dependencies`
it is in the caller, which `in` names when it is not the seed. For a
`triggers` edge it is the first line that names the message type, else the
`Send`/`Publish` call. In the q5 eShop bench, agents read files to cite the
call (`_database.KeyDeleteAsync`, the event a handler receives) after
Synapse had already found the method. The site is the first matching line
in the declaration, so a method that calls the same name twice shows the
first call. Hops across an API contract (`calls_api`, `handled_by`) carry no
site. On eShop this adds 16% to 41% to these answers (for example
`dependencies CheckoutAsync` at depth 5: 14,274 to 20,187 characters).

**Short nodes.** `search_graph` and `resolve_api` return each node as `ref`
(the `repo://` URI or ID to pass back), `kind`, `name`, `repo`, `path`,
`line`, `end_line`, `test`, and only these props when set: `method`, `path`,
`route`, `handler`, `operation_id`, `grpc_path`, `type_kind`, `external`,
`unmounted`, `test_reason`, `value` (first 120 bytes) and `doc` (first line,
160 bytes). Use `get_symbol` for every prop.

### Reviewer workflow (Phase 3)

1. `synapse index .` (recomputes co-change + docs links after bind).
2. Optionally `synapse otel ingest traces.json` for runtime edges.
3. Start the server with `--all-tools`, then in IDE chat: `co_changes`, `hot_paths`, `docs_for_symbol`, or neighborhood with `explain=true`.
4. Offline CLI mirrors: `synapse query co-changes|hot-paths|docs|affected|dependencies|path`.

See [phase3.md](phase3.md) and [otel.md](otel.md).

Tool inputs accept legacy Phase-1 ids (`func:path#Name`) **or** canonical `repo://` URIs. Returned nodes include `props.repo_uri` when assigned.

Cross-repo tools also accept operation queries such as `GET /users`, an `operationId`, a gRPC `repo://…#operation:Service.Method` URI, or a `grpc_path`.

### `resolve_api` workflow

1. Index the workspace (`synapse index --workspace …`) so OpenAPI / GraphQL / gRPC ops and binder edges exist.
2. Start MCP with `--workspace` pointing at that `synapse.yaml`.
3. Call `resolve_api` with a disambiguating query (prefer `repo://` or `GET /path` when names collide across specs).
4. Read `providers` / `consumers`: each hit includes `ref`, `path` and `match` (`operation_id` or `path_literal`: how the link was found).

Example (fixture workspace):

```text
resolve_api query="GET /users"
→ providers: repo://api/svc/handler.go#func:ListUsers (operation_id)
→ consumers: repo://worker/svc/handler.go#func:FetchUsers (path_literal)
```


## Usage counts

The server counts its tool calls in `<data-dir>/usage.json`: per tool,
calls, empty answers, answers for a picked match, errors by kind, answer
sizes, and the agent's next Synapse call after an error. It records no
query text, names or paths and sends nothing. `synapse feedback coverage`
and `synapse feedback usage` read it; see [feedback.md](feedback.md#agent-tool-calls).
Turn it off with `synapse mcp --no-usage` or `SYNAPSE_USAGE=off`.

## Resources

- `synapse://file/{path}` — file node JSON
- `synapse://symbol/{id}` — symbol/function/type node JSON (Phase-1 id)

See [repo-uri.md](repo-uri.md) for the full URI grammar and conflict rules.
