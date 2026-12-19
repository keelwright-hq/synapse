package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/keelwright-hq/synapse/internal/buildinfo"
	synapsegit "github.com/keelwright-hq/synapse/internal/git"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/federated"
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
	s := server.NewMCPServer(
		"synapse",
		buildinfo.Version,
		server.WithToolCapabilities(false),
		server.WithResourceCapabilities(true, false),
	)
	registerTools(s, opts)
	registerResources(s, opts)
	return s
}

// ServeStdio runs the server over stdin/stdout.
func ServeStdio(s *server.MCPServer) error {
	return server.ServeStdio(s)
}

func registerTools(s *server.MCPServer, opts Options) {
	getSymbol := mcp.NewTool("get_symbol",
		mcp.WithDescription("Fetch a graph node by repo:// URI, Phase-1 id, or unique name"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("repo:// URI, node id, symbol name, route (GET /api/x or /api/x), or a string constant's value; an ambiguous name returns ranked candidates to pick from")),
	)
	s.AddTool(getSymbol, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sym, err := req.RequireString("symbol")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		store, _, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		id, err := rank.ResolveSeed(store, sym)
		if err != nil {
			return toolErr(err), nil
		}
		node, err := store.GetNode(id)
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(node)
	})

	findRefs := mcp.NewTool("find_references",
		mcp.WithDescription("Find incoming call edges to a symbol"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("repo:// URI, node id, symbol name, route (GET /api/x or /api/x), or a string constant's value; an ambiguous name returns ranked candidates to pick from")),
	)
	s.AddTool(findRefs, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sym, err := req.RequireString("symbol")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		store, _, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		id, err := rank.ResolveSeed(store, sym)
		if err != nil {
			return toolErr(err), nil
		}
		edges, err := rank.FindReferences(store, id, "")
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(edges)
	})

	getNeighborhood := mcp.NewTool("get_neighborhood",
		mcp.WithDescription("Ranked neighborhood context around a symbol"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("repo:// URI, node id, symbol name, route (GET /api/x or /api/x), or a string constant's value; an ambiguous name returns ranked candidates to pick from")),
		mcp.WithNumber("depth", mcp.Description("Traversal depth (default 2)")),
		mcp.WithNumber("max_nodes", mcp.Description("Max nodes (default 32)")),
		mcp.WithNumber("budget", mcp.Description("Character budget (0 = unlimited)")),
		mcp.WithBoolean("explain", mcp.Description("Include per-family score breakdown")),
		mcp.WithBoolean("include_external", mcp.Description("List unresolved calls (builtins, library calls such as fetch or append) as hits; by default they are left out and the seed's direct ones are named in external")),
	)
	s.AddTool(getNeighborhood, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sym, err := req.RequireString("symbol")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		id, err := rank.ResolveSeed(store, sym)
		if err != nil {
			return toolErr(err), nil
		}
		depth := intArg(req, "depth", 2)
		maxNodes := intArg(req, "max_nodes", 32)
		budget := intArg(req, "budget", 0)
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
			return toolErr(err), nil
		}
		res.Warnings = mergeWarnings(openWarnings, append(res.Warnings, takeFedWarnings(store)...))
		return jsonResult(res)
	})

	coChanges := mcp.NewTool("co_changes",
		mcp.WithDescription("Top git co-change neighbors for a file or symbol. The explain field gives commit counts and the reasons files were left out (single-file or bulk commits, below min support, shallow clone)."),
		mcp.WithString("path", mcp.Required(), mcp.Description("repo:// URI, file path, or symbol")),
		mcp.WithNumber("limit", mcp.Description("Max results (default 20)")),
	)
	s.AddTool(coChanges, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		path, err := req.RequireString("path")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		limit := intArg(req, "limit", 20)
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		hits, err := rank.CoChanges(store, path, limit)
		if err != nil {
			return toolErr(err), nil
		}
		res := map[string]any{"path": path, "co_changes": hits, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))}
		if fileNode, err := rank.CoChangeFileNode(store, path); err == nil {
			res["explain"] = synapsegit.Explain(fileNode, len(hits))
		}
		return jsonResult(res)
	})

	hotPaths := mcp.NewTool("hot_paths",
		mcp.WithDescription("Runtime observed_calls hot paths for a symbol (Phase 3)"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("repo:// URI, node id, symbol name, route (GET /api/x or /api/x), or a string constant's value; an ambiguous name returns ranked candidates to pick from")),
		mcp.WithNumber("limit", mcp.Description("Max results (default 20)")),
	)
	s.AddTool(hotPaths, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sym, err := req.RequireString("symbol")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		limit := intArg(req, "limit", 20)
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		hits, err := rank.HotPaths(store, sym, limit)
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(map[string]any{"symbol": sym, "hot_paths": hits, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))})
	})

	docsForSymbol := mcp.NewTool("docs_for_symbol",
		mcp.WithDescription("Documentation tied to a symbol, route path or constant value: doc comments (source prop), Markdown linked at index time (edge), and Markdown that contains the path or value as text (text)"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("repo:// URI, node id, symbol name, route (GET /api/x or /api/x), or a string value such as orders.created; for a constant, Markdown quoting its value counts too; an ambiguous name returns ranked candidates to pick from")),
		mcp.WithNumber("limit", mcp.Description("Max results (default 20)")),
	)
	s.AddTool(docsForSymbol, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		sym, err := req.RequireString("symbol")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		limit := intArg(req, "limit", 20)
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		hits, err := rank.DocsForSymbolWithRoots(store, sym, opts.RootDir, opts.RepoRoots, limit)
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(map[string]any{"symbol": sym, "docs": hits, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))})
	})

	for _, tool := range []struct {
		name, desc string
		query      func(graph.Store, graph.NodeID, int, int) (rank.ImpactResult, error)
	}{
		{"affected", "Code that calls, triggers (sends an event to), references, inherits from or implements a symbol, grouped by file; every type on the walk includes its members, also those in Swift extensions; a use inside a nested function also counts for the function that defines it", rank.Affected},
		{"dependencies", "Code a symbol (and a type's members) calls, triggers (by sending an event), references, inherits from or implements, grouped by file; a function includes its nested functions and closures", rank.Dependencies},
	} {
		query := tool.query
		s.AddTool(mcp.NewTool(tool.name,
			mcp.WithDescription(tool.desc),
			mcp.WithString("symbol", mcp.Required(), mcp.Description("repo:// URI, node id, symbol name, route (GET /api/x or /api/x), or a string constant's value; an ambiguous name returns ranked candidates to pick from")),
			mcp.WithNumber("depth", mcp.Description("Hops to follow (default 1)")),
			mcp.WithNumber("limit", mcp.Description("Max files (default 100)")),
		), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			sym, err := req.RequireString("symbol")
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			store, openWarnings, closeFn, err := opts.acquireSession()
			if err != nil {
				return toolErr(err), nil
			}
			defer closeFn()
			seed, err := rank.ResolveSeed(store, sym)
			if err != nil {
				return toolErr(err), nil
			}
			res, err := query(store, seed, intArg(req, "depth", 1), intArg(req, "limit", 100))
			if err != nil {
				return toolErr(err), nil
			}
			res.Note = rank.SeedNote(store, sym, res)
			return jsonResult(map[string]any{"symbol": sym, "result": res, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))})
		})
	}

	shortestPath := mcp.NewTool("shortest_path",
		mcp.WithDescription("Fewest-hop calls/references/inherits chain from one symbol to another; a type target is reached at any of its members. Hops include contains steps from a type into its methods; each step carries its edge type"),
		mcp.WithString("from", mcp.Required(), mcp.Description("repo:// URI, node id, symbol name, route (GET /api/x or /api/x), or a string constant's value; an ambiguous name returns ranked candidates to pick from")),
		mcp.WithString("to", mcp.Required(), mcp.Description("repo:// URI, node id, symbol name, route (GET /api/x or /api/x), or a string constant's value; an ambiguous name returns ranked candidates to pick from")),
		mcp.WithNumber("max_hops", mcp.Description("Longest path to search (default 8)")),
	)
	s.AddTool(shortestPath, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		fromArg, err := req.RequireString("from")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		toArg, err := req.RequireString("to")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		from, err := rank.ResolveSeed(store, fromArg)
		if err != nil {
			return toolErr(err), nil
		}
		to, err := rank.ResolveSeed(store, toArg)
		if err != nil {
			return toolErr(err), nil
		}
		res, err := rank.ShortestPath(store, from, to, intArg(req, "max_hops", 8))
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(map[string]any{"path": res, "warnings": mergeWarnings(openWarnings, takeFedWarnings(store))})
	})

	searchGraph := mcp.NewTool("search_graph",
		mcp.WithDescription("Search graph nodes by id/name substring"),
		mcp.WithString("query", mcp.Required(), mcp.Description("Substring to match")),
		mcp.WithNumber("limit", mcp.Description("Max results (default 20)")),
	)
	s.AddTool(searchGraph, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q, err := req.RequireString("query")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		limit := intArg(req, "limit", 20)
		store, _, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		nodes, err := rank.Search(store, q, limit)
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(nodes)
	})

	resolveAPI := mcp.NewTool("resolve_api",
		mcp.WithDescription("Resolve a contract operation to providers and consumers across repos"),
		mcp.WithString("query", mcp.Required(), mcp.Description("repo:// URI, operation id, GET /path, or grpc method")),
	)
	s.AddTool(resolveAPI, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		q, err := req.RequireString("query")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		res, err := rank.ResolveAPI(store, q)
		if err != nil {
			return toolErr(err), nil
		}
		res.Warnings = mergeWarnings(openWarnings, takeFedWarnings(store))
		return jsonResult(res)
	})

	listProviders := mcp.NewTool("list_providers",
		mcp.WithDescription("List symbols that implement a contract operation"),
		mcp.WithString("operation", mcp.Required(), mcp.Description("repo:// URI, operation id, GET /path, or grpc method")),
	)
	s.AddTool(listProviders, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		opQuery, err := req.RequireString("operation")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		res, err := rank.ResolveAPI(store, opQuery)
		if err != nil {
			return toolErr(err), nil
		}
		payload := map[string]any{
			"operation": res.Operation,
			"repo_uri":  res.RepoURI,
			"providers": res.Providers,
			"warnings":  mergeWarnings(openWarnings, takeFedWarnings(store)),
		}
		return jsonResult(payload)
	})

	listConsumers := mcp.NewTool("list_consumers",
		mcp.WithDescription("List symbols that consume a contract operation"),
		mcp.WithString("operation", mcp.Required(), mcp.Description("repo:// URI, operation id, GET /path, or grpc method")),
	)
	s.AddTool(listConsumers, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		opQuery, err := req.RequireString("operation")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		store, openWarnings, closeFn, err := opts.acquireSession()
		if err != nil {
			return toolErr(err), nil
		}
		defer closeFn()
		res, err := rank.ResolveAPI(store, opQuery)
		if err != nil {
			return toolErr(err), nil
		}
		payload := map[string]any{
			"operation": res.Operation,
			"repo_uri":  res.RepoURI,
			"consumers": res.Consumers,
			"warnings":  mergeWarnings(openWarnings, takeFedWarnings(store)),
		}
		return jsonResult(payload)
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

func toolErr(err error) *mcp.CallToolResult {
	if errors.Is(err, graph.ErrNotFound) {
		return mcp.NewToolResultError(fmt.Sprintf("not found: %v", err))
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
