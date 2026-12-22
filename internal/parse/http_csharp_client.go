package parse

import (
	"strconv"
	"strings"

	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// extractHTTPCSharpClients records C# HttpClient calls and the environment
// and configuration reads that name their base URL:
//
//   - a call is recorded only when its receiver is known to be an HttpClient
//     in this file: a field, property, primary-constructor or method
//     parameter declared HttpClient, a local from `new HttpClient(...)` or
//     `factory.CreateClient(...)`, or such an expression itself. A receiver
//     of another type (IOrdersClient.GetAsync(id)) is never an HTTP call.
//     When another declaration types the receiver (a member of a base class
//     or of another part of a partial class, or what a method returns), the
//     call is recorded as HTTPCallMaybe and the index decides;
//   - methods: GetAsync, GetStringAsync, GetStreamAsync, GetByteArrayAsync,
//     GetFromJsonAsync, GetFromJsonAsAsyncEnumerable, PostAsync,
//     PostAsJsonAsync, PutAsync, PutAsJsonAsync, PatchAsync,
//     PatchAsJsonAsync, DeleteAsync, DeleteFromJsonAsync, and
//     SendAsync/Send with `new HttpRequestMessage(HttpMethod.X, url)` inline
//     or in a local;
//   - the base URL is the client's BaseAddress when this file sets it:
//     `c.BaseAddress = new Uri(e)`, `new HttpClient { BaseAddress = ... }`,
//     or `AddHttpClient("name" | <T>, c => c.BaseAddress = ...)` for
//     CreateClient("name") and typed client T. A relative path joins a
//     literal base as HttpClient does (under the base path; a leading '/'
//     replaces it). With no known base the call is not same-origin: its base
//     is configured elsewhere.
//
// URLs are evaluated from literals, verbatim and raw strings, `$"..."`
// interpolation, `+`, same-file const and static readonly strings, locals,
// `new Uri(...)`, Environment.GetEnvironmentVariable("X") (token X) and
// configuration reads config["A:B"] / GetValue<T>("A:B") (token A__B, the
// environment variable ASP.NET Core reads for that key). A method whose URL
// parameter reaches a client is a wrapper, and calls passing it a path are
// client calls.
func extractHTTPCSharpClients(b *builder, rec *httpRecorder, root *tree_sitter.Node) {
	x := &csClients{
		rec:    rec,
		b:      b,
		consts: map[string]*tree_sitter.Node{},
		fields: map[string]map[string]*tree_sitter.Node{},
		named:  map[string]*tree_sitter.Node{},
		typed:  map[string]*tree_sitter.Node{},
		scopes: map[uint]*csScope{},

		assigned: map[uint]map[string]bool{},
	}
	x.prepass(root)
	x.walk(root, nil, x.topScope(root))
}

type csClients struct {
	rec *httpRecorder
	b   *builder
	// consts are same-file const and static readonly strings by name.
	consts map[string]*tree_sitter.Node
	// fields are readonly instance fields by class name, then field name:
	// each class has its own (two typed clients in one file may both have
	// a remoteServiceBaseUrl).
	fields map[string]map[string]*tree_sitter.Node
	// named and typed are BaseAddress expressions registered in this file
	// with AddHttpClient("name", ...) and AddHttpClient<T>(...).
	named  map[string]*tree_sitter.Node
	typed  map[string]*tree_sitter.Node
	scopes map[uint]*csScope
	// assigned are the names each method assigns after declaring them, by
	// the method's start (see reassigned).
	assigned map[uint]map[string]bool
}

// csClass is a class's HttpClient members and the bases set on them.
type csClass struct {
	name    string
	clients map[string]bool
	bases   map[string]*tree_sitter.Node
	// members are all the fields, properties and primary-constructor
	// parameters declared here. open says there may be more: the class has a
	// base list or is partial.
	members map[string]bool
	open    bool
}

// csScope is a method's parameters, locals and local clients.
type csScope struct {
	fn      *tree_sitter.Node
	params  map[string]int
	locals  map[string]*tree_sitter.Node
	clients map[string]bool
	bases   map[string]*tree_sitter.Node
	cls     *csClass
}

var csClientMethods = map[string]string{
	"GetAsync": "GET", "GetStringAsync": "GET", "GetStreamAsync": "GET", "GetByteArrayAsync": "GET",
	"GetFromJsonAsync": "GET", "GetFromJsonAsAsyncEnumerable": "GET",
	"PostAsync": "POST", "PostAsJsonAsync": "POST",
	"PutAsync": "PUT", "PutAsJsonAsync": "PUT",
	"PatchAsync": "PATCH", "PatchAsJsonAsync": "PATCH",
	"DeleteAsync": "DELETE", "DeleteFromJsonAsync": "DELETE",
	"SendAsync": "", "Send": "",
}

const csMaxEval = 6

// isCSHttpClientType reports HttpClient, System.Net.Http.HttpClient and a
// nullable HttpClient?.
func (x *csClients) isCSHttpClientType(t *tree_sitter.Node) bool {
	if t == nil {
		return false
	}
	s := strings.TrimSuffix(x.b.text(t), "?")
	return s == "HttpClient" || strings.HasSuffix(s, ".HttpClient")
}

// csMethodName is an invocation's method name without type arguments.
func (x *csClients) csMethodName(fn *tree_sitter.Node) string {
	name := field(fn, "name")
	if name == nil {
		return ""
	}
	if name.Kind() == "generic_name" {
		for i := uint(0); i < name.NamedChildCount(); i++ {
			if c := name.NamedChild(i); c != nil && c.Kind() == "identifier" {
				return x.b.text(c)
			}
		}
	}
	return x.b.text(name)
}

// declValue is a variable declarator's initializer.
func declValue(d *tree_sitter.Node) *tree_sitter.Node {
	name := field(d, "name")
	for i := uint(0); i < d.NamedChildCount(); i++ {
		c := d.NamedChild(i)
		if c == nil || name != nil && c.StartByte() == name.StartByte() {
			continue
		}
		if c.Kind() == "equals_value_clause" && c.NamedChildCount() > 0 {
			return c.NamedChild(0)
		}
		if c.Kind() != "bracketed_argument_list" {
			return c
		}
	}
	return nil
}

func (x *csClients) prepass(root *tree_sitter.Node) {
	walkNamed(root, func(n *tree_sitter.Node) {
		switch n.Kind() {
		case "field_declaration", "local_declaration_statement":
			mods := ""
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && c.Kind() == "modifier" {
					mods += " " + x.b.text(c)
				}
			}
			// A readonly instance field is set once (`private readonly
			// string remoteServiceBaseUrl = "/api/Orders/";`); its
			// initializer is its value unless a constructor assigns it.
			static := strings.Contains(mods, "const") || strings.Contains(mods, "static") && strings.Contains(mods, "readonly")
			instance := !static && n.Kind() == "field_declaration" && strings.Contains(mods, "readonly")
			if !static && !instance {
				return
			}
			cls := ""
			if instance {
				if cls = csEnclosingClass(x.b, n); cls == "" {
					return
				}
			}
			walkNamed(n, func(d *tree_sitter.Node) {
				if d.Kind() != "variable_declarator" {
					return
				}
				v := declValue(d)
				if v == nil {
					return
				}
				name := x.b.text(field(d, "name"))
				if !instance {
					x.consts[name] = v
					return
				}
				if x.fields[cls] == nil {
					x.fields[cls] = map[string]*tree_sitter.Node{}
				}
				x.fields[cls][name] = v
			})
		case "invocation_expression":
			fn := field(n, "function")
			if fn == nil || fn.Kind() != "member_access_expression" || x.csMethodName(fn) != "AddHttpClient" {
				return
			}
			var base *tree_sitter.Node
			walkNamed(n, func(c *tree_sitter.Node) {
				if base == nil && c.Kind() == "assignment_expression" && x.isBaseAddress(field(c, "left")) {
					base = field(c, "right")
				}
			})
			if base == nil {
				return
			}
			args := csArgs(n)
			if len(args) > 0 {
				if s, ok := x.literal(args[0]); ok {
					x.named[s] = base
				}
			}
			if name := field(fn, "name"); name != nil && name.Kind() == "generic_name" {
				walkNamed(name, func(c *tree_sitter.Node) {
					if c.Parent() != nil && c.Parent().Kind() == "type_argument_list" {
						x.typed[x.b.text(c)] = base
						// The typed client's class may be in another file:
						// record a literal base for the index.
						if lit, ok := x.eval(base, &csScope{params: map[string]int{}, locals: map[string]*tree_sitter.Node{}}, 0).literal(); ok {
							x.b.addListProp(moduleID(x.b.path), PropHTTPTypedBases, EncodeRecord(x.b.text(c), lit))
						}
					}
				})
			}
		}
	})
}

