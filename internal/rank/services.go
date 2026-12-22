package rank

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// repoIterStore is a federated workspace store that can list one member.
type repoIterStore interface {
	repoScopedStore
	ForEachNodeInRepo(repo string, fn func(graph.Node) bool) error
	// OverlayOutEdgesInRepo and OverlayInEdgesInRepo read only the edges
	// between members, for a node already read from repo.
	OverlayOutEdgesInRepo(repo string, n graph.Node, t graph.EdgeType) ([]graph.Edge, error)
	OverlayInEdgesInRepo(repo string, n graph.Node, t graph.EdgeType) ([]graph.Edge, error)
	MemberNames() []string
}

// ServiceSite is one cross-service HTTP dependency: a call site (or, for
// match env_read, a file reading the target's base URL variable) and the
// route it reaches.
type ServiceSite struct {
	Repo      string `json:"repo"`
	Path      string `json:"path"`
	Line      int    `json:"line,omitempty"`
	Symbol    string `json:"symbol"`
	Target    string `json:"target"`
	Route     string `json:"route,omitempty"`      // METHOD /path
	RouteFile string `json:"route_file,omitempty"` // file declaring the route
	Match     string `json:"match"`
	Env       string `json:"env,omitempty"`
	// Client names the client types or methods (match client_type) the
	// file uses, comma-separated, from the target's http.clients.
	Client string `json:"client,omitempty"`
	// Via (match client_method, EndpointServices only) is the client method
	// in the target member that the site calls and that calls the route.
	Via string `json:"via,omitempty"`
	// Event, Handler and HandlerFile describe a message link (a triggers
	// edge between members: MediatR Send/Publish or an event-bus event):
	// the message types, the handler symbol and the file declaring it.
	Event       string `json:"event,omitempty"`
	Handler     string `json:"handler,omitempty"`
	HandlerFile string `json:"handler_file,omitempty"`
}

// ServiceLink groups the sites between a member and one other member.
type ServiceLink struct {
	Repo     string        `json:"repo"`
	Depth    int           `json:"depth"`
	Via      string        `json:"via,omitempty"`      // for depth > 1: the member it reaches the target through
	Calls    int           `json:"calls"`              // route-level call sites
	Messages int           `json:"messages,omitempty"` // message sites (triggers edges)
	Events   []string      `json:"events,omitempty"`   // message types sent or handled
	EnvReads []string      `json:"env_reads,omitempty"`
	Clients  []string      `json:"clients,omitempty"` // client names used (match client_type)
	Sites    []ServiceSite `json:"sites"`
}

// ServiceResult answers which members call a member, or which it calls,
// over HTTP or gRPC (consumes edges) or by message (triggers edges).
type ServiceResult struct {
	Member    string        `json:"member"`
	Direction string        `json:"direction"` // consumers | calls
	Services  []ServiceLink `json:"services"`
	// SameMember counts calls between the member's own code and its own
	// routes. They are not service dependencies and are left out of
	// Services; query services --endpoint lists them.
	SameMember int `json:"same_member_calls,omitempty"`
	// MockOnly (calls only) counts the member's calls that no route is
	// linked to and whose path only a mock route serves.
	MockOnly int `json:"mock_only_calls,omitempty"`
}

func asRepoIter(store graph.Store) (repoIterStore, error) {
	ri, ok := store.(repoIterStore)
	if !ok {
		return nil, fmt.Errorf("rank: service queries need a workspace (--workspace)")
	}
	return ri, nil
}

// isHTTPTarget reports a code route or a member's service node: the ends of
// HTTP consumes edges.
func isHTTPTarget(n graph.Node) bool {
	return n.Props[propHTTPService] == "1" || n.Kind == parse.KindOperation && n.Props["source"] == "code"
}

