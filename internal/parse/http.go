package parse

import (
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// HTTP records are list props written at parse time and resolved at index
// time into route operations and client call sites (see internal/index
// resolve_http.go). Each value is one record: fields joined by '|', with ','
// and '|' escaped so records survive the comma-separated list encoding.
const (
	// PropHTTPRoutes (module): METHOD|path|router|handler|line|tag. tag
	// "msw" marks a mock handler (Mock Service Worker), not a served route.
	PropHTTPRoutes = "http_routes"
	// PropHTTPRouters (module): var|prefix|exported|kind. A router or app
	// created in this file, with its own prefix (APIRouter(prefix=...)); kind
	// "router" is only reachable where something mounts it.
	PropHTTPRouters = "http_routers"
	// PropHTTPMounts (module): prefix|router|target|specs. `router` mounts
	// `target` (a local router, or one imported from one of specs) at prefix.
	PropHTTPMounts = "http_mounts"
	// PropHTTPCalls (function, method or module): kind|callee|arg|METHOD|
	// tokens|tail|param|line. kind "direct" is a call to an HTTP client;
	// "wrapper" is a call to a function that may wrap one, passing a path in
	// argument arg (a tail, or the caller's own parameter param).
	//
	// kind HTTPCallMaybe (C#) is a call to a method HttpClient has (callee)
	// on a receiver whose type this file does not say. arg then names the
	// receiver: ReceiverMember+"Class.name" for a member that Class does not
	// declare here, or ReceiverResult+"Method" for what Method returns. The
	// index keeps it as a direct call when the receiver is an HttpClient.
	//
	// C# records may have three more fields: 8 and 9 (base tokens and URL
	// template, see ConstMarker), empty when unused, and 10, the HTTP verbs
	// the call passes as arguments (see VerbArgs). For a HTTPCallMaybe record
	// with a param, field 10 is instead the method_arg of PropHTTPWrapper.
	PropHTTPCalls = "http_calls"
	// PropHTTPSettled (function, method or module, written by the index):
	// the lines of the HTTPCallMaybe records that are HttpClient calls.
	PropHTTPSettled = "http_settled"
	// PropHTTPClientMembers (C# type): name|private|base|tokens|tail. A
	// member declared HttpClient. private is "1" when derived classes cannot
	// use it. The BaseAddress the class sets on it is base when it is a
	// literal, else tokens and tail.
	PropHTTPClientMembers = "http_client_members"
	// PropHTTPWrapper (function or method): arg|METHOD|tokens[|method_arg].
	// The function sends an HTTP request to a path taken from its parameter
	// arg. method_arg (C#) is the parameter that gives the request's HTTP
	// method, which is then AnyMethod here.
	PropHTTPWrapper = "http_wrapper"
	// PropURLHelper (C# method): required|params|template. The method returns
	// a string built only from literals, constants, runtime values, its
	// parameters and other methods' strings (see url_template.go); a call
	// passes between required and params arguments. An interface or abstract
	// method that returns a string has the single field URLHelperNoBody.
	PropURLHelper = "url_helper"
	// PropHTTPClients (function, method or module, written by the index): the
	// resolved client calls, METHOD|tokens|tail|line.
	PropHTTPClients = "http_clients"
	// PropHTTPWrapperUnresolved (function, method or module, written by the
	// index): the "wrapper" records of PropHTTPCalls that became no client
	// call, callee|arg|METHOD|tail|line|reason (a Wrapper* reason).
	PropHTTPWrapperUnresolved = "http_wrapper_unresolved"
	// PropHTTPImports (module): local|orig|specs. An imported name that may be
	// a router re-exported to the file that mounts it (a package __init__).
	PropHTTPImports = "http_imports"
	// PropNextRoute (module): HTTP methods exported by a Next.js route file.
	PropNextRoute = "next_route_methods"
	// PropEnvReads (module): environment variable names the file reads.
	PropEnvReads = "env_reads"
	// PropEnvAliases (module): FIELD=ALIAS pairs from settings classes whose
	// fields load from differently named environment variables.
	PropEnvAliases = "env_aliases"
	// PropHTTPTypedBases (module): class|base. A C# typed client registered
	// with a literal BaseAddress (`AddHttpClient<OrderingService>(c =>
	// c.BaseAddress = new("https+http://ordering-api"))`).
	PropHTTPTypedBases = "http_typed_bases"
)

// HTTPCallMaybe is the PropHTTPCalls kind of a call whose receiver may be an
// HttpClient; ReceiverMember and ReceiverResult start its receiver field.
const (
	HTTPCallMaybe  = "maybe"
	ReceiverMember = "member:"
	ReceiverResult = "result:"
)

// Reasons a recorded wrapper call became no client call
// (PropHTTPWrapperUnresolved).
const (
	// WrapperRouteDeclaration: the call declares a route in this file
	// (`app.MapGet("/items", ...)`), so it sends nothing.
	WrapperRouteDeclaration = "route_declaration"
	// WrapperNotDeclared: no function or method in the repo has the callee's
	// name. It comes from a library or from another workspace member.
	WrapperNotDeclared = "not_declared"
	// WrapperCallUnresolved: the repo declares a function of that name, but
	// the call has no calls edge to one.
	WrapperCallUnresolved = "call_unresolved"
	// WrapperNoRequest: the call reaches a function that no HTTP request was
	// found in. It may send none.
	WrapperNoRequest = "no_request_found"
	// WrapperOtherArgument: the function sends a request, but takes the path
	// from another parameter than the one this call passes it in.
	WrapperOtherArgument = "other_argument"
	// WrapperURLUnresolved: the URL is built from a constant or helper method
	// that could not be read.
	WrapperURLUnresolved = "url_unresolved"
)

// TypedClientToken is the base token of a C# typed client's call when its
// BaseAddress is not set in the same file: TYPEDCLIENT_ORDERINGSERVICE for
// class OrderingService. The index swaps it for the base that a
// PropHTTPTypedBases record gives.
func TypedClientToken(class string) string {
	return TypedClientPrefix + strings.ToUpper(class)
}

// TypedClientPrefix starts a TypedClientToken.
const TypedClientPrefix = "TYPEDCLIENT_"

// TypedClientRootedToken goes with a TypedClientToken when the call's path
// starts with "/": HttpClient resolves it against the base's host only, so
// the base's path is not prepended.
const TypedClientRootedToken = TypedClientPrefix + "_ROOTED"

// HostTokenPrefix starts the token that names a call's host when the index
// knows it from a typed client's base (HOST_ORDERING_API for
// https+http://ordering-api). Binding links the call to the workspace
// member with that name; otherwise the token is ignored.
const HostTokenPrefix = "HOST_"

// HostToken returns the host token for host (ordering-api -> HOST_ORDERING_API).
func HostToken(host string) string {
	return HostTokenPrefix + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(host))
}