// isBaseAddress reports `x.BaseAddress` or a bare `BaseAddress` (in an
// object initializer).
func (x *csClients) isBaseAddress(left *tree_sitter.Node) bool {
	if left == nil {
		return false
	}
	switch left.Kind() {
	case "identifier":
		return x.b.text(left) == "BaseAddress"
	case "member_access_expression":
		return x.b.text(field(left, "name")) == "BaseAddress"
	}
	return false
}

func (x *csClients) literal(n *tree_sitter.Node) (string, bool) {
	return x.eval(n, nil, 0).literal()
}

func isCSTypeDecl(n *tree_sitter.Node) bool {
	switch n.Kind() {
	case "class_declaration", "record_declaration", "struct_declaration":
		return true
	}
	return false
}

func isCSFunction(n *tree_sitter.Node) bool {
	switch n.Kind() {
	case "method_declaration", "constructor_declaration", "local_function_statement", "operator_declaration":
		return true
	}
	return false
}

func (x *csClients) walk(n *tree_sitter.Node, cls *csClass, scope *csScope) {
	if n == nil {
		return
	}
	switch {
	case isCSTypeDecl(n):
		cls = x.classInfo(n)
		scope = nil
	case isCSFunction(n):
		scope = x.scopeOf(n, cls)
		x.urlHelper(n, scope)
	case n.Kind() == "lambda_expression" || n.Kind() == "anonymous_method_expression":
		scope = x.lambdaScope(n, scope, cls)
	case n.Kind() == "invocation_expression":
		x.call(n, cls, scope)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		x.walk(n.NamedChild(i), cls, scope)
	}
}

// classInfo collects a class's HttpClient fields, properties and primary
// constructor parameters, and the BaseAddress set on them in the class.
func (x *csClients) classInfo(n *tree_sitter.Node) *csClass {
	c := &csClass{name: x.b.text(field(n, "name")), clients: map[string]bool{}, bases: map[string]*tree_sitter.Node{},
		members: map[string]bool{}, open: csharpHasModifier(x.b, n, "partial")}
	inherited := map[string]bool{} // members derived classes can use
	defer x.clientMembers(c, inherited)
	for i := uint(0); i < n.NamedChildCount(); i++ {
		pl := n.NamedChild(i)
		if pl != nil && pl.Kind() == "base_list" {
			c.open = true
		}
		if pl == nil || pl.Kind() != "parameter_list" {
			continue
		}
		for j := uint(0); j < pl.NamedChildCount(); j++ {
			p := pl.NamedChild(j)
			if p == nil || p.Kind() != "parameter" {
				continue
			}
			name := x.b.text(field(p, "name"))
			c.members[name] = true
			if x.isCSHttpClientType(field(p, "type")) {
				c.clients[name] = true
			}
		}
	}
	body := field(n, "body")
	if body == nil {
		return c
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		m := body.NamedChild(i)
		if m == nil {
			continue
		}
		visible := csInheritable(x.b, m)
		switch m.Kind() {
		case "field_declaration":
			walkNamed(m, func(d *tree_sitter.Node) {
				if d.Kind() != "variable_declaration" {
					return
				}
				typed := x.isCSHttpClientType(field(d, "type"))
				for j := uint(0); j < d.NamedChildCount(); j++ {
					v := d.NamedChild(j)
					if v == nil || v.Kind() != "variable_declarator" {
						continue
					}
					name := x.b.text(field(v, "name"))
					init := declValue(v)
					c.members[name] = true
					inherited[name] = visible
					if typed || x.clientExpr(init) {
						c.clients[name] = true
						if b := x.creationBase(init); b != nil {
							c.bases[name] = b
						}
					}
				}
			})
		case "property_declaration":
			name := x.b.text(field(m, "name"))
			c.members[name] = true
			inherited[name] = visible
			if x.isCSHttpClientType(field(m, "type")) {
				c.clients[name] = true
			}
		}
	}
	// BaseAddress and CreateClient assignments anywhere in the class body
	// (constructors, initializers) set the base of a member client. A name
	// the class does not declare may be a client it inherits.
	walkNamed(body, func(a *tree_sitter.Node) {
		if a.Kind() != "assignment_expression" {
			return
		}
		left, right := field(a, "left"), field(a, "right")
		if left == nil || right == nil {
			return
		}
		if x.isBaseAddress(left) && left.Kind() == "member_access_expression" {
			if name := x.memberName(field(left, "expression")); name != "" && (c.clients[name] || !c.members[name]) {
				c.bases[name] = right
			}
			return
		}
		if name := x.memberName(left); name != "" && (c.clients[name] || !c.members[name]) {
			if b := x.creationBase(right); b != nil {
				c.bases[name] = b
			}
		}
	})
	return c
}

