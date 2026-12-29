package parse

import (
	"path/filepath"
	"sort"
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
	assigned := recordPythonAssigned(b, root, mid)
	recordPythonLocals(b, root, mid, assigned)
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

	case "attribute":
		// `client_mod.DbClient` keeps its qualifier, which says which of
		// several same-named classes is meant.
		if name := pythonDottedType(b, n); name != "" {
			b.addListProp(ownerOr(current, module), PropTypeRefs, name)
			walkPython(b, field(n, "object"), module, current)
			return
		}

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
			for _, t := range pythonBases(b, field(n, "superclasses")) {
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
			// walkPython goes top to bottom, so a method that has a node by now
			// is defined above the call. Its own decorators run before it is.
			if class := pythonClassScope(b, n); class != "" {
				if id := methodID(b.path, class, name); id != current && b.nodes[id].ID != "" {
					b.addListProp(ownerOr(current, module), PropPyClassCalls, name)
				}
			}
		}
		for _, name := range pythonPassedNames(b, n) {
			b.addListProp(ownerOr(current, module), PropMethodGroups, name)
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

// pythonPassedNames returns the arguments of a call that may name a function
// handed over to run later: `send`, `mail.send` and `self.send` in
// `add_task(send, id)`, `Thread(target=mail.send)`. A name whose first part is
// a parameter or variable of a function or lambda around the call is left out;
// `self` and `cls` stand for the class.
func pythonPassedNames(b *builder, call *tree_sitter.Node) []string {
	args := field(call, "arguments")
	if args == nil || args.Kind() != "argument_list" {
		return nil
	}
	var out []string
	for i := uint(0); i < args.NamedChildCount(); i++ {
		a := args.NamedChild(i)
		if a != nil && a.Kind() == "keyword_argument" {
			a = field(a, "value")
		}
		for a != nil && a.Kind() == "parenthesized_expression" {
			a = a.NamedChild(0)
		}
		first := a
		for first != nil && first.Kind() == "attribute" {
			first = field(first, "object")
		}
		if first == nil || first.Kind() != "identifier" {
			continue
		}
		name := strings.Join(strings.Fields(b.text(a)), "")
		if head := b.text(first); head == "self" || head == "cls" {
			if strings.Count(name, ".") != 1 || !pythonOwnMethod(b, call, b.text(field(a, "attribute"))) {
				continue
			}
		} else if pythonLocalName(b, call, head) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// pythonOwnMethod reports that the class around n declares name as a method.
// A property is not one: reading it passes its value.
func pythonOwnMethod(b *builder, n *tree_sitter.Node, name string) bool {
	for n != nil && n.Kind() != "class_definition" {
		n = n.Parent()
	}
	body := field(n, "body")
	if body == nil {
		return false
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		def, property := body.NamedChild(i), false
		if def != nil && def.Kind() == "decorated_definition" {
			for j := uint(0); j < def.NamedChildCount(); j++ {
				if d := def.NamedChild(j); d != nil && d.Kind() == "decorator" {
					property = property || pythonPropertyDecorator(b, d)
				}
			}
			def = field(def, "definition")
		}
		if def != nil && def.Kind() == "function_definition" && b.text(field(def, "name")) == name {
			return !property
		}
	}
	return false
}

// pythonPropertyDecorator reports a decorator whose own name ends in
// "property": property, functools.cached_property, hybrid_property(...).
func pythonPropertyDecorator(b *builder, d *tree_sitter.Node) bool {
	e := d.NamedChild(0)
	if e != nil && e.Kind() == "call" {
		e = field(e, "function")
	}
	if e != nil && e.Kind() == "attribute" {
		e = field(e, "attribute")
	}
	return e != nil && e.Kind() == "identifier" && strings.HasSuffix(b.text(e), "property")
}

// pythonLocalName reports a name that a function, lambda or comprehension
// around n binds: a parameter, a variable, or a function defined inside it.
// A name the function imports is not local, and neither is one bound only by
// a lambda or comprehension that n is not in.
func pythonLocalName(b *builder, n *tree_sitter.Node, name string) bool {
	for p := n.Parent(); p != nil; n, p = p, p.Parent() {
		bound, imports := map[string]bool{}, map[string]bool{}
		switch p.Kind() {
		case "function_definition":
			if body := field(p, "body"); body == nil || !sameNode(n, body) {
				continue // a default value or type hint sees the outer names
			}
			pythonTargets(b, field(p, "parameters"), bound)
			pythonScopeNames(b, field(p, "body"), bound, imports)
		case "lambda":
			if body := field(p, "body"); body == nil || !sameNode(n, body) {
				continue // a default value sees the outer names
			}
			pythonTargets(b, field(p, "parameters"), bound)
			pythonScopeNames(b, field(p, "body"), bound, imports)
		case "list_comprehension", "set_comprehension", "dictionary_comprehension", "generator_expression":
			first := true
			for i := uint(0); i < p.NamedChildCount(); i++ {
				c := p.NamedChild(i)
				if c == nil || c.Kind() != "for_in_clause" {
					continue
				}
				if first && sameNode(n, c) {
					// `[send for send in map(send, xs)]`: what the first loop
					// runs over is read before the loop names exist.
					bound = map[string]bool{}
					break
				}
				first = false
				pythonTargets(b, field(c, "left"), bound)
			}
		}
		if imports[name] {
			return false
		}
		if bound[name] {
			return true
		}
	}
	return false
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

// pythonClassScope returns the class whose names code at n sees directly, or
// "". That is code in the class body, with the decorators and default values
// of its methods, but not a method's body, a lambda, or a comprehension apart
// from its first iterable.
func pythonClassScope(b *builder, n *tree_sitter.Node) string {
	for p := n.Parent(); p != nil; n, p = p, p.Parent() {
		switch p.Kind() {
		case "class_definition":
			if body := field(p, "body"); body != nil && sameNode(n, body) {
				return b.text(field(p, "name"))
			}
		case "function_definition", "lambda":
			if body := field(p, "body"); body != nil && sameNode(n, body) {
				return ""
			}
		case "for_in_clause":
			if right := field(p, "right"); right == nil || !sameNode(n, right) {
				return ""
			}
		case "list_comprehension", "set_comprehension", "dictionary_comprehension", "generator_expression":
			// The first named child is the element, the second the first clause.
			if first := p.NamedChild(1); first == nil || !sameNode(n, first) {
				return ""
			}
		}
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
	for _, binding := range pythonImportBindings(b, n) {
		b.addListProp(parent, PropPyImports, binding)
	}
}

// pythonImportBindings returns the names an import statement binds, in the
// form PropPyImports documents.
func pythonImportBindings(b *builder, n *tree_sitter.Node) []string {
	mod := field(n, "module_name")
	from := ""
	if mod != nil {
		from = strings.Join(strings.Fields(b.text(mod)), "")
	}
	var out []string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		c := n.NamedChild(i)
		if c == nil || (mod != nil && sameNode(c, mod)) {
			continue
		}
		name, alias := "", ""
		switch c.Kind() {
		case "dotted_name":
			name = b.text(c)
		case "aliased_import":
			name, alias = b.text(field(c, "name")), b.text(field(c, "alias"))
		case "wildcard_import":
			name = "*"
		}
		switch {
		case name == "":
		case mod != nil:
			if alias == "" {
				alias = name
			}
			out = append(out, alias+"="+from+":"+name)
		case alias != "":
			out = append(out, alias+"="+name+":")
		default:
			// `import a.b` binds a.
			top, _, _ := strings.Cut(name, ".")
			out = append(out, top+"="+top+":")
		}
	}
	return out
}

// pythonDottedType returns an attribute written as plain names that ends in a
// type name (`client_mod.DbClient`), or "".
func pythonDottedType(b *builder, n *tree_sitter.Node) string {
	last := b.text(field(n, "attribute"))
	if !looksLikeTypeName(last) {
		return ""
	}
	obj := field(n, "object")
	for o := obj; o != nil; o = field(o, "object") {
		switch o.Kind() {
		case "identifier":
			return strings.Join(strings.Fields(b.text(obj)), "") + "." + last
		case "attribute":
		default:
			return ""
		}
	}
	return ""
}

// pythonBases returns the base classes of a superclass list, with the module
// qualifier when one is written.
func pythonBases(b *builder, n *tree_sitter.Node) []string {
	if n == nil {
		return nil
	}
	switch n.Kind() {
	case "identifier":
		if t := b.text(n); looksLikeTypeName(t) {
			return []string{t}
		}
		return nil
	case "attribute":
		if t := pythonDottedType(b, n); t != "" {
			return []string{t}
		}
		if t := b.text(field(n, "attribute")); looksLikeTypeName(t) {
			return []string{t}
		}
		return nil
	case "keyword_argument":
		return nil // metaclass=...
	}
	var out []string
	for i := uint(0); i < n.NamedChildCount(); i++ {
		out = append(out, pythonBases(b, n.NamedChild(i))...)
	}
	return out
}

// isPythonModuleStatement reports an assignment written directly at module
// level, not in a class body or a block.
func isPythonModuleStatement(n *tree_sitter.Node) bool {
	stmt := n.Parent()
	return stmt != nil && stmt.Kind() == "expression_statement" && stmt.Parent() != nil && stmt.Parent().Kind() == "module"
}

// recordPythonAssigned sets PropPyAssigned on the module and returns the
// names in it.
func recordPythonAssigned(b *builder, root *tree_sitter.Node, module graph.NodeID) map[string]bool {
	times := map[string]int{} // how many top-level statements bind the name
	last := map[string]int{}  // the last statement that does
	type value struct {
		text string
		at   int
	}
	values := map[string]value{}
	var order []string
	for i := uint(0); i < root.NamedChildCount(); i++ {
		stmt := root.NamedChild(i)
		if stmt == nil {
			continue
		}
		bound, imports := map[string]bool{}, map[string]bool{}
		if stmt.Kind() == "decorated_definition" {
			stmt = field(stmt, "definition")
		}
		pythonBoundNames(b, stmt, bound, imports)
		for _, names := range []map[string]bool{bound, imports} {
			for name := range names {
				times[name]++
				last[name] = int(i)
			}
		}
		if stmt.Kind() != "expression_statement" {
			continue
		}
		a := stmt.NamedChild(0)
		if a == nil || a.Kind() != "assignment" {
			continue
		}
		left := field(a, "left")
		if left == nil || left.Kind() != "identifier" {
			continue
		}
		if text := pythonAssignedValue(b, field(a, "right")); text != "" {
			name := b.text(left)
			values[name] = value{text, int(i)}
			order = append(order, name)
		}
	}
	// `global register` in a function: it may be set there too.
	walkNamed(root, func(n *tree_sitter.Node) {
		if n.Kind() == "global_statement" {
			for i := uint(0); i < n.NamedChildCount(); i++ {
				times[b.text(n.NamedChild(i))]++
			}
		}
	})
	assigned := map[string]bool{}
	for _, name := range order {
		v := values[name]
		first, _, _ := strings.Cut(strings.TrimSuffix(v.text, "()"), ".")
		// `old = f` above a new `def f` keeps what f was before.
		if times[name] == 1 && last[first] <= v.at {
			b.addListProp(module, PropPyAssigned, name+"="+v.text)
			assigned[name] = true
		}
	}
	return assigned
}

// pythonAssignedValue returns a value in the form PropPyAssigned documents,
// or "" for any other expression.
func pythonAssignedValue(b *builder, n *tree_sitter.Node) string {
	if n == nil {
		return ""
	}
	suffix := ""
	if n.Kind() == "call" {
		n, suffix = field(n, "function"), "()"
	}
	for o := n; o != nil; o = field(o, "object") {
		switch o.Kind() {
		case "identifier":
			value := strings.Join(strings.Fields(b.text(n)), "")
			if suffix != "" && !looksLikeTypeName(strings.TrimLeft(value[strings.LastIndexByte(value, '.')+1:], "_")) {
				return "" // a function's result
			}
			return value + suffix
		case "attribute":
		default:
			return ""
		}
	}
	return ""
}

// recordPythonLocals sets PropPyLocals and PropPyInnerImports on the file's
// functions. It runs after walkPython, which records the names the file
// imports; assigned holds the names of PropPyAssigned.
func recordPythonLocals(b *builder, root *tree_sitter.Node, module graph.NodeID, assigned map[string]bool) {
	imported := map[string]bool{}
	for name := range assigned {
		imported[name] = true
	}
	for _, entry := range strings.Split(b.nodes[module].Props[PropPyImports], ",") {
		if local, _, ok := strings.Cut(entry, "="); ok && local != "*" {
			imported[local] = true
		}
	}
	if len(imported) == 0 {
		return
	}
	setNames := func(id graph.NodeID, prop string, set map[string]bool) {
		names := make([]string, 0, len(set))
		for name := range set {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			b.addListProp(id, prop, name)
		}
	}
	var walk func(n *tree_sitter.Node, outer, outerInner map[string]bool)
	walk = func(n *tree_sitter.Node, outer, outerInner map[string]bool) {
		if n.Kind() == "function_definition" {
			bound, imports := map[string]bool{}, map[string]bool{}
			pythonTargets(b, field(n, "parameters"), bound)
			pythonBoundNames(b, field(n, "body"), bound, imports)
			locals, inner := map[string]bool{}, map[string]bool{}
			for name := range imported {
				// A function that imports the name itself means the import,
				// also with a fallback (`except ImportError: ranker = None`).
				if (outer[name] || bound[name]) && !imports[name] {
					locals[name] = true
				}
				if (assigned[name] || b.nodes[funcID(b.path, name)].ID != "") && (imports[name] || outerInner[name] && !bound[name]) {
					inner[name] = true
				}
			}
			if id := pythonDefinitionID(b, n); id != "" && b.nodes[id].ID != "" {
				setNames(id, PropPyLocals, locals)
				setNames(id, PropPyInnerImports, inner)
			}
			outer, outerInner = locals, inner
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if c := n.NamedChild(i); c != nil {
				walk(c, outer, outerInner)
			}
		}
	}
	walk(root, nil, nil)
}

// pythonBoundNames collects the names a function body binds, and separately
// the ones it imports. Variables of a lambda or comprehension count as the
// function's, because their calls are recorded on it; nested functions and
// classes only bind their own name.
func pythonBoundNames(b *builder, n *tree_sitter.Node, bound, imports map[string]bool) {
	pythonBindings(b, n, bound, imports, true)
}

// pythonScopeNames is pythonBoundNames without the names a lambda or
// comprehension binds for itself. A walrus in a comprehension binds the scope
// around it, one in a lambda does not.
func pythonScopeNames(b *builder, n *tree_sitter.Node, bound, imports map[string]bool) {
	pythonBindings(b, n, bound, imports, false)
}

func pythonBindings(b *builder, n *tree_sitter.Node, bound, imports map[string]bool, inner bool) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "function_definition", "class_definition":
		bound[b.text(field(n, "name"))] = true
		return
	case "import_statement", "import_from_statement":
		for _, entry := range pythonImportBindings(b, n) {
			local, _, _ := strings.Cut(entry, "=")
			imports[local] = true
		}
		return
	case "assignment", "augmented_assignment", "for_statement":
		pythonTargets(b, field(n, "left"), bound)
	case "for_in_clause":
		if inner {
			pythonTargets(b, field(n, "left"), bound)
		}
	case "named_expression":
		pythonTargets(b, field(n, "name"), bound)
	case "lambda":
		if !inner {
			return
		}
		pythonTargets(b, field(n, "parameters"), bound)
	case "as_pattern_target": // with ... as x, except E as x
		pythonTargets(b, n, bound)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		pythonBindings(b, n.NamedChild(i), bound, imports, inner)
	}
}

// pythonTargets adds the names an assignment target or a parameter list
// binds. `obj.attr` and `items[i]` bind no name.
func pythonTargets(b *builder, n *tree_sitter.Node, bound map[string]bool) {
	if n == nil {
		return
	}
	switch n.Kind() {
	case "identifier":
		bound[b.text(n)] = true
	case "default_parameter", "typed_default_parameter":
		pythonTargets(b, field(n, "name"), bound)
	case "parameters", "lambda_parameters", "typed_parameter", "pattern_list", "tuple_pattern", "list_pattern",
		"list_splat_pattern", "dictionary_splat_pattern", "as_pattern_target", "tuple", "list":
		// A typed_parameter's type is a "type" node, which binds nothing.
		for i := uint(0); i < n.NamedChildCount(); i++ {
			pythonTargets(b, n.NamedChild(i), bound)
		}
	}
}
