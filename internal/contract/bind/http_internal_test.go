package bind

import (
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
)

func testRoutes(specs ...string) []httpRoute {
	var out []httpRoute
	for _, s := range specs {
		// "METHOD /path key"
		f := strings.Fields(s)
		out = append(out, httpRoute{
			node:   graph.Node{ID: graph.NodeID("operation:" + f[0] + " " + f[1]), Name: f[0] + " " + f[1]},
			method: f[0], segs: pathSegments(f[1]), key: f[2],
		})
	}
	return out
}

func names(rs []httpRoute) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.node.Name)
	}
	return strings.Join(out, ";")
}

func TestMatchRoutes(t *testing.T) {
	routes := testRoutes(
		"GET /api/v1/users users#GET/",
		"GET /ui/users users#GET/", // the same router mounted twice
		"GET /api/v1/teams/{}/users teams#GET/{}/users",
		"POST /api/v1/users users#POST/",
		"GET /api/v1/orders/{} orders#GET/{}",
		"GET /api/v1/admin/orders/{} admin#GET/orders/{}",
		"GET /api/v1/health health#GET/health",
		"GET /api/v1/reports reports#GET/",
		"GET /api/v1/reports/{} reports#GET/{}",
		"GET /api/v1/audit audit#GET/",
		"GET /api/v1/notes notes#GET/",
	)
	common := commonPrefixes(routes)
	for _, c := range []struct {
		name, method, tail string
		min                int
		want               string
	}{
		{"exact", "GET", "/api/v1/users", 1, "GET /api/v1/users"},
		// A base URL ending in /api/v1 supplies the common prefix; /ui is too
		// rare in this member to be one.
		{"suffix after a common prefix", "GET", "/users", 1, "GET /api/v1/users"},
		{"method must agree", "DELETE", "/api/v1/users", 1, ""},
		{"any method", "*", "/api/v1/reports", 1, "GET /api/v1/reports"},
		{"parameters match anything", "GET", "/api/v1/orders/42", 1, "GET /api/v1/orders/{}"},
		// orders/{} also ends admin/orders/{}, but /api/v1/admin is not a
		// common prefix, so only the direct route matches.
		{"leading segments must be common", "GET", "/orders/{}", 1, "GET /api/v1/orders/{}"},
		{"generic segments do not count", "GET", "/api/v1/health", 2, ""},
		{"too few literals for inference", "GET", "/users", 2, ""},
		{"no literal at all", "GET", "/{}", 1, ""},
	} {
		got := names(matchRoutes(routes, common, c.method, pathSegments(c.tail), c.min))
		if got != c.want {
			t.Errorf("%s: matchRoutes(%s %s) = %q, want %q", c.name, c.method, c.tail, got, c.want)
		}
	}

	// The filter does not depend on how many routes a member has: with four,
	// /api/v1/admin is still not a prefix a base URL supplies.
	small := testRoutes("GET /api/v1/orders/{} orders#1", "GET /api/v1/admin/orders/{} admin#1", "GET /api/v1/a a#1", "GET /api/v1/b b#1")
	if got := names(matchRoutes(small, commonPrefixes(small), "GET", pathSegments("/orders/{}"), 1)); got != "GET /api/v1/orders/{}" {
		t.Errorf("small member /orders/{} = %q", got)
	}

	// The declared member (no common filter) takes the unique best route,
	// however deep its prefix, and prefers the shortest prefix on a tie in
	// literals.
	deep := testRoutes("GET /api/v1/internal/svc/users u#1", "GET /api/v1/teams/{}/svc/users t#1")
	if got := names(matchRoutes(deep, nil, "GET", pathSegments("/users"), 1)); got != "GET /api/v1/internal/svc/users" {
		t.Errorf("declared deep prefix = %q", got)
	}
	if got := names(matchRoutes(routes, nil, "GET", pathSegments("/users"), 1)); got != "GET /ui/users" {
		t.Errorf("declared shortest prefix = %q", got)
	}

	// One router mounted under two common prefixes: both mounts are linked.
	mounted := testRoutes("GET /v1/items/{} items#GET/{}", "GET /ui/items/{} items#GET/{}", "GET /v1/x x#1", "GET /ui/x x#1")
	if got := names(matchRoutes(mounted, commonPrefixes(mounted), "GET", pathSegments("/items/{}"), 1)); got != "GET /v1/items/{};GET /ui/items/{}" {
		t.Errorf("same route under two mounts = %q", got)
	}

	// Two different routes tie: ambiguous, nothing linked.
	tied := testRoutes("GET /a/items/{} a#1", "GET /b/items/{} b#1", "GET /a/x a#2", "GET /b/y b#2")
	if got := matchRoutes(tied, commonPrefixes(tied), "GET", pathSegments("/items/{}"), 1); len(got) != 0 {
		t.Errorf("ambiguous tie linked %q", names(got))
	}
}

