package feedback

import (
	"fmt"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
)

// reasonUnknown marks a call with no link and no recorded reason: the graph
// was indexed by a Synapse that did not record reasons.
const reasonUnknown = "unknown_reindex"

// clientCall is one resolved client call (http_clients record).
type clientCall struct {
	member string
	caller graph.Node
	method string
	tokens []string
	tail   string
	line   int
	linked bool
}

func (b *builder) http() error {
	s := b.o.Store
	hr := &b.rep.HTTP
	reasons := map[string]int{}
	envs := map[string]*EnvUse{}
	hosts := map[string]int{}
	memberHosts := map[string]bool{}
	for _, m := range b.o.Members {
		memberHosts[parse.HostToken(m.Name)] = true
	}
	var all []clientCall
	for _, m := range b.o.Members {
		callers := b.callers[m.Name]
		sort.Slice(callers, func(i, j int) bool { return callers[i].ID < callers[j].ID })
		for _, c := range callers {
			out, err := s.OutEdgesInRepo(m.Name, c.ID, parse.EdgeConsumes)
			if err != nil {
				return err
			}
			linked := map[string]bool{}
			for _, e := range out {
				linked[e.Props["tail"]+"|"+e.Props["line"]] = true
				if e.Props["match"] == bind.MatchPathSuffix {
					b.nearMiss(m.Name, c, e)
				}
			}
			unlinked := map[string]bind.Unlinked{}
			for _, u := range bind.DecodeUnlinked(c.Props[bind.PropHTTPUnlinked]) {
				unlinked[fmt.Sprintf("%s|%d", u.Tail, u.Line)] = u
			}
			for _, rec := range parse.DecodeRecords(c.Props[parse.PropHTTPClients]) {
				if len(rec) < 4 {
					continue
				}
				cc := clientCall{member: m.Name, caller: c, method: rec[0], tokens: b.expand(m.Name, parse.SplitTokens(rec[1])), tail: rec[2], line: atoi(rec[3])}
				cc.linked = linked[rec[2]+"|"+rec[3]]
				all = append(all, cc)
				hr.ClientCalls++
				for _, t := range cc.tokens {
					switch {
					case t == parse.AbsoluteURLToken:
						hr.AbsoluteCalls++
					case strings.HasPrefix(t, parse.HostTokenPrefix):
						if !memberHosts[t] {
							hosts[b.r.host(strings.ToLower(strings.TrimPrefix(t, parse.HostTokenPrefix)))]++
						}
					case b.isEnv(m.Name, t):
						if _, ok := b.declEnv[t]; ok {
							break
						}
						eu := envs[t]
						if eu == nil {
							eu = &EnvUse{Env: b.r.env(t)}
							envs[t] = eu
						}
						eu.Calls++
						if mm := b.r.member(m.Name); !contains(eu.Members, mm) {
							eu.Members = append(eu.Members, mm)
						}
					}
				}
				if cc.linked {
					hr.Linked++
					continue
				}
				u, ok := unlinked[rec[2]+"|"+rec[3]]
				if !ok {
					reasons[reasonUnknown]++
					hr.IndexedBefore = true
					continue
				}
				reasons[u.Reason]++
				if len(hr.UnlinkedCards) < b.max {
					hr.UnlinkedCards = append(hr.UnlinkedCards, b.unlinkedCard(cc, u))
				}
			}
		}
	}
	hr.Unlinked = sortedCounts(reasons)
	keys := make([]string, 0, len(envs))
	for k := range envs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if envs[keys[i]].Calls != envs[keys[j]].Calls {
			return envs[keys[i]].Calls > envs[keys[j]].Calls
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		hr.Envs = append(hr.Envs, *envs[k])
	}
	hr.UnknownHosts = sortedCounts(hosts)
	b.calls = all
	if err := b.uncalled(); err != nil {
		return err
	}
	if len(b.o.Members) > 1 {
		return b.serviceMap()
	}
	return nil
}

// isNameToken reports a base token that names a variable, setting or env
// var, not an origin marker, host or typed-client placeholder.
func isNameToken(t string) bool {
	return t != parse.SameOriginToken && t != parse.AbsoluteURLToken &&
		!strings.HasPrefix(t, parse.HostTokenPrefix) && !strings.HasPrefix(t, parse.TypedClientPrefix)
}

// isEnv reports a base token that is an env var the member's code reads, or
// one a member declares.
func (b *builder) isEnv(member, t string) bool {
	if !isNameToken(t) {
		return false
	}
	_, declared := b.declEnv[t]
	return declared || b.envs[member][t]
}

// expand adds the env vars that settings fields among tokens load from.
func (b *builder) expand(member string, tokens []string) []string {
	out := append([]string{}, tokens...)
	for _, t := range tokens {
		for _, a := range b.aliases[member][t] {
			if !contains(out, a) {
				out = append(out, a)
			}
		}
	}
	return out
}

// base describes where a call's base URL comes from.
func (b *builder) base(member string, tokens []string) string {
	switch {
	case parse.IsSameOrigin(tokens):
		return "root-relative URL"
	case parse.IsAbsoluteURL(tokens):
		return "absolute URL literal"
	}
	var parts []string
	for _, t := range tokens {
		switch {
		case strings.HasPrefix(t, parse.HostTokenPrefix):
			parts = append(parts, "host "+b.r.host(strings.ToLower(strings.TrimPrefix(t, parse.HostTokenPrefix))))
		case strings.HasPrefix(t, parse.TypedClientPrefix):
			if t != parse.TypedClientRootedToken {
				parts = append(parts, "typed client, BaseAddress not found")
			}
		case !b.isEnv(member, t):
			parts = append(parts, "built from a variable or setting "+b.r.id2("Var", t))
		default:
			if owner, ok := b.declEnv[t]; ok {
				parts = append(parts, fmt.Sprintf("reads %s (base_env of %s)", b.r.env(t), b.r.member(owner)))
			} else {
				parts = append(parts, fmt.Sprintf("reads %s (no member declares it)", b.r.env(t)))
			}
		}
	}
	if len(parts) == 0 {
		return "base URL not visible at the call (set in another file, a constructor or DI)"
	}
	return strings.Join(parts, "; ")
}

