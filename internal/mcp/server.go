package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/keelwright-hq/synapse/internal/buildinfo"
	synapsegit "github.com/keelwright-hq/synapse/internal/git"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/federated"
	"github.com/keelwright-hq/synapse/internal/usage"
)

// Options configure the MCP server.
type Options struct {
	Store   graph.Store
	RootDir string
	// Federated is an optional long-lived federated base store. When set, each
	// tool call uses Federated.Session() (pin maps are not concurrency-safe).
	Federated *federated.Store
	// OpenSession optionally opens a fresh store on demand for each tool or
	// resource call and releases it when the call completes (preventing
	// long-lived BadgerDB file lock contention with CLI commands).
	OpenSession func() (store graph.Store, openWarnings []string, closeFn func(), err error)
	// RepoRoots maps logical repo names to filesystem roots (workspace mode).
	RepoRoots map[string]string
	// OpenWarnings are soft-fail messages from opening workspace shards.
	OpenWarnings []string
	// AllTools lists every tool. By default tools/list leaves out the ones in
	// unlistedTools, which still answer when called.
	AllTools bool
	// Usage counts tool calls in usage.json; nil counts nothing.
	Usage *usage.Recorder
}

// acquireSession returns a store, open-time warnings, and a cleanup function for one tool/resource call.
func (o Options) acquireSession() (graph.Store, []string, func(), error) {
	if o.OpenSession != nil {
		store, warnings, closeFn, err := o.OpenSession()
		if err != nil {
			return nil, nil, func() {}, err
		}
		if closeFn == nil {
			closeFn = func() {}
		}
		return store, warnings, closeFn, nil
	}
	if o.Federated != nil {
		return o.Federated.Session(), o.OpenWarnings, func() {}, nil
	}
	return o.Store, o.OpenWarnings, func() {}, nil
}

func mergeWarnings(openWarnings, warnings []string) []string {
	out := append([]string(nil), openWarnings...)
	out = append(out, warnings...)
	return out
}

func takeFedWarnings(store graph.Store) []string {
	if taker, ok := store.(interface{ TakeWarnings() []string }); ok {
		return taker.TakeWarnings()
	}
	return nil
}

// New builds an MCP server with Synapse graph tools and resources.
func New(opts Options) *server.MCPServer {
	serverOpts := []server.ServerOption{
		server.WithToolCapabilities(false),
		server.WithResourceCapabilities(true, false),
		server.WithInstructions(instructionsFor(opts)),
		server.WithToolHandlerMiddleware(countCalls(opts.Usage)),
	}
	if !opts.AllTools {
		serverOpts = append(serverOpts, server.WithToolFilter(listedTools))
	}
	s := server.NewMCPServer("synapse", buildinfo.Version, serverOpts...)
	registerTools(s, opts)
	registerResources(s, opts)
	return s
}

// unlistedTools are left out of tools/list unless Options.AllTools is set. No
// agent called any of them in 270 recorded runs with Synapse on (eShop and
// Bitwarden benches, December 2026), and a client puts every listed
// definition in the model's context on every run.
var unlistedTools = map[string]bool{
	"get_symbol": true, "get_neighborhood": true, "shortest_path": true,
	"co_changes": true, "hot_paths": true, "docs_for_symbol": true,
}

