package index

import (
	"log/slog"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// Route operation props. Code routes are operation nodes like spec
// operations, marked source=code, so contract readers (resolve_api) see them.
const (
	PropOpSource    = "source"
	OpSourceCode    = "code"
	PropOpHandler   = "handler" // node ID of the function serving the route
	PropOpRoute     = "route"   // METHOD and path as declared in the route's file
	PropOpUnmounted = "unmounted"
	// PropOpTest marks a route in test, mock or fixture code ("1"), and
	// PropOpTestReason says why: "path" (parse.IsTestPath), "msw", or
	// "handler" (a mock-named handler function, parse.IsMockName).
	// The workspace binder does not use these routes as providers by default.
	PropOpTest       = "test"
	PropOpTestReason = "test_reason"
	maxMountDepth    = 4
	maxWrapperDepth  = 5
)

// resolveHTTP turns the parser's HTTP records into graph facts: one operation
// node per route at its full path (router prefixes and mounts composed across
// files), and on every caller the resolved client calls (http_clients), with
// calls through wrapper functions followed up to maxWrapperDepth levels. The
// workspace binder then matches clients to routes.
func (idx *Indexer) resolveHTTP(repo string, log *slog.Logger) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	files := map[string]bool{}
	modules := map[string]graph.Node{}
	byName := map[string][]graph.Node{}
	var oldRoutes []graph.NodeID
	var callers []graph.Node
	csTypes := newCSClientTypes(idx.store)
	err := idx.store.ForEachNode(func(n graph.Node) bool {
		switch n.Kind {
		case parse.KindFile:
			if n.Path != "" {
				files[n.Path] = true
			}
		case parse.KindModule:
			modules[n.Path] = n
		case parse.KindType:
			csTypes.add(n)
		case parse.KindFunction, parse.KindMethod:
			if n.Name != "" {
				byName[n.Name] = append(byName[n.Name], n)
			}
		case parse.KindOperation:
			if n.Props[PropOpSource] == OpSourceCode {
				oldRoutes = append(oldRoutes, n.ID)
			}
		}
		if n.Props[parse.PropHTTPCalls] != "" || n.Props[parse.PropHTTPClients] != "" || n.Props[parse.PropHTTPWrapperUnresolved] != "" {
			callers = append(callers, n)
		}
		return true
	})
	if err != nil {
		return err
	}
	for _, id := range oldRoutes {
		if err := idx.store.DeleteNode(id); err != nil && err != graph.ErrNotFound {
			return err
		}
	}

	routes := composeRoutes(modules, files)
	for _, r := range routes {
		if err := idx.putRoute(repo, r, modules, byName); err != nil {
			return err
		}
	}

	clients, err := idx.resolveClients(callers, byName, modules, csTypes)
	if err != nil {
		return err
	}
	log.Info("index resolved http", "routes", len(routes), "client_calls", clients)
	return nil
}

type routeDef struct {
	module    string
	method    string
	path      string
	local     string // the path as declared, before mount prefixes
	handler   string
	line      int
	unmounted bool
	// testReason is non-empty for a route in test or mock code ("path", "msw").
	testReason string
}

// routeTestReason says why a route in module p is test or mock code: a
// mock-library tag on its record, else a test, mock or fixture path.
func routeTestReason(p, tag string) string {
	if tag == parse.RouteTagMSW {
		return "msw"
	}
	if parse.IsTestPath(p) {
		return "path"
	}
	return ""
}

type mountRef struct {
	from   string // module path of the mounting file
	router string // the mounting router's variable
	prefix string
}

type routerKey struct{ module, name string }

