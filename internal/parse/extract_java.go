package parse

import (
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

func extractJava(path string, src []byte, root *tree_sitter.Node) Result {
	b := newBuilder(path, src)
	fid := fileID(path)
	b.put(graph.Node{ID: fid, Kind: KindFile, Name: path, Path: path})

	modName := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	mid := moduleID(path)
	b.put(graph.Node{ID: mid, Kind: KindModule, Name: modName, Path: path})
	b.edge(fid, mid, EdgeContains)

	b.javaVars = collectJavaVars(b, root)
	walkJava(b, root, mid, "")
	return b.result("java")
}

func walkJava(b *builder, n *tree_sitter.Node, module, current graph.NodeID) {
	if n == nil {
		return
	}

	switch n.Kind() {
	case "package_declaration":
		extractJavaPackageImport(b, n, module, true)
		return

	case "import_declaration":
		extractJavaPackageImport(b, n, module, false)
		return

	case "class_declaration", "interface_declaration", "enum_declaration", "record_declaration", "annotation_type_declaration":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			id := typeID(b.path, name)
			b.putSpan(n, graph.Node{ID: id, Kind: KindType, Name: name, Path: b.path})
			b.edge(module, id, EdgeContains)
			if outer := containingJavaType(b, n); outer != "" {
				b.setProp(id, PropOuterType, outer)
			}
			javaSupertypes(b, n, id)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil && !(nameNode != nil && isJavaSupertypeClause(c)) {
				walkJava(b, c, module, current)
			}
		}
		return

	case "method_declaration", "constructor_declaration":
		nameNode := field(n, "name")
		name := ""
		if nameNode != nil {
			name = b.text(nameNode)
		}
		if name == "" && n.Kind() == "constructor_declaration" {
			name = containingJavaType(b, n)
		}
		if name != "" {
			recv := containingJavaType(b, n)
			sig := javaParamSig(b, n)
			var id graph.NodeID
			kind := KindFunction
			if recv != "" {
				id = methodIDWithParams(b.path, recv, name, sig)
				kind = KindMethod
			} else {
				id = funcIDWithParams(b.path, name, sig)
			}
			b.putSpan(n, graph.Node{ID: id, Kind: kind, Name: name, Path: b.path})
			b.edge(module, id, EdgeContains)
			javaMethodModifiers(b, n, id)
			// Annotations, parameters and body belong to the method.
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && !sameNode(c, nameNode) {
					walkJava(b, c, module, id)
				}
			}
			// A parameter or local shadows a constant of the same name.
			b.dropListValues(id, PropConstRefs, javaDeclaredNames(b, n))
			return
		}

	case "field_declaration", "constant_declaration":
		// `static final String X = "..."`, or any interface field.
		if container := containingJavaType(b, n); container != "" {
			javaFieldConstants(b, n, typeID(b.path, container))
			javaFieldTypes(b, n, typeID(b.path, container))
		}

	case "field_access":
		// `Topics.ORDER_CREATED` may be a constant of type Topics, and
		// `Status.PAID` uses type Status.
		javaQualifiedConstRef(b, n, ownerOr(current, module))
		javaStaticReceiverRef(b, n, module, current)

	case "type_identifier":
		// A type_parameter's own name is a declaration, not a use.
		if p := n.Parent(); p == nil || p.Kind() != "type_parameter" {
			recordJVMTypeRef(b, n, jvmTypeOwner(b, n, module, current, containingJavaType), b.text(n))
		}
		return

	case "scoped_type_identifier":
		// `shop.util.Clock`, `Outer.Inner`: kept qualified for the index.
		recordJVMTypeRef(b, n, jvmTypeOwner(b, n, module, current, containingJavaType), compactType(b.text(n)))
		return

	case "identifier":
		if javaConstRefIdentifier(b, n) {
			recordMemberConstRef(b, ownerOr(current, module), b.text(n))
		}
		return

	case "method_invocation":
		if current != "" {
			name := javaCalleeName(b, n)
			if name != "" {
				sid := symbolID(name)
				b.put(graph.Node{ID: sid, Kind: KindSymbol, Name: name})
				b.edge(current, sid, EdgeCalls)
				recordJavaTypedCall(b, n, current, name)
			}
		}
		// `Store.helper()`: a static call uses type Store.
		javaStaticReceiverRef(b, n, module, current)
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkJava(b, n.NamedChild(i), module, current)
		}
		return

	case "object_creation_expression":
		if current != "" {
			if typ := field(n, "type"); typ != nil {
				name := b.text(typ)
				if name != "" {
					sid := symbolID(name)
					b.put(graph.Node{ID: sid, Kind: KindSymbol, Name: name})
					b.edge(current, sid, EdgeCalls)
				}
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkJava(b, n.NamedChild(i), module, current)
		}
		return
	}

	for i := uint(0); i < n.NamedChildCount(); i++ {
		walkJava(b, n.NamedChild(i), module, current)
	}
}

func javaCalleeName(b *builder, invocation *tree_sitter.Node) string {
	if nameNode := field(invocation, "name"); nameNode != nil {
		member := b.text(nameNode)
		if member == "" {
			return ""
		}
		if obj := field(invocation, "object"); obj != nil {
			qual := qualifierName(b, obj)
			if qual == "" {
				qual = "_"
			}
			return qual + "." + member
		}
		return member
	}
	return ""
}

func containingJavaType(b *builder, n *tree_sitter.Node) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "class_declaration", "interface_declaration", "enum_declaration", "record_declaration", "annotation_type_declaration":
			if nameNode := field(p, "name"); nameNode != nil {
				return b.text(nameNode)
			}
			return ""
		}
	}
	return ""
}

func extractJavaPackageImport(b *builder, n *tree_sitter.Node, parent graph.NodeID, isPackage bool) {
	var spec string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c == nil {
			continue
		}
		switch c.Kind() {
		case "scoped_identifier", "identifier":
			spec = b.text(c)
		}
	}
	if spec == "" {
		raw := strings.TrimSpace(b.text(n))
		raw = strings.TrimSuffix(raw, ";")
		if isPackage {
			spec = strings.TrimSpace(strings.TrimPrefix(raw, "package"))
		} else {
			raw = strings.TrimSpace(strings.TrimPrefix(raw, "import"))
			raw = strings.TrimSpace(strings.TrimPrefix(raw, "static"))
			spec = strings.TrimSuffix(strings.TrimSpace(raw), ".*")
		}
	}
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return
	}
	if isPackage {
		id := packageID(b.path, spec)
		b.put(graph.Node{ID: id, Kind: KindPackage, Name: spec, Path: b.path})
		b.edge(parent, id, EdgeContains)
		return
	}
	iid := importID(b.path, spec)
	b.put(graph.Node{ID: iid, Kind: KindImport, Name: spec, Path: b.path})
	b.edge(parent, iid, EdgeImports)
}

// javaStaticReceiverRef records the receiver of a method_invocation
// (`Store.helper()`) or a field_access (`Status.PAID`) as a type use when
// it is a bare PascalCase name (fields and locals are camelCase in Java;
// constants are upper case and skipped).
func javaStaticReceiverRef(b *builder, n *tree_sitter.Node, module, current graph.NodeID) {
	obj := field(n, "object")
	if obj == nil || obj.Kind() != "identifier" {
		return
	}
	if name := b.text(obj); looksLikeTypeName(name) {
		recordJVMTypeRef(b, n, jvmTypeOwner(b, n, module, current, containingJavaType), name)
	}
}
