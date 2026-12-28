package parse

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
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
	b.csMethods = csharpMethodNames(b, root)
	b.csAliases = csharpUsingAliases(b, root)
	if len(b.csAliases) > 0 {
		pairs := make([]string, 0, len(b.csAliases))
		for a, t := range b.csAliases {
			pairs = append(pairs, a+"="+t)
		}
		sort.Strings(pairs)
		b.setProp(mid, PropCSharpAliases, strings.Join(pairs, ","))
	}
	walkCSharp(b, root, mid, "")
	extractHTTPCSharp(b, root, mid)
	extractCSharpMessaging(b, root, mid)
	extractCSharpGRPC(b, root, mid)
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
			if n.Kind() == "interface_declaration" {
				b.setProp(id, PropTypeKind, "interface")
			}
			if csharpHasModifier(b, n, "partial") {
				// Parts of one partial type share its methods across files;
				// parts are the same type only in the same namespace.
				b.addListProp(id, PropModifiers, "partial")
				b.setProp(id, PropNamespace, csharpNamespaceOf(b, n))
			}
			if csharpConvertsImplicitly(b, n) {
				b.addListProp(id, PropModifiers, "implicit")
			}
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
			recordCSharpMemberShape(b, n, id)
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
			declared := csharpDeclaredNames(b, n)
			b.dropListValues(id, PropConstRefs, declared)
			b.dropListValues(id, PropNameofRefs, declared)
			// Likewise `Run(load)` with a local named load is not a method.
			// `load.Start` stays: the index looks up the local's type.
			b.dropListValuesFunc(id, PropMethodGroups, func(v string) bool { return declared[v] })
			recordCSharpLambdaVars(b, n, id)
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

	case "argument":
		if name := csharpMethodGroupArg(b, n); name != "" {
			b.addListProp(ownerOr(current, module), PropMethodGroups, name)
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
				b.addListProp(ownerOr(current, module), PropTypeRefs, b.csAlias(t))
			}
		}
		// `Topics.OrderCreated` may be a constant of type Topics.
		csharpQualifiedConstRef(b, n, ownerOr(current, module))

	case "attribute":
		// `[Audited]`, `[Shop.Meta.Tagged("x")]`, `[Validator<Order>]`: the
		// attribute's type is a use by the declaration it decorates (the
		// walk's owner: a type for class and property attributes, a method
		// for method, parameter and return attributes, the module for
		// `[assembly: ...]`). Arguments (`typeof(X)`, `nameof(Y)`) are
		// walked as usual.
		nameNode := field(n, "name")
		owner := ownerOr(current, module)
		for _, name := range csharpTypeNames(b, nameNode) {
			b.addListProp(owner, PropAttrRefs, name)
		}
		recordCSharpTypeArgs(b, nameNode, owner)
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil && !sameNode(c, nameNode) {
				walkCSharp(b, c, module, current)
			}
		}
		return

	case "type_parameter_constraints_clause":
		// `where T : class, IEntity, new()`: the constraint types are uses
		// (recorded by the generic walk below); the constrained parameter
		// (`T`) is neither a type use nor a constant.
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil && c.Kind() != "identifier" {
				walkCSharp(b, c, module, current)
			}
		}
		return

	case "invocation_expression":
		if arg, ok := csharpNameofArg(b, n); ok {
			// `nameof(X)` is a compile-time operator, not a call.
			if name := csharpNameofType(b, arg); name != "" {
				b.addListProp(ownerOr(current, module), PropNameofRefs, name)
			}
			walkCSharp(b, arg, module, current)
			return
		}
		// A call in top-level statements (Program.cs with minimal hosting:
		// builder.Services.AddPeopleClient()) belongs to the module.
		if caller := ownerOr(current, module); caller != "" {
			if name := csharpInvocationName(b, n); name != "" {
				sid := symbolID(name)
				b.put(graph.Node{ID: sid, Kind: KindSymbol, Name: name})
				b.edge(caller, sid, EdgeCalls)
				if recv, typ := csharpNewReceiver(b, field(n, "function")); recv != "" {
					b.addListProp(caller, PropVarTypes, recv+":"+typ)
				}
				if !strings.ContainsAny(name, ",()") {
					key := name
					if k, _ := csharpCallTypeArgs(b, n); k > 0 {
						key += "<" + strconv.Itoa(k) + ">"
					}
					b.addListProp(caller, PropCallArgs, key+"("+strings.Join(csharpArgKinds(b, field(n, "arguments")), ";")+")")
				}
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

// csAlias returns the type a `using Alias = Ns.Type;` alias names, as
// AliasedType records it, or name itself when it is not an alias.
func (b *builder) csAlias(name string) string {
	if t, ok := b.csAliases[name]; ok && t != "" {
		return AliasedType(t)
	}
	return name
}

// csharpUsingAliases reads a file's `using Alias = Ns.Type;` directives, at
// file or namespace scope and with `global`, into alias -> Type (last part
// of the target). An alias of a generic type (`using L = List<int>;`) is
// skipped.
func csharpUsingAliases(b *builder, root *tree_sitter.Node) map[string]string {
	var out map[string]string
	var visit func(n *tree_sitter.Node)
	visit = func(n *tree_sitter.Node) {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if c == nil {
				continue
			}
			switch c.Kind() {
			case "namespace_declaration", "file_scoped_namespace_declaration", "declaration_list":
				visit(c)
			case "using_directive":
				m := csUsingAliasRe.FindStringSubmatch(b.text(c))
				if m == nil {
					continue
				}
				full := strings.TrimPrefix(m[2], "global::")
				if target := lastDotted(full); target != "" && target != m[1] {
					if out == nil {
						out = map[string]string{}
					}
					out[m[1]] = full
				}
			}
		}
	}
	visit(root)
	return out
}

// csharpTypeNames returns the user type names a C# type node names directly
// (an alias gives its target, see AliasedType):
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
			return []string{b.csAlias(name)}
		}
	case "generic_name":
		for i := uint(0); i < t.NamedChildCount(); i++ {
			if c := t.NamedChild(i); c != nil && c.Kind() == "identifier" {
				return csharpTypeNames(b, c)
			}
		}
	case "qualified_name", "alias_qualified_name":
		names := csharpTypeNames(b, field(t, "name"))
		// `V2.IOrders` after `using V2 = Shop.Orders.V2;` is that namespace's
		// IOrders and no other.
		if q := field(t, "qualifier"); q != nil && q.Kind() == "identifier" && len(names) == 1 {
			if ns := b.csAliases[b.text(q)]; ns != "" {
				return []string{AliasedType(ns + "." + TypeLeaf(names[0]))}
			}
		}
		return names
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