// csInheritable reports a member that derived classes can use: one with a
// modifier wider than private, the default.
func csInheritable(b *builder, m *tree_sitter.Node) bool {
	for _, mod := range []string{"public", "protected", "internal"} {
		if csharpHasModifier(b, m, mod) {
			return true
		}
	}
	return false
}

// clientMembers records c's HttpClient members on its type node, for calls
// through them in derived classes and other parts of c
// (PropHTTPClientMembers).
func (x *csClients) clientMembers(c *csClass, inherited map[string]bool) {
	if c.name == "" {
		return
	}
	for name := range c.clients {
		private := "1"
		if inherited[name] {
			private = ""
		}
		var base, tail string
		var tokens []string
		if b := c.bases[name]; b != nil {
			v := x.eval(b, &csScope{params: map[string]int{}, locals: map[string]*tree_sitter.Node{}, cls: c}, 0)
			if lit, ok := v.literal(); ok {
				base = lit
			} else {
				tokens, tail, _ = splitURL(v)
			}
		}
		x.b.addListProp(typeID(x.b.path, c.name), PropHTTPClientMembers,
			EncodeRecord(name, private, base, JoinTokens(cleanTokens(tokens)), tail))
	}
}

// memberName is the name in `x` or `this.x`.
func (x *csClients) memberName(n *tree_sitter.Node) string {
	if n == nil {
		return ""
	}
	switch n.Kind() {
	case "identifier":
		return x.b.text(n)
	case "member_access_expression":
		if e := field(n, "expression"); e != nil && e.Kind() == "this" || e == nil || x.b.text(e) == "this" {
			return x.b.text(field(n, "name"))
		}
	}
	return ""
}

// clientExpr reports an expression that makes an HttpClient: new
// HttpClient(...) or factory.CreateClient(...).
func (x *csClients) clientExpr(n *tree_sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "object_creation_expression":
		return x.isCSHttpClientType(field(n, "type"))
	case "invocation_expression":
		fn := field(n, "function")
		return fn != nil && fn.Kind() == "member_access_expression" && x.csMethodName(fn) == "CreateClient"
	case "await_expression", "parenthesized_expression":
		if n.NamedChildCount() > 0 {
			return x.clientExpr(n.NamedChild(0))
		}
	}
	return false
}

// creationBase is the BaseAddress an HttpClient-making expression gives:
// its object initializer, or the AddHttpClient("name") registration in this
// file for CreateClient("name").
func (x *csClients) creationBase(n *tree_sitter.Node) *tree_sitter.Node {
	if n == nil {
		return nil
	}
	switch n.Kind() {
	case "object_creation_expression", "implicit_object_creation_expression":
		var base *tree_sitter.Node
		if init := field(n, "initializer"); init != nil {
			for i := uint(0); i < init.NamedChildCount(); i++ {
				if a := init.NamedChild(i); a != nil && a.Kind() == "assignment_expression" && x.isBaseAddress(field(a, "left")) {
					base = field(a, "right")
				}
			}
		}
		return base
	case "invocation_expression":
		fn := field(n, "function")
		if fn != nil && fn.Kind() == "member_access_expression" && x.csMethodName(fn) == "CreateClient" {
			if args := csArgs(n); len(args) > 0 {
				if s, ok := x.literal(args[0]); ok {
					return x.named[s]
				}
			}
		}
	}
	return nil
}

func (x *csClients) scopeOf(fn *tree_sitter.Node, cls *csClass) *csScope {
	if s, ok := x.scopes[fn.StartByte()]; ok {
		return s
	}
	s := &csScope{fn: fn, params: map[string]int{}, locals: map[string]*tree_sitter.Node{},
		clients: map[string]bool{}, bases: map[string]*tree_sitter.Node{}, cls: cls}
	x.scopes[fn.StartByte()] = s
	if ps := field(fn, "parameters"); ps != nil {
		idx := 0
		for i := uint(0); i < ps.NamedChildCount(); i++ {
			p := ps.NamedChild(i)
			if p == nil || p.Kind() != "parameter" {
				continue
			}
			name := x.b.text(field(p, "name"))
			s.params[name] = idx
			if x.isCSHttpClientType(field(p, "type")) {
				s.clients[name] = true
			}
			idx++
		}
	}
	x.collectLocals(s, field(fn, "body"))
	return s
}

// topScope is the scope of a file's top-level statements (Program.cs).
func (x *csClients) topScope(root *tree_sitter.Node) *csScope {
	s := &csScope{params: map[string]int{}, locals: map[string]*tree_sitter.Node{},
		clients: map[string]bool{}, bases: map[string]*tree_sitter.Node{}}
	for i := uint(0); i < root.NamedChildCount(); i++ {
		if c := root.NamedChild(i); c != nil && c.Kind() == "global_statement" {
			x.collectLocals(s, c)
		}
	}
	return s
}

// isCSNestedScope reports a lambda, anonymous method or local function: its
// locals are its own, not the enclosing method's.
func isCSNestedScope(n *tree_sitter.Node) bool {
	switch n.Kind() {
	case "lambda_expression", "anonymous_method_expression", "local_function_statement":
		return true
	}
	return false
}

// walkLocalScope visits body's nodes without entering nested scopes
// (isCSNestedScope), body itself excepted.
func walkLocalScope(body *tree_sitter.Node, fn func(*tree_sitter.Node)) {
	var visit func(n *tree_sitter.Node, root bool)
	visit = func(n *tree_sitter.Node, root bool) {
		if n == nil || !root && isCSNestedScope(n) {
			return
		}
		fn(n)
		for i := uint(0); i < n.NamedChildCount(); i++ {
			visit(n.NamedChild(i), false)
		}
	}
	visit(body, true)
}

