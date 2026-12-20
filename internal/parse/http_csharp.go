package parse

import (
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// extractHTTPCSharp records ASP.NET Core routes in a C# file:
//
//   - attribute routes on controllers: [Route] on the class and the action,
//     [HttpGet]/[HttpPost]/... with or without a template, the [controller],
//     [action] and [area] tokens, and action templates starting with / or ~/
//     that replace the controller's prefix;
//
//   - minimal APIs: app.MapGet/MapPost/MapPut/MapDelete/MapPatch/MapMethods,
//     under MapGroup prefixes built in the same file (a group variable, or a
//     chain such as app.MapGroup("/api").MapGet("/x", h)).
//
//   - conventional routes: patterns from MapControllerRoute,
//     MapAreaControllerRoute, MapDefaultControllerRoute and MapRoute
//     (PropHTTPCSPatterns), and the conventionally routed actions of
//     controllers with no attribute route (PropHTTPCSActions). The index joins
//     them across the repo's files (internal/index resolve_http_csharp.go).
//
// Templates must be string literals. Token values are lower-cased: ASP.NET
// matches paths case-insensitively and clients usually write /api/orders for
// OrdersController.
func extractHTTPCSharp(b *builder, root *tree_sitter.Node, module graph.NodeID) {
	x := &csHTTP{rec: newHTTPRecorder(b, module), b: b, groups: map[string]string{}}
	x.walk(root)
	extractHTTPCSharpClients(b, x.rec, root)
}

// C# conventional routing records (module props).
const (
	// PropHTTPCSPatterns: pattern|area|controller|action. A conventional
	// route pattern; area is MapAreaControllerRoute's areaName, controller
	// and action the defaults given outside the pattern.
	PropHTTPCSPatterns = "http_cs_patterns"
	// PropHTTPCSActions: controller|action|METHOD|area|handler|line. An
	// action reached only through conventional routes.
	PropHTTPCSActions = "http_cs_actions"
)

// CSDefaultPattern is MapDefaultControllerRoute's pattern.
const CSDefaultPattern = "{controller=Home}/{action=Index}/{id?}"

type csHTTP struct {
	rec *httpRecorder
	b   *builder
	// groups are MapGroup variables in scope and their full prefixes.
	groups map[string]string
}

var csVerbAttrs = map[string]string{
	"HttpGet": "GET", "HttpPost": "POST", "HttpPut": "PUT", "HttpDelete": "DELETE",
	"HttpPatch": "PATCH", "HttpHead": "HEAD", "HttpOptions": "OPTIONS",
}

var csMapMethods = map[string]string{
	"MapGet": "GET", "MapPost": "POST", "MapPut": "PUT", "MapDelete": "DELETE", "MapPatch": "PATCH",
}

func (x *csHTTP) walk(n *tree_sitter.Node) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "method_declaration", "constructor_declaration", "local_function_statement", "lambda_expression":
		// MapGroup variables are local: a `g` in one method is not another's.
		saved := x.groups
		x.groups = make(map[string]string, len(saved))
		for k, v := range saved {
			x.groups[k] = v
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			x.walk(n.NamedChild(i))
		}
		x.groups = saved
		return
	case "class_declaration", "record_declaration":
		x.controller(n)
	case "variable_declarator":
		// var api = app.MapGroup("/api");
		if name := field(n, "name"); name != nil {
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && c.Kind() == "invocation_expression" {
					if p, ok := x.groupPrefix(c); ok {
						x.groups[x.b.text(name)] = p
					}
				}
			}
		}
	case "assignment_expression":
		if left, right := field(n, "left"), field(n, "right"); left != nil && right != nil && left.Kind() == "identifier" && right.Kind() == "invocation_expression" {
			if p, ok := x.groupPrefix(right); ok {
				x.groups[x.b.text(left)] = p
			}
		}
	case "invocation_expression":
		x.mapCall(n)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		x.walk(n.NamedChild(i))
	}
}

// csAttr is one attribute: its short name (HttpGet for
// [Microsoft.AspNetCore.Mvc.HttpGetAttribute]) and first positional string.
type csAttr struct {
	name     string
	template string
	hasTmpl  bool
	line     int
}

