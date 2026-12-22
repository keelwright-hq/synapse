package bind

import (
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// PropHTTPUnlinked (function, method or module, written by Bind) lists the
// caller's client calls that Bind linked to no route, with the reason:
// METHOD|tail|line|reason|detail, where detail is a ';'-joined list of member
// or env names the reason refers to. Bind rewrites it on every run.
const PropHTTPUnlinked = "http_unlinked"

// Reasons a client call stayed unlinked (PropHTTPUnlinked).
const (
	// UnlinkedNoRoute: no route in the indexed set serves the path. The
	// service is outside the set, or its routes are not extracted.
	UnlinkedNoRoute = "no_route"
	// UnlinkedDynamicPath: too few literal segments to infer a target
	// (a generic helper calling '/api/{}/{}').
	UnlinkedDynamicPath = "dynamic_path"
	// UnlinkedTieMembers: two or more other members serve the path.
	UnlinkedTieMembers = "tie_members"
	// UnlinkedTieRoutes: one member serves the path with several routes
	// that tie on the binder's rules.
	UnlinkedTieRoutes = "tie_routes"
	// UnlinkedOwnMember: the call is not root-relative and only its own
	// member serves the path, but it is not a client library's call (see
	// inferOwnMember): it is in test code, the route's handler reaches it,
	// its member's routes tie, or it has one specific literal.
	UnlinkedOwnMember = "own_member"
	// UnlinkedSameOriginSuffix: a root-relative call whose own member serves
	// a longer path ending with it (/orders/summary against
	// /api/orders/summary). Same-origin wants the exact path, and inference
	// stops because its own member serves it.
	UnlinkedSameOriginSuffix = "same_origin_suffix"
	// UnlinkedOwnAndOther: the caller's own member and another serve it.
	UnlinkedOwnAndOther = "own_and_other"
	// UnlinkedMockOnly: only a route in test or mock code serves it.
	UnlinkedMockOnly = "mock_only"
	// UnlinkedBasePrefix: a route ends with the path, but the part before
	// it is not a prefix the member's routes share (/api, /api/v1).
	UnlinkedBasePrefix = "base_prefix"
	// UnlinkedSameOriginTie: a root-relative call its own member serves
	// with several routes that tie (an unknown method against GET and POST).
	UnlinkedSameOriginTie = "same_origin_tie"
	// UnlinkedDeclaredNoRoute: the base URL reads a member's declared
	// base_env, but no route of that member matches the path.
	UnlinkedDeclaredNoRoute = "declared_no_route"
	// UnlinkedHostNoRoute: the base URL's host names a member, but no route
	// of that member matches the path.
	UnlinkedHostNoRoute = "host_no_route"
	// UnlinkedSeveralEnvs: the base URL reads the base_env of more than one
	// member.
	UnlinkedSeveralEnvs = "several_envs"
	// UnlinkedAnyMethodParam: the call's HTTP method is unknown, and the
	// route found for it takes a parameter where the call has a literal
	// (POST /users/active read as GET /users/{id}).
	UnlinkedAnyMethodParam = "any_method_param"
)

// PropHTTPCallSites (consumes edge) lists the client calls an edge stands for
// when one caller calls one route more than once: METHOD|tail|line, comma
// separated. The edge's own tail and line are the first call's.
const PropHTTPCallSites = "call_sites"

// CallLinks says which of a caller's client calls are linked to a route.
type CallLinks struct {
	linked   map[string]bool     // tail|line
	unlinked map[string]Unlinked // METHOD|tail|line
}

// NewCallLinks reads the links of caller from its consumes edges and its
// PropHTTPUnlinked.
func NewCallLinks(caller graph.Node, consumes []graph.Edge) CallLinks {
	l := CallLinks{linked: map[string]bool{}, unlinked: map[string]Unlinked{}}
	for _, e := range consumes {
		l.linked[e.Props["tail"]+"|"+e.Props["line"]] = true
		for _, rec := range parse.DecodeRecords(e.Props[PropHTTPCallSites]) {
			if len(rec) == 3 {
				l.linked[rec[1]+"|"+rec[2]] = true
			}
		}
	}
	for _, u := range DecodeUnlinked(caller.Props[PropHTTPUnlinked]) {
		l.unlinked[u.Method+"|"+u.Tail+"|"+strconv.Itoa(u.Line)] = u
	}
	return l
}

// Of looks up one call, a record of parse.PropHTTPClients. reason is set
// when the binder recorded why the call has no link; a call with neither a
// link nor a reason comes from a graph that an older Synapse built.
func (l CallLinks) Of(rec []string) (linked bool, reason *Unlinked) {
	if len(rec) < 4 {
		return false, nil
	}
	if u, ok := l.unlinked[rec[0]+"|"+rec[2]+"|"+rec[3]]; ok {
		return false, &u
	}
	return l.linked[rec[2]+"|"+rec[3]], nil
}

// putUnlinked stores the caller's unlinked calls, or clears an old list.
func putUnlinked(s graph.Store, c graph.Node, recs []string) error {
	val := strings.Join(recs, ",")
	if c.Props[PropHTTPUnlinked] == val {
		return nil
	}
	props := make(map[string]string, len(c.Props)+1)
	for k, v := range c.Props {
		props[k] = v
	}
	if val == "" {
		delete(props, PropHTTPUnlinked)
	} else {
		props[PropHTTPUnlinked] = val
	}
	c.Props = props
	return s.PutNode(c)
}

// explainUndeclared says why a call with no declared target linked nowhere.
// It runs only after matchUndeclared found nothing, changes no link, and
// follows the same path: a root-relative call first tried its own member at
// the exact path (matchSameOrigin), every call then tried suffix inference
// (inferRoutes: two specific literals, a common prefix, its own member not
// serving it), and an absolute URL then tried the exact path in one other
// member (inferWholePath: one specific literal).
func explainUndeclared(members []*httpMember, self *httpMember, method string, tail []string, sameOrigin, absolute bool) (string, []string) {
	specific := specificSegments(tail)
	if absolute && specific < 2 {
		return explainWholePath(members, self, method, tail)
	}
	if specific < 2 {
		// Name the members that would serve it, so triage can tell a
		// generic helper from a short path to a real route.
		return UnlinkedDynamicPath, wouldServe(members, self, method, tail, false)
	}
	selfServes := false
	var owners, tied []string
	for _, hm := range members {
		routes := hm.routes
		if hm == self {
			routes = nonTest(routes)
		}
		if routeCandidates(routes, hm.common, method, tail, 2) == 0 {
			continue
		}
		if hm == self {
			selfServes = true
			continue
		}
		owners = append(owners, hm.m.Name)
		if len(matchRoutes(routes, hm.common, method, tail, 2)) == 0 {
			tied = append(tied, hm.m.Name)
		}
	}
	switch {
	case selfServes && sameOrigin:
		// matchSameOrigin wants the exact path; its own member serves a
		// longer one that ends with it, which also stops inference.
		return UnlinkedSameOriginSuffix, owners
	case selfServes && len(owners) > 0:
		return UnlinkedOwnAndOther, owners
	case selfServes:
		return UnlinkedOwnMember, nil
	case len(owners) > 1:
		return UnlinkedTieMembers, owners
	case len(tied) > 0:
		return UnlinkedTieRoutes, tied
	}
	var mocked, loose []string
	for _, hm := range members {
		if routeCandidates(append(append([]httpRoute{}, hm.mocks...), testOnly(hm.routes)...), nil, method, tail, 2) > 0 {
			mocked = append(mocked, hm.m.Name)
		}
		if routeCandidates(hm.routes, nil, method, tail, 2) > 0 {
			loose = append(loose, hm.m.Name)
		}
	}
	switch {
	case len(loose) > 0:
		return UnlinkedBasePrefix, loose
	case len(mocked) > 0:
		return UnlinkedMockOnly, mocked
	}
	return UnlinkedNoRoute, nil
}

// explainWholePath explains an absolute-URL call with fewer than two
// specific literals: inference never took it, so only inferWholePath (the
// exact path, same segment count, in one other member) could have.
func explainWholePath(members []*httpMember, self *httpMember, method string, tail []string) (string, []string) {
	if specificSegments(tail) == 0 {
		return UnlinkedDynamicPath, nil
	}
	selfServes := false
	var owners, tied, mocked []string
	for _, hm := range members {
		// As inferWholePath: hm.routes holds test routes only with
		// IncludeTestRoutes, and its own member's never count.
		var whole, mocks []httpRoute
		for _, r := range hm.routes {
			if len(r.segs) != len(tail) {
				continue
			}
			if r.test && hm == self {
				mocks = append(mocks, r)
				continue
			}
			whole = append(whole, r)
		}
		for _, r := range hm.mocks {
			if len(r.segs) == len(tail) {
				mocks = append(mocks, r)
			}
		}
		if routeCandidates(mocks, nil, method, tail, 1) > 0 {
			mocked = append(mocked, hm.m.Name)
		}
		if routeCandidates(whole, nil, method, tail, 1) == 0 {
			continue
		}
		if hm == self {
			selfServes = true
			continue
		}
		owners = append(owners, hm.m.Name)
		if len(matchRoutes(whole, nil, method, tail, 1)) == 0 {
			tied = append(tied, hm.m.Name)
		}
	}
	switch {
	case selfServes && len(owners) > 0:
		return UnlinkedOwnAndOther, owners
	case selfServes:
		return UnlinkedOwnMember, nil
	case len(owners) > 1:
		return UnlinkedTieMembers, owners
	case len(tied) > 0:
		return UnlinkedTieRoutes, tied
	case len(mocked) > 0:
		return UnlinkedMockOnly, mocked
	}
	// No member serves the exact path. A route that ends with it would need
	// suffix inference, which wants two specific literals.
	return UnlinkedDynamicPath, wouldServe(members, self, method, tail, true)
}

// wouldServe names the other members with a route that ends with the call's
// path, ignoring the literal-count rule.
func wouldServe(members []*httpMember, self *httpMember, method string, tail []string, anyPrefix bool) []string {
	var near []string
	for _, hm := range members {
		common := hm.common
		if anyPrefix {
			common = nil
		}
		if hm != self && routeCandidates(hm.routes, common, method, tail, 0) > 0 {
			near = append(near, hm.m.Name)
		}
	}
	return near
}

// routeCandidates counts the routes matchRoutes would weigh for the call,
// before it drops ties.
func routeCandidates(routes []httpRoute, common map[string]bool, method string, tail []string, minLiteral int) int {
	n := 0
	for _, r := range routes {
		if !methodsAgree(method, r.method) || len(tail) == 0 || len(tail) > len(r.segs) {
			continue
		}
		off := len(r.segs) - len(tail)
		if common != nil && off > 0 && !common[strings.Join(r.segs[:off], "/")] {
			continue
		}
		if _, specific, ok := segmentsMatch(r.segs[off:], tail, r.fold); ok && specific >= minLiteral {
			n++
		}
	}
	return n
}

func testOnly(routes []httpRoute) []httpRoute {
	var out []httpRoute
	for _, r := range routes {
		if r.test {
			out = append(out, r)
		}
	}
	return out
}

// specificSegments counts a path's literal segments that are not generic
// (api, v1, health).
func specificSegments(segs []string) int {
	n := 0
	for _, s := range segs {
		if s != "{}" && !genericSegment(strings.ToLower(s)) {
			n++
		}
	}
	return n
}

// GenericSegment reports a path segment that says nothing about which
// service serves it: api, health, v1, v2.
func GenericSegment(s string) bool { return genericSegment(strings.ToLower(s)) }

// Unlinked is one client call Bind linked to no route.
type Unlinked struct {
	Method, Tail string
	Line         int
	Reason       string
	Detail       []string
}

// DecodeUnlinked reads a caller's PropHTTPUnlinked.
func DecodeUnlinked(prop string) []Unlinked {
	var out []Unlinked
	for _, rec := range parse.DecodeRecords(prop) {
		if len(rec) < 4 {
			continue
		}
		u := Unlinked{Method: rec[0], Tail: rec[1], Reason: rec[3]}
		for _, c := range rec[2] {
			if c < '0' || c > '9' {
				break
			}
			u.Line = u.Line*10 + int(c-'0')
		}
		if len(rec) > 4 && rec[4] != "" {
			u.Detail = strings.Split(rec[4], ";")
			sort.Strings(u.Detail)
		}
		out = append(out, u)
	}
	return out
}
