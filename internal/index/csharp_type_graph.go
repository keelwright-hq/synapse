package index

import (
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// csTypeGraph walks C# base lists between type declarations, through the
// inherits edges the index has resolved. Unlike typeHierarchy it keeps
// same-named types apart and crosses workspace members (through the overlay).
type csTypeGraph struct {
	members []*csWorkspaceMember
	overlay graph.Store // nil for a single repository
	byURI   map[string]remoteType
	byID    map[*csWorkspaceMember]map[graph.NodeID]graph.Node
	bases   map[csTypeKey][]remoteType
	above   map[csTypeKey][][]remoteType // levels without a filter
	// impls lists, per interface method, what implements it, in any member.
	// linkWorkspaceInterfaceMembers fills it.
	impls map[csTypeKey][]implementation
}

// implementation is a method that implements an interface method, and the
// type it does so for: the type that declares the method, or one that
// inherits it.
type implementation struct {
	memberMethod
	by remoteType
}

type csTypeKey struct {
	member *csWorkspaceMember
	id     graph.NodeID
}

func (t remoteType) key() csTypeKey { return csTypeKey{t.member, t.node.ID} }

func newCSTypeGraph(members []*csWorkspaceMember, overlay graph.Store) *csTypeGraph {
	g := &csTypeGraph{members: members, overlay: overlay,
		byURI: map[string]remoteType{},
		byID:  map[*csWorkspaceMember]map[graph.NodeID]graph.Node{},
		bases: map[csTypeKey][]remoteType{},
		above: map[csTypeKey][][]remoteType{},
		impls: map[csTypeKey][]implementation{},
	}
	for _, cm := range members {
		ids := map[graph.NodeID]graph.Node{}
		for _, decls := range cm.types {
			for _, n := range decls {
				ids[n.ID] = n
				if u := n.Props[uri.PropKey]; u != "" {
					g.byURI[u] = remoteType{member: cm, node: n}
				}
			}
		}
		g.byID[cm] = ids
	}
	return g
}

// parts returns every declaration of a partial type: the ones in t's member
// that share its name and namespace. Any other type is its own only part.
func (g *csTypeGraph) parts(t remoteType) []remoteType {
	if !hasModifier(t.node, "partial") {
		return []remoteType{t}
	}
	var out []remoteType
	own := t.member.namespaces[t.node.Path]
	for _, d := range t.member.types[t.node.Name] {
		same := d.ID == t.node.ID || len(own) == 0 && len(t.member.namespaces[d.Path]) == 0
		for _, ns := range t.member.namespaces[d.Path] {
			same = same || containsString(own, ns)
		}
		if same && (d.ID == t.node.ID || hasModifier(d, "partial")) {
			out = append(out, remoteType{member: t.member, node: d})
		}
	}
	return out
}

// basesOf returns the indexed types t lists as bases, on any of its parts.
func (g *csTypeGraph) basesOf(t remoteType) ([]remoteType, error) {
	if b, ok := g.bases[t.key()]; ok {
		return b, nil
	}
	var out []remoteType
	seen := map[csTypeKey]bool{t.key(): true}
	add := func(b remoteType) {
		if !seen[b.key()] {
			seen[b.key()] = true
			out = append(out, b)
		}
	}
	for _, p := range g.parts(t) {
		edges, err := t.member.Store.OutEdges(p.node.ID, parse.EdgeInherits)
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			if n, ok := g.byID[t.member][e.To]; ok {
				add(remoteType{member: t.member, node: n})
			}
		}
		u := p.node.Props[uri.PropKey]
		if g.overlay == nil || u == "" {
			continue
		}
		edges, err = g.overlay.OutEdges(graph.NodeID(u), parse.EdgeInherits)
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			if b, ok := g.byURI[string(e.To)]; ok {
				add(b)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].member != out[j].member {
			return out[i].member.Name < out[j].member.Name
		}
		return out[i].node.ID < out[j].node.ID
	})
	g.bases[t.key()] = out
	return out, nil
}

// levels returns the base types of t level by level, nearest first, each
// type once. keep, when set, limits the walk to the types it accepts.
func (g *csTypeGraph) levels(t remoteType, keep func(remoteType) bool) ([][]remoteType, error) {
	if out, ok := g.above[t.key()]; ok && keep == nil {
		return out, nil
	}
	seen := map[csTypeKey]bool{t.key(): true}
	var out [][]remoteType
	for cur := []remoteType{t}; len(cur) > 0; {
		var next []remoteType
		for _, c := range cur {
			bases, err := g.basesOf(c)
			if err != nil {
				return nil, err
			}
			for _, b := range bases {
				if !seen[b.key()] && (keep == nil || keep(b)) {
					seen[b.key()] = true
					next = append(next, b)
				}
			}
		}
		if len(next) > 0 {
			out = append(out, next)
		}
		cur = next
	}
	if keep == nil {
		g.above[t.key()] = out
	}
	return out, nil
}

