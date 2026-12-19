package rank

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// qualifiedMatches finds declarations named by a namespace- or
// package-qualified query: "eShop.WebAppComponents.Services.ICatalogService"
// or "eShop.Ordering.API.OrdersApi.CreateOrderAsync". The part after the
// namespace is a node's declaration fragment (see declFragment); the part
// before it must be a namespace or package the node's file declares, or the
// end of one ("Services.ICatalogService" for namespace
// eShop.WebAppComponents.Services).
//
// It covers languages whose files declare a namespace or package node (C#,
// Java, Kotlin, Go, PHP). A namespace split over nested blocks
// (namespace A { namespace B { } }) is matched by its innermost part only.
func qualifiedMatches(store graph.Store, query string) ([]graph.Node, error) {
	q := strings.TrimSuffix(strings.TrimSpace(query), "()")
	q = strings.ReplaceAll(strings.ReplaceAll(q, "::", "."), "\\", ".")
	if q == "" || strings.ContainsAny(q, "/ #") || !strings.Contains(q, ".") {
		return nil, nil
	}
	var cands []graph.Node
	err := store.ForEachNode(func(n graph.Node) bool {
		switch n.Kind {
		case parse.KindFunction, parse.KindMethod, parse.KindType, parse.KindConstant:
		default:
			return true
		}
		frag := declFragment(n.ID)
		if frag != "" && len(q) > len(frag)+1 && strings.HasSuffix(q, "."+frag) {
			cands = append(cands, n)
		}
		return true
	})
	if err != nil || len(cands) == 0 {
		return nil, err
	}
	// Namespaces and packages each file declares: its package nodes.
	declared := map[string][]string{}
	if err := store.ForEachNode(func(n graph.Node) bool {
		if n.Kind == parse.KindPackage && n.Path != "" {
			k := repoOf(n) + "\x00" + n.Path
			declared[k] = append(declared[k], strings.ReplaceAll(n.Name, "\\", "."))
		}
		return true
	}); err != nil {
		return nil, err
	}
	var out []graph.Node
	for _, n := range cands {
		ns := q[:len(q)-len(declFragment(n.ID))-1]
		for _, d := range declared[repoOf(n)+"\x00"+n.Path] {
			if d == ns || strings.HasSuffix(d, "."+ns) {
				out = append(out, n)
				break
			}
		}
	}
	return out, nil
}