// csharpMethodNames returns the names of every method and local function
// declared in the file.
func csharpMethodNames(b *builder, root *tree_sitter.Node) map[string]bool {
	out := map[string]bool{}
	var walk func(*tree_sitter.Node)
	walk = func(n *tree_sitter.Node) {
		if n == nil {
			return
		}
		switch n.Kind() {
		case "method_declaration", "local_function_statement":
			if name := field(n, "name"); name != nil {
				out[b.text(name)] = true
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(root)
	return out
}

// csharpNameofArg returns the argument expression of `nameof(x)`. A file
// that declares its own method named nameof calls that method instead.
func csharpNameofArg(b *builder, inv *tree_sitter.Node) (*tree_sitter.Node, bool) {
	fn := field(inv, "function")
	if fn == nil || fn.Kind() != "identifier" || b.text(fn) != "nameof" || b.csMethods["nameof"] {
		return nil, false
	}
	args := field(inv, "arguments")
	if args == nil || args.NamedChildCount() != 1 {
		return nil, false
	}
	arg := args.NamedChild(0)
	if arg == nil || arg.Kind() != "argument" || arg.NamedChildCount() != 1 {
		return nil, false
	}
	return arg.NamedChild(0), true
}

// csharpNameofType returns the type that `nameof(e)` names, or "":
// `nameof(Order)` and `nameof(List<Order>)` give Order and List,
// `nameof(Order.Total)` and `nameof(Shop.Order.Total)` give Order (the part
// before the member). A name declared in the file as a property, field or
// method is not a type; locals and parameters are dropped by the caller.
// `nameof(Shop.Models.Invoice)` gives Models, which resolves to no type:
// a qualified type name is read as Type.Member.
func csharpNameofType(b *builder, e *tree_sitter.Node) string {
	pick := func(n *tree_sitter.Node) string {
		if n == nil {
			return ""
		}
		if n.Kind() == "generic_name" {
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && c.Kind() == "identifier" {
					n = c
					break
				}
			}
		}
		if n.Kind() != "identifier" {
			return ""
		}
		name := b.text(n)
		if !looksLikeTypeName(name) || b.csMembers[name] || b.csMethods[name] {
			return ""
		}
		return name
	}
	if e == nil {
		return ""
	}
	switch e.Kind() {
	case "identifier", "generic_name":
		return pick(e)
	case "member_access_expression":
		recv := field(e, "expression")
		if recv == nil {
			return ""
		}
		if recv.Kind() != "member_access_expression" {
			return pick(recv)
		}
		// Shop.Order.Total: the type is the last part of the receiver, when
		// every part before it is capitalized too (a namespace).
		// `request.Command.OrderNumber` names a property path, not a type.
		for q := field(recv, "expression"); q != nil; q = field(q, "expression") {
			if q.Kind() == "identifier" {
				if !looksLikeTypeName(b.text(q)) {
					return ""
				}
				break
			}
			if q.Kind() != "member_access_expression" || !looksLikeTypeName(b.text(field(q, "name"))) {
				return ""
			}
		}
		return pick(field(recv, "name"))
	}
	return ""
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

// csUsingInNamespace reports whether a using directive sits inside a
// namespace: in a namespace block, or after `namespace X;`, which the
// grammar may parse as a sibling that precedes it.
func csUsingInNamespace(n *tree_sitter.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if k := p.Kind(); k == "namespace_declaration" || k == "file_scoped_namespace_declaration" {
			return true
		}
	}
	for p := n.PrevNamedSibling(); p != nil; p = p.PrevNamedSibling() {
		if p.Kind() == "file_scoped_namespace_declaration" {
			return true
		}
	}
	return false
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
	m := csUsingAliasRe.FindStringSubmatch(b.text(n))
	renames := m != nil && m[1] != lastDotted(strings.TrimPrefix(m[2], "global::"))
	if have, ok := b.nodes[iid]; ok && renames && have.Props[PropRenamed] == "" {
		return // a plain using of the same namespace says more
	}
	b.put(graph.Node{ID: iid, Kind: KindImport, Name: spec, Path: b.path})
	if strings.HasPrefix(strings.TrimSpace(b.text(n)), "global ") {
		b.setProp(iid, PropGlobal, "1")
	}
	if renames {
		b.setProp(iid, PropRenamed, "1")
	}
	if csUsingInNamespace(n) {
		b.setProp(iid, PropInNamespace, "1")
	}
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
		if c == nil {
			continue
		}
		if c.Kind() != "parameter" {
			if csharpParamsArrayType(c) {
				parts = append(parts, compactType(b.text(c)))
			}
			continue
		}
		if typ := field(c, "type"); typ != nil {
			parts = append(parts, compactType(b.text(typ)))
		}
	}
	return strings.Join(parts, ",")
}

// csharpParamsArrayType reports the type node of a `params T[] xs`
// parameter, which the grammar puts directly in the parameter list rather
// than in a parameter node.
func csharpParamsArrayType(c *tree_sitter.Node) bool {
	switch c.Kind() {
	case "parameter", "identifier", "attribute_list", "comment":
		return false
	}
	return true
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
			case "invocation_expression", "await_expression":
				// `var x = Factory()`: typed at index time from the
				// callee's return type.
				prefix, inv := "", value
				if value.Kind() == "await_expression" {
					prefix = "await:"
					inv = nil
					if value.NamedChildCount() > 0 {
						inv = value.NamedChild(value.NamedChildCount() - 1)
					}
				}
				if inv != nil && inv.Kind() == "invocation_expression" {
					if callee := csharpInvocationName(b, inv); callee != "" && !strings.ContainsAny(callee, ",()=<") {
						if _, t := csharpCallTypeArgs(b, inv); t != "" {
							callee += "<" + t + ">"
						}
						b.addListProp(owner, PropVarCalls, name+"="+prefix+callee)
					}
				}
			}
		}
	}
	names := csharpTypeNames(b, typ)
	if len(names) == 0 {
		// `string id`, `bool all`: overload resolution reads these too.
		if t := csharpBuiltinName(b, typ); t != "" {
			names = []string{t}
		}
	}
	if len(names) != 1 {
		return
	}
	b.addListProp(owner, PropVarTypes, name+":"+names[0])
}