func (x *csHTTP) attrs(decl *tree_sitter.Node) []csAttr {
	var out []csAttr
	for i := uint(0); i < decl.NamedChildCount(); i++ {
		list := decl.NamedChild(i)
		if list == nil || list.Kind() != "attribute_list" {
			continue
		}
		for j := uint(0); j < list.NamedChildCount(); j++ {
			a := list.NamedChild(j)
			if a == nil || a.Kind() != "attribute" {
				continue
			}
			name := x.b.text(field(a, "name"))
			if k := strings.LastIndex(name, "."); k >= 0 {
				name = name[k+1:]
			}
			name = strings.TrimSuffix(name, "Attribute")
			at := csAttr{name: name, line: lineOf(a)}
			for k := uint(0); k < a.NamedChildCount(); k++ {
				args := a.NamedChild(k)
				if args == nil || args.Kind() != "attribute_argument_list" {
					continue
				}
				for m := uint(0); m < args.NamedChildCount(); m++ {
					arg := args.NamedChild(m)
					if arg == nil || arg.Kind() != "attribute_argument" || field(arg, "name") != nil {
						continue // Name = "...", Order = 1
					}
					if s, ok := x.stringLit(arg.NamedChild(0)); ok {
						at.template, at.hasTmpl = s, true
					}
					break
				}
			}
			out = append(out, at)
		}
	}
	return out
}

// stringLit returns the value of a plain or verbatim string literal.
func (x *csHTTP) stringLit(n *tree_sitter.Node) (string, bool) {
	if n == nil {
		return "", false
	}
	switch n.Kind() {
	case "string_literal", "verbatim_string_literal", "raw_string_literal":
		t := x.b.text(n)
		t = strings.TrimPrefix(t, "@")
		return strings.Trim(t, `"`), true
	}
	return "", false
}

// controller records the attribute routes of a class's actions.
func (x *csHTTP) controller(cls *tree_sitter.Node) {
	name := x.b.text(field(cls, "name"))
	ctrl := strings.ToLower(strings.TrimSuffix(name, "Controller"))
	var prefixes []string
	area := ""
	attributeRouted := false
	nonController := false
	for _, a := range x.attrs(cls) {
		switch a.name {
		case "Route":
			if a.hasTmpl {
				prefixes = append(prefixes, a.template)
			}
			attributeRouted = true
		case "Area":
			area = strings.ToLower(a.template)
		case "ApiController":
			attributeRouted = true // [ApiController] requires attribute routes
		case "NonController":
			nonController = true
		}
	}
	conventional := !attributeRouted && !nonController && strings.HasSuffix(name, "Controller") && !x.hasModifier(cls, "abstract", "static")
	if len(prefixes) == 0 {
		prefixes = []string{""}
	}
	body := field(cls, "body")
	if body == nil {
		return
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		m := body.NamedChild(i)
		if m == nil || m.Kind() != "method_declaration" {
			continue
		}
		action := x.b.text(field(m, "name"))
		type verb struct {
			method, tmpl string
			has          bool
		}
		var verbs []verb
		var routes []string
		skip := false
		actionName := strings.TrimSuffix(action, "Async")
		for _, a := range x.attrs(m) {
			if a.name == "NonAction" {
				skip = true
			}
			if v, ok := csVerbAttrs[a.name]; ok {
				verbs = append(verbs, verb{v, a.template, a.hasTmpl})
			}
			if a.name == "Route" && a.hasTmpl {
				routes = append(routes, a.template)
			}
			if a.name == "ActionName" && a.hasTmpl {
				actionName = a.template
			}
		}
		if skip {
			continue
		}
		templated := len(routes) > 0
		for _, v := range verbs {
			templated = templated || v.has
		}
		if conventional && !templated {
			// Reached through the repo's conventional route patterns.
			if !x.hasModifier(m, "public") || x.hasModifier(m, "static", "abstract") {
				continue
			}
			methods := []string{AnyMethod}
			if len(verbs) > 0 {
				methods = nil
				for _, v := range verbs {
					methods = append(methods, v.method)
				}
			}
			for _, meth := range methods {
				x.b.addListProp(x.rec.module, PropHTTPCSActions, EncodeRecord(
					strings.TrimSuffix(name, "Controller"), actionName, meth, area, action, strconv.Itoa(lineOf(m))))
			}
			continue
		}
		if len(verbs) == 0 && len(routes) == 0 {
			continue // no route: not an endpoint here
		}
		type pair struct{ method, tmpl string }
		var pairs []pair
		for _, v := range verbs {
			if v.has {
				pairs = append(pairs, pair{v.method, v.tmpl})
				continue
			}
			if len(routes) == 0 {
				pairs = append(pairs, pair{v.method, ""})
			}
			for _, r := range routes {
				pairs = append(pairs, pair{v.method, r})
			}
		}
		if len(verbs) == 0 {
			for _, r := range routes {
				pairs = append(pairs, pair{AnyMethod, r})
			}
		}
		tokens := strings.NewReplacer(
			"[controller]", ctrl,
			"[action]", strings.ToLower(actionName),
			"[area]", area,
		)
		line := lineOf(m)
		for _, p := range pairs {
			for _, pre := range prefixes {
				x.rec.route(p.method, tokens.Replace(composeCSRoute(pre, p.tmpl)), "", action, line)
			}
		}
	}
}