func listedTools(_ context.Context, tools []mcp.Tool) []mcp.Tool {
	out := make([]mcp.Tool, 0, len(tools))
	for _, t := range tools {
		if !unlistedTools[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

// Instructions go to the client at initialize; Claude Code and other clients
// put them in the model's system prompt. They say when to call Synapse
// instead of Grep, because tool definitions alone left an agent grepping in
// half of the bench/harness/agent_run.py runs (SYN-143). Every character here
// is paid on every run: keep it short.
const Instructions = `Synapse indexes this code's calls, imports, type uses, HTTP routes and events, across all workspace repos. For how code connects, call it before Grep or Read: one call replaces a grep-and-read loop.
- who calls, uses or breaks if X changes; who handles an event or command: affected
- which endpoints can reach X, over any number of calls (entry_points=true): affected
- what X calls or needs: dependencies
- which services serve or call an API: resolve_api
- find a name: search_graph
Results give paths and lines; Read only those. Grep for text (strings, comments, config).`

// servicesInstruction is added to Instructions in workspace mode, where the
// services tool exists.
const servicesInstruction = "\n- service-to-service calls (HTTP, gRPC, events) and their handlers: services"

// allToolsInstructions is added when every tool is listed.
const allToolsInstructions = "\n- how A reaches B: shortest_path\n- code to read around X: get_neighborhood"

// instructionsFor returns the instructions for a server with these options.
func instructionsFor(opts Options) string {
	extra := ""
	if opts.AllTools {
		extra += allToolsInstructions
	}
	if len(opts.RepoRoots) > 0 {
		extra += servicesInstruction
	}
	// Before the closing "Results give paths..." line.
	i := strings.Index(Instructions, "\nResults give")
	if i < 0 {
		return Instructions + extra
	}
	return Instructions[:i] + extra + Instructions[i:]
}

// symbolArg describes every argument that names a graph node.
const symbolArg = "Name, Ns.Type, repo:// URI, route (GET /x) or constant value"

// workspaceSymbolArg adds the member:Name form (memberNames), which only a
// workspace has. The braces mark a placeholder: agents typed a bare
// "member:Name" as written.
const workspaceSymbolArg = "Name, {member}:Name, Ns.Type, repo:// URI, route (GET /x) or const value"

// readOnly marks a tool as a read-only, closed-world query. mcp-go defaults
// to destructive and open-world.
func readOnly() mcp.ToolOption {
	return func(t *mcp.Tool) {
		t.Annotations.ReadOnlyHint = mcp.ToBoolPtr(true)
		t.Annotations.DestructiveHint = mcp.ToBoolPtr(false)
		t.Annotations.IdempotentHint = mcp.ToBoolPtr(true)
		t.Annotations.OpenWorldHint = mcp.ToBoolPtr(false)
	}
}

// ServeStdio runs the server over stdin/stdout.
func ServeStdio(s *server.MCPServer) error {
	return server.ServeStdio(s)
}

func registerTools(s *server.MCPServer, opts Options) {
	paths := rank.AbsolutePaths(opts.RootDir, opts.RepoRoots)
	members := newMemberNames(opts.RepoRoots)
	symbolArg := symbolArg
	if members != nil {
		symbolArg = workspaceSymbolArg
	}
	getSymbol := mcp.NewTool("get_symbol",
		mcp.WithDescription("One node: kind, file, lines, props"),
		readOnly(),
		mcp.WithString("symbol", mcp.Required(), mcp.Description(symbolArg)),
	)
	s.AddTool(getSymbol, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sym, err := req.RequireString("symbol")
		if err != nil {
			return argErr(err.Error()), nil
		}
		store, _, closeFn, err := opts.acquireSession()
		if err != nil {
			return seedErr("get_symbol", "symbol", err, paths), nil
		}
		defer closeFn()
		return answerOrPick(store, members, "get_symbol", "symbol", sym, paths, func(sym string) (any, error) {
			id, err := rank.ResolveSeed(store, sym)
			if err != nil {
				return nil, err
			}
			node, err := store.GetNode(id)
			if err != nil {
				return nil, err
			}
			node.Path = rank.Brief(node, paths).Path
			return node, nil
		}), nil
	})

	getNeighborhood := mcp.NewTool("get_neighborhood",
		mcp.WithDescription("Ranked callers, callees and related code around a symbol, with snippets"),
		readOnly(),
		mcp.WithString("symbol", mcp.Required(), mcp.Description(symbolArg)),
		mcp.WithNumber("depth", mcp.Description("Default 2")),
		mcp.WithNumber("max_nodes", mcp.Description("Default 32")),
		mcp.WithNumber("budget", mcp.Description("Max output chars; 0 = no limit")),
		mcp.WithBoolean("explain", mcp.Description("Add score breakdown")),
		mcp.WithBoolean("include_external", mcp.Description("List library and builtin calls as hits, not only in external")),
	)
	s.AddTool(getNeighborhood, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sym, err := req.RequireString("symbol")
		if err != nil {
			return argErr(err.Error()), nil
		}
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return seedErr("get_neighborhood", "symbol", err, paths), nil
		}
		defer closeFn()
		depth := intArg(req, "depth", 2)
		maxNodes := intArg(req, "max_nodes", 32)
		budget := intArg(req, "budget", 0)
		return answerOrPick(store, members, "get_neighborhood", "symbol", sym, paths, func(sym string) (any, error) {
			id, err := rank.ResolveSeed(store, sym)
			if err != nil {
				return nil, err
			}
			res, err := rank.Neighborhood(store, id, rank.Options{
				Depth:     depth,
				MaxNodes:  maxNodes,
				Budget:    budget,
				RootDir:   opts.RootDir,
				RepoRoots: opts.RepoRoots,
				Explain:   boolArg(req, "explain", false),

				IncludeExternal: boolArg(req, "include_external", false),
			})
			if err != nil {
				return nil, err
			}
			res.MapPaths(paths)
			res.Warnings = mergeWarnings(openWarnings, append(res.Warnings, takeFedWarnings(store)...))
			return res, nil
		}), nil
	})

	coChanges := mcp.NewTool("co_changes",
		mcp.WithDescription("Files most often committed with a file or symbol (git); explain says why files were left out"),
		readOnly(),
		mcp.WithString("path", mcp.Required(), mcp.Description("File path, repo:// URI or symbol")),
		mcp.WithNumber("limit", mcp.Description("Default 20")),
	)
	s.AddTool(coChanges, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		path, err := req.RequireString("path")
		if err != nil {
			return argErr(err.Error()), nil
		}
		limit := intArg(req, "limit", 20)
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return seedErr("co_changes", "path", err, paths), nil
		}
		defer closeFn()
		hits, err := rank.CoChanges(store, path, limit)
		if err != nil {
			return seedErr("co_changes", "path", err, paths), nil
		}
		res := map[string]any{"path": path, "co_changes": hits, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))}
		if fileNode, err := rank.CoChangeFileNode(store, path); err == nil {
			res["explain"] = synapsegit.Explain(fileNode, len(hits))
		}
		return jsonResult(res)
	})

	hotPaths := mcp.NewTool("hot_paths",
		mcp.WithDescription("Runtime call paths for a symbol from traces loaded with synapse otel ingest"),
		readOnly(),
		mcp.WithString("symbol", mcp.Required(), mcp.Description(symbolArg)),
		mcp.WithNumber("limit", mcp.Description("Default 20")),
	)
	s.AddTool(hotPaths, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sym, err := req.RequireString("symbol")
		if err != nil {
			return argErr(err.Error()), nil
		}
		limit := intArg(req, "limit", 20)
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return seedErr("hot_paths", "symbol", err, paths), nil
		}
		defer closeFn()
		return answerOrPick(store, members, "hot_paths", "symbol", sym, paths, func(sym string) (any, error) {
			hits, err := rank.HotPaths(store, sym, limit)
			if err != nil {
				return nil, err
			}
			return map[string]any{"symbol": sym, "hot_paths": hits, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))}, nil
		}), nil
	})

	docsForSymbol := mcp.NewTool("docs_for_symbol",
		mcp.WithDescription("Doc comments and Markdown that link to or quote a symbol, route or constant value"),
		readOnly(),
		mcp.WithString("symbol", mcp.Required(), mcp.Description(symbolArg)),
		mcp.WithNumber("limit", mcp.Description("Default 20")),
	)
	s.AddTool(docsForSymbol, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sym, err := req.RequireString("symbol")
		if err != nil {
			return argErr(err.Error()), nil
		}
		limit := intArg(req, "limit", 20)
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return seedErr("docs_for_symbol", "symbol", err, paths), nil
		}
		defer closeFn()
		return answerOrPick(store, members, "docs_for_symbol", "symbol", sym, paths, func(sym string) (any, error) {
			hits, err := rank.DocsForSymbolWithRoots(store, sym, opts.RootDir, opts.RepoRoots, limit)
			if err != nil {
				return nil, err
			}
			return map[string]any{"symbol": sym, "docs": hits, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))}, nil
		}), nil
	})

	for _, tool := range []struct {
		name, desc string
		query      func(graph.Store, graph.NodeID, int, int) (rank.ImpactResult, error)
	}{
		{"affected", "Who calls, uses or breaks if a symbol or route changes: callers (also over HTTP), handlers of an event or command and its senders, references, subclasses, implementers; grouped by file with lines. A type includes its members", rank.Affected},
		{"dependencies", "What a symbol or route calls (also over HTTP), sends events to, references, inherits or implements; grouped by file with lines. A function includes its closures", rank.Dependencies},
	} {
		args := []mcp.ToolOption{
			mcp.WithDescription(tool.desc),
			readOnly(),
			mcp.WithString("symbol", mcp.Required(), mcp.Description(symbolArg)),
			mcp.WithNumber("depth", mcp.Description("Hops, default 1")),
			mcp.WithNumber("limit", mcp.Description("Max files, default 100")),
		}
		if tool.name == "affected" {
			args = append(args, mcp.WithBoolean("entry_points", mcp.Description("Only the endpoints that can reach it: route handlers, and functions nothing calls (no route), all hops (ignores depth), tests left out")))
		}
		s.AddTool(mcp.NewTool(tool.name, args...), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			sym, err := req.RequireString("symbol")
			if err != nil {
				return argErr(err.Error()), nil
			}
			store, openWarnings, closeFn, err := opts.acquireSession()
			if err != nil {
				return seedErr(tool.name, "symbol", err, paths), nil
			}
			defer closeFn()
			depth, limit := intArg(req, "depth", 1), intArg(req, "limit", 100)
			query, entries := tool.query, tool.name == "affected" && boolArg(req, "entry_points", false)
			if entries {
				// A depth is ignored: agents that set one (6 or 10) lost the
				// endpoints further away.
				query, depth = rank.EntryPoints, 0
			}
			run := func(ref string) (rank.ImpactResult, error) {
				seed, err := rank.ResolveSeed(store, ref)
				if err != nil {
					return rank.ImpactResult{}, err
				}
				res, err := query(store, seed, depth, limit)
				if err != nil {
					return rank.ImpactResult{}, err
				}
				if note := rank.SeedNote(store, ref, res); note != "" {
					res.Note = note
				}
				if !entries {
					res.AddSites(paths)
				}
				res.MapPaths(paths)
				return res, nil
			}
			wrap := func(res rank.ImpactResult) any {
				if entries {
					return map[string]any{"symbol": sym, "result": res.Entries(), "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))}
				}
				return map[string]any{"symbol": sym, "result": res, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))}
			}
			arg := "symbol"
			if entries {
				// After an ambiguous name, an agent repeated the call without
				// entry_points and walked the callers by hand, missing one.
				arg = "entry_points=true and symbol"
			}
			return impactOrPick(store, members, tool.name, arg, sym, limit, paths, run, wrap), nil
		})
	}

	shortestPath := mcp.NewTool("shortest_path",
		mcp.WithDescription("Fewest-hop chain of calls, references and inherits from one symbol to another, with each edge type"),
		readOnly(),
		mcp.WithString("from", mcp.Required(), mcp.Description(symbolArg)),
		mcp.WithString("to", mcp.Required(), mcp.Description(symbolArg)),
		mcp.WithNumber("max_hops", mcp.Description("Default 8")),
	)
	s.AddTool(shortestPath, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		fromArg, err := req.RequireString("from")
		if err != nil {
			return argErr(err.Error()), nil
		}
		toArg, err := req.RequireString("to")
		if err != nil {
			return argErr(err.Error()), nil
		}
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return seedErr("shortest_path", "from", err, paths), nil
		}
		defer closeFn()
		errRes, res, note, outcome := pathOrPick(store, members, fromArg, toArg, intArg(req, "max_hops", 8), paths)
		if errRes != nil {
			return errRes, nil
		}
		out := withNote(mustJSON(map[string]any{"path": res, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))}), note)
		if outcome != "" {
			tag(out, outcome)
		}
		return out, nil
	})

	searchGraph := mcp.NewTool("search_graph",
		mcp.WithDescription("Symbols, files and routes whose name or id contains a substring"),
		readOnly(),
		mcp.WithString("query", mcp.Required(), mcp.Description("Substring")),
		mcp.WithNumber("limit", mcp.Description("Default 20")),
	)
	s.AddTool(searchGraph, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q, err := req.RequireString("query")
		if err != nil {
			return argErr(err.Error()), nil
		}
		limit := intArg(req, "limit", 20)
		store, _, closeFn, err := opts.acquireSession()
		if err != nil {
			return seedErr("search_graph", "query", err, paths), nil
		}
		defer closeFn()
		nodes, total, err := rank.SearchRanked(store, q, limit)
		if err != nil {
			return seedErr("search_graph", "query", err, paths), nil
		}
		out := map[string]any{"results": rank.Briefs(nodes, paths), "total": total}
		if total > len(nodes) {
			out["truncated"] = true
		}
		return jsonResult(out)
	})

	resolveAPI := mcp.NewTool("resolve_api",
		mcp.WithDescription("Handlers and callers of an API operation across repos: HTTP routes in code, OpenAPI, GraphQL, gRPC"),
		readOnly(),
		mcp.WithString("query", mcp.Required(), mcp.Description("GET /path, operation id, gRPC method or repo:// URI")),
	)
	s.AddTool(resolveAPI, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q, err := req.RequireString("query")
		if err != nil {
			return argErr(err.Error()), nil
		}
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return seedErr("resolve_api", "query", err, paths), nil
		}
		defer closeFn()
		return answerOrPick(store, nil, "resolve_api", "query", q, paths, func(q string) (any, error) {
			res, err := rank.ResolveAPI(store, q)
			if err != nil {
				return nil, err
			}
			res.Warnings = mergeWarnings(openWarnings, takeFedWarnings(store))
			return res.Brief(paths), nil
		}), nil
	})

	if len(opts.RepoRoots) > 0 {
		registerServices(s, opts, paths)
	}
}

