package parse

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

func extractGo(path string, src []byte, root *tree_sitter.Node) Result {
	b := newBuilder(path, src)
	fid := fileID(path)
	b.put(graph.Node{ID: fid, Kind: KindFile, Name: path, Path: path})

	walkGo(b, root, fid, &goFile{aliases: map[string]string{}}, "")
	return b.result("go")
}

// precedingGoDoc returns the contiguous // comment block immediately before n.
func precedingGoDoc(b *builder, n *tree_sitter.Node) string {
	if n == nil {
		return ""
	}
	var lines []string
	prev := n.PrevSibling()
	for prev != nil && prev.Kind() == "comment" {
		t := strings.TrimSpace(b.text(prev))
		if strings.HasPrefix(t, "//") {
			lines = append([]string{strings.TrimSpace(strings.TrimPrefix(t, "//"))}, lines...)
		} else {
			break
		}
		prev = prev.PrevSibling()
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func walkGo(b *builder, n *tree_sitter.Node, file graph.NodeID, st *goFile, current graph.NodeID) {
	if n == nil {
		return
	}

	switch n.Kind() {
	case "package_clause":
		nameNode := n.NamedChild(0)
		if nameNode != nil {
			name := b.text(nameNode)
			id := packageID(b.path, name)
			st.pkg = id
			b.put(graph.Node{ID: id, Kind: KindPackage, Name: name, Path: b.path})
			b.edge(file, id, EdgeContains)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkGo(b, n.NamedChild(i), file, st, current)
		}
		return

	case "import_spec":
		pathNode := field(n, "path")
		if pathNode == nil && n.NamedChildCount() > 0 {
			pathNode = n.NamedChild(n.NamedChildCount() - 1)
		}
		if pathNode != nil {
			spec := unquote(b.text(pathNode))
			if nameNode := field(n, "name"); nameNode != nil && nameNode.Kind() == "package_identifier" {
				if alias, dir := b.text(nameNode), goImportDirName(spec); alias != dir && dir != "" {
					st.aliases[alias] = dir
				}
			}
			iid := importID(b.path, spec)
			b.put(graph.Node{ID: iid, Kind: KindImport, Name: spec, Path: b.path})
			parent := file
			if st.pkg != "" {
				parent = st.pkg
			}
			b.edge(parent, iid, EdgeImports)
		}
		return

	case "function_declaration":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			id := funcID(b.path, name)
			node := graph.Node{ID: id, Kind: KindFunction, Name: name, Path: b.path}
			if doc := precedingGoDoc(b, n); doc != "" {
				node.Props = map[string]string{PropDoc: doc}
			}
			b.putSpan(n, node)
			parent := file
			if st.pkg != "" {
				parent = st.pkg
			}
			b.edge(parent, id, EdgeContains)
			body := field(n, "body")
			walkGo(b, body, file, st, id)
			// A name the function declares (parameter, receiver, local) shadows
			// any package constant of that name, so it is not a constant use.
			declared := goDeclaredNames(b, n)
			b.dropListValues(id, PropConstRefs, declared)
			goVarTypes(b, id, n)
			goTypeRefs(b, id, n, st, declared, nameNode)
			return
		}

	case "method_declaration":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			recv := receiverTypeName(b, field(n, "receiver"))
			id := methodID(b.path, recv, name)
			props := map[string]string{"receiver": recv}
			if doc := precedingGoDoc(b, n); doc != "" {
				props[PropDoc] = doc
			}
			b.putSpan(n, graph.Node{
				ID: id, Kind: KindMethod, Name: name, Path: b.path,
				Props: props,
			})
			parent := file
			if st.pkg != "" {
				parent = st.pkg
			}
			b.edge(parent, id, EdgeContains)
			body := field(n, "body")
			walkGo(b, body, file, st, id)
			// A name the function declares (parameter, receiver, local) shadows
			// any package constant of that name, so it is not a constant use.
			declared := goDeclaredNames(b, n)
			b.dropListValues(id, PropConstRefs, declared)
			goVarTypes(b, id, n)
			// The receiver's type is left out: every method would otherwise
			// be listed as a user of its own type.
			goTypeRefs(b, id, n, st, declared, nameNode, field(n, "receiver"))
			return
		}

	case "type_spec":
		nameNode := field(n, "name")
		if nameNode != nil {
			name := b.text(nameNode)
			id := typeID(b.path, name)
			node := graph.Node{ID: id, Kind: KindType, Name: name, Path: b.path}
			// type_spec sits inside type_declaration; look at the declaration for docs.
			decl := n.Parent()
			docNode := n
			if decl != nil && decl.Kind() == "type_declaration" {
				docNode = decl
			}
			if doc := precedingGoDoc(b, docNode); doc != "" {
				node.Props = map[string]string{PropDoc: doc}
			}
			b.putSpan(n, node)
			parent := file
			if st.pkg != "" {
				parent = st.pkg
			}
			b.edge(parent, id, EdgeContains)
			goTypeRefs(b, id, n, st, nil, nameNode)
		}
		// still walk children for nested types if any
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walkGo(b, n.NamedChild(i), file, st, current)
		}
		return

	case "var_spec":
		// A package-level `var x = <expr with a func literal>` (a cobra
		// command and its RunE, a handler var) owns the calls in it.
		if current == "" && goVarSpecFuncLiterals(b, n, file, st) {
			return
		}
		if current == "" {
			goTypeRefs(b, st.pkg, n, st, nil)
		}
		walkGo(b, field(n, "value"), file, st, current)
		return

	case "short_var_declaration", "range_clause":
		// The declared names are not uses; the values are.
		for _, f := range []string{"value", "right"} {
			walkGo(b, field(n, f), file, st, current)
		}
		return

	case "parameter_declaration", "variadic_parameter_declaration":
		return // names and types only, no constant uses

	case "composite_literal":
		// Keys of a struct literal (Opt{status: "y"}) are field names; keys
		// of a map literal are expressions and may be constants.
		typ := field(n, "type")
		isMap := typ != nil && typ.Kind() == "map_type"
		walkGoLiteral(b, field(n, "body"), isMap, file, st, current)
		return

	case "const_spec":
		// Package-level `const X = "..."` (alone or in a block) is a constant.
		if current == "" {
			parent := file
			if st.pkg != "" {
				parent = st.pkg
			}
			goConstSpec(b, n, parent)
			goTypeRefs(b, st.pkg, field(n, "type"), st, nil)
		}
		return

	case "identifier":
		// A name used in code may be a package constant; the index keeps only
		// names that resolve to one constant in the same package. Outside a
		// function (a package-level var or map), the package node owns it.
		if owner := goRefOwner(current, st.pkg); owner != "" && b.text(n) != "_" {
			b.addListProp(owner, PropConstRefs, b.text(n))
		}
		return

	case "selector_expression":
		// pkg.Name may be another package's constant.
		if owner := goRefOwner(current, st.pkg); owner != "" {
			if op, fld := field(n, "operand"), field(n, "field"); op != nil && fld != nil && op.Kind() == "identifier" {
				b.addListProp(owner, PropConstRefs, st.unalias(b.text(op)+"."+b.text(fld)))
				return // the operand is a package or a variable, not a constant
			}
		}

	case "call_expression":
		if current != "" {
			fn := field(n, "function")
			name := st.unalias(calleeName(b, fn))
			if name != "" {
				sid := symbolID(name)
				b.put(graph.Node{ID: sid, Kind: KindSymbol, Name: name})
				b.edge(current, sid, EdgeCalls)
			}
		}
		// walk args for nested calls; the callee name itself is not a constant
		fn := field(n, "function")
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			if fn != nil && c.Id() == fn.Id() && isGoNameExpr(c) {
				continue
			}
			walkGo(b, c, file, st, current)
		}
		return
	}

	for i := uint(0); i < n.NamedChildCount(); i++ {
		walkGo(b, n.NamedChild(i), file, st, current)
	}
}