// csharpBuiltinName returns the keyword of a predefined type (`string`,
// `int`, `bool`), with `System.String` style names mapped to it, or "".
func csharpBuiltinName(b *builder, t *tree_sitter.Node) string {
	if t == nil || t.Kind() != "predefined_type" {
		return ""
	}
	switch k := strings.TrimSpace(b.text(t)); k {
	case "int", "long", "short", "byte", "sbyte", "uint", "ulong", "ushort", "nint", "nuint",
		"float", "double", "decimal", "bool", "char", "string":
		return k
	}
	return ""
}

// csharpCallTypeArgs returns how many explicit type arguments a call passes
// (`Get<int>()` 1, `Map<A, B>()` 2) and, when there is exactly one and it
// names one repo-style type, that type's name.
func csharpCallTypeArgs(b *builder, inv *tree_sitter.Node) (int, string) {
	fn := field(inv, "function")
	if fn == nil {
		return 0, ""
	}
	var g *tree_sitter.Node
	switch fn.Kind() {
	case "generic_name":
		g = fn
	case "member_access_expression":
		g = field(fn, "name")
	case "conditional_access_expression":
		for i := fn.NamedChildCount(); i > 0; i-- {
			if c := fn.NamedChild(i - 1); c != nil && c.Kind() == "member_binding_expression" {
				g = field(c, "name")
				break
			}
		}
	}
	if g == nil || g.Kind() != "generic_name" {
		return 0, ""
	}
	for i := uint(0); i < g.NamedChildCount(); i++ {
		c := g.NamedChild(i)
		if c == nil || c.Kind() != "type_argument_list" {
			continue
		}
		n := int(c.NamedChildCount())
		if n == 1 {
			if names := csharpTypeNames(b, c.NamedChild(0)); len(names) == 1 && c.NamedChild(0).Kind() != "generic_name" {
				return 1, names[0]
			}
		}
		return n, ""
	}
	return 0, ""
}