// registerServices adds the services tool (workspace mode only): query
// services --calls-from / --consumers-of. In the q5 eShop bench, the two
// breadth questions (which events ordering-api publishes and who handles
// them; who sends it events) had no MCP route and agents grepped.
func registerServices(s *server.MCPServer, opts Options, paths rank.PathMapper) {
	tool := mcp.NewTool("services",
		mcp.WithDescription("Members a member calls, or that call it, over HTTP, gRPC, events and MediatR: call sites, routes, events, handlers"),
		readOnly(),
		mcp.WithString("member", mcp.Required(), mcp.Description("Workspace member name")),
		mcp.WithString("direction", mcp.Description("calls (default): what it calls and which handlers get its events; callers: who calls it or sends it events")),
	)
	s.AddTool(tool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		member, err := req.RequireString("member")
		if err != nil {
			return argErr(err.Error()), nil
		}
		if _, ok := opts.RepoRoots[member]; !ok {
			names := make([]string, 0, len(opts.RepoRoots))
			for n := range opts.RepoRoots {
				names = append(names, n)
			}
			sort.Strings(names)
			return tag(mcp.NewToolResultError(fmt.Sprintf("No workspace member %q. Call services again with member set to one of: %s", member, strings.Join(names, ", "))), usage.ErrNotFound), nil
		}
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		var res rank.ServiceResult
		switch dir := req.GetString("direction", "calls"); dir {
		case "calls", "":
			res, err = rank.ServiceCalls(store, member)
		case "callers":
			res, err = rank.ServiceConsumers(store, member, 1)
		default:
			return argErr(fmt.Sprintf("direction %q: use calls or callers", dir)), nil
		}
		if err != nil {
			return toolErr(err), nil
		}
		res.MapPaths(paths)
		return jsonResult(map[string]any{"result": res, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))})
	})
}