func TestStripGateway(t *testing.T) {
	cfg := &HTTPConfig{GatewayPrefix: "/svc"}
	for in, want := range map[string]string{
		"/svc/api/v1/x": "/api/v1/x",
		"/svc":          "/",
		"/svcx/a":       "/svcx/a",
		"/api/v1/x":     "/api/v1/x",
	} {
		if got := stripGateway(cfg, in); got != want {
			t.Errorf("stripGateway(%q) = %q, want %q", in, got, want)
		}
	}
	if got := stripGateway(nil, "/svc/a"); got != "/svc/a" {
		t.Errorf("nil config stripped: %q", got)
	}
}

func TestInferRoutesNeedsOneOtherMember(t *testing.T) {
	mk := func(name string, specs ...string) *httpMember {
		hm := &httpMember{m: Member{Name: name}, routes: testRoutes(specs...)}
		for i := range hm.routes {
			hm.routes[i].repo = name
		}
		hm.common = commonPrefixes(hm.routes)
		return hm
	}
	a := mk("a", "GET /api/v1/scores/player/{} s#1")
	b := mk("b", "GET /api/v1/scores/player/{} t#1")
	self := mk("self", "GET /api/v1/other/thing o#1")
	tail := pathSegments("/scores/player/{}")
	if got := inferRoutes([]*httpMember{a, self}, "self", "GET", tail); names(got) != "GET /api/v1/scores/player/{}" {
		t.Errorf("one other member: %q", names(got))
	}
	if got := inferRoutes([]*httpMember{a, b, self}, "self", "GET", tail); len(got) != 0 {
		t.Errorf("two members match: linked %q", names(got))
	}
	// The caller's own member also serves the path (a test calling its own
	// API): not a cross-service call.
	if got := inferRoutes([]*httpMember{a, mk("self", "GET /scores/player/{} me#1")}, "self", "GET", tail); len(got) != 0 {
		t.Errorf("self match: linked %q", names(got))
	}
}

func TestMatchSameOrigin(t *testing.T) {
	routes := testRoutes(
		"GET /api/users r#GET",
		"POST /api/users r#POST",
		"GET /api/users/{} id#GET",
		"GET /api/health h#GET",
		"GET /api/v1/teams/{}/users t#GET",
	)
	cases := []struct {
		method, tail, want string
	}{
		{"GET", "/api/users", "GET /api/users"},
		{"POST", "/api/users", "POST /api/users"},
		{"GET", "/api/users/{}", "GET /api/users/{}"},
		// Generic segments are enough for a same-origin path.
		{"GET", "/api/health", "GET /api/health"},
		// The whole path is given: no prefix may be skipped.
		{"GET", "/users", ""},
		{"GET", "/teams/{}/users", ""},
		{"DELETE", "/api/users", ""},
		// An unknown method matching routes of different methods is ambiguous.
		{"*", "/api/users", ""},
	}
	for _, c := range cases {
		hits, _ := matchSameOrigin(routes, c.method, pathSegments(c.tail))
		if got := names(hits); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.method, c.tail, got, c.want)
		}
	}
}