// csharpStripTypeArgs drops type argument lists from a callee name:
// `_http.GetAsync<int>` is `_http.GetAsync`.
func csharpStripTypeArgs(name string) string {
	if !strings.Contains(name, "<") {
		return name
	}
	var sb strings.Builder
	depth := 0
	for _, r := range name {
		switch {
		case r == '<':
			depth++
		case r == '>' && depth > 0:
			depth--
		case depth == 0:
			sb.WriteRune(r)
		}
	}
	return strings.TrimSpace(sb.String())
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

// csharpInvocationName returns the callee name of an invocation, as call
// edges record it: `Save`, `_orders.PlaceOrder`, `this.repo.Get`. Type
// arguments are dropped: `_http.GetAsync<int>(...)` is `_http.GetAsync`.
func csharpInvocationName(b *builder, inv *tree_sitter.Node) string {
	return csharpStripTypeArgs(csharpRawInvocationName(b, inv))
}

func csharpRawInvocationName(b *builder, inv *tree_sitter.Node) string {
	fn := field(inv, "function")
	if name := csharpConditionalCallee(b, fn); name != "" {
		return name
	}
	if recv, _ := csharpNewReceiver(b, fn); recv != "" {
		return recv + "." + b.text(field(fn, "name"))
	}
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
	return name
}

// csharpNewReceiver returns the receiver name and the type of a call made on a
// new object: `new Update(x).Add(1)` is a call to `new Update.Add` on an
// Update. The caller records the pair as a variable type, so the call resolves
// like `update.Add(1)`, inherited and extension methods included. var_types is
// one list per member; the space in the name keeps the pair apart from every
// parameter, local, field, property and static receiver called `Update`.
func csharpNewReceiver(b *builder, fn *tree_sitter.Node) (recv, typ string) {
	if fn == nil || fn.Kind() != "member_access_expression" || field(fn, "name") == nil {
		return "", ""
	}
	e := field(fn, "expression")
	for e != nil && e.Kind() == "parenthesized_expression" && e.NamedChildCount() == 1 {
		e = e.NamedChild(0)
	}
	if e == nil || e.Kind() != "object_creation_expression" {
		return "", ""
	}
	names := csharpTypeNames(b, field(e, "type"))
	if len(names) != 1 {
		return "", ""
	}
	return "new " + TypeLeaf(names[0]), names[0]
}

// csharpConditionalCallee names a call through `?.` the way calleeName names
// the same call through `.`: `x?.Run()` is `x.Run`, `_repo?.Items?.Find()` is
// `_repo.Items.Find` and `a?.B.C()` is `a.B.C`. It returns "" when fn has no
// `?.` in its receiver chain.
func csharpConditionalCallee(b *builder, fn *tree_sitter.Node) string {
	if fn == nil {
		return ""
	}
	switch fn.Kind() {
	case "conditional_access_expression":
		member := csharpBindingName(b, fn)
		if member == "" {
			return ""
		}
		return csharpConditionalQualifier(b, field(fn, "condition")) + "." + member
	case "member_access_expression":
		recv := field(fn, "expression")
		if recv == nil || recv.Kind() != "conditional_access_expression" {
			return ""
		}
		name := field(fn, "name")
		q := csharpConditionalQualifier(b, recv)
		if name == nil || q == "_" {
			return ""
		}
		return q + "." + b.text(name)
	}
	return ""
}

// csharpBindingName returns the member a conditional access binds: `Run` in
// `x?.Run`.
func csharpBindingName(b *builder, n *tree_sitter.Node) string {
	for i := n.NamedChildCount(); i > 0; i-- {
		c := n.NamedChild(i - 1)
		if c != nil && c.Kind() == "member_binding_expression" {
			if name := field(c, "name"); name != nil {
				return b.text(name)
			}
			return ""
		}
	}
	return ""
}

// csharpConditionalQualifier renders the receiver of a `?.` access with `.`
// in place of `?.`. A receiver it cannot name is "_", as in calleeName.
func csharpConditionalQualifier(b *builder, q *tree_sitter.Node) string {
	if q == nil {
		return "_"
	}
	switch q.Kind() {
	case "conditional_access_expression":
		member := csharpBindingName(b, q)
		inner := csharpConditionalQualifier(b, field(q, "condition"))
		if member == "" || inner == "_" {
			return "_"
		}
		return inner + "." + member
	case "await_expression":
		// The grammar parses `await svc?.GetAsync()` as `(await svc)?.GetAsync()`.
		if q.NamedChildCount() == 1 {
			return csharpConditionalQualifier(b, q.NamedChild(0))
		}
		return "_"
	case "member_access_expression":
		if recv := field(q, "expression"); recv != nil && recv.Kind() == "conditional_access_expression" {
			if name := csharpConditionalCallee(b, q); name != "" {
				return name
			}
			return "_"
		}
	}
	if name := qualifierName(b, q); name != "" {
		return name
	}
	return "_"
}

// csharpNamespaceOf is the full namespace a declaration is in ("A.B" for
// `namespace A { namespace B { ... } }`), or "" for the global namespace.
func csharpNamespaceOf(b *builder, n *tree_sitter.Node) string {
	var parts []string
	top := n
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "namespace_declaration", "file_scoped_namespace_declaration":
			if nm := field(p, "name"); nm != nil {
				parts = append([]string{b.text(nm)}, parts...)
			}
		}
		if p.Parent() != nil {
			top = p
		}
	}
	// `namespace X;` may parse as a sibling that precedes the declarations.
	for p := top.PrevNamedSibling(); p != nil; p = p.PrevNamedSibling() {
		if p.Kind() == "file_scoped_namespace_declaration" {
			if nm := field(p, "name"); nm != nil {
				parts = append([]string{b.text(nm)}, parts...)
			}
			break
		}
	}
	return strings.Join(parts, ".")
}

