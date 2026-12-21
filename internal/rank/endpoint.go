package rank

import (
	"fmt"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// EndpointRoute is one code route that serves an endpoint, with the code
// that handles it and the call sites linked to it.
type EndpointRoute struct {
	Repo     string        `json:"repo"`
	Route    string        `json:"route"` // METHOD /path
	Path     string        `json:"path"`
	Line     int           `json:"line,omitempty"`
	URI      string        `json:"uri,omitempty"`
	Handlers []ServiceSite `json:"handlers"`
	// Consumers are call sites linked to this route, grouped by member. A
	// site with match client_method calls it through a client method in the
	// route's own member (Via).
	Consumers []ServiceLink `json:"consumers"`
	// Test marks a route in test or mock code (an MSW handler, a test
	// server): it is listed, never counted as the provider.
	Test       bool   `json:"test,omitempty"`
	TestReason string `json:"test_reason,omitempty"`
}

// EndpointResult answers "who serves and who calls METHOD /path".
type EndpointResult struct {
	Endpoint  string          `json:"endpoint"`
	Providers []EndpointRoute `json:"providers"`
	Mocks     []EndpointRoute `json:"mocks,omitempty"`
	// Unlinked are call sites whose path matches the endpoint but that the
	// binder linked to no route: no provider is indexed (a language without
	// route extraction), only a mock serves it, or the call was ambiguous.
	Unlinked []ServiceSite `json:"unlinked_callers,omitempty"`
	// OtherMethods are the production routes at this path with another HTTP
	// method, set only when no provider serves the method asked for.
	OtherMethods []OtherMethodRoute `json:"other_methods,omitempty"`
}

// OtherMethodRoute is a route at the path asked about, with another method.
type OtherMethodRoute struct {
	Repo   string `json:"repo"`
	Method string `json:"method"`
	Route  string `json:"route"`
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
}

// EndpointServices finds every code route in the workspace that matches
// endpoint ("GET /api/orders/{id}", "/api/orders", or a full URL), and lists
// its handler and the call sites linked to it. Routes in test or mock code
// are listed under Mocks. Call sites that match the path but were linked to
// no route are listed under Unlinked.
func EndpointServices(store graph.Store, endpoint string) (EndpointResult, error) {
	res := EndpointResult{Endpoint: endpoint}
	ri, err := asRepoIter(store)
	if err != nil {
		return res, err
	}
	method, path, ok := parseRouteQuery(endpoint)
	if !ok {
		return res, fmt.Errorf("rank: endpoint %q is not METHOD /path, /path or a URL", endpoint)
	}
	fold := false // an ASP.NET Core route serves it: unlinked calls match case-insensitively
	var others []OtherMethodRoute
	for _, member := range ri.MemberNames() {
		var ops []graph.Node
		err := ri.ForEachNodeInRepo(member, func(n graph.Node) bool {
			if n.Kind != parse.KindOperation || n.Props["source"] != "code" {
				return true
			}
			if p := parse.NormalizeHTTPPath(n.Props["path"]); p != path && !(bind.RouteFoldsCase(n.Path) && strings.EqualFold(p, path)) {
				return true
			}
			// A route declared for every method (Express app.all, a Go mux
			// pattern without one) serves the method asked for.
			if !httpMethodsAgree(method, n.Props["method"]) {
				if !isTestNode(n) {
					others = append(others, OtherMethodRoute{Repo: member, Method: n.Props["method"], Route: n.Name, Path: n.Path, Line: propInt(n.Props, "start_line")})
				}
				return true
			}
			ops = append(ops, n)
			fold = fold || bind.RouteFoldsCase(n.Path)
			return true
		})
		if err != nil {
			return res, err
		}
		for _, op := range ops {
			r, err := endpointRoute(ri, member, op)
			if err != nil {
				return res, err
			}
			if r.Test {
				res.Mocks = append(res.Mocks, r)
			} else {
				res.Providers = append(res.Providers, r)
			}
		}
	}
	if len(res.Providers) == 0 {
		sort.Slice(others, func(i, j int) bool {
			a, b := others[i], others[j]
			if a.Repo != b.Repo {
				return a.Repo < b.Repo
			}
			if a.Method != b.Method {
				return a.Method < b.Method
			}
			return a.Path < b.Path
		})
		res.OtherMethods = others
	}
	for _, list := range [][]EndpointRoute{res.Providers, res.Mocks} {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Repo != list[j].Repo {
				return list[i].Repo < list[j].Repo
			}
			if list[i].Route != list[j].Route {
				return list[i].Route < list[j].Route
			}
			return list[i].Path < list[j].Path
		})
	}
	res.Unlinked, err = unlinkedEndpointCallers(ri, method, path, fold)
	if err != nil {
		return res, err
	}
	sort.Slice(res.Unlinked, func(i, j int) bool {
		a, b := res.Unlinked[i], res.Unlinked[j]
		if a.Repo != b.Repo {
			return a.Repo < b.Repo
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Line < b.Line
	})
	return res, nil
}