func receiverTypeName(b *builder, recv *tree_sitter.Node) string {
	if recv == nil {
		return "_"
	}
	var typ string
	walkNamed(recv, func(n *tree_sitter.Node) {
		switch n.Kind() {
		case "type_identifier":
			if typ == "" {
				typ = b.text(n)
			}
		}
	})
	if typ == "" {
		return "_"
	}
	return typ
}

// goConstSpec records the names of a const spec bound to string literals:
// `A = "a"`, `A, B = "a", "b"`, `A T = "a"`.
func goConstSpec(b *builder, n *tree_sitter.Node, parent graph.NodeID) {
	var names []string
	var values []*tree_sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch n.FieldNameForNamedChild(uint32(i)) {
		case "name":
			names = append(names, b.text(c))
		case "value":
			if c.Kind() == "expression_list" {
				for j := uint(0); j < c.NamedChildCount(); j++ {
					values = append(values, c.NamedChild(j))
				}
			} else {
				values = append(values, c)
			}
		}
	}
	if len(names) != len(values) {
		return
	}
	for i, name := range names {
		if v, ok := stringLiteral(b, values[i]); ok {
			b.putConstant(n, parent, name, v)
		}
	}
}

func goRefOwner(current, pkg graph.NodeID) graph.NodeID {
	if current != "" {
		return current
	}
	return pkg
}

