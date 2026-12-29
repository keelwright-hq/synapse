package rank

import (
	"path"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// preferDeclarations narrows the nodes that carry a seed's exact name to the
// ones it most likely means. It never returns an empty list for a non-empty
// one, and may leave several for the caller to list. In order:
//
//  1. A declaration in production code. It wins over an external type stub,
//     a module or a package of the same name.
//  2. An external type stub (a type from a package, or one whose file has no
//     code left) that something references. Only a type or spec
//     schema declared in the repository wins over it, also when it is in
//     test code: a stub is another file's or workspace member's stand-in for
//     such a type.
//  3. A production module.
//  4. Test and mock code.
//
// A module with nothing in the graph (a file that is commented out or did not
// parse) loses to every declaration and stub, but not to a package or another
// module: a file with only top-level code can look the same.
func preferDeclarations(store graph.Store, matches []graph.Node) ([]graph.Node, error) {
	v := newView(store)
	var kept []graph.Node
	declared := false
	for _, m := range matches {
		if m.Kind == parse.KindModule {
			empty, err := emptyModule(v, m)
			if err != nil {
				return nil, err
			}
			if empty {
				continue
			}
		}
		kept = append(kept, m)
		declared = declared || isDeclaration(m.Kind)
	}
	if !declared {
		return matches, nil
	}

	var stubs, usedStubs, rest, code []graph.Node
	prodCode, prodModule, declaredType := false, false, false
	for _, m := range kept {
		if m.Kind == parse.KindType && m.Props[parse.PropExternal] == "1" {
			stubs = append(stubs, m)
			used, err := hasEdge(v, m, "in")
			if err != nil {
				return nil, err
			}
			if used {
				usedStubs = append(usedStubs, m)
			}
			continue
		}
		rest = append(rest, m)
		if isDeclaration(m.Kind) {
			code = append(code, m)
			prodCode = prodCode || !isTestNode(m)
			declaredType = declaredType || m.Kind == parse.KindType || m.Kind == parse.KindSchema
		} else if m.Kind == parse.KindModule {
			prodModule = prodModule || !isTestNode(m)
		}
	}
	if len(usedStubs) > 0 && !prodCode && !declaredType {
		return usedStubs, nil
	}
	if len(rest) == 0 {
		return stubs, nil
	}
	if !prodCode && prodModule {
		// Only test code declares the name: the production module stays in
		// the list, and the caller prefers production.
		return rest, nil
	}
	pool := rest
	if prodCode {
		code, pool = productionOnly(code), productionOnly(rest)
	}
	if len(code) == 1 {
		return code, nil
	}
	// A Swift type shares its name with its extensions and with the module
	// named after its file (Foo.swift). One type declaration wins over those.
	if decl, ok := uniqueTypeDeclaration(pool); ok {
		return []graph.Node{decl}, nil
	}
	return rest, nil
}

func isDeclaration(kind string) bool {
	switch kind {
	case parse.KindFunction, parse.KindMethod, parse.KindType, parse.KindOperation, parse.KindSchema, parse.KindConstant:
		return true
	}
	return false
}

// emptyModule reports a module that declares, imports and calls nothing, and
// that nothing imports.
func emptyModule(v view, m graph.Node) (bool, error) {
	if has, err := hasEdge(v, m, "out"); has || err != nil {
		return false, err
	}
	in, err := v.edges(repoOf(m), m.ID, parse.EdgeImports, "in")
	return len(in) == 0, err
}

func hasEdge(v view, n graph.Node, dir string) (bool, error) {
	edges, err := v.edges(repoOf(n), n.ID, "", dir)
	return len(edges) > 0, err
}

// pathQuery returns the repo-relative path a seed like "app/recs/ranker.py"
// or "./app/recs/ranker.py" names, or "" for a seed that is not shaped like
// one. A bare file name ("ranker.py") is matched by name instead, and a seed
// with a leading "/" is a route.
func pathQuery(query string) string {
	q := strings.ReplaceAll(strings.TrimSpace(query), "\\", "/")
	if !strings.Contains(q, "/") || strings.HasPrefix(q, "/") || strings.Contains(q, "://") || strings.ContainsAny(q, "#") {
		return ""
	}
	return path.Clean(q)
}

// fileDeclQuery splits a seed that names a declaration with its file
// ("app/recs/ranker.py:score", "ranker.py#Ranker.score", "ranker.py::score")
// into the two, or returns "" for a seed not shaped like one.
func fileDeclQuery(query string) (file, decl string) {
	q := strings.TrimSuffix(strings.ReplaceAll(strings.TrimSpace(query), "\\", "/"), "()")
	if strings.Contains(q, "://") {
		return "", ""
	}
	i := strings.LastIndexAny(q, "/")
	j := strings.IndexAny(q[i+1:], ":#")
	if j < 0 {
		return "", ""
	}
	file, decl = q[:i+1+j], strings.TrimLeft(q[i+1+j:], ":#")
	if path.Ext(file) == "" || decl == "" || strings.Trim(decl, "0123456789:-") == "" {
		return "", "" // `Store::save`, or a line number
	}
	return path.Clean(file), strings.ReplaceAll(decl, "::", ".")
}

// fileDeclMatches finds the declarations a fileDeclQuery seed names. The file
// is its repo-relative path; else the end of one ("recs/ranker.py"), or an
// absolute path that ends in one, as the MCP answers print it. Of several
// such files the longest match wins for an absolute path, and all count for a
// partial one.
func fileDeclMatches(store graph.Store, query string) ([]graph.Node, error) {
	file, decl := fileDeclQuery(query)
	if file == "" {
		return nil, nil
	}
	var exact, partial []graph.Node
	longest := 0
	err := store.ForEachNode(func(n graph.Node) bool {
		switch n.Kind {
		case parse.KindFunction, parse.KindMethod, parse.KindType, parse.KindConstant:
		default:
			return true
		}
		if n.Path == "" || declFragment(n.ID) != decl {
			return true
		}
		switch {
		case n.Path == file:
			exact = append(exact, n)
		case strings.HasSuffix(n.Path, "/"+file):
			partial = append(partial, n)
		case strings.HasPrefix(file, "/") && strings.HasSuffix(file, "/"+n.Path) && len(n.Path) >= longest:
			if len(n.Path) > longest {
				longest, partial = len(n.Path), nil
			}
			partial = append(partial, n)
		}
		return true
	})
	if len(exact) > 0 {
		return exact, err
	}
	return partial, err
}

// modulesOverFiles drops the file nodes whose module is also in nodes. A spec
// file (OpenAPI, GraphQL, Protobuf) has no module, so its file node stays.
func modulesOverFiles(nodes []graph.Node) []graph.Node {
	modules := map[string]bool{}
	for _, n := range nodes {
		if n.Kind == parse.KindModule {
			modules[repoOf(n)] = true
		}
	}
	var out []graph.Node
	for _, n := range nodes {
		if n.Kind == parse.KindModule || !modules[repoOf(n)] {
			out = append(out, n)
		}
	}
	return out
}
