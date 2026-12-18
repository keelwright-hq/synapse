package parse

import (
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

func extractPython(path string, src []byte, root *tree_sitter.Node) Result {
	b := newBuilder(path, src)
	fid := fileID(path)
	b.put(graph.Node{ID: fid, Kind: KindFile, Name: path, Path: path})

	modName := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	mid := moduleID(path)
	b.put(graph.Node{ID: mid, Kind: KindModule, Name: modName, Path: path})
	b.edge(fid, mid, EdgeContains)

	walkPython(b, root, mid, "")
	extractHTTPPython(b, root, mid)
	return b.result("python")
}

func walkPython(b *builder, n *tree_sitter.Node, module, current graph.NodeID) {
	if n == nil {
		return
	}

	switch n.Kind() {
	case "import_statement", "import_from_statement":
		extractPythonImport(b, n, module)
		return

	case "identifier":
		// A capitalized name used in code (`Foo()`, `isinstance(x, Foo)`, a type
		// hint) is a type reference; the index keeps only names that resolve.
		if t := b.text(n); looksLikeTypeName(t) {
			b.addListProp(ownerOr(current, module), PropTypeRefs, t)
		} else if looksLikeConstName(t) {
			b.addListProp(ownerOr(current, module), PropConstRefs, t)
		}
		return

	case "decorated_definition":
		// `@mark(...)` belongs to the function or class it decorates, not to
		// whatever encloses the definition.
		def := field(n, "definition")
		walkPython(b, def, module, current)
		owner := current
		if id := pythonDefinitionID(b, def); id != "" && b.nodes[id].ID != "" {
			owner = id
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil && c.Kind() == "decorator" {
				walkPython(b, c, module, owner)
			}
		}
		return

	case "assignment":
		// Module-level `ORDERS_TOPIC = "orders.created"` is a constant.
		if current == "" && isPythonModuleStatement(n) {
			if left := field(n, "left"); left != nil && left.Kind() == "identifier" && looksLikeConstName(b.text(left)) {
				if v, ok := stringLiteral(b, field(n, "right")); ok {
					b.putConstant(n, module, b.text(left), v)
				}
			}
		}
		// `X = ...` / `x: T = ...`: the target is not a use; its hint and value are.
		for _, part := range []string{"type", "right"} {
			walkPython(b, field(n, part), module, current)
		}
		return

	case "function_definition":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			recv := containingPythonClass(b, n)
			var id graph.NodeID
			kind := KindFunction
			if recv != "" {
				id = methodID(b.path, recv, name)
				kind = KindMethod
			} else {
				id = funcID(b.path, name)
			}
			b.putSpan(n, graph.Node{ID: id, Kind: kind, Name: name, Path: b.path})
			parent := module
			if tid := typeID(b.path, recv); recv != "" && b.nodes[tid].ID != "" {
				parent = tid // methods hang off their class
			}
			b.edge(parent, id, EdgeContains)
			b.nest(current, id)
			// Parameters (with type hints), return type, decorators and body.
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && !sameNode(c, nameNode) {
					walkPython(b, c, module, id)
				}
			}
			return
		}

	case "class_definition":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			id := typeID(b.path, name)
			b.putSpan(n, graph.Node{ID: id, Kind: KindType, Name: name, Path: b.path})
			b.edge(module, id, EdgeContains)
			for _, t := range heritageNames(b, field(n, "superclasses")) {
				b.addListProp(id, PropSupertypes, t)
			}
			current = id
		}
		// The class body (attributes, nested code) belongs to the class.
		walkPython(b, field(n, "body"), module, current)
		return

	case "call":
		// Calls outside any function (module level, lambdas at module level)
		// belong to the module.
		if name := calleeName(b, field(n, "function")); name != "" {
			sid := symbolID(name)
			b.put(graph.Node{ID: sid, Kind: KindSymbol, Name: name})
			b.edge(ownerOr(current, module), sid, EdgeCalls)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkPython(b, n.NamedChild(i), module, current)
		}
		return
	}

	for i := uint(0); i < n.NamedChildCount(); i++ {
		walkPython(b, n.NamedChild(i), module, current)
	}
}

// pythonDefinitionID is the node ID walkPython gives a function or class
// definition, or "" for anything else.
func pythonDefinitionID(b *builder, def *tree_sitter.Node) graph.NodeID {
	if def == nil {
		return ""
	}
	nameNode := field(def, "name")
	if nameNode == nil {
		return ""
	}
	name := b.text(nameNode)
	switch def.Kind() {
	case "class_definition":
		return typeID(b.path, name)
	case "function_definition":
		if recv := containingPythonClass(b, def); recv != "" {
			return methodID(b.path, recv, name)
		}
		return funcID(b.path, name)
	}
	return ""
}

func containingPythonClass(b *builder, n *tree_sitter.Node) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == "function_definition" {
			// Nested local function, not a class method.
			return ""
		}
		if p.Kind() == "class_definition" {
			if nameNode := field(p, "name"); nameNode != nil {
				return b.text(nameNode)
			}
			return ""
		}
	}
	return ""
}

func extractPythonImport(b *builder, n *tree_sitter.Node, parent graph.NodeID) {
	var specs []string
	if n.Kind() == "import_from_statement" {
		if mod := field(n, "module_name"); mod != nil {
			specs = append(specs, b.text(mod))
		}
	}
	walkNamed(n, func(c *tree_sitter.Node) {
		switch c.Kind() {
		case "dotted_name", "relative_import":
			if n.Kind() == "import_statement" {
				specs = append(specs, b.text(c))
			}
		}
	})
	seen := map[string]struct{}{}
	for _, spec := range specs {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			continue
		}
		if _, ok := seen[spec]; ok {
			continue
		}
		seen[spec] = struct{}{}
		iid := importID(b.path, spec)
		b.put(graph.Node{ID: iid, Kind: KindImport, Name: spec, Path: b.path})
		b.edge(parent, iid, EdgeImports)
	}
}

// isPythonModuleStatement reports an assignment written directly at module
// level, not in a class body or a block.
func isPythonModuleStatement(n *tree_sitter.Node) bool {
	stmt := n.Parent()
	return stmt != nil && stmt.Kind() == "expression_statement" && stmt.Parent() != nil && stmt.Parent().Kind() == "module"
}
