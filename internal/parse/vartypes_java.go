package parse

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// Java receiver types.
//
// `repo.all()` calls a method of repo's declared type. Java scoping decides
// which declaration of repo that is, so the extractor settles it here, by
// position in the file: the innermost parameter, local, lambda parameter,
// pattern variable, record component or field in scope. The method then
// carries "repo.all=ItemRepository()" (PropTypedCalls), and the index finds
// ItemRepository from the file's imports. A name no declaration in the file
// covers may be a field inherited from a supertype; it is recorded as
// "repo.all=$repo()", and each type lists the fields its subtypes can see
// (PropVarTypes).

// javaVar is one variable declaration and the bytes it is in scope for.
type javaVar struct {
	// typ is the declared type without type arguments (Repo, shop.Repo,
	// int), or "" when calls through the variable cannot be typed: arrays,
	// type parameters, `var` without `new`, untyped lambda parameters. Such
	// a declaration still hides an outer one of the same name.
	typ        string
	start, end uint
	field      bool
}

// collectJavaVars indexes every variable declared in the file by name.
func collectJavaVars(b *builder, root *tree_sitter.Node) map[string][]javaVar {
	vars := map[string][]javaVar{}
	add := func(name *tree_sitter.Node, typ string, start uint, scope *tree_sitter.Node, isField bool) {
		if name != nil && scope != nil {
			key := b.text(name)
			vars[key] = append(vars[key], javaVar{typ: typ, start: start, end: scope.EndByte(), field: isField})
		}
	}
	var walk func(n *tree_sitter.Node)
	walk = func(n *tree_sitter.Node) {
		switch n.Kind() {
		case "formal_parameter", "spread_parameter":
			// The scope is the method, constructor, lambda or record.
			params := n.Parent()
			if params == nil || params.Parent() == nil {
				break
			}
			scope := params.Parent()
			isField := scope.Kind() == "record_declaration"
			if n.Kind() == "formal_parameter" {
				typ := ""
				if field(n, "dimensions") == nil {
					typ = javaVarType(b, field(n, "type"))
				}
				add(field(n, "name"), typ, scope.StartByte(), scope, isField)
				break
			}
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && c.Kind() == "variable_declarator" {
					add(field(c, "name"), "", scope.StartByte(), scope, isField)
				}
			}
		case "lambda_expression":
			ps := field(n, "parameters")
			if ps == nil {
				break
			}
			if ps.Kind() == "identifier" {
				add(ps, "", n.StartByte(), n, false)
			} else if ps.Kind() == "inferred_parameters" {
				for i := uint(0); i < ps.NamedChildCount(); i++ {
					if c := ps.NamedChild(i); c != nil && c.Kind() == "identifier" {
						add(c, "", n.StartByte(), n, false)
					}
				}
			}
		case "field_declaration", "constant_declaration", "local_variable_declaration":
			scope := n.Parent()
			if scope == nil {
				break
			}
			isField := n.Kind() != "local_variable_declaration"
			for i := uint(0); i < n.NamedChildCount(); i++ {
				d := n.NamedChild(i)
				if d == nil || d.Kind() != "variable_declarator" {
					continue
				}
				start := d.StartByte()
				if isField {
					start = scope.StartByte()
				}
				add(field(d, "name"), javaDeclaratorType(b, field(n, "type"), d), start, scope, isField)
			}
		case "enhanced_for_statement":
			typ := ""
			if field(n, "dimensions") == nil {
				typ = javaVarType(b, field(n, "type"))
			}
			// The iterated expression is outside the variable's scope.
			if body := field(n, "body"); body != nil {
				add(field(n, "name"), typ, body.StartByte(), n, false)
			}
		case "resource":
			if name := field(n, "name"); name != nil && n.Parent() != nil {
				// In scope for the later resources and the try block, not
				// for the catch and finally clauses.
				if stmt := n.Parent().Parent(); stmt != nil {
					add(name, javaDeclaratorType(b, field(n, "type"), n), n.StartByte(), field(stmt, "body"), false)
				}
			}
		case "catch_formal_parameter":
			typ := ""
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && c.Kind() == "catch_type" && c.NamedChildCount() == 1 {
					typ = javaVarType(b, c.NamedChild(0))
				}
			}
			add(field(n, "name"), typ, n.StartByte(), n.Parent(), false)
		case "instanceof_expression":
			// `x instanceof Repo r`: r can stay in scope after the
			// statement (`if (!(x instanceof Repo r)) return;`), so it
			// lasts to the end of the enclosing block.
			if name := field(n, "name"); name != nil {
				add(name, javaVarType(b, field(n, "right")), n.StartByte(), javaPatternScope(n), false)
			}
		case "type_pattern", "record_pattern_component":
			if c := n.NamedChildCount(); c >= 2 {
				if name := n.NamedChild(c - 1); name != nil && name.Kind() == "identifier" {
					add(name, javaVarType(b, n.NamedChild(c-2)), n.StartByte(), javaPatternScope(n), false)
				}
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil {
				walk(c)
			}
		}
	}
	walk(root)
	return vars
}