// isGoNameExpr reports a bare name or pkg.Name, the callee shapes that hold
// no constant use.
func isGoNameExpr(n *tree_sitter.Node) bool {
	switch n.Kind() {
	case "identifier":
		return true
	case "selector_expression":
		op := field(n, "operand")
		return op != nil && op.Kind() == "identifier"
	}
	return false
}

// goDeclaredNames returns the names a function declares anywhere in it:
// receiver, parameters and named results, var and const specs, := and range
// variables, and type-switch aliases.
func goDeclaredNames(b *builder, fn *tree_sitter.Node) map[string]bool {
	names := map[string]bool{}
	var walk func(*tree_sitter.Node)
	addIdents := func(n *tree_sitter.Node) {
		if n == nil {
			return
		}
		if n.Kind() == "identifier" {
			names[b.text(n)] = true
			return
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil && c.Kind() == "identifier" {
				names[b.text(c)] = true
			}
		}
	}
	walk = func(n *tree_sitter.Node) {
		if n == nil {
			return
		}
		switch n.Kind() {
		case "parameter_declaration", "variadic_parameter_declaration", "var_spec", "const_spec":
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if n.FieldNameForNamedChild(uint32(i)) == "name" {
					names[b.text(n.NamedChild(i))] = true
				}
			}
		case "short_var_declaration", "range_clause":
			addIdents(field(n, "left"))
		case "type_switch_statement":
			addIdents(field(n, "alias"))
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			walk(n.NamedChild(i))
		}
	}
	walk(fn)
	return names
}

// walkGoLiteral walks a literal_value, skipping struct field-name keys.
// Elided inner literals ({...} inside []T{...}) are walked as struct
// literals unless the outer one is a map.
func walkGoLiteral(b *builder, lv *tree_sitter.Node, isMap bool, file graph.NodeID, st *goFile, current graph.NodeID) {
	if lv == nil {
		return
	}
	for i := uint(0); i < lv.NamedChildCount(); i++ {
		c := lv.NamedChild(i)
		elems := []*tree_sitter.Node{c}
		if c.Kind() == "keyed_element" && c.NamedChildCount() == 2 {
			if isMap {
				elems = []*tree_sitter.Node{c.NamedChild(0), c.NamedChild(1)}
			} else {
				elems = []*tree_sitter.Node{c.NamedChild(1)}
			}
		}
		for _, e := range elems {
			if e.Kind() == "literal_element" && e.NamedChildCount() == 1 {
				e = e.NamedChild(0)
			}
			if e.Kind() == "literal_value" {
				walkGoLiteral(b, e, isMap, file, st, current)
			} else {
				walkGo(b, e, file, st, current)
			}
		}
	}
}

// goFile is per-file state for the Go walk.
type goFile struct {
	pkg graph.NodeID
	// aliases maps an import alias to the imported directory's name
	// (synapsegit -> git), so pkg.Name calls and constants resolve the same
	// way with or without the alias.
	aliases map[string]string
}

// unalias rewrites the leading qualifier of pkg.Name when pkg is an import
// alias. A local variable that shadows an alias is rewritten too; that is
// rare and only widens the candidates to the aliased package.
func (st *goFile) unalias(name string) string {
	i := strings.IndexByte(name, '.')
	if i <= 0 {
		return name
	}
	if dir, ok := st.aliases[name[:i]]; ok {
		return dir + name[i:]
	}
	return name
}

// goImportDirName returns the last directory of an import path, skipping a
// major-version suffix (example.com/x/v2 -> x). Call resolution matches a
// qualifier against the defining file's directory, so this is the name an
// alias stands for.
func goImportDirName(spec string) string {
	segs := strings.Split(strings.Trim(spec, "/"), "/")
	for len(segs) > 1 && isGoMajorVersion(segs[len(segs)-1]) {
		segs = segs[:len(segs)-1]
	}
	return segs[len(segs)-1]
}

