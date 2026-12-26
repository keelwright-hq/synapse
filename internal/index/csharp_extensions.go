package index

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// Calls to C# extension methods: `order.ToModel()` for
// `static OrderModel ToModel(this Order order)`.

// csExtension is one extension method a call may mean and the namespaces of
// the file that declares it.
type csExtension struct {
	method     graph.Node
	namespaces []string
	member     *csWorkspaceMember // nil inside one repository
}

// csReceiver is what the index knows about the type of a call's receiver.
type csReceiver struct {
	typ       string   // type name; "" when unknown
	ancestors []string // names of its base types, at any level
	// closed is true when the type and all its base types are declared in the
	// indexed code, so ancestors is the whole list.
	closed bool
}

// How well a receiver fits the type an extension method extends, best last.
const (
	recvNo      = iota
	recvMaybe   // a type is unknown or comes from a library
	recvAny     // the method extends object or a type parameter
	recvDerived // the method extends a base type of the receiver
	recvSame
)

// csCollections are the library types an array or a collection converts to.
// A recorded variable type drops `[]`, so an `Order[]` reads as an Order.
var csCollections = map[string]bool{
	"IEnumerable": true, "ICollection": true, "IList": true, "IReadOnlyCollection": true,
	"IReadOnlyList": true, "Span": true, "ReadOnlySpan": true, "Memory": true, "ReadOnlyMemory": true,
}

// fits says whether an extension of the type ext can be called on r.
// declared reports whether the indexed code declares a type of that name.
func (r csReceiver) fits(ext string, declared func(string) bool) int {
	if ext == "object" || ext == "dynamic" || isGenericParamName(ext) {
		return recvAny
	}
	if r.typ == "" {
		return recvMaybe
	}
	if r.typ == ext {
		return recvSame
	}
	if containsString(r.ancestors, ext) {
		return recvDerived
	}
	if csCollections[ext] {
		return recvMaybe
	}
	if csFrameworkTypes[r.typ] && !csFrameworkTypes[ext] && ext != "" {
		return recvNo // a Dictionary is no IDistributedCache
	}
	if isCSPredefined(r.typ) || isCSPredefined(ext) || r.closed || declared(ext) {
		return recvNo
	}
	return recvMaybe
}

// csCommonMembers are methods of strings and collections, and LINQ, so
// common that a call on a receiver of unknown type is most likely one of them.
var csCommonMembers = map[string]bool{
	"Add": true, "AddRange": true, "All": true, "Any": true, "Append": true, "Clear": true, "Contains": true,
	"ContainsKey": true, "Count": true, "Equals": true, "First": true, "Insert": true, "Remove": true,
	"Replace": true, "Select": true, "Split": true, "ToArray": true, "ToDictionary": true, "ToList": true,
	"ToString": true, "Trim": true, "TryAdd": true, "TryGetValue": true, "Where": true,
}

