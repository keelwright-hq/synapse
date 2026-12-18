package parse

import (
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

func extractCSharp(path string, src []byte, root *tree_sitter.Node) Result {
	b := newBuilder(path, src)
	fid := fileID(path)
	b.put(graph.Node{ID: fid, Kind: KindFile, Name: path, Path: path})

	modName := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	mid := moduleID(path)
	b.put(graph.Node{ID: mid, Kind: KindModule, Name: modName, Path: path})
	b.edge(fid, mid, EdgeContains)

	b.csMembers = csharpMemberNames(b, root)
	walkCSharp(b, root, mid, "")
	extractHTTPCSharp(b, root, mid)
	return b.result("csharp")
}

func walkCSharp(b *builder, n *tree_sitter.Node, module, current graph.NodeID) {
	if n == nil {
		return
	}

	switch n.Kind() {
	case "using_directive":
		extractCSharpUsing(b, n, module)
		return

	case "namespace_declaration", "file_scoped_namespace_declaration":
		if nameNode := field(n, "name"); nameNode != nil {
			spec := b.text(nameNode)
			id := packageID(b.path, spec)
			b.put(graph.Node{ID: id, Kind: KindPackage, Name: spec, Path: b.path})
			b.edge(module, id, EdgeContains)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkCSharp(b, n.NamedChild(i), module, current)
		}
		return

	case "class_declaration", "interface_declaration", "struct_declaration", "enum_declaration", "record_declaration":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			id := typeID(b.path, name)
			b.putSpan(n, graph.Node{ID: id, Kind: KindType, Name: name, Path: b.path})
			b.edge(module, id, EdgeContains)
			current = id
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c == nil || sameNode(c, nameNode) {
				continue
			}
			if c.Kind() == "base_list" {
				// `class OrderService : BaseService, IOrderService`: C# does not
				// mark which entry is the base class, so every entry is a supertype.
				for j := uint(0); j < c.NamedChildCount(); j++ {
					entry := c.NamedChild(j)
					if entry == nil {
						continue
					}
					if entry.Kind() == "primary_constructor_base_type" {
						// `record Admin(string Name) : User(Name)`
						entry = field(entry, "type")
					}
					if entry == nil || entry.Kind() == "argument_list" {
						continue
					}
					for _, t := range csharpTypeNames(b, entry) {
						b.addListProp(ownerOr(current, module), PropSupertypes, t)
					}
					// Type arguments (`IRepository<Order>`) are uses, not supertypes.
					recordCSharpTypeArgs(b, entry, ownerOr(current, module))
				}
				continue
			}
			// Field, property and member types in the body belong to the type.
			walkCSharp(b, c, module, current)
		}
		return

	case "method_declaration", "constructor_declaration":
		nameNode := field(n, "name")
		name := ""
		if nameNode != nil {
			name = b.text(nameNode)
		}
		if name == "" && n.Kind() == "constructor_declaration" {
			name = containingCSharpType(b, n)
		}
		if name != "" {
			recv := containingCSharpType(b, n)
			sig := csharpParamSig(b, n)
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
			// Return type, parameters, constructor initializer and body all
			// belong to the method.
			typed := recordCSharpTypeFields(b, n, id)
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && !sameNode(c, nameNode) && !typed[c.Id()] {
					walkCSharp(b, c, module, id)
				}
			}
			// A parameter, local or lambda parameter shadows a constant of the
			// same name anywhere in the member, so it is not a constant use.
			b.dropListValues(id, PropConstRefs, csharpDeclaredNames(b, n))
			return
		}

	case "field_declaration":
		// `const string X = "..."` and `static readonly string X = "..."`.
		csharpFieldConstants(b, n, current)

	case "identifier":
		if csharpConstRefIdentifier(n) {
			recordMemberConstRef(b, ownerOr(current, module), b.text(n))
		}
		return

	case "variable_declaration":
		// Fields (owner: the type) and locals (owner: the method) give their
		// names a type, so `_orders.PlaceOrder()` resolves through it.
		for i := uint(0); i < n.NamedChildCount(); i++ {
			d := n.NamedChild(i)
			if d == nil || d.Kind() != "variable_declarator" {
				continue
			}
			recordCSharpVarType(b, ownerOr(current, module), field(d, "name"), field(n, "type"), csharpDeclaratorValue(d))
		}

	case "parameter", "property_declaration":
		// A lambda's parameters are scoped to the lambda; recorded on the
		// enclosing method they could shadow a same-named local.
		if n.Kind() != "parameter" || !inCSharpLambda(n) {
			recordCSharpVarType(b, ownerOr(current, module), field(n, "name"), field(n, "type"), nil)
		}

	case "generic_name":
		// `AddScoped<IOrderService, OrderService>()`, `Mock<IOrderService>`:
		// the type arguments are uses. The generic's own name is recorded only
		// when it sits in a type position (handled by the caller).
		recordCSharpTypeArgs(b, n, ownerOr(current, module))
		return

	case "member_access_expression":
		// `Order.Create()`, `Status.Paid`: a type used through a static member.
		// C# properties are PascalCase too, so this is a guess: a receiver
		// named like a property or field declared in this file is skipped,
		// and the index keeps only names that resolve to one repo type.
		if e := field(n, "expression"); e != nil && e.Kind() == "identifier" {
			if t := b.text(e); looksLikeTypeName(t) && !b.csMembers[t] {
				b.addListProp(ownerOr(current, module), PropTypeRefs, t)
			}
		}
		// `Topics.OrderCreated` may be a constant of type Topics.
		csharpQualifiedConstRef(b, n, ownerOr(current, module))

	case "invocation_expression":
		if current != "" {
			fn := field(n, "function")
			name := calleeName(b, fn)
			if name == "" && fn != nil {
				if fn.Kind() == "member_access_expression" {
					if nameNode := field(fn, "name"); nameNode != nil {
						name = b.text(nameNode)
					}
				} else {
					name = b.text(fn)
				}
			}
			if name != "" {
				sid := symbolID(name)
				b.put(graph.Node{ID: sid, Kind: KindSymbol, Name: name})
				b.edge(current, sid, EdgeCalls)
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkCSharp(b, n.NamedChild(i), module, current)
		}
		return
	}

	// Parameters, fields, properties, locals, `new T()`, `typeof(T)`, casts,
	// `catch (T e)`, `x is T`, `x as T`: the node in the type position is a
	// type use by the enclosing member (or type, or module).
	typed := recordCSharpTypeFields(b, n, ownerOr(current, module))
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c != nil && typed[c.Id()] {
			continue
		}
		walkCSharp(b, c, module, current)
	}
}

