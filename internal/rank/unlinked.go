package rank

import (
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// clientCall is one HTTP client call recorded on a caller (http_clients).
type clientCall struct {
	caller graph.Node
	method string
	tail   string
	line   int
}

// unlinkedCalls lists member's client calls that no consumes edge links to a
// route: the binder found no provider, or more than one.
func unlinkedCalls(ri repoIterStore, member string) ([]clientCall, error) {
	var callers []graph.Node
	err := ri.ForEachNodeInRepo(member, func(n graph.Node) bool {
		if n.Props[parse.PropHTTPClients] != "" {
			callers = append(callers, n)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	var out []clientCall
	for _, c := range callers {
		edges, err := ri.OutEdgesInRepo(member, c.ID, parse.EdgeConsumes)
		if err != nil {
			return nil, err
		}
		out = append(out, unlinkedCallsOf(c, edges)...)
	}
	return out, nil
}

// unlinkedCallsOf lists the client calls of one caller that none of its
// consumes edges stands for.
func unlinkedCallsOf(c graph.Node, consumes []graph.Edge) []clientCall {
	if c.Props[parse.PropHTTPClients] == "" {
		return nil
	}
	var out []clientCall
	links := bind.NewCallLinks(c, consumes)
	for _, rec := range parse.DecodeRecords(c.Props[parse.PropHTTPClients]) {
		if len(rec) < 4 {
			continue
		}
		if linked, _ := links.Of(rec); linked {
			continue
		}
		line, _ := strconv.Atoi(rec[3])
		out = append(out, clientCall{caller: c, method: rec[0], tail: rec[2], line: line})
	}
	return out
}

// codeRoute is a code route's method and path, and whether it is a mock.
type codeRoute struct {
	method, path string
	test         bool
	fold         bool // ASP.NET Core: literals match case-insensitively
}

func workspaceRoutes(ri repoIterStore) ([]codeRoute, error) {
	var out []codeRoute
	for _, member := range ri.MemberNames() {
		err := ri.ForEachNodeInRepo(member, func(n graph.Node) bool {
			if n.Kind == parse.KindOperation && n.Props["source"] == "code" && n.Props["unmounted"] != "1" {
				out = append(out, codeRoute{method: n.Props["method"], path: n.Props["path"], test: isTestNode(n), fold: bind.RouteFoldsCase(n.Path)})
			}
			return true
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// callMatches reports a call that the route at method and path would serve
// under the binder's segment rules.
func callMatches(c clientCall, method, path string, fold bool) bool {
	return httpMethodsAgree(c.method, method) && bind.CallMatchesRoute(path, c.tail, fold)
}

func httpMethodsAgree(a, b string) bool {
	isAny := func(m string) bool { return m == "" || m == "*" || strings.EqualFold(m, "ANY") || m == parse.AnyMethod }
	return isAny(a) || isAny(b) || strings.EqualFold(a, b)
}

// mockOnlyCalls counts the unlinked calls whose path a mock route serves and
// no provider route does.
func mockOnlyCalls(ri repoIterStore, calls []clientCall) (int, error) {
	if len(calls) == 0 {
		return 0, nil
	}
	routes, err := workspaceRoutes(ri)
	if err != nil {
		return 0, err
	}
	// Large workspaces have thousands of each, so the routes are indexed by
	// path rather than compared with every call.
	var index bind.RouteIndex
	for _, r := range routes {
		index.Add(r.path, r.fold)
	}
	n := 0
	for _, c := range calls {
		mock, provider := false, false
		index.Match(c.tail, func(i int) bool {
			r := routes[i]
			if httpMethodsAgree(c.method, r.method) {
				mock = mock || r.test
				provider = provider || !r.test
			}
			return !provider
		})
		if mock && !provider {
			n++
		}
	}
	return n, nil
}

// unlinkedEndpointCallers lists call sites in every member whose path
// matches the endpoint but that are linked to no route: the provider is not
// indexed (a language without HTTP route extraction), only a mock serves it,
// or the call matched more than one route.
func unlinkedEndpointCallers(ri repoIterStore, method, path string, fold bool) ([]ServiceSite, error) {
	var out []ServiceSite
	for _, member := range ri.MemberNames() {
		calls, err := unlinkedCalls(ri, member)
		if err != nil {
			return nil, err
		}
		for _, c := range calls {
			if !callMatches(c, method, path, fold) {
				continue
			}
			s := ServiceSite{Repo: member, Path: c.caller.Path, Symbol: symbolLabel(c.caller), Line: c.line, Match: "unlinked"}
			if s.Line == 0 {
				s.Line = propInt(c.caller.Props, "start_line")
			}
			out = append(out, s)
		}
	}
	return out, nil
}