// composeRoutes resolves each route to its full path(s): the path given at
// the route, the router's own prefix, and the prefixes of every mount that
// reaches the router, followed through imported router modules.
func composeRoutes(modules map[string]graph.Node, files map[string]bool) []routeDef {
	routers := map[routerKey]string{}
	kinds := map[routerKey]string{}
	exported := map[string]string{}
	routerCount := map[string]int{}
	paths := make([]string, 0, len(modules))
	for p := range modules {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	// Ruby app classes ("::Api::App") are one router repo-wide, whichever
	// file declares, reopens, mounts or adds controllers to them.
	var rubyApps []string
	for _, p := range paths {
		for _, rec := range parse.DecodeRecords(modules[p].Props[parse.PropHTTPRouters]) {
			if len(rec) > 0 && strings.HasPrefix(rec[0], parse.RubyRouterPrefix) {
				rubyApps = append(rubyApps, rec[0])
			}
		}
	}
	key := func(mod, name string) routerKey {
		if strings.HasPrefix(name, parse.RubyRouterPrefix) {
			return routerKey{"", resolveRubyConst(name, rubyApps)}
		}
		return routerKey{mod, name}
	}
	for _, p := range paths {
		for _, rec := range parse.DecodeRecords(modules[p].Props[parse.PropHTTPRouters]) {
			if len(rec) < 3 {
				continue
			}
			k := key(p, rec[0])
			if k.module == "" {
				if routers[k] == "" {
					routers[k] = rec[1]
				}
				kinds[k] = "app"
				continue
			}
			routers[k] = rec[1]
			if len(rec) > 3 {
				kinds[k] = rec[3]
			}
			routerCount[p]++
			if rec[2] == "1" {
				exported[p] = rec[0]
			}
		}
	}
	exportedRouter := func(mod string) string {
		if r, ok := exported[mod]; ok {
			return r
		}
		if routerCount[mod] == 1 {
			for k := range routers {
				if k.module == mod {
					return k.name
				}
			}
		}
		return ""
	}

	into := map[routerKey][]mountRef{}
	for _, p := range paths {
		for _, rec := range parse.DecodeRecords(modules[p].Props[parse.PropHTTPMounts]) {
			if len(rec) < 4 {
				continue
			}
			prefix, recv, target, specs := rec[0], rec[1], rec[2], parse.SplitTokens(rec[3])
			if strings.HasPrefix(target, parse.RubyRouterPrefix) {
				k := key("", target)
				into[k] = append(into[k], mountRef{from: p, router: recv, prefix: prefix})
				continue
			}
			targetMod := p
			if len(specs) > 0 {
				targetMod = ""
				for _, spec := range specs {
					if t, ok := resolveImportPath(p, spec, files); ok {
						targetMod = t
						break
					}
				}
				if targetMod == "" {
					continue
				}
			}
			if target == "" {
				target = exportedRouter(targetMod)
			}
			if target == "" {
				continue
			}
			targetMod, target = followReexports(modules, files, targetMod, target, routers)
			k := routerKey{targetMod, target}
			into[k] = append(into[k], mountRef{from: p, router: recv, prefix: prefix})
		}
	}

	var prefixes func(k routerKey, depth int, seen map[routerKey]bool) []string
	prefixes = func(k routerKey, depth int, seen map[routerKey]bool) []string {
		local := routers[k]
		ms := into[k]
		if len(ms) == 0 || depth >= maxMountDepth || seen[k] {
			return []string{local}
		}
		seen[k] = true
		defer delete(seen, k)
		var out []string
		for _, m := range ms {
			for _, pp := range prefixes(key(m.from, m.router), depth+1, seen) {
				out = append(out, pp+m.prefix+local)
			}
		}
		return out
	}

	var out []routeDef
	seen := map[string]int{} // key -> index in out
	add := func(r routeDef) {
		key := r.module + "\x00" + r.method + "\x00" + r.path
		if i, ok := seen[key]; ok {
			// A real route and a mock of it in one file: the real one wins.
			if out[i].testReason != "" && r.testReason == "" {
				out[i] = r
			}
			return
		}
		seen[key] = len(out)
		out = append(out, r)
	}
	for _, p := range paths {
		for _, rec := range parse.DecodeRecords(modules[p].Props[parse.PropHTTPRoutes]) {
			if len(rec) < 5 {
				continue
			}
			line, _ := strconv.Atoi(rec[4])
			k := key(p, rec[2])
			// A router nothing mounts (or whose mount was not resolved) has an
			// unknown prefix: its routes are kept but never matched.
			unmounted := len(into[k]) == 0 && (kinds[k] == "router" || kinds[k] == "" && strings.Contains(strings.ToLower(rec[2]), "router"))
			tag := ""
			if len(rec) > 5 {
				tag = rec[5]
			}
			testReason := routeTestReason(p, tag)
			for _, pre := range prefixes(k, 0, map[routerKey]bool{}) {
				add(routeDef{module: p, method: rec[0], path: parse.NormalizeHTTPPath(pre + "/" + rec[1]), local: parse.NormalizeHTTPPath(rec[1]), handler: rec[3], line: line, unmounted: unmounted, testReason: testReason})
			}
		}
		if methods := modules[p].Props[parse.PropNextRoute]; methods != "" {
			if rp, ok := nextRoutePath(p); ok {
				for _, m := range strings.Split(methods, ",") {
					if m == "default" {
						if !strings.Contains(p, "pages/") {
							continue
						}
						m = parse.AnyMethod
					}
					add(routeDef{module: p, method: m, path: rp, local: rp, handler: m, testReason: routeTestReason(p, "")})
				}
			}
		}
	}
	for _, r := range csConventionalRoutes(modules, paths) {
		add(r)
	}
	return out
}

// resolveRubyConst finds the app class a Ruby constant reference names: the
// class of that exact name, else the only one it is a suffix of (`App`
// inside `module Api` is ::Api::App). An unknown name stays as written.
func resolveRubyConst(name string, apps []string) string {
	match := ""
	for _, a := range apps {
		if a == name {
			return a
		}
		if strings.HasSuffix(a, "::"+strings.TrimPrefix(name, parse.RubyRouterPrefix)) {
			if match != "" && match != a {
				return name
			}
			match = a
		}
	}
	if match != "" {
		return match
	}
	return name
}

// nextRoutePath maps a Next.js route file to its URL path:
// src/app/api/users/[id]/route.ts -> /api/users/{}, pages/api/x.ts -> /api/x.
// Route groups (folder) and parallel-route slots (@folder) are dropped.
func nextRoutePath(file string) (string, bool) {
	segs := strings.Split(file, "/")
	base := segs[len(segs)-1]
	stem := strings.TrimSuffix(base, path.Ext(base))
	for i := len(segs) - 2; i >= 0; i-- {
		switch {
		case segs[i] == "app" && stem == "route":
			return nextSegments(segs[i+1 : len(segs)-1]), true
		case segs[i] == "pages" && i+1 < len(segs)-1 && segs[i+1] == "api":
			parts := append([]string{}, segs[i+1:len(segs)-1]...)
			if stem != "index" {
				parts = append(parts, stem)
			}
			return nextSegments(parts), true
		}
	}
	return "", false
}

func nextSegments(parts []string) string {
	var keep []string
	for _, s := range parts {
		if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") || strings.HasPrefix(s, "@") {
			continue
		}
		keep = append(keep, s)
	}
	return parse.NormalizeHTTPPath("/" + strings.Join(keep, "/"))
}