// recordCSharpTypeFields records the types in n's type positions (`type`,
// `returns`, the right side of `as`/`is`) as uses by owner and returns those
// child nodes so the caller does not walk them again.
func recordCSharpTypeFields(b *builder, n *tree_sitter.Node, owner graph.NodeID) map[uintptr]bool {
	typed := map[uintptr]bool{}
	for _, f := range []string{"type", "returns", "right"} {
		if f == "right" && n.Kind() != "as_expression" && n.Kind() != "is_expression" {
			continue
		}
		t := field(n, f)
		if t == nil {
			continue
		}
		for _, name := range csharpTypeNames(b, t) {
			b.addListProp(owner, PropTypeRefs, name)
		}
		recordCSharpTypeArgs(b, t, owner)
		typed[t.Id()] = true
	}
	return typed
}

// csharpTypeNames returns the user type names a C# type node names directly:
// `Order`, `Shop.Orders.Order` (last part), `Order?`, `Order[]`,
// `(Order, Customer)`, and the outer name of `List<Order>` (List). Built-in
// types (`int`, `string`, `var`) and single-letter generics are skipped.
// Type arguments are left to recordCSharpTypeArgs.
func csharpTypeNames(b *builder, t *tree_sitter.Node) []string {
	if t == nil {
		return nil
	}
	switch t.Kind() {
	case "identifier":
		if name := b.text(t); looksLikeTypeName(name) {
			return []string{name}
		}
	case "generic_name":
		for i := uint(0); i < t.NamedChildCount(); i++ {
			if c := t.NamedChild(i); c != nil && c.Kind() == "identifier" {
				return csharpTypeNames(b, c)
			}
		}
	case "qualified_name", "alias_qualified_name":
		return csharpTypeNames(b, field(t, "name"))
	case "nullable_type", "array_type", "pointer_type", "ref_type", "scoped_type":
		return csharpTypeNames(b, field(t, "type"))
	case "tuple_element":
		return csharpTypeNames(b, field(t, "type"))
	case "tuple_type":
		var out []string
		for i := uint(0); i < t.NamedChildCount(); i++ {
			out = append(out, csharpTypeNames(b, t.NamedChild(i))...)
		}
		return out
	}
	return nil
}

