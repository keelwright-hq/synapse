package parse

import (
	"strings"

	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// extractHTTPRubyClients records Ruby HTTP client calls and ENV reads:
//
//   - Faraday: `Faraday.new(url: base)` connections held in a local, an
//     instance variable, a constant or a method (`def conn; @conn ||=
//     Faraday.new(...) end`), and their get/post/put/patch/delete/head/
//     options, `run_request(:get, path, ...)` and `get { |req| req.url path }`
//     calls. A relative path joins the connection's base path; a path
//     starting with '/' replaces it, as Faraday does. `Faraday.get(url)`.
//   - Net::HTTP: `Net::HTTP.get/get_response/post/post_form(uri)`,
//     `Net::HTTP::Get.new(path)` (and Post, Put, Patch, Delete, Head,
//     Options), and `Net::HTTP.new(host)` / `Net::HTTP.start(host) do |http|`
//     instances' verb and request_<verb> calls, with the host as the base.
//   - HTTParty: `HTTParty.get(url)`, and classes that `include HTTParty`:
//     `base_uri` joined to `get '/x'` in the class, `self.class.get` and
//     `Client.get`.
//
// URLs are evaluated like the other languages': string literals with
// interpolation, `+`, `||`, same-file constants, instance variables, locals,
// the method's parameters, ENV["X"] / ENV.fetch("X"), URI(...), URI.parse,
// URI.join and File.join. A method whose path parameter reaches a client is a
// wrapper, and calls passing it a path are client calls.
func extractHTTPRubyClients(b *builder, rec *httpRecorder, root *tree_sitter.Node) {
	x := &rbClients{
		rec:       rec,
		b:         b,
		consts:    map[string]*tree_sitter.Node{},
		ivars:     map[string]*tree_sitter.Node{},
		instances: map[string]*rbBase{},
		party:     map[string]*rbBase{},
		scopes:    map[uint]*rbScope{},
	}
	x.prepass(root)
	x.walk(root, nil, "")
}

type rbClients struct {
	rec *httpRecorder
	b   *builder
	// consts and ivars are same-file constant and instance variable values.
	consts map[string]*tree_sitter.Node
	ivars  map[string]*tree_sitter.Node
	// instances are client objects by the name code calls them through
	// (conn, @conn, CLIENT, http).
	instances map[string]*rbBase
	// netHTTP are the file's Net::HTTP instances, the base of a
	// Net::HTTP::Get.new(path) when there is exactly one.
	netHTTP []*rbBase
	// party are classes that include HTTParty, by name, with their base_uri.
	party  map[string]*rbBase
	scopes map[uint]*rbScope
}

// rbBase is a client's base URL and how a request path joins it.
type rbBase struct {
	node  *tree_sitter.Node // the base expression, evaluated lazily
	scope *tree_sitter.Node // the method it is written in, if any
	join  string            // rbJoinFaraday, rbJoinConcat or rbJoinOrigin
}

const (
	rbJoinFaraday = "faraday" // relative paths under the base path, '/x' from the host
	rbJoinConcat  = "concat"  // base + path (HTTParty base_uri)
	rbJoinOrigin  = "origin"  // host + path (Net::HTTP)
)

// rbScope is a method's parameters and locals.
type rbScope struct {
	fn       *tree_sitter.Node
	params   map[string]int
	defaults map[string]*tree_sitter.Node
	locals   map[string]*tree_sitter.Node
	// base: evaluating a client's base, where a parameter stands for its
	// default value or its name, not for a wrapper's argument.
	base bool
}

func (s *rbScope) node() *tree_sitter.Node {
	if s == nil {
		return nil
	}
	return s.fn
}

var rbNetHTTPRequests = map[string]string{
	"Net::HTTP::Get": "GET", "Net::HTTP::Post": "POST", "Net::HTTP::Put": "PUT", "Net::HTTP::Patch": "PATCH",
	"Net::HTTP::Delete": "DELETE", "Net::HTTP::Head": "HEAD", "Net::HTTP::Options": "OPTIONS",
}

func isRubyMethodDef(n *tree_sitter.Node) bool {
	return n != nil && (n.Kind() == "method" || n.Kind() == "singleton_method")
}

// enclosingMethod is the method definition a node is written in.
func enclosingMethod(n *tree_sitter.Node) *tree_sitter.Node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if isRubyMethodDef(p) {
			return p
		}
	}
	return nil
}

