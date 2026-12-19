package parse

import (
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// RubyRouterPrefix starts the router name of a Ruby web app class
// ("::Api::App"). Ruby apps are classes, not imported variables: a Padrino
// controller file, a Grape mount or a config.ru `map` names the class from
// another file, so such routers are matched by constant name across the
// repo, not per module.
const RubyRouterPrefix = "::"

// extractHTTPRuby records Sinatra, Padrino and Grape routes and the prefixes
// they are served under: Padrino controllers and `map:`, Grape
// prefix/version/namespace/route_param, Sinatra namespaces, and mounts from
// config.ru `map '/x' do run App end`, Padrino.mount(...).to('/x') and
// `mount App => '/x'` (Grape, Rails). Routes are only read where the
// framework DSL can declare them (a class body, a top-level Sinatra file, a
// routing block), so request specs calling `get '/x'` are not routes.
func extractHTTPRuby(b *builder, root *tree_sitter.Node, module graph.NodeID) {
	x := &rbHTTP{rec: newHTTPRecorder(b, module), b: b, routers: map[string]*rbRouter{}}
	x.walk(root, rbCtx{rack: railsRoutesFile(b.path), inRails: railsRoutesFile(b.path)})
	extractHTTPRubyClients(b, x.rec, root)
	names := make([]string, 0, len(x.routers))
	for name := range x.routers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		r := x.routers[name]
		if !r.declared {
			continue
		}
		x.rec.router(name, r.prefix(), false, "app")
	}
}

type rbHTTP struct {
	rec     *httpRecorder
	b       *builder
	routers map[string]*rbRouter
}

// rbRouter is a web app class seen in this file.
type rbRouter struct {
	declared      bool // subclasses a known framework base, or sets a prefix
	pfx, version  string
	versionInPath bool
}

func (r *rbRouter) prefix() string {
	p := ""
	if r.pfx != "" {
		p += "/" + strings.Trim(r.pfx, "/")
	}
	if r.version != "" && r.versionInPath {
		p += "/" + strings.Trim(r.version, "/")
	}
	return p
}

// rbCtx is where a node sits in the routing DSL.
type rbCtx struct {
	nesting   []string // enclosing module and class names
	router    string   // "::Qualified::Name", or "" at the top level
	framework string   // "padrino", "grape", "sinatra" or ""
	prefix    string   // namespace / resource / route_param path so far
	// Padrino `controllers :a, :b, map: '/x'`.
	inCtrl    bool
	ctrlNames []string
	ctrlMap   string
	// config.ru `map '/x' do` prefix, and whether `run`/`mount` are read here.
	mapPrefix string
	rack      bool
	// Rails routing DSL (a routes.draw block or a config/routes/ file).
	inRails bool
	rails   railsCtx
}

const rubySinatraClassic = RubyRouterPrefix + "Sinatra::Application"

func rubyFramework(super string) string {
	switch {
	case strings.Contains(super, "Padrino::"):
		return "padrino"
	case strings.Contains(super, "Grape::API"):
		return "grape"
	case strings.Contains(super, "Sinatra::"):
		return "sinatra"
	}
	return ""
}

func (x *rbHTTP) router(name string) *rbRouter {
	r := x.routers[name]
	if r == nil {
		r = &rbRouter{versionInPath: true}
		x.routers[name] = r
	}
	return r
}

func (x *rbHTTP) walkChildren(n *tree_sitter.Node, ctx rbCtx) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		x.walk(n.NamedChild(i), ctx)
	}
}

func (x *rbHTTP) walk(n *tree_sitter.Node, ctx rbCtx) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "program", "body_statement", "block_body", "begin", "parenthesized_statements":
		x.walkChildren(n, ctx)
	case "module":
		inner := ctx
		inner.nesting = append(append([]string{}, ctx.nesting...), x.b.text(field(n, "name")))
		x.walk(field(n, "body"), inner)
	case "class":
		name := x.b.text(field(n, "name"))
		inner := ctx
		inner.nesting = append(append([]string{}, ctx.nesting...), name)
		inner.router = RubyRouterPrefix + strings.Join(inner.nesting, "::")
		inner.framework = rubyFramework(x.b.text(field(n, "superclass")))
		inner.prefix, inner.inCtrl, inner.ctrlNames, inner.ctrlMap = "", false, nil, ""
		inner.rack, inner.mapPrefix = true, "" // `mount Other::API` in a Grape class
		if inner.framework != "" {
			x.router(inner.router).declared = true
		}
		x.walk(field(n, "body"), inner)
	case "call":
		x.call(n, ctx)
	}
}

