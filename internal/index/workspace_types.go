package index

import (
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// WorkspaceMember is one indexed workspace member for LinkWorkspaceTypes.
type WorkspaceMember struct {
	Name  string
	Store graph.Store
}

// WorkspaceTypeStats counts what LinkWorkspaceTypes linked.
type WorkspaceTypeStats struct {
	// TypeEdges are references and inherits edges from a C# declaration in
	// one member to a type declared in another.
	TypeEdges int
	// CallEdges are calls through a value typed with another member's type
	// (`_store.Find()` with `ITenantStore _store`), including dispatch to
	// that member's implementations.
	CallEdges int
	// SharedExternal counts external types used by more than one member,
	// kept as one node in the first member that uses them.
	SharedExternal int
	// ClientEdges link a file to a member's service node because the file
	// uses a *Client type that member declares and the member serves HTTP
	// routes.
	ClientEdges int
}

// csWorkspaceMember holds what the workspace pass reads from one member.
type csWorkspaceMember struct {
	WorkspaceMember
	types        map[string][]graph.Node // C# type declarations by name
	namespaces   map[string][]string     // file path -> namespaces it declares
	usings       map[string][]string     // file path -> using directives
	globalUsings []string
	users        []graph.Node // C# declarations with type_refs or supertypes
	callers      []graph.Node // C# declarations with callees
	externals    map[string]bool
	methods      map[string][]graph.Node // receiver type name -> methods
	propTypes    map[string]map[string][]string
	hier         *typeHierarchy
	scope        *csNameScope
	// routes counts the member's own HTTP routes (not test or mock ones).
	routes int
}

func loadCSWorkspaceMember(m WorkspaceMember) (*csWorkspaceMember, error) {
	cm := &csWorkspaceMember{
		WorkspaceMember: m,
		types:           map[string][]graph.Node{},
		namespaces:      map[string][]string{},
		usings:          map[string][]string{},
		externals:       map[string]bool{},
		methods:         map[string][]graph.Node{},
		propTypes:       map[string]map[string][]string{},
		hier:            newTypeHierarchy(),
		scope:           newCSNameScope(),
	}
	cm.hier.scope = cm.scope
	err := m.Store.ForEachNode(func(n graph.Node) bool {
		if IsExternalType(n) {
			cm.externals[n.Name] = true
			return true
		}
		if n.Kind == parse.KindOperation && n.Props["source"] == "code" && n.Props["test"] != "1" {
			cm.routes++
		}
		if languageFamily(n.Path) != "cs" {
			return true
		}
		switch n.Kind {
		case parse.KindType:
			if n.Name == "" {
				break
			}
			cm.types[n.Name] = append(cm.types[n.Name], n)
			if n.Props[parse.PropSupertypes] != "" {
				cm.hier.add(n.Name, n.Props[parse.PropSupertypes])
			}
			if n.Props[parse.PropTypeKind] == "interface" {
				cm.hier.ifaces[n.Name] = true
			}
			cm.hier.types[n.Name] = true
			if n.Props[parse.PropVarTypes] != "" {
				if cm.propTypes[n.Name] == nil {
					cm.propTypes[n.Name] = map[string][]string{}
				}
				addVarTypes(cm.propTypes[n.Name], n.Props[parse.PropVarTypes])
			}
		case parse.KindMethod:
			if recv := methodReceiver(n); recv != "" {
				cm.methods[recv] = append(cm.methods[recv], n)
			}
		case parse.KindPackage:
			cm.namespaces[n.Path] = append(cm.namespaces[n.Path], n.Name)
			cm.scope.add(n)
		case parse.KindImport:
			cm.usings[n.Path] = append(cm.usings[n.Path], n.Name)
			cm.scope.add(n)
			if n.Props[parse.PropGlobal] == "1" {
				cm.globalUsings = append(cm.globalUsings, n.Name)
			}
		}
		if n.Props[parse.PropTypeRefs] != "" || n.Props[parse.PropSupertypes] != "" || hasCSRepoOnlyRefs(n) {
			cm.users = append(cm.users, n)
		}
		if n.Props[propCallees] != "" || n.Props[parse.PropMethodGroups] != "" {
			cm.callers = append(cm.callers, n)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	for _, byName := range []map[string][]graph.Node{cm.types, cm.methods} {
		for k, v := range byName {
			sort.Slice(v, func(i, j int) bool { return v[i].ID < v[j].ID })
			byName[k] = v
		}
	}
	sort.Slice(cm.users, func(i, j int) bool { return cm.users[i].ID < cm.users[j].ID })
	sort.Slice(cm.callers, func(i, j int) bool { return cm.callers[i].ID < cm.callers[j].ID })
	return cm, nil
}

// sees reports whether code in file path of this member can name a type
// declared in namespace ns without qualifying it: a using directive in the
// file, a global using in the member, or the file's own namespace or one
// enclosing it.
func (cm *csWorkspaceMember) sees(path, ns string) bool {
	if containsString(cm.usings[path], ns) || containsString(cm.globalUsings, ns) {
		return true
	}
	for _, own := range cm.namespaces[path] {
		if own == ns || strings.HasPrefix(own, ns+".") {
			return true
		}
	}
	return false
}

// seesType reports whether code in file path can name a type called name
// declared in the namespaces nss (none: the global namespace) without
// qualifying it. A name used through a using alias (parse.AliasedType) is the
// alias target and no other type of that name.
func (cm *csWorkspaceMember) seesType(path, name string, nss []string) bool {
	if _, target := parse.SplitAliasedType(name); target != "" {
		return cm.scope.rank(path, name, nss) < csRankHidden
	}
	if len(nss) == 0 {
		return true
	}
	for _, ns := range nss {
		full := ns + "." + name
		if cm.sees(path, ns) || !cm.scope.isRenamed(path, full) && (containsString(cm.usings[path], full) || containsString(cm.globalUsings, full)) {
			return true
		}
	}
	return false
}

// owns reports whether cm declares the type that name, used in file path,
// means. A member's own type of a name wins over another member's, unless a
// using alias names a type in another namespace.
func (cm *csWorkspaceMember) owns(path, name string) bool {
	leaf, target := parse.SplitAliasedType(name)
	if target == "" {
		return len(cm.types[leaf]) > 0
	}
	for _, t := range cm.types[leaf] {
		if cm.seesType(path, name, cm.namespaces[t.Path]) {
			return true
		}
	}
	return false
}

// aliasedIn reports whether the type names that user lists under prop include
// a using alias of cm's own type own.
func (cm *csWorkspaceMember) aliasedIn(user graph.Node, prop string, own graph.Node) bool {
	for _, used := range strings.Split(user.Props[prop], ",") {
		used = strings.TrimSpace(used)
		leaf, target := parse.SplitAliasedType(used)
		if target != "" && leaf == own.Name && cm.seesType(user.Path, used, cm.namespaces[own.Path]) {
			return true
		}
	}
	return false
}

type remoteType struct {
	member *csWorkspaceMember
	node   graph.Node
}

// LinkWorkspaceTypes links C# code in one workspace member to types declared
// in another, which the per-member index cannot see. It runs after
// bind.Bind (which clears the overlay) and writes:
//
//   - references and inherits edges from a declaration to a type another
//     member declares, when the name is not declared in the user's own member
//     and exactly one other member declares it in a namespace the user's file
//     imports (or is inside);
//   - calls edges for `x.Method()` where x has that type, to the type's method
//     and, for an interface or virtual method, to the implementations in that
//     member;
//   - one external type node per name for types no member declares
//     (IPeopleClient from a NuGet package): the first member that uses the
//     name keeps it, the others link to it.
//
// Cross-member edges go to the overlay; everything is computed from node
// props, so a rerun with unchanged members gives the same result. The
// member-local stubs and unresolved call placeholders that these edges
// replace are removed from the member stores.
func LinkWorkspaceTypes(members []WorkspaceMember, overlay graph.Store) (WorkspaceTypeStats, error) {
	var stats WorkspaceTypeStats
	if overlay == nil || len(members) < 2 {
		return stats, nil
	}
	cms := make([]*csWorkspaceMember, 0, len(members))
	for _, m := range members {
		cm, err := loadCSWorkspaceMember(m)
		if err != nil {
			return stats, err
		}
		cms = append(cms, cm)
	}

	resolve := func(cm *csWorkspaceMember, path, name string) (remoteType, bool) {
		if name == "" || cm.owns(path, name) {
			return remoteType{}, false
		}
		leaf := parse.TypeLeaf(name)
		var hits []remoteType
		for _, other := range cms {
			if other == cm {
				continue
			}
			for _, t := range other.types[leaf] {
				if cm.seesType(path, name, other.namespaces[t.Path]) {
					hits = append(hits, remoteType{member: other, node: t})
				}
			}
		}
		if len(hits) != 1 {
			return remoteType{}, false
		}
		return hits[0], true
	}

	// outranked finds the type another member declares that C# name lookup
	// prefers over cm's own types of that name, from code in path: the
	// domain Order that `using ...OrderAggregate;` brings in, over a
	// read-model Order the member declares and sees only through a global
	// using. The member's own index linked its own type without knowing the
	// other one.
	outranked := func(cm *csWorkspaceMember, path, name string) (remoteType, bool) {
		local, leaf := csRankHidden, parse.TypeLeaf(name)
		for _, t := range cm.types[leaf] {
			if r := cm.scope.rank(path, name, cm.namespaces[t.Path]); r < local {
				local = r
			}
		}
		var (
			best     remoteType
			bestRank = csRankHidden
			tie      bool
		)
		for _, other := range cms {
			if other == cm {
				continue
			}
			for _, t := range other.types[leaf] {
				r := cm.scope.rank(path, name, other.namespaces[t.Path])
				switch {
				case r < bestRank:
					best, bestRank, tie = remoteType{member: other, node: t}, r, false
				case r == bestRank && r < csRankHidden:
					tie = true
				}
			}
		}
		if tie || bestRank >= local {
			return remoteType{}, false
		}
		return best, true
	}

	w := overlayWriter{overlay: overlay}

	// owner is the member that keeps the external node for a name.
	owner := map[string]*csWorkspaceMember{}
	// stale lists, per member, the local external stubs another node replaces.
	stale := map[*csWorkspaceMember]map[string]bool{}
	markStale := func(cm *csWorkspaceMember, name string) {
		if !cm.externals[name] {
			return
		}
		if stale[cm] == nil {
			stale[cm] = map[string]bool{}
		}
		stale[cm][name] = true
	}
	shared := map[string]bool{}
	clients := clientUses{}

	for _, cm := range cms {
		for _, user := range cm.users {
			// Attributes and nameof(...): a type another member declares,
			// never an external stub.
			for _, cands := range csRepoOnlyRefs(user) {
				for _, name := range cands {
					if len(cm.types[parse.TypeLeaf(name)]) > 0 {
						break // linked by the member's own index
					}
					rt, ok := resolve(cm, user.Path, name)
					if !ok {
						continue
					}
					added, err := w.put(user, rt.node, parse.EdgeReferences, map[string]string{
						parse.PropProvenance: parse.ProvenanceInferred,
						"match":              "cs_type",
					})
					if err != nil {
						return stats, err
					}
					if added {
						stats.TypeEdges++
					}
					break
				}
			}
			for _, spec := range []struct {
				prop string
				typ  graph.EdgeType
			}{
				{parse.PropTypeRefs, parse.EdgeReferences},
				{parse.PropSupertypes, parse.EdgeInherits},
			} {
				for _, name := range strings.Split(user.Props[spec.prop], ",") {
					// used carries the target of a using alias.
					used := strings.TrimSpace(name)
					name, target := parse.SplitAliasedType(used)
					if name == "" {
						continue
					}
					if len(cm.types[name]) > 0 {
						rt, ok := outranked(cm, user.Path, used)
						if !ok {
							continue
						}
						added, err := w.put(user, rt.node, spec.typ, map[string]string{
							parse.PropProvenance: parse.ProvenanceInferred,
							"match":              "cs_type",
						})
						if err != nil {
							return stats, err
						}
						if added {
							stats.TypeEdges++
						}
						// Drop the member's own edge only once the overlay
						// holds the replacement: a node without a repo://
						// URI gets none and keeps the edge it has.
						// An alias use made no edge to the member's own types:
						// one that exists comes from another use of the name.
						if target != "" || !w.has(user, rt.node, spec.typ) {
							continue
						}
						for _, own := range cm.types[name] {
							if cm.aliasedIn(user, spec.prop, own) {
								continue
							}
							if err := cm.Store.DeleteEdge(user.ID, own.ID, spec.typ); err != nil && err != graph.ErrNotFound {
								return stats, err
							}
						}
						continue
					}
					if rt, ok := resolve(cm, user.Path, used); ok {
						added, err := w.put(user, rt.node, spec.typ, map[string]string{
							parse.PropProvenance: parse.ProvenanceInferred,
							"match":              "cs_type",
						})
						if err != nil {
							return stats, err
						}
						if added {
							stats.TypeEdges++
						}
						markStale(cm, name)
						if isClientTypeName(name) && rt.member.routes > 0 {
							clients.add(cm, user, rt.member, name)
						}
						continue
					}
					if !externalTypeCandidate(name) {
						continue
					}
					first, ok := owner[name]
					if !ok {
						owner[name] = cm
						first = cm
					}
					stub := externalTypeNode(first.Name, name)
					if first == cm {
						// Make sure the kept stub and its local edge exist
						// even when this member's index did not rerun.
						if err := cm.Store.PutNode(stub); err != nil {
							return stats, err
						}
						cm.externals[name] = true
						if err := cm.Store.PutEdge(graph.Edge{From: user.ID, To: stub.ID, Type: spec.typ,
							Props: map[string]string{parse.PropProvenance: parse.ProvenanceInferred}}); err != nil {
							return stats, err
						}
						continue
					}
					shared[name] = true
					if _, err := w.put(user, stub, spec.typ, map[string]string{
						parse.PropProvenance: parse.ProvenanceInferred,
						"match":              "external_type",
					}); err != nil {
						return stats, err
					}
					markStale(cm, name)
				}
			}
		}
	}
	stats.SharedExternal = len(shared)

	for _, cm := range cms {
		n, err := linkWorkspaceCalls(cm, resolve, &w)
		if err != nil {
			return stats, err
		}
		stats.CallEdges += n
	}

	n, err := clients.link(overlay, &w)
	if err != nil {
		return stats, err
	}
	stats.ClientEdges = n

	for cm, names := range stale {
		for name := range names {
			if owner[name] == cm {
				continue
			}
			if err := cm.Store.DeleteNode(ExternalTypeID(name)); err != nil && err != graph.ErrNotFound {
				return stats, err
			}
		}
	}
	return stats, nil
}

// linkWorkspaceCalls links `x.Method()` calls, and `x.Method` passed as an
// argument, in cm whose receiver x has a type declared in another member.
func linkWorkspaceCalls(cm *csWorkspaceMember, resolve func(*csWorkspaceMember, string, string) (remoteType, bool), w *overlayWriter) (int, error) {
	added := 0
	for _, caller := range cm.callers {
		argLists := parseCallArgs(caller.Props[parse.PropCallArgs])
		locals := remoteFactoryLocals(cm, caller, argLists, resolve)
		// Method groups come last: a method also called by name keeps its
		// plain call edge.
		callees := strings.Split(caller.Props[propCallees], ",")
		nCalls := len(callees)
		callees = append(callees, strings.Split(caller.Props[parse.PropMethodGroups], ",")...)
		for i, callee := range callees {
			group := i >= nCalls
			callee = strings.TrimSpace(callee)
			qualifier, method := splitCalleeQualifier(callee)
			if qualifier == "" || method == "" {
				continue
			}
			viaSelf := strings.HasPrefix(qualifier, "this.")
			recv := strings.TrimPrefix(qualifier, "this.")
			if strings.Contains(recv, ".") {
				continue
			}
			rt, ok := locals[recv]
			if viaSelf || !ok {
				types := varTypes(caller, recv, viaSelf, cm.propTypes, cm.hier)
				if len(types) != 1 {
					continue
				}
				typ := csUsedTypeName(types[0])
				if rt, ok = resolve(cm, caller.Path, typ); !ok {
					continue
				}
			}
			targets := rt.member.methods[rt.node.Name]
			var named []graph.Node
			for _, m := range targets {
				if m.Name == method {
					named = append(named, m)
				}
			}
			if !group {
				named = narrowByArgCount(named, argLists[callee])
			}
			if len(named) == 0 {
				continue
			}
			props := map[string]string{parse.PropProvenance: parse.ProvenanceInferred, parse.PropMatch: "cs_typed_receiver"}
			if group {
				props[parse.PropMatch] = parse.MatchMethodGroup
				if len(named) > 1 {
					props[parse.PropMatch] = parse.MatchTiedOverload
				}
			}
			// linked turns true once the call has an overlay edge; only then
			// may the local placeholder go, or a failed write would leave
			// the call with no edge at all.
			linked := false
			for _, target := range named {
				ok, err := w.put(caller, target, parse.EdgeCalls, props)
				if err != nil {
					return added, err
				}
				if ok {
					added++
				}
				if ok || w.has(caller, target, parse.EdgeCalls) {
					linked = true
				}
				// An interface method or a virtual one also reaches the
				// implementations in that member.
				if !rt.member.hier.ifaces[rt.node.Name] && !hasModifier(target, "abstract") && !hasModifier(target, "virtual") {
					continue
				}
				subs := rt.member.hier.descendants(rt.node.Name)
				sort.Strings(subs)
				var impls []graph.Node
				for _, sub := range subs {
					for _, m := range rt.member.methods[sub] {
						if m.Name == method && len(splitParams(methodSig(m))) == len(splitParams(methodSig(target))) {
							impls = append(impls, m)
						}
					}
				}
				if len(impls) > maxDispatchTargets {
					continue
				}
				for _, impl := range impls {
					ok, err := w.put(caller, impl, parse.EdgeCalls, map[string]string{
						parse.PropProvenance: parse.ProvenanceInferred,
						"match":              "cs_typed_receiver",
						parse.PropDispatch:   parse.DispatchImplementation,
						parse.PropVia:        target.Props[uri.PropKey],
					})
					if err != nil {
						return added, err
					}
					if ok {
						added++
					}
				}
			}
			if !linked || group {
				continue // a method group has no placeholder
			}
			// The local placeholder for the unresolved call is now answered.
			symID := graph.NodeID("symbol:" + callee)
			if err := cm.Store.DeleteEdge(caller.ID, symID, parse.EdgeCalls); err != nil && err != graph.ErrNotFound {
				return added, err
			}
			if in, err := cm.Store.InEdges(symID, ""); err == nil && len(in) == 0 {
				if err := cm.Store.DeleteNode(symID); err != nil && err != graph.ErrNotFound {
					return added, err
				}
			}
		}
	}
	return added, nil
}

// remoteFactoryLocals types the `var x = recv.Method()` locals of caller
// (`var order = await _orders.GetAsync(id)`) whose type the member's own index
// cannot see: the method's declared return type (T, or Task<T> and
// ValueTask<T> when awaited) names a type another member declares. The
// method is found on the receiver's type, in this member or another, and
// every overload the call can reach must return the same type. The return
// type name is read where the method is declared, so the caller's file need
// not import its namespace. Entries resolve in source order, so a later
// `var y = x.Other()` can use x.
func remoteFactoryLocals(cm *csWorkspaceMember, caller graph.Node, argLists map[string][][]string, resolve func(*csWorkspaceMember, string, string) (remoteType, bool)) map[string]remoteType {
	raw := caller.Props[parse.PropVarCalls]
	if raw == "" {
		return nil
	}
	declared := map[string][]string{}
	addVarTypes(declared, caller.Props[parse.PropVarTypes])
	out := map[string]remoteType{}
	for _, entry := range strings.Split(raw, ",") {
		name, callee, ok := strings.Cut(entry, "=")
		if !ok || name == "" || callee == "" || len(declared[name]) > 0 {
			continue
		}
		if _, done := out[name]; done {
			continue
		}
		awaited := strings.HasPrefix(callee, "await:")
		callee = strings.TrimPrefix(callee, "await:")
		typeArg := ""
		if i := strings.IndexByte(callee, '<'); i > 0 && strings.HasSuffix(callee, ">") {
			callee, typeArg = callee[:i], callee[i+1:len(callee)-1]
		}
		qualifier, method := splitCalleeQualifier(callee)
		if method == "" {
			continue
		}
		// fromTypeArg types the local by the call's type argument, which the
		// caller's own file names.
		fromTypeArg := func() {
			if typeArg == "" || len(cm.types[parse.TypeLeaf(typeArg)]) > 0 {
				return // none, or this member's own index typed the local
			}
			if rt, ok := resolve(cm, caller.Path, typeArg); ok {
				out[name] = rt
			}
		}
		// owner declares the receiver's type, named typ.
		var owner *csWorkspaceMember
		var typ string
		viaSelf := strings.HasPrefix(qualifier, "this.")
		recv := strings.TrimPrefix(qualifier, "this.")
		switch {
		case qualifier == "":
			owner, typ = cm, methodReceiver(caller)
		case strings.Contains(recv, "."):
			// A member chain (ctx.RequestServices) has no type here; only a
			// container lookup's type argument can type the local.
		default:
			if rt, ok := out[recv]; ok && !viaSelf {
				owner, typ = rt.member, rt.node.Name
				break
			}
			types := varTypes(caller, recv, viaSelf, cm.propTypes, cm.hier)
			if len(types) == 0 && !viaSelf {
				types = []string{recv} // a static call: Type.Create()
			}
			if len(types) != 1 {
				continue
			}
			typ = csUsedTypeName(types[0])
			if cm.owns(caller.Path, typ) {
				owner, typ = cm, parse.TypeLeaf(typ)
			} else if rt, ok := resolve(cm, caller.Path, typ); ok {
				owner, typ = rt.member, rt.node.Name
			}
		}
		if owner == nil || typ == "" {
			if !awaited && csFactoryMethods[method] {
				fromTypeArg() // sp.GetRequiredService<IOrders>()
			}
			continue
		}
		var named []graph.Node
		for _, m := range owner.methods[typ] {
			if m.Name == method {
				named = append(named, m)
			}
		}
		named = narrowByArgCount(named, argLists[callee])
		ret, decl := "", graph.Node{}
		for i, m := range named {
			r := m.Props[parse.PropReturns]
			if i > 0 && r != ret {
				ret = ""
				break
			}
			ret, decl = r, m
		}
		if ret == "" || strings.HasPrefix(ret, "await:") != awaited {
			continue
		}
		if strings.TrimPrefix(ret, "await:") == "<0>" {
			fromTypeArg() // `T Get<T>()`
			continue
		}
		ret = csUsedTypeName(strings.TrimPrefix(ret, "await:"))
		if ret == "" || (owner == cm && len(cm.types[parse.TypeLeaf(ret)]) > 0) {
			continue // this member's own index typed the local
		}
		if rt, ok := owner.declaredType(decl.Path, ret); ok {
			out[name] = rt
		} else if rt, ok := resolve(owner, decl.Path, ret); ok {
			out[name] = rt
		}
	}
	return out
}

// declaredType returns the one type named name that cm declares and that
// code in file path can name: in a namespace the file sees, or in none.
func (cm *csWorkspaceMember) declaredType(path, name string) (remoteType, bool) {
	var hits []graph.Node
	leaf, target := parse.SplitAliasedType(name)
	for _, t := range cm.types[leaf] {
		visible := cm.seesType(path, name, cm.namespaces[t.Path])
		if target == "" && len(cm.types[leaf]) == 1 {
			visible = true
		}
		if visible {
			hits = append(hits, t)
		}
	}
	if len(hits) != 1 {
		return remoteType{}, false
	}
	return remoteType{member: cm, node: hits[0]}, true
}

// csUsedTypeName is csBareTypeName that keeps the target of a using alias.
func csUsedTypeName(t string) string {
	if _, target := parse.SplitAliasedType(t); target != "" {
		return t
	}
	return csBareTypeName(t)
}

// csBareTypeName strips nullable, array and generic parts and a namespace
// qualifier: "Acme.ITenantStore?" -> "ITenantStore".
func csBareTypeName(t string) string {
	t = strings.TrimSuffix(strings.TrimSpace(t), "?")
	if i := strings.IndexByte(t, '<'); i >= 0 {
		t = t[:i]
	}
	t = strings.TrimSuffix(t, "[]")
	if i := strings.LastIndexByte(t, '.'); i >= 0 {
		t = t[i+1:]
	}
	return t
}

// narrowByArgCount keeps the overloads whose parameter count matches one of
// the argument lists the caller passes; with no match (optional or params
// parameters), it keeps them all.
func narrowByArgCount(methods []graph.Node, argLists [][]string) []graph.Node {
	if len(methods) <= 1 || len(argLists) == 0 {
		return methods
	}
	var out []graph.Node
	for _, m := range methods {
		n := len(splitParams(methodSig(m)))
		for _, args := range argLists {
			if _, args = csTypeArgs(args); len(args) == n {
				out = append(out, m)
				break
			}
		}
	}
	if len(out) == 0 {
		return methods
	}
	return out
}

// overlayWriter writes cross-member edges between repo:// URI nodes.
type overlayWriter struct {
	overlay graph.Store
	seen    map[[3]string]bool
}

// has reports whether put already wrote from -> to in this pass.
func (w *overlayWriter) has(from, to graph.Node, typ graph.EdgeType) bool {
	return w.seen[[3]string{from.Props[uri.PropKey], to.Props[uri.PropKey], string(typ)}] && from.Props[uri.PropKey] != "" && to.Props[uri.PropKey] != ""
}

// put writes from -> to; it reports false when either end has no repo://
// URI or the edge was already written in this pass.
func (w *overlayWriter) put(from, to graph.Node, typ graph.EdgeType, props map[string]string) (bool, error) {
	fromURI, toURI := from.Props[uri.PropKey], to.Props[uri.PropKey]
	if fromURI == "" || toURI == "" {
		return false, nil
	}
	key := [3]string{fromURI, toURI, string(typ)}
	if w.seen == nil {
		w.seen = map[[3]string]bool{}
	}
	if w.seen[key] {
		return false, nil
	}
	w.seen[key] = true
	for _, n := range []graph.Node{from, to} {
		u := n.Props[uri.PropKey]
		if err := w.overlay.PutNode(graph.Node{
			ID:    graph.NodeID(u),
			Kind:  n.Kind,
			Name:  n.Name,
			Path:  n.Path,
			Props: map[string]string{uri.PropKey: u},
		}); err != nil {
			return false, err
		}
	}
	if err := w.overlay.PutEdge(graph.Edge{From: graph.NodeID(fromURI), To: graph.NodeID(toURI), Type: typ, Props: props}); err != nil {
		return false, err
	}
	return true, nil
}