func TestMatchUndeclaredSameOrigin(t *testing.T) {
	mk := func(name string, specs ...string) *httpMember {
		hm := &httpMember{m: Member{Name: name}, routes: testRoutes(specs...)}
		for i := range hm.routes {
			hm.routes[i].repo = name
		}
		hm.common = commonPrefixes(hm.routes)
		return hm
	}
	web := mk("web", "GET /billing/invoices inv#GET", "POST /billing/invoices inv#POST")
	api := mk("api", "GET /api/v1/billing/invoices a#GET", "GET /api/v1/teams/members b#GET")
	members := []*httpMember{web, api}
	tail := pathSegments("/billing/invoices")

	// Its own member serves the path: linked there, not to the sibling.
	hits, match, _, amb := matchUndeclared(members, web, "GET", tail, true, false)
	if amb || match != MatchSameOrigin || names(hits) != "GET /billing/invoices" {
		t.Errorf("GET: %q %s ambiguous=%v", names(hits), match, amb)
	}
	// An unknown method ties on its own member: ambiguous, and never inferred
	// onto the sibling's GET /api/v1/billing/invoices.
	hits, _, _, amb = matchUndeclared(members, web, "*", tail, true, false)
	if !amb || len(hits) != 0 {
		t.Errorf("* tie: linked %q ambiguous=%v", names(hits), amb)
	}
	// Its own member doesn't serve the method or path: a proxied call falls
	// through to inference.
	front := mk("front", "GET /home h#GET")
	hits, match, _, amb = matchUndeclared([]*httpMember{front, api}, front, "GET", tail, true, false)
	if amb || match != MatchPathSuffix || names(hits) != "GET /api/v1/billing/invoices" {
		t.Errorf("proxied: %q %s ambiguous=%v", names(hits), match, amb)
	}
	// A call that isn't same-origin is never matched on its own member first.
	hits, match, _, amb = matchUndeclared(members, web, "GET", tail, false, false)
	if amb || match != MatchPathSuffix || len(hits) != 0 {
		t.Errorf("not same-origin: %q %s ambiguous=%v", names(hits), match, amb)
	}
}

// An absolute-URL call gives the whole path, so one specific segment links
// it when exactly one other member serves exactly that path.
func TestMatchUndeclaredAbsoluteWholePath(t *testing.T) {
	mk := func(name string, specs ...string) *httpMember {
		hm := &httpMember{m: Member{Name: name}, routes: testRoutes(specs...)}
		for i := range hm.routes {
			hm.routes[i].repo = name
		}
		hm.common = commonPrefixes(hm.routes)
		return hm
	}
	api := mk("api", "GET /api/orders/{} byid#GET", "GET /api/orders/summary sum#GET", "POST /api/orders create#POST")
	mobile := mk("mobile", "GET /home h#GET")
	tail := pathSegments("/api/orders/{}")

	// The parameter lines up with {}, not with the literal 'summary'.
	hits, match, _, amb := matchUndeclared([]*httpMember{mobile, api}, mobile, "GET", tail, false, true)
	if amb || match != MatchWholePath || names(hits) != "GET /api/orders/{}" {
		t.Errorf("absolute: %q %s ambiguous=%v", names(hits), match, amb)
	}
	// Without the absolute token the one-segment rule does not apply.
	if hits, _, _, _ := matchUndeclared([]*httpMember{mobile, api}, mobile, "GET", tail, false, false); len(hits) != 0 {
		t.Errorf("not absolute: linked %q", names(hits))
	}
	// Two members serve the path: not linked.
	other := mk("other", "GET /api/orders/{} o#GET")
	if hits, _, _, _ := matchUndeclared([]*httpMember{mobile, api, other}, mobile, "GET", tail, false, true); len(hits) != 0 {
		t.Errorf("two owners: linked %q", names(hits))
	}
	// The caller's own member serves it: not linked to the sibling.
	self := mk("self", "GET /api/orders/{} s#GET")
	if hits, _, _, _ := matchUndeclared([]*httpMember{self, api}, self, "GET", tail, false, true); len(hits) != 0 {
		t.Errorf("self serves: linked %q", names(hits))
	}
	// Whole path only: a route with more segments before the tail is not it.
	deep := mk("deep", "GET /api/v1/shop/orders/{} d#GET")
	if hits, _, _, _ := matchUndeclared([]*httpMember{mobile, deep}, mobile, "GET", pathSegments("/orders/{}"), false, true); len(hits) != 0 {
		t.Errorf("suffix only: linked %q", names(hits))
	}
	// Generic segments alone are not enough (no specific literal).
	health := mk("health", "GET /api/health hh#GET", "GET /api/{} hx#GET")
	if hits, _, _, _ := matchUndeclared([]*httpMember{mobile, health}, mobile, "GET", pathSegments("/api/{}"), false, true); len(hits) != 0 {
		t.Errorf("generic only: linked %q", names(hits))
	}
	// The method must agree.
	if hits, _, _, _ := matchUndeclared([]*httpMember{mobile, api}, mobile, "DELETE", tail, false, true); len(hits) != 0 {
		t.Errorf("method: linked %q", names(hits))
	}
}

