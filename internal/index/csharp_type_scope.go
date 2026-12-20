package index

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// csNameScope holds what decides which C# type a bare name means in a file:
// the namespaces each file declares, its using directives, and the global
// usings of its project (workspace member or repository).
type csNameScope struct {
	namespaces map[string][]string // file path -> namespaces it declares
	// inner holds the usings written inside a file's namespace; outer the
	// ones at the top of the file, which C# searches together with the
	// global usings. Entries are namespaces or, for `using X = Ns.X`, the
	// alias target.
	inner, outer map[string][]string
	globals      []string
}

func newCSNameScope() *csNameScope {
	return &csNameScope{namespaces: map[string][]string{}, inner: map[string][]string{}, outer: map[string][]string{}}
}

// add records a C# package (namespace) or import (using) node.
func (s *csNameScope) add(n graph.Node) {
	if n.Name == "" || languageFamily(n.Path) != "cs" {
		return
	}
	switch n.Kind {
	case parse.KindPackage:
		s.namespaces[n.Path] = append(s.namespaces[n.Path], n.Name)
	case parse.KindImport:
		switch {
		case n.Props[parse.PropGlobal] == "1":
			s.globals = append(s.globals, n.Name)
		case n.Props[parse.PropInNamespace] == "1":
			s.inner[n.Path] = append(s.inner[n.Path], n.Name)
		default:
			s.outer[n.Path] = append(s.outer[n.Path], n.Name)
		}
	}
}

// Ranks of how a file sees a type, best first, after C# name lookup: the
// file's own namespace, then the usings inside it, then each enclosing
// namespace, then the global namespace, then the usings at the top of the
// file together with the global usings. At each using level an alias that
// names the type beats a using of its namespace. Two types at the same rank
// are a compile error in C#, so a tie is left unresolved.
const (
	csRankInnerAlias = 1
	csRankInnerUsing = 2
	csRankEnclosing  = 10 // + levels out
	csRankGlobalNS   = 50
	csRankOuterAlias = 190
	csRankOuterUsing = 200
	csRankHidden     = 1 << 30
)

// rank says how code in userPath sees a type named name that is declared
// in the namespaces typeNS (none: the global namespace). Lower is better;
// csRankHidden means the file cannot name it without qualifying it.
func (s *csNameScope) rank(userPath, name string, typeNS []string) int {
	if len(typeNS) == 0 {
		return csRankGlobalNS
	}
	best := csRankHidden
	for _, ns := range typeNS {
		if r := s.rankNS(userPath, name, ns); r < best {
			best = r
		}
	}
	return best
}

func (s *csNameScope) rankNS(userPath, name, ns string) int {
	best := csRankHidden
	keep := func(r int) {
		if r < best {
			best = r
		}
	}
	alias := ns + "." + name
	for _, own := range s.namespaces[userPath] {
		if own == ns {
			return 0
		}
		if strings.HasPrefix(own, ns+".") {
			keep(csRankEnclosing + strings.Count(own[len(ns):], "."))
		}
	}
	for _, u := range s.inner[userPath] {
		switch u {
		case alias:
			keep(csRankInnerAlias)
		case ns:
			keep(csRankInnerUsing)
		}
	}
	for _, list := range [][]string{s.outer[userPath], s.globals} {
		for _, u := range list {
			switch u {
			case alias:
				keep(csRankOuterAlias)
			case ns:
				keep(csRankOuterUsing)
			}
		}
	}
	return best
}

// pick returns the one type among types that code in userPath sees best,
// using typeNS to find each type's namespaces. ok is false when no type is
// visible or two share the best rank.
func (s *csNameScope) pick(userPath, name string, types []graph.Node, typeNS func(graph.Node) []string) (graph.Node, int, bool) {
	best, bestRank, tie := graph.Node{}, csRankHidden, false
	for _, t := range types {
		r := s.rank(userPath, name, typeNS(t))
		switch {
		case r < bestRank:
			best, bestRank, tie = t, r, false
		case r == bestRank && r < csRankHidden && t.ID != best.ID:
			tie = true
		}
	}
	if bestRank == csRankHidden || tie {
		return graph.Node{}, bestRank, false
	}
	return best, bestRank, true
}