func endpointRoute(ri repoIterStore, member string, op graph.Node) (EndpointRoute, error) {
	r := EndpointRoute{
		Repo: member, Route: op.Name, Path: op.Path, URI: propURI(op),
		Line: propInt(op.Props, "start_line"),
		Test: isTestNode(op), TestReason: op.Props["test_reason"],
	}
	impl, err := ri.InEdgesInRepo(member, op.ID, parse.EdgeImplements)
	if err != nil {
		return r, err
	}
	for _, e := range impl {
		from := otherRepo(e, "in", member)
		h, err := ri.GetNodeInRepo(from, e.From)
		if err != nil {
			continue
		}
		s := ServiceSite{Repo: from, Path: h.Path, Symbol: symbolLabel(h), Target: member, Match: e.Props["match"]}
		s.Line = propInt(h.Props, "start_line")
		r.Handlers = append(r.Handlers, s)
	}
	sort.Slice(r.Handlers, func(i, j int) bool {
		return r.Handlers[i].Path+r.Handlers[i].Symbol < r.Handlers[j].Path+r.Handlers[j].Symbol
	})
	cons, err := ri.InEdgesInRepo(member, op.ID, parse.EdgeConsumes)
	if err != nil {
		return r, err
	}
	links := map[string]*ServiceLink{}
	var own []graph.Node
	direct := map[string]bool{} // member|node of the linked call sites
	for _, e := range cons {
		from := otherRepo(e, "in", member)
		caller, err := ri.GetNodeInRepo(from, e.From)
		if err != nil {
			continue
		}
		addSite(links, from, 1, "", site(from, caller, member, op, e))
		direct[from+"|"+string(caller.ID)] = true
		if from == member {
			own = append(own, caller)
		}
	}
	via, err := clientMethodCallers(ri, member, op, own, direct)
	if err != nil {
		return r, err
	}
	for _, s := range via {
		addSite(links, s.Repo, 1, "", s)
	}
	r.Consumers = sortedLinks(links)
	return r, nil
}

// matchClientMethod marks a call site in another member that reaches a route
// through a client method declared in the route's own member.
const matchClientMethod = "client_method"

// maxClientHops bounds the calls followed inside the route's member from a
// client method up to the method other members call
// (ItemsClient.ListAll -> ItemsClient.ListPage -> the HTTP call).
const maxClientHops = 4

// clientMethodCallers lists the code in other members that calls own (the
// route's call sites in its own member), directly or through methods of that
// member: the users of a client library that lives in its service's repo.
// Code in seen (keyed member|node) is not listed again. Test code in the
// route's member is not followed.
func clientMethodCallers(ri repoIterStore, member string, op graph.Node, own []graph.Node, seen map[string]bool) ([]ServiceSite, error) {
	var out []ServiceSite
	visited := map[graph.NodeID]bool{}
	var frontier []graph.Node
	for _, n := range own {
		if !visited[n.ID] && !isTestNode(n) {
			visited[n.ID] = true
			frontier = append(frontier, n)
		}
	}
	for hop := 0; hop < maxClientHops && len(frontier) > 0; hop++ {
		var next []graph.Node
		for _, m := range frontier {
			edges, err := ri.InEdgesInRepo(member, m.ID, parse.EdgeCalls)
			if err != nil {
				return nil, err
			}
			for _, e := range edges {
				from := otherRepo(e, "in", member)
				caller, err := ri.GetNodeInRepo(from, e.From)
				if err != nil {
					continue
				}
				if from == member {
					if !visited[caller.ID] && !isTestNode(caller) {
						visited[caller.ID] = true
						next = append(next, caller)
					}
					continue
				}
				key := from + "|" + string(caller.ID)
				if seen[key] {
					continue
				}
				seen[key] = true
				s := site(from, caller, member, op, e)
				s.Match, s.Via = matchClientMethod, symbolLabel(m)
				out = append(out, s)
			}
		}
		frontier = next
	}
	return out, nil
}
