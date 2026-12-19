package bind

import (
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// MatchClientType marks a file that uses a client name (a type or a
// registration method) that a member lists under http.clients.
const MatchClientType = "client_type"

// clientUse is one file's use of the client names one member lists.
type clientUse struct {
	module graph.Node
	names  map[string]bool
	line   int
}

// bindClients links each file that uses a name listed in another member's
// http.clients to that member's service node: a type reference, a base type,
// or a call whose method has that name (services.AddPeopleClient()). A name
// the file's own member declares as a type is its own, not the client.
// It returns the number of service edges written.
func bindClients(members []*httpMember, byName map[string]*httpMember, write edgeWriter) (int, error) {
	owner := map[string]string{}
	for _, hm := range members {
		if hm.m.HTTP == nil {
			continue
		}
		for _, c := range hm.m.HTTP.Clients {
			if prev, ok := owner[c]; ok && prev != hm.m.Name {
				owner[c] = "" // listed twice: never guessed
				continue
			}
			owner[c] = hm.m.Name
		}
	}
	if len(owner) == 0 {
		return 0, nil
	}
	edges := 0
	for _, hm := range members {
		modules := map[string]graph.Node{}
		local := map[string]bool{}
		var users []graph.Node
		err := hm.m.Store.ForEachNode(func(n graph.Node) bool {
			switch n.Kind {
			case parse.KindModule:
				modules[n.Path] = n
			case parse.KindType:
				// An external stub (type:external#IPeopleClient) is the
				// package's type, not one this member declares.
				if n.Props[parse.PropExternal] != "1" {
					local[n.Name] = true
				}
			}
			if n.Props[parse.PropTypeRefs] != "" || n.Props[parse.PropSupertypes] != "" || n.Props[propCallees] != "" {
				users = append(users, n)
			}
			return true
		})
		if err != nil {
			return edges, err
		}
		// uses[target member][file path]
		uses := map[string]map[string]*clientUse{}
		for _, u := range users {
			mod, ok := modules[u.Path]
			if !ok {
				continue
			}
			for _, name := range usedClientNames(u) {
				to := owner[name]
				if to == "" || to == hm.m.Name || local[name] {
					continue
				}
				if uses[to] == nil {
					uses[to] = map[string]*clientUse{}
				}
				cu := uses[to][u.Path]
				if cu == nil {
					cu = &clientUse{module: mod, names: map[string]bool{}}
					uses[to][u.Path] = cu
				}
				cu.names[name] = true
				if l, err := strconv.Atoi(u.Props["start_line"]); err == nil && l > 0 && u.Kind != parse.KindModule && (cu.line == 0 || l < cu.line) {
					cu.line = l
				}
			}
		}
		targets := make([]string, 0, len(uses))
		for to := range uses {
			targets = append(targets, to)
		}
		sort.Strings(targets)
		for _, to := range targets {
			paths := make([]string, 0, len(uses[to]))
			for p := range uses[to] {
				paths = append(paths, p)
			}
			sort.Strings(paths)
			for _, p := range paths {
				cu := uses[to][p]
				names := make([]string, 0, len(cu.names))
				for n := range cu.names {
					names = append(names, n)
				}
				sort.Strings(names)
				extra := map[string]string{"client": strings.Join(names, ",")}
				if cu.line > 0 {
					extra["line"] = strconv.Itoa(cu.line)
				}
				if err := write(hm.m.Name, hm.m.Store, cu.module, to, byName[to].service, parse.EdgeConsumes,
					httpEdgeProps(parse.ProvenanceExtracted, MatchClientType, extra)); err != nil {
					return edges, err
				}
				edges++
			}
		}
	}
	return edges, nil
}

// propCallees is the index's list of unresolved call names on a declaration.
const propCallees = "callees"

// usedClientNames lists the bare names a node uses as types or calls:
// "Acme.People.IPeopleClient?" gives IPeopleClient, the callee
// "services.AddPeopleClient<T>" gives AddPeopleClient.
func usedClientNames(n graph.Node) []string {
	var out []string
	for _, prop := range []string{parse.PropTypeRefs, parse.PropSupertypes, propCallees} {
		for _, raw := range strings.Split(n.Props[prop], ",") {
			if name := bareName(raw); name != "" {
				out = append(out, name)
			}
		}
	}
	return out
}

func bareName(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '<'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimRight(s, "?[]()")
	if i := strings.LastIndexAny(s, ".:"); i >= 0 {
		s = s[i+1:]
	}
	return s
}