// via says how the call sends its request: the library call, or a wrapper.
func (b *builder) via(c graph.Node, line int) string {
	for _, rec := range parse.DecodeRecords(c.Props[parse.PropHTTPCalls]) {
		if len(rec) < 8 || atoi(rec[7]) != line {
			continue
		}
		if settledCall(c, rec) {
			return "direct client call"
		}
		if rec[0] == parse.HTTPCallMaybe {
			continue
		}
		if rec[0] == "direct" {
			if rec[1] != "" {
				return "direct call to " + libCall(rec[1])
			}
			return "direct client call"
		}
		return "through a wrapper function"
	}
	return ""
}

func (b *builder) unlinkedCard(cc clientCall, u bind.Unlinked) Card {
	method := cc.method
	if method == "" || method == parse.AnyMethod {
		method = "ANY"
	}
	shape := fmt.Sprintf("%s: %s %s from a %s", langLabel(b.lang(cc.caller.Path)), method, b.r.route(cc.tail), cc.caller.Kind)
	if v := b.via(cc.caller, cc.line); v != "" {
		shape += ", " + v
	}
	shape += "; base: " + b.base(cc.member, cc.tokens)
	reason := u.Reason
	if len(u.Detail) > 0 {
		reason += " (" + strings.Join(b.r.list(u.Detail, b.r.member), ", ") + ")"
	}
	return b.card("unlinked_call", cc.member, cc.caller.Path, cc.line, reason, shape)
}

// uncalled lists the routes no call in the set links to.
func (b *builder) uncalled() error {
	for _, m := range b.o.Members {
		ur := UncalledRoutes{Member: b.r.member(m.Name)}
		routes := b.routes[m.Name]
		sort.Slice(routes, func(i, j int) bool { return routes[i].node.ID < routes[j].node.ID })
		for _, r := range routes {
			if r.test {
				continue
			}
			ur.Routes++
			in, err := b.o.Store.InEdgesInRepo(m.Name, r.node.ID, parse.EdgeConsumes)
			if err != nil {
				return err
			}
			if len(in) > 0 {
				continue
			}
			ur.Uncalled++
			if len(ur.Cards) < b.max {
				method := r.method
				if method == "" || method == parse.AnyMethod {
					method = "ANY"
				}
				ur.Cards = append(ur.Cards, b.card("route_not_linked", m.Name, r.node.Path, propInt(r.node.Props, "start_line"), "could not link",
					fmt.Sprintf("%s: route %s %s, no call in the set links to it", langLabel(b.lang(r.node.Path)), method, b.r.route(r.path))))
			}
		}
		b.rep.HTTP.Uncalled = append(b.rep.HTTP.Uncalled, ur)
	}
	return nil
}

// serviceMap lists member to member links: HTTP and gRPC call sites with
// how each matched, and message sites (MediatR, event bus) counted apart.
func (b *builder) serviceMap() error {
	for _, m := range b.o.Members {
		res, err := rank.ServiceCalls(b.o.Store, m.Name)
		if err != nil {
			return err
		}
		for _, l := range res.Services {
			sl := ServiceLink{From: b.r.member(m.Name), To: b.r.member(l.Repo)}
			match := map[string]int{}
			for _, s := range l.Sites {
				if s.Event != "" || s.Handler != "" {
					sl.Messages++
					continue
				}
				sl.Sites++
				match[s.Match]++
			}
			sl.Match = sortedCounts(match)
			b.rep.ServiceMap = append(b.rep.ServiceMap, sl)
		}
	}
	return nil
}

// nearMiss flags a path_suffix link when a route of a third member differs
// from the call's path in one literal segment.
func (b *builder) nearMiss(member string, c graph.Node, e graph.Edge) {
	target := e.Props["to_repo"]
	if target == "" {
		target = member
	}
	tail := segments(e.Props["tail"])
	if len(tail) == 0 {
		return
	}
	for _, m := range b.o.Members {
		if m.Name == member || m.Name == target {
			continue
		}
		for _, r := range b.routes[m.Name] {
			if r.test || !oneSegmentOff(segments(r.path), tail, r.fold) {
				continue
			}
			line := atoi(e.Props["line"])
			b.hint(b.card("path_suffix_near_miss", member, c.Path, line, "path_suffix link with a near match",
				fmt.Sprintf("%s: call %s linked to %s by path suffix; a route in %s differs in one segment",
					langLabel(b.lang(c.Path)), b.r.route(e.Props["tail"]), b.r.member(target), b.r.member(m.Name))))
			return
		}
	}
}

// oneSegmentOff reports a route whose last len(tail) segments differ from
// the call's only in the first one: the segment where a suffix match leaves
// the base URL's part unknown.
func oneSegmentOff(route, tail []string, fold bool) bool {
	if len(tail) > len(route) {
		return false
	}
	off := len(route) - len(tail)
	diff := 0
	for i, t := range tail {
		s := route[off+i]
		if t == "{}" && s != "{}" {
			return false // a value known at run time is no specific literal
		}
		if s == "{}" || s == t || fold && strings.EqualFold(s, t) {
			continue
		}
		if i > 0 {
			return false
		}
		diff++
	}
	return diff == 1
}

func segments(p string) []string {
	var out []string
	for _, s := range strings.Split(parse.NormalizeHTTPPath(p), "/") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