// pickExtension returns the extension methods a call with args means, among
// the ones of its name: several only when they are overloads of one method
// that the call fits equally. A method counts when the caller's file imports
// its namespace, the arguments fit and the receiver can be of the type it
// extends. When the receiver's type is not known well enough to say, the
// call links only if one class offers the method and no type in the indexed
// code has a method of that name of its own (hasMember), nor a string or
// collection (csCommonMembers).
//
// A method of the caller's own workspace member (own) wins over the ones of
// other members: services often each declare the same `AddServices`, and
// which members a project references is not known.
func pickExtension(own *csWorkspaceMember, caller graph.Node, cands []csExtension, r csReceiver, argTypes []string, nTypeArgs int, scope *csNameScope, hier *typeHierarchy, declared func(string) bool, hasMember bool) []graph.Node {
	best := recvNo
	var fit []csExtension
	for _, c := range cands {
		if scope.rank(caller.Path, methodReceiver(c.method), c.namespaces) == csRankHidden || c.method.ID == caller.ID {
			continue
		}
		if _, ok := overloadFits(c.method, argTypes, hier); !ok || !typeArgsApply(c.method, nTypeArgs) {
			continue
		}
		switch f := r.fits(c.method.Props[parse.PropExtends], declared); {
		case f == recvNo || f < best:
		case f > best:
			best, fit = f, []csExtension{c}
		default:
			fit = append(fit, c)
		}
	}
	if len(fit) == 0 || (best == recvMaybe || r.typ == "") && (hasMember || csCommonMembers[fit[0].method.Name]) {
		return nil
	}
	var mine []csExtension
	for _, c := range fit {
		if c.member == own {
			mine = append(mine, c)
		}
	}
	if len(mine) > 0 {
		fit = mine
	}
	first := fit[0]
	for _, c := range fit[1:] {
		if c.member != first.member || c.method.Path != first.method.Path || methodReceiver(c.method) != methodReceiver(first.method) {
			return nil
		}
	}
	bestExact := -1
	var out []graph.Node
	for _, c := range fit {
		m := c.method
		switch exact, _ := overloadFits(m, argTypes, hier); {
		case exact > bestExact:
			bestExact, out = exact, []graph.Node{m}
		case exact == bestExact:
			out = append(out, m)
		}
	}
	return out
}

// csExtensionArgs prepends the receiver, whose fit is checked apart, to the
// argument types of a call through it.
func csExtensionArgs(caller graph.Node, args []string, propTypes map[string]map[string][]string, hier *typeHierarchy) (int, []string) {
	n, args := csTypeArgs(args)
	types := make([]string, 0, len(args)+1)
	types = append(types, "?")
	for _, a := range args {
		types = append(types, csArgType(caller, a, propTypes, hier))
	}
	return n, types
}

// csCallReceiver splits the callee of a call through a receiver and returns
// the receiver's type name, "" when unknown. ok is false for a bare call and
// for a call on a type (`Parser.Parse()`), which extensions cannot answer.
func csCallReceiver(caller graph.Node, calleeName string, propTypes map[string]map[string][]string, hier *typeHierarchy) (typ string, ok bool) {
	qualifier, _ := splitCalleeQualifier(calleeName)
	switch {
	case qualifier == "" || qualifier == "base":
		return "", false
	case qualifier == "this":
		return methodReceiver(caller), true
	}
	viaSelf := strings.HasPrefix(qualifier, "this.")
	name := strings.TrimPrefix(qualifier, "this.")
	if strings.Contains(name, ".") {
		return "", true
	}
	switch types := varTypes(caller, name, viaSelf, propTypes, hier); {
	case len(types) == 1:
		return types[0], true
	case len(types) == 0 && !viaSelf && hier.types[name]:
		return "", false
	}
	return "", true
}

// receiver describes the type called name from this hierarchy alone.
func (h *typeHierarchy) receiver(name string) csReceiver {
	r := csReceiver{typ: csPlainType(parse.TypeLeaf(name))}
	r.closed = h.types[r.typ]
	for _, level := range h.ancestors(r.typ) {
		for _, t := range level {
			r.ancestors = append(r.ancestors, t)
			r.closed = r.closed && h.types[t]
		}
	}
	return r
}

// receiver describes a declared type, across workspace members.
func (g *csTypeGraph) receiver(t remoteType) (csReceiver, error) {
	r := csReceiver{typ: t.node.Name, closed: true}
	levels, err := g.levels(t, nil)
	if err != nil {
		return r, err
	}
	known := map[string]bool{}
	all := []remoteType{t}
	for _, level := range levels {
		for _, b := range level {
			known[b.node.Name] = true
			all = append(all, b)
		}
	}
	for _, d := range all {
		for _, p := range g.parts(d) {
			for _, s := range strings.Split(p.node.Props[parse.PropSupertypes], ",") {
				if s = parse.TypeLeaf(strings.TrimSpace(s)); s != "" && !containsString(r.ancestors, s) {
					r.ancestors = append(r.ancestors, s)
					r.closed = r.closed && known[s]
				}
			}
		}
	}
	return r, nil
}
