package index

import (
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// C#-only call resolution: overload choice by argument list, locals typed
// from a factory's return type, and dispatch that respects `new` and
// non-virtual members (ADR-009).

// parseCallArgs reads call_args ("Callee(a;b)" entries) into argument lists
// by callee name.
func parseCallArgs(raw string) map[string][][]string {
	if raw == "" {
		return nil
	}
	out := map[string][][]string{}
	for _, e := range strings.Split(raw, ",") {
		i := strings.IndexByte(e, '(')
		if i <= 0 || !strings.HasSuffix(e, ")") {
			continue
		}
		name, inner := e[:i], e[i+1:len(e)-1]
		args := []string{}
		// "Callee<N>(...)": N explicit type arguments, kept as a leading
		// "<N>" element (see csTypeArgs).
		if j := strings.IndexByte(name, '<'); j > 0 && strings.HasSuffix(name, ">") {
			args = append(args, name[j:])
			name = name[:j]
		}
		if inner != "" {
			args = append(args, strings.Split(inner, ";")...)
		}
		out[name] = append(out[name], args)
	}
	return out
}

// csTypeArgs splits an argument list from parseCallArgs into the number of
// explicit type arguments the call passes and the arguments themselves.
func csTypeArgs(args []string) (int, []string) {
	if len(args) > 0 && strings.HasPrefix(args[0], "<") && strings.HasSuffix(args[0], ">") {
		n, err := strconv.Atoi(args[0][1 : len(args[0])-1])
		if err == nil {
			return n, args[1:]
		}
	}
	return 0, args
}

// typeArgsApply reports whether a call passing n explicit type arguments
// can call method m: a generic method needs n equal to its type-parameter
// count, or n zero when its type arguments can be inferred; a non-generic
// method needs n zero.
func typeArgsApply(m graph.Node, n int) bool {
	raw := m.Props[parse.PropTypeParamCount]
	explicit := strings.HasSuffix(raw, "!")
	count, _ := strconv.Atoi(strings.TrimSuffix(raw, "!"))
	if n == 0 {
		return count == 0 || !explicit
	}
	return count == n
}

// csFactoryMethods are library methods that return an instance of their one
// type argument: `sp.GetRequiredService<IOrders>()` is an IOrders.
var csFactoryMethods = map[string]bool{
	"GetRequiredService": true, "GetService": true,
	"GetRequiredKeyedService": true, "GetKeyedService": true, "Resolve": true,
}

// typeFactoryLocals returns caller with `var x = Factory()` locals added to
// its var_types: the callee must resolve to exactly one method whose return
// type is a single repo type (Task<T> and ValueTask<T> when awaited).
// Entries resolve in source order, so a later factory call through an
// earlier factory-typed local works.
func typeFactoryLocals(caller graph.Node, argLists map[string][][]string, defsByName, implsByName map[string][]graph.Node, propTypes map[string]map[string][]string, hier *typeHierarchy, fileImports []string) graph.Node {
	caller = withVarTypes(caller, lambdaVarTypes(caller, func(callee string) []graph.Node {
		_, member := splitCalleeQualifier(callee)
		if qualifier, _ := splitCalleeQualifier(callee); qualifier == "" || qualifier == "this" {
			return csSelfMethods(caller, defsByName[member], hier)
		}
		m, _ := typedReceiverMatches(caller, callee, defsByName[member], propTypes, hier)
		return m
	}))
	raw := caller.Props[parse.PropVarCalls]
	if raw == "" {
		return caller
	}
	props := make(map[string]string, len(caller.Props))
	for k, v := range caller.Props {
		props[k] = v
	}
	caller.Props = props
	byID := func(nodes []graph.Node, id graph.NodeID) (graph.Node, bool) {
		for _, n := range nodes {
			if n.ID == id {
				return n, true
			}
		}
		return graph.Node{}, false
	}
	for _, entry := range strings.Split(raw, ",") {
		name, callee, ok := strings.Cut(entry, "=")
		if !ok || name == "" || callee == "" {
			continue
		}
		awaited := strings.HasPrefix(callee, "await:")
		callee = strings.TrimPrefix(callee, "await:")
		typeArg := ""
		if i := strings.IndexByte(callee, '<'); i > 0 && strings.HasSuffix(callee, ">") {
			callee, typeArg = callee[:i], callee[i+1:len(callee)-1]
		}
		local := map[string][]string{}
		addVarTypes(local, caller.Props[parse.PropVarTypes])
		if len(local[name]) > 0 {
			continue
		}
		_, member := splitCalleeQualifier(callee)
		var target graph.Node
		found := 0
		passes := argLists[callee]
		if len(passes) == 0 {
			passes = [][]string{nil}
		}
		for _, args := range passes {
			typed := narrowOverloads(caller, defsByName[member], args, propTypes, hier)
			var id graph.NodeID
			if tid, _, ok := pickTypedReceiver(caller, callee, typed, propTypes, hier); ok {
				id = tid
			} else {
				named := narrowOverloads(caller, implsByName[member], args, propTypes, hier)
				if nid, _, ok := pickCalleeTarget(caller, callee, named, fileImports, nil); ok {
					id = nid
				}
			}
			if id == "" {
				continue
			}
			if n, ok := byID(defsByName[member], id); ok && (found == 0 || n.ID != target.ID) {
				target = n
				found++
			}
		}
		var ret string
		switch {
		case found == 1:
			ret = target.Props[parse.PropReturns]
		case found == 0 && typeArg != "" && !awaited && csFactoryMethods[member] && len(defsByName[member]) == 0:
			// A container lookup from a library: the type argument is the type.
			ret = "<0>"
		default:
			continue
		}
		if strings.HasPrefix(ret, "await:") != awaited {
			continue
		}
		ret = strings.TrimPrefix(ret, "await:")
		if ret == "<0>" {
			// The method returns its type argument: `T Get<T>()`.
			ret = typeArg
		}
		if ret == "" || strings.HasPrefix(ret, "<") {
			continue
		}
		v := name + ":" + ret
		if caller.Props[parse.PropVarTypes] != "" {
			v = caller.Props[parse.PropVarTypes] + "," + v
		}
		caller.Props[parse.PropVarTypes] = v
	}
	return caller
}

// withVarTypes returns caller with more var_types entries ("name:Type").
func withVarTypes(caller graph.Node, entries []string) graph.Node {
	if len(entries) == 0 {
		return caller
	}
	props := make(map[string]string, len(caller.Props)+1)
	for k, v := range caller.Props {
		props[k] = v
	}
	if have := props[parse.PropVarTypes]; have != "" {
		entries = append([]string{have}, entries...)
	}
	props[parse.PropVarTypes] = strings.Join(entries, ",")
	caller.Props = props
	return caller
}

// lambdaVarTypes returns var_types entries for the lambda parameters of
// caller that the type argument of the call around them types: h is an
// IHandler in `Run<IHandler>(kind, h => h.Handle())` when every generic
// overload of Run that find returns takes a delegate of its type parameter
// there. A call to a method outside the index gives none.
func lambdaVarTypes(caller graph.Node, find func(callee string) []graph.Node) []string {
	raw := caller.Props[parse.PropLambdaVars]
	if raw == "" {
		return nil
	}
	var out []string
	for _, entry := range strings.Split(raw, ",") {
		name, call, _ := strings.Cut(entry, "=")
		callee, at, ok := strings.Cut(call, ">@")
		callee, typ, ok2 := strings.Cut(callee, "<")
		pos, err := strconv.Atoi(at)
		if name == "" || typ == "" || !ok || !ok2 || err != nil {
			continue
		}
		generic, takes := 0, 0
		for _, m := range find(callee) {
			if typeParamCount(m) != 1 {
				continue
			}
			generic++
			if params := splitParams(methodSig(m)); pos < len(params) && takesTypeParam(params[pos]) {
				takes++
			}
		}
		if generic > 0 && takes == generic {
			out = append(out, name+":"+typ)
		}
	}
	return out
}

// takesTypeParam reports whether a parameter type is a delegate whose first
// argument is a type parameter: `Func<T,Task>`, `Action<T>`.
func takesTypeParam(p string) bool {
	p = csPlainType(p)
	if inner, ok := strings.CutPrefix(p, "Expression<"); ok {
		p = strings.TrimSuffix(inner, ">")
	}
	outer, inner, ok := strings.Cut(p, "<")
	if !ok || outer != "Func" && outer != "Action" && outer != "Predicate" {
		return false
	}
	args := splitParams(strings.TrimSuffix(inner, ">"))
	// `Func<T>` returns its one argument and takes none.
	return len(args) > 0 && isGenericParamName(args[0]) && (outer != "Func" || len(args) > 1)
}

// narrowOverloads keeps, among candidates declared on the same type, the
// overloads the argument list args can call. A type with one candidate is
// kept as is. When several overloads fit, the one with the most exact
// argument matches wins, and those that share the most all stay; when none
// fits (a conversion the index cannot see), the type's candidates stay as
// they were, ambiguous.
// args nil means no argument information: candidates are returned unchanged.
func narrowOverloads(caller graph.Node, candidates []graph.Node, args []string, propTypes map[string]map[string][]string, hier *typeHierarchy) []graph.Node {
	if args == nil || len(candidates) < 2 {
		return candidates
	}
	nTypeArgs, args := csTypeArgs(args)
	groups := map[string][]int{}
	for i, c := range candidates {
		if languageFamily(c.Path) != "cs" {
			continue
		}
		k := methodReceiver(c)
		groups[k] = append(groups[k], i)
	}
	argTypes := make([]string, len(args))
	for i, a := range args {
		argTypes[i] = csArgType(caller, a, propTypes, hier)
	}
	drop := map[int]bool{}
	for k, idx := range groups {
		if len(idx) < 2 {
			continue
		}
		// C# applicability first: `Get<int>(...)` calls only a method with
		// one type parameter, and `Get(...)` none whose type arguments
		// cannot be inferred. When nothing applies, keep them all.
		var applies []int
		for _, i := range idx {
			if typeArgsApply(candidates[i], nTypeArgs) {
				applies = append(applies, i)
			} else {
				drop[i] = true
			}
		}
		if len(applies) == 0 {
			for _, i := range idx {
				delete(drop, i)
			}
			continue
		}
		idx = applies
		groups[k] = idx
		if len(idx) < 2 {
			continue
		}
		keep, bestN := map[int]bool{}, -1
		for _, i := range idx {
			exact, ok := overloadFits(candidates[i], argTypes, hier)
			if !ok || exact < bestN {
				continue
			}
			if exact > bestN {
				keep, bestN = map[int]bool{}, exact
			}
			keep[i] = true
		}
		if len(keep) == 0 {
			continue
		}
		for _, i := range idx {
			if !keep[i] {
				drop[i] = true
			}
		}
	}
	if len(drop) == 0 {
		return candidates
	}
	out := make([]graph.Node, 0, len(candidates)-len(drop))
	for i, c := range candidates {
		if !drop[i] {
			out = append(out, c)
		}
	}
	return out
}

// csArgType turns a call_args entry into a type name: a literal kind, the
// declared type of a variable, a type name, or "?".
func csArgType(caller graph.Node, a string, propTypes map[string]map[string][]string, hier *typeHierarchy) string {
	if !strings.HasPrefix(a, "$") {
		return a
	}
	name, viaSelf := a[1:], false
	if strings.HasPrefix(name, "this.") {
		name, viaSelf = name[len("this."):], true
	}
	name, member, _ := strings.Cut(name, ".")
	if ts := varTypes(caller, name, viaSelf, propTypes, hier); len(ts) == 1 {
		typ := parse.TypeLeaf(ts[0])
		if member != "" { // request.User
			if typ = hier.memberType(typ, member, propTypes); typ == "" {
				return "?"
			}
		}
		if a, ok := csAliases[typ]; ok {
			return a // `String id` is a string
		}
		return typ
	}
	return "?"
}

// overloadsTie reports whether matches are two or more overloads of one
// method on one type (declared in one file) that the call with args fits equally: every one
// accepts the argument types and none matches more of them exactly. Such a
// call links to each of them, marked MatchTiedOverload. args nil (no
// argument information) never ties.
func overloadsTie(caller graph.Node, matches []graph.Node, args []string, propTypes map[string]map[string][]string, hier *typeHierarchy) bool {
	if len(matches) < 2 || args == nil {
		return false
	}
	nTypeArgs, args := csTypeArgs(args)
	argTypes := make([]string, len(args))
	for i, a := range args {
		argTypes[i] = csArgType(caller, a, propTypes, hier)
	}
	// Same-named types in other files or namespaces are not overloads of
	// one method: only methods declared in one file tie.
	recv, name, path, best := methodReceiver(matches[0]), matches[0].Name, matches[0].Path, -1
	for _, m := range matches {
		if languageFamily(m.Path) != "cs" || m.Kind != parse.KindMethod || methodReceiver(m) != recv || m.Name != name || m.Path != path {
			return false
		}
		if !typeArgsApply(m, nTypeArgs) {
			return false
		}
		exact, ok := overloadFits(m, argTypes, hier)
		if !ok || best >= 0 && exact != best {
			return false
		}
		best = exact
	}
	return true
}

// csSelfMethods returns the methods named member that a bare `M()` or
// `this.M()` call inside caller can reach: those declared on the caller's
// type, else on its nearest base type that declares any.
func csSelfMethods(caller graph.Node, candidates []graph.Node, hier *typeHierarchy) []graph.Node {
	return csMethodsOn(methodReceiver(caller), candidates, hier)
}

// csMethodsOn returns the candidates declared on the type named recv, else on
// its nearest base type that declares any.
func csMethodsOn(recv string, candidates []graph.Node, hier *typeHierarchy) []graph.Node {
	if recv == "" {
		return nil
	}
	on := func(owners []string) []graph.Node {
		var out []graph.Node
		for _, c := range candidates {
			if c.Kind == parse.KindMethod && languageFamily(c.Path) == "cs" && containsString(owners, methodReceiver(c)) {
				out = append(out, c)
			}
		}
		return out
	}
	if m := on([]string{recv}); len(m) > 0 {
		return m
	}
	if hier == nil {
		return nil
	}
	for _, level := range hier.ancestors(recv) {
		if m := on(level); len(m) > 0 {
			return m
		}
	}
	return nil
}

// methodGroupTargets returns the methods an argument (`_client.Find`,
// `this.Load`, `Load`, `Parser.Parse`; see parse.PropMethodGroups) passes, and
// the receiver's declared type when it is a value, for dispatch. It returns
// methods only when the receiver's type is known and the name is a method
// there, so a property, field or unknown receiver gives none. Several results
// are overloads of one method.
func methodGroupTargets(caller graph.Node, name string, defsByName map[string][]graph.Node, propTypes map[string]map[string][]string, hier *typeHierarchy) ([]graph.Node, string) {
	qualifier, member := splitCalleeQualifier(name)
	defs := defsByName[member]
	if len(defs) == 0 {
		return nil, ""
	}
	var matches []graph.Node
	recvType := ""
	switch {
	case qualifier == "" || qualifier == "this":
		if len(varTypes(caller, member, true, propTypes, hier)) > 0 {
			return nil, "" // a field or property of the caller's type
		}
		matches = csSelfMethods(caller, defs, hier)
	default:
		viaSelf := strings.HasPrefix(qualifier, "this.")
		recv := strings.TrimPrefix(qualifier, "this.")
		switch types := varTypes(caller, recv, viaSelf, propTypes, hier); {
		case len(types) == 1:
			if len(propTypes[parse.TypeLeaf(types[0])][member]) > 0 {
				return nil, "" // a property that hides a base type's method
			}
			matches, recvType = typedReceiverMatches(caller, name, defs, propTypes, hier)
		case len(types) == 0 && !viaSelf && hier.types[parse.TypeLeaf(recv)]:
			matches = csMethodsOn(parse.TypeLeaf(recv), hier.scope.onTarget(caller.Path, recv, defs), hier) // Parser.Parse
		}
	}
	if len(matches) < 2 {
		return matches, recvType
	}
	// Types that share a name in several files: the caller's own file wins,
	// otherwise which one is meant is unknown.
	var own []graph.Node
	oneFile := true
	for _, m := range matches {
		if m.Path == caller.Path {
			own = append(own, m)
		}
		oneFile = oneFile && m.Path == matches[0].Path
	}
	if len(own) > 0 {
		return own, recvType
	}
	if !oneFile {
		return nil, ""
	}
	return matches, recvType
}

// csArity returns the least and the most arguments m takes, given its
// parameter count; most is -1 for a params method.
func csArity(m graph.Node, params int) (least, most int) {
	ar := m.Props[parse.PropArity]
	if n, ok := strings.CutSuffix(ar, "+"); ok {
		if least, err := strconv.Atoi(n); err == nil {
			return least, -1
		}
	} else if a, b, ok := strings.Cut(ar, "-"); ok {
		x, err1 := strconv.Atoi(a)
		y, err2 := strconv.Atoi(b)
		if err1 == nil && err2 == nil {
			return x, y
		}
	}
	return params, params
}

// takesArgs returns the C# methods a call with this many arguments and type
// arguments can reach; nodes of other languages stay, and nil args (no
// argument information) keep everything.
func takesArgs(methods []graph.Node, args []string) []graph.Node {
	if args == nil {
		return methods
	}
	nTypeArgs, args := csTypeArgs(args)
	var out []graph.Node
	for _, m := range methods {
		if languageFamily(m.Path) == "cs" && m.Kind == parse.KindMethod {
			least, most := csArity(m, len(splitParams(methodSig(m))))
			if len(args) < least || most >= 0 && len(args) > most || !typeArgsApply(m, nTypeArgs) {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}

// csLibraryStructs are .NET value types no other .NET type converts to
// implicitly. A repo type can, with an operator of its own.
var csLibraryStructs = map[string]bool{
	"Guid": true, "DateTime": true, "DateOnly": true, "TimeOnly": true, "TimeSpan": true, "CancellationToken": true,
}

// bareCallable returns the candidates a bare call M() in caller can mean:
// no instance method of a type the caller's does not inherit. `View()` in a
// controller is not the View(Guid id) of another controller.
func bareCallable(caller graph.Node, candidates []graph.Node, hier *typeHierarchy) []graph.Node {
	owner := methodReceiver(caller)
	if caller.Kind == parse.KindType {
		owner = caller.Name // a call in a property, a field or a finalizer
	}
	owners := []string{owner}
	for _, level := range hier.ancestors(owner) {
		owners = append(owners, level...)
	}
	var out []graph.Node
	for _, m := range candidates {
		if m.Kind == parse.KindMethod && !hasModifier(m, "static") && !containsString(owners, methodReceiver(m)) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// callsLibraryBase reports whether the bare call M(args) in caller runs a
// method inherited from a class outside the index rather than the caller's
// own M: `View(model)` in a controller that also declares `View(Guid id)`.
// That takes a base class the index does not hold, and an argument of a known
// type that none of the caller's own methods of the name can take. A type the
// index does not hold may convert to anything, so it says nothing.
func callsLibraryBase(caller graph.Node, candidates []graph.Node, args []string, propTypes map[string]map[string][]string, hier *typeHierarchy) bool {
	if args == nil || !hier.hasLibraryBase(methodReceiver(caller)) {
		return false
	}
	own := csSelfMethods(caller, candidates, hier)
	_, args = csTypeArgs(args)
	for _, m := range own {
		params, misfit := splitParams(methodSig(m)), false
		for i, a := range args {
			at := csArgType(caller, a, propTypes, hier)
			known := isCSPredefined(at) && at != "dynamic" || hier.types[at] && !hier.converts[at]
			if i < len(params) && known && csLibraryStructs[params[i]] {
				misfit = true
			}
		}
		if !misfit {
			return false
		}
	}
	return len(own) > 0
}

// hasLibraryBase reports whether the type named name has a base class, at any
// level, that the index holds no declaration of. An interface (IName) brings
// no method a bare call could run.
func (h *typeHierarchy) hasLibraryBase(name string) bool {
	for _, level := range h.ancestors(name) {
		for _, t := range level {
			isInterface := len(t) > 1 && t[0] == 'I' && unicode.IsUpper(rune(t[1]))
			if !h.types[t] && !isInterface {
				return true
			}
		}
	}
	return false
}

// overloadFits reports whether method m accepts argTypes, and how well: the
// more arguments match a parameter type exactly the better, and among equals
// a method that surely takes them all beats one that only may.
func overloadFits(m graph.Node, argTypes []string, hier *typeHierarchy) (int, bool) {
	params := splitParams(methodSig(m))
	lo, hi := csArity(m, len(params))
	variadic := hi < 0
	if len(argTypes) < lo || hi >= 0 && len(argTypes) > hi {
		return 0, false
	}
	score, sure := 0, len(argTypes) > 0
	for i, at := range argTypes {
		var p string
		switch {
		case variadic && i >= len(params)-1:
			// The params array, expanded: each argument is an element. An
			// array passed whole has its element type as its recorded type
			// (var_types drop `[]`), so it is matched the same way.
			if len(params) == 0 {
				return 0, false
			}
			p = strings.TrimSuffix(params[len(params)-1], "[]")
			if at == parse.ArgSequence && len(argTypes) == len(params) {
				sure = false
				continue // passed whole
			}
		case i < len(params):
			p = params[i]
		default:
			return 0, false
		}
		fit, ok := argFits(at, p, hier)
		if !ok {
			return 0, false
		}
		sure = sure && fit >= fitSure
		if fit == fitExact {
			score += 2
		}
	}
	if sure {
		score++
	}
	return score, true
}

// splitParams splits "(a,Dictionary<string,int>,c)" at top-level commas.
func splitParams(sig string) []string {
	sig = strings.TrimSuffix(strings.TrimPrefix(sig, "("), ")")
	if sig == "" {
		return nil
	}
	var out []string
	depth, start := 0, 0
	for i, r := range sig {
		switch r {
		case '<', '(', '[':
			depth++
		case '>', ')', ']':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, sig[start:i])
				start = i + 1
			}
		}
	}
	return append(out, sig[start:])
}

var csAliases = map[string]string{
	"Int32": "int", "Int64": "long", "Int16": "short", "Byte": "byte", "SByte": "sbyte",
	"UInt32": "uint", "UInt64": "ulong", "UInt16": "ushort", "Single": "float",
	"Double": "double", "Decimal": "decimal", "Boolean": "bool", "Char": "char",
	"String": "string", "Object": "object",
}

// csNumericTo lists the parameter types each numeric argument kind converts
// to implicitly (an int literal also fits the smaller integer types).
var csNumericTo = map[string][]string{
	"int":     {"int", "long", "float", "double", "decimal", "short", "byte", "sbyte", "ushort", "uint", "ulong", "nint", "nuint"},
	"long":    {"long", "float", "double", "decimal"},
	"uint":    {"uint", "long", "ulong", "float", "double", "decimal"},
	"ulong":   {"ulong", "float", "double", "decimal"},
	"float":   {"float", "double"},
	"double":  {"double"},
	"decimal": {"decimal"},
	"char":    {"char", "ushort", "int", "uint", "long", "ulong", "float", "double", "decimal"},
}

func isCSPredefined(t string) bool {
	switch t {
	case "int", "long", "short", "byte", "sbyte", "uint", "ulong", "ushort", "nint", "nuint",
		"float", "double", "decimal", "bool", "char", "string", "object", "dynamic":
		return true
	}
	return false
}

// How well an argument fits a parameter.
const (
	fitMaybe = iota // the index cannot tell, or the parameter is an object
	fitSure         // an implicit conversion the index knows, or a type parameter
	fitExact        // the same type
)

// argFits reports whether an argument of type at can be passed to a
// parameter of type p, and how well. Unknown arguments fit anything.
func argFits(at, p string, hier *typeHierarchy) (fit int, ok bool) {
	if hier.all != nil {
		hier = hier.all
	}
	nullable := strings.HasSuffix(p, "?")
	p = strings.TrimSuffix(p, "?")
	outer := p
	if i := strings.IndexByte(outer, '<'); i >= 0 {
		outer = outer[:i]
	}
	if i := strings.LastIndexByte(outer, '.'); i >= 0 {
		outer = outer[i+1:]
	}
	if a, ok := csAliases[outer]; ok {
		outer = a
	}
	if at == "?" {
		return fitMaybe, true
	}
	if outer == "object" || outer == "dynamic" {
		return fitMaybe, true
	}
	if isGenericParamName(outer) && !strings.HasSuffix(p, "[]") {
		if at != "null" && (isCSPredefined(at) || hier.types[at]) {
			return fitSure, true
		}
		return fitMaybe, true // a list may fit `IEnumerable<T>` better
	}
	if at == parse.ArgSequence {
		// A library type may be a sequence; a repo type is taken not to be.
		return fitMaybe, strings.HasSuffix(p, "[]") || !isCSPredefined(outer) && !hier.types[outer]
	}
	if strings.HasSuffix(p, "[]") {
		// Arrays: only an unknown, null or same-named array argument.
		return fitMaybe, at == "null"
	}
	valueType := isCSPredefined(outer) && outer != "string" && outer != "object" && outer != "dynamic"
	switch at {
	case "null":
		return fitMaybe, nullable || !valueType
	case "string":
		if outer == "string" {
			return fitExact, true
		}
		return fitMaybe, !isCSPredefined(outer) && !hier.types[outer]
	case "bool":
		return fitExact, outer == "bool"
	}
	if to, ok := csNumericTo[at]; ok {
		if outer == at {
			return fitExact, true
		}
		return fitSure, containsString(to, outer)
	}
	// A named type.
	if outer == at {
		return fitExact, true
	}
	if isCSPredefined(outer) {
		return fitMaybe, false
	}
	for _, level := range hier.ancestors(at) {
		if containsString(level, outer) {
			return fitSure, true
		}
	}
	if hier.types[outer] {
		// A repo type the argument's type does not inherit.
		return fitMaybe, false
	}
	// A library type (IEnumerable<T>, IDisposable). It does not fit a type
	// whose whole ancestry is indexed; otherwise it is unknown, so it fits.
	return fitMaybe, csImplicitBases[outer] || hier.converts[at] || !hier.closed(at)
}

// csImplicitBases are library types that a declared type (an enum, struct,
// record or delegate) has as a base without naming it.
var csImplicitBases = map[string]bool{
	"Enum": true, "ValueType": true, "IEquatable": true, "IComparable": true, "IFormattable": true,
	"ISpanFormattable": true, "IConvertible": true, "Delegate": true, "MulticastDelegate": true,
}

// isGenericParamName reports a name that reads like a type parameter: T,
// TEntity, TKey.
func isGenericParamName(s string) bool {
	r := []rune(s)
	if len(r) == 1 {
		return unicode.IsUpper(r[0])
	}
	return len(r) > 1 && r[0] == 'T' && unicode.IsUpper(r[1])
}

// maxDispatchTargets caps the overrides one call links to. A call through a
// hub type (a generic repository interface with dozens of implementations)
// says little about any one of them, so above the cap it links to none.
const maxDispatchTargets = 16

func hasModifier(n graph.Node, m string) bool {
	return containsString(strings.Split(n.Props[parse.PropModifiers], ","), m)
}

// dispatchTargets returns the methods a C# call through a value declared as
// recv may run besides target, walking the types that inherit recv.
//
// Through a class, target must be abstract, virtual or override, and below
// it only an `override` keeps the slot: a `new`, plain or `new virtual`
// member hides it for that type and everything under it. Through an
// interface, the first class on each path that declares the method
// implements it, whatever its modifiers; below that the class rules apply,
// and a type that lists the interface again re-implements it.
//
// A type's member is the method of target's name with target's parameter
// list (nullable markers ignored), or the only method of that name when no
// parameter list matches (a generic interface method implemented with a
// concrete type argument). Implementations in test files count only for
// callers in test files: production code does not run a test double.
func dispatchTargets(caller, target graph.Node, recv string, candidates []graph.Node, hier *typeHierarchy) []graph.NodeID {
	recvIface := hier.ifaces[recv]
	if !recvIface {
		if !hasModifier(target, "abstract") && !hasModifier(target, "virtual") && !hasModifier(target, "override") || hasModifier(target, "sealed") {
			return nil
		}
	}
	fam := languageFamily(target.Path)
	sig := strings.ReplaceAll(methodSig(target), "?", "")
	callerIsTest := parse.IsTestPath(caller.Path)
	members := func(sub string) []graph.Node {
		var named, exact []graph.Node
		for _, c := range candidates {
			if c.Kind != parse.KindMethod || c.ID == target.ID || languageFamily(c.Path) != fam || methodReceiver(c) != sub {
				continue
			}
			if !callerIsTest && parse.IsTestPath(c.Path) {
				continue
			}
			named = append(named, c)
			if strings.ReplaceAll(methodSig(c), "?", "") == sig {
				exact = append(exact, c)
			}
		}
		if len(exact) > 0 {
			return exact
		}
		if len(named) == 1 {
			return named
		}
		return nil
	}
	const (
		open    = iota // interface slot not implemented on this path yet
		slot           // a class implements it; only overrides continue
		blocked        // hidden on this path
	)
	var out []graph.NodeID
	added := map[graph.NodeID]bool{}
	// best holds the least blocked state each type was reached in. A type
	// reached again in a less blocked state (an interface diamond where one
	// path hides the member and another does not) is walked again, so the
	// result does not depend on which path is visited first.
	best := map[string]int{recv: -1}
	var walk func(t string, st int)
	walk = func(t string, st int) {
		subs := append([]string(nil), hier.subs[t]...)
		sort.Strings(subs)
		for _, c := range subs {
			if b, ok := best[c]; ok && b <= st {
				continue
			}
			best[c] = st
			cst := st
			if recvIface && containsString(hier.supers[c], recv) {
				cst = open
			}
			if ms := members(c); len(ms) > 0 {
				override, hides, sealed := false, false, false
				for _, m := range ms {
					override = override || hasModifier(m, "override")
					hides = hides || hasModifier(m, "new")
					sealed = sealed || hasModifier(m, "sealed")
				}
				add := false
				switch {
				case cst == open && hier.ifaces[c]:
					// A derived interface redeclaring the member: `new` hides it.
					add = !hides
				case cst == open:
					add = true
					cst = slot
				case cst == slot && override:
					add = true
				case cst == slot:
					cst = blocked
				}
				if add {
					for _, m := range ms {
						if !added[m.ID] {
							added[m.ID] = true
							out = append(out, m.ID)
						}
					}
					if sealed {
						cst = blocked
					}
				}
			}
			walk(c, cst)
		}
	}
	start := slot
	if recvIface {
		start = open
	}
	walk(recv, start)
	if len(out) > maxDispatchTargets {
		return nil
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