// rbBlockBody is the body of a call's do...end or { } block.
func rbBlockBody(call *tree_sitter.Node) *tree_sitter.Node {
	blk := field(call, "block")
	if blk == nil {
		return nil
	}
	return field(blk, "body")
}

func (x *rbHTTP) call(n *tree_sitter.Node, ctx rbCtx) {
	if ctx.inRails {
		x.railsCall(n, ctx)
		return
	}
	method := x.b.text(field(n, "method"))
	recv := field(n, "receiver")
	hasBlock := field(n, "block") != nil
	pos, opts := x.args(n)

	if recv != nil {
		switch {
		case (method == "controllers" || method == "controller") && hasBlock && isRubyConst(recv):
			// Api::App.controllers :widgets do ... end (a Padrino controller file).
			inner := ctx
			inner.router = RubyRouterPrefix + x.b.text(recv)
			inner.framework = "padrino"
			x.controllers(n, inner, pos, opts)
		case method == "to" && recv.Kind() == "call" && x.b.text(field(recv, "method")) == "mount" &&
			x.b.text(field(recv, "receiver")) == "Padrino":
			// Padrino.mount('Api::App', app_file: ...).to('/api')
			if len(pos) == 1 {
				if target := x.padrinoMountTarget(recv); target != "" {
					x.rec.mount(x.strText(pos[0]), "", RubyRouterPrefix+target, nil)
				}
			}
		case method == "draw" && hasBlock:
			// Rails.application.routes.draw do ... end, or an engine's
			// Admin::Engine.routes.draw.
			inner := ctx
			inner.rack, inner.router = true, ""
			if router, ok := x.railsDrawRouter(recv); ok {
				inner.inRails, inner.router, inner.prefix = true, router, ""
				inner.rails = railsCtx{module: railsEngineModule(router)}
				if router != "" {
					x.router(router).declared = true
				}
			}
			x.walk(rbBlockBody(n), inner)
		}
		return
	}

	// Routes are declared in an app class or, in a classic Sinatra file, at
	// the top level.
	inClass := ctx.router != "" || ctx.nesting == nil && !ctx.rack
	rctx := ctx
	if ctx.router == "" && inClass {
		// Classic routes belong to Sinatra::Application, which config.ru
		// can `run` under a `map` prefix.
		rctx.router, rctx.framework = rubySinatraClassic, "sinatra"
	}
	switch {
	case isHTTPVerb(method) && hasBlock && inClass:
		if p, ok := x.routePath(rctx, pos, opts); ok {
			if rctx.router != "" {
				x.router(rctx.router)
			}
			x.rec.route(strings.ToUpper(method), p, rctx.router, "", lineOf(n))
		}
	case (method == "controllers" || method == "controller") && hasBlock && ctx.router != "":
		x.controllers(n, ctx, pos, opts)
	case (method == "namespace" || method == "resource" || method == "resources" || method == "group" ||
		method == "segment") && hasBlock && inClass:
		inner := rctx
		if len(pos) > 0 {
			seg, ok := x.segment(pos[0])
			if !ok {
				return
			}
			inner.prefix = rctx.prefix + "/" + seg
		}
		x.walk(rbBlockBody(n), inner)
	case method == "route_param" && hasBlock && inClass && len(pos) > 0:
		inner := rctx
		if seg, ok := x.segment(pos[0]); ok {
			inner.prefix = rctx.prefix + "/:" + strings.TrimPrefix(seg, ":")
			x.walk(rbBlockBody(n), inner)
		}
	case method == "prefix" && !hasBlock && ctx.router != "" && len(pos) == 1:
		if seg, ok := x.segment(pos[0]); ok {
			r := x.router(ctx.router)
			r.pfx, r.declared = seg, true
		}
	case method == "version" && !hasBlock && ctx.router != "" && len(pos) >= 1:
		if seg, ok := x.segment(pos[0]); ok {
			r := x.router(ctx.router)
			r.version, r.declared = seg, true
			if using, ok := opts["using"]; ok {
				r.versionInPath = strings.TrimPrefix(x.b.text(using), ":") == "path"
			}
		}
	case method == "map" && hasBlock && len(pos) == 1 && ctx.router == "":
		// config.ru: map '/api' do run Api::App end
		inner := ctx
		inner.rack = true
		inner.mapPrefix = ctx.mapPrefix + "/" + strings.Trim(x.strText(pos[0]), "/")
		x.walk(rbBlockBody(n), inner)
	case method == "run" && ctx.rack && ctx.mapPrefix != "" && len(pos) == 1 && isRubyConst(pos[0]):
		x.rec.mount(ctx.mapPrefix, "", RubyRouterPrefix+x.b.text(pos[0]), nil)
	case method == "mount" && ctx.rack:
		x.mountCall(ctx, n)
	}
}