// javaPatternScope returns the switch case, block or class body around a
// pattern variable.
func javaPatternScope(n *tree_sitter.Node) *tree_sitter.Node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "switch_rule", "switch_block_statement_group", "block", "constructor_body", "class_body", "interface_body", "enum_body_declarations", "lambda_expression":
			return p
		}
	}
	return nil
}

// javaDeclaratorType is the type of one declarator of a declaration with
// type t: "" for an array, and the created type for `var x = new T()`.
func javaDeclaratorType(b *builder, t, d *tree_sitter.Node) string {
	if t == nil || field(d, "dimensions") != nil {
		return ""
	}
	if b.text(t) == "var" {
		if v := field(d, "value"); v != nil && v.Kind() == "object_creation_expression" {
			return javaVarType(b, field(v, "type"))
		}
		return ""
	}
	return javaVarType(b, t)
}

// javaVarType returns the name of a class, interface or primitive type
// without its type arguments, or "" for any other type.
func javaVarType(b *builder, t *tree_sitter.Node) string {
	if t == nil {
		return ""
	}
	switch t.Kind() {
	case "type_identifier":
		if name := b.text(t); name != "var" && !jvmTypeParamInScope(b, t, name) {
			return name
		}
	case "scoped_type_identifier":
		// Outer<T>.Inner has type arguments inside the name.
		if name := compactType(b.text(t)); !strings.ContainsAny(name, "<@,") {
			return name
		}
	case "generic_type":
		return javaVarType(b, t.NamedChild(0))
	case "integral_type", "floating_point_type", "boolean_type":
		return b.text(t)
	}
	return ""
}

// javaVarAt returns the declaration name refers to at byte pos: the one in
// scope that starts last. With a non-nil class (`this.name`), only a field
// declared in that class counts.
func javaVarAt(b *builder, name string, pos uint, class *tree_sitter.Node) (javaVar, bool) {
	var best javaVar
	found := false
	for _, v := range b.javaVars[name] {
		if v.start > pos || pos >= v.end || class != nil && (!v.field || v.start < class.StartByte()) {
			continue
		}
		if !found || v.start >= best.start {
			best, found = v, true
		}
	}
	return best, found
}

// javaThisClass returns the declaration `this` refers to at n: a type
// declaration, or the `new T() {...}` expression of an anonymous class.
func javaThisClass(n *tree_sitter.Node) *tree_sitter.Node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch p.Kind() {
		case "class_body", "interface_body", "enum_body", "annotation_type_body":
			return p.Parent()
		}
	}
	return nil
}

// recordJavaTypedCall records `x.m(...)` and `this.x.m(...)` with x's type.
// Other receivers (a call's result, a chain, an array element, `super.x`)
// are not typed.
func recordJavaTypedCall(b *builder, inv *tree_sitter.Node, caller graph.NodeID, callee string) {
	obj := field(inv, "object")
	if obj == nil {
		return
	}
	var class *tree_sitter.Node
	if obj.Kind() == "field_access" {
		if o := field(obj, "object"); o == nil || o.Kind() != "this" {
			return
		}
		if class = javaThisClass(inv); class == nil {
			return
		}
		obj = field(obj, "field")
	}
	if obj == nil || obj.Kind() != "identifier" {
		return
	}
	name := b.text(obj)
	recv := "$" + name
	if v, ok := javaVarAt(b, name, inv.StartByte(), class); ok {
		if recv = v.typ; recv == "" || isJavaPrimitive(recv) {
			return
		}
	} else if looksLikeTypeName(name) {
		return // `Store.helper()`: a static call
	}
	b.addListProp(caller, PropTypedCalls, callee+"="+recv+"("+strings.Join(javaArgTypes(b, field(inv, "arguments")), ";")+")")
}

