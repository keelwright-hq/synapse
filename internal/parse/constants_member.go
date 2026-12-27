package parse

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// Constants declared as type members (C#, Java) or in Kotlin objects and at
// Kotlin top level. Only declarations the language scopes to a type, object
// or file count: locals, parameters and block-scoped declarations never
// become constant nodes, and names a member declares are dropped from its
// const_refs so a shadowing local does not read as a constant use.

// putMemberConstant records a string constant declared by container (empty
// for a Kotlin top-level constant), contained by parent.
func (b *builder) putMemberConstant(decl *tree_sitter.Node, parent graph.NodeID, container, name, value string) {
	if name == "" || name == "_" || len(value) > maxConstValue || parent == "" {
		return
	}
	key := name
	if container != "" {
		key = container + "." + name
	}
	id := graph.NodeID(fmt.Sprintf("const:%s#%s", b.path, key))
	props := map[string]string{PropConstValue: value}
	if container != "" {
		props[PropConstContainer] = container
	}
	b.putSpan(decl, graph.Node{ID: id, Kind: KindConstant, Name: name, Path: b.path, Props: props})
	b.edge(parent, id, EdgeContains)
}

// recordMemberConstRef adds a bare constant use (`OrderCreated`,
// `ORDER_CREATED`) to owner. Only capitalized names are kept: they are the
// shape of a constant in C#, Java and Kotlin, and lower-case names are
// locals, parameters and members far more often.
func recordMemberConstRef(b *builder, owner graph.NodeID, name string) {
	if owner == "" || len(name) < 2 || !(name[0] >= 'A' && name[0] <= 'Z' || name[0] == '_') {
		return
	}
	b.addListProp(owner, PropConstRefs, name)
}

// recordQualifiedConstRef adds `Type.NAME` to owner when the qualifier looks
// like a type (`Topics.OrderCreated`, `Shop.Topics.Raw` -> Topics.Raw) and
// the name is capitalized, as for bare uses.
// Kotlin's `Companion` segment is skipped: `C.Companion.KEY` -> C.KEY.
func recordQualifiedConstRef(b *builder, owner graph.NodeID, qualifier []string, name string) {
	for len(qualifier) > 0 && qualifier[len(qualifier)-1] == "Companion" {
		qualifier = qualifier[:len(qualifier)-1]
	}
	if owner == "" || len(qualifier) == 0 || name == "" || !(name[0] >= 'A' && name[0] <= 'Z' || name[0] == '_') {
		return
	}
	q := qualifier[len(qualifier)-1]
	if q == "" || q[0] < 'A' || q[0] > 'Z' {
		return
	}
	b.addListProp(owner, PropConstRefs, q+"."+name)
}