func (x *rbHTTP) controllers(n *tree_sitter.Node, ctx rbCtx, pos []*tree_sitter.Node, opts map[string]*tree_sitter.Node) {
	inner := ctx
	inner.inCtrl = true
	inner.ctrlNames = nil
	for _, p := range pos {
		if seg, ok := x.segment(p); ok {
			inner.ctrlNames = append(inner.ctrlNames, seg)
		}
	}
	inner.ctrlMap = ""
	if m, ok := opts["map"]; ok {
		inner.ctrlMap = x.strText(m)
	}
	x.walk(rbBlockBody(n), inner)
}

// mountCall reads `mount Target => '/at'`, `mount Target, at: '/at'` and
// `mount Target` (Grape: no prefix of its own).
func (x *rbHTTP) mountCall(ctx rbCtx, n *tree_sitter.Node) {
	args := field(n, "arguments")
	if args == nil {
		return
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		a := args.NamedChild(i)
		switch {
		case a.Kind() == "pair" && isRubyConst(field(a, "key")):
			x.rec.mount(ctx.mapPrefix+x.strText(field(a, "value")), ctx.router, RubyRouterPrefix+x.b.text(field(a, "key")), nil)
			return
		case isRubyConst(a):
			_, opts := x.args(n)
			at := ""
			if v, ok := opts["at"]; ok {
				at = x.strText(v)
			}
			x.rec.mount(ctx.mapPrefix+at, ctx.router, RubyRouterPrefix+x.b.text(a), nil)
			return
		}
	}
}

// padrinoMountTarget is the class a Padrino.mount call mounts: its
// app_class option, else its name camelized ('api' -> Api).
func (x *rbHTTP) padrinoMountTarget(mount *tree_sitter.Node) string {
	pos, opts := x.args(mount)
	if v, ok := opts["app_class"]; ok {
		return x.strText(v)
	}
	if len(pos) == 0 {
		return ""
	}
	name := x.strText(pos[0])
	if name == "" || strings.Contains(name, "::") || name[0] >= 'A' && name[0] <= 'Z' {
		return name
	}
	var sb strings.Builder
	for _, part := range strings.Split(name, "_") {
		if part != "" {
			sb.WriteString(strings.ToUpper(part[:1]) + part[1:])
		}
	}
	return sb.String()
}