func (x *rbClients) scopeOf(fn *tree_sitter.Node) *rbScope {
	if fn == nil {
		return nil
	}
	if s, ok := x.scopes[fn.StartByte()]; ok {
		return s
	}
	s := &rbScope{fn: fn, params: map[string]int{}, defaults: map[string]*tree_sitter.Node{}, locals: map[string]*tree_sitter.Node{}}
	if ps := field(fn, "parameters"); ps != nil {
		idx := 0
	params:
		for i := uint(0); i < ps.NamedChildCount(); i++ {
			p := ps.NamedChild(i)
			switch p.Kind() {
			case "identifier":
				s.params[x.b.text(p)] = idx
				idx++
			case "optional_parameter":
				name := x.b.text(field(p, "name"))
				s.params[name] = idx
				s.defaults[name] = field(p, "value")
				idx++
			case "keyword_parameter":
				if v := field(p, "value"); v != nil {
					s.defaults[x.b.text(field(p, "name"))] = v
				}
			case "splat_parameter", "hash_splat_parameter", "block_parameter", "forward_parameter":
				break params
			}
		}
	}
	walkNamed(field(fn, "body"), func(c *tree_sitter.Node) {
		if c.Kind() == "assignment" {
			if l := field(c, "left"); l != nil && l.Kind() == "identifier" {
				s.locals[x.b.text(l)] = field(c, "right")
			}
		}
	})
	x.scopes[fn.StartByte()] = s
	return s
}

// baseScope is fn's scope for evaluating a client base.
func (x *rbClients) baseScope(fn *tree_sitter.Node) *rbScope {
	s := x.scopeOf(fn)
	if s == nil {
		return nil
	}
	c := *s
	c.base = true
	return &c
}

// recvKey is the name a client is called through: self.conn and conn are
// the same; Api::CLIENT is CLIENT.
func (x *rbClients) recvKey(n *tree_sitter.Node) string {
	if n == nil {
		return ""
	}
	if n.Kind() == "scope_resolution" {
		return x.b.text(field(n, "name"))
	}
	return strings.TrimPrefix(x.b.text(n), "self.")
}

// factory reads a client constructor: Faraday.new(url: base),
// Faraday.new(base), Net::HTTP.new(host, port), Net::HTTP.start(host).
func (x *rbClients) factory(n *tree_sitter.Node) *rbBase {
	if n == nil || n.Kind() != "call" {
		return nil
	}
	recv := x.b.text(field(n, "receiver"))
	method := x.b.text(field(n, "method"))
	pos, opts := rbArgs(x.b, n)
	base := &rbBase{scope: enclosingMethod(n)}
	switch {
	case (recv == "Faraday" || recv == "Faraday::Connection") && method == "new":
		base.join = rbJoinFaraday
		if v, ok := opts["url"]; ok {
			base.node = v
		} else if len(pos) > 0 {
			base.node = pos[0]
		}
	case recv == "Net::HTTP" && (method == "new" || method == "start" && field(n, "block") == nil):
		base.join = rbJoinOrigin
		if len(pos) > 0 {
			base.node = pos[0]
		}
	default:
		return nil
	}
	return base
}