// lambdaScope is the scope inside a lambda or anonymous method: the
// enclosing scope's names (a closure sees them), shadowed by the lambda's
// own parameters and locals. Calls in it still belong to the enclosing
// method.
func (x *csClients) lambdaScope(n *tree_sitter.Node, parent *csScope, cls *csClass) *csScope {
	if s, ok := x.scopes[n.StartByte()]; ok {
		return s
	}
	s := &csScope{params: map[string]int{}, locals: map[string]*tree_sitter.Node{},
		clients: map[string]bool{}, bases: map[string]*tree_sitter.Node{}, cls: cls}
	if parent != nil {
		s.fn = parent.fn
		for k, v := range parent.params {
			s.params[k] = v
		}
		for k, v := range parent.locals {
			s.locals[k] = v
		}
		for k, v := range parent.clients {
			s.clients[k] = v
		}
		for k, v := range parent.bases {
			s.bases[k] = v
		}
	}
	x.scopes[n.StartByte()] = s
	// The lambda's parameters hide outer names; their values are unknown.
	shadow := func(p *tree_sitter.Node) {
		name := x.b.text(field(p, "name"))
		if p.Kind() == "identifier" || p.Kind() == "implicit_parameter" {
			name = x.b.text(p)
		}
		if name == "" {
			return
		}
		delete(s.params, name)
		delete(s.locals, name)
		delete(s.bases, name)
		s.clients[name] = x.isCSHttpClientType(field(p, "type"))
		if !s.clients[name] {
			delete(s.clients, name)
		}
		s.locals[name] = p // a known local of unknown value: not the outer one
	}
	body := field(n, "body")
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c == nil || body != nil && c.StartByte() == body.StartByte() {
			break
		}
		switch c.Kind() {
		case "identifier", "implicit_parameter": // x => ..., async x => ...
			shadow(c)
		case "parameter_list":
			for j := uint(0); j < c.NamedChildCount(); j++ {
				if p := c.NamedChild(j); p != nil && p.Kind() == "parameter" {
					shadow(p)
				}
			}
		}
	}
	x.collectLocals(s, body)
	return s
}

// collectLocals records the locals, local clients and BaseAddress
// assignments in body, not those of lambdas or local functions in it.
func (x *csClients) collectLocals(s *csScope, body *tree_sitter.Node) {
	if body == nil {
		return
	}
	walkLocalScope(body, func(n *tree_sitter.Node) {
		switch n.Kind() {
		case "variable_declaration":
			typed := x.isCSHttpClientType(field(n, "type"))
			for j := uint(0); j < n.NamedChildCount(); j++ {
				v := n.NamedChild(j)
				if v == nil || v.Kind() != "variable_declarator" {
					continue
				}
				name := x.b.text(field(v, "name"))
				init := declValue(v)
				if init != nil {
					s.locals[name] = init
				}
				if typed || x.clientExpr(init) {
					s.clients[name] = true
					if b := x.creationBase(init); b != nil {
						s.bases[name] = b
					}
				}
			}
		case "assignment_expression":
			left, right := field(n, "left"), field(n, "right")
			if left != nil && right != nil && x.isBaseAddress(left) && left.Kind() == "member_access_expression" {
				if name := x.memberName(field(left, "expression")); name != "" {
					s.bases[name] = right
				}
			}
		}
	})
}

// clientBase resolves an invocation's receiver to an HttpClient. ok is false
// when the receiver is not known to be one; base is nil when its
// BaseAddress is not set in this file.
func (x *csClients) clientBase(recv *tree_sitter.Node, cls *csClass, scope *csScope) (base *tree_sitter.Node, ok bool) {
	if recv == nil {
		return nil, false
	}
	switch recv.Kind() {
	case "parenthesized_expression", "await_expression":
		if recv.NamedChildCount() > 0 {
			return x.clientBase(recv.NamedChild(0), cls, scope)
		}
	case "object_creation_expression", "invocation_expression":
		if x.clientExpr(recv) {
			return x.creationBase(recv), true
		}
	case "identifier":
		name := x.b.text(recv)
		if scope != nil {
			if _, isParam := scope.params[name]; isParam || scope.locals[name] != nil {
				if !scope.clients[name] {
					return nil, false // a parameter or local of another type
				}
				return scope.bases[name], true
			}
		}
		if cls != nil && cls.clients[name] {
			return x.memberBase(name, cls, scope), true
		}
	case "member_access_expression":
		if name := x.memberName(recv); name != "" && cls != nil && cls.clients[name] {
			return x.memberBase(name, cls, scope), true
		}
	}
	return nil, false
}

// maybeClient names a receiver whose type is not in this file (see
// HTTPCallMaybe), or returns "" when the receiver is something else: a
// parameter, a member of another type, a local that no method call made.
// base is a BaseAddress this file sets on it. member reports a class member.
func (x *csClients) maybeClient(recv *tree_sitter.Node, cls *csClass, scope *csScope) (ref string, base *tree_sitter.Node, member bool) {
	if recv == nil {
		return "", nil, false
	}
	name := ""
	switch recv.Kind() {
	case "parenthesized_expression", "await_expression":
		if recv.NamedChildCount() > 0 {
			return x.maybeClient(recv.NamedChild(0), cls, scope)
		}
		return "", nil, false
	case "invocation_expression":
		return x.resultRef(recv), nil, false
	case "identifier":
		name = x.b.text(recv)
		if scope != nil {
			if _, isParam := scope.params[name]; isParam {
				return "", nil, false
			}
			if init := scope.locals[name]; init != nil {
				return x.resultRef(init), scope.bases[name], false
			}
		}
	case "member_access_expression":
		if name = x.memberName(recv); name == "" && x.b.text(field(recv, "expression")) == "base" {
			name = x.b.text(field(recv, "name"))
		}
	}
	if name == "" || cls == nil || cls.name == "" || !cls.open || cls.members[name] {
		return "", nil, false
	}
	return ReceiverMember + cls.name + "." + name, x.memberBase(name, cls, scope), true
}

// resultRef is the ReceiverResult reference for a method call, awaited or
// not: `CreateHttpClient(v)`, `await _clients.OpenAsync()`.
func (x *csClients) resultRef(n *tree_sitter.Node) string {
	for n != nil && (n.Kind() == "await_expression" || n.Kind() == "parenthesized_expression") {
		n = n.NamedChild(0)
	}
	if n == nil || n.Kind() != "invocation_expression" {
		return ""
	}
	fn := field(n, "function")
	if fn == nil {
		return ""
	}
	name := ""
	switch fn.Kind() {
	case "identifier":
		name = x.b.text(fn)
	case "generic_name":
		if fn.NamedChildCount() > 0 {
			name = x.b.text(fn.NamedChild(0))
		}
	case "member_access_expression":
		name = x.csMethodName(fn)
	}
	if !isIdentWord(name) {
		return ""
	}
	return ReceiverResult + name
}

