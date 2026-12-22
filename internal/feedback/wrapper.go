package feedback

import (
	"fmt"
	"sort"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

type wrapperSite struct {
	caller       graph.Node
	arg, line    int
	method, tail string
	reason       string
}

// wrapperCalls sorts a member's wrapper call sites (undecidedCall and
// settledCall ones left out) by what became of them, with the reason the index recorded. The
// callee's name only decides whether it reads like a request; it is never
// reported.
func (b *builder) wrapperCalls(member string, callers []graph.Node) WrapperReport {
	var w WrapperReport
	reasons := map[string]int{}
	sort.Slice(callers, func(i, j int) bool { return callers[i].ID < callers[j].ID })
	for _, c := range callers {
		unresolved := map[string][]string{} // callee|arg|line -> record
		for _, u := range parse.DecodeRecords(c.Props[parse.PropHTTPWrapperUnresolved]) {
			if len(u) >= 6 {
				unresolved[u[0]+"|"+u[1]+"|"+u[4]] = u
			}
		}
		clientLines := map[string]bool{}
		for _, rec := range parse.DecodeRecords(c.Props[parse.PropHTTPClients]) {
			if len(rec) >= 4 {
				clientLines[rec[3]] = true
			}
		}
		for _, rec := range parse.DecodeRecords(c.Props[parse.PropHTTPCalls]) {
			if len(rec) < 8 || rec[0] != "wrapper" || settledCall(c, rec) || undecidedCall(c, rec) {
				continue
			}
			w.Sites++
			site := wrapperSite{caller: c, arg: atoi(rec[2]), line: atoi(rec[7]), method: rec[3], tail: rec[5]}
			switch u, ok := unresolved[rec[1]+"|"+rec[2]+"|"+rec[7]]; {
			case rec[6] != "":
				w.PassedOn++
				continue
			case ok:
				site.method, site.tail, site.reason = u[2], u[3], u[5]
			case clientLines[rec[7]]:
				w.Resolved++
				continue
			default:
				site.reason = reasonUnknown
				b.rep.HTTP.IndexedBefore = true
			}
			switch {
			case site.reason == parse.WrapperRouteDeclaration:
				w.Routes++
				continue
			case !parse.RequestLikeName(rec[1]):
				w.OtherNames++
				continue
			}
			w.Unresolved++
			reasons[site.reason]++
			if len(w.Cards) < b.max {
				w.Cards = append(w.Cards, b.wrapperCard(member, site))
			}
		}
	}
	w.Reasons = sortedCounts(reasons)
	return w
}

func (b *builder) wrapperCard(member string, s wrapperSite) Card {
	method, path := s.method, "a path not read"
	if method == "" || method == parse.AnyMethod {
		method = "ANY"
	}
	if s.tail != "" {
		path = b.r.route(s.tail)
	}
	shape := fmt.Sprintf("%s: %s %s passed as argument %d from a %s",
		langLabel(b.lang(s.caller.Path)), method, path, s.arg+1, s.caller.Kind)
	return b.card("wrapper_unresolved", member, s.caller.Path, s.line, s.reason, shape)
}