// csharpHasModifier reports whether a declaration carries the modifier mod.
func csharpHasModifier(b *builder, decl *tree_sitter.Node, mod string) bool {
	for i := uint(0); i < decl.NamedChildCount(); i++ {
		if c := decl.NamedChild(i); c != nil && c.Kind() == "modifier" && strings.TrimSpace(b.text(c)) == mod {
			return true
		}
	}
	return false
}

// csharpConvertsImplicitly reports whether a type declares an implicit
// conversion operator: its values can be passed where another type is asked.
func csharpConvertsImplicitly(b *builder, decl *tree_sitter.Node) bool {
	body := field(decl, "body")
	if body == nil {
		return false
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		if c := body.NamedChild(i); c != nil && c.Kind() == "conversion_operator_declaration" && hasChildKind(c, "implicit") {
			return true
		}
	}
	return false
}

// csharpDispatchModifiers are the method modifiers call resolution reads.
var csharpDispatchModifiers = map[string]bool{"abstract": true, "new": true, "override": true, "sealed": true, "static": true, "virtual": true}

// recordCSharpMemberShape records what overload and dispatch resolution need
// about a method: its modifiers, the repo type it returns, and its
// arity when optional or params parameters make it a range.
func recordCSharpMemberShape(b *builder, decl *tree_sitter.Node, id graph.NodeID) {
	for i := uint(0); i < decl.NamedChildCount(); i++ {
		if c := decl.NamedChild(i); c != nil && c.Kind() == "modifier" {
			if m := strings.TrimSpace(b.text(c)); csharpDispatchModifiers[m] {
				b.addListProp(id, PropModifiers, m)
			}
		}
	}
	tparams := csharpTypeParamNames(b, decl)
	if ret := field(decl, "returns"); ret != nil {
		if r := csharpReturnName(b, ret, tparams); r != "" {
			b.setProp(id, PropReturns, r)
		}
	}
	params := field(decl, "parameters")
	if len(tparams) > 0 {
		// A type parameter no parameter type mentions cannot be inferred:
		// every call must pass the type arguments.
		v := strconv.Itoa(len(tparams))
		used := map[string]bool{}
		if params != nil {
			csharpCollectIdents(b, params, used)
		}
		for _, tp := range tparams {
			if !used[tp] {
				v += "!"
				break
			}
		}
		b.setProp(id, PropTypeParamCount, v)
	}
	if params == nil {
		return
	}
	total, optional, variadic := 0, 0, false
	for i := uint(0); i < params.NamedChildCount(); i++ {
		c := params.NamedChild(i)
		if c == nil {
			continue
		}
		if c.Kind() != "parameter" {
			if csharpParamsArrayType(c) {
				total++
				variadic = true
			}
			continue
		}
		total++
		name, typ := field(c, "name"), field(c, "type")
		if total == 1 && typ != nil && csharpHasThisModifier(b, c) {
			b.setProp(id, PropExtends, csharpOuterTypeName(b.text(typ)))
		}
		for j := uint(0); j < c.NamedChildCount(); j++ {
			d := c.NamedChild(j)
			if d == nil || sameNode(d, name) || sameNode(d, typ) {
				continue
			}
			if k := d.Kind(); k == "attribute_list" || k == "modifier" || k == "parameter_modifier" {
				continue
			}
			optional++ // a default value
			break
		}
	}
	switch {
	case variadic:
		b.setProp(id, PropArity, fmt.Sprintf("%d+", total-1-optional))
	case optional > 0:
		b.setProp(id, PropArity, fmt.Sprintf("%d-%d", total-optional, total))
	}
}