// A call's dynamic segment is a value known only at run time: it matches a
// route parameter, never a literal segment.
func TestCallParameterDoesNotMatchLiteral(t *testing.T) {
	routes := testRoutes("GET /api/v1/widgets/suggest s#1", "GET /api/v1/gadgets/{} g#1")
	for _, tail := range []string{"/api/v1/widgets/{}", "/api/v1/{}/{}", "/api/v1/{}/suggest"} {
		if got := matchRoutes(routes, nil, "GET", pathSegments(tail), 0); len(got) != 0 {
			t.Errorf("matchRoutes(%s) linked %q", tail, names(got))
		}
		if got, served := matchSameOrigin(routes, "GET", pathSegments(tail)); len(got) != 0 || served {
			t.Errorf("matchSameOrigin(%s) linked %q served=%v", tail, names(got), served)
		}
	}
	// A literal still fills a route parameter.
	if got := names(matchRoutes(routes, nil, "GET", pathSegments("/api/v1/gadgets/42"), 0)); got != "GET /api/v1/gadgets/{}" {
		t.Errorf("literal into parameter = %q", got)
	}
	if got := names(matchRoutes(routes, nil, "GET", pathSegments("/api/v1/gadgets/{}"), 0)); got != "GET /api/v1/gadgets/{}" {
		t.Errorf("parameter into parameter = %q", got)
	}
}

// A mock of a service, kept with IncludeTestRoutes, in the caller's own
// member does not stop the call from reaching the real service.
func TestOwnMockDoesNotBlockInference(t *testing.T) {
	mk := func(name string, test bool, specs ...string) *httpMember {
		hm := &httpMember{m: Member{Name: name}, routes: testRoutes(specs...)}
		for i := range hm.routes {
			hm.routes[i].repo = name
			hm.routes[i].test = test
		}
		hm.common = commonPrefixes(hm.routes)
		return hm
	}
	caller := mk("service-b", true, "GET /api/v1/widgets/suggest mock#1")
	real := mk("suggest-svc", false, "GET /api/v1/widgets/suggest real#1")
	tail := pathSegments("/api/v1/widgets/suggest")
	if got := names(inferRoutes([]*httpMember{caller, real}, "service-b", "GET", tail)); got != "GET /api/v1/widgets/suggest" {
		t.Errorf("own mock: inferRoutes = %q", got)
	}
	hits, match, _, amb := matchUndeclared([]*httpMember{caller, real}, caller, "GET", tail, true, false)
	if amb || match != MatchPathSuffix || len(hits) != 1 || hits[0].repo != "suggest-svc" {
		t.Errorf("same-origin call with own mock: %q %s ambiguous=%v", names(hits), match, amb)
	}
	if got := inferWholePath([]*httpMember{caller, real}, "service-b", "GET", tail); len(got) != 1 || got[0].repo != "suggest-svc" {
		t.Errorf("own mock: inferWholePath = %q", names(got))
	}
}

func TestCallMatchesRoute(t *testing.T) {
	for _, c := range []struct {
		route, call string
		want        bool
	}{
		{"/api/v1/widgets/suggest", "/api/v1/widgets/suggest", true},
		{"/api/v1/widgets/suggest", "/widgets/suggest", true},
		{"/api/v1/widgets/suggest", "/suggest", false}, // one literal is not enough for a suffix
		{"/api/v1/widgets/suggest", "/api/v1/widgets/{}", false},
		{"/api/v1/widgets/suggest", "/api/v1/{}/{}", false},
		{"/api/v1/widgets/{id}", "/api/v1/widgets/42", true},
		{"/api/v1/widgets/{id}", "/api/v1/widgets/{}", true},
		{"/api/health", "/api/health", false}, // generic only
		{"/orders/{id}", "/orders/{}", true},
		{"/a/b", "/x/a/b", false},
	} {
		if got := CallMatchesRoute(c.route, c.call, false); got != c.want {
			t.Errorf("CallMatchesRoute(%s, %s) = %v, want %v", c.route, c.call, got, c.want)
		}
	}
}