func (idx *Indexer) putRoute(repo string, r routeDef, modules map[string]graph.Node, byName map[string][]graph.Node) error {
	name := r.method + " " + r.path
	id := graph.NodeID("operation:" + r.module + "#" + name)
	props := map[string]string{
		"method":     r.method,
		"path":       r.path,
		PropOpSource: OpSourceCode,
		// One declared route mounted at several prefixes shares this key.
		PropOpRoute: r.method + " " + r.local,
	}
	if r.unmounted {
		props[PropOpUnmounted] = "1"
	}
	testReason := r.testReason
	if testReason == "" && r.handler != "" && parse.IsMockName(r.handler) {
		testReason = "handler" // def mock_suggest(): a mock in non-test code
	}
	if testReason != "" {
		props[PropOpTest] = "1"
		props[PropOpTestReason] = testReason
	}
	if r.line > 0 {
		props["start_line"] = strconv.Itoa(r.line)
		props["end_line"] = strconv.Itoa(r.line)
	}
	imports, err := idx.store.OutEdges(graph.NodeID("module:"+r.module), parse.EdgeImports)
	if err != nil {
		return err
	}
	imported := map[string]bool{}
	for _, e := range imports {
		if p, ok := strings.CutPrefix(string(e.To), "module:"); ok {
			imported[p] = true
		}
	}
	if h := routeHandler(r, modules, byName, imported); h != "" {
		props[PropOpHandler] = string(h)
	}
	if canonical, ok, err := uri.Assign(repo, r.module, parse.KindOperation, name, string(id)); err == nil && ok {
		props[uri.PropKey] = canonical
	}
	if err := idx.store.PutNode(graph.Node{ID: id, Kind: parse.KindOperation, Name: name, Path: r.module, Props: props}); err != nil {
		return err
	}
	return idx.store.PutEdge(graph.Edge{
		From: graph.NodeID("file:" + r.module), To: id, Type: parse.EdgeContains,
		Props: map[string]string{parse.PropProvenance: parse.ProvenanceExtracted},
	})
}

// routeHandler is the function serving a route: a function or method of
// that name in the route's file, else the only declaration of that name in
// a file the route's file imports, else the route file's module (an inline
// callback, or a handler that cannot be placed).
func routeHandler(r routeDef, modules map[string]graph.Node, byName map[string][]graph.Node, imported map[string]bool) graph.NodeID {
	if strings.HasSuffix(r.module, ".rb") && strings.Contains(r.handler, "#") {
		if id := railsAction(r.handler, byName); id != "" {
			return id
		}
	} else if r.handler != "" {
		var local, viaImport []graph.Node
		for _, n := range byName[r.handler] {
			switch {
			case n.Path == r.module:
				local = append(local, n)
			case imported[n.Path]:
				viaImport = append(viaImport, n)
			}
		}
		if len(local) == 1 {
			return local[0].ID
		}
		if len(local) == 0 && len(viaImport) == 1 {
			return viaImport[0].ID
		}
	}
	if m, ok := modules[r.module]; ok {
		return m.ID
	}
	return ""
}

// railsAction resolves a Rails route target ("admin/photos#index") to the
// controller method `index` of Admin::PhotosController, as Rails would:
//   - a class declared with its full name (`class Admin::PhotosController`,
//     or `class PhotosController` for "photos#index") outside a
//     controllers/ tree, or
//   - a class of the full or the short name (`module Admin; class
//     PhotosController`, where the receiver is only PhotosController) in the
//     autoload file controllers/admin/photos_controller.rb.
//
// A class with only the short name in another file, or under another module,
// is not the target: "orders#index" is not Api::V1::OrdersController, and
// "admin/photos#index" is not a root PhotosController. When the rules leave
// more than one method, the one in the autoload file wins, else nothing.
func railsAction(handler string, byName map[string][]graph.Node) graph.NodeID {
	ctrl, action, _ := strings.Cut(handler, "#")
	if ctrl == "" || action == "" {
		return ""
	}
	parts := strings.Split(ctrl, "/")
	var cls []string
	for _, p := range parts {
		cls = append(cls, rubyCamelize(p))
	}
	short := cls[len(cls)-1] + "Controller"
	full := strings.Join(append(cls[:len(cls)-1], short), "::")
	file := "controllers/" + ctrl + "_controller.rb"
	var inFile, elsewhere []graph.Node
	for _, n := range byName[action] {
		if n.Kind != parse.KindMethod || !strings.HasSuffix(n.Path, ".rb") {
			continue
		}
		recv := strings.TrimSuffix(strings.TrimPrefix(string(n.ID), "method:"+n.Path+"#"), "."+action)
		if recv != full && recv != short {
			continue
		}
		switch {
		case n.Path == file || strings.HasSuffix(n.Path, "/"+file):
			inFile = append(inFile, n)
		case recv == full && !strings.HasPrefix(n.Path, "controllers/") && !strings.Contains(n.Path, "/controllers/"):
			elsewhere = append(elsewhere, n)
		}
	}
	switch {
	case len(inFile) == 1:
		return inFile[0].ID
	case len(inFile) == 0 && len(elsewhere) == 1:
		return elsewhere[0].ID
	}
	return ""
}