// URLHelperNoBody is the PropURLHelper of a method with no body.
const URLHelperNoBody = "-"

// AnyMethod matches every HTTP method (Express `all`, an unknown method).
const AnyMethod = "*"

// SameOriginToken is the token of a client call whose URL is a root-relative
// literal ('/api/users', `/api/users/${id}`): it has no base, so it goes to
// the origin that served the caller (a Next.js page calling its own app/api
// route). Through a wrapper it is unioned with the wrapper's base tokens, so
// a call is same-origin only when this is its only token.
const SameOriginToken = "/"

// AbsoluteURLToken is the token of a client call whose URL is an absolute
// literal ('https://orders.example.com/api/orders/{}', with same-file
// constants inlined): the tail is the whole path, with no part left for a
// base URL to supply. Like SameOriginToken, a call has it only when it is the
// call's only token.
const AbsoluteURLToken = "//"

var recordEscaper = strings.NewReplacer("%", "%25", ",", "%2C", "|", "%7C")
var recordUnescaper = strings.NewReplacer("%2C", ",", "%7C", "|", "%25", "%")

// EncodeRecord joins fields into one list-prop value.
func EncodeRecord(fields ...string) string {
	out := make([]string, len(fields))
	for i, f := range fields {
		out[i] = recordEscaper.Replace(f)
	}
	return strings.Join(out, "|")
}

