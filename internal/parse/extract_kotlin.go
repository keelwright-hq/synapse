package parse

import (
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

func extractKotlin(path string, src []byte, root *tree_sitter.Node) Result {
	b := newBuilder(path, src)
	fid := fileID(path)
	b.put(graph.Node{ID: fid, Kind: KindFile, Name: path, Path: path})

	modName := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	mid := moduleID(path)
	b.put(graph.Node{ID: mid, Kind: KindModule, Name: modName, Path: path})
	b.edge(fid, mid, EdgeContains)

	walkKotlin(b, root, mid, "")
	return b.result("kotlin")
}

func walkKotlin(b *builder, n *tree_sitter.Node, module, current graph.NodeID) {
	if n == nil {
		return
	}

	switch n.Kind() {
	case "package_header":
		extractKotlinPackage(b, n, module)
		return

	case "import_header":
		extractKotlinImport(b, n, module)
		return

	case "class_declaration", "object_declaration", "companion_object":
		name := kotlinDeclName(b, n)
		if name == "" && n.Kind() == "companion_object" {
			name = "Companion"
		}
		if name != "" {
			id := typeID(b.path, name)
			b.putSpan(n, graph.Node{ID: id, Kind: KindType, Name: name, Path: b.path})
			b.edge(module, id, EdgeContains)
			if outer := containingKotlinType(b, n); outer != "" && outer != "type" {
				b.setProp(id, PropOuterType, outer)
			}
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && c.Kind() == "delegation_specifier" {
					kotlinSupertype(b, c, id)
				}
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkKotlin(b, n.NamedChild(i), module, current)
		}
		return

	case "user_type":
		// A type in any type position. A supertype's own name is recorded as
		// a supertype by the class; an annotation is not a type use here.
		if !kotlinSupertypeHead(n) && !underKotlinAnnotation(n) {
			recordJVMTypeRef(b, n, jvmTypeOwner(b, n, module, current, containingKotlinType), kotlinUserTypeName(b, n))
		}

	case "function_declaration", "secondary_constructor":
		name := kotlinDeclName(b, n)
		if name == "" && n.Kind() == "secondary_constructor" {
			name = "constructor"
		}
		if name != "" {
			recv := containingKotlinType(b, n)
			sig := kotlinParamSig(b, n)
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
			// Annotations, parameter defaults and body belong to the function.
			for i := uint(0); i < n.NamedChildCount(); i++ {
				walkKotlin(b, n.NamedChild(i), module, id)
			}
			// A parameter or local shadows a constant of the same name.
			b.dropListValues(id, PropConstRefs, kotlinDeclaredNames(b, n))
			return
		}

	case "property_declaration":
		// `const val X = "..."`, or `val X = "..."` at file level or in an object.
		kotlinPropertyConstant(b, n, module)

	case "navigation_expression":
		// `Topics.ORDER_CREATED` may be a constant of object Topics, and
		// `Status.PAID` or `Store.create()` uses type Status or Store.
		kotlinQualifiedConstRef(b, n, ownerOr(current, module))
		if first := n.NamedChild(0); first != nil && first.Kind() == "simple_identifier" {
			if name := b.text(first); looksLikeTypeName(name) {
				recordJVMTypeRef(b, n, jvmTypeOwner(b, n, module, current, containingKotlinType), name)
			}
		}

	case "simple_identifier":
		if kotlinConstRefIdentifier(n) {
			recordMemberConstRef(b, ownerOr(current, module), b.text(n))
		}
		return

	case "call_expression":
		// `Item()` constructs type Item (Kotlin has no `new`).
		if first := n.NamedChild(0); first != nil && first.Kind() == "simple_identifier" {
			if name := b.text(first); looksLikeTypeName(name) {
				recordJVMTypeRef(b, n, jvmTypeOwner(b, n, module, current, containingKotlinType), name)
			}
		}
		if current != "" {
			fn := field(n, "function")
			if fn == nil && n.NamedChildCount() > 0 {
				fn = n.NamedChild(0)
			}
			name := calleeName(b, fn)
			if name == "" {
				name = kotlinCalleeName(b, fn)
			}
			if name != "" {
				sid := symbolID(name)
				b.put(graph.Node{ID: sid, Kind: KindSymbol, Name: name})
				b.edge(current, sid, EdgeCalls)
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkKotlin(b, n.NamedChild(i), module, current)
		}
		return
	}

	for i := uint(0); i < n.NamedChildCount(); i++ {
		walkKotlin(b, n.NamedChild(i), module, current)
	}
}

func kotlinDeclName(b *builder, n *tree_sitter.Node) string {
	if nameNode := field(n, "name"); nameNode != nil {
		return b.text(nameNode)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c == nil {
			continue
		}
		switch c.Kind() {
		case "simple_identifier", "type_identifier", "identifier":
			return b.text(c)
		}
	}
	return ""
}

func containingKotlinType(b *builder, n *tree_sitter.Node) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == "function_declaration" || p.Kind() == "secondary_constructor" {
			// Nested local function, not a type method.
			return ""
		}
		switch p.Kind() {
		case "class_declaration", "object_declaration", "companion_object":
			name := kotlinDeclName(b, p)
			if name == "" && p.Kind() == "companion_object" {
				name = "Companion"
			}
			if name != "" {
				return name
			}
			return "type"
		}
	}
	return ""
}

func kotlinCalleeName(b *builder, fn *tree_sitter.Node) string {
	if fn == nil {
		return ""
	}
	switch fn.Kind() {
	case "simple_identifier", "type_identifier", "identifier":
		return b.text(fn)
	case "navigation_expression":
		// Greeter().greet → last navigation_suffix identifier
		var name string
		walkNamed(fn, func(c *tree_sitter.Node) {
			if c.Kind() == "navigation_suffix" {
				for i := uint(0); i < c.NamedChildCount(); i++ {
					ch := c.NamedChild(i)
					if ch != nil && (ch.Kind() == "simple_identifier" || ch.Kind() == "identifier") {
						name = b.text(ch)
					}
				}
			}
		})
		return name
	default:
		return ""
	}
}

func extractKotlinPackage(b *builder, n *tree_sitter.Node, parent graph.NodeID) {
	var spec string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c != nil && c.Kind() == "identifier" {
			spec = b.text(c)
			break
		}
	}
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return
	}
	id := packageID(b.path, spec)
	b.put(graph.Node{ID: id, Kind: KindPackage, Name: spec, Path: b.path})
	b.edge(parent, id, EdgeContains)
}

func extractKotlinImport(b *builder, n *tree_sitter.Node, parent graph.NodeID) {
	var spec string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c != nil && c.Kind() == "identifier" {
			spec = b.text(c)
			break
		}
	}
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return
	}
	iid := importID(b.path, spec)
	b.put(graph.Node{ID: iid, Kind: KindImport, Name: spec, Path: b.path})
	b.edge(parent, iid, EdgeImports)
}

// kotlinSupertypeHead reports whether user_type t is the type named by a
// delegation specifier (`: Base()`, `: Handler`, `: Repo by impl`).
func kotlinSupertypeHead(t *tree_sitter.Node) bool {
	p := t.Parent()
	if p != nil && (p.Kind() == "constructor_invocation" || p.Kind() == "explicit_delegation") {
		p = p.Parent()
	}
	return p != nil && p.Kind() == "delegation_specifier"
}

// underKotlinAnnotation reports whether n sits inside an annotation.
func underKotlinAnnotation(n *tree_sitter.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "annotation", "file_annotation":
			return true
		case "function_declaration", "class_declaration", "object_declaration", "property_declaration", "class_body", "statements":
			return false
		}
	}
	return false
}