// routePath is the path a verb call declares, under its namespaces and
// controller, before the app's own prefix and mounts.
func (x *rbHTTP) routePath(ctx rbCtx, pos []*tree_sitter.Node, opts map[string]*tree_sitter.Node) (string, bool) {
	p, sym := "", false
	if len(pos) > 0 {
		switch pos[0].Kind() {
		case "string":
			p = x.strText(pos[0])
		case "simple_symbol":
			p, sym = strings.TrimPrefix(x.b.text(pos[0]), ":"), true
		default:
			return "", false // a regexp or a computed path
		}
	}
	mapOpt := ""
	if v, ok := opts["map"]; ok {
		if v.Kind() != "string" {
			return "", false
		}
		mapOpt = x.strText(v)
	}
	if ctx.framework == "padrino" || ctx.inCtrl {
		// Padrino: a named route is /controller/name (:index is
		// /controller); `map:` replaces that path, and a map starting with
		// '/' also ignores the controller's own map.
		switch {
		case mapOpt != "":
			p = mapOpt
		case sym && p == "index":
			p = ""
		}
		if mapOpt == "" && ctx.inCtrl && ctx.ctrlMap == "" {
			p = rbJoin(append(append([]string{}, ctx.ctrlNames...), p)...)
		}
		if w, ok := opts["with"]; ok {
			for _, s := range x.symbols(w) {
				p += "/:" + s
			}
		}
		if ctx.ctrlMap != "" && !strings.HasPrefix(mapOpt, "/") {
			p = rbJoin(ctx.ctrlMap, p)
		}
	}
	return rbJoin(ctx.prefix, p), true
}

// rbJoin joins path parts with single slashes: rbJoin("/a/", "b") is /a/b.
func rbJoin(parts ...string) string {
	var keep []string
	for _, p := range parts {
		if p = strings.Trim(p, "/"); p != "" {
			keep = append(keep, p)
		}
	}
	return "/" + strings.Join(keep, "/")
}

// args splits a call's arguments into positional nodes and keyword options.
func (x *rbHTTP) args(call *tree_sitter.Node) ([]*tree_sitter.Node, map[string]*tree_sitter.Node) {
	return rbArgs(x.b, call)
}

// rbArgs splits a call's arguments into positional nodes and keyword options
// (`map: '/x'`, `:map => '/x'`, `'map' => '/x'`).
func rbArgs(b *builder, call *tree_sitter.Node) ([]*tree_sitter.Node, map[string]*tree_sitter.Node) {
	args := field(call, "arguments")
	opts := map[string]*tree_sitter.Node{}
	if args == nil {
		return nil, opts
	}
	var pos []*tree_sitter.Node
	for i := uint(0); i < args.NamedChildCount(); i++ {
		a := args.NamedChild(i)
		if a == nil || a.Kind() == "comment" || a.Kind() == "block_argument" {
			continue
		}
		if a.Kind() == "pair" {
			key := field(a, "key")
			switch key.Kind() {
			case "hash_key_symbol", "simple_symbol", "string":
				opts[strings.TrimPrefix(unquote(b.text(key)), ":")] = field(a, "value")
			}
			continue
		}
		pos = append(pos, a)
	}
	return pos, opts
}

// segment reads a path segment given as a string or a symbol.
func (x *rbHTTP) segment(n *tree_sitter.Node) (string, bool) {
	switch n.Kind() {
	case "string":
		return strings.Trim(x.strText(n), "/"), true
	case "simple_symbol":
		return strings.TrimPrefix(x.b.text(n), ":"), true
	}
	return "", false
}

func (x *rbHTTP) symbols(n *tree_sitter.Node) []string {
	if n.Kind() == "array" {
		var out []string
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if s, ok := x.segment(n.NamedChild(i)); ok {
				out = append(out, s)
			}
		}
		return out
	}
	if s, ok := x.segment(n); ok {
		return []string{s}
	}
	return nil
}

// strText renders a string literal, with each interpolation as {}.
func (x *rbHTTP) strText(n *tree_sitter.Node) string {
	if n == nil {
		return ""
	}
	if n.Kind() != "string" {
		return ""
	}
	var v strVal
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch c.Kind() {
		case "string_content", "escape_sequence":
			v = append(v, litVal(x.b.text(c))...)
		case "interpolation":
			v = append(v, dynVal()...)
		}
	}
	return v.render()
}

func isRubyConst(n *tree_sitter.Node) bool {
	return n != nil && (n.Kind() == "constant" || n.Kind() == "scope_resolution")
}