// declaredNamesIn returns the names that declarations under n introduce,
// using decl to name the declared identifiers of one node.
func declaredNamesIn(n *tree_sitter.Node, decl func(*tree_sitter.Node) []string) map[string]bool {
	out := map[string]bool{}
	var walk func(*tree_sitter.Node)
	walk = func(n *tree_sitter.Node) {
		if n == nil {
			return
		}
		for _, name := range decl(n) {
			if name != "" {
				out[name] = true
			}
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(n)
	return out
}

func hasChildKind(n *tree_sitter.Node, kinds ...string) bool {
	if n == nil {
		return false
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c == nil {
			continue
		}
		for _, k := range kinds {
			if c.Kind() == k {
				return true
			}
		}
	}
	return false
}

// unquoteOr unquotes a "..." literal with Go rules, which cover the common
// C#, Java and Kotlin escapes, and falls back to stripping the quotes.
func unquoteOr(text string) (string, bool) {
	if v, err := strconv.Unquote(text); err == nil {
		return v, true
	}
	return trimPair(text, `"`)
}

// ---- C# ----

// csharpStringValue returns the value of a plain C# string literal: regular,
// verbatim (@"...") and raw ("""...""") strings. Interpolated strings and
// concatenations are not constants anyone looks up by value.
func csharpStringValue(b *builder, n *tree_sitter.Node) (string, bool) {
	if n == nil {
		return "", false
	}
	text := b.text(n)
	switch n.Kind() {
	case "string_literal":
		if hasChildKind(n, "escape_sequence") {
			return unquoteOr(text)
		}
		return trimPair(text, `"`)
	case "verbatim_string_literal":
		if !strings.HasPrefix(text, "@") {
			return "", false
		}
		v, ok := trimPair(text[1:], `"`)
		return strings.ReplaceAll(v, `""`, `"`), ok
	case "raw_string_literal":
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil && c.Kind() == "raw_string_content" {
				return b.text(c), true
			}
		}
	}
	return "", false
}

// csharpFieldConstants records `const string X = "..."` and
// `static readonly string X = "..."` fields of a type as constants. Local
// `const` declarations are local_declaration_statement nodes and never get
// here.
func csharpFieldConstants(b *builder, n *tree_sitter.Node, parent graph.NodeID) {
	container := containingCSharpType(b, n)
	if container == "" || parent == "" {
		return
	}
	isConst, isStatic, isReadonly := false, false, false
	var vd *tree_sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c == nil {
			continue
		}
		switch c.Kind() {
		case "modifier":
			switch b.text(c) {
			case "const":
				isConst = true
			case "static":
				isStatic = true
			case "readonly":
				isReadonly = true
			}
		case "variable_declaration":
			vd = c
		}
	}
	if vd == nil || !(isConst || isStatic && isReadonly) {
		return
	}
	for i := uint(0); i < vd.NamedChildCount(); i++ {
		d := vd.NamedChild(i)
		if d == nil || d.Kind() != "variable_declarator" {
			continue
		}
		if v, ok := csharpStringValue(b, csharpDeclaratorValue(d)); ok {
			b.putMemberConstant(d, parent, container, b.text(field(d, "name")), v)
		}
	}
}

// csharpConstRefIdentifier reports whether an identifier is in a position
// that can name a constant: not a declared name, a member name after a dot,
// a named argument, an object-initializer key or a called method.
func csharpConstRefIdentifier(n *tree_sitter.Node) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	if sameNode(field(p, "name"), n) {
		return false
	}
	switch p.Kind() {
	case "invocation_expression":
		return !sameNode(field(p, "function"), n)
	case "assignment_expression":
		if gp := p.Parent(); gp != nil && gp.Kind() == "initializer_expression" && sameNode(field(p, "left"), n) {
			return false
		}
	case "name_colon", "name_equals", "using_directive", "qualified_name", "foreach_statement",
		"single_variable_designation", "type_parameter", "goto_statement", "labeled_statement":
		return false
	}
	return true
}

// csharpQualifiedConstRef records `Topics.OrderCreated` (or
// `Shop.Topics.OrderCreated`) for a member access whose expression is a name.
func csharpQualifiedConstRef(b *builder, n *tree_sitter.Node, owner graph.NodeID) {
	// `Console.WriteLine(...)` names a method, not a constant.
	if p := n.Parent(); p != nil && p.Kind() == "invocation_expression" && sameNode(field(p, "function"), n) {
		return
	}
	name := field(n, "name")
	if name == nil || name.Kind() != "identifier" {
		return
	}
	var qual []string
	for e := field(n, "expression"); e != nil; {
		switch e.Kind() {
		case "identifier":
			qual = append([]string{b.text(e)}, qual...)
			e = nil
		case "member_access_expression":
			if nm := field(e, "name"); nm != nil {
				qual = append([]string{b.text(nm)}, qual...)
			}
			e = field(e, "expression")
		default:
			return
		}
	}
	recordQualifiedConstRef(b, owner, qual, b.text(name))
}