func (x *csClients) memberBase(name string, cls *csClass, scope *csScope) *tree_sitter.Node {
	if scope != nil && scope.bases[name] != nil {
		return scope.bases[name]
	}
	if b := cls.bases[name]; b != nil {
		return b
	}
	return x.typed[cls.name] // AddHttpClient<ThisClass>(c => c.BaseAddress = ...) in this file
}

func (x *csClients) call(n *tree_sitter.Node, cls *csClass, scope *csScope) {
	fn := field(n, "function")
	if fn == nil || fn.Kind() != "member_access_expression" {
		x.wrapperCalls(n, cls, scope)
		return
	}
	name := x.csMethodName(fn)
	method, isClientMethod := csClientMethods[name]
	if !isClientMethod {
		x.wrapperCalls(n, cls, scope)
		return
	}
	recv := field(fn, "expression")
	base, ok := x.clientBase(recv, cls, scope)
	member, ref := x.classClient(recv, cls, scope), ""
	if !ok {
		// The receiver may still be a repo type whose method wraps a request.
		x.wrapperCalls(n, cls, scope)
		if ref, base, member = x.maybeClient(recv, cls, scope); ref == "" {
			return
		}
	}
	args := csArgs(n)
	if len(args) == 0 {
		return
	}
	urlNode, methodArg := args[0], -1
	if method == "" { // SendAsync(request)
		method, methodArg, urlNode = x.requestMessage(args[0], scope)
		if urlNode == nil {
			return
		}
	}
	path := x.eval(urlNode, scope, 0)
	url := x.join(base, scope, path)
	if base == nil && member && len(url) > 0 && url[0].dyn && url[0].param < 0 && len(url[0].tokens) == 0 {
		// A typed client whose BaseAddress is set in another file
		// (AddHttpClient<OrderingService>(...) in Program.cs): the index
		// replaces this token with that base.
		url = append(strVal{}, url...)
		url[0].tokens = []string{TypedClientToken(cls.name)}
		if len(path) > 0 && !path[0].dyn && strings.HasPrefix(path[0].lit, "/") {
			url[0].tokens = append(url[0].tokens, TypedClientRootedToken)
		}
	}
	if ref != "" {
		x.rec.maybeDirect(name, ref, method, methodArg, url, lineOf(n), scopeNode(scope))
		return
	}
	x.rec.directVerb(method, methodArg, url, nil, lineOf(n), scopeNode(scope))
}

// classClient reports a receiver that is the class's own HttpClient field,
// property or primary-constructor parameter, not a method's parameter or local.
func (x *csClients) classClient(recv *tree_sitter.Node, cls *csClass, scope *csScope) bool {
	if recv == nil || cls == nil || cls.name == "" {
		return false
	}
	name := ""
	switch recv.Kind() {
	case "identifier":
		name = x.b.text(recv)
		if scope != nil {
			if _, isParam := scope.params[name]; isParam || scope.locals[name] != nil {
				return false
			}
		}
	case "member_access_expression":
		name = x.memberName(recv)
	}
	return name != "" && cls.clients[name]
}

// classField is the initializer of the scope's class's readonly field name.
func (x *csClients) classField(scope *csScope, name string) *tree_sitter.Node {
	if scope == nil || scope.cls == nil {
		return nil
	}
	return x.fields[scope.cls.name][name]
}

// csEnclosingClass names the class, record or struct that declares n.
func csEnclosingClass(b *builder, n *tree_sitter.Node) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "class_declaration", "record_declaration", "struct_declaration":
			if nm := field(p, "name"); nm != nil {
				return b.text(nm)
			}
			return ""
		}
	}
	return ""
}

func scopeNode(s *csScope) *tree_sitter.Node {
	if s == nil {
		return nil
	}
	return s.fn
}

// requestMessage reads `new HttpRequestMessage(HttpMethod.Post, url)` (or
// its object initializer), inline or held in a local. methodArg is the
// enclosing method's parameter that gives the HTTP method, or -1.
func (x *csClients) requestMessage(n *tree_sitter.Node, scope *csScope) (method string, methodArg int, url *tree_sitter.Node) {
	if n != nil && n.Kind() == "identifier" && scope != nil {
		n = scope.locals[x.b.text(n)]
	}
	if n == nil || n.Kind() != "object_creation_expression" && n.Kind() != "implicit_object_creation_expression" {
		return "", -1, nil
	}
	if n.Kind() == "object_creation_expression" && !strings.HasSuffix(x.b.text(field(n, "type")), "HttpRequestMessage") {
		return "", -1, nil
	}
	method, methodArg = AnyMethod, -1
	if args := csArgs(n); len(args) >= 2 {
		method, methodArg = x.httpMethod(args[0], scope)
		url = args[1]
	}
	if init := field(n, "initializer"); init != nil {
		for i := uint(0); i < init.NamedChildCount(); i++ {
			a := init.NamedChild(i)
			if a == nil || a.Kind() != "assignment_expression" {
				continue
			}
			switch x.b.text(field(a, "left")) {
			case "Method":
				method, methodArg = x.httpMethod(field(a, "right"), scope)
			case "RequestUri":
				url = field(a, "right")
			}
		}
	}
	return method, methodArg, url
}

// httpMethod reads HttpMethod.Post, "POST" or new HttpMethod("PATCH"), also
// from a local that is set once. When the value is the enclosing method's
// parameter, or new HttpMethod of it, param is that parameter's position,
// else -1.
func (x *csClients) httpMethod(n *tree_sitter.Node, scope *csScope) (method string, param int) {
	for depth := 0; n != nil && depth < csMaxEval; depth++ {
		switch n.Kind() {
		case "identifier":
			name := x.b.text(n)
			if scope == nil || x.reassigned(scope, name) {
				return AnyMethod, -1
			}
			if p, ok := scope.params[name]; ok {
				return AnyMethod, p
			}
			n = scope.locals[name]
			continue
		case "member_access_expression":
			if m := x.b.text(field(n, "name")); isHTTPVerb(strings.ToLower(m)) {
				return strings.ToUpper(m), -1
			}
		case "object_creation_expression":
			if !strings.HasSuffix(x.b.text(field(n, "type")), "HttpMethod") {
				return AnyMethod, -1
			}
			if args := csArgs(n); len(args) > 0 {
				n = args[0]
				continue
			}
		case "string_literal":
			if s, ok := x.literal(n); ok && isHTTPVerb(strings.ToLower(s)) {
				return strings.ToUpper(s), -1
			}
		}
		break
	}
	return AnyMethod, -1
}

