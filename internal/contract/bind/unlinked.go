package bind

import (
	"sort"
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
	// UnlinkedOwnMember: the caller's own member serves the path, but the
	// call is not root-relative, so it may as well go to a sibling.
	UnlinkedOwnMember = "own_member"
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
)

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
// It runs only after matchUndeclared found nothing, and changes no link.
func explainUndeclared(members []*httpMember, self *httpMember, method string, tail []string, absolute bool) (string, []string) {
	need := 2
	if absolute {
		need = 1
	}
	if specificSegments(tail) < need {
		// Name the members that would serve it, so triage can tell a
		// generic helper from a short path to a real route.
		var near []string
		for _, hm := range members {
			if hm != self && routeCandidates(hm.routes, hm.common, method, tail, 0) > 0 {
				near = append(near, hm.m.Name)
			}
		}
		return UnlinkedDynamicPath, near
	}
	selfServes := false
	var owners, tied []string
	for _, hm := range members {
		routes := hm.routes
		if hm == self {
			routes = nonTest(routes)
		}
		if routeCandidates(routes, hm.common, method, tail, need) == 0 {
			continue
		}
		if hm == self {
			selfServes = true
			continue
		}
		owners = append(owners, hm.m.Name)
		if len(matchRoutes(routes, hm.common, method, tail, need)) == 0 {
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
	}
	var mocked, loose []string
	for _, hm := range members {
		if routeCandidates(append(hm.mocks, testOnly(hm.routes)...), nil, method, tail, need) > 0 {
			mocked = append(mocked, hm.m.Name)
		}
		if routeCandidates(hm.routes, nil, method, tail, need) > 0 {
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