// recordCSharpTypeArgs records every type argument under n
// (`Dictionary<string, List<Order>>` -> List, Order) as a use by owner.
func recordCSharpTypeArgs(b *builder, n *tree_sitter.Node, owner graph.NodeID) {
	if n == nil {
		return
	}
	if n.Kind() == "type_argument_list" {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			for _, name := range csharpTypeNames(b, n.NamedChild(i)) {
				b.addListProp(owner, PropTypeRefs, name)
			}
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		recordCSharpTypeArgs(b, n.NamedChild(i), owner)
	}
}

// csharpMemberNames returns the names of every property and field declared
// in the file (`public IConfiguration Configuration { get; }`, `ILogger Logger;`).
func csharpMemberNames(b *builder, root *tree_sitter.Node) map[string]bool {
	out := map[string]bool{}
	var walk func(*tree_sitter.Node)
	walk = func(n *tree_sitter.Node) {
		if n == nil {
			return
		}
		switch n.Kind() {
		case "property_declaration":
			if name := field(n, "name"); name != nil {
				out[b.text(name)] = true
			}
		case "field_declaration", "event_field_declaration":
			for i := uint(0); i < n.NamedChildCount(); i++ {
				vd := n.NamedChild(i)
				if vd == nil || vd.Kind() != "variable_declaration" {
					continue
				}
				for j := uint(0); j < vd.NamedChildCount(); j++ {
					if d := vd.NamedChild(j); d != nil && d.Kind() == "variable_declarator" {
						if name := field(d, "name"); name != nil {
							out[b.text(name)] = true
						}
					}
				}
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(root)
	return out
}

func containingCSharpType(b *builder, n *tree_sitter.Node) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == "method_declaration" || p.Kind() == "constructor_declaration" {
			return ""
		}
		switch p.Kind() {
		case "class_declaration", "interface_declaration", "struct_declaration", "enum_declaration", "record_declaration":
			if nameNode := field(p, "name"); nameNode != nil {
				return b.text(nameNode)
			}
			return ""
		}
	}
	return ""
}

func extractCSharpUsing(b *builder, n *tree_sitter.Node, parent graph.NodeID) {
	var spec string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c == nil {
			continue
		}
		switch c.Kind() {
		case "identifier", "qualified_name", "name", "alias_qualified_name":
			spec = b.text(c)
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

func csharpParamSig(b *builder, decl *tree_sitter.Node) string {
	params := field(decl, "parameters")
	if params == nil {
		return ""
	}
	var parts []string
	for i := uint(0); i < params.NamedChildCount(); i++ {
		c := params.NamedChild(i)
		if c == nil || c.Kind() != "parameter" {
			continue
		}
		if typ := field(c, "type"); typ != nil {
			parts = append(parts, compactType(b.text(typ)))
		}
	}
	return strings.Join(parts, ",")
}

// recordCSharpVarType notes on owner that the variable, field, property or
// parameter nameNode has the type typ. For `var` it takes the type from the
// value when that names it: `new T(...)` or `(T)x`. Built-in types and
// unknown `var` values record nothing.
func recordCSharpVarType(b *builder, owner graph.NodeID, nameNode, typ, value *tree_sitter.Node) {
	if nameNode == nil || typ == nil || owner == "" {
		return
	}
	name := b.text(nameNode)
	if name == "" || name == "_" {
		return
	}
	if typ.Kind() == "implicit_type" {
		typ = nil
		if value != nil {
			switch value.Kind() {
			case "object_creation_expression", "cast_expression":
				typ = field(value, "type")
			}
		}
	}
	names := csharpTypeNames(b, typ)
	if len(names) != 1 {
		return
	}
	b.addListProp(owner, PropVarTypes, name+":"+names[0])
}

// csharpDeclaratorValue returns the initializer of `x = value`, or nil.
func csharpDeclaratorValue(d *tree_sitter.Node) *tree_sitter.Node {
	name := field(d, "name")
	for i := uint(0); i < d.NamedChildCount(); i++ {
		c := d.NamedChild(i)
		if c == nil || sameNode(c, name) {
			continue
		}
		if c.Kind() == "equals_value_clause" && c.NamedChildCount() > 0 {
			return c.NamedChild(0)
		}
		return c
	}
	return nil
}

// inCSharpLambda reports a node inside a lambda or anonymous method, below
// the nearest member declaration.
func inCSharpLambda(n *tree_sitter.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "lambda_expression", "anonymous_method_expression":
			return true
		case "method_declaration", "constructor_declaration", "local_function_statement",
			"class_declaration", "struct_declaration", "record_declaration", "interface_declaration":
			return false
		}
	}
	return false
}
