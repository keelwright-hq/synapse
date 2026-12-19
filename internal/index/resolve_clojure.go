package index

import (
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// pickClojureTarget resolves a call from Clojure code. The extractor writes
// alias/name and referred names as ns.name, so a qualified call goes to the
// var of that name in that namespace. A bare call goes, in order, to this
// file, to another file of the same namespace (a .clj/.cljs pair), to a
// namespace the file requires (:refer :all, :use), and last to the one
// Clojure function of that name in the repository. Only Clojure definitions
// are candidates: a bare (get ...) never lands on a Ruby method.
func pickClojureTarget(caller graph.Node, calleeName string, defs []graph.Node, fileImports []string) (graph.NodeID, string, bool) {
	var cands []graph.Node
	for _, d := range defs {
		if languageFamily(d.Path) == "clj" {
			cands = append(cands, d)
		}
	}
	if len(cands) == 0 {
		return "", "", false
	}
	pick := func(nodes []graph.Node, prov string) (graph.NodeID, string, bool, bool) {
		switch len(nodes) {
		case 0:
			return "", "", false, false
		case 1:
			return nodes[0].ID, prov, true, true
		}
		// A multimethod and its defmethods share a name: the defmulti wins.
		if id, ok := disambiguateCandidates(caller, nodes); ok {
			return id, prov, true, true
		}
		return "", "", false, true
	}
	inNS := func(ns string) []graph.Node {
		var out []graph.Node
		for _, c := range cands {
			if c.Props[parse.PropNamespace] == ns {
				out = append(out, c)
			}
		}
		return out
	}

	qualifier, _ := splitCalleeQualifier(calleeName)
	if qualifier != "" {
		id, prov, ok, _ := pick(inNS(qualifier), parse.ProvenanceInferred)
		return id, prov, ok
	}

	var sameFile []graph.Node
	for _, c := range cands {
		if c.Path == caller.Path {
			sameFile = append(sameFile, c)
		}
	}
	if id, prov, ok, decided := pick(sameFile, parse.ProvenanceExtracted); decided {
		return id, prov, ok
	}
	if ns := caller.Props[parse.PropNamespace]; ns != "" {
		if id, prov, ok, decided := pick(inNS(ns), parse.ProvenanceInferred); decided {
			return id, prov, ok
		}
	}
	if len(fileImports) > 0 {
		imported := map[string]bool{}
		for _, imp := range fileImports {
			imported[imp] = true
		}
		var hit []graph.Node
		for _, c := range cands {
			if ns := c.Props[parse.PropNamespace]; ns != "" && imported[ns] {
				hit = append(hit, c)
			}
		}
		if id, prov, ok, decided := pick(hit, parse.ProvenanceInferred); decided {
			return id, prov, ok
		}
	}
	var funcs []graph.Node
	for _, c := range cands {
		if c.Kind == parse.KindFunction {
			funcs = append(funcs, c)
		}
	}
	if len(funcs) == 1 && !isCommonBuiltin(calleeName) {
		return funcs[0].ID, parse.ProvenanceInferred, true
	}
	return "", "", false
}