// reassigned reports a local or parameter that the scope's method, or a
// lambda in it, assigns after its declaration, so its first value may not be
// the one a call sees.
func (x *csClients) reassigned(scope *csScope, name string) bool {
	if scope.fn == nil {
		return false
	}
	key := scope.fn.StartByte()
	names, ok := x.assigned[key]
	if !ok {
		names = map[string]bool{}
		var visit func(n *tree_sitter.Node)
		visit = func(n *tree_sitter.Node) {
			if n == nil {
				return
			}
			if n.Kind() == "assignment_expression" {
				if l := field(n, "left"); l != nil && l.Kind() == "identifier" {
					names[x.b.text(l)] = true
				}
			}
			for i := uint(0); i < n.NamedChildCount(); i++ {
				visit(n.NamedChild(i))
			}
		}
		visit(field(scope.fn, "body"))
		x.assigned[key] = names
	}
	return names[name]
}

// verbArgs reads the HTTP verbs among a call's arguments, its URL (argument
// url) left out: constants, and the enclosing method's own HttpMethod and
// string parameters, which may hold one.
func (x *csClients) verbArgs(args []*tree_sitter.Node, url int, scope *csScope) VerbArgs {
	out := VerbArgs{}
	for i, a := range args {
		if i == url {
			continue
		}
		if verb, param := x.httpMethod(a, scope); verb != AnyMethod {
			out[i] = verb
		} else if param >= 0 && x.verbParam(scope, param) {
			out[i] = VerbParam(param)
		}
	}
	return out
}

// join applies an HttpClient's BaseAddress to a request URL. An absolute
// URL, or one that starts with its own dynamic base ($"{_base}/x"), stands
// alone. With no known base the URL gets an unnamed base, so it is neither
// same-origin nor absolute.
func (x *csClients) join(baseNode *tree_sitter.Node, scope *csScope, path strVal) strVal {
	if len(path) == 0 {
		return path
	}
	first := path[0]
	if !first.dyn && (strings.HasPrefix(first.lit, "http://") || strings.HasPrefix(first.lit, "https://")) {
		return path
	}
	if first.dyn && first.param < 0 {
		return path
	}
	if baseNode == nil {
		return append(strVal{{dyn: true, param: -1}}, csLeadSlash(path)...)
	}
	base := x.eval(baseNode, &csScope{params: map[string]int{}, locals: scopeLocals(scope)}, 0)
	if lit, ok := base.literal(); ok {
		if first.dyn {
			// A path parameter under a literal base: a wrapper whose
			// callers' paths go under a base path this record can't carry.
			return append(strVal{{dyn: true, param: -1}}, path...)
		}
		if scheme, rest, found := strings.Cut(lit, "://"); found {
			host, basePath, _ := strings.Cut(rest, "/")
			origin := scheme + "://" + host
			if !first.dyn && strings.HasPrefix(first.lit, "/") {
				return append(litVal(origin), path...)
			}
			dir := "/" + basePath
			if i := strings.LastIndex(dir, "/"); i >= 0 {
				dir = dir[:i+1]
			}
			return append(litVal(origin+dir), path...)
		}
	}
	// A dynamic base: its pieces, then the path under it.
	out := append(strVal{}, base...)
	if len(out) == 0 || !out[0].dyn {
		out = append(strVal{{dyn: true, param: -1}}, out...)
	}
	return append(out, csLeadSlash(path)...)
}

func scopeLocals(s *csScope) map[string]*tree_sitter.Node {
	if s == nil {
		return map[string]*tree_sitter.Node{}
	}
	return s.locals
}

// csLeadSlash makes a relative literal path start with '/'.
func csLeadSlash(v strVal) strVal {
	if len(v) > 0 && !v[0].dyn && !strings.HasPrefix(v[0].lit, "/") && !strings.HasPrefix(v[0].lit, "?") {
		out := append(strVal{}, v...)
		out[0].lit = "/" + out[0].lit
		return out
	}
	return v
}

// wrapperCalls records calls that pass a path to a method which may wrap an
// HttpClient: GetJson<Order>($"api/orders/{id}"). Only arguments written as
// a string with a '/' are read.
func (x *csClients) wrapperCalls(n *tree_sitter.Node, cls *csClass, scope *csScope) {
	fn := field(n, "function")
	if fn == nil {
		return
	}
	var callee string
	switch fn.Kind() {
	case "identifier":
		callee = x.b.text(fn)
	case "generic_name":
		if fn.NamedChildCount() > 0 {
			callee = x.b.text(fn.NamedChild(0))
		}
	case "member_access_expression":
		callee = x.csMethodName(fn)
	default:
		return
	}
	if callee == "" || notRequestMethod(callee) || strings.HasPrefix(callee, "Log") || callee == "WriteLine" || callee == "Write" {
		return
	}
	args := csArgs(n)
	record := func(i int, url strVal) {
		x.rec.wrapperCallVerbs(callee, i, verbHint(callee), x.verbArgs(args, i, scope), url, lineOf(n), scopeNode(scope))
	}
	for i, a := range args {
		if a.Kind() == "identifier" && scope != nil {
			name := x.b.text(a)
			if p, ok := scope.params[name]; ok {
				if x.stringParam(scope, p) {
					// Get(string url) => Get(url, token): a wrapper's wrapper.
					record(i, paramVal(p))
				}
				continue
			}
			if a = scope.locals[name]; a == nil { // var url = ...; Send(url)
				continue
			}
		}
		switch a.Kind() {
		case "string_literal", "verbatim_string_literal", "raw_string_literal", "interpolated_string_expression", "binary_expression", "invocation_expression":
		default:
			continue
		}
		v := x.eval(a, scope, 0)
		if v.hasHelperCall() {
			// Send(_paths.Items(t)): whether it is a path is known once
			// the index evaluates the helper.
			if !RequestLikeName(callee) || strings.ContainsAny(v.literals(), " \t\n") {
				continue
			}
		} else if a.Kind() == "invocation_expression" || !strings.Contains(x.b.text(a), "/") || strings.Contains(x.b.text(a), " ") {
			continue
		}
		if len(v) > 0 && !v[0].dyn && !strings.HasPrefix(v[0].lit, "http") {
			v = append(strVal{{dyn: true, param: -1}}, csLeadSlash(v)...)
		}
		record(i, v)
	}
}