// ASP.NET Core routes match literals case-insensitively; others stay exact.
func TestSegmentsMatchFoldsCaseForASPNetCore(t *testing.T) {
	route, call := pathSegments("/api/Orders/{}"), pathSegments("/api/orders/{}")
	if _, _, ok := segmentsMatch(route, call, false); ok {
		t.Error("exact match folded case")
	}
	if lit, specific, ok := segmentsMatch(route, call, true); !ok || lit != 2 || specific != 1 {
		t.Errorf("folded = %d %d %v", lit, specific, ok)
	}
	if !RouteFoldsCase("src/Controllers/OrdersController.cs") || RouteFoldsCase("server.js") {
		t.Error("RouteFoldsCase")
	}
	if !CallMatchesRoute("/API/V1/Orders/{}", "/api/v1/orders/{}", true) || CallMatchesRoute("/API/V1/Orders/{}", "/api/v1/orders/{}", false) {
		t.Error("CallMatchesRoute fold")
	}
}

// A call with an unknown method is not linked through a parameter that
// stands for one of its literals: it may be another method's route.
func TestGuessesMethod(t *testing.T) {
	for _, c := range []struct {
		name, route, method, tail string
		want                      bool
	}{
		{"unknown method, literal on a parameter", "GET /api/users/{} k", "*", "/users/active", true},
		{"no method, literal on a parameter", "GET /api/users/{} k", "", "/users/active", true},
		{"known method", "GET /api/users/{} k", "GET", "/users/active", false},
		{"same literals", "GET /api/users/active k", "*", "/users/active", false},
		{"parameter on a parameter", "GET /api/users/{} k", "*", "/users/{}", false},
		{"parameter before the tail", "GET /{}/users/active k", "*", "/users/active", false},
		{"route that serves every method", "* /api/users/{} k", "*", "/users/active", false},
	} {
		if got := guessesMethod(testRoutes(c.route), c.method, pathSegments(c.tail)); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestCallLinks(t *testing.T) {
	caller := graph.Node{Props: map[string]string{PropHTTPUnlinked: "POST|/a|3|no_route|"}}
	l := NewCallLinks(caller, []graph.Edge{{Props: map[string]string{
		"tail": "/a", "line": "3", PropHTTPCallSites: "GET|/a|3,GET|/a|9"}}})
	for _, c := range []struct {
		rec    string
		linked bool
		reason bool
	}{
		{"GET||/a|3", true, false},
		{"GET||/a|9", true, false},
		{"POST||/a|3", false, true}, // the same line and path, another method
		{"GET||/a|12", false, false},
	} {
		linked, reason := l.Of(strings.Split(c.rec, "|"))
		if linked != c.linked || (reason != nil) != c.reason {
			t.Errorf("%s: linked %v, reason %v", c.rec, linked, reason)
		}
	}
}

// RouteIndex must find exactly the routes that CallMatchesRoute accepts.
func TestRouteIndexAgreesWithCallMatchesRoute(t *testing.T) {
	segs := []string{"api", "v1", "orders", "Orders", "items", "{id}", "ſales", "SALES", "K", "k"}
	var paths []string
	for _, a := range segs {
		paths = append(paths, "/"+a)
		for _, b := range segs {
			paths = append(paths, "/"+a+"/"+b)
			for _, c := range segs[:6] {
				paths = append(paths, "/"+a+"/"+b+"/"+c)
			}
		}
	}
	paths = append(paths, "/", "", "/orders/{}?x=1")
	var index RouteIndex
	for _, p := range paths {
		index.Add(p, false)
		index.Add(p, true)
	}
	matches := 0
	for _, call := range paths {
		got := map[int]bool{}
		index.Match(call, func(i int) bool {
			got[i] = true
			return true
		})
		for i, p := range paths {
			for j, fold := range []bool{false, true} {
				want := CallMatchesRoute(p, call, fold)
				if got[2*i+j] != want {
					t.Fatalf("route %q, call %q, fold %v: index says %v, want %v", p, call, fold, got[2*i+j], want)
				}
				if want {
					matches++
				}
			}
		}
	}
	if matches == 0 {
		t.Fatal("no pair matched: the test checks nothing")
	}
}

func TestRouteIndexMatchStops(t *testing.T) {
	var index RouteIndex
	index.Add("/api/orders", false)
	index.Add("/api/orders", false)
	n := 0
	index.Match("/api/orders", func(int) bool { n++; return false })
	if n != 1 {
		t.Fatalf("fn ran %d times after returning false, want 1", n)
	}
}