// csharpDeclaredNames returns the parameters, locals, loop and catch
// variables, pattern and out variables, lambda parameters and local
// functions declared anywhere under a member.
func csharpDeclaredNames(b *builder, member *tree_sitter.Node) map[string]bool {
	return csharpDeclaredNamesFunc(b, member, nil)
}

// csharpDeclaredNamesFunc also calls visit, when set, with each name and the
// node that declares it: the lambda_expression for `x => ...`.
func csharpDeclaredNamesFunc(b *builder, member *tree_sitter.Node, visit func(name string, at *tree_sitter.Node)) map[string]bool {
	return declaredNamesIn(member, func(n *tree_sitter.Node) []string {
		name := csharpDeclaredName(b, n)
		if name == "" {
			return nil
		}
		if visit != nil {
			visit(name, n)
		}
		return []string{name}
	})
}

func csharpDeclaredName(b *builder, n *tree_sitter.Node) string {
	switch n.Kind() {
	case "parameter", "variable_declarator", "catch_declaration", "local_function_statement", "declaration_expression":
		if nm := field(n, "name"); nm != nil {
			return b.text(nm)
		}
	case "foreach_statement":
		if l := field(n, "left"); l != nil && l.Kind() == "identifier" {
			return b.text(l)
		}
	case "single_variable_designation":
		return b.text(n)
	case "lambda_expression":
		// `x => ...` (implicit_parameter); `(a, b) => ...` lists
		// parameter nodes, handled above.
		if p := field(n, "parameters"); p != nil && (p.Kind() == "identifier" || p.Kind() == "implicit_parameter") {
			return b.text(p)
		}
	}
	return ""
}

// ---- Java ----

// javaStringValue returns the value of a one-line Java string literal; text
// blocks are skipped.
func javaStringValue(b *builder, n *tree_sitter.Node) (string, bool) {
	if n == nil || n.Kind() != "string_literal" {
		return "", false
	}
	text := b.text(n)
	if strings.HasPrefix(text, `"""`) {
		return "", false
	}
	return unquoteOr(text)
}

// javaFieldConstants records `static final String X = "..."` fields and the
// fields of an interface (implicitly static final) as constants.
func javaFieldConstants(b *builder, n *tree_sitter.Node, parent graph.NodeID) {
	container := containingJavaType(b, n)
	if container == "" || parent == "" {
		return
	}
	if n.Kind() == "field_declaration" {
		mods := (*tree_sitter.Node)(nil)
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil && c.Kind() == "modifiers" {
				mods = c
			}
		}
		if !hasChildKind(mods, "static") || !hasChildKind(mods, "final") {
			return
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		d := n.NamedChild(i)
		if d == nil || d.Kind() != "variable_declarator" {
			continue
		}
		if v, ok := javaStringValue(b, field(d, "value")); ok {
			b.putMemberConstant(d, parent, container, b.text(field(d, "name")), v)
		}
	}
}

// javaConstRefIdentifier reports whether an identifier can name a constant.
func javaConstRefIdentifier(b *builder, n *tree_sitter.Node) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	if sameNode(field(p, "name"), n) || sameNode(field(p, "field"), n) {
		return false
	}
	// `String.valueOf(x)`, `System.out`: a mixed-case receiver is a type;
	// Java constants are UPPER_CASE.
	if (p.Kind() == "field_access" && sameNode(field(p, "object"), n) || p.Kind() == "method_invocation" && sameNode(field(p, "object"), n)) && looksLikeTypeName(b.text(n)) {
		return false
	}
	switch p.Kind() {
	case "scoped_identifier", "package_declaration", "import_declaration", "element_value_pair",
		"labeled_statement", "break_statement", "continue_statement", "inferred_parameters":
		return false
	case "lambda_expression":
		return !sameNode(field(p, "parameters"), n)
	}
	return true
}