// javaArgTypes gives each argument's type where it is plain to see, or "?".
func javaArgTypes(b *builder, args *tree_sitter.Node) []string {
	var out []string
	if args == nil {
		return out
	}
	for i := uint(0); i < args.NamedChildCount(); i++ {
		if a := args.NamedChild(i); a != nil && !strings.HasSuffix(a.Kind(), "_comment") {
			out = append(out, javaArgType(b, a))
		}
	}
	return out
}

func javaArgType(b *builder, a *tree_sitter.Node) string {
	typ := ""
	switch a.Kind() {
	case "string_literal":
		typ = "String"
	case "character_literal":
		typ = "char"
	case "true", "false":
		typ = "boolean"
	case "null_literal":
		typ = "null"
	case "decimal_integer_literal", "hex_integer_literal", "octal_integer_literal", "binary_integer_literal":
		typ = "int"
		if t := b.text(a); strings.HasSuffix(t, "L") || strings.HasSuffix(t, "l") {
			typ = "long"
		}
	case "decimal_floating_point_literal", "hex_floating_point_literal":
		typ = "double"
		if t := b.text(a); strings.HasSuffix(t, "f") || strings.HasSuffix(t, "F") {
			typ = "float"
		}
	case "object_creation_expression", "cast_expression":
		typ = javaVarType(b, field(a, "type"))
	case "parenthesized_expression":
		if c := a.NamedChild(0); c != nil && a.NamedChildCount() == 1 {
			return javaArgType(b, c)
		}
	case "identifier":
		if v, ok := javaVarAt(b, b.text(a), a.StartByte(), nil); ok {
			typ = v.typ
		}
	}
	if typ == "" {
		return "?"
	}
	return typ
}

func isJavaPrimitive(t string) bool {
	switch t {
	case "int", "long", "short", "byte", "char", "float", "double", "boolean":
		return true
	}
	return false
}

// javaFieldTypes records on typ the fields its subtypes can see. Private
// fields are left out, and so are fields of an anonymous class, which
// belong to no named type. A field that cannot be typed is kept as "?", so
// it still hides an inherited field of the same name.
func javaFieldTypes(b *builder, n *tree_sitter.Node, typ graph.NodeID) {
	if p := n.Parent(); p == nil || p.Parent() == nil || p.Parent().Kind() == "object_creation_expression" {
		return
	}
	if javaHasModifier(b, n, "private") {
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		d := n.NamedChild(i)
		if d == nil || d.Kind() != "variable_declarator" {
			continue
		}
		t := javaDeclaratorType(b, field(n, "type"), d)
		if t == "" || isJavaPrimitive(t) {
			t = "?"
		}
		b.addListProp(typ, PropVarTypes, b.text(field(d, "name"))+":"+t)
	}
}

// javaMethodModifiers records the modifiers that keep a method from being
// overridden.
func javaMethodModifiers(b *builder, decl *tree_sitter.Node, id graph.NodeID) {
	for _, m := range []string{"final", "private", "static"} {
		if javaHasModifier(b, decl, m) {
			b.addListProp(id, PropModifiers, m)
		}
	}
}

func javaHasModifier(b *builder, decl *tree_sitter.Node, mod string) bool {
	for i := uint(0); i < decl.NamedChildCount(); i++ {
		mods := decl.NamedChild(i)
		if mods == nil || mods.Kind() != "modifiers" {
			continue
		}
		for j := uint(0); j < mods.ChildCount(); j++ {
			if c := mods.Child(j); c != nil && c.Kind() == mod {
				return true
			}
		}
	}
	return false
}