// ServiceCalls lists the members that member calls over HTTP, with each call
// site and the route it was linked to.
func ServiceCalls(store graph.Store, member string) (ServiceResult, error) {
	ri, err := asRepoIter(store)
	if err != nil {
		return ServiceResult{}, err
	}
	res := ServiceResult{Member: member, Direction: "calls"}
	var callers, senders []graph.Node
	err = ri.ForEachNodeInRepo(member, func(n graph.Node) bool {
		// Modules hold env_read and client_type edges.
		if n.Props[parse.PropHTTPClients] != "" || n.Kind == parse.KindModule {
			callers = append(callers, n)
		}
		if isMessageEnd(n) {
			senders = append(senders, n)
		}
		return true
	})
	if err != nil {
		return res, err
	}
	links := map[string]*ServiceLink{}
	var unlinked []clientCall
	for _, c := range callers {
		edges, err := ri.OutEdgesInRepo(member, c.ID, parse.EdgeConsumes)
		if err != nil {
			return res, err
		}
		unlinked = append(unlinked, unlinkedCallsOf(c, edges)...)
		for _, e := range edges {
			to := otherRepo(e, "out", member)
			target, err := ri.GetNodeInRepo(to, e.To)
			if err != nil || !isHTTPTarget(target) {
				continue
			}
			if to == member {
				res.SameMember++
				continue
			}
			addSite(links, to, 1, "", site(member, c, to, target, e))
		}
	}
	for _, c := range senders {
		// Sends within the member are calls, not service links, so only the
		// overlay is read: this runs for every method, function and type.
		edges, err := ri.OverlayOutEdgesInRepo(member, c, parse.EdgeTriggers)
		if err != nil {
			return res, err
		}
		for _, e := range edges {
			to := otherRepo(e, "out", member)
			if to == member {
				continue
			}
			handler, err := ri.GetNodeInRepo(to, e.To)
			if err != nil {
				continue
			}
			addSite(links, to, 1, "", messageSite(member, c, to, handler, e))
		}
	}
	res.Services = sortedLinks(links)
	res.MockOnly, err = mockOnlyCalls(ri, unlinked)
	return res, err
}

// ServiceConsumers lists the members that call member over HTTP. With depth
// > 1 it also lists members that reach it through those callers.
func ServiceConsumers(store graph.Store, member string, depth int) (ServiceResult, error) {
	ri, err := asRepoIter(store)
	if err != nil {
		return ServiceResult{}, err
	}
	if depth <= 0 {
		depth = 1
	}
	res := ServiceResult{Member: member, Direction: "consumers"}
	links := map[string]*ServiceLink{}
	seen := map[string]bool{member: true}
	frontier := []string{member}
	for d := 1; d <= depth && len(frontier) > 0; d++ {
		var next []string
		for _, target := range frontier {
			var ends, handlers []graph.Node
			err := ri.ForEachNodeInRepo(target, func(n graph.Node) bool {
				if isHTTPTarget(n) {
					ends = append(ends, n)
				}
				if isMessageEnd(n) {
					handlers = append(handlers, n)
				}
				return true
			})
			if err != nil {
				if errors.Is(err, graph.ErrNotFound) {
					continue
				}
				return res, err
			}
			for _, end := range ends {
				edges, err := ri.InEdgesInRepo(target, end.ID, parse.EdgeConsumes)
				if err != nil {
					return res, err
				}
				for _, e := range edges {
					from := otherRepo(e, "in", target)
					if d == 1 && from == member {
						res.SameMember++
					}
					if from == target || from == member {
						continue
					}
					if d > 1 && links[from] != nil && links[from].Depth < d {
						continue // already a closer caller
					}
					caller, err := ri.GetNodeInRepo(from, e.From)
					if err != nil {
						continue
					}
					via := ""
					if d > 1 {
						via = target
					}
					addSite(links, from, d, via, site(from, caller, target, end, e))
					if !seen[from] {
						seen[from] = true
						next = append(next, from)
					}
				}
			}
			for _, h := range handlers {
				// Overlay only, as in ServiceCalls: this runs for every method,
				// function and type of the member.
				edges, err := ri.OverlayInEdgesInRepo(target, h, parse.EdgeTriggers)
				if err != nil {
					return res, err
				}
				for _, e := range edges {
					from := otherRepo(e, "in", target)
					if from == target || from == member {
						continue // same-member sends are calls, not service links
					}
					if d > 1 && links[from] != nil && links[from].Depth < d {
						continue
					}
					sender, err := ri.GetNodeInRepo(from, e.From)
					if err != nil {
						continue
					}
					via := ""
					if d > 1 {
						via = target
					}
					addSite(links, from, d, via, messageSite(from, sender, target, h, e))
					if !seen[from] {
						seen[from] = true
						next = append(next, from)
					}
				}
			}
		}
		sort.Strings(next)
		frontier = next
	}
	res.Services = sortedLinks(links)
	return res, nil
}

func site(repo string, caller graph.Node, target string, end graph.Node, e graph.Edge) ServiceSite {
	s := ServiceSite{
		Repo: repo, Path: caller.Path, Symbol: symbolLabel(caller), Target: target,
		Match: e.Props["match"], Env: e.Props["env"], Client: e.Props["client"],
	}
	s.Line = propInt(e.Props, "line")
	if s.Line == 0 {
		s.Line = propInt(caller.Props, "start_line")
	}
	if end.Kind == parse.KindOperation {
		s.Route = end.Name
		s.RouteFile = end.Path
	}
	return s
}