// DecodeRecords splits a list prop into its records' fields.
func DecodeRecords(prop string) [][]string {
	if prop == "" {
		return nil
	}
	var out [][]string
	for _, rec := range strings.Split(prop, ",") {
		if rec == "" {
			continue
		}
		fields := strings.Split(rec, "|")
		for i, f := range fields {
			fields[i] = recordUnescaper.Replace(f)
		}
		out = append(out, fields)
	}
	return out
}

// JoinTokens and SplitTokens encode a token set inside one record field.
func JoinTokens(tokens []string) string { return strings.Join(tokens, ";") }

func SplitTokens(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ";")
}

// NormalizeHTTPPath turns a route or client path into the form routes are
// matched on: no query or fragment, no empty or trailing segments, and every
// parameter (:id, {id}, [id], an interpolated value) written as {}.
func NormalizeHTTPPath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	var segs []string
	for _, s := range strings.Split(p, "/") {
		switch {
		case s == "":
			continue
		case strings.HasPrefix(s, ":"),
			strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}"),
			strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"),
			strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">"), // Flask <int:id>
			strings.Contains(s, "{}"):
			s = "{}"
		}
		segs = append(segs, s)
	}
	return "/" + strings.Join(segs, "/")
}

// isHTTPVerb reports a lowercase HTTP method name used as a client or router
// method (get, post, ...).
func isHTTPVerb(s string) bool {
	switch s {
	case "get", "post", "put", "patch", "delete", "head", "options":
		return true
	}
	return false
}

// VerbArgs are the HTTP verbs a call passes as arguments, by argument
// position: Send(HttpMethod.Post, url) is {0: "POST"}, and Send(m, url),
// where m is the caller's own parameter 2, is {0: "$2"}.
type VerbArgs map[int]string

// VerbParam is a VerbArgs value for the enclosing function's parameter i.
func VerbParam(i int) string { return "$" + strconv.Itoa(i) }

// Param returns the parameter a VerbArgs value names, if it names one.
func (v VerbArgs) Param(arg int) (int, bool) {
	s, ok := strings.CutPrefix(v[arg], "$")
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(s)
	return i, err == nil
}

// Encode writes the verbs as one record field: 0=POST;1=$2.
func (v VerbArgs) Encode() string {
	args := make([]int, 0, len(v))
	for a := range v {
		args = append(args, a)
	}
	sort.Ints(args)
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = strconv.Itoa(a) + "=" + v[a]
	}
	return strings.Join(out, ";")
}

// DecodeVerbArgs reads what Encode wrote.
func DecodeVerbArgs(s string) VerbArgs {
	out := VerbArgs{}
	for _, f := range SplitTokens(s) {
		a, verb, ok := strings.Cut(f, "=")
		if i, err := strconv.Atoi(a); ok && err == nil {
			out[i] = verb
		}
	}
	return out
}

// VerbInName is the HTTP verb in a PascalCase or camelCase name, when
// exactly one of its words is one: HttpPostAsync is POST. SendAsync,
// PostponeAsync and GetOrPost are AnyMethod.
func VerbInName(name string) string {
	upper := func(i int) bool { return i < len(name) && name[i] >= 'A' && name[i] <= 'Z' }
	lower := func(i int) bool { return i < len(name) && name[i] >= 'a' && name[i] <= 'z' }
	verb := AnyMethod
	for start := 0; start < len(name); {
		end := start + 1
		switch {
		case lower(start), upper(start) && lower(end): // post, Post
			for lower(end) {
				end++
			}
		case upper(start): // HTTP in HTTPPost: up to the next word's capital
			for upper(end) && !lower(end+1) {
				end++
			}
		}
		switch w := strings.ToUpper(name[start:end]); w {
		case "GET", "POST", "PUT", "PATCH", "DELETE":
			if verb != AnyMethod {
				return AnyMethod
			}
			verb = w
		}
		start = end
	}
	return verb
}