// rubyCamelize is Rails' camelize for one path segment: admin_users ->
// AdminUsers.
func rubyCamelize(s string) string {
	var sb strings.Builder
	for _, part := range strings.Split(s, "_") {
		if part != "" {
			sb.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return sb.String()
}

type httpWrapper struct {
	arg    int
	method string
	// methodArg is the parameter that gives the HTTP method (C#), or -1.
	methodArg int
	tokens    []string
}

// callMethod is the HTTP method of a call to wrapper w, and the caller's own
// parameter that gives it (or -1). hint is the method the call's name or
// options suggest. In C# the request itself decides: a verb the call passes,
// then the verb the wrapper's request uses, and only then the name. In other
// languages hint comes first, because an explicit method option is in it.
func (w httpWrapper) callMethod(cs bool, callee, hint string, verbs parse.VerbArgs) (method string, param int) {
	if !cs {
		if hint == parse.AnyMethod {
			hint = w.method
		}
		return hint, -1
	}
	if w.methodArg >= 0 {
		// The name of a method that takes the verb says nothing about it.
		if p, ok := verbs.Param(w.methodArg); ok {
			return parse.AnyMethod, p
		}
		if v := verbs[w.methodArg]; v != "" {
			return v, -1
		}
		return parse.AnyMethod, -1
	}
	if w.method != parse.AnyMethod {
		return w.method, -1
	}
	if hint == parse.AnyMethod {
		hint = parse.VerbInName(callee[strings.LastIndexByte(callee, '.')+1:])
	}
	return hint, -1
}

// merge adds another request that the same C# method sends to the same
// parameter's path. When the two differ in HTTP method, neither is known to
// be the one a call sends.
func (w httpWrapper) merge(o httpWrapper) httpWrapper {
	if w.arg == o.arg && (w.method != o.method || w.methodArg != o.methodArg) {
		w.method, w.methodArg = parse.AnyMethod, -1
	}
	return w
}

func isCSharp(path string) bool { return strings.HasSuffix(strings.ToLower(path), ".cs") }

// resolveClients writes each caller's resolved client calls: direct calls as
// recorded, and calls into wrapper functions with the wrapper's base tokens
// and method. Wrappers of wrappers (get(path) -> request('GET', path) ->
// fetch) are found by a bounded fixed point. Calls that may go through a
// wrapper and became no client call are kept with the reason
// (PropHTTPWrapperUnresolved).
func (idx *Indexer) resolveClients(callers []graph.Node, byName map[string][]graph.Node, modules map[string]graph.Node, csTypes *csClientTypes) (int, error) {
	byID := map[graph.NodeID]graph.Node{}
	for _, list := range byName {
		for _, n := range list {
			byID[n.ID] = n
		}
	}
	callEdges := map[graph.NodeID][]graph.Edge{}
	callsOf := func(id graph.NodeID) ([]graph.Edge, error) {
		if edges, ok := callEdges[id]; ok {
			return edges, nil
		}
		edges, err := idx.store.OutEdges(id, parse.EdgeCalls)
		if err != nil {
			return nil, err
		}
		callEdges[id] = edges
		return edges, nil
	}
	// helperEnv is the env vars a function reads, or the functions it calls
	// read, two calls deep (requireBase() -> getBase() -> process.env.X).
	var helperEnv func(id graph.NodeID, depth int) ([]string, error)
	helperEnv = func(id graph.NodeID, depth int) ([]string, error) {
		n, ok := byID[id]
		if !ok {
			return nil, nil
		}
		var out []string
		if env := n.Props[parse.PropEnvReads]; env != "" {
			out = strings.Split(env, ",")
		}
		if depth == 0 {
			return out, nil
		}
		edges, err := callsOf(id)
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			env, err := helperEnv(e.To, depth-1)
			if err != nil {
				return nil, err
			}
			out = unionTokens(out, env)
		}
		return out, nil
	}
	// expand adds, for a token naming a function the declaration calls
	// (GETBACKENDURL from getBackendUrl()), the env vars that function reads.
	// Calls are followed by edge, from the declaration and from its file's
	// module (a client created at module level), so two same-named helpers
	// in different files never mix.
	expand := func(owner graph.NodeID, path string, tokens []string) ([]string, error) {
		out := tokens
		for _, from := range []graph.NodeID{owner, graph.NodeID("module:" + path)} {
			edges, err := callsOf(from)
			if err != nil {
				return nil, err
			}
			for _, e := range edges {
				name := strings.ToUpper(memberName(e.To))
				for _, t := range tokens {
					if t != name {
						continue
					}
					env, err := helperEnv(e.To, 2)
					if err != nil {
						return nil, err
					}
					out = unionTokens(out, env)
				}
			}
		}
		return out, nil
	}

	wrappers := map[graph.NodeID]httpWrapper{}
	for _, list := range byName {
		for _, n := range list {
			for _, rec := range parse.DecodeRecords(n.Props[parse.PropHTTPWrapper]) {
				if len(rec) < 3 {
					continue
				}
				arg, err := strconv.Atoi(rec[0])
				if err != nil {
					continue
				}
				w := httpWrapper{arg: arg, method: rec[1], methodArg: -1}
				if len(rec) > 3 {
					if w.methodArg, err = strconv.Atoi(rec[3]); err != nil {
						w.methodArg = -1
					}
				}
				if prev, ok := wrappers[n.ID]; ok {
					if isCSharp(n.Path) {
						wrappers[n.ID] = prev.merge(w)
					}
				} else {
					tokens, err := expand(n.ID, n.Path, parse.SplitTokens(rec[2]))
					if err != nil {
						return 0, err
					}
					w.tokens = tokens
					wrappers[n.ID] = w
				}
			}
		}
	}

	targets := map[graph.NodeID][]graph.Edge{}
	calleesOf := func(caller graph.NodeID, callee string) ([]graph.NodeID, error) {
		edges, ok := targets[caller]
		if !ok {
			var err error
			edges, err = idx.store.OutEdges(caller, parse.EdgeCalls)
			if err != nil {
				return nil, err
			}
			targets[caller] = edges
		}
		last := callee
		if i := strings.LastIndex(callee, "."); i >= 0 {
			last = callee[i+1:]
		}
		var out []graph.NodeID
		for _, e := range edges {
			if strings.HasPrefix(string(e.To), "func:") || strings.HasPrefix(string(e.To), "method:") {
				if memberName(e.To) == last {
					out = append(out, e.To)
				}
			}
		}
		return out, nil
	}

	constRefs := map[graph.NodeID]constValues{}
	constRefsOf := func(id graph.NodeID) (constValues, error) {
		if v, ok := constRefs[id]; ok {
			return v, nil
		}
		edges, err := idx.store.OutEdges(id, parse.EdgeReferences)
		if err != nil {
			return nil, err
		}
		var out constValues
		for _, e := range edges {
			if !strings.HasPrefix(string(e.To), "const:") {
				continue
			}
			n, err := idx.store.GetNode(e.To)
			if err != nil {
				continue
			}
			out = append(out, n)
		}
		constRefs[id] = out
		return out, nil
	}

	// urlScope resolves the constants and helper methods named in a URL
	// template of method id: constants by reference edge, helpers by call
	// edge. A store error is kept in scopeErr.
	var scopeErr error
	var urlScope func(id graph.NodeID) parse.URLScope
	urlScope = func(id graph.NodeID) parse.URLScope {
		return parse.URLScope{
			Const: func(ref string) (string, bool) {
				refs, err := constRefsOf(id)
				if err != nil {
					scopeErr = err
					return "", false
				}
				return refs.value(ref)
			},
			Helpers: func(name string, args int) []parse.URLHelper {
				ids, err := calleesOf(id, name)
				if err != nil {
					scopeErr = err
					return nil
				}
				var out []parse.URLHelper
				for _, h := range urlHelpers(byID[id], name, args, ids, byID) {
					out = append(out, parse.URLHelper{Template: h.template, Scope: urlScope(h.id)})
				}
				return out
			},
		}
	}

	type callRec struct {
		kind, callee, method, tail string
		arg, param, line           int
		tokens                     []string
		helperURL                  bool // the URL calls a helper method
		verbs                      parse.VerbArgs
	}
	// A wrapper record of a call that is settled as an HttpClient call says
	// the same call again.
	type callKey struct{ callee, tail, param, line string }
	recsOf := map[graph.NodeID][]callRec{}
	settledLines := map[graph.NodeID][]string{}
	for _, c := range callers {
		settled := map[callKey]bool{}
		var maybeWrapper *httpWrapper
		recs := parse.DecodeRecords(c.Props[parse.PropHTTPCalls])
		members := make([]csClientMember, len(recs))
		for i, f := range recs {
			if len(f) < 8 || f[0] != parse.HTTPCallMaybe {
				continue
			}
			m, ok, err := csTypes.receiver(c, f[2], func(name string) ([]graph.Node, error) {
				ids, err := calleesOf(c.ID, name)
				var out []graph.Node
				for _, id := range ids {
					out = append(out, byID[id])
				}
				return out, err
			})
			if err != nil {
				return 0, err
			}
			if ok {
				members[i] = m
				settled[callKey{f[1], f[5], f[6], f[7]}] = true
				settledLines[c.ID] = append(settledLines[c.ID], f[7])
			}
		}
		for i, f := range recs {
			if len(f) < 8 || (f[0] == parse.HTTPCallMaybe || f[0] == "wrapper") && settled[callKey{f[1], f[5], f[6], f[7]}] != (f[0] == parse.HTTPCallMaybe) {
				continue
			}
			tokens, err := expand(c.ID, c.Path, parse.SplitTokens(f[4]))
			if err != nil {
				return 0, err
			}
			r := callRec{kind: f[0], callee: f[1], method: f[3], tokens: tokens, tail: f[5], param: -1}
			if len(f) > 10 && f[0] == "wrapper" {
				r.verbs = parse.DecodeVerbArgs(f[10])
			}
			if len(f) >= 10 && f[9] != "" {
				// A URL built from constants in other files or by helper
				// methods: fill them in from the constants the caller
				// references and the methods it calls.
				r.helperURL = parse.HasHelperCall(f[9])
				base := parse.SplitTokens(f[8])
				ttokens, tail, ok := parse.FillURLTemplate(f[9], len(base) > 0, urlScope(c.ID))
				if scopeErr != nil {
					return 0, scopeErr
				}
				if ok {
					ctokens, err := expand(c.ID, c.Path, unionTokens(base, ttokens))
					if err != nil {
						return 0, err
					}
					r.tokens, r.tail = ctokens, tail
				}
			}
			r.arg, _ = strconv.Atoi(f[2])
			if f[6] != "" {
				r.param, _ = strconv.Atoi(f[6])
			}
			r.line, _ = strconv.Atoi(f[7])
			if r.kind == parse.HTTPCallMaybe {
				r.kind = "direct"
				if r.param < 0 {
					r.tokens, r.tail = members[i].applyBase(r.tokens, r.tail)
				} else {
					r.tokens = members[i].wrapperTokens(r.tokens)
					w := httpWrapper{arg: r.param, method: r.method, methodArg: -1, tokens: r.tokens}
					if len(f) > 10 {
						if w.methodArg, err = strconv.Atoi(f[10]); err != nil {
							w.methodArg = -1
						}
					}
					if maybeWrapper != nil {
						w = maybeWrapper.merge(w)
					}
					maybeWrapper = &w
					continue
				}
			}
			recsOf[c.ID] = append(recsOf[c.ID], r)
		}
		if _, ok := wrappers[c.ID]; !ok && maybeWrapper != nil {
			wrappers[c.ID] = *maybeWrapper
		}
	}

	typed, err := idx.typedClientBases()
	if err != nil {
		return 0, err
	}
	if len(typed) > 0 {
		for id, recs := range recsOf {
			for i := range recs {
				recs[i].tokens, recs[i].tail = applyTypedClientBase(typed, recs[i].tokens, recs[i].tail)
			}
			recsOf[id] = recs
		}
	}

	// throughWrapper is the request call r of c sends through the wrappers it
	// reaches, with c's parameters in arg and methodArg, or nil when it
	// reaches none that takes a path in that argument. A C# call that may
	// reach several (overloads) has their common method, if any; in other
	// languages the first one counts.
	throughWrapper := func(c graph.Node, r callRec, callees []graph.NodeID) *httpWrapper {
		cs := isCSharp(c.Path)
		var found *httpWrapper
		for _, id := range callees {
			wr, ok := wrappers[id]
			if !ok || wr.arg != r.arg || r.param >= 0 && id == c.ID {
				continue
			}
			method, methodArg := wr.callMethod(cs, r.callee, r.method, r.verbs)
			next := httpWrapper{arg: r.param, method: method, methodArg: methodArg, tokens: unionTokens(wr.tokens, r.tokens)}
			if found != nil {
				next = found.merge(next)
			}
			found = &next
			if !cs {
				break
			}
		}
		return found
	}

	// own are the wrappers that send a request themselves. The others pass
	// their path on to a wrapper. In C# each round reads a method's calls
	// again, so two that send different verbs leave the verb unknown
	// whatever order their targets are found in.
	own := make(map[graph.NodeID]bool, len(wrappers))
	for id := range wrappers {
		own[id] = true
	}
	for round := 0; round < maxWrapperDepth; round++ {
		changed := false
		for _, c := range callers {
			cs := isCSharp(c.Path)
			prev, done := wrappers[c.ID]
			if done && (!cs || own[c.ID]) {
				continue
			}
			var found *httpWrapper
			for _, r := range recsOf[c.ID] {
				if r.kind != "wrapper" || r.param < 0 {
					continue
				}
				ws, err := calleesOf(c.ID, r.callee)
				if err != nil {
					return 0, err
				}
				next := throughWrapper(c, r, ws)
				if next == nil {
					continue
				}
				if found != nil {
					*next = found.merge(*next)
				}
				found = next
				if !cs {
					break
				}
			}
			if found == nil || done && found.arg == prev.arg && found.method == prev.method && found.methodArg == prev.methodArg {
				continue
			}
			wrappers[c.ID] = *found
			changed = true
		}
		if !changed {
			break
		}
	}

	routeLines := map[string]map[int]bool{} // module path -> lines that declare a route
	declaresRoute := func(path string, line int) bool {
		lines, ok := routeLines[path]
		if !ok {
			lines = map[int]bool{}
			for _, rec := range parse.DecodeRecords(modules[path].Props[parse.PropHTTPRoutes]) {
				if len(rec) >= 5 {
					n, _ := strconv.Atoi(rec[4])
					lines[n] = true
				}
			}
			routeLines[path] = lines
		}
		return lines[line]
	}

	total := 0
	for _, c := range callers {
		var out, unresolved []string
		for _, r := range recsOf[c.ID] {
			unresolvedAs := func(reason string) {
				if declaresRoute(c.Path, r.line) {
					reason = parse.WrapperRouteDeclaration
				}
				unresolved = append(unresolved, parse.EncodeRecord(r.callee, strconv.Itoa(r.arg), r.method, r.tail, strconv.Itoa(r.line), reason))
			}
			if r.tail == "" {
				// A parameter passed on is a link in a wrapper chain, and a
				// URL that is only a helper's result may be any string
				// (Label(Name())): neither is a known request.
				if r.kind == "wrapper" && r.param < 0 && !r.helperURL {
					unresolvedAs(parse.WrapperURLUnresolved)
				}
				continue
			}
			switch r.kind {
			case "direct":
				out = append(out, parse.EncodeRecord(r.method, parse.JoinTokens(r.tokens), r.tail, strconv.Itoa(r.line)))
			case "wrapper":
				ws, err := calleesOf(c.ID, r.callee)
				if err != nil {
					return 0, err
				}
				via := throughWrapper(c, r, ws)
				if via != nil {
					out = append(out, parse.EncodeRecord(via.method, parse.JoinTokens(via.tokens), r.tail, strconv.Itoa(r.line)))
				}
				// An unresolved receiver (clients.insights.get('/x')) whose
				// method is an HTTP verb is still a likely request.
				if via == nil && isVerbCallee(r.callee) {
					out = append(out, parse.EncodeRecord(r.method, parse.JoinTokens(r.tokens), r.tail, strconv.Itoa(r.line)))
				} else if via == nil {
					unresolvedAs(wrapperReason(r.callee, ws, wrappers, byName))
				}
			}
		}
		sort.Strings(out)
		out = dedupStrings(out)
		joined := strings.Join(out, ",")
		sort.Strings(unresolved)
		joinedUnresolved := strings.Join(unresolved, ",")
		sort.Strings(settledLines[c.ID])
		settled := strings.Join(dedupStrings(settledLines[c.ID]), ",")
		if joined == c.Props[parse.PropHTTPClients] && joinedUnresolved == c.Props[parse.PropHTTPWrapperUnresolved] && settled == c.Props[parse.PropHTTPSettled] {
			total += len(out)
			continue
		}
		n, err := idx.store.GetNode(c.ID)
		if err != nil {
			continue
		}
		if n.Props == nil {
			n.Props = map[string]string{}
		}
		setOrDelete(n.Props, parse.PropHTTPClients, joined)
		setOrDelete(n.Props, parse.PropHTTPWrapperUnresolved, joinedUnresolved)
		setOrDelete(n.Props, parse.PropHTTPSettled, settled)
		if err := idx.store.PutNode(n); err != nil {
			return 0, err
		}
		total += len(out)
	}
	return total, nil
}

// wrapperReason says why a call to callee, whose calls edges reach callees,
// went through no known wrapper.
func wrapperReason(callee string, callees []graph.NodeID, wrappers map[graph.NodeID]httpWrapper, byName map[string][]graph.Node) string {
	for _, id := range callees {
		if _, ok := wrappers[id]; ok {
			return parse.WrapperOtherArgument
		}
	}
	if len(callees) > 0 {
		return parse.WrapperNoRequest
	}
	if len(byName[callee[strings.LastIndex(callee, ".")+1:]]) > 0 {
		return parse.WrapperCallUnresolved
	}
	return parse.WrapperNotDeclared
}

func setOrDelete(props map[string]string, key, val string) {
	if val == "" {
		delete(props, key)
	} else {
		props[key] = val
	}
}

type urlHelper struct {
	id       graph.NodeID
	template string
}

// urlHelpers are the methods among a caller's callees that its call to name
// with args arguments may reach, or nil when one of them has no readable
// PropURLHelper. Overloads that can't take that many arguments, methods with
// no body (their implementations are callees too) and, for a caller outside
// test code, test doubles are skipped. A static call (Routes.Items) keeps
// only methods of that type when there are any.
func urlHelpers(caller graph.Node, name string, args int, callees []graph.NodeID, byID map[graph.NodeID]graph.Node) []urlHelper {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		var own []graph.NodeID
		for _, id := range callees {
			if methodReceiver(byID[id]) == name[:i] {
				own = append(own, id)
			}
		}
		if len(own) > 0 {
			callees = own
		}
	}
	var out []urlHelper
	for _, id := range callees {
		n := byID[id]
		if parse.IsTestPath(n.Path) && !parse.IsTestPath(caller.Path) {
			continue
		}
		recs := parse.DecodeRecords(n.Props[parse.PropURLHelper])
		if len(recs) == 1 && recs[0][0] == parse.URLHelperNoBody {
			continue
		}
		if len(recs) != 1 || len(recs[0]) < 3 {
			return nil
		}
		required, err1 := strconv.Atoi(recs[0][0])
		total, err2 := strconv.Atoi(recs[0][1])
		if err1 != nil || err2 != nil {
			return nil
		}
		if args < required || args > total {
			continue
		}
		out = append(out, urlHelper{id: id, template: recs[0][2]})
	}
	return out
}