// isMessageEnd reports a node that can send or handle a message: the ends of
// triggers edges (methods, functions, and handler classes with no Handle).
func isMessageEnd(n graph.Node) bool {
	return n.Kind == parse.KindMethod || n.Kind == parse.KindFunction || n.Kind == parse.KindType
}

// messageSite is one message link between members: the sending code and
// the handler it reaches.
func messageSite(repo string, sender graph.Node, target string, handler graph.Node, e graph.Edge) ServiceSite {
	s := ServiceSite{
		Repo: repo, Path: sender.Path, Symbol: symbolLabel(sender), Target: target,
		Match: e.Props["match"], Event: e.Props["event"],
		Handler: symbolLabel(handler), HandlerFile: handler.Path,
	}
	if s.Match == "" {
		s.Match = string(parse.EdgeTriggers)
	}
	s.Line = propInt(e.Props, "line")
	if s.Line == 0 {
		s.Line = propInt(sender.Props, "start_line")
	}
	return s
}

// splitEvents splits a comma-separated event list, keeping the commas inside
// generic arguments (IdentifiedCommand<CreateOrderCommand,bool>).
func splitEvents(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func addSite(links map[string]*ServiceLink, repo string, depth int, via string, s ServiceSite) {
	l := links[repo]
	if l == nil {
		l = &ServiceLink{Repo: repo, Depth: depth, Via: via}
		links[repo] = l
	}
	switch {
	case s.Handler != "":
		l.Messages++
		for _, ev := range splitEvents(s.Event) {
			if ev != "" && !containsString(l.Events, ev) {
				l.Events = append(l.Events, ev)
				sort.Strings(l.Events)
			}
		}
	case s.Route != "":
		l.Calls++
	case s.Env != "" && !containsString(l.EnvReads, s.Env):
		l.EnvReads = append(l.EnvReads, s.Env)
		sort.Strings(l.EnvReads)
	}
	for _, c := range strings.Split(s.Client, ",") {
		if c != "" && !containsString(l.Clients, c) {
			l.Clients = append(l.Clients, c)
			sort.Strings(l.Clients)
		}
	}
	l.Sites = append(l.Sites, s)
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func sortedLinks(links map[string]*ServiceLink) []ServiceLink {
	out := make([]ServiceLink, 0, len(links))
	for _, l := range links {
		sort.Slice(l.Sites, func(i, j int) bool {
			a, b := l.Sites[i], l.Sites[j]
			if (a.Route == "") != (b.Route == "") {
				return a.Route != "" // route-level sites first
			}
			if (a.Handler == "") != (b.Handler == "") {
				return a.Handler != "" // then message sites, then env and client reads
			}
			if a.Path != b.Path {
				return a.Path < b.Path
			}
			if a.Line != b.Line {
				return a.Line < b.Line
			}
			if a.Route != b.Route {
				return a.Route < b.Route
			}
			return a.Handler < b.Handler
		})
		out = append(out, *l)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		return out[i].Repo < out[j].Repo
	})
	return out
}

// repoOnly limits seed lookups to one member of a federated store.
type repoOnly struct {
	graph.Store
	ri   repoIterStore
	repo string
}

func (r repoOnly) GetNode(id graph.NodeID) (graph.Node, error) { return r.ri.GetNodeInRepo(r.repo, id) }

func (r repoOnly) OutEdges(from graph.NodeID, et graph.EdgeType) ([]graph.Edge, error) {
	return r.ri.OutEdgesInRepo(r.repo, from, et)
}

func (r repoOnly) InEdges(to graph.NodeID, et graph.EdgeType) ([]graph.Edge, error) {
	return r.ri.InEdgesInRepo(r.repo, to, et)
}

func (r repoOnly) ForEachNode(fn func(graph.Node) bool) error {
	return r.ri.ForEachNodeInRepo(r.repo, fn)
}

// ResolveSeedInRepo resolves a seed like ResolveSeed, looking only at one
// workspace member, and pins it there so later reads of the seed stay in
// that member. On a single-repo store it is ResolveSeed.
func ResolveSeedInRepo(store graph.Store, repo, query string) (graph.NodeID, error) {
	ri, ok := store.(repoIterStore)
	if !ok || repo == "" {
		return ResolveSeed(store, query)
	}
	id, err := ResolveSeed(repoOnly{Store: store, ri: ri, repo: repo}, query)
	if m := repoOfURI(query); err != nil && m != "" && m != repo {
		return "", fmt.Errorf("%w: %q is in member %q, but --repo is %q; drop --repo", graph.ErrNotFound, query, m, repo)
	}
	if err != nil {
		return "", err
	}
	if _, err := ri.GetNodeInRepo(repo, id); err != nil {
		return "", fmt.Errorf("symbol %q in member %q: %w", query, repo, err)
	}
	return id, nil
}