// verbHint guesses the method of a wrapper call from its name: apiGet,
// get_json, _post -> GET, GET, POST. Unknown is AnyMethod.
func verbHint(name string) string {
	l := strings.ToLower(name)
	if i := strings.LastIndex(l, "."); i >= 0 {
		l = l[i+1:]
	}
	for _, v := range []string{"delete", "patch", "post", "put", "get"} {
		if strings.HasPrefix(l, v) || strings.HasSuffix(l, v) || strings.HasPrefix(strings.TrimLeft(l, "_"), v) {
			return strings.ToUpper(v)
		}
	}
	return AnyMethod
}

// strPiece is one part of a statically evaluated string: literal text, or a
// dynamic value with the identifiers it was built from (tokens) or the
// enclosing function's parameter it came from (param >= 0).
type strPiece struct {
	lit    string
	dyn    bool
	tokens []string
	param  int
	// cnst names a constant this file can't evaluate (Routes.ItemsBase):
	// the index fills in its value from the constant it references.
	cnst string
	// call names a method whose returned string the index may evaluate
	// (`_paths.Items(t)`), and args are its arguments' values.
	call string
	args []strVal
}

type strVal []strPiece

func litVal(s string) strVal { return strVal{{lit: s, param: -1}} }

func dynVal(tokens ...string) strVal {
	return strVal{{dyn: true, tokens: tokens, param: -1}}
}

func paramVal(i int) strVal { return strVal{{dyn: true, param: i}} }

// constVal is a name that may be a string constant declared in another
// file. Until the index resolves it, it is a dynamic piece with token name.
func constVal(name, ref string) strVal {
	return strVal{{dyn: true, tokens: []string{name}, param: -1, cnst: ref}}
}

// ConstMarker brackets a constant's name in a client call's URL template
// (record fields 8 and 9): /api/§Routes.ItemsBase§/{}/items.
const ConstMarker = "§"

// urlTemplate is a URL with constants from other files and calls to helper
// methods left as named markers, for the index to fill in (see
// url_template.go): the base tokens before the first of them, and the rest.
// It is empty when the URL has neither, or when a parameter follows the base
// (a wrapper).
func urlTemplate(v strVal) (tokens []string, tmpl string) {
	named := func(p strPiece) bool { return p.cnst != "" || p.call != "" }
	has := false
	for _, p := range v {
		has = has || named(p)
	}
	if !has {
		return nil, ""
	}
	i := 0
	for i < len(v) && v[i].dyn && v[i].param < 0 && !named(v[i]) {
		tokens = append(tokens, v[i].tokens...)
		i++
	}
	if i == len(v) || v[i].dyn && !named(v[i]) {
		return nil, ""
	}
	tmpl, ok := v[i:].template(false)
	if !ok {
		return nil, ""
	}
	return tokens, tmpl
}

func (v strVal) tokens() []string {
	var out []string
	for _, p := range v {
		out = append(out, p.tokens...)
	}
	return out
}

// literal returns the value when it is fully static.
func (v strVal) literal() (string, bool) {
	var sb strings.Builder
	for _, p := range v {
		if p.dyn {
			return "", false
		}
		sb.WriteString(p.lit)
	}
	return sb.String(), true
}

// render writes dynamic pieces as {} (a path parameter).
func (v strVal) render() string {
	var sb strings.Builder
	for _, p := range v {
		if p.dyn {
			sb.WriteString("{}")
		} else {
			sb.WriteString(p.lit)
		}
	}
	return sb.String()
}