func isGoMajorVersion(s string) bool {
	if len(s) < 2 || s[0] != 'v' {
		return false
	}
	for _, r := range s[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// goVarSpecFuncLiterals handles a package-level var spec whose value holds a
// func literal. Each named var becomes a function node that owns the calls,
// constant uses and nested func literals in its value, the way a named
// function owns its body:
//
//	var indexCmd = &cobra.Command{RunE: func(...) error { runIndex(); ... }}
//	var handler = func(w http.ResponseWriter, r *http.Request) { ... }
//
// It reports false, and records nothing, when no value holds a func literal
// or names and values don't pair up (var a, b = f()).
func goVarSpecFuncLiterals(b *builder, n *tree_sitter.Node, file graph.NodeID, st *goFile) bool {
	var names, values []*tree_sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		switch n.FieldNameForNamedChild(uint32(i)) {
		case "name":
			names = append(names, c)
		case "value":
			if c.Kind() == "expression_list" {
				for j := uint(0); j < c.NamedChildCount(); j++ {
					values = append(values, c.NamedChild(j))
				}
			} else {
				values = append(values, c)
			}
		}
	}
	if len(names) == 0 || len(names) != len(values) {
		return false
	}
	hasLit := false
	for _, v := range values {
		if containsGoFuncLiteral(v) {
			hasLit = true
			break
		}
	}
	if !hasLit {
		return false
	}
	parent := file
	if st.pkg != "" {
		parent = st.pkg
	}
	for i, nameNode := range names {
		name := b.text(nameNode)
		v := values[i]
		if name == "_" || !containsGoFuncLiteral(v) {
			walkGo(b, v, file, st, "")
			goTypeRefs(b, st.pkg, v, st, nil)
			continue
		}
		id := funcID(b.path, name)
		node := graph.Node{ID: id, Kind: KindFunction, Name: name, Path: b.path,
			Props: map[string]string{PropDeclaredAs: "var"}}
		docNode := n
		if decl := n.Parent(); decl != nil && decl.Kind() == "var_declaration" && decl.NamedChildCount() == 1 {
			docNode = decl
		}
		if doc := precedingGoDoc(b, docNode); doc != "" {
			node.Props[PropDoc] = doc
		}
		b.putSpan(n, node)
		b.edge(parent, id, EdgeContains)
		walkGo(b, v, file, st, id)
		declared := goDeclaredNames(b, v)
		b.dropListValues(id, PropConstRefs, declared)
		goTypeRefs(b, id, v, st, declared)
	}
	return true
}

func containsGoFuncLiteral(n *tree_sitter.Node) bool {
	if n == nil {
		return false
	}
	if n.Kind() == "func_literal" {
		return true
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if containsGoFuncLiteral(n.NamedChild(i)) {
			return true
		}
	}
	return false
}

// goVarTypes records "name:Type" pairs (PropVarTypes) on the function or
// method fn for the receiver, the parameters and the locals whose type is a
// type of the same package: `x T`, `x *T`, `x T[int]`, `var x T`,
// `x := T{...}` and `x := &T{...}`. A call `x.Method()` then resolves to T's
// method. Package-qualified types (`x pkg.T`) are left out: the method's
// package is not known from the name alone.
func goVarTypes(b *builder, id graph.NodeID, fn *tree_sitter.Node) {
	add := func(name *tree_sitter.Node, typ string) {
		if name == nil || typ == "" {
			return
		}
		if n := b.text(name); n != "" && n != "_" {
			b.addListProp(id, PropVarTypes, n+":"+typ)
		}
	}
	addNames := func(n *tree_sitter.Node, typ string) {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if n.FieldNameForNamedChild(uint32(i)) == "name" {
				add(n.NamedChild(i), typ)
			}
		}
	}
	walkNamed(fn, func(n *tree_sitter.Node) {
		switch n.Kind() {
		case "parameter_declaration":
			// A variadic ...T is a slice, not a T, so it is left out.
			addNames(n, goLocalTypeName(b, field(n, "type")))
		case "var_spec":
			if typ := field(n, "type"); typ != nil {
				addNames(n, goLocalTypeName(b, typ))
				return
			}
			if right := field(n, "value"); right != nil {
				goPairTypes(b, n, right, add, true)
			}
		case "short_var_declaration":
			if left, right := field(n, "left"), field(n, "right"); left != nil && right != nil {
				goPairTypes(b, left, right, add, false)
			}
		}
	})
}

// goPairTypes pairs the names on the left of `x, y := a, b` (or a var spec
// without a type) with composite literal values on the right.
func goPairTypes(b *builder, left, right *tree_sitter.Node, add func(*tree_sitter.Node, string), spec bool) {
	var names []*tree_sitter.Node
	for i := uint(0); i < left.NamedChildCount(); i++ {
		if spec && left.FieldNameForNamedChild(uint32(i)) != "name" {
			continue
		}
		if c := left.NamedChild(i); c.Kind() == "identifier" {
			names = append(names, c)
		}
	}
	var values []*tree_sitter.Node
	for i := uint(0); i < right.NamedChildCount(); i++ {
		values = append(values, right.NamedChild(i))
	}
	if right.Kind() != "expression_list" {
		values = []*tree_sitter.Node{right}
	}
	if len(names) != len(values) {
		return
	}
	for i, v := range values {
		if v.Kind() == "unary_expression" && v.NamedChildCount() == 1 && strings.HasPrefix(b.text(v), "&") {
			v = v.NamedChild(0)
		}
		if v.Kind() == "composite_literal" {
			add(names[i], goLocalTypeName(b, field(v, "type")))
		}
	}
}