func (x *rbClients) prepass(root *tree_sitter.Node) {
	walkNamed(root, func(n *tree_sitter.Node) {
		switch n.Kind() {
		case "assignment", "operator_assignment":
			left, right := field(n, "left"), field(n, "right")
			if left == nil || right == nil {
				return
			}
			if base := x.factory(right); base != nil {
				x.addInstance(x.recvKey(left), base)
				if fn := enclosingMethod(n); fn != nil && sameNode(rbLastStatement(field(fn, "body")), n) {
					// def conn; @conn ||= Faraday.new(...) end
					x.addInstance(x.b.text(field(fn, "name")), base)
				}
				return
			}
			switch left.Kind() {
			case "constant":
				x.consts[x.b.text(left)] = right
			case "instance_variable":
				x.ivars[x.b.text(left)] = right
			}
		case "method":
			// def conn; Faraday.new(...) end
			if base := x.factory(rbLastStatement(field(n, "body"))); base != nil {
				x.addInstance(x.b.text(field(n, "name")), base)
			}
		case "call":
			// Net::HTTP.start(host, port) do |http| ... end
			if x.b.text(field(n, "receiver")) == "Net::HTTP" && x.b.text(field(n, "method")) == "start" {
				blk := field(n, "block")
				if blk == nil {
					return
				}
				pos, _ := rbArgs(x.b, n)
				ps := field(blk, "parameters")
				if len(pos) == 0 || ps == nil || ps.NamedChildCount() == 0 {
					return
				}
				x.addInstance(x.b.text(ps.NamedChild(0)), &rbBase{node: pos[0], scope: enclosingMethod(n), join: rbJoinOrigin})
			}
		case "class":
			x.partyClass(n)
		}
	})
}

func (x *rbClients) addInstance(name string, base *rbBase) {
	if name == "" {
		return
	}
	x.instances[name] = base
	if base.join == rbJoinOrigin {
		x.netHTTP = append(x.netHTTP, base)
	}
}

// partyClass records a class that includes HTTParty, with its base_uri.
func (x *rbClients) partyClass(n *tree_sitter.Node) {
	body := field(n, "body")
	if body == nil {
		return
	}
	included := false
	base := &rbBase{join: rbJoinConcat}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		c := body.NamedChild(i)
		if c.Kind() != "call" || field(c, "receiver") != nil {
			continue
		}
		pos, _ := rbArgs(x.b, c)
		switch x.b.text(field(c, "method")) {
		case "include":
			for _, p := range pos {
				included = included || x.b.text(p) == "HTTParty"
			}
		case "base_uri":
			if len(pos) > 0 {
				base.node = pos[0]
			}
		}
	}
	if included {
		x.party[rbLastName(x.b.text(field(n, "name")))] = base
	}
}

func rbLastName(s string) string {
	if i := strings.LastIndex(s, "::"); i >= 0 {
		return s[i+2:]
	}
	return s
}

// rbLastStatement is the value a method body returns.
func rbLastStatement(body *tree_sitter.Node) *tree_sitter.Node {
	if body == nil || body.NamedChildCount() == 0 {
		return nil
	}
	for i := int(body.NamedChildCount()) - 1; i >= 0; i-- {
		if c := body.NamedChild(uint(i)); c.Kind() != "comment" {
			return c
		}
	}
	return nil
}

func (x *rbClients) walk(n *tree_sitter.Node, scope *rbScope, cls string) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "method", "singleton_method":
		scope = x.scopeOf(n)
	case "class":
		cls = rbLastName(x.b.text(field(n, "name")))
	case "element_reference":
		if env := x.envName(n); env != "" {
			x.rec.envRead(env, scope.node(), lineOf(n))
		}
	case "call":
		if env := x.envName(n); env != "" {
			x.rec.envRead(env, scope.node(), lineOf(n))
		}
		x.call(n, scope, cls)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		x.walk(n.NamedChild(i), scope, cls)
	}
}