// constValues are the constants a caller references (resolved edges, so the
// file's usings and the qualifier already picked them).
type constValues []graph.Node

// value is the string value of the one referenced constant named ref:
// Routes.ItemsBase matches container Routes and name ItemsBase (a longer
// qualifier is matched by its last part), a bare ItemsBase by name.
func (cv constValues) value(ref string) (string, bool) {
	qualifier, name := "", ref
	if i := strings.LastIndexByte(ref, '.'); i >= 0 {
		qualifier, name = ref[:i], ref[i+1:]
		if j := strings.LastIndexByte(qualifier, '.'); j >= 0 {
			qualifier = qualifier[j+1:]
		}
	}
	var hit []graph.Node
	for _, n := range cv {
		if n.Name != name || qualifier != "" && n.Props[parse.PropConstContainer] != qualifier {
			continue
		}
		if _, ok := n.Props[parse.PropConstValue]; ok {
			hit = append(hit, n)
		}
	}
	if len(hit) != 1 {
		return "", false
	}
	return hit[0].Props[parse.PropConstValue], true
}

// memberName is the declared name in a func:/method: node ID (Type.m -> m).
func memberName(id graph.NodeID) string {
	s := string(id)
	if i := strings.Index(s, "#"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.Index(s, "("); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "."); i >= 0 {
		s = s[i+1:]
	}
	return s
}

