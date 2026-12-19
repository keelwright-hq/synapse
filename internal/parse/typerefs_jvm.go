package parse

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// Java and Kotlin type references.
//
// Every type a declaration names (field, property and parameter types,
// return types, locals, `new T()` and Kotlin `T()`, casts, `instanceof` /
// `is`, `throws`, generic arguments) is recorded on the enclosing method or
// function, else on the enclosing type (fields, Kotlin primary constructor
// parameters), else on the module. A qualified name keeps its qualifier
// (`shop.util.Clock`, `Outer.Inner`) so the index can match it against a
// package or an outer type. `extends` / `implements` and Kotlin delegation
// specifiers are recorded as supertypes of the type instead.
//
// Names declared as type parameters (`<T>`, `<U : Base>`) by an enclosing
// declaration are not uses, nor are one-letter names and Java's `var`.

// jvmTypeOwner is the node a type use at n belongs to.
func jvmTypeOwner(b *builder, n *tree_sitter.Node, module, current graph.NodeID, container func(*builder, *tree_sitter.Node) string) graph.NodeID {
	if current != "" {
		return current
	}
	if name := container(b, n); name != "" {
		return typeID(b.path, name)
	}
	return module
}

// recordJVMTypeRef records name as a type use of owner unless n's
// enclosing declarations declare it as a type parameter.
func recordJVMTypeRef(b *builder, n *tree_sitter.Node, owner graph.NodeID, name string) {
	recordJVMType(b, n, owner, PropTypeRefs, name)
}

func recordJVMType(b *builder, n *tree_sitter.Node, owner graph.NodeID, prop, name string) {
	name = strings.TrimSpace(name)
	last := name
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		last = name[i+1:]
	}
	if len(last) < 2 || last[0] < 'A' || last[0] > 'Z' || name == "var" {
		return
	}
	first := name
	if i := strings.IndexByte(name, '.'); i >= 0 {
		first = name[:i]
	}
	if jvmTypeParamInScope(b, n, first) {
		return
	}
	b.addListProp(owner, prop, name)
}

// jvmTypeParamInScope reports whether a declaration enclosing n declares
// name as a type parameter (Java and Kotlin `type_parameters`).
func jvmTypeParamInScope(b *builder, n *tree_sitter.Node, name string) bool {
	for p := n; p != nil; p = p.Parent() {
		tps := field(p, "type_parameters")
		if tps == nil {
			continue
		}
		for i := uint(0); i < tps.NamedChildCount(); i++ {
			tp := tps.NamedChild(i)
			if tp == nil || tp.Kind() != "type_parameter" {
				continue
			}
			for j := uint(0); j < tp.NamedChildCount(); j++ {
				c := tp.NamedChild(j)
				if c != nil && (c.Kind() == "type_identifier" || c.Kind() == "identifier") {
					if b.text(c) == name {
						return true
					}
					break
				}
			}
		}
	}
	return false
}

// javaTypeNames returns the names a Java type node uses, outer type first:
// `Order`, `shop.util.Clock`, `Map<String, List<Order>>` gives Map,
// String, List, Order. Type parameter declarations are not walked.
func javaTypeNames(b *builder, t *tree_sitter.Node, out []string) []string {
	if t == nil {
		return out
	}
	switch t.Kind() {
	case "type_identifier":
		return append(out, b.text(t))
	case "scoped_type_identifier":
		return append(out, compactType(b.text(t)))
	case "type_parameter", "type_parameters":
		return out
	}
	for i := uint(0); i < t.NamedChildCount(); i++ {
		out = javaTypeNames(b, t.NamedChild(i), out)
	}
	return out
}

// javaSupertypes records `extends` / `implements` entries of a Java type
// declaration as supertypes of typ, and their type arguments as uses.
func javaSupertypes(b *builder, n *tree_sitter.Node, typ graph.NodeID) {
	var entries []*tree_sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c == nil {
			continue
		}
		switch c.Kind() {
		case "superclass", "super_interfaces", "extends_interfaces":
			walkNamed(c, func(x *tree_sitter.Node) {
				switch x.Kind() {
				case "type_identifier", "scoped_type_identifier", "generic_type":
					if p := x.Parent(); p != nil && (p.Kind() == "superclass" || p.Kind() == "type_list") {
						entries = append(entries, x)
					}
				}
			})
		}
	}
	for _, e := range entries {
		head := e
		if e.Kind() == "generic_type" && e.NamedChildCount() > 0 {
			head = e.NamedChild(0)
			for i := uint(1); i < e.NamedChildCount(); i++ {
				for _, name := range javaTypeNames(b, e.NamedChild(i), nil) {
					recordJVMTypeRef(b, e, typ, name)
				}
			}
		}
		for _, name := range javaTypeNames(b, head, nil) {
			recordJVMType(b, e, typ, PropSupertypes, name)
		}
	}
}

// isJavaSupertypeClause reports a type declaration's extends/implements child.
func isJavaSupertypeClause(n *tree_sitter.Node) bool {
	switch n.Kind() {
	case "superclass", "super_interfaces", "extends_interfaces":
		return true
	}
	return false
}

// kotlinUserTypeName returns the dotted name of a Kotlin user_type
// (`shop.util.Clock`, `Outer.Inner`), without type arguments.
func kotlinUserTypeName(b *builder, t *tree_sitter.Node) string {
	var parts []string
	for i := uint(0); i < t.NamedChildCount(); i++ {
		if c := t.NamedChild(i); c != nil && c.Kind() == "type_identifier" {
			parts = append(parts, b.text(c))
		}
	}
	return strings.Join(parts, ".")
}

// kotlinSupertype records a Kotlin delegation specifier (`: Base()`,
// `Handler`, `Repo by impl`) as a supertype of typ. Its type arguments and
// constructor arguments are walked as ordinary uses by the caller.
func kotlinSupertype(b *builder, spec *tree_sitter.Node, typ graph.NodeID) {
	var head *tree_sitter.Node
	for c := spec; c != nil && head == nil; {
		var next *tree_sitter.Node
		for i := uint(0); i < c.NamedChildCount(); i++ {
			ch := c.NamedChild(i)
			if ch == nil {
				continue
			}
			if ch.Kind() == "user_type" {
				head = ch
				break
			}
			if ch.Kind() == "constructor_invocation" || ch.Kind() == "explicit_delegation" {
				next = ch
			}
		}
		if head == nil {
			c = next
		}
	}
	if head == nil {
		return
	}
	recordJVMType(b, spec, typ, PropSupertypes, kotlinUserTypeName(b, head))
}