func registerResources(s *server.MCPServer, opts Options) {
	fileTpl := mcp.NewResourceTemplate(
		"synapse://file/{path*}",
		"Indexed source file node",
		mcp.WithTemplateDescription("Graph file node for a relative path"),
		mcp.WithTemplateMIMEType("application/json"),
	)
	s.AddResourceTemplate(fileTpl, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		path := req.Params.URI
		// URI is full synapse://file/...
		const prefix = "synapse://file/"
		rel := path
		if len(path) >= len(prefix) && path[:len(prefix)] == prefix {
			rel = path[len(prefix):]
		}
		if unescaped, err := url.PathUnescape(rel); err == nil {
			rel = unescaped
		}
		store, _, closeFn, err := opts.acquireSession()
		if err != nil {
			return nil, err
		}
		defer closeFn()
		node, err := store.GetNode(graph.NodeID("file:" + rel))
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(node)
		if err != nil {
			return nil, err
		}
		return []mcp.ResourceContents{
			mcp.TextResourceContents{URI: req.Params.URI, MIMEType: "application/json", Text: string(b)},
		}, nil
	})

	symTpl := mcp.NewResourceTemplate(
		"synapse://symbol/{id*}",
		"Indexed symbol node",
		mcp.WithTemplateDescription("Graph symbol/function/type node by id"),
		mcp.WithTemplateMIMEType("application/json"),
	)
	s.AddResourceTemplate(symTpl, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		uri := req.Params.URI
		const prefix = "synapse://symbol/"
		id := uri
		if len(uri) >= len(prefix) && uri[:len(prefix)] == prefix {
			id = uri[len(prefix):]
		}
		if unescaped, err := url.PathUnescape(id); err == nil {
			id = unescaped
		}
		store, _, closeFn, err := opts.acquireSession()
		if err != nil {
			return nil, err
		}
		defer closeFn()
		node, err := store.GetNode(graph.NodeID(id))
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(node)
		if err != nil {
			return nil, err
		}
		return []mcp.ResourceContents{
			mcp.TextResourceContents{URI: uri, MIMEType: "application/json", Text: string(b)},
		}, nil
	})
}