func isVerbCallee(callee string) bool {
	i := strings.LastIndex(callee, ".")
	if i < 0 {
		return false
	}
	switch callee[i+1:] {
	case "get", "post", "put", "patch", "delete":
		return true
	}
	return false
}

func unionTokens(a, b []string) []string {
	out := append(append([]string{}, a...), b...)
	sort.Strings(out)
	return dedupStrings(out)
}

func dedupStrings(in []string) []string {
	out := in[:0]
	for i, s := range in {
		if i == 0 || s != in[i-1] {
			out = append(out, s)
		}
	}
	return out
}

// followReexports follows a mounted name that a package only re-exports
// (`from .users import router as users_router` in __init__.py) to the module
// that creates the router.
func followReexports(modules map[string]graph.Node, files map[string]bool, mod, name string, routers map[routerKey]string) (string, string) {
	for hop := 0; hop < 3; hop++ {
		if _, ok := routers[routerKey{mod, name}]; ok {
			return mod, name
		}
		next := ""
		nextName := ""
		for _, rec := range parse.DecodeRecords(modules[mod].Props[parse.PropHTTPImports]) {
			if len(rec) < 3 || rec[0] != name {
				continue
			}
			for _, spec := range parse.SplitTokens(rec[2]) {
				if t, ok := resolveImportPath(mod, spec, files); ok && t != mod {
					next, nextName = t, rec[1]
					break
				}
			}
		}
		if next == "" {
			return mod, name
		}
		mod, name = next, nextName
	}
	return mod, name
}