// goLocalTypeName returns T for the type T, *T or T[...], or "" for any other
// type (pkg.T, []T, map, func, interface).
func goLocalTypeName(b *builder, t *tree_sitter.Node) string {
	if t == nil {
		return ""
	}
	if t.Kind() == "pointer_type" && t.NamedChildCount() == 1 {
		t = t.NamedChild(0)
	}
	if t.Kind() == "generic_type" {
		t = field(t, "type")
		if t == nil {
			return ""
		}
	}
	if t.Kind() == "type_identifier" && !goPredeclaredTypes[b.text(t)] {
		return b.text(t)
	}
	return ""
}

// goPredeclaredTypes have no methods to resolve a call against.
var goPredeclaredTypes = map[string]bool{
	"any": true, "bool": true, "byte": true, "comparable": true,
	"complex64": true, "complex128": true, "error": true,
	"float32": true, "float64": true, "int": true, "int8": true,
	"int16": true, "int32": true, "int64": true, "rune": true,
	"string": true, "uint": true, "uint8": true, "uint16": true,
	"uint32": true, "uint64": true, "uintptr": true,
}

// goTypeRefs records on id (PropTypeRefs) the types that the code under n
// names: field, parameter and result types, embedded types, composite
// literals, type assertions, var types and generic arguments. A bare name
// (T) is a type of the same package; pkg.T is written with the import alias
// rewritten to the directory name, as calls are. Conversions T(x) and
// pkg.T(x) are recorded too, as one-argument calls whose callee is not a
// name the code declares (declared); the index keeps only names that resolve
// to a type. Predeclared types and the code's own type parameters are left
// out. skip is not walked (a method's receiver, a type's own name).
func goTypeRefs(b *builder, id graph.NodeID, n *tree_sitter.Node, st *goFile, declared map[string]bool, skip ...*tree_sitter.Node) {
	if n == nil || id == "" {
		return
	}
	tparams := map[string]bool{}
	walkNamed(n, func(c *tree_sitter.Node) {
		if c.Kind() == "type_parameter_declaration" {
			for i := uint(0); i < c.NamedChildCount(); i++ {
				if c.FieldNameForNamedChild(uint32(i)) == "name" {
					tparams[b.text(c.NamedChild(i))] = true
				}
			}
		}
	})
	add := func(name string) {
		if name == "" || name == "_" || goPredeclaredTypes[name] || tparams[name] {
			return
		}
		b.addListProp(id, PropTypeRefs, name)
	}
	var walk func(*tree_sitter.Node)
	walk = func(c *tree_sitter.Node) {
		if c == nil {
			return
		}
		for _, s := range skip {
			if s != nil && c.Id() == s.Id() {
				return
			}
		}
		switch c.Kind() {
		case "type_identifier":
			add(b.text(c))
			return
		case "qualified_type":
			pkg, name := field(c, "package"), field(c, "name")
			if pkg != nil && name != nil {
				add(st.unalias(b.text(pkg) + "." + b.text(name)))
			}
			return
		case "call_expression":
			// T(x) or pkg.T(x): a conversion when the callee is a type.
			if args := field(c, "arguments"); args != nil && args.NamedChildCount() == 1 {
				switch fn := field(c, "function"); {
				case fn == nil:
				case fn.Kind() == "identifier":
					if name := b.text(fn); !declared[name] && !isCommonGoBuiltin(name) {
						add(name)
					}
				case fn.Kind() == "selector_expression":
					op, fld := field(fn, "operand"), field(fn, "field")
					if op != nil && fld != nil && op.Kind() == "identifier" && !declared[b.text(op)] {
						add(st.unalias(b.text(op) + "." + b.text(fld)))
					}
				}
			}
		}
		for i := uint(0); i < c.NamedChildCount(); i++ {
			walk(c.NamedChild(i))
		}
	}
	walk(n)
}

// isCommonGoBuiltin reports Go's builtin functions, which take one argument
// as conversions do.
func isCommonGoBuiltin(name string) bool {
	switch name {
	case "append", "cap", "clear", "close", "complex", "copy", "delete",
		"imag", "len", "make", "max", "min", "new", "panic", "print",
		"println", "real", "recover":
		return true
	}
	return false
}
