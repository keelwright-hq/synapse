package index

import (
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// isClientTypeName reports a type named like an HTTP client: PeopleClient,
// IPeopleClient. "Client" alone and IClient are too generic.
func isClientTypeName(name string) bool {
	base := strings.TrimSuffix(name, "Client")
	return base != name && base != "" && base != "I"
}

// clientUses collects, per using file and per provider member, the client
// type names a file uses that the provider declares.
type clientUses map[clientUseKey]*clientUse

type clientUse struct {
	names map[string]bool
	line  int // first using declaration's start line
}

type clientUseKey struct {
	user     *csWorkspaceMember
	path     string
	provider *csWorkspaceMember
}

func (c clientUses) add(user *csWorkspaceMember, decl graph.Node, provider *csWorkspaceMember, name string) {
	k := clientUseKey{user, decl.Path, provider}
	u := c[k]
	if u == nil {
		u = &clientUse{names: map[string]bool{}}
		c[k] = u
	}
	u.names[name] = true
	if l, err := strconv.Atoi(decl.Props["start_line"]); err == nil && l > 0 && decl.Kind != parse.KindModule && (u.line == 0 || l < u.line) {
		u.line = l
	}
}

// link writes a consumes edge, match client_type, from each using file's
// module to the provider's service node. A file the http.clients mapping
// already linked keeps one edge, with the client names merged.
func (c clientUses) link(overlay graph.Store, w *overlayWriter) (int, error) {
	keys := make([]clientUseKey, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.user.Name != b.user.Name {
			return a.user.Name < b.user.Name
		}
		if a.path != b.path {
			return a.path < b.path
		}
		return a.provider.Name < b.provider.Name
	})
	services := map[*csWorkspaceMember]graph.Node{}
	added := 0
	for _, k := range keys {
		mod, err := k.user.Store.GetNode(graph.NodeID("module:" + k.path))
		if err != nil {
			continue
		}
		svc, ok := services[k.provider]
		if !ok {
			svc, err = k.provider.Store.GetNode(bind.ServiceNodeID(k.provider.Name))
			if err != nil {
				if svc, err = bind.PutServiceNode(k.provider.Name, k.provider.Store); err != nil {
					return added, err
				}
			}
			services[k.provider] = svc
		}
		names := c[k].names
		props := map[string]string{
			parse.PropProvenance: parse.ProvenanceInferred,
			"match":              bind.MatchClientType,
		}
		if c[k].line > 0 {
			props["line"] = strconv.Itoa(c[k].line)
		}
		// Merge with an edge the http.clients mapping wrote: keep its
		// provenance and line, add the names.
		if prev, err := overlay.OutEdges(graph.NodeID(mod.Props[uri.PropKey]), parse.EdgeConsumes); err == nil {
			for _, e := range prev {
				if string(e.To) != svc.Props[uri.PropKey] || e.Props["match"] != bind.MatchClientType {
					continue
				}
				for k, v := range e.Props {
					props[k] = v
				}
				for _, n := range strings.Split(e.Props["client"], ",") {
					if n != "" {
						names[n] = true
					}
				}
			}
		}
		list := make([]string, 0, len(names))
		for n := range names {
			list = append(list, n)
		}
		sort.Strings(list)
		props["client"] = strings.Join(list, ",")
		ok, err = w.put(mod, svc, parse.EdgeConsumes, props)
		if err != nil {
			return added, err
		}
		if ok {
			added++
		}
	}
	return added, nil
}