// jsonResult writes compact JSON: indentation costs an agent tokens and
// carries no information.
func jsonResult(v any) (*mcp.CallToolResult, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return mcp.NewToolResultText(string(b)), nil
}

// seedErr turns a failed lookup into the next call to make. An ambiguous
// name lists the refs to pass back as arg; a name that matches nothing lists
// similar declarations, or says what to try instead. Agents in the eShop
// bench gave up after a bare "ambiguous" or "not found" (bench/harness,
// agent_run.py, q2 transcripts).
func seedErr(tool, arg string, err error, paths rank.PathMapper) *mcp.CallToolResult {
	var (
		amb *rank.AmbiguousError
		nf  *rank.NotFoundError
		b   strings.Builder
	)
	switch {
	case errors.As(err, &amb):
		amb.MapPaths(paths)
		fmt.Fprintf(&b, "%d matches for %q. Call %s again with %s set to one of these refs (best first):", amb.Total, amb.Query, tool, arg)
		rank.WriteCandidates(&b, amb.Candidates)
		if amb.Total > len(amb.Candidates) {
			fmt.Fprintf(&b, "\n  +%d more: narrow with path/to/file:name, Namespace.Type or Type.Member, or call search_graph", amb.Total-len(amb.Candidates))
		}
		return tag(mcp.NewToolResultError(b.String()), usage.ErrAmbiguous)
	case errors.As(err, &nf):
		nf.MapPaths(paths)
		fmt.Fprintf(&b, "No symbol named %q.", nf.Query)
		if len(nf.Suggestions) > 0 {
			fmt.Fprintf(&b, " Call %s again with %s set to one of these refs:", tool, arg)
			rank.WriteCandidates(&b, nf.Suggestions)
			return tag(mcp.NewToolResultError(b.String()), usage.ErrNotFound)
		}
		b.WriteString(" Call search_graph with part of the name to find its ref; use Grep only for text such as strings or config.")
		return tag(mcp.NewToolResultError(b.String()), usage.ErrNotFound)
	case errors.Is(err, graph.ErrNotFound) && tool == "resolve_api":
		return tag(mcp.NewToolResultError(fmt.Sprintf("No API operation matches: %v. Pass METHOD /path as the route is declared (GET /api/items/{id}), an operation id or a gRPC method, or call search_graph with part of the path.", err)), usage.ErrNotFound)
	case errors.Is(err, graph.ErrNotFound):
		return tag(mcp.NewToolResultError(fmt.Sprintf("not found: %v. Call search_graph with part of the name to find its ref.", err)), usage.ErrNotFound)
	}
	return toolErr(err)
}

func toolErr(err error) *mcp.CallToolResult {
	if errors.Is(err, graph.ErrNotFound) {
		return tag(mcp.NewToolResultError(fmt.Sprintf("not found: %v", err)), usage.ErrNotFound)
	}
	return mcp.NewToolResultError(err.Error())
}

func intArg(req mcp.CallToolRequest, key string, def int) int {
	args := req.GetArguments()
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return def
		}
		return int(i)
	case string:
		i, err := strconv.Atoi(n)
		if err != nil {
			return def
		}
		return i
	default:
		return def
	}
}

func boolArg(req mcp.CallToolRequest, key string, def bool) bool {
	args := req.GetArguments()
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return b == "true" || b == "1"
	default:
		return def
	}
}