// javaQualifiedConstRef records `Topics.ORDER_CREATED` for a field access
// whose object is a name.
func javaQualifiedConstRef(b *builder, n *tree_sitter.Node, owner graph.NodeID) {
	name := field(n, "field")
	if name == nil || name.Kind() != "identifier" {
		return
	}
	var qual []string
	for e := field(n, "object"); e != nil; {
		switch e.Kind() {
		case "identifier":
			qual = append([]string{b.text(e)}, qual...)
			e = nil
		case "field_access":
			if nm := field(e, "field"); nm != nil {
				qual = append([]string{b.text(nm)}, qual...)
			}
			e = field(e, "object")
		default:
			return
		}
	}
	recordQualifiedConstRef(b, owner, qual, b.text(name))
}

func javaDeclaredNames(b *builder, member *tree_sitter.Node) map[string]bool {
	return declaredNamesIn(member, func(n *tree_sitter.Node) []string {
		switch n.Kind() {
		case "formal_parameter", "catch_formal_parameter", "variable_declarator", "enhanced_for_statement",
			"resource", "instanceof_expression", "type_pattern", "record_pattern_component":
			if nm := field(n, "name"); nm != nil {
				return []string{b.text(nm)}
			}
			// type_pattern: `Foo f` without a name field.
			if n.Kind() == "type_pattern" || n.Kind() == "record_pattern_component" {
				for i := n.NamedChildCount(); i > 0; i-- {
					if c := n.NamedChild(i - 1); c != nil && c.Kind() == "identifier" {
						return []string{b.text(c)}
					}
				}
			}
		case "spread_parameter":
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && c.Kind() == "variable_declarator" {
					return []string{b.text(field(c, "name"))}
				}
			}
		case "lambda_expression":
			p := field(n, "parameters")
			if p == nil {
				return nil
			}
			if p.Kind() == "identifier" {
				return []string{b.text(p)}
			}
			if p.Kind() == "inferred_parameters" {
				var out []string
				for i := uint(0); i < p.NamedChildCount(); i++ {
					if c := p.NamedChild(i); c != nil && c.Kind() == "identifier" {
						out = append(out, b.text(c))
					}
				}
				return out
			}
		}
		return nil
	})
}

// ---- Kotlin ----

// kotlinStringValue returns the value of a Kotlin string literal without
// templates ($x, ${x}).
func kotlinStringValue(b *builder, n *tree_sitter.Node) (string, bool) {
	if n == nil || n.Kind() != "string_literal" {
		return "", false
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		switch n.NamedChild(i).Kind() {
		case "interpolated_identifier", "interpolated_expression", "interpolation":
			return "", false
		}
	}
	text := b.text(n)
	if strings.HasPrefix(text, `"""`) {
		return trimPair(text, `"""`)
	}
	return unquoteOr(text)
}

// kotlinConstantScope returns, for a property declared at file level or
// directly in an object or companion object body, the parent node ID and
// the container name ("" at file level). ok is false anywhere else:
// classes, functions, blocks, lambdas.
func kotlinConstantScope(b *builder, n *tree_sitter.Node, module graph.NodeID) (parent graph.NodeID, container string, ok bool) {
	p := n.Parent()
	if p == nil {
		return "", "", false
	}
	if p.Kind() == "source_file" {
		return module, "", true
	}
	if p.Kind() != "class_body" || p.Parent() == nil {
		return "", "", false
	}
	switch obj := p.Parent(); obj.Kind() {
	case "object_declaration":
		name := kotlinDeclName(b, obj)
		return typeID(b.path, name), name, name != ""
	case "companion_object":
		name := kotlinDeclName(b, obj)
		if name == "" {
			name = "Companion"
		}
		// `C.KEY` names a companion constant through its outer class.
		outer := containingKotlinType(b, obj)
		if outer == "" || outer == "type" {
			return "", "", false
		}
		return typeID(b.path, name), outer, true
	}
	return "", "", false
}

