package rank

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
)

// NodeBrief is the short form of a node that search_graph and resolve_api
// return: what to pass back as a symbol, where to read it, and the few
// properties that say what it is. Index-time properties (git_* co-change
// counts, call_args, var_types, type_refs and the like) are left out: on
// eShop they were 2,000 to 6,500 characters per result and no agent used them.
type NodeBrief struct {
	// Ref is what to pass back as a symbol: the repo:// URI, or the node ID
	// in a graph without URIs.
	Ref     string            `json:"ref"`
	Kind    string            `json:"kind"`
	Name    string            `json:"name,omitempty"`
	Repo    string            `json:"repo,omitempty"`
	Path    string            `json:"path,omitempty"`
	Line    int               `json:"line,omitempty"`
	EndLine int               `json:"end_line,omitempty"`
	Test    bool              `json:"test,omitempty"`
	Props   map[string]string `json:"props,omitempty"`
}

// briefProps are the properties a NodeBrief keeps, with the longest value
// kept for each (0 = whole value).
var briefProps = map[string]int{
	"method":       0,
	"path":         0,
	"route":        0,
	"handler":      0,
	"operation_id": 0,
	"grpc_path":    0,
	"type_kind":    0,
	"external":     0,
	"unmounted":    0,
	"test_reason":  0,
	"value":        120,
	"doc":          160,
}

// Brief returns the short form of n, with its path rewritten by m.
func Brief(n graph.Node, m PathMapper) NodeBrief {
	u := propURI(n)
	b := NodeBrief{
		Ref:     string(n.ID),
		Kind:    n.Kind,
		Name:    n.Name,
		Line:    propInt(n.Props, "start_line"),
		EndLine: propInt(n.Props, "end_line"),
		Test:    isTestNode(n),
	}
	if u != "" {
		b.Ref = u
		b.Repo = repoOfURI(u)
	}
	b.Path = m.Map(b.Repo, n.Path)
	if b.EndLine == b.Line {
		b.EndLine = 0
	}
	for k, max := range briefProps {
		v := n.Props[k]
		if v == "" {
			continue
		}
		if k == "doc" {
			v, _, _ = strings.Cut(v, "\n")
		}
		if max > 0 && len(v) > max {
			v = v[:max] + "…"
		}
		if b.Props == nil {
			b.Props = map[string]string{}
		}
		b.Props[k] = v
	}
	return b
}

// Briefs returns the short form of each node.
func Briefs(nodes []graph.Node, m PathMapper) []NodeBrief {
	out := make([]NodeBrief, len(nodes))
	for i, n := range nodes {
		out[i] = Brief(n, m)
	}
	return out
}

// APIHitBrief is the short form of a ContractHit.
type APIHitBrief struct {
	NodeBrief
	Match string `json:"match,omitempty"`
}

// APIResolveBrief is the short form of an APIResolveResult that resolve_api
// returns.
type APIResolveBrief struct {
	Operation NodeBrief     `json:"operation"`
	Providers []APIHitBrief `json:"providers"`
	Consumers []APIHitBrief `json:"consumers"`
	Warnings  []string      `json:"warnings,omitempty"`
}

// Brief returns the short form of r, with paths rewritten by m.
func (r APIResolveResult) Brief(m PathMapper) APIResolveBrief {
	hits := func(in []ContractHit) []APIHitBrief {
		out := make([]APIHitBrief, len(in))
		for i, h := range in {
			out[i] = APIHitBrief{NodeBrief: Brief(h.Node, m), Match: h.Match}
			if out[i].Repo == "" {
				out[i].Repo = repoOfURI(h.RepoURI)
				out[i].Path = m.Map(out[i].Repo, h.Node.Path)
			}
		}
		return out
	}
	return APIResolveBrief{
		Operation: Brief(r.Operation, m),
		Providers: hits(r.Providers),
		Consumers: hits(r.Consumers),
		Warnings:  r.Warnings,
	}
}