// splitURL reads a client URL as base + tail. Leading dynamic pieces are the
// base (an env var, a config field, a normalizer call) and their tokens name
// it; the rest, from the first literal, is the path tail. A leading parameter
// means the URL is passed in (param >= 0, no tail): the function is a wrapper.
func splitURL(v strVal) (tokens []string, tail string, param int) {
	tokens, tail, param, _ = splitURLOrigin(v)
	return tokens, tail, param
}

// splitURLOrigin is splitURL that also reports where a URL with no base
// before it starts: SameOriginToken for a literal starting with a single
// '/', AbsoluteURLToken for an 'http(s)://host/...' literal, else "".
func splitURLOrigin(v strVal) (tokens []string, tail string, param int, origin string) {
	param = -1
	i := 0
	for i < len(v) && v[i].dyn && v[i].param < 0 {
		tokens = append(tokens, v[i].tokens...)
		i++
	}
	if i < len(v) && v[i].dyn && v[i].param >= 0 {
		for _, p := range v[i+1:] {
			if !p.dyn && strings.TrimSpace(p.lit) != "" && !strings.HasPrefix(p.lit, "?") {
				// `${base}${path}/x`: more path after the parameter.
				return tokens, "", -1, ""
			}
		}
		return tokens, "", v[i].param, ""
	}
	rest := strVal(v[i:]).render()
	if i == 0 {
		switch {
		case strings.HasPrefix(rest, "http://"), strings.HasPrefix(rest, "https://"):
			rest = strings.SplitN(rest, "://", 2)[1]
			slash := strings.Index(rest, "/")
			if slash < 0 {
				return tokens, "", -1, ""
			}
			rest = rest[slash:]
			origin = AbsoluteURLToken
		case strings.HasPrefix(rest, "//"):
			return tokens, "", -1, "" // protocol-relative: another host
		case !strings.HasPrefix(rest, "/"):
			// 'api/v1/users': relative to a base or page this call doesn't
			// show. Read it under '/' with no origin, so binding infers it
			// by suffix and never as an exact same-origin path.
			if !isRelativeAPIPath(rest) {
				return tokens, "", -1, ""
			}
			rest = "/" + rest
		default:
			origin = SameOriginToken
		}
	} else if rest != "" && !strings.HasPrefix(rest, "/") && !strings.HasPrefix(rest, "?") {
		rest = "/" + rest
	}
	tail = NormalizeHTTPPath(rest)
	if !hasLiteralSegment(tail) {
		return tokens, "", -1, "" // `${a}/${b}` is a key, not a route path
	}
	return tokens, tail, -1, origin
}

// originTokens adds SameOriginToken or AbsoluteURLToken (origin) to a call
// with no other base tokens.
func originTokens(tokens []string, origin string) []string {
	if origin != "" && len(tokens) == 0 {
		return []string{origin}
	}
	return tokens
}

// IsSameOrigin reports a resolved call whose only token is SameOriginToken.
func IsSameOrigin(tokens []string) bool {
	return len(tokens) == 1 && tokens[0] == SameOriginToken
}

// IsAbsoluteURL reports a resolved call whose only token is AbsoluteURLToken.
func IsAbsoluteURL(tokens []string) bool {
	return len(tokens) == 1 && tokens[0] == AbsoluteURLToken
}

