package bind

import (
	"sort"
	"strings"
	"unicode"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// HTTPConfig is a member's declared HTTP identity (synapse.yaml http:).
type HTTPConfig struct {
	// BaseEnv are the env var names other members read to reach this one.
	BaseEnv []string
	// GatewayPrefix is stripped from client paths before route matching.
	GatewayPrefix string
	// Clients are type or method names other members use to reach this one
	// (IPeopleClient, AddPeopleClient), e.g. from a generated client package.
	Clients []string
}

// Match reasons for HTTP edges.
const (
	MatchRoute       = "route"        // handler implements its route
	MatchDeclaredEnv = "declared_env" // client base URL reads a declared env var
	MatchPathSuffix  = "path_suffix"  // no declared target; unique path match
	MatchEnvRead     = "env_read"     // member reads another member's env var
	MatchSameOrigin  = "same_origin"  // root-relative call to its own member's route
	MatchWholePath   = "whole_path"   // absolute-URL call; one member serves the exact path
	MatchOwnMember   = "own_member"   // no declared target; only the caller's own member serves the path
	MatchHost        = "host"         // base URL's host is a member name (https+http://ordering-api)
)

// Service nodes stand for a whole member in env_read edges.
const (
	PropHTTPService = "http_service"
	servicePath     = ".synapse"
)

// ServiceNodeID is the node standing for a declared member.
func ServiceNodeID(member string) graph.NodeID {
	return graph.NodeID("service:" + servicePath + "#" + member)
}

// HTTPStats counts the HTTP binding outcome.
type HTTPStats struct {
	Routes, Clients, Declared, Inferred, SameOrigin, Ambiguous, Unmatched, ServiceEdges int
	// OwnMember counts calls linked to their own member's route by path
	// (match own_member): a client library in the repo of its service.
	OwnMember int
	// ClientEdges link a file using a name in another member's
	// http.clients to that member's service node.
	ClientEdges int
	// TestRoutes are routes in test or mock code left out as providers.
	TestRoutes int
	// EnvClashes are base_env names declared by more than one member; calls
	// reading them are not treated as declared.
	EnvClashes []string
}

// Linked counts the client calls linked to a route. Every client call is
// either linked, Unmatched or Ambiguous.
func (s HTTPStats) Linked() int {
	return s.Declared + s.Inferred + s.SameOrigin + s.OwnMember
}

type httpRoute struct {
	node    graph.Node
	repo    string
	store   graph.Store
	method  string
	segs    []string
	handler string
	key     string // file and declared route: the same route under several mounts
	// test marks a route in test or mock code, kept only with
	// IncludeTestRoutes. It never stops a call from being inferred.
	test bool
	// fold compares literal segments case-insensitively (ASP.NET Core).
	fold bool
}

// RouteFoldsCase reports a route whose framework matches paths
// case-insensitively: ASP.NET Core, so every route declared in a .cs file.
// Other frameworks (Express, FastAPI, Flask, Rails, Go) match exactly.
func RouteFoldsCase(routeFile string) bool {
	return strings.HasSuffix(strings.ToLower(routeFile), ".cs")
}

type httpMember struct {
	m      Member
	routes []httpRoute
	// common are route prefixes shared by many of the member's routes
	// (/api, /api/v1): the part of a route a client's base URL supplies.
	common  map[string]bool
	callers []graph.Node
	modules []graph.Node
	// mocks are the routes in test or mock code left out as providers.
	mocks   []httpRoute
	aliases map[string][]string
	service graph.Node
}

// bindHTTP links code routes to their handlers (implements) and client calls
// to routes (consumes). A call whose base URL reads an env var declared by
// exactly one member is matched against that member's routes; a call with no
// declared target is linked only when exactly one other member has a unique
// best route for its path, or when only its own member does (inferOwnMember:
// a client library in the repo of the service it calls). Members that read a declared env var also get an
// env_read edge to that member's service node.
func bindHTTP(opts Options, routes map[string][]graph.Node, write edgeWriter) (HTTPStats, error) {
	var st HTTPStats
	members := make([]*httpMember, 0, len(opts.Members))
	envOwner := map[string]string{}
	envClash := map[string]bool{}
	byName := map[string]*httpMember{}
	for _, m := range opts.Members {
		hm := &httpMember{m: m, aliases: map[string][]string{}}
		members = append(members, hm)
		byName[m.Name] = hm
		if err := deleteServiceNodes(m.Store); err != nil {
			return st, err
		}
		if m.HTTP != nil {
			for _, env := range m.HTTP.BaseEnv {
				env = strings.ToUpper(env)
				if prev, ok := envOwner[env]; ok && prev != m.Name {
					envClash[env] = true
				}
				envOwner[env] = m.Name
			}
			svc, err := putServiceNode(m)
			if err != nil {
				return st, err
			}
			hm.service = svc
		}
		for _, op := range routes[m.Name] {
			if op.Props["unmounted"] == "1" {
				continue // prefix unknown: its path would match by accident
			}
			r := httpRoute{
				node: op, repo: m.Name, store: m.Store,
				method:  op.Props["method"],
				segs:    pathSegments(op.Props["path"]),
				handler: op.Props["handler"],
				key:     op.Path + "#" + op.Props["route"],
				test:    op.Props["test"] == "1",
				fold:    RouteFoldsCase(op.Path),
			}
			if r.test && !opts.IncludeTestRoutes {
				st.TestRoutes++
				// A mock or test server is not the service it mocks; it is
				// kept only to say why a call it serves stayed unlinked.
				hm.mocks = append(hm.mocks, r)
				continue
			}
			hm.routes = append(hm.routes, r)
		}
		hm.common = commonPrefixes(hm.routes)
		st.Routes += len(hm.routes)
		err := m.Store.ForEachNode(func(n graph.Node) bool {
			if n.Props[parse.PropHTTPClients] != "" {
				hm.callers = append(hm.callers, n)
			}
			if n.Kind == parse.KindModule && (n.Props[parse.PropEnvReads] != "" || n.Props[parse.PropEnvAliases] != "") {
				hm.modules = append(hm.modules, n)
				for _, pair := range strings.Split(n.Props[parse.PropEnvAliases], ",") {
					if f, a, ok := strings.Cut(pair, "="); ok {
						hm.aliases[f] = append(hm.aliases[f], a)
					}
				}
			}
			return true
		})
		if err != nil {
			return st, err
		}
	}
	// hostNames maps each member's HostToken to its name.
	hostNames := map[string]string{}
	for _, m := range opts.Members {
		hostNames[hostMemberToken(m.Name)] = m.Name
	}
	for env := range envClash {
		delete(envOwner, env)
		st.EnvClashes = append(st.EnvClashes, env)
	}
	sort.Strings(st.EnvClashes)

	// Handlers implement their routes.
	for _, hm := range members {
		for _, r := range hm.routes {
			if r.handler == "" {
				continue
			}
			h, err := hm.m.Store.GetNode(graph.NodeID(r.handler))
			if err != nil {
				continue
			}
			if err := write(hm.m.Name, hm.m.Store, h, hm.m.Name, r.node, parse.EdgeImplements,
				httpEdgeProps(parse.ProvenanceExtracted, MatchRoute, nil)); err != nil {
				return st, err
			}
		}
	}

	for _, hm := range members {
		for _, c := range hm.callers {
			var unlinked []string
			var links callerLinks
			miss := func(method, tail, line, reason string, detail ...string) {
				unlinked = append(unlinked, parse.EncodeRecord(method, tail, line, reason, strings.Join(detail, ";")))
			}
			for _, rec := range parse.DecodeRecords(c.Props[parse.PropHTTPClients]) {
				if len(rec) < 4 {
					continue
				}
				st.Clients++
				method, tokens, tail, line := rec[0], expandAliases(parse.SplitTokens(rec[1]), hm.aliases), rec[2], rec[3]
				// A host token names a member when the base URL's host is
				// the member's name (Aspire: https+http://ordering-api);
				// otherwise it is dropped and the call binds as before.
				var hostMember string
				kept := tokens[:0:0]
				for _, t := range tokens {
					if strings.HasPrefix(t, parse.HostTokenPrefix) {
						if name, ok := hostNames[t]; ok {
							hostMember = name
						}
						continue
					}
					kept = append(kept, t)
				}
				tokens = kept
				targets := map[string]string{} // member -> env
				for _, t := range tokens {
					if owner, ok := envOwner[t]; ok {
						targets[owner] = t
					}
				}
				extra := map[string]string{"tail": tail, "line": line}
				var hits []httpRoute
				var match, provenance string
				if hostMember != "" && len(targets) == 0 && hostMember != hm.m.Name {
					t := byName[hostMember]
					hits = matchRoutes(t.routes, nil, method, pathSegments(stripGateway(t.m.HTTP, tail)), 1)
					if len(hits) == 0 {
						st.Unmatched++
						miss(method, tail, line, UnlinkedHostNoRoute, hostMember)
						continue
					}
					if guessesMethod(hits, method, pathSegments(stripGateway(t.m.HTTP, tail))) {
						st.Unmatched++
						miss(method, tail, line, UnlinkedAnyMethodParam, hostMember)
						continue
					}
					st.Declared++
					extra["host"] = strings.ToLower(strings.TrimPrefix(hostMemberToken(hostMember), parse.HostTokenPrefix))
					links.add(hits, httpEdgeProps(parse.ProvenanceExtracted, MatchHost, extra), method)
					continue
				}
				matched := pathSegments(tail) // the part of the tail hits serve
				switch len(targets) {
				case 0:
					var ambiguous bool
					hits, match, provenance, ambiguous = matchUndeclared(members, hm, method, pathSegments(tail), parse.IsSameOrigin(tokens), parse.IsAbsoluteURL(tokens))
					if ambiguous {
						st.Ambiguous++
						miss(method, tail, line, UnlinkedSameOriginTie)
						continue
					}
					if len(hits) == 0 && !parse.IsSameOrigin(tokens) {
						own, err := inferOwnMember(members, hm, c, method, pathSegments(tail))
						if err != nil {
							return st, err
						}
						if len(own) > 0 {
							hits, match, provenance = own, MatchOwnMember, parse.ProvenanceInferred
						}
					}
					if len(hits) == 0 {
						reason, detail := explainUndeclared(members, hm, method, pathSegments(tail), parse.IsSameOrigin(tokens), parse.IsAbsoluteURL(tokens))
						miss(method, tail, line, reason, detail...)
					}
				case 1:
					for name, env := range targets {
						t := byName[name]
						matched = pathSegments(stripGateway(t.m.HTTP, tail))
						hits = matchRoutes(t.routes, nil, method, matched, 1)
						extra["env"] = env
						if len(hits) == 0 {
							miss(method, tail, line, UnlinkedDeclaredNoRoute, name)
						}
					}
					match, provenance = MatchDeclaredEnv, parse.ProvenanceExtracted
				default:
					st.Ambiguous++
					names := make([]string, 0, len(targets))
					for name := range targets {
						names = append(names, name)
					}
					sort.Strings(names)
					miss(method, tail, line, UnlinkedSeveralEnvs, names...)
					continue
				}
				if guessesMethod(hits, method, matched) {
					miss(method, tail, line, UnlinkedAnyMethodParam, hits[0].repo)
					hits = nil
				}
				if len(hits) == 0 {
					st.Unmatched++
					continue
				}
				switch match {
				case MatchDeclaredEnv:
					st.Declared++
				case MatchSameOrigin:
					st.SameOrigin++
				case MatchOwnMember:
					st.OwnMember++
				default:
					st.Inferred++
				}
				links.add(hits, httpEdgeProps(provenance, match, extra), method)
			}
			for _, l := range links {
				if len(l.calls) > 1 {
					l.props[PropHTTPCallSites] = strings.Join(l.calls, ",")
				}
				if err := write(hm.m.Name, hm.m.Store, c, l.route.repo, l.route.node, parse.EdgeConsumes, l.props); err != nil {
					return st, err
				}
			}
			if err := putUnlinked(hm.m.Store, c, unlinked); err != nil {
				return st, err
			}
		}
	}

	// Service-level dependencies: a member reading another's base env var.
	for _, hm := range members {
		for _, mod := range hm.modules {
			for _, env := range expandAliases(strings.Split(mod.Props[parse.PropEnvReads], ","), hm.aliases) {
				owner, ok := envOwner[strings.ToUpper(env)]
				if !ok || owner == hm.m.Name {
					continue
				}
				t := byName[owner]
				if err := write(hm.m.Name, hm.m.Store, mod, owner, t.service, parse.EdgeConsumes,
					httpEdgeProps(parse.ProvenanceExtracted, MatchEnvRead, map[string]string{"env": env})); err != nil {
					return st, err
				}
				st.ServiceEdges++
			}
		}
	}
	n, err := bindClients(members, byName, write)
	if err != nil {
		return st, err
	}
	st.ClientEdges = n
	return st, nil
}

// callerLink is the edge from one caller to one route, and the calls it
// stands for.
type callerLink struct {
	route httpRoute
	props map[string]string
	calls []string // METHOD|tail|line
}

// callerLinks are one caller's edges, one per route. The first call to a
// route gives its edge's props.
type callerLinks []*callerLink

// add links one call to hits. props hold the call's tail and line.
func (l *callerLinks) add(hits []httpRoute, props map[string]string, method string) {
	call := parse.EncodeRecord(method, props["tail"], props["line"])
	for _, r := range hits {
		var link *callerLink
		for _, x := range *l {
			if x.route.repo == r.repo && x.route.node.ID == r.node.ID {
				link = x
			}
		}
		if link == nil {
			own := make(map[string]string, len(props)+1)
			for k, v := range props {
				own[k] = v
			}
			link = &callerLink{route: r, props: own}
			*l = append(*l, link)
		}
		link.calls = append(link.calls, call)
	}
}

// guessesMethod reports a call whose HTTP method is unknown and whose route
// would only be a guess: the route serves one method, and it has a parameter
// where the call has a literal. '* /users/active' may be a POST to a route
// that isn't indexed as well as GET /users/{id}. A route that serves every
// method is no guess.
func guessesMethod(hits []httpRoute, method string, tail []string) bool {
	if method != "" && method != parse.AnyMethod {
		return false
	}
	for _, r := range hits {
		if r.method == "" || r.method == parse.AnyMethod || len(tail) > len(r.segs) {
			continue
		}
		for i, s := range r.segs[len(r.segs)-len(tail):] {
			if s == "{}" && tail[i] != "{}" {
				return true
			}
		}
	}
	return false
}

func httpEdgeProps(provenance, match string, extra map[string]string) map[string]string {
	props := map[string]string{parse.PropProvenance: provenance, "match": match}
	for k, v := range extra {
		props[k] = v
	}
	return props
}

func expandAliases(tokens []string, aliases map[string][]string) []string {
	out := append([]string{}, tokens...)
	for _, t := range tokens {
		out = append(out, aliases[t]...)
	}
	return out
}

func stripGateway(cfg *HTTPConfig, tail string) string {
	if cfg == nil || cfg.GatewayPrefix == "" {
		return tail
	}
	p := parse.NormalizeHTTPPath(cfg.GatewayPrefix)
	if tail == p {
		return "/"
	}
	if strings.HasPrefix(tail, p+"/") {
		return tail[len(p):]
	}
	return tail
}

func pathSegments(p string) []string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// inferRoutes links a call with no declared target when exactly one other
// member has a best match, and the path has at least two literal segments.
// A call that also matches its own member's routes (a test calling its own
// API, which a sibling service happens to mirror) is not linked. Its own
// member's mock routes (kept with IncludeTestRoutes) don't count: a mock of
// a service sits next to the code that calls the real one.
func inferRoutes(members []*httpMember, self, method string, tail []string) []httpRoute {
	var found []httpRoute
	owners := 0
	for _, hm := range members {
		routes := hm.routes
		if hm.m.Name == self {
			routes = nonTest(routes)
		}
		hits := matchRoutes(routes, hm.common, method, tail, 2)
		if len(hits) == 0 {
			continue
		}
		if hm.m.Name == self {
			return nil
		}
		found = hits
		owners++
	}
	if owners != 1 {
		return nil
	}
	return found
}

// matchUndeclared matches a call whose tokens name no declared member. A
// same-origin call goes to its own member's route; only when its own member
// serves no route at that path (a frontend whose /api/* is proxied to a
// backend member) is it inferred against the other members. An absolute-URL
// call that suffix inference cannot link gets one more try: inferWholePath.
// When its own
// member serves the path ambiguously (an unknown method against GET and
// POST), the call is ambiguous: inferring it would link it to a sibling
// member that merely mirrors the path.
func matchUndeclared(members []*httpMember, self *httpMember, method string, tail []string, sameOrigin, absolute bool) (hits []httpRoute, match, provenance string, ambiguous bool) {
	if sameOrigin {
		hits, served := matchSameOrigin(self.routes, method, tail)
		if len(hits) > 0 {
			return hits, MatchSameOrigin, parse.ProvenanceExtracted, false
		}
		if served {
			return nil, "", "", true
		}
	}
	hits = inferRoutes(members, self.m.Name, method, tail)
	if len(hits) == 0 && absolute {
		if hits = inferWholePath(members, self.m.Name, method, tail); len(hits) > 0 {
			return hits, MatchWholePath, parse.ProvenanceInferred, false
		}
	}
	return hits, MatchPathSuffix, parse.ProvenanceInferred, false
}

// inferWholePath links an absolute-URL call ('https://host/api/orders/{}')
// to the one other member with a route at exactly that path: same segment
// count, nothing before the tail. Because the URL gives the whole path, one
// specific literal segment is enough (inferRoutes needs two, since a suffix
// match leaves the start of the path unknown). As in inferRoutes, a call that
// its own member also serves is not linked, and neither is one that two
// members serve.
func inferWholePath(members []*httpMember, self, method string, tail []string) []httpRoute {
	var found []httpRoute
	owners := 0
	for _, hm := range members {
		var whole []httpRoute
		for _, r := range hm.routes {
			if hm.m.Name == self && r.test {
				continue
			}
			if len(r.segs) == len(tail) {
				whole = append(whole, r)
			}
		}
		hits := matchRoutes(whole, nil, method, tail, 1)
		if len(hits) == 0 {
			continue
		}
		if hm.m.Name == self {
			return nil
		}
		found = hits
		owners++
	}
	if owners != 1 {
		return nil
	}
	return found
}

// matchSameOrigin links a root-relative call ('/api/users/{}') to its own
// member's route at exactly that path: the URL has no base, so nothing before
// the tail is supplied and no prefix is skipped. Generic segments count, so
// '/api/health' links. Segments pair as in segmentsMatch. Mock routes (kept
// with IncludeTestRoutes) are not its own member's routes. Ties follow
// matchRoutes. served reports that some route matches the call at all, so a
// tie (no hits, served) is told apart from a path the member doesn't serve.
func matchSameOrigin(routes []httpRoute, method string, tail []string) (hits []httpRoute, served bool) {
	var full []httpRoute
	for _, r := range routes {
		if r.test || len(r.segs) != len(tail) || !methodsAgree(method, r.method) {
			continue
		}
		if _, _, ok := segmentsMatch(r.segs, tail, r.fold); ok {
			full = append(full, r)
		}
	}
	return matchRoutes(full, nil, method, tail, 0), len(full) > 0
}

// matchRoutes returns the routes whose path ends with tail (segment by
// segment, see segmentsMatch) with the most literal segments in common,
// then the fewest segments before the tail (the part a base URL supplies).
// A call's dynamic segment matches only a route parameter, so '/orders/{}'
// never reaches '/orders/summary'.
// With common set (inference, any member), the part before the tail must
// also be one of the member's common prefixes, so /athletes matches
// /api/v1/athletes but not /api/v1/teams/{}/athletes; with common nil (the
// declared member) any prefix may be the base's. Ties are kept only when
// every tied route is one declared route mounted at several prefixes;
// otherwise the call is ambiguous and nothing is returned.
func matchRoutes(routes []httpRoute, common map[string]bool, method string, tail []string, minLiteral int) []httpRoute {
	if len(tail) == 0 {
		return nil
	}
	bestLit, bestOff := -1, 0
	var hits []httpRoute
	for _, r := range routes {
		if !methodsAgree(method, r.method) || len(tail) > len(r.segs) {
			continue
		}
		off := len(r.segs) - len(tail)
		if common != nil && off > 0 && !common[strings.Join(r.segs[:off], "/")] {
			continue
		}
		lit, specific, ok := segmentsMatch(r.segs[off:], tail, r.fold)
		if !ok || specific < minLiteral {
			continue
		}
		switch {
		case lit > bestLit || lit == bestLit && off < bestOff:
			bestLit, bestOff, hits = lit, off, []httpRoute{r}
		case lit == bestLit && off == bestOff:
			hits = append(hits, r)
		}
	}
	if len(hits) > 1 {
		k := hits[0].key
		for _, r := range hits[1:] {
			if r.key != k {
				return nil
			}
		}
	}
	return hits
}

// segmentsMatch pairs a call's path segments with a route's, one to one: a
// literal matches the same literal or a route parameter ('/orders/42' is
// '/orders/{id}'), and a call's dynamic segment ({}) matches only a route
// parameter. A value known only at run time is not taken to be one specific
// literal: '/widgets/{id}' is not '/widgets/suggest', and a generic helper
// calling '/api/v1/{type}/{id}' links nowhere. lit counts literal pairs, and
// specific those that are not generic segments (api, v1, health). With fold
// (an ASP.NET Core route), literals compare case-insensitively.
func segmentsMatch(route, call []string, fold bool) (lit, specific int, ok bool) {
	if len(route) != len(call) {
		return 0, 0, false
	}
	for i, t := range call {
		s := route[i]
		switch {
		case t == "{}":
			if s != "{}" {
				return 0, 0, false
			}
		case s == "{}":
		case t != s && !(fold && strings.EqualFold(t, s)):
			return 0, 0, false
		default:
			lit++
			if fold {
				t = strings.ToLower(t)
			}
			if !genericSegment(t) {
				specific++
			}
		}
	}
	return lit, specific, true
}

// CallMatchesRoute reports a call path that a route serves under the binder's
// segment rules (see segmentsMatch): the call's path is the route's whole
// path with at least one specific literal, or a suffix of it with at least
// two (the base URL supplies the rest). Queries use it to find calls that
// match an endpoint but were not linked to it. fold is RouteFoldsCase of
// the route's file.
func CallMatchesRoute(routePath, callPath string, fold bool) bool {
	return callMatchesSegments(normalSegments(routePath), normalSegments(callPath), fold)
}

func normalSegments(path string) []string {
	return pathSegments(parse.NormalizeHTTPPath(path))
}

func callMatchesSegments(route, call []string, fold bool) bool {
	if len(call) == 0 || len(call) > len(route) {
		return false
	}
	off := len(route) - len(call)
	_, specific, ok := segmentsMatch(route[off:], call, fold)
	if !ok {
		return false
	}
	if off == 0 {
		return specific >= 1
	}
	return specific >= 2
}

// RouteIndex finds the routes that CallMatchesRoute accepts for a call path
// without comparing the call with every route. A match needs at least one
// specific literal in the same place, counted from the end of the path, so
// routes are looked up by their literals.
type RouteIndex struct {
	routes    []indexedRoute
	byLiteral map[routeLiteral][]int
}

type indexedRoute struct {
	segs []string
	fold bool
}

// routeLiteral is a literal segment and its distance from the path's end.
type routeLiteral struct {
	fromEnd int
	key     string // foldKey of the segment
}

// Add indexes a route. Routes are numbered from 0 in the order added. fold is
// RouteFoldsCase of the route's file.
func (x *RouteIndex) Add(routePath string, fold bool) {
	segs := normalSegments(routePath)
	i := len(x.routes)
	x.routes = append(x.routes, indexedRoute{segs: segs, fold: fold})
	if x.byLiteral == nil {
		x.byLiteral = map[routeLiteral][]int{}
	}
	for p, s := range segs {
		if s != "{}" {
			k := routeLiteral{len(segs) - p, foldKey(s)}
			x.byLiteral[k] = append(x.byLiteral[k], i)
		}
	}
}

// Match calls fn with the number of each route that serves callPath, until fn
// returns false. A route that shares several literals with the call is
// reported once for each.
func (x *RouteIndex) Match(callPath string, fn func(route int) bool) {
	call := normalSegments(callPath)
	for p, s := range call {
		if s == "{}" || genericSegment(s) {
			continue
		}
		for _, i := range x.byLiteral[routeLiteral{len(call) - p, foldKey(s)}] {
			r := x.routes[i]
			if callMatchesSegments(r.segs, call, r.fold) && !fn(i) {
				return
			}
		}
	}
}

// foldKey is equal for any two strings that strings.EqualFold holds equal:
// each rune becomes the smallest one it folds to. Lower case is not enough:
// 'ſ' folds to 's' but is its own lower case.
func foldKey(s string) string {
	return strings.Map(func(r rune) rune {
		if 'a' <= r && r <= 'z' {
			return r - 'a' + 'A'
		}
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return least
	}, s)
}

func nonTest(routes []httpRoute) []httpRoute {
	var out []httpRoute
	for _, r := range routes {
		if !r.test {
			out = append(out, r)
		}
	}
	return out
}

func methodsAgree(a, b string) bool {
	return a == "" || b == "" || a == parse.AnyMethod || b == parse.AnyMethod || strings.EqualFold(a, b)
}

func putServiceNode(m Member) (graph.Node, error) {
	return PutServiceNode(m.Name, m.Store)
}

// PutServiceNode writes the node standing for a whole member into its store.
// Bind removes every service node at its start, so one written by a later
// pass is rebuilt on each index.
func PutServiceNode(member string, store graph.Store) (graph.Node, error) {
	m := Member{Name: member, Store: store}
	id := ServiceNodeID(m.Name)
	n := graph.Node{
		ID: id, Kind: parse.KindService, Name: m.Name, Path: servicePath,
		Props: map[string]string{PropHTTPService: "1"},
	}
	if canonical, ok, err := uri.Assign(m.Name, servicePath, parse.KindService, m.Name, string(id)); err == nil && ok {
		n.Props[uri.PropKey] = canonical
	}
	return n, m.Store.PutNode(n)
}

func deleteServiceNodes(s graph.Store) error {
	var ids []graph.NodeID
	err := s.ForEachNode(func(n graph.Node) bool {
		if n.Props[PropHTTPService] == "1" {
			ids = append(ids, n.ID)
		}
		return true
	})
	if err != nil {
		return err
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if err := s.DeleteNode(id); err != nil && err != graph.ErrNotFound {
			return err
		}
	}
	return nil
}

// commonPrefixes are the route prefixes (up to three segments) a base URL
// may supply: prefixes of only generic segments (/api, /api/v1), and any
// prefix that at least two routes and a fifth of the member's routes share.
func commonPrefixes(routes []httpRoute) map[string]bool {
	count := map[string]int{}
	out := map[string]bool{}
	for _, r := range routes {
		for k := 1; k <= 3 && k < len(r.segs); k++ {
			p := strings.Join(r.segs[:k], "/")
			count[p]++
			generic := true
			for _, s := range r.segs[:k] {
				if r.fold {
					s = strings.ToLower(s)
				}
				generic = generic && genericSegment(s)
			}
			if generic {
				out[p] = true
			}
		}
	}
	min := len(routes) / 5
	if min < 2 {
		min = 2
	}
	for p, c := range count {
		if c >= min {
			out[p] = true
		}
	}
	return out
}

func genericSegment(s string) bool {
	switch s {
	case "api", "health", "healthz", "docs", "status", "openapi.json", "metrics", "ready", "live":
		return true
	}
	return len(s) >= 2 && s[0] == 'v' && strings.Trim(s[1:], "0123456789") == ""
}

func hostMemberToken(member string) string { return parse.HostToken(member) }