// kotlinPropertyConstant records `const val X = "..."`, and `val X = "..."`
// at file level or in an object, as a constant.
func kotlinPropertyConstant(b *builder, n *tree_sitter.Node, module graph.NodeID) {
	parent, container, ok := kotlinConstantScope(b, n, module)
	if !ok {
		return
	}
	isConst := false
	if mods := field(n, "modifiers"); mods != nil {
		for i := uint(0); i < mods.NamedChildCount(); i++ {
			if c := mods.NamedChild(i); c != nil && c.Kind() == "property_modifier" && b.text(c) == "const" {
				isConst = true
			}
		}
	}
	if !isConst && !kotlinIsVal(b, n) {
		return
	}
	v := field(n, "variable")
	if v == nil || v.Kind() != "variable_declaration" {
		return
	}
	name := ""
	for i := uint(0); i < v.NamedChildCount(); i++ {
		if c := v.NamedChild(i); c != nil && c.Kind() == "simple_identifier" {
			name = b.text(c)
			break
		}
	}
	if value, ok := kotlinStringValue(b, field(n, "expression")); ok {
		b.putMemberConstant(n, parent, container, name, value)
	}
}

// kotlinIsVal reports a read-only property (`val`, not `var`).
func kotlinIsVal(b *builder, n *tree_sitter.Node) bool {
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		if c == nil {
			continue
		}
		switch c.Kind() {
		case "val":
			return true
		case "var":
			return false
		case "binding_pattern_kind":
			return b.text(c) == "val"
		}
	}
	return false
}

// kotlinConstRefIdentifier reports whether a simple_identifier can name a
// constant.
func kotlinConstRefIdentifier(n *tree_sitter.Node) bool {
	p := n.Parent()
	if p == nil {
		return false
	}
	switch p.Kind() {
	case "navigation_suffix", "variable_declaration", "parameter", "class_parameter", "value_argument_label",
		"function_declaration", "class_declaration", "object_declaration", "import_header", "package_header",
		"identifier", "label", "catch_block", "type_alias", "enum_entry", "lambda_parameters":
		return false
	case "value_argument":
		// `f(name = X)`: the first identifier is the parameter name.
		return !(p.NamedChildCount() > 1 && sameNode(p.NamedChild(0), n))
	case "call_expression":
		return false
	}
	return true
}

// kotlinQualifiedConstRef records `Topics.ORDER_CREATED` for a navigation
// whose receiver is a name or a chain of names.
func kotlinQualifiedConstRef(b *builder, n *tree_sitter.Node, owner graph.NodeID) {
	var parts []string
	var collect func(*tree_sitter.Node) bool
	collect = func(e *tree_sitter.Node) bool {
		switch e.Kind() {
		case "simple_identifier":
			parts = append(parts, b.text(e))
			return true
		case "navigation_expression":
			if e.NamedChildCount() != 2 {
				return false
			}
			if !collect(e.NamedChild(0)) {
				return false
			}
			suf := e.NamedChild(1)
			if suf == nil || suf.Kind() != "navigation_suffix" || suf.NamedChildCount() != 1 || suf.NamedChild(0).Kind() != "simple_identifier" {
				return false
			}
			parts = append(parts, b.text(suf.NamedChild(0)))
			return true
		}
		return false
	}
	if !collect(n) || len(parts) < 2 {
		return
	}
	recordQualifiedConstRef(b, owner, parts[:len(parts)-1], parts[len(parts)-1])
}

func kotlinDeclaredNames(b *builder, member *tree_sitter.Node) map[string]bool {
	return declaredNamesIn(member, func(n *tree_sitter.Node) []string {
		switch n.Kind() {
		case "variable_declaration", "parameter", "class_parameter", "catch_block":
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if c := n.NamedChild(i); c != nil && c.Kind() == "simple_identifier" {
					return []string{b.text(c)}
				}
			}
		}
		return nil
	})
}