// typedClientBases reads the literal BaseAddress of each C# typed client
// registered in this repo (AddHttpClient<T>(c => c.BaseAddress = ...)), by
// TypedClientToken. A class registered with two different bases is left out.
func (idx *Indexer) typedClientBases() (map[string]string, error) {
	out := map[string]string{}
	clash := map[string]bool{}
	err := idx.store.ForEachNode(func(n graph.Node) bool {
		if n.Kind != parse.KindModule {
			return true
		}
		for _, rec := range parse.DecodeRecords(n.Props[parse.PropHTTPTypedBases]) {
			if len(rec) < 2 || rec[0] == "" {
				continue
			}
			tok := parse.TypedClientToken(rec[0])
			if prev, ok := out[tok]; ok && prev != rec[1] {
				clash[tok] = true
			}
			out[tok] = rec[1]
		}
		return true
	})
	for tok := range clash {
		delete(out, tok)
	}
	return out, err
}

// applyTypedClientBase swaps a typed client's TypedClientToken for what its
// registered base says: an absolute base (`https+http://ordering-api`, an
// Aspire service reference) becomes AbsoluteURLToken plus the host's
// HostToken, and its path goes before the call's tail; any other base drops
// the token.
func applyTypedClientBase(typed map[string]string, tokens []string, tail string) ([]string, string) {
	var out []string
	base := ""
	rooted := false
	for _, t := range tokens {
		if t == parse.TypedClientRootedToken {
			rooted = true
			continue
		}
		if strings.HasPrefix(t, parse.TypedClientPrefix) {
			if b, ok := typed[t]; ok {
				base = b
			}
			continue
		}
		out = append(out, t)
	}
	if len(out) == len(tokens) {
		return tokens, tail
	}
	if _, rest, ok := strings.Cut(base, "://"); ok && len(out) == 0 {
		host, basePath, _ := strings.Cut(rest, "/")
		if i := strings.LastIndexByte(host, ':'); i >= 0 {
			host = host[:i] // port
		}
		// HttpClient resolves the call against the base as a URI
		// reference: a path starting with "/" keeps only the base's host;
		// a relative one replaces the base path's last segment unless the
		// base ends with "/".
		if !rooted {
			if i := strings.LastIndexByte(basePath, '/'); i >= 0 {
				basePath = basePath[:i]
			} else {
				basePath = ""
			}
			if basePath = strings.Trim(basePath, "/"); basePath != "" {
				tail = parse.NormalizeHTTPPath("/" + basePath + tail)
			}
		}
		out = []string{parse.AbsoluteURLToken}
		if host != "" {
			out = append(out, parse.HostToken(host))
		}
		sort.Strings(out)
	}
	return out, tail
}
