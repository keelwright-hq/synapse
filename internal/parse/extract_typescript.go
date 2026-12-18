package parse

import (
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

func extractTypeScript(path string, src []byte, root *tree_sitter.Node) Result {
	b := newBuilder(path, src)
	fid := fileID(path)
	b.put(graph.Node{ID: fid, Kind: KindFile, Name: path, Path: path})

	modName := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	mid := moduleID(path)
	b.put(graph.Node{ID: mid, Kind: KindModule, Name: modName, Path: path})
	b.edge(fid, mid, EdgeContains)

	walkTS(b, root, mid, "")
	extractHTTPJS(b, root, mid)
	return b.result("typescript")
}

func walkTS(b *builder, n *tree_sitter.Node, module, current graph.NodeID) {
	if n == nil {
		return
	}

	switch n.Kind() {
	case "import_statement":
		extractTSImport(b, n, module)
		return

	case "export_statement":
		// `export { X } from './x'` re-exports another module: an import.
		// The re-exported names are still uses (renaming the type breaks it),
		// so the clause is walked as well.
		if field(n, "source") != nil {
			extractTSImport(b, n, module)
		}

	case "identifier", "property_identifier", "type_identifier":
		// Type annotations, generics, `new Foo()`, `Foo.bar()`: a type reference
		// from the enclosing declaration (the index keeps only names that resolve).
		// Built-ins (string, number, void) and single-letter generics don't
		// look like type names and are skipped.
		if t := b.text(n); looksLikeTypeName(t) {
			b.addListProp(ownerOr(current, module), PropTypeRefs, t)
		} else if looksLikeConstName(t) {
			b.addListProp(ownerOr(current, module), PropConstRefs, t)
		}
		return

	case "function_declaration":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			id := funcID(b.path, name)
			node := graph.Node{ID: id, Kind: KindFunction, Name: name, Path: b.path}
			if doc := precedingTSDoc(b, n); doc != "" {
				node.Props = map[string]string{PropDoc: doc}
			}
			b.putSpan(n, node)
			b.edge(module, id, EdgeContains)
			b.nest(current, id)
			walkTSFunction(b, n, module, id)
			return
		}

	case "method_definition":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			id := methodID(b.path, containingTSClassName(b, n), name)
			node := graph.Node{ID: id, Kind: KindMethod, Name: name, Path: b.path}
			if doc := precedingTSDoc(b, n); doc != "" {
				node.Props = map[string]string{PropDoc: doc}
			}
			b.putSpan(n, node)
			b.edge(memberParent(b, n, module), id, EdgeContains)
			walkTSFunction(b, n, module, id)
			return
		}

	case "class_declaration", "interface_declaration", "type_alias_declaration", "enum_declaration":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			id := typeID(b.path, name)
			b.putSpan(n, graph.Node{ID: id, Kind: KindType, Name: name, Path: b.path})
			b.edge(module, id, EdgeContains)
			current = id
		}
		walkClassParts(b, n, current, func(c *tree_sitter.Node) { walkTS(b, c, module, current) })
		return

	case "lexical_declaration", "variable_declaration":
		if current == "" {
			jsTopLevelConsts(b, n, module)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			decl := n.NamedChild(i)
			if decl == nil || decl.Kind() != "variable_declarator" {
				walkTS(b, decl, module, current)
				continue
			}
			nameNode := field(decl, "name")
			value := field(decl, "value")
			if nameNode != nil && value != nil &&
				(value.Kind() == "arrow_function" || value.Kind() == "function_expression") {
				name := b.text(nameNode)
				id := funcID(b.path, name)
				b.putSpan(value, graph.Node{ID: id, Kind: KindFunction, Name: name, Path: b.path})
				b.edge(module, id, EdgeContains)
				b.nest(current, id)
				walkTSFunction(b, value, module, id)
				continue
			}
			// A module-level name bound to a wrapped function literal
			// (inngest.createFunction(cfg, handler), memo(fn), withAuth(fn)) is a
			// function too; the wrapper call and the literal's body belong to it.
			// Only at module scope: inside a function, `const xs = arr.map(fn)`
			// is a local value, not an addressable symbol.
			if nameNode != nil && current == "" && wrapsFunctionLiteral(b, value) {
				name := b.text(nameNode)
				id := funcID(b.path, name)
				b.putSpan(value, graph.Node{ID: id, Kind: KindFunction, Name: name, Path: b.path})
				b.edge(module, id, EdgeContains)
				walkTS(b, field(decl, "type"), module, id)
				walkTS(b, value, module, id)
				continue
			}
			// The declared name is not a use; its type annotation and value are.
			for _, part := range []string{"type", "value"} {
				walkTS(b, field(decl, part), module, current)
			}
		}
		return

	case "call_expression":
		// Calls outside any named function belong to the module.
		if name := calleeName(b, field(n, "function")); name != "" {
			sid := symbolID(name)
			b.put(graph.Node{ID: sid, Kind: KindSymbol, Name: name})
			b.edge(ownerOr(current, module), sid, EdgeCalls)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkTS(b, n.NamedChild(i), module, current)
		}
		return
	}

	for i := uint(0); i < n.NamedChildCount(); i++ {
		walkTS(b, n.NamedChild(i), module, current)
	}
}

func precedingTSDoc(b *builder, n *tree_sitter.Node) string {
	if n == nil {
		return ""
	}
	prev := n.PrevSibling()
	for prev != nil {
		k := prev.Kind()
		if k != "comment" && k != "html_comment" {
			break
		}
		t := strings.TrimSpace(b.text(prev))
		if strings.HasPrefix(t, "/**") {
			t = strings.TrimPrefix(t, "/**")
			t = strings.TrimSuffix(t, "*/")
			var lines []string
			for _, line := range strings.Split(t, "\n") {
				line = strings.TrimSpace(line)
				line = strings.TrimPrefix(line, "*")
				line = strings.TrimSpace(line)
				if line != "" {
					lines = append(lines, line)
				}
			}
			return strings.Join(lines, "\n")
		}
		prev = prev.PrevSibling()
	}
	return ""
}

// walkTSFunction walks a function's parameters, return type and body as code
// owned by id; only its name is skipped.
func walkTSFunction(b *builder, n *tree_sitter.Node, module, id graph.NodeID) {
	name := field(n, "name")
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if c := n.NamedChild(i); c != nil && !sameNode(c, name) {
			walkTS(b, c, module, id)
		}
	}
}

func containingTSClassName(b *builder, n *tree_sitter.Node) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() != "class_declaration" {
			continue
		}
		if nameNode := field(p, "name"); nameNode != nil {
			return b.text(nameNode)
		}
		break
	}
	return "class"
}

func extractTSImport(b *builder, n *tree_sitter.Node, parent graph.NodeID) {
	var spec string
	walkNamed(n, func(c *tree_sitter.Node) {
		if c.Kind() == "string" {
			spec = unquote(b.text(c))
		}
	})
	if spec == "" {
		return
	}
	iid := importID(b.path, spec)
	b.put(graph.Node{ID: iid, Kind: KindImport, Name: spec, Path: b.path})
	b.edge(parent, iid, EdgeImports)
}
