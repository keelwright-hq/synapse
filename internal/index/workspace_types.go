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
	// ImplementsEdges link a method to the interface method it implements
	// when that takes types from more than one member.
	ImplementsEdges int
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
	methodByID   map[graph.NodeID]graph.Node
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
		methodByID:      map[graph.NodeID]graph.Node{},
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
			if hasModifier(n, "implicit") {
				cm.hier.converts[n.Name] = true
			}
			if n.Props[parse.PropVarTypes] != "" {
				if cm.propTypes[n.Name] == nil {
					cm.propTypes[n.Name] = map[string][]string{}
				}
				addVarTypes(cm.propTypes[n.Name], n.Props[parse.PropVarTypes])
			}
		case parse.KindMethod:
			cm.methodByID[n.ID] = n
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
	return cm.inside(path, ns)
}

// inside reports whether file path declares a type in namespace ns or below.
func (cm *csWorkspaceMember) inside(path, ns string) bool {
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
		if cm.sees(path, ns) && (!cm.scope.isRenamed(path, ns) || cm.inside(path, ns)) || !cm.scope.isRenamed(path, full) && (containsString(cm.usings[path], full) || containsString(cm.globalUsings, full)) {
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
//     member, and for an interface also to those in any other member. A
//     method the type inherits from a base type counts, in any member, and so
//     does an extension method the file imports;
//   - calls edges for a static `Type.Method()`, to that type's method;
//   - implements edges from a method to the interface method it implements;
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

	// Type edges are complete now, so base lists can be walked across members.
	types := newCSTypeGraph(cms, overlay)
	ifaceEdges, err := linkWorkspaceInterfaceMembers(types, &w)
	if err != nil {
		return stats, err
	}
	stats.ImplementsEdges = ifaceEdges
	exts := loadWorkspaceExtensions(cms)
	all := mergedHierarchy(cms)
	for _, cm := range cms {
		cm.hier.all = all
	}
	for _, cm := range cms {
		n, err := linkWorkspaceCalls(cm, resolve, &w, types, exts)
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

// mergedHierarchy joins the members' types by name, with the types of their
// fields and properties.
func mergedHierarchy(cms []*csWorkspaceMember) *typeHierarchy {
	all := newTypeHierarchy()
	all.props = map[string]map[string][]string{}
	for _, cm := range cms {
		for name := range cm.hier.types {
			all.types[name] = true
			all.ifaces[name] = all.ifaces[name] || cm.hier.ifaces[name]
			all.converts[name] = all.converts[name] || cm.hier.converts[name]
			all.add(name, strings.Join(cm.hier.supers[name], ","))
		}
		for typ, props := range cm.propTypes {
			if all.props[typ] == nil {
				all.props[typ] = map[string][]string{}
			}
			for name, types := range props {
				for _, t := range types {
					if !containsString(all.props[typ][name], t) {
						all.props[typ][name] = append(all.props[typ][name], t)
					}
				}
			}
		}
	}
	return all
}

// workspaceExtensions holds every member's C# extension methods.
type workspaceExtensions struct {
	byName map[string][]csExtension
	owner  map[string]*csWorkspaceMember // by repo:// URI
	// members are the names some C# type declares as an ordinary method;
	// types the names of all C# types.
	members, types map[string]bool
}

func loadWorkspaceExtensions(cms []*csWorkspaceMember) *workspaceExtensions {
	x := &workspaceExtensions{byName: map[string][]csExtension{}, owner: map[string]*csWorkspaceMember{}, members: map[string]bool{}, types: map[string]bool{}}
	for _, cm := range cms {
		for name := range cm.types {
			x.types[name] = true
		}
		for _, methods := range cm.methods {
			for _, m := range methods {
				u := m.Props[uri.PropKey]
				switch {
				case m.Props[parse.PropExtends] == "":
					x.members[m.Name] = true
				case u != "":
					x.byName[m.Name] = append(x.byName[m.Name], csExtension{method: m, namespaces: cm.namespaces[m.Path], member: cm})
					x.owner[u] = cm
				}
			}
		}
	}
	for _, list := range x.byName {
		sort.Slice(list, func(i, j int) bool {
			return list[i].method.Props[uri.PropKey] < list[j].method.Props[uri.PropKey]
		})
	}
	return x
}

// answered removes the local placeholder of a call that now has an edge.
func (cm *csWorkspaceMember) answered(caller graph.Node, callee string) error {
	symID := graph.NodeID("symbol:" + callee)
	if err := cm.Store.DeleteEdge(caller.ID, symID, parse.EdgeCalls); err != nil {
		if err == graph.ErrNotFound {
			return nil
		}
		return err
	}
	if in, err := cm.Store.InEdges(symID, ""); err == nil && len(in) == 0 {
		if err := cm.Store.DeleteNode(symID); err != nil && err != graph.ErrNotFound {
			return err
		}
	}
	return nil
}

// unanswered puts the placeholder of a call back.
func (cm *csWorkspaceMember) unanswered(caller graph.Node, callee string) error {
	symID := graph.NodeID("symbol:" + callee)
	if err := cm.Store.PutNode(graph.Node{ID: symID, Kind: parse.KindSymbol, Name: callee}); err != nil {
		return err
	}
	return cm.Store.PutEdge(graph.Edge{From: caller.ID, To: symID, Type: parse.EdgeCalls, Props: map[string]string{parse.PropProvenance: parse.ProvenanceExtracted}})
}

// linkWorkspaceCalls links the calls in cm that need another member's types:
// `x.Method()`, and `x.Method` passed as an argument, where the type of x or
// a base type of it is declared in another member; `Type.Method()` on a type
// from there; a bare `Method()` that the caller's type inherits from there;
// and extension methods.
func linkWorkspaceCalls(cm *csWorkspaceMember, resolve func(*csWorkspaceMember, string, string) (remoteType, bool), w *overlayWriter, types *csTypeGraph, exts *workspaceExtensions) (int, error) {
	added := 0
	for _, caller := range cm.callers {
		argLists := parseCallArgs(caller.Props[parse.PropCallArgs])
		var locals map[string]remoteType
		// receiver returns the workspace type of the variable recv.
		receiver := func(recv string, viaSelf bool) (remoteType, bool) {
			if rt, ok := locals[recv]; ok && !viaSelf {
				return rt, true
			}
			vt := varTypes(caller, recv, viaSelf, cm.propTypes, cm.hier)
			if len(vt) != 1 {
				return remoteType{}, false
			}
			typ := csUsedTypeName(vt[0])
			rt, ok := resolve(cm, caller.Path, typ)
			if !ok && cm.owns(caller.Path, typ) {
				rt, ok = cm.declaredType(caller.Path, typ)
			}
			return rt, ok
		}
		var lambdaErr error
		caller = withVarTypes(caller, lambdaVarTypes(caller, func(callee string) []graph.Node {
			qualifier, method := splitCalleeQualifier(callee)
			rt, ok := cm.enclosingType(caller)
			if qualifier != "" && qualifier != "this" {
				rt, ok = receiver(strings.TrimPrefix(qualifier, "this."), strings.HasPrefix(qualifier, "this."))
			}
			if !ok {
				return nil
			}
			found, _, err := types.lookup(caller, rt, method, nil, cm)
			if err != nil {
				lambdaErr = err
			}
			out := make([]graph.Node, len(found))
			for i, m := range found {
				out[i] = m.method
			}
			return out
		}))
		if lambdaErr != nil {
			return added, lambdaErr
		}
		locals, localNames := remoteFactoryLocals(cm, caller, argLists, resolve)
		// typedCaller knows the types of those locals too. It is what decides
		// between overloads by the arguments a call passes.
		typedCaller := withVarTypes(caller, localNames)
		var ext callerExtensions
		// Method groups come last: a method also called by name keeps its
		// plain call edge.
		callees := strings.Split(caller.Props[propCallees], ",")
		nCalls := len(callees)
		callees = append(callees, strings.Split(caller.Props[parse.PropMethodGroups], ",")...)
		for i, callee := range callees {
			group := i >= nCalls
			callee = strings.TrimSpace(callee)
			qualifier, method := splitCalleeQualifier(callee)
			if method == "" {
				continue
			}
			var named []memberMethod
			var tied map[csTypeKey]bool
			// rt is the receiver's type; typed says it is known and declared
			// in the workspace.
			rt, typed := remoteType{}, false
			if qualifier == "" || qualifier == "this" {
				if group {
					continue // methodGroupTargets needs the type's own members
				}
				self, ok := cm.enclosingType(caller)
				if !ok {
					continue
				}
				found, ties, err := types.lookup(typedCaller, self, method, argLists[callee], cm)
				if err != nil {
					return added, err
				}
				remote := false
				for _, nm := range found {
					remote = remote || nm.owner.member != cm
				}
				if remote {
					plain, _, err := ext.localCalls(cm, caller, method)
					if err != nil {
						return added, err
					}
					remote = len(plain) == 0
				}
				if remote || len(found) > 0 && found[0].owner.member == cm {
					named, tied = found, ties
				}
				rt, typed = self, true
			} else if recv := strings.TrimPrefix(qualifier, "this."); !strings.Contains(recv, ".") {
				viaSelf := strings.HasPrefix(qualifier, "this.")
				rt, typed = receiver(recv, viaSelf)
				if typed {
					lists := argLists[callee]
					if group {
						lists = nil
					}
					var err error
					if named, tied, err = types.lookup(typedCaller, rt, method, lists, cm); err != nil {
						return added, err
					}
					n, err := linkImplementations(cm, caller, rt, named, w, types)
					if err != nil {
						return added, err
					}
					added += n
				} else if !viaSelf && !group {
					// Not a value the caller knows: `Mapper.From(x)` names a type.
					st, found, ties, err := types.staticCall(typedCaller, recv, method, argLists[callee], cm, resolve)
					if err != nil {
						return added, err
					}
					if len(found) > 0 {
						rt, typed, named, tied = st, true, found, ties
					}
				}
			}
			if rt.member == cm {
				// The member's own index links what it declares itself.
				remote := named[:0:0]
				for _, nm := range named {
					if nm.owner.member != cm {
						remote = append(remote, nm)
					}
				}
				if len(remote) == 0 && len(named) > 0 {
					own := make([]graph.Node, len(named))
					for i, nm := range named {
						own[i] = nm.method
					}
					ext.settle(method, own)
					continue
				}
				named = remote
			}
			if len(named) == 0 {
				if group || len(exts.byName[method]) == 0 {
					continue
				}
				n, err := linkWorkspaceExtension(cm, caller, typedCaller, callee, rt, typed, argLists[callee], w, types, exts, &ext)
				if err != nil {
					return added, err
				}
				added += n
				continue
			}
			// linked turns true once the call has an overlay edge; only then
			// may the local placeholder go, or a failed write would leave
			// the call with no edge at all.
			linked := false
			for _, nm := range named {
				target := nm.method
				props := map[string]string{parse.PropProvenance: parse.ProvenanceInferred, parse.PropMatch: "cs_typed_receiver"}
				switch {
				case tied[csTypeKey{nm.owner.member, target.ID}], group && len(named) > 1:
					props[parse.PropMatch] = parse.MatchTiedOverload
				case group:
					props[parse.PropMatch] = parse.MatchMethodGroup
				}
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
				// A virtual method also reaches the overrides on the receiver's
				// subtypes in its member (linkImplementations did interfaces).
				if isCSInterface(rt) || !hasModifier(target, "abstract") && !hasModifier(target, "virtual") {
					continue
				}
				if qualifier == "" || qualifier == "this" {
					continue // as in a member's own index
				}
				subs := rt.member.hier.descendants(rt.node.Name)
				sort.Strings(subs)
				var impls []graph.Node
				overloads := types.methodsOn(nm.owner, method)
				for _, sub := range subs {
					var on []graph.Node
					for _, m := range rt.member.methods[sub] {
						if m.Name == method {
							on = append(on, m)
						}
					}
					if m := implementing(on, target, overloads); m != nil {
						impls = append(impls, *m)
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
			// The local placeholder for the unresolved call is now answered,
			// and so is a guess at an extension method.
			if err := cm.answered(caller, callee); err != nil {
				return added, err
			}
			if qualifier == "this" {
				if err := cm.answered(caller, method); err != nil { // `this.M()` is `M()`
					return added, err
				}
			}
			ext.settle(method, nil)
		}
		if err := ext.drop(cm, caller); err != nil {
			return added, err
		}
	}
	return added, nil
}

// linkImplementations links a call in cm through a value declared as the
// interface recv to the methods that implement it, in any member: the
// contract is often in a shared member and the class in another. named are
// the interface methods the call names. What cm declares on both sides, its
// own index has linked.
func linkImplementations(cm *csWorkspaceMember, caller graph.Node, recv remoteType, named []memberMethod, w *overlayWriter, types *csTypeGraph) (int, error) {
	if !isCSInterface(recv) {
		return 0, nil
	}
	added := 0
	for _, nm := range named {
		impls, err := types.implementationsOf(caller, recv, nm)
		if err != nil {
			return added, err
		}
		for _, impl := range impls {
			if recv.member == cm && nm.owner.member == cm && impl.owner.member == cm {
				continue
			}
			ok, err := w.put(caller, impl.method, parse.EdgeCalls, map[string]string{
				parse.PropProvenance: parse.ProvenanceInferred,
				parse.PropMatch:      "cs_typed_receiver",
				parse.PropDispatch:   parse.DispatchImplementation,
				parse.PropVia:        nm.method.Props[uri.PropKey],
			})
			if err != nil {
				return added, err
			}
			if ok {
				added++
			}
		}
	}
	return added, nil
}

// callerExtensions collects, for one caller, which of the extension-method
// links its member's own index made still hold, by method name. Several calls
// (`a.Map()` and `b.Map()`) share a name, so links are dropped only after
// all of them were looked at.
type callerExtensions struct {
	settled map[string][]graph.Node // links that hold
	keep    map[string]bool         // a call the workspace pass cannot judge
	// calls caches the caller's calls to methods through its member's own
	// index, extension methods apart from the others; nil until read.
	calls *[2][]graph.Node
}

// localCalls returns the methods named method that caller calls through edges
// of its member's own index, extension methods apart from the others.
func (x *callerExtensions) localCalls(cm *csWorkspaceMember, caller graph.Node, method string) (plain, exts []graph.NodeID, err error) {
	if x.calls == nil {
		edges, err := cm.Store.OutEdges(caller.ID, parse.EdgeCalls)
		if err != nil {
			return nil, nil, err
		}
		x.calls = &[2][]graph.Node{}
		for _, e := range edges {
			if m, ok := cm.methodByID[e.To]; ok {
				i := 0
				if m.Props[parse.PropExtends] != "" {
					i = 1
				}
				x.calls[i] = append(x.calls[i], m)
			}
		}
	}
	pick := func(ms []graph.Node) (ids []graph.NodeID) {
		for _, m := range ms {
			if m.Name == method {
				ids = append(ids, m.ID)
			}
		}
		return ids
	}
	return pick(x.calls[0]), pick(x.calls[1]), nil
}

func (x *callerExtensions) settle(method string, own []graph.Node) {
	if x.settled == nil {
		x.settled = map[string][]graph.Node{}
	}
	x.settled[method] = append(x.settled[method], own...)
}

func (x *callerExtensions) keepAll(method string) {
	if x.keep == nil {
		x.keep = map[string]bool{}
	}
	x.keep[method] = true
}

// drop removes the links of caller that no call supports.
func (x *callerExtensions) drop(cm *csWorkspaceMember, caller graph.Node) error {
	for method, own := range x.settled {
		if x.keep[method] {
			continue
		}
		_, local, err := x.localCalls(cm, caller, method)
		if err != nil {
			return err
		}
		ids := make([]graph.NodeID, len(own))
		for i, m := range own {
			ids[i] = m.ID
		}
		for _, id := range local {
			if containsNodeID(ids, id) {
				continue
			}
			if err := cm.Store.DeleteEdge(caller.ID, id, parse.EdgeCalls); err != nil && err != graph.ErrNotFound {
				return err
			}
		}
	}
	return nil
}

// linkWorkspaceExtension links one call through a receiver to the extension
// method it means, in any member. The member's own index has already linked
// calls it could settle alone; with every member's types known, a link that
// no longer holds is removed and the call is unresolved again.
func linkWorkspaceExtension(cm *csWorkspaceMember, caller, typedCaller graph.Node, callee string, rt remoteType, typed bool, argLists [][]string, w *overlayWriter, types *csTypeGraph, exts *workspaceExtensions, ext *callerExtensions) (int, error) {
	_, method := splitCalleeQualifier(callee)
	typ, ok := csCallReceiver(caller, callee, cm.propTypes, cm.hier)
	if !ok {
		ext.keepAll(method) // `OrderExtensions.Map(order)`
		return 0, nil
	}
	plain, local, err := ext.localCalls(cm, caller, method)
	if err != nil {
		return 0, err
	}
	if len(plain) > 0 {
		ext.keepAll(method)
		return 0, nil
	}
	recv := cm.hier.receiver(typ)
	if typed {
		if recv, err = types.receiver(rt); err != nil {
			return 0, err
		}
	}
	if len(argLists) == 0 {
		argLists = [][]string{nil}
	}
	added := 0
	var own []graph.Node // methods of this member, linked by its own index
	linked := false
	for _, args := range argLists {
		n, argTypes := csExtensionArgs(typedCaller, args, cm.propTypes, cm.hier)
		picked := pickExtension(cm, caller, exts.byName[method], recv, argTypes, n, cm.scope, cm.hier, func(t string) bool { return exts.types[t] }, exts.members[method])
		for _, m := range picked {
			if exts.owner[m.Props[uri.PropKey]] == cm {
				own = append(own, m)
				if containsNodeID(local, m.ID) {
					linked = true
					continue
				}
			}
			props := map[string]string{parse.PropProvenance: parse.ProvenanceInferred, parse.PropMatch: parse.MatchExtension}
			if len(picked) > 1 {
				props[parse.PropMatch] = parse.MatchTiedOverload
			}
			ok, err := w.put(caller, m, parse.EdgeCalls, props)
			if err != nil {
				return added, err
			}
			if ok {
				added++
			}
			linked = linked || ok || w.has(caller, m, parse.EdgeCalls)
		}
	}
	ext.settle(method, own)
	if linked {
		if err := cm.answered(caller, callee); err != nil {
			return added, err
		}
	} else if len(local) > 0 {
		if err := cm.unanswered(caller, callee); err != nil {
			return added, err
		}
	}
	return added, nil
}

func containsNodeID(ids []graph.NodeID, id graph.NodeID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// enclosingType returns the declaration of the type caller is a member of.
func (cm *csWorkspaceMember) enclosingType(caller graph.Node) (remoteType, bool) {
	recv := methodReceiver(caller)
	for _, t := range cm.types[recv] {
		if t.Path == caller.Path {
			return remoteType{member: cm, node: t}, true
		}
	}
	return remoteType{}, false
}

// remoteFactoryLocals types the `var x = recv.Method()` locals of caller
// (`var order = await _orders.GetAsync(id)`), also where the member's own
// index cannot: the method's declared return type (T, or Task<T> and
// ValueTask<T> when awaited) names a type some member declares. The
// method is found on the receiver's type, in this member or another, and
// every overload the call can reach must return the same type. The return
// type name is read where the method is declared, so the caller's file need
// not import its namespace. Entries resolve in source order, so a later
// `var y = x.Other()` can use x. names holds var_types entries for the same
// locals and for those of a type no member declares (`ICollection`).
func remoteFactoryLocals(cm *csWorkspaceMember, caller graph.Node, argLists map[string][][]string, resolve func(*csWorkspaceMember, string, string) (remoteType, bool)) (out map[string]remoteType, names []string) {
	raw := caller.Props[parse.PropVarCalls]
	if raw == "" {
		return nil, nil
	}
	declared := map[string][]string{}
	addVarTypes(declared, caller.Props[parse.PropVarTypes])
	out = map[string]remoteType{}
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
			if typeArg == "" {
				return
			}
			if rt, ok := resolve(cm, caller.Path, typeArg); ok {
				out[name] = rt
			} else if rt, ok := cm.declaredType(caller.Path, typeArg); ok {
				out[name] = rt
			}
			names = append(names, name+":"+parse.TypeLeaf(typeArg))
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
		if ret == "" {
			continue
		}
		names = append(names, name+":"+parse.TypeLeaf(ret))
		if rt, ok := owner.declaredType(decl.Path, ret); ok {
			out[name] = rt
		} else if rt, ok := resolve(owner, decl.Path, ret); ok {
			out[name] = rt
		}
	}
	return out, names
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
