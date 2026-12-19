package parse

import (
	"strings"

	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// Rails routes: the DSL inside `Rails.application.routes.draw do ... end`
// (or an engine's `Engine.routes.draw`) and in the files `draw(:name)` loads
// from config/routes/. Each route's handler is recorded in Rails' own
// "module/controller#action" notation; the indexer resolves it to the
// controller method.
//
// Read: get/post/put/patch/delete with `to:`, `=>`, `controller:`,
// `action:` and `on:`; match with `via:`; root; namespace; scope with a path,
// `path:`, `module:` and `controller:`; controller blocks; resources and
// resource with `only:`, `except:`, `path:`, `controller:`, `module:`,
// nested resources, member and collection. Optional segments `(...)` are
// dropped: `photos(/:id)` is recorded as /photos.
//
// An engine's handlers are taken to be in the engine's namespace
// (`isolate_namespace`), which Rails engines almost always declare.
//
// Not read: concerns, shallow nesting, `path_names:`, `draw` inside a scope
// (its prefix is lost), constraints that change the path.

// railsRoutesFile reports a file under config/routes/, which `draw(:name)`
// loads into the routes block: its top level is Rails routing DSL.
func railsRoutesFile(path string) bool {
	p := "/" + strings.ReplaceAll(path, "\\", "/")
	return strings.Contains(p, "/config/routes/") && strings.HasSuffix(p, ".rb")
}

// railsDrawRouter is the router a `X.routes.draw` block declares routes on:
// "" for the application (Rails.application, MyApp::Application), else the
// engine's class (::Admin::Engine), which a `mount` places.
func (x *rbHTTP) railsDrawRouter(recv *tree_sitter.Node) (string, bool) {
	if recv == nil || recv.Kind() != "call" || x.b.text(field(recv, "method")) != "routes" {
		return "", false
	}
	owner := field(recv, "receiver")
	if owner == nil {
		return "", false
	}
	t := x.b.text(owner)
	switch {
	case t == "Rails.application":
		return "", true
	case isRubyConst(owner) && (t == "Application" || strings.HasSuffix(t, "::Application")):
		return "", true
	case isRubyConst(owner):
		return RubyRouterPrefix + t, true
	}
	return "", false
}

// railsEngineModule is the controller module of an engine's routes, taken
// as the engine's namespace (::Billing::Engine -> billing), which is what
// `isolate_namespace Billing` in the engine class sets. The application's
// routes have none.
func railsEngineModule(router string) string {
	name := strings.TrimPrefix(router, RubyRouterPrefix)
	if name == "" {
		return ""
	}
	i := strings.LastIndex(name, "::")
	if i < 0 {
		return ""
	}
	var parts []string
	for _, p := range strings.Split(name[:i], "::") {
		parts = append(parts, rbUnderscore(p))
	}
	return strings.Join(parts, "/")
}

// rbUnderscore is Rails' underscore for one constant: AdminTools ->
// admin_tools.
func rbUnderscore(s string) string {
	var sb strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				sb.WriteByte('_')
			}
			r += 'a' - 'A'
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// railsCtx is where a call sits in the Rails routing DSL.
type railsCtx struct {
	module string // controller module path: "admin/v1"
	ctrl   string // controller from resources, controller blocks or scope controller:
	// Inside a resources/resource block: where `member` and `collection`
	// (and `on:`) place routes.
	inRes           bool
	member, collect string
}

func (x *rbHTTP) railsCall(n *tree_sitter.Node, ctx rbCtx) {
	if field(n, "receiver") != nil {
		return
	}
	method := x.b.text(field(n, "method"))
	hasBlock := field(n, "block") != nil
	rc := ctx.rails
	switch method {
	case "get", "post", "put", "patch", "delete", "match", "root":
		x.railsVerb(n, ctx, method)
	case "namespace":
		pos, opts := x.args(n)
		if !hasBlock || len(pos) == 0 {
			return
		}
		name, ok := x.segment(pos[0])
		if !ok {
			return
		}
		inner := ctx
		path, mod := name, name
		if v, ok := opts["path"]; ok {
			path = railsPath(x.strOrSym(v))
		}
		if v, ok := opts["module"]; ok {
			mod = x.strOrSym(v)
		}
		inner.prefix = rbJoin(ctx.prefix, path)
		inner.rails = railsCtx{module: rbModule(rc.module, mod)}
		x.walk(rbBlockBody(n), inner)
	case "scope":
		if !hasBlock {
			return
		}
		pos, opts := x.args(n)
		inner := ctx
		inner.rails.inRes = false
		if len(pos) > 0 {
			seg, ok := x.segment(pos[0])
			if !ok {
				return
			}
			inner.prefix = rbJoin(ctx.prefix, railsPath(seg))
		}
		if v, ok := opts["path"]; ok {
			inner.prefix = rbJoin(inner.prefix, railsPath(x.strOrSym(v)))
		}
		if v, ok := opts["module"]; ok {
			inner.rails.module = rbModule(rc.module, x.strOrSym(v))
		}
		if v, ok := opts["controller"]; ok {
			inner.rails.ctrl = x.strOrSym(v)
		}
		x.walk(rbBlockBody(n), inner)
	case "controller":
		pos, _ := x.args(n)
		if !hasBlock || len(pos) == 0 {
			return
		}
		inner := ctx
		inner.rails.ctrl = x.strOrSym(pos[0])
		x.walk(rbBlockBody(n), inner)
	case "member", "collection":
		if !hasBlock || !rc.inRes {
			return
		}
		inner := ctx
		inner.prefix = rc.member
		if method == "collection" {
			inner.prefix = rc.collect
		}
		inner.rails.inRes = false
		x.walk(rbBlockBody(n), inner)
	case "resources", "resource":
		x.railsResources(n, ctx, method == "resource")
	case "constraints", "defaults", "with_options":
		if hasBlock {
			x.walk(rbBlockBody(n), ctx)
		}
	case "mount":
		inner := ctx
		inner.mapPrefix = ctx.mapPrefix + ctx.prefix
		x.mountCall(inner, n)
	}
}

// railsVerb records get/post/... , match and root.
func (x *rbHTTP) railsVerb(n *tree_sitter.Node, ctx rbCtx, method string) {
	rc := ctx.rails
	pathNode, target, opts := x.railsArgs(n)
	path, sym := "", false
	if pathNode != nil {
		switch pathNode.Kind() {
		case "string":
			path = x.strText(pathNode)
		case "simple_symbol":
			path, sym = strings.TrimPrefix(x.b.text(pathNode), ":"), true
		default:
			return // a regexp or a computed path
		}
	}
	if method == "root" {
		// root 'pages#home' names the target, not a path.
		if target == nil && pathNode != nil && pathNode.Kind() == "string" {
			target, path = pathNode, ""
		}
		path, sym = "", false
	} else if pathNode == nil {
		return
	}
	if v, ok := opts["to"]; ok {
		target = v
	}

	prefix := ctx.prefix
	if on, ok := opts["on"]; ok && rc.inRes {
		switch x.strOrSym(on) {
		case "member":
			prefix = rc.member
		case "collection":
			prefix = rc.collect
		}
	}

	var methods []string
	switch method {
	case "root":
		methods = []string{"GET"}
	case "match":
		via, ok := opts["via"]
		if !ok {
			return // Rails requires via:
		}
		for _, v := range x.symbols(via) {
			if v == "all" {
				methods = []string{AnyMethod}
				break
			}
			if isHTTPVerb(v) {
				methods = append(methods, strings.ToUpper(v))
			}
		}
	default:
		methods = []string{strings.ToUpper(method)}
	}

	// The handler: to: 'c#a' (or => 'c#a'), else controller:/action:
	// options, else the action named by the path within the current
	// controller, else `get 'photos/search'` -> photos#search.
	ctrl, action := rc.ctrl, ""
	if v, ok := opts["controller"]; ok {
		ctrl = x.strOrSym(v)
	}
	if v, ok := opts["action"]; ok {
		action = x.strOrSym(v)
	}
	if target != nil {
		switch target.Kind() {
		case "string":
			t := x.strText(target)
			if c, a, ok := strings.Cut(t, "#"); ok {
				ctrl, action = c, a
			} else {
				action = t
			}
		case "simple_symbol":
			action = strings.TrimPrefix(x.b.text(target), ":")
		default:
			ctrl, action = "", "" // redirect(...), a Rack app or a lambda
		}
	}
	clean := railsPath(path)
	if action == "" && target == nil && clean != "" {
		segs := strings.Split(strings.Trim(clean, "/"), "/")
		last := segs[len(segs)-1]
		switch {
		case sym || ctrl != "":
			if !strings.HasPrefix(last, ":") && !strings.HasPrefix(last, "*") {
				action = last
			}
		case len(segs) >= 2 && !strings.ContainsAny(clean, ":*"):
			ctrl, action = strings.Join(segs[:len(segs)-1], "/"), last
		}
	}
	handler := ""
	if ctrl != "" && action != "" && !strings.ContainsAny(ctrl+action, "{}") {
		handler = rbModule(rc.module, ctrl) + "#" + action
	}
	p := rbJoin(prefix, clean)
	for _, m := range methods {
		x.rec.route(m, p, ctx.router, handler, lineOf(n))
	}
}

// railsResources records the routes of `resources :a, :b` and
// `resource :a`, then walks the block with the resource as the scope.
func (x *rbHTTP) railsResources(n *tree_sitter.Node, ctx rbCtx, singular bool) {
	rc := ctx.rails
	pos, opts := x.args(n)
	actions := map[string]bool{"index": !singular, "create": true, "new": true, "edit": true, "show": true, "update": true, "destroy": true}
	if v, ok := opts["only"]; ok {
		keep := map[string]bool{}
		for _, a := range x.symbols(v) {
			keep[a] = actions[a]
		}
		actions = keep
	}
	if v, ok := opts["except"]; ok {
		for _, a := range x.symbols(v) {
			delete(actions, a)
		}
	}
	module := rc.module
	if v, ok := opts["module"]; ok {
		module = rbModule(module, x.strOrSym(v))
	}
	line := lineOf(n)
	for _, p := range pos {
		name, ok := x.segment(p)
		if !ok {
			continue
		}
		seg := name
		if v, ok := opts["path"]; ok {
			seg = railsPath(x.strOrSym(v))
		}
		ctrl := name
		if singular {
			ctrl = rbPlural(name)
		}
		if v, ok := opts["controller"]; ok {
			ctrl = x.strOrSym(v)
		}
		base := rbJoin(ctx.prefix, seg)
		member, nested := base, base
		if !singular {
			member = rbJoin(base, ":id")
			nested = rbJoin(base, ":"+rbSingular(name)+"_id")
		}
		h := func(a string) string { return rbModule(module, ctrl) + "#" + a }
		for _, r := range []struct{ action, method, path string }{
			{"index", "GET", base},
			{"create", "POST", base},
			{"new", "GET", rbJoin(base, "new")},
			{"edit", "GET", rbJoin(member, "edit")},
			{"show", "GET", member},
			{"update", "PATCH", member},
			{"update", "PUT", member},
			{"destroy", "DELETE", member},
		} {
			if actions[r.action] {
				x.rec.route(r.method, r.path, ctx.router, h(r.action), line)
			}
		}
		if body := rbBlockBody(n); body != nil {
			inner := ctx
			inner.prefix = nested
			inner.rails = railsCtx{module: module, ctrl: ctrl, inRes: true, member: member, collect: base}
			x.walk(body, inner)
		}
	}
}

// railsArgs reads a Rails verb's arguments: the path, a `'path' => 'c#a'`
// target, and keyword options.
func (x *rbHTTP) railsArgs(call *tree_sitter.Node) (path, target *tree_sitter.Node, opts map[string]*tree_sitter.Node) {
	opts = map[string]*tree_sitter.Node{}
	args := field(call, "arguments")
	if args == nil {
		return nil, nil, opts
	}
	first := true
	for i := uint(0); i < args.NamedChildCount(); i++ {
		a := args.NamedChild(i)
		if a == nil || a.Kind() == "comment" {
			continue
		}
		if a.Kind() == "pair" {
			key := field(a, "key")
			if first && key.Kind() == "string" {
				path, target = key, field(a, "value")
			} else {
				switch key.Kind() {
				case "hash_key_symbol", "simple_symbol", "string":
					opts[strings.TrimPrefix(unquote(x.b.text(key)), ":")] = field(a, "value")
				}
			}
		} else if first {
			path = a
		}
		first = false
	}
	return path, target, opts
}

// strOrSym is a string literal's text or a symbol's name.
func (x *rbHTTP) strOrSym(n *tree_sitter.Node) string {
	if n == nil {
		return ""
	}
	if n.Kind() == "simple_symbol" {
		return strings.TrimPrefix(x.b.text(n), ":")
	}
	return x.strText(n)
}

// railsPath drops optional segments: "photos(/:id)(.:format)" -> "photos".
func railsPath(p string) string {
	var sb strings.Builder
	depth := 0
	for _, r := range p {
		switch {
		case r == '(':
			depth++
		case r == ')' && depth > 0:
			depth--
		case depth == 0:
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// rbModule joins controller module paths; a controller starting with "/"
// ignores the enclosing modules.
func rbModule(module, ctrl string) string {
	if strings.HasPrefix(ctrl, "/") {
		return strings.Trim(ctrl, "/")
	}
	return strings.TrimPrefix(rbJoin(module, ctrl), "/")
}

// rbSingular and rbPlural are the common English rules Rails' inflector
// applies; irregular nouns are not handled.
func rbSingular(s string) string {
	switch {
	case strings.HasSuffix(s, "ies") && len(s) > 3:
		return s[:len(s)-3] + "y"
	case strings.HasSuffix(s, "sses"), strings.HasSuffix(s, "shes"), strings.HasSuffix(s, "ches"), strings.HasSuffix(s, "xes"):
		return s[:len(s)-2]
	case strings.HasSuffix(s, "ss"):
		return s
	case strings.HasSuffix(s, "s"):
		return s[:len(s)-1]
	}
	return s
}

func rbPlural(s string) string {
	switch {
	case strings.HasSuffix(s, "y") && len(s) > 1 && !strings.ContainsRune("aeiou", rune(s[len(s)-2])):
		return s[:len(s)-1] + "ies"
	case strings.HasSuffix(s, "s"), strings.HasSuffix(s, "x"), strings.HasSuffix(s, "ch"), strings.HasSuffix(s, "sh"):
		return s + "es"
	}
	return s + "s"
}