// methodsOn returns the methods declared on t, on any of its parts; name ""
// means all of them.
func (g *csTypeGraph) methodsOn(t remoteType, name string) []graph.Node {
	files := map[string]bool{}
	for _, p := range g.parts(t) {
		files[p.node.Path] = true
	}
	var out []graph.Node
	for _, m := range t.member.methods[t.node.Name] {
		if files[m.Path] && (name == "" || m.Name == name) {
			out = append(out, m)
		}
	}
	return out
}

// memberMethod is a method and the type that declares it.
type memberMethod struct {
	owner  remoteType
	method graph.Node
}

// lookup returns the methods called name that calls with these argument
// lists reach on a value of type t: for each list, the ones on the nearest
// type, from t up its base types, that has a method taking that many
// arguments. tied marks the methods of a list that several overloads fit
// equally well. Without argument lists every method on the nearest type
// that has the name counts.
func (g *csTypeGraph) lookup(caller graph.Node, t remoteType, name string, argLists [][]string, cm *csWorkspaceMember) (found []memberMethod, tied map[csTypeKey]bool, err error) {
	levels, err := g.levels(t, nil)
	if err != nil {
		return nil, nil, err
	}
	if len(argLists) == 0 {
		argLists = [][]string{nil}
	}
	tied = map[csTypeKey]bool{}
	seen := map[csTypeKey]bool{}
	for _, args := range argLists {
		for _, level := range append([][]remoteType{{t}}, levels...) {
			var here []memberMethod
			for _, b := range level {
				for _, m := range narrowOverloads(caller, takesArgs(g.methodsOn(b, name), args), args, cm.propTypes, cm.hier) {
					here = append(here, memberMethod{b, m})
				}
			}
			if len(here) == 0 {
				continue
			}
			if args != nil && len(level) > 1 {
				here = bestFitting(caller, here, args, cm)
			}
			for _, m := range here {
				k := csTypeKey{m.owner.member, m.method.ID}
				if !seen[k] {
					seen[k] = true
					found = append(found, m)
					tied[k] = args != nil && len(here) > 1
				} else if len(here) == 1 {
					tied[k] = false
				}
			}
			break
		}
	}
	return found, tied, nil
}

// staticCall returns the static methods `name.method(...)` in caller reaches
// when name is a type, and that type. A name that is also a variable or a
// property of the caller is the caller's to settle before.
func (g *csTypeGraph) staticCall(caller graph.Node, name, method string, argLists [][]string, cm *csWorkspaceMember, resolve func(*csWorkspaceMember, string, string) (remoteType, bool)) (t remoteType, found []memberMethod, tied map[csTypeKey]bool, err error) {
	if len(varTypes(caller, name, false, cm.propTypes, cm.hier)) > 0 {
		return remoteType{}, nil, nil, nil
	}
	t, ok := resolve(cm, caller.Path, name)
	if !ok && cm.owns(caller.Path, name) {
		t, ok = cm.declaredType(caller.Path, name)
	}
	if !ok {
		return remoteType{}, nil, nil, nil
	}
	all, tied, err := g.lookup(caller, t, method, argLists, cm)
	if err != nil {
		return remoteType{}, nil, nil, err
	}
	for _, m := range all {
		if hasModifier(m.method, "static") {
			found = append(found, m)
		}
	}
	return t, found, tied, nil
}