// envName returns X for ENV["X"] and ENV.fetch("X").
func (x *rbClients) envName(n *tree_sitter.Node) string {
	var arg *tree_sitter.Node
	switch n.Kind() {
	case "element_reference":
		if x.b.text(field(n, "object")) != "ENV" || n.NamedChildCount() < 2 {
			return ""
		}
		arg = n.NamedChild(1)
	case "call":
		if x.b.text(field(n, "receiver")) != "ENV" || x.b.text(field(n, "method")) != "fetch" {
			return ""
		}
		pos, _ := rbArgs(x.b, n)
		if len(pos) == 0 {
			return ""
		}
		arg = pos[0]
	default:
		return ""
	}
	if arg == nil || arg.Kind() != "string" {
		return ""
	}
	v, ok := x.eval(arg, nil, 0).literal()
	if !ok {
		return ""
	}
	return v
}

func (x *rbClients) call(n *tree_sitter.Node, scope *rbScope, cls string) {
	recvNode := field(n, "receiver")
	recv := x.b.text(recvNode)
	method := x.b.text(field(n, "method"))
	pos, _ := rbArgs(x.b, n)
	line := lineOf(n)
	verb := isHTTPVerb(method)
	key := x.recvKey(recvNode)

	switch {
	case (recv == "Faraday" || recv == "HTTParty") && verb:
		if len(pos) > 0 {
			x.send(strings.ToUpper(method), nil, x.eval(pos[0], scope, 0), scope, line)
		}
		return
	case recv == "Net::HTTP":
		m := ""
		switch method {
		case "get", "get_response", "get_print":
			m = "GET"
		case "post", "post_form":
			m = "POST"
		case "put":
			m = "PUT"
		}
		if m == "" || len(pos) == 0 {
			return
		}
		if strings.HasPrefix(method, "get") && len(pos) >= 2 && pos[1].Kind() == "string" {
			// Net::HTTP.get('host', '/path')
			x.send(m, &rbBase{node: pos[0], scope: scope.node(), join: rbJoinOrigin}, x.eval(pos[1], scope, 0), scope, line)
			return
		}
		x.send(m, nil, x.eval(pos[0], scope, 0), scope, line)
		return
	case method == "new" && rbNetHTTPRequests[recv] != "":
		if len(pos) == 0 {
			return
		}
		x.send(rbNetHTTPRequests[recv], x.requestBase(n, scope), x.eval(pos[0], scope, 0), scope, line)
		return
	case recvNode != nil && x.instances[key] != nil:
		x.instanceCall(n, x.instances[key], method, pos, scope, line)
		return
	case verb && x.partyBase(recvNode, key, cls) != nil && (recvNode != nil || field(n, "block") == nil):
		if len(pos) > 0 {
			x.send(strings.ToUpper(method), x.partyBase(recvNode, key, cls), x.eval(pos[0], scope, 0), scope, line)
		}
		return
	case verb && recvNode == nil:
		return // a route (get '/x' do) or a request spec (get '/x')
	}
	x.wrapperCalls(n, recv, method, pos, scope, line)
}

// requestBase is the Net::HTTP instance a Net::HTTP::Get.new(...) is sent
// through: http.request(Net::HTTP::Get.new(path)), or req = ...;
// http.request(req) in the same method, else the file's only instance.
func (x *rbClients) requestBase(n *tree_sitter.Node, scope *rbScope) *rbBase {
	sentBy := func(call *tree_sitter.Node) *rbBase {
		if call == nil || call.Kind() != "call" || x.b.text(field(call, "method")) != "request" {
			return nil
		}
		return x.instances[x.recvKey(field(call, "receiver"))]
	}
	p := n.Parent()
	if p != nil && p.Kind() == "argument_list" {
		if base := sentBy(p.Parent()); base != nil {
			return base
		}
	}
	if p != nil && p.Kind() == "assignment" && scope != nil {
		if l := field(p, "left"); l != nil && l.Kind() == "identifier" {
			v := x.b.text(l)
			var found *rbBase
			walkNamed(field(scope.fn, "body"), func(c *tree_sitter.Node) {
				if found != nil {
					return
				}
				if pos, _ := rbArgs(x.b, c); c.Kind() == "call" && len(pos) > 0 && x.b.text(pos[0]) == v {
					found = sentBy(c)
				}
			})
			if found != nil {
				return found
			}
		}
	}
	if len(x.netHTTP) == 1 {
		return x.netHTTP[0]
	}
	return nil
}