// composeCSRoute joins a controller and action template; an action template
// starting with / or ~/ replaces the controller's.
func composeCSRoute(prefix, tmpl string) string {
	switch {
	case strings.HasPrefix(tmpl, "~/"):
		return tmpl[1:]
	case strings.HasPrefix(tmpl, "/"):
		return tmpl
	case tmpl == "":
		return "/" + strings.TrimPrefix(prefix, "~")
	}
	return "/" + strings.TrimPrefix(prefix, "~") + "/" + tmpl
}

// groupPrefix is the full prefix of a MapGroup expression, following
// app.MapGroup("/a").MapGroup("/b") and calls chained on a group
// (.WithTags(...), .RequireAuthorization()).
func (x *csHTTP) groupPrefix(n *tree_sitter.Node) (string, bool) {
	switch n.Kind() {
	case "identifier":
		p, ok := x.groups[x.b.text(n)]
		return p, ok
	case "invocation_expression":
		fn := field(n, "function")
		if fn == nil || fn.Kind() != "member_access_expression" {
			return "", false
		}
		recv := field(fn, "expression")
		if x.b.text(field(fn, "name")) == "MapGroup" {
			args := csArgs(n)
			if len(args) == 0 {
				return "", false
			}
			s, ok := x.stringLit(args[0])
			if !ok {
				return "", false
			}
			base, _ := x.groupPrefix(recv) // app, builder: no prefix
			return base + "/" + s, true
		}
		if recv != nil {
			return x.groupPrefix(recv)
		}
	}
	return "", false
}

// mapCall records a minimal-API route: g.MapGet("/x", handler).
func (x *csHTTP) mapCall(n *tree_sitter.Node) {
	fn := field(n, "function")
	if fn == nil || fn.Kind() != "member_access_expression" {
		return
	}
	verb := x.b.text(field(fn, "name"))
	if x.conventionalPattern(n, verb) {
		return
	}
	method, ok := csMapMethods[verb]
	if !ok && verb != "MapMethods" {
		return
	}
	args := csArgs(n)
	if len(args) < 2 {
		return
	}
	p, ok := x.stringLit(args[0])
	if !ok {
		return
	}
	prefix, _ := x.groupPrefix(field(fn, "expression"))
	full := prefix + "/" + p
	handler := ""
	if h := args[len(args)-1]; h.Kind() == "identifier" {
		handler = x.b.text(h)
	} else if h.Kind() == "member_access_expression" {
		handler = x.b.text(field(h, "name"))
	}
	var methods []string
	if verb == "MapMethods" {
		if len(args) < 3 {
			return
		}
		walkNamed(args[1], func(c *tree_sitter.Node) {
			if s, ok := x.stringLit(c); ok {
				methods = append(methods, strings.ToUpper(s))
			}
		})
	} else {
		methods = []string{method}
	}
	for _, m := range methods {
		x.rec.route(m, full, "", handler, lineOf(n))
	}
}