// csharpHasThisModifier reports whether a parameter is written `this T x`.
func csharpHasThisModifier(b *builder, param *tree_sitter.Node) bool {
	for i := uint(0); i < param.ChildCount(); i++ {
		if c := param.Child(i); c != nil && c.Kind() != "attribute_list" && strings.TrimSpace(b.text(c)) == "this" {
			return true
		}
	}
	return false
}

// csharpOuterTypeName is a type without type arguments, namespace and
// nullable marker: `Acme.Page<Order>?` is Page. An array is an IEnumerable,
// a tuple has no name.
func csharpOuterTypeName(t string) string {
	t = strings.TrimSuffix(compactType(t), "?")
	if strings.HasSuffix(t, "]") {
		return "IEnumerable"
	}
	t, _, _ = strings.Cut(t, "<")
	return t[strings.LastIndexByte(t, '.')+1:]
}

// csharpTypeParamNames returns a method's type parameter names, in order.
func csharpTypeParamNames(b *builder, decl *tree_sitter.Node) []string {
	tp := field(decl, "type_parameters")
	if tp == nil {
		return nil
	}
	var out []string
	for i := uint(0); i < tp.NamedChildCount(); i++ {
		c := tp.NamedChild(i)
		if c == nil || c.Kind() != "type_parameter" {
			continue
		}
		if n := field(c, "name"); n != nil {
			out = append(out, b.text(n))
		}
	}
	return out
}

// csharpCollectIdents adds every identifier under n to seen.
func csharpCollectIdents(b *builder, n *tree_sitter.Node, seen map[string]bool) {
	if n == nil {
		return
	}
	if n.Kind() == "identifier" {
		seen[b.text(n)] = true
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		csharpCollectIdents(b, n.NamedChild(i), seen)
	}
}

