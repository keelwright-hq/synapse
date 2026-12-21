package bind

import (
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// maxForwardHops bounds the calls followed from a route's handler when
// looking for a call that forwards the request (see forwards).
const maxForwardHops = 6

// inferOwnMember links a call with no declared target to its own member's
// route: a client library that lives in the repo of the service it calls. It
// asks for what inferRoutes asks of another member (two specific literals, a
// common prefix, one best route), and that no other member serves the path.
//
// Two callers that also match their own member's route are not client
// libraries and stay unlinked: test code, and code the matched route's own
// handler runs, which forwards the request to an upstream service that
// serves the same path but is not indexed (a gateway).
func inferOwnMember(members []*httpMember, self *httpMember, caller graph.Node, method string, tail []string) ([]httpRoute, error) {
	if caller.Props["test"] == "1" || parse.IsTestPath(caller.Path) {
		return nil, nil
	}
	hits := matchRoutes(nonTest(self.routes), self.common, method, tail, 2)
	if len(hits) == 0 {
		return nil, nil
	}
	for _, hm := range members {
		if hm != self && routeCandidates(hm.routes, hm.common, method, tail, 2) > 0 {
			return nil, nil
		}
	}
	for _, r := range hits {
		if fwd, err := forwards(self.m.Store, r, caller); err != nil || fwd {
			return nil, err
		}
	}
	return hits, nil
}

// forwards reports that serving r runs caller: caller is r's handler, or the
// handler reaches it over calls edges. A route with no linked handler (an
// inline function) starts from the module of the file that declares it.
func forwards(store graph.Store, r httpRoute, caller graph.Node) (bool, error) {
	start := graph.NodeID(r.handler)
	if start == "" {
		if caller.Path == r.node.Path {
			return true, nil
		}
		start = graph.NodeID("module:" + r.node.Path)
	}
	seen := map[graph.NodeID]bool{start: true}
	frontier := []graph.NodeID{start}
	for hop := 0; len(frontier) > 0; hop++ {
		if seen[caller.ID] {
			return true, nil
		}
		if hop == maxForwardHops {
			break
		}
		var next []graph.NodeID
		for _, id := range frontier {
			edges, err := store.OutEdges(id, parse.EdgeCalls)
			if err != nil {
				return false, err
			}
			for _, e := range edges {
				if !seen[e.To] {
					seen[e.To] = true
					next = append(next, e.To)
				}
			}
		}
		frontier = next
	}
	return false, nil
}