// csArgs are the expressions of an invocation's arguments.
func csArgs(call *tree_sitter.Node) []*tree_sitter.Node {
	list := field(call, "arguments")
	if list == nil {
		// Target-typed `new(...)` has its argument list as a plain child.
		for i := uint(0); i < call.NamedChildCount(); i++ {
			if c := call.NamedChild(i); c != nil && c.Kind() == "argument_list" {
				list = c
				break
			}
		}
	}
	if list == nil {
		return nil
	}
	var out []*tree_sitter.Node
	for i := uint(0); i < list.NamedChildCount(); i++ {
		a := list.NamedChild(i)
		if a == nil || a.Kind() != "argument" {
			continue
		}
		// The expression is the argument's last named child (after a name:
		// label or ref/out modifier).
		if a.NamedChildCount() > 0 {
			out = append(out, a.NamedChild(a.NamedChildCount()-1))
		}
	}
	return out
}

func (x *csHTTP) hasModifier(decl *tree_sitter.Node, mods ...string) bool {
	for i := uint(0); i < decl.NamedChildCount(); i++ {
		c := decl.NamedChild(i)
		if c == nil || c.Kind() != "modifier" {
			continue
		}
		t := x.b.text(c)
		for _, m := range mods {
			if t == m {
				return true
			}
		}
	}
	return false
}

// conventionalPattern records a conventional route pattern:
//
//	app.MapControllerRoute(name: "default", pattern: "{controller=Home}/{action=Index}/{id?}");
//	app.MapControllerRoute("blog", "blog/{*slug}", defaults: new { controller = "Blog", action = "Article" });
//	app.MapAreaControllerRoute("billing", "Billing", "billing/{controller}/{action=Index}");
//	app.MapDefaultControllerRoute();
//	routes.MapRoute("default", "{controller}/{action}/{id?}");
func (x *csHTTP) conventionalPattern(n *tree_sitter.Node, verb string) bool {
	var order []string
	switch verb {
	case "MapDefaultControllerRoute":
		x.b.addListProp(x.rec.module, PropHTTPCSPatterns, EncodeRecord(CSDefaultPattern, "", "", ""))
		return true
	case "MapControllerRoute", "MapRoute":
		order = []string{"name", "pattern", "defaults"}
	case "MapAreaControllerRoute":
		order = []string{"name", "areaName", "pattern", "defaults"}
	default:
		return false
	}
	args := map[string]*tree_sitter.Node{}
	list := field(n, "arguments")
	pos := 0
	for i := uint(0); list != nil && i < list.NamedChildCount(); i++ {
		a := list.NamedChild(i)
		if a == nil || a.Kind() != "argument" || a.NamedChildCount() == 0 {
			continue
		}
		expr := a.NamedChild(a.NamedChildCount() - 1)
		if nm := field(a, "name"); nm != nil {
			key := x.b.text(nm)
			if key == "template" {
				key = "pattern"
			}
			args[key] = expr
			continue
		}
		if pos < len(order) {
			args[order[pos]] = expr
		}
		pos++
	}
	pattern, ok := x.stringLit(args["pattern"])
	if !ok {
		return true
	}
	area := ""
	if a, ok := x.stringLit(args["areaName"]); ok {
		area = a
	}
	ctrl, action := "", ""
	if d := args["defaults"]; d != nil && d.Kind() == "anonymous_object_creation_expression" {
		var key string
		for i := uint(0); i < d.NamedChildCount(); i++ {
			c := d.NamedChild(i)
			if c.Kind() == "identifier" {
				key = x.b.text(c)
				continue
			}
			if v, ok := x.stringLit(c); ok {
				switch key {
				case "controller":
					ctrl = v
				case "action":
					action = v
				case "area":
					if area == "" {
						area = v
					}
				}
			}
			key = ""
		}
	}
	x.b.addListProp(x.rec.module, PropHTTPCSPatterns, EncodeRecord(pattern, area, ctrl, action))
	return true
}