// partyBase is the HTTParty class a call is made on: `get` inside the class,
// self.get, self.class.get or Client.get.
func (x *rbClients) partyBase(recvNode *tree_sitter.Node, key, cls string) *rbBase {
	switch {
	case recvNode == nil || key == "self" || key == "class" || key == "self.class":
		return x.party[cls]
	case isRubyConst(recvNode):
		return x.party[rbLastName(x.b.text(recvNode))]
	}
	return nil
}

func (x *rbClients) instanceCall(n *tree_sitter.Node, base *rbBase, method string, pos []*tree_sitter.Node, scope *rbScope, line int) {
	m := method
	if base.join == rbJoinOrigin && strings.HasPrefix(m, "request_") {
		m = strings.TrimPrefix(m, "request_") // http.request_get(path)
	}
	switch {
	case isHTTPVerb(m):
		if len(pos) > 0 {
			x.send(strings.ToUpper(m), base, x.eval(pos[0], scope, 0), scope, line)
			return
		}
		// conn.get { |req| req.url '/x' }
		blk := field(n, "block")
		if blk == nil {
			return
		}
		walkNamed(field(blk, "body"), func(c *tree_sitter.Node) {
			if c.Kind() == "call" && x.b.text(field(c, "method")) == "url" {
				if p, _ := rbArgs(x.b, c); len(p) > 0 {
					x.send(strings.ToUpper(m), base, x.eval(p[0], scope, 0), scope, lineOf(c))
				}
			}
		})
	case (m == "run_request" || m == "send" || m == "public_send") && len(pos) >= 2:
		// conn.run_request(:get, path, body, headers), conn.public_send(verb, path)
		verb := AnyMethod
		if pos[0].Kind() == "simple_symbol" {
			v := strings.TrimPrefix(x.b.text(pos[0]), ":")
			if !isHTTPVerb(v) {
				return
			}
			verb = strings.ToUpper(v)
		}
		x.send(verb, base, x.eval(pos[1], scope, 0), scope, line)
	}
}

// send records a request to path through a client with base. A path taken
// from the method's parameter makes the method a wrapper, with the base's
// tokens.
func (x *rbClients) send(method string, base *rbBase, path strVal, scope *rbScope, line int) {
	if len(path) == 0 {
		return
	}
	var bv strVal
	if base != nil && base.node != nil {
		bv = x.eval(base.node, x.baseScope(base.scope), 0)
	}
	if path[0].dyn && path[0].param >= 0 {
		tokens := cleanTokens(bv.tokens())
		if len(tokens) == 0 && len(bv) > 0 {
			// A literal host: the callers' root-relative paths are not
			// same-origin.
			tokens = []string{AbsoluteURLToken}
		}
		_, _, param, _ := splitURLOrigin(path)
		if param >= 0 {
			x.rec.wrapperDef(scope.node(), param, method, tokens)
		}
		return
	}
	x.rec.direct(method, rbJoinURL(base, bv, path), nil, line, scope.node())
}

// rbJoinURL joins a request path to a client's base URL.
func rbJoinURL(base *rbBase, bv, path strVal) strVal {
	if base == nil || len(bv) == 0 {
		return path
	}
	lead := ""
	if !path[0].dyn {
		lead = path[0].lit
	}
	if strings.HasPrefix(lead, "http://") || strings.HasPrefix(lead, "https://") {
		return path
	}
	if path[0].dyn {
		return path // a URL built elsewhere ("#{host}/x"): its own base
	}
	switch base.join {
	case rbJoinConcat:
		return append(rbTrimSlash(bv), rbLeadSlash(path)...)
	case rbJoinFaraday:
		if strings.HasPrefix(lead, "/") {
			return append(rbOrigin(bv), path...)
		}
		return append(rbTrimSlash(bv), rbLeadSlash(path)...)
	}
	return append(rbOrigin(bv), rbLeadSlash(path)...)
}