// csharpReturnName returns the one type a return type names, or
// "await:T" for Task<T> and ValueTask<T>, or "". Built-in types give their
// keyword (`string`); the method's own type parameter number i gives "<i>",
// so `T Get<T>()` called as `Get<Order>()` returns Order.
func csharpReturnName(b *builder, ret *tree_sitter.Node, tparams []string) string {
	one := func(t *tree_sitter.Node) string {
		if t != nil && t.Kind() == "identifier" {
			for i, tp := range tparams {
				if b.text(t) == tp {
					return "<" + strconv.Itoa(i) + ">"
				}
			}
		}
		if names := csharpTypeNames(b, t); len(names) == 1 {
			return names[0]
		} else if len(names) == 0 {
			return csharpBuiltinName(b, t)
		}
		return ""
	}
	t := ret
	for t != nil && (t.Kind() == "qualified_name" || t.Kind() == "alias_qualified_name") {
		t = field(t, "name")
	}
	if t != nil && t.Kind() == "generic_name" {
		var id string
		var args *tree_sitter.Node
		for i := uint(0); i < t.NamedChildCount(); i++ {
			switch c := t.NamedChild(i); c.Kind() {
			case "identifier":
				id = b.text(c)
			case "type_argument_list":
				args = c
			}
		}
		if (id == "Task" || id == "ValueTask") && args != nil && args.NamedChildCount() == 1 {
			if r := one(args.NamedChild(0)); r != "" {
				return "await:" + r
			}
			return ""
		}
	}
	return one(ret)
}

// csharpMethodGroupArg returns the name an argument passes when it may be a
// method group: `Load`, `this.Load`, `_client.Find`, `this._client.Find` or
// `Parser.Parse`, without type arguments. Longer receiver chains, `ref` and
// `out` arguments and indexer arguments give "". Properties and fields are
// recorded too: only the index knows the receiver's type.
func csharpMethodGroupArg(b *builder, a *tree_sitter.Node) string {
	if p := a.Parent(); p == nil || p.Kind() != "argument_list" {
		return ""
	}
	for i := uint(0); i < a.ChildCount(); i++ {
		if c := a.Child(i); c != nil {
			switch c.Kind() {
			case "ref", "out", "in":
				return ""
			}
		}
	}
	if a.NamedChildCount() == 0 {
		return ""
	}
	// The last child is the value: `fn: _client.Find` names the parameter first.
	e := a.NamedChild(a.NamedChildCount() - 1)
	for e != nil {
		if e.Kind() == "parenthesized_expression" && e.NamedChildCount() == 1 {
			e = e.NamedChild(0)
		} else if e.Kind() == "cast_expression" {
			e = field(e, "value")
		} else {
			break
		}
	}
	if e == nil {
		return ""
	}
	var name string
	switch e.Kind() {
	case "identifier", "generic_name":
		name = b.text(e)
	case "member_access_expression":
		recv := field(e, "expression")
		if recv == nil || recv.Kind() == "invocation_expression" {
			return "" // `Get().Find`: calleeName would read it as Get.Find
		}
		name = calleeName(b, e)
	default:
		return ""
	}
	name = csharpStripTypeArgs(name)
	segs := strings.Split(strings.TrimPrefix(name, "this."), ".")
	if len(segs) > 2 || strings.ContainsAny(name, ",() \t\r\n") {
		return ""
	}
	for _, s := range segs {
		if s == "" || s == "_" {
			return ""
		}
	}
	if len(segs) == 2 && !strings.HasPrefix(name, "this.") && !b.csMembers[segs[0]] {
		return b.csAlias(segs[0]) + "." + segs[1]
	}
	return name
}

// csharpArgKinds describes each argument for overload resolution: a literal
// kind, $name for a variable (this.x gives $this.x) and $a.b for a member of
// one, the type of `new T()` or `(T)x`, [] for a sequence (`xs.ToList()`,
// `[a, b]`), or ? when unknown (named, ref and out arguments included).
func csharpArgKinds(b *builder, args *tree_sitter.Node) []string {
	var out []string
	if args == nil {
		return out
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		a := args.NamedChild(i)
		if a == nil || a.Kind() != "argument" {
			continue
		}
		out = append(out, csharpArgKind(b, a))
	}
	return out
}

