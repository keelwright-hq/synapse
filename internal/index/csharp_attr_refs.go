package index

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// hasCSRepoOnlyRefs reports whether n records C# attribute or nameof type
// names.
func hasCSRepoOnlyRefs(n graph.Node) bool {
	return n.Props != nil && (n.Props[parse.PropAttrRefs] != "" || n.Props[parse.PropNameofRefs] != "")
}

// csRepoOnlyRefs returns, for each attribute and nameof name user records,
// the type names to try in order. `[Audited]` tries AuditedAttribute, then
// Audited (the C# compiler looks the attribute name up with and without the
// suffix), and so does `[Attrs.Audited]` with `using Attrs = Shop.Meta;`.
// `[AuditedAttribute]` and `nameof(Order)` try the name alone.
func csRepoOnlyRefs(user graph.Node) [][]string {
	var out [][]string
	for _, name := range splitList(user.Props[parse.PropAttrRefs]) {
		if strings.HasSuffix(name, "Attribute") {
			out = append(out, []string{name})
			continue
		}
		if _, target := parse.SplitAliasedType(name); target != "" {
			out = append(out, []string{parse.AliasedType(target + "Attribute"), name})
			continue
		}
		out = append(out, []string{name + "Attribute", name})
	}
	for _, name := range splitList(user.Props[parse.PropNameofRefs]) {
		out = append(out, []string{name})
	}
	return out
}

// pickCSRepoOnlyType returns the one repo type the first candidate name with
// any declaration resolves to. A candidate declared more than once stops the
// search with no pick: `[Audited]` with two AuditedAttribute types does not
// fall back to a type named Audited. Names no repo type declares give no
// external stub: attributes such as [HttpGet] or [Authorize] would add a stub
// to every controller.
func pickCSRepoOnlyType(cands []string, typesByName map[string][]graph.Node) (graph.Node, bool) {
	for _, name := range cands {
		switch types := typesByName[parse.TypeLeaf(name)]; len(types) {
		case 0:
			continue
		case 1:
			return types[0], true
		default:
			return graph.Node{}, false
		}
	}
	return graph.Node{}, false
}

func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