func rbTrimSlash(v strVal) strVal {
	out := append(strVal{}, v...)
	if last := len(out) - 1; last >= 0 && !out[last].dyn {
		out[last].lit = strings.TrimRight(out[last].lit, "/")
	}
	return out
}

func rbLeadSlash(v strVal) strVal {
	if len(v) > 0 && !v[0].dyn && strings.HasPrefix(v[0].lit, "/") {
		return v
	}
	return append(litVal("/"), v...)
}

// rbOrigin is the scheme and host part of a base URL: its leading dynamic
// pieces, or the literal up to the first path '/'. A bare host gets http://.
func rbOrigin(v strVal) strVal {
	if len(v) == 0 {
		return v
	}
	if v[0].dyn {
		var out strVal
		for _, p := range v {
			if !p.dyn {
				break
			}
			out = append(out, p)
		}
		return out
	}
	var out strVal
	for i, p := range v {
		if p.dyn {
			out = append(out, p)
			continue
		}
		s, from := p.lit, 0
		if i == 0 {
			if j := strings.Index(s, "://"); j >= 0 {
				from = j + 3
			} else {
				s = "http://" + s
				from = len("http://")
			}
		}
		if j := strings.Index(s[from:], "/"); j >= 0 {
			return append(out, litVal(s[:from+j])...)
		}
		out = append(out, litVal(s)...)
	}
	return out
}

// rbNotRequest are calls that build URLs or configure clients, not send.
var rbNotRequest = map[string]bool{
	"URI": true, "URI.parse": true, "URI.join": true, "File.join": true, "ENV.fetch": true,
	"base_uri": true, "require": true, "require_relative": true, "url": true,
	// Output, errors and view helpers that take path-like strings.
	"puts": true, "print": true, "p": true, "pp": true, "warn": true, "raise": true, "fail": true,
	"redirect_to": true, "link_to": true, "render": true, "logger.info": true, "logger.debug": true,
	"logger.warn": true, "logger.error": true, "Rails.logger.info": true, "Rails.logger.debug": true,
	"Rails.logger.warn": true, "Rails.logger.error": true,
}

// wrapperCalls records each path-like argument of a call to a method that
// may wrap a client: api_get('/x'), request(:get, path).
func (x *rbClients) wrapperCalls(n *tree_sitter.Node, recv, method string, pos []*tree_sitter.Node, scope *rbScope, line int) {
	callee := method
	if recv != "" {
		callee = recv + "." + method
	}
	if method == "" || notRequestMethod(callee) || rbNotRequest[callee] {
		return
	}
	verb := verbHint(callee)
	for _, a := range pos {
		if a.Kind() == "simple_symbol" && verb == AnyMethod {
			if v := strings.TrimPrefix(x.b.text(a), ":"); isHTTPVerb(v) {
				verb = strings.ToUpper(v)
			}
		}
	}
	for i, a := range pos {
		if i > 2 {
			break
		}
		switch a.Kind() {
		case "string", "binary", "identifier", "constant", "scope_resolution", "instance_variable":
		default:
			continue
		}
		v := x.eval(a, scope, 0)
		if s, ok := v.literal(); ok && !strings.HasPrefix(s, "/") && !strings.HasPrefix(s, "http") {
			continue
		}
		x.rec.wrapperCall(callee, i, verb, v, line, scope.node())
	}
}