func csharpArgKind(b *builder, a *tree_sitter.Node) string {
	if a.NamedChildCount() != 1 {
		return "?" // named argument (`name: value`)
	}
	if t := strings.TrimSpace(b.text(a)); strings.HasPrefix(t, "ref ") || strings.HasPrefix(t, "out ") || strings.HasPrefix(t, "in ") {
		return "?"
	}
	e := a.NamedChild(0)
	for e.Kind() == "postfix_unary_expression" && strings.HasSuffix(b.text(e), "!") && e.NamedChildCount() == 1 {
		e = e.NamedChild(0) // `user!`
	}
	switch e.Kind() {
	case "integer_literal":
		t := strings.ToLower(b.text(e))
		switch {
		case strings.HasSuffix(t, "ul") || strings.HasSuffix(t, "lu"):
			return "ulong"
		case strings.HasSuffix(t, "l"):
			return "long"
		case strings.HasSuffix(t, "u"):
			return "uint"
		}
		return "int"
	case "real_literal":
		t := strings.ToLower(b.text(e))
		switch {
		case strings.HasSuffix(t, "f"):
			return "float"
		case strings.HasSuffix(t, "m"):
			return "decimal"
		}
		return "double"
	case "string_literal", "verbatim_string_literal", "raw_string_literal", "interpolated_string_expression":
		return "string"
	case "character_literal":
		return "char"
	case "boolean_literal":
		return "bool"
	case "null_literal":
		return "null"
	case "identifier":
		return "$" + b.text(e)
	case "member_access_expression":
		if x := field(e, "expression"); x != nil && (x.Kind() == "this_expression" || b.text(x) == "this") {
			if nm := field(e, "name"); nm != nil {
				return "$this." + b.text(nm)
			}
		} else if nm := field(e, "name"); x != nil && x.Kind() == "identifier" && nm != nil && nm.Kind() == "identifier" {
			return "$" + b.text(x) + "." + b.text(nm)
		}
	case "collection_expression", "array_creation_expression", "implicit_array_creation_expression":
		return ArgSequence
	case "invocation_expression":
		if fn := field(e, "function"); fn != nil && fn.Kind() == "member_access_expression" && csharpSequenceMethods[csharpStripTypeArgs(b.text(field(fn, "name")))] {
			return ArgSequence
		}
	case "object_creation_expression", "cast_expression":
		if names := csharpTypeNames(b, field(e, "type")); len(names) == 1 {
			return TypeLeaf(names[0])
		}
	}
	return "?"
}

// csharpSequenceMethods are the LINQ methods whose result is a sequence,
// whatever they are called on.
var csharpSequenceMethods = map[string]bool{
	"Select": true, "SelectMany": true, "ToList": true, "ToArray": true, "ToHashSet": true,
}

// recordCSharpLambdaVars records, for a member, the lambda parameters whose
// type the call's one type argument may give: in
// `Run<IHandler>(kind, h => h.Handle())` h is an IHandler when Run's second
// parameter is a `Func<T, ...>` or `Action<T>`. The index checks that. A name
// that the member also uses for something else, or for another type, is left
// out, since types are kept per member and not per lambda.
func recordCSharpLambdaVars(b *builder, member *tree_sitter.Node, owner graph.NodeID) {
	entries, clash := map[string]string{}, map[string]bool{}
	var names []string
	csharpDeclaredNamesFunc(b, member, func(name string, at *tree_sitter.Node) {
		entry := ""
		if at.Kind() == "lambda_expression" {
			entry = csharpLambdaCall(b, at)
		}
		old, seen := entries[name]
		if !seen {
			names = append(names, name)
			entries[name] = entry
		}
		if entry == "" || b.csMembers[name] || seen && old != entry {
			clash[name] = true
		}
	})
	for _, name := range names {
		if !clash[name] {
			b.addListProp(owner, PropLambdaVars, name+"="+entries[name])
		}
	}
}

// csharpLambdaCall describes the call a lambda is an argument of, as
// "Callee<T>@i" with i its position, when the call passes one type argument;
// "" otherwise.
func csharpLambdaCall(b *builder, lambda *tree_sitter.Node) string {
	arg := lambda.Parent()
	if arg == nil || arg.Kind() != "argument" || arg.NamedChildCount() != 1 {
		return ""
	}
	args := arg.Parent()
	if args == nil || args.Kind() != "argument_list" {
		return ""
	}
	inv := args.Parent()
	if inv == nil || inv.Kind() != "invocation_expression" {
		return ""
	}
	_, typ := csharpCallTypeArgs(b, inv)
	callee := csharpInvocationName(b, inv)
	if typ == "" || callee == "" || strings.ContainsAny(callee, ",()=<@") {
		return ""
	}
	pos := 0
	for i := uint(0); i < args.NamedChildCount(); i++ {
		c := args.NamedChild(i)
		if c == nil || c.Kind() != "argument" {
			continue
		}
		if sameNode(c, arg) {
			return callee + "<" + typ + ">@" + strconv.Itoa(pos)
		}
		pos++
	}
	return ""
}