// bestFitting keeps the methods with the most exact argument matches. It
// compares the methods of several base types on one level, which
// narrowOverloads looks at one type at a time.
func bestFitting(caller graph.Node, methods []memberMethod, args []string, cm *csWorkspaceMember) []memberMethod {
	_, args = csTypeArgs(args)
	argTypes := make([]string, len(args))
	for i, a := range args {
		argTypes[i] = csArgType(caller, a, cm.propTypes, cm.hier)
	}
	var out []memberMethod
	best := -1
	for _, m := range methods {
		exact, ok := overloadFits(m.method, argTypes, cm.hier)
		if !ok || exact < best {
			continue
		}
		if exact > best {
			out, best = nil, exact
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		return methods
	}
	return out
}

// remoteImplementations returns the methods a call to the interface method
// target can run on a value declared as the interface recv, when the type that
// implements it is in another member than recv. The ones in recv's own member
// are linked with the call itself. Like dispatchTargets it gives none above
// maxDispatchTargets, counted over all members, and no test double to a
// caller outside the tests.
func (g *csTypeGraph) remoteImplementations(caller graph.Node, recv remoteType, target memberMethod) ([]graph.Node, error) {
	callerIsTest := parse.IsTestPath(caller.Path)
	seen := map[csTypeKey]bool{}
	var out []graph.Node
	for _, impl := range g.impls[csTypeKey{target.owner.member, target.method.ID}] {
		k := csTypeKey{impl.owner.member, impl.method.ID}
		if seen[k] || !callerIsTest && parse.IsTestPath(impl.method.Path) {
			continue
		}
		is, err := g.inherits(impl.by, recv)
		if err != nil {
			return nil, err
		}
		if !is {
			continue
		}
		seen[k] = true
		if impl.by.member != recv.member {
			out = append(out, impl.method)
		}
	}
	if len(seen) > maxDispatchTargets {
		return nil, nil
	}
	return out, nil
}

// inherits reports whether base is among the base types of t, at any level.
func (g *csTypeGraph) inherits(t, base remoteType) (bool, error) {
	levels, err := g.levels(t, nil)
	if err != nil {
		return false, err
	}
	for _, level := range levels {
		for _, b := range level {
			if b.key() == base.key() {
				return true, nil
			}
		}
	}
	return false, nil
}

func isCSInterface(t remoteType) bool { return t.node.Props[parse.PropTypeKind] == "interface" }

// eachImplementation calls visit for every method that implements an
// interface method, following C#: a type implements the interfaces in its
// own base list (and the interfaces those extend) with its own methods, else
// with the nearest base class's. A type that only inherits an interface from
// a base class implements it with its overrides.
func (g *csTypeGraph) eachImplementation(visit func(impl implementation, iface memberMethod) error) error {
	for _, cm := range g.members {
		names := make([]string, 0, len(cm.types))
		for name := range cm.types {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			for _, n := range cm.types[name] {
				t := remoteType{member: cm, node: n}
				if isCSInterface(t) || g.parts(t)[0].node.ID != n.ID {
					continue
				}
				if err := g.implementationsBy(t, visit); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (g *csTypeGraph) implementationsBy(t remoteType, visit func(impl implementation, iface memberMethod) error) error {
	listed, err := g.levels(t, isCSInterface)
	if err != nil || len(listed) == 0 && len(g.methodsOn(t, "")) == 0 {
		return err
	}
	classes, err := g.levels(t, func(b remoteType) bool { return !isCSInterface(b) })
	if err != nil {
		return err
	}
	// A type and then its base classes, nearest first.
	chain := []remoteType{t}
	for _, level := range classes {
		chain = append(chain, level...)
	}
	done := map[csTypeKey]bool{}
	for _, level := range listed {
		for _, i := range level {
			done[i.key()] = true
			for _, want := range g.methodsOn(i, "") {
				for _, c := range chain {
					found := implementing(g.methodsOn(c, want.Name), want, g.methodsOn(i, want.Name))
					if found == nil {
						continue
					}
					if err := visit(implementation{memberMethod{c, *found}, t}, memberMethod{i, want}); err != nil {
						return err
					}
					break
				}
			}
		}
	}
	for _, c := range chain[1:] {
		inherited, err := g.levels(c, isCSInterface)
		if err != nil {
			return err
		}
		for _, level := range inherited {
			for _, i := range level {
				if done[i.key()] {
					continue
				}
				done[i.key()] = true
				for _, want := range g.methodsOn(i, "") {
					var overrides []graph.Node
					for _, m := range g.methodsOn(t, want.Name) {
						if hasModifier(m, "override") {
							overrides = append(overrides, m)
						}
					}
					if found := implementing(overrides, want, g.methodsOn(i, want.Name)); found != nil {
						if err := visit(implementation{memberMethod{t, *found}, t}, memberMethod{i, want}); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}

// implementing picks, among a type's methods of one name, the one that
// implements the interface method want: the same number of parameters and of
// type parameters, and parameter types that match, where a type parameter
// (T, TId) matches any type. The one with the most identical types wins; a
// tie gives none. When no parameter list matches (a type written through a
// using alias), the only method with that shape counts if the interface has
// only one too; overloads are the interface's methods of that name.
func implementing(methods []graph.Node, want graph.Node, overloads []graph.Node) *graph.Node {
	shaped := func(ms []graph.Node) []graph.Node {
		var out []graph.Node
		for _, m := range ms {
			if len(splitParams(methodSig(m))) == len(splitParams(methodSig(want))) && typeParamCount(m) == typeParamCount(want) {
				out = append(out, m)
			}
		}
		return out
	}
	methods = shaped(methods)
	best, bestExact, tie := -1, -1, false
	for i, m := range methods {
		exact, ok := sameParams(m, want)
		switch {
		case !ok:
		case exact > bestExact:
			best, bestExact, tie = i, exact, false
		case exact == bestExact:
			tie = true
		}
	}
	if best >= 0 && !tie {
		return &methods[best]
	}
	if best < 0 && len(methods) == 1 && len(shaped(overloads)) == 1 {
		return &methods[0]
	}
	return nil
}

func typeParamCount(m graph.Node) int {
	n, _ := strconv.Atoi(strings.TrimSuffix(m.Props[parse.PropTypeParamCount], "!"))
	return n
}

// sameParams reports whether two parameter lists of one length can be the
// same method's, and how many of the types are written the same.
func sameParams(a, b graph.Node) (int, bool) {
	pa, pb := splitParams(methodSig(a)), splitParams(methodSig(b))
	exact := 0
	for i := range pa {
		x, y := csPlainType(pa[i]), csPlainType(pb[i])
		if x == y {
			exact++
		} else if !unifiable(x, y) {
			return 0, false
		}
	}
	return exact, true
}

// csPlainType drops nullable markers, namespaces and spaces from a type and
// writes the predefined types by keyword: `System.String?` is `string`.
func csPlainType(t string) string {
	var sb strings.Builder
	word := ""
	flush := func() {
		if a, ok := csAliases[word]; ok {
			word = a
		}
		sb.WriteString(word)
		word = ""
	}
	for _, r := range t {
		switch {
		case r == '.':
			word = "" // a namespace or outer type
		case r == '?' || r == ' ':
		case strings.ContainsRune("<>,[]()", r):
			flush()
			sb.WriteRune(r)
		default:
			word += string(r)
		}
	}
	flush()
	return sb.String()
}

// unifiable reports whether two plain types can be the same once type
// parameters are filled in: `IEnumerable<T>` and `IEnumerable<Order>`.
func unifiable(x, y string) bool {
	if x == y || isGenericParamName(x) || isGenericParamName(y) {
		return true
	}
	if xa, ok := strings.CutSuffix(x, "[]"); ok {
		ya, ok := strings.CutSuffix(y, "[]")
		return ok && unifiable(xa, ya)
	}
	xo, xi, ok1 := strings.Cut(x, "<")
	yo, yi, ok2 := strings.Cut(y, "<")
	if !ok1 || !ok2 || xo != yo {
		return false
	}
	xs, ys := splitParams(strings.TrimSuffix(xi, ">")), splitParams(strings.TrimSuffix(yi, ">"))
	if len(xs) != len(ys) {
		return false
	}
	for i := range xs {
		if !unifiable(xs[i], ys[i]) {
			return false
		}
	}
	return true
}

// resolveInterfaceMembers links each C# method in the store to the interface
// methods it implements, and drops links that no longer hold.
func (idx *Indexer) resolveInterfaceMembers() error {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	cm, err := loadCSWorkspaceMember(WorkspaceMember{Store: idx.store})
	if err != nil || len(cm.types) == 0 && len(cm.methods) == 0 {
		return err
	}
	type pair struct{ from, to graph.NodeID }
	want := map[pair]bool{}
	err = newCSTypeGraph([]*csWorkspaceMember{cm}, nil).eachImplementation(func(impl implementation, iface memberMethod) error {
		p := pair{impl.method.ID, iface.method.ID}
		if want[p] {
			return nil
		}
		want[p] = true
		return idx.store.PutEdge(graph.Edge{From: p.from, To: p.to, Type: parse.EdgeImplements, Props: interfaceMemberProps()})
	})
	if err != nil {
		return err
	}
	for _, methods := range cm.methods {
		for _, m := range methods {
			edges, err := idx.store.OutEdges(m.ID, parse.EdgeImplements)
			if err != nil {
				return err
			}
			for _, e := range edges {
				if e.Props[parse.PropMatch] != parse.MatchInterfaceMember || want[pair{e.From, e.To}] {
					continue
				}
				if err := idx.store.DeleteEdge(e.From, e.To, e.Type); err != nil && !errors.Is(err, graph.ErrNotFound) {
					return err
				}
			}
		}
	}
	return nil
}

func interfaceMemberProps() map[string]string {
	return map[string]string{parse.PropProvenance: parse.ProvenanceInferred, parse.PropMatch: parse.MatchInterfaceMember}
}

// linkWorkspaceInterfaceMembers writes the implements edges that need more
// than one member's types: the interface is declared in another member than
// the method, or the two are linked only through a type in another member.
func linkWorkspaceInterfaceMembers(g *csTypeGraph, w *overlayWriter) (int, error) {
	added := 0
	err := g.eachImplementation(func(impl implementation, iface memberMethod) error {
		k := csTypeKey{iface.owner.member, iface.method.ID}
		g.impls[k] = append(g.impls[k], impl)
		if impl.owner.member == iface.owner.member {
			edges, err := impl.owner.member.Store.OutEdges(impl.method.ID, parse.EdgeImplements)
			if err != nil {
				return err
			}
			for _, e := range edges {
				if e.To == iface.method.ID {
					return nil
				}
			}
		}
		ok, err := w.put(impl.method, iface.method, parse.EdgeImplements, interfaceMemberProps())
		if ok {
			added++
		}
		return err
	})
	return added, err
}