func (x *rbClients) eval(n *tree_sitter.Node, scope *rbScope, depth int) strVal {
	if n == nil || depth > 6 {
		return dynVal()
	}
	rec := func(c *tree_sitter.Node, s *rbScope) strVal { return x.eval(c, s, depth+1) }
	switch n.Kind() {
	case "string":
		var out strVal
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			switch c.Kind() {
			case "string_content", "escape_sequence":
				out = append(out, litVal(x.b.text(c))...)
			case "interpolation":
				out = append(out, rec(rbLastStatement(c), scope)...)
			}
		}
		if len(out) == 0 {
			return litVal("")
		}
		return out
	case "binary":
		switch x.b.text(field(n, "operator")) {
		case "+":
			return append(append(strVal{}, rec(field(n, "left"), scope)...), rec(field(n, "right"), scope)...)
		case "||", "or":
			l := rec(field(n, "left"), scope)
			if _, ok := l.literal(); ok {
				return l
			}
			return dynVal(append(l.tokens(), rec(field(n, "right"), scope).tokens()...)...)
		}
	case "parenthesized_statements":
		return rec(rbLastStatement(n), scope)
	case "identifier":
		name := x.b.text(n)
		if scope != nil {
			if v, ok := scope.locals[name]; ok && x.factory(v) == nil {
				return rec(v, scope)
			}
			if i, ok := scope.params[name]; ok && !scope.base {
				return paramVal(i)
			}
			if v, ok := scope.defaults[name]; ok {
				return rec(v, scope)
			}
		}
		return dynVal(name)
	case "constant":
		if v, ok := x.consts[x.b.text(n)]; ok {
			return rec(v, nil)
		}
		return dynVal(x.b.text(n))
	case "scope_resolution":
		name := x.b.text(field(n, "name"))
		if v, ok := x.consts[name]; ok {
			return rec(v, nil)
		}
		return dynVal(name)
	case "instance_variable":
		name := x.b.text(n)
		if v, ok := x.ivars[name]; ok {
			return rec(v, x.baseScope(enclosingMethod(v)))
		}
		return dynVal(strings.TrimPrefix(name, "@"))
	case "element_reference", "call":
		if env := x.envName(n); env != "" {
			return dynVal(env)
		}
		if n.Kind() == "call" {
			return x.evalCall(n, scope, depth)
		}
	}
	return dynVal(x.identTokens(n)...)
}

func (x *rbClients) evalCall(n *tree_sitter.Node, scope *rbScope, depth int) strVal {
	rec := func(c *tree_sitter.Node) strVal { return x.eval(c, scope, depth+1) }
	recvNode := field(n, "receiver")
	recv := x.b.text(recvNode)
	method := x.b.text(field(n, "method"))
	pos, _ := rbArgs(x.b, n)
	switch {
	case recvNode == nil && method == "URI" && len(pos) == 1,
		recv == "URI" && method == "parse" && len(pos) == 1:
		return rec(pos[0])
	case recv == "URI" && method == "join" && len(pos) == 2:
		base := rec(pos[0])
		return rbJoinURL(&rbBase{join: rbJoinFaraday}, base, rec(pos[1]))
	case recv == "File" && method == "join" && len(pos) > 0:
		out := rec(pos[0])
		for _, p := range pos[1:] {
			out = append(rbTrimSlash(out), rbLeadSlash(rec(p))...)
		}
		return out
	case recvNode != nil && len(pos) == 0:
		switch method {
		case "to_s", "to_str", "path", "request_uri", "host", "freeze", "dup", "chomp", "strip":
			return rec(recvNode)
		}
	}
	return dynVal(x.identTokens(n)...)
}

// identTokens are the identifiers an expression is built from
// (Rails.configuration.widgets_url -> configuration, widgets_url).
func (x *rbClients) identTokens(n *tree_sitter.Node) []string {
	var out []string
	walkNamed(n, func(c *tree_sitter.Node) {
		if c.Kind() == "identifier" {
			out = append(out, x.b.text(c))
		}
	})
	return out
}