// eval evaluates a C# string expression; see extractHTTPCSharpClients.
func (x *csClients) eval(n *tree_sitter.Node, scope *csScope, depth int) strVal {
	if n == nil || depth > csMaxEval {
		return dynVal()
	}
	switch n.Kind() {
	case "string_literal":
		var sb strings.Builder
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c.Kind() == "string_literal_content" {
				sb.WriteString(x.b.text(c))
			}
		}
		return litVal(sb.String())
	case "verbatim_string_literal":
		return litVal(strings.TrimSuffix(strings.TrimPrefix(x.b.text(n), `@"`), `"`))
	case "raw_string_literal":
		var sb strings.Builder
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c.Kind() == "raw_string_content" {
				sb.WriteString(x.b.text(c))
			}
		}
		return litVal(sb.String())
	case "interpolated_string_expression":
		var out strVal
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			switch c.Kind() {
			case "string_content":
				out = append(out, litVal(x.b.text(c))...)
			case "interpolation":
				var expr *tree_sitter.Node
				for j := uint(0); j < c.NamedChildCount(); j++ {
					if e := c.NamedChild(j); e.Kind() != "interpolation_brace" && e.Kind() != "interpolation_alignment_clause" && e.Kind() != "interpolation_format_clause" {
						expr = e
						break
					}
				}
				out = append(out, x.eval(expr, scope, depth+1)...)
			}
		}
		return out
	case "binary_expression":
		left, right := field(n, "left"), field(n, "right")
		switch x.b.text(field(n, "operator")) {
		case "+":
			return append(append(strVal{}, x.eval(left, scope, depth+1)...), x.eval(right, scope, depth+1)...)
		case "??":
			l, r := x.eval(left, scope, depth+1), x.eval(right, scope, depth+1)
			return dynVal(append(l.tokens(), r.tokens()...)...)
		}
		return dynVal()
	case "parenthesized_expression", "cast_expression", "checked_expression":
		if n.NamedChildCount() > 0 {
			return x.eval(n.NamedChild(n.NamedChildCount()-1), scope, depth+1)
		}
	case "identifier":
		name := x.b.text(n)
		if scope != nil {
			if i, ok := scope.params[name]; ok {
				return paramVal(i)
			}
			if v := scope.locals[name]; v != nil {
				return x.eval(v, scope, depth+1)
			}
		}
		if v := x.classField(scope, name); v != nil {
			return x.eval(v, nil, depth+1)
		}
		if v := x.consts[name]; v != nil {
			return x.eval(v, nil, depth+1)
		}
		if csConstLike(name) {
			return constVal(name, name)
		}
		return dynVal(name)
	case "member_access_expression":
		name := x.b.text(field(n, "name"))
		if e := field(n, "expression"); e != nil && (e.Kind() == "this" || e.Kind() == "this_expression") {
			if v := x.classField(scope, name); v != nil {
				return x.eval(v, nil, depth+1)
			}
		}
		if v := x.consts[name]; v != nil {
			return x.eval(v, nil, depth+1)
		}
		if q := csConstQualifier(x.b, field(n, "expression")); q != "" && csConstLike(name) {
			return constVal(name, q+"."+name)
		}
		return dynVal(name)
	case "object_creation_expression", "implicit_object_creation_expression":
		// `new Uri(...)`, or target-typed `new(...)` assigned to a Uri
		// (`o.BaseAddress = new("https+http://ordering-api")`).
		if n.Kind() == "object_creation_expression" && !strings.HasSuffix(x.b.text(field(n, "type")), "Uri") {
			return dynVal()
		}
		args := csArgs(n)
		switch {
		case len(args) >= 2 && !strings.Contains(x.b.text(args[1]), "UriKind"):
			// new Uri(baseUri, "relative")
			base := x.eval(args[0], scope, depth+1)
			rel := x.eval(args[1], scope, depth+1)
			if lit, ok := base.literal(); ok && strings.Contains(lit, "://") {
				if !strings.HasSuffix(lit, "/") && len(rel) > 0 && !rel[0].dyn && !strings.HasPrefix(rel[0].lit, "/") {
					lit = lit[:strings.LastIndex(lit, "/")+1]
				}
				return append(litVal(strings.TrimSuffix(lit, "/")), csLeadSlash(rel)...)
			}
			return append(base, csLeadSlash(rel)...)
		case len(args) >= 1:
			return x.eval(args[0], scope, depth+1)
		}
	case "element_access_expression":
		// config["Services:Orders"], _configuration["ORDERS_URL"]
		recv := strings.ToLower(x.b.text(field(n, "expression")))
		if strings.Contains(recv, "config") || strings.Contains(recv, "setting") {
			if sub := field(n, "subscript"); sub != nil && sub.NamedChildCount() > 0 {
				if a := sub.NamedChild(0); a.NamedChildCount() > 0 {
					if key, ok := x.eval(a.NamedChild(a.NamedChildCount()-1), nil, depth+1).literal(); ok {
						return x.configRead(key, scope)
					}
				}
			}
		}
		return dynVal()
	case "invocation_expression":
		fn := field(n, "function")
		args := csArgs(n)
		name := ""
		if fn != nil && fn.Kind() == "member_access_expression" {
			name = x.csMethodName(fn)
		} else if fn != nil {
			name = x.b.text(fn)
		}
		switch name {
		case "GetEnvironmentVariable":
			if len(args) > 0 {
				if env, ok := x.eval(args[0], nil, depth+1).literal(); ok {
					x.rec.envRead(env, scopeNode(scope), lineOf(n))
					return dynVal(env)
				}
			}
		case "GetValue", "GetConnectionString":
			if len(args) > 0 {
				if key, ok := x.eval(args[0], nil, depth+1).literal(); ok {
					return x.configRead(key, scope)
				}
			}
		case "ToString", "TrimEnd", "TrimStart", "Trim":
			if fn != nil && fn.Kind() == "member_access_expression" {
				return x.eval(field(fn, "expression"), scope, depth+1)
			}
		}
		return x.helperCall(n, scope, depth)
	}
	return dynVal()
}

// csNoHelper are library types whose static methods never build a path
// Synapse can read.
var csNoHelper = map[string]bool{
	"Uri": true, "WebUtility": true, "HttpUtility": true, "UrlEncoder": true, "string": true, "String": true,
	"Convert": true, "Path": true, "Environment": true, "JsonSerializer": true, "Guid": true,
}