// cleanTokens upper-cases identifier tokens (env names compare that way;
// pydantic loads backend_base_url from BACKEND_BASE_URL), drops noise and
// sorts them.
func cleanTokens(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range in {
		t = strings.ToUpper(strings.TrimSpace(t))
		if len(t) < 2 || seen[t] || !isTokenWord(t) {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

func isTokenWord(s string) bool {
	for _, r := range s {
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// httpRecorder collects a file's HTTP records and writes them to the builder.
type httpRecorder struct {
	b      *builder
	module graph.NodeID
	// owners are the file's functions and methods, smallest span last wins.
	owners []ownerSpan
}

type ownerSpan struct {
	id         graph.NodeID
	start, end int
}

func newHTTPRecorder(b *builder, module graph.NodeID) *httpRecorder {
	r := &httpRecorder{b: b, module: module}
	for id, n := range b.nodes {
		if n.Kind != KindFunction && n.Kind != KindMethod {
			continue
		}
		s, _ := strconv.Atoi(n.Props["start_line"])
		e, _ := strconv.Atoi(n.Props["end_line"])
		if s > 0 && e >= s {
			r.owners = append(r.owners, ownerSpan{id: id, start: s, end: e})
		}
	}
	sort.Slice(r.owners, func(i, j int) bool { return r.owners[i].id < r.owners[j].id })
	return r
}

// ownerAt is the innermost function or method spanning line, else the module.
func (r *httpRecorder) ownerAt(line int) graph.NodeID {
	best := r.module
	bestSize := -1
	for _, o := range r.owners {
		if line < o.start || line > o.end {
			continue
		}
		if size := o.end - o.start; bestSize < 0 || size < bestSize {
			best, bestSize = o.id, size
		}
	}
	return best
}

// ownerOfSpan is the function or method declared exactly at a function
// node's span, if any (an anonymous callback has none).
func (r *httpRecorder) ownerOfSpan(fn *tree_sitter.Node) graph.NodeID {
	if fn == nil {
		return ""
	}
	start, end := lineOf(fn), int(fn.EndPosition().Row)+1
	for _, o := range r.owners {
		if o.start == start && o.end == end {
			return o.id
		}
	}
	return ""
}

// recordOwner is the declaration a call belongs to: the function whose body
// it is in, else the innermost declaration spanning it, else the module.
func (r *httpRecorder) recordOwner(scopeFn *tree_sitter.Node, line int) graph.NodeID {
	if id := r.ownerOfSpan(scopeFn); id != "" {
		return id
	}
	return r.ownerAt(line)
}

func lineOf(n *tree_sitter.Node) int { return int(n.StartPosition().Row) + 1 }

func (r *httpRecorder) route(method, path, router, handler string, line int) {
	r.taggedRoute(method, path, router, handler, line, "")
}

// RouteTagMSW marks a route record registered on Mock Service Worker's
// http or rest object: a mock of another service's route.
const RouteTagMSW = "msw"

func (r *httpRecorder) taggedRoute(method, path, router, handler string, line int, tag string) {
	fields := []string{method, path, router, handler, strconv.Itoa(line)}
	if tag != "" {
		fields = append(fields, tag)
	}
	r.b.addListProp(r.module, PropHTTPRoutes, EncodeRecord(fields...))
}

func (r *httpRecorder) router(name, prefix string, exported bool, kind string) {
	exp := ""
	if exported {
		exp = "1"
	}
	r.b.addListProp(r.module, PropHTTPRouters, EncodeRecord(name, prefix, exp, kind))
}

func (r *httpRecorder) mount(prefix, router, target string, specs []string) {
	r.b.addListProp(r.module, PropHTTPMounts, EncodeRecord(prefix, router, target, strings.Join(specs, ";")))
}

// envRead records an env var read in the file and, inside a declaration, on
// that declaration too, so a base-URL helper called from another file
// (getBackendUrl()) still names the env var it reads.
func (r *httpRecorder) envRead(name string, scopeFn *tree_sitter.Node, line int) {
	if name == "" {
		return
	}
	name = strings.ToUpper(name)
	r.b.addListProp(r.module, PropEnvReads, name)
	if line > 0 {
		if owner := r.recordOwner(scopeFn, line); owner != r.module {
			r.b.addListProp(owner, PropEnvReads, name)
		}
	}
}

// direct records a call to an HTTP client; a URL taken from the enclosing
// function's parameter makes that function a wrapper instead.
func (r *httpRecorder) direct(method string, url strVal, extraTokens []string, line int, scopeFn *tree_sitter.Node) {
	r.directVerb(method, -1, url, extraTokens, line, scopeFn)
}

// directVerb is direct for a request whose HTTP method may come from the
// enclosing function's parameter methodArg (-1 when it does not).
func (r *httpRecorder) directVerb(method string, methodArg int, url strVal, extraTokens []string, line int, scopeFn *tree_sitter.Node) {
	tokens, tail, param, origin := splitURLOrigin(url)
	tokens = cleanTokens(append(tokens, extraTokens...))
	if param >= 0 {
		if owner := r.ownerOfSpan(scopeFn); owner != "" {
			fields := []string{strconv.Itoa(param), method, JoinTokens(tokens)}
			if methodArg >= 0 {
				fields = append(fields, strconv.Itoa(methodArg))
			}
			r.b.addListProp(owner, PropHTTPWrapper, EncodeRecord(fields...))
		}
		return
	}
	ctokens, tmpl := urlTemplate(url)
	if tail == "" && tmpl == "" {
		return
	}
	fields := []string{"direct", "", "", method, JoinTokens(originTokens(tokens, origin)), tail, "", strconv.Itoa(line)}
	if tmpl != "" {
		fields = append(fields, JoinTokens(cleanTokens(append(ctokens, extraTokens...))), tmpl)
	}
	r.b.addListProp(r.recordOwner(scopeFn, line), PropHTTPCalls, EncodeRecord(fields...))
}

// maybeDirect records a call to callee on a receiver that only the index can
// type (HTTPCallMaybe). A URL taken from the enclosing function's parameter
// is kept as that parameter: the function is a wrapper if the receiver is an
// HttpClient, and methodArg its parameter that gives the method (or -1).
func (r *httpRecorder) maybeDirect(callee, receiver, method string, methodArg int, url strVal, line int, scopeFn *tree_sitter.Node) {
	tokens, tail, param, origin := splitURLOrigin(url)
	tokens = cleanTokens(tokens)
	if param >= 0 {
		if owner := r.ownerOfSpan(scopeFn); owner != "" {
			fields := []string{HTTPCallMaybe, callee, receiver, method, JoinTokens(tokens), "", strconv.Itoa(param), strconv.Itoa(line)}
			if methodArg >= 0 {
				fields = append(fields, "", "", strconv.Itoa(methodArg))
			}
			r.b.addListProp(owner, PropHTTPCalls, EncodeRecord(fields...))
		}
		return
	}
	ctokens, tmpl := urlTemplate(url)
	if tail == "" && tmpl == "" {
		return
	}
	fields := []string{HTTPCallMaybe, callee, receiver, method, JoinTokens(originTokens(tokens, origin)), tail, "", strconv.Itoa(line)}
	if tmpl != "" {
		fields = append(fields, JoinTokens(cleanTokens(ctokens)), tmpl)
	}
	r.b.addListProp(r.recordOwner(scopeFn, line), PropHTTPCalls, EncodeRecord(fields...))
}

// wrapperDef marks the function at scopeFn as a wrapper that sends a request
// to the path in its parameter param, with a base named by tokens (written
// as given: AbsoluteURLToken survives).
func (r *httpRecorder) wrapperDef(scopeFn *tree_sitter.Node, param int, method string, tokens []string) {
	if owner := r.ownerOfSpan(scopeFn); owner != "" {
		r.b.addListProp(owner, PropHTTPWrapper, EncodeRecord(strconv.Itoa(param), method, JoinTokens(tokens)))
	}
}

// wrapperCall records a call that passes a path (or the caller's own path
// parameter) to a function that may be an HTTP wrapper.
func (r *httpRecorder) wrapperCall(callee string, arg int, method string, url strVal, line int, scopeFn *tree_sitter.Node) {
	r.wrapperCallVerbs(callee, arg, method, nil, url, line, scopeFn)
}

// wrapperCallVerbs is wrapperCall for a call that also passes HTTP verbs.
func (r *httpRecorder) wrapperCallVerbs(callee string, arg int, method string, verbs VerbArgs, url strVal, line int, scopeFn *tree_sitter.Node) {
	tokens, tail, param, origin := splitURLOrigin(url)
	p := ""
	var ctokens []string
	tmpl := ""
	if param >= 0 {
		if !RequestLikeName(callee) {
			return // passing a parameter on is only a wrapper chain when it looks like a request
		}
		if r.ownerOfSpan(scopeFn) == "" {
			return
		}
		p = strconv.Itoa(param)
	} else if ctokens, tmpl = urlTemplate(url); tail == "" && tmpl == "" {
		return
	}
	fields := []string{"wrapper", callee, strconv.Itoa(arg), method, JoinTokens(originTokens(cleanTokens(tokens), origin)), tail, p, strconv.Itoa(line)}
	if tmpl != "" {
		fields = append(fields, JoinTokens(cleanTokens(ctokens)), tmpl)
	}
	if len(verbs) > 0 {
		for len(fields) < 10 {
			fields = append(fields, "")
		}
		fields = append(fields, verbs.Encode())
	}
	r.b.addListProp(r.recordOwner(scopeFn, line), PropHTTPCalls, EncodeRecord(fields...))
}

// RequestLikeName reports a callee that may send a request: an HTTP verb
// (apiGet, _post) or a name like request, fetch, send, call.
func RequestLikeName(callee string) bool {
	if verbHint(callee) != AnyMethod {
		return true
	}
	l := strings.ToLower(callee)
	for _, w := range []string{"request", "fetch", "http", "send", "call", "api"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// notRequestMethod reports string and logging methods that take path-like
// arguments but never send a request (url.includes('/auth'), log.info('/x')).
func notRequestMethod(callee string) bool {
	last := callee
	if i := strings.LastIndex(callee, "."); i >= 0 {
		last = callee[i+1:]
	}
	switch last {
	case "includes", "startsWith", "endsWith", "startswith", "endswith", "indexOf", "replace", "split",
		"match", "test", "push", "join", "log", "warn", "error", "info", "debug", "exception",
		"set", "has", "add", "append", "format", "print", "assert", "assertEqual", "toBe", "toEqual",
		"toHaveBeenCalledWith", "toContain", "navigate", "redirect", "Redirect", "assign", "pushState",
		"replaceState", "send", "json", "render", "sendFile", "open", "exists", "isfile", "isdir":
		return true
	}
	return false
}

// isRelativeAPIPath reports a URL with no scheme and no leading '/' that
// reads as an API path: at least two literal segments before any query
// ('api/v1/users', `api/users/${id}`), starting with a letter, with no ':'
// (mailto:, data:), no spaces and no static file extension
// ('templates/row.html'). './x', '../x', '?q' and '#x' are not.
func isRelativeAPIPath(s string) bool {
	if s == "" || !(s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z') {
		return false
	}
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	if strings.ContainsAny(s, ": \t\\") {
		return false
	}
	lits := 0
	segs := strings.Split(s, "/")
	for _, seg := range segs {
		if seg != "" && !strings.Contains(seg, "{}") {
			lits++
		}
	}
	if lits < 2 {
		return false
	}
	last := segs[len(segs)-1]
	if i := strings.LastIndexByte(last, '.'); i >= 0 && !strings.Contains(last, "{}") {
		switch strings.ToLower(last[i+1:]) {
		case "html", "htm", "css", "js", "mjs", "cjs", "map", "png", "jpg", "jpeg", "gif", "svg", "ico",
			"webp", "woff", "woff2", "ttf", "txt", "md", "vue", "jsx", "tsx", "ts":
			return false
		}
	}
	return true
}

func hasLiteralSegment(p string) bool {
	for _, s := range strings.Split(p, "/") {
		if s != "" && s != "{}" {
			return true
		}
	}
	return false
}