// helperCall is a call to a method that may return a string built from its
// arguments: `_paths.Items(t)`, `Routes.Items(t)`, `Items(t)`. Until the
// index evaluates it, it is a runtime value named by the method. Calls with
// named, ref or out arguments are not evaluated.
func (x *csClients) helperCall(n *tree_sitter.Node, scope *csScope, depth int) strVal {
	fn := field(n, "function")
	if fn == nil {
		return dynVal()
	}
	name, ref := x.b.text(fn), ""
	switch fn.Kind() {
	case "identifier":
		ref = name
	case "generic_name":
		if fn.NamedChildCount() > 0 {
			name = x.b.text(fn.NamedChild(0))
		}
	case "member_access_expression":
		name = x.csMethodName(fn)
		ref = name
		if e := field(fn, "expression"); csNoHelper[x.b.text(e)] {
			ref = ""
		} else if q := csConstQualifier(x.b, e); q != "" {
			ref = lastDotted(q) + "." + name
		}
	}
	if ref == "" || !isIdentWord(name) {
		return dynVal(name)
	}
	list := field(n, "arguments")
	if list == nil {
		return dynVal(name)
	}
	var args []strVal
	for i := uint(0); i < list.NamedChildCount(); i++ {
		a := list.NamedChild(i)
		if a == nil || a.Kind() != "argument" {
			continue
		}
		if a.NamedChildCount() != 1 || a.ChildCount() != 1 {
			return dynVal(name)
		}
		args = append(args, x.eval(a.NamedChild(0), scope, depth+1))
	}
	return strVal{{dyn: true, tokens: []string{name}, param: -1, call: ref, args: args}}
}

// urlHelper records what a method that returns a string returns
// (PropURLHelper), when its body is one expression or a block with a single
// return and no reassigned variable. Extension methods and params arrays
// are left out: their arguments don't line up with their parameters.
func (x *csClients) urlHelper(fn *tree_sitter.Node, scope *csScope) {
	if fn.Kind() != "method_declaration" || !csStringType(x.b.text(field(fn, "returns"))) {
		return
	}
	owner := x.rec.ownerOfSpan(fn)
	if owner == "" {
		return
	}
	body := field(fn, "body")
	if body == nil {
		x.b.setProp(owner, PropURLHelper, URLHelperNoBody)
		return
	}
	required, total := 0, 0
	if ps := field(fn, "parameters"); ps != nil {
		for i := uint(0); i < ps.NamedChildCount(); i++ {
			p := ps.NamedChild(i)
			if p == nil || p.Kind() == "comment" {
				continue
			}
			if p.Kind() != "parameter" {
				return // params string[] parts
			}
			for j := uint(0); j < p.NamedChildCount(); j++ {
				if m := p.NamedChild(j); m.Kind() == "modifier" {
					return // this, ref, out, in
				}
			}
			total++
			if !strings.Contains(x.b.text(p), "=") {
				required = total
			}
		}
	}
	ret := csReturned(body)
	if ret == nil {
		return
	}
	v := x.eval(ret, scope, 0)
	// A query string never names the route: drop it and what follows.
	for i, p := range v {
		if j := strings.IndexByte(p.lit, '?'); !p.dyn && j >= 0 {
			v = append(append(strVal{}, v[:i]...), litVal(p.lit[:j+1])...)
			break
		}
	}
	if v.literals() == "" && !v.hasHelperCall() && !v.hasConst() || strings.ContainsAny(v.literals(), " \t\n") {
		return
	}
	if tmpl, ok := v.template(true); ok {
		x.b.setProp(owner, PropURLHelper, EncodeRecord(strconv.Itoa(required), strconv.Itoa(total), tmpl))
	}
}

// csReturned is the one expression a method body returns, or nil when it has
// several returns or assigns to a variable (the value then depends on more
// than the declarations eval reads).
func csReturned(body *tree_sitter.Node) *tree_sitter.Node {
	if body.Kind() == "arrow_expression_clause" {
		return body.NamedChild(0)
	}
	var ret *tree_sitter.Node
	returns, assigned := 0, false
	walkLocalScope(body, func(n *tree_sitter.Node) {
		switch n.Kind() {
		case "return_statement":
			returns++
			if n.NamedChildCount() > 0 {
				ret = n.NamedChild(0)
			}
		case "assignment_expression":
			if l := field(n, "left"); l != nil && l.Kind() == "identifier" {
				assigned = true
			}
		}
	})
	if returns != 1 || assigned {
		return nil
	}
	return ret
}

// csStringType reports a type a URL is held in: string or Uri.
func csStringType(t string) bool {
	switch strings.TrimPrefix(strings.TrimSuffix(t, "?"), "System.") {
	case "string", "String", "Uri":
		return true
	}
	return false
}

// stringParam reports that the scope's method's parameter i is a string or
// a Uri.
func (x *csClients) stringParam(scope *csScope, i int) bool {
	return csStringType(x.paramType(scope, i))
}

// verbParam reports a parameter that may hold an HTTP verb.
func (x *csClients) verbParam(scope *csScope, i int) bool {
	t := strings.TrimSuffix(x.paramType(scope, i), "?")
	return csStringType(t) || t == "HttpMethod" || strings.HasSuffix(t, ".HttpMethod")
}

// paramType is the declared type of the scope's method's parameter i.
func (x *csClients) paramType(scope *csScope, i int) string {
	if scope.fn == nil {
		return ""
	}
	ps := field(scope.fn, "parameters")
	if ps == nil {
		return ""
	}
	idx := 0
	for j := uint(0); j < ps.NamedChildCount(); j++ {
		p := ps.NamedChild(j)
		if p == nil || p.Kind() != "parameter" {
			continue
		}
		if idx == i {
			return x.b.text(field(p, "type"))
		}
		idx++
	}
	return ""
}

// csConstLike reports a PascalCase name, the way C# names constants and
// static members; fields such as _baseUrl and locals are camelCase.
func csConstLike(name string) bool {
	return name != "" && name[0] >= 'A' && name[0] <= 'Z'
}

// csConstQualifier is the type part of a qualified constant use
// (Routes.ItemsBase, Api.Routes.ItemsBase), or "" when the receiver is an
// instance (this, _options, a call).
func csConstQualifier(b *builder, e *tree_sitter.Node) string {
	if e == nil {
		return ""
	}
	switch e.Kind() {
	case "identifier", "member_access_expression", "qualified_name", "alias_qualified_name":
	default:
		return ""
	}
	q := strings.TrimPrefix(b.text(e), "global::")
	for _, part := range strings.Split(q, ".") {
		if !csConstLike(part) || !isIdentWord(part) {
			return ""
		}
	}
	return q
}

func isIdentWord(s string) bool {
	for _, r := range s {
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return s != ""
}

// configRead is a configuration key read: ASP.NET Core loads key A:B from
// the environment variable A__B, so that is its token.
func (x *csClients) configRead(key string, scope *csScope) strVal {
	env := strings.ReplaceAll(key, ":", "__")
	if !isTokenWord(strings.ToUpper(env)) {
		return dynVal()
	}
	x.rec.envRead(env, scopeNode(scope), 0)
	return dynVal(env)
}
