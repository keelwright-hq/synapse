package index

import (
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// propCallees stores comma-separated raw AST callee names on a caller node so
// incremental index runs can re-resolve calls even when the caller's file was
// skipped as unchanged.
const propCallees = "callees"

// recordCallees attaches raw AST symbol:<Name> call targets to their caller
// nodes inside res before file persistence.
func recordCallees(res parse.Result) parse.Result {
	byFrom := make(map[graph.NodeID][]string)
	for _, e := range res.Edges {
		if e.Type != parse.EdgeCalls {
			continue
		}
		to := string(e.To)
		if !strings.HasPrefix(to, "symbol:") {
			continue
		}
		name := strings.TrimPrefix(to, "symbol:")
		if name == "" {
			continue
		}
		byFrom[e.From] = append(byFrom[e.From], name)
	}
	if len(byFrom) == 0 {
		return res
	}
	for i := range res.Nodes {
		n := &res.Nodes[i]
		names := byFrom[n.ID]
		if len(names) == 0 {
			continue
		}
		sort.Strings(names)
		dedup := names[:0]
		for _, s := range names {
			if len(dedup) == 0 || dedup[len(dedup)-1] != s {
				dedup = append(dedup, s)
			}
		}
		if n.Props == nil {
			n.Props = map[string]string{}
		}
		n.Props[propCallees] = strings.Join(dedup, ",")
	}
	return res
}

// resolveCalls links unresolved symbol:<Name> call edges to concrete function
// or method definitions across the indexed repository and prunes orphan symbol
// placeholders.
func (idx *Indexer) resolveCalls(log *slog.Logger) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	defsByName := make(map[string][]graph.Node)
	// implsByName leaves out protocol requirements, so the name-based tiers
	// see the same candidates they always did.
	implsByName := make(map[string][]graph.Node)
	// propTypesByFamily holds, per language family with typed receivers,
	// the stored property and field types of each type, by type name.
	// csExts holds the C# extension methods by name; csMembers the names
	// that some C# type declares as an ordinary method.
	csExts := map[string][]csExtension{}
	csMembers := map[string]bool{}
	propTypesByFamily := map[string]map[string]map[string][]string{}
	// csHier holds the C# base lists by type name, for receivers and
	// methods declared on a base type and for dispatch to overrides.
	csHier := newTypeHierarchy()
	typesByFamily := map[string]map[string][]graph.Node{}
	constsByFamily := map[string]map[string][]graph.Node{}
	importsByFile := make(map[string][]string)
	// goPkgs holds the package names declared in each Go directory, so
	// pkg.Name resolves when the package is not named after its directory
	// (go-client/ declaring package client, x/v2 declaring package x).
	goPkgs := goPackageNames{}
	jvmPkgs := map[string]string{}
	csScope := newCSNameScope()
	csHier.scope = csScope
	pyNames := newPyScope()
	pyFuncs := map[string][]graph.Node{}
	goFuncs := map[string][]graph.Node{}
	var callers, typeUsers []graph.Node
	existingSymbols := make(map[graph.NodeID]bool)
	// externals holds the external type stubs (see external_types.go):
	// C# type names used here that no indexed file declares.
	externals := make(map[graph.NodeID]bool)

	err := idx.store.ForEachNode(func(n graph.Node) bool {
		switch n.Kind {
		case parse.KindFunction, parse.KindMethod:
			if n.Kind == parse.KindFunction && n.Name != "" && strings.EqualFold(filepath.Ext(n.Path), ".go") {
				goFuncs[n.Name] = append(goFuncs[n.Name], n)
			}
			if n.Kind == parse.KindFunction && n.Name != "" && languageFamily(n.Path) == "py" {
				pyFuncs[n.Name] = append(pyFuncs[n.Name], n)
			}
			if n.Name != "" {
				defsByName[n.Name] = append(defsByName[n.Name], n)
				if n.Props[parse.PropRequirement] == "" {
					implsByName[n.Name] = append(implsByName[n.Name], n)
				}
			}
		case parse.KindType:
			// Stored properties of a Swift type and its extensions, and C#
			// fields and properties (partial types merge), by type name.
			if fam := typedReceiverFamily(n.Path); fam != "" && n.Name != "" && n.Props[parse.PropVarTypes] != "" {
				byType := propTypesByFamily[fam]
				if byType == nil {
					byType = map[string]map[string][]string{}
					propTypesByFamily[fam] = byType
				}
				if byType[n.Name] == nil {
					byType[n.Name] = map[string][]string{}
				}
				addVarTypes(byType[n.Name], n.Props[parse.PropVarTypes])
			}
			if languageFamily(n.Path) == "cs" && n.Name != "" {
				if n.Props[parse.PropSupertypes] != "" {
					csHier.add(n.Name, n.Props[parse.PropSupertypes])
				}
				if n.Props[parse.PropTypeKind] == "interface" {
					csHier.ifaces[n.Name] = true
				}
				csHier.types[n.Name] = true
				if hasModifier(n, "implicit") {
					csHier.converts[n.Name] = true
				}
			}
			if fam := languageFamily(n.Path); n.Name != "" && fam != "" && n.Props[parse.PropExtension] == "" {
				if typesByFamily[fam] == nil {
					typesByFamily[fam] = map[string][]graph.Node{}
				}
				typesByFamily[fam][n.Name] = append(typesByFamily[fam][n.Name], n)
			}
		case parse.KindConstant:
			if fam := languageFamily(n.Path); n.Name != "" && fam != "" {
				if constsByFamily[fam] == nil {
					constsByFamily[fam] = map[string][]graph.Node{}
				}
				constsByFamily[fam][n.Name] = append(constsByFamily[fam][n.Name], n)
			}
		case parse.KindModule:
			csScope.add(n)
			pyNames.add(n)
		case parse.KindPackage:
			csScope.add(n)
			if strings.EqualFold(filepath.Ext(n.Path), ".go") && n.Name != "" {
				goPkgs.add(filepath.ToSlash(filepath.Dir(n.Path)), n.Name)
			}
			if languageFamily(n.Path) == "jvm" && n.Name != "" {
				jvmPkgs[n.Path] = n.Name
			}
		case parse.KindImport:
			csScope.add(n)
			if n.Path != "" && n.Name != "" {
				importsByFile[n.Path] = append(importsByFile[n.Path], n.Name)
			}
		case parse.KindSymbol:
			existingSymbols[n.ID] = true
		}
		if IsExternalType(n) {
			externals[n.ID] = true
		}
		if n.Props != nil && (n.Props[propCallees] != "" || n.Props[parse.PropMethodGroups] != "") {
			callers = append(callers, n)
		}
		if n.Props != nil && (n.Props[parse.PropTypeRefs] != "" || n.Props[parse.PropSupertypes] != "" || n.Props[parse.PropConstRefs] != "" || hasCSRepoOnlyRefs(n)) {
			typeUsers = append(typeUsers, n)
		}
		return true
	})
	if err != nil {
		return err
	}

	for name, defs := range defsByName {
		for _, d := range defs {
			switch {
			case languageFamily(d.Path) != "cs":
			case d.Props[parse.PropExtends] != "":
				csExts[name] = append(csExts[name], csExtension{method: d, namespaces: csScope.namespaces[d.Path]})
			default:
				csMembers[name] = true
			}
		}
	}

	swiftTypesByName := typesByFamily["swift"]
	byNames := []map[string][]graph.Node{defsByName, implsByName}
	for _, m := range typesByFamily {
		byNames = append(byNames, m)
	}
	for _, m := range constsByFamily {
		byNames = append(byNames, m)
	}
	for _, byName := range byNames {
		for name, defs := range byName {
			sort.Slice(defs, func(i, j int) bool { return defs[i].ID < defs[j].ID })
			byName[name] = defs
		}
	}
	sort.Slice(callers, func(i, j int) bool { return callers[i].ID < callers[j].ID })

	jvm := newJVMCallResolver(typesByFamily["jvm"], defsByName, importsByFile, jvmPkgs)
	for _, caller := range callers {
		calleeNames := strings.Split(caller.Props[propCallees], ",")
		isCS := languageFamily(caller.Path) == "cs"
		var argLists map[string][][]string
		if isCS {
			argLists = parseCallArgs(caller.Props[parse.PropCallArgs])
			caller = typeFactoryLocals(caller, argLists, defsByName, implsByName, propTypesByFamily["cs"], csHier, importsByFile[caller.Path])
		}
		desired := make(map[graph.NodeID]string, len(calleeNames))
		// via marks a desired target reached only by dispatch: the method the
		// call names, whose override or implementation the target is.
		via := map[graph.NodeID]graph.NodeID{}
		// tied marks a desired target reached only as one of several
		// overloads the call fits equally well (MatchTiedOverload).
		tied := map[graph.NodeID]bool{}
		// extension marks a desired target reached only as an extension
		// method (MatchExtension).
		extension := map[graph.NodeID]bool{}
		// group marks a desired target only passed as an argument, never
		// called by name (MatchMethodGroup).
		group := map[graph.NodeID]bool{}
		direct := func(id graph.NodeID, prov string) {
			desired[id] = prov
			delete(via, id)
			delete(tied, id)
			delete(extension, id)
		}
		fileImports := importsByFile[caller.Path]

		// tied links a C# call to each overload it fits equally well.
		tiedTo := func(matches []graph.Node, recvType string) {
			for _, m := range matches {
				if m.ID == caller.ID {
					continue
				}
				if _, seen := desired[m.ID]; !seen {
					desired[m.ID] = parse.ProvenanceInferred
					tied[m.ID] = true
				}
				if recvType == "" {
					continue
				}
				for _, impl := range dispatchTargets(caller, m, recvType, defsByName[m.Name], csHier) {
					if _, seen := desired[impl]; !seen && impl != caller.ID {
						desired[impl] = parse.ProvenanceInferred
						via[impl] = m.ID
						tied[impl] = true
					}
				}
			}
		}
		typedCalls := parseTypedCalls(caller.Props[parse.PropTypedCalls])
		resolveOne := func(calleeName string, args []string) error {
			called := calleeName
			if isCS && strings.HasPrefix(calleeName, "this.") && !strings.Contains(calleeName[len("this."):], ".") {
				// `this.M()` is `M()`: the caller's type or a base type.
				calleeName = calleeName[len("this."):]
			}
			_, memberName := splitCalleeQualifier(calleeName)
			typedDefs, nameDefs := defsByName[memberName], implsByName[memberName]
			if isCS {
				typedDefs, nameDefs = takesArgs(typedDefs, args), takesArgs(nameDefs, args)
				if !strings.Contains(calleeName, ".") && callsLibraryBase(caller, nameDefs, args, propTypesByFamily["cs"], csHier) {
					typedDefs, nameDefs = nil, nil
				}
				if !strings.Contains(calleeName, ".") {
					nameDefs = bareCallable(caller, nameDefs, csHier)
				}
				typedDefs = narrowOverloads(caller, typedDefs, args, propTypesByFamily["cs"], csHier)
				nameDefs = narrowOverloads(caller, nameDefs, args, propTypesByFamily["cs"], csHier)
				if m, recvType := typedReceiverMatches(caller, calleeName, typedDefs, propTypesByFamily["cs"], csHier); overloadsTie(caller, m, args, propTypesByFamily["cs"], csHier) {
					tiedTo(m, recvType)
					return nil
				}
			}
			// A Swift or C# call through a value with a declared type goes to
			// that type's method. A concrete type (or a C# interface) settles
			// it; a Swift protocol requirement is recorded next to whatever the
			// name-based tiers find.
			typedOK := false
			if fam := typedReceiverFamily(caller.Path); fam != "" {
				var hier *typeHierarchy
				if fam == "cs" {
					hier = csHier
				}
				if id, impls, ok := pickTypedReceiver(caller, calleeName, typedDefs, propTypesByFamily[fam], hier); ok {
					typedOK = true
					if id != caller.ID {
						direct(id, parse.ProvenanceInferred)
					}
					for _, impl := range impls {
						if _, seen := desired[impl]; !seen && impl != caller.ID {
							desired[impl] = parse.ProvenanceInferred
							via[impl] = id
						}
					}
					if !isRequirementIn(typedDefs, id) {
						return nil
					}
				}
			}
			var (
				targetID graph.NodeID
				prov     string
				ok       bool
			)
			switch languageFamily(caller.Path) {
			case "clj":
				targetID, prov, ok = pickClojureTarget(caller, calleeName, typedDefs, fileImports)
			case "py":
				t, found := pickPythonCall(caller, calleeName, defsByName, pyFuncs, typesByFamily["py"], pyNames)
				targetID, prov, ok = t.ID, parse.ProvenanceInferred, found == pyResolved
				if t.Path == caller.Path {
					prov = parse.ProvenanceExtracted
				}
				if found == pyUnknown {
					targetID, prov, ok = pickCalleeTarget(caller, calleeName, nameDefs, fileImports, goPkgs)
				}
			default:
				targetID, prov, ok = pickCalleeTarget(caller, calleeName, nameDefs, fileImports, goPkgs)
			}
			if !ok && isSwiftPath(caller.Path) {
				targetID, prov, ok = pickSwiftModuleTarget(caller, calleeName, nameDefs, swiftTypesByName)
			}
			if ok {
				if targetID != caller.ID {
					direct(targetID, prov)
				}
				return nil
			}
			if typedOK {
				return nil
			}
			if isCS && !strings.Contains(calleeName, ".") {
				// A bare call to a member of the caller's type or of a base
				// type in another directory, or to overloads that tie.
				own := csSelfMethods(caller, nameDefs, csHier)
				if len(own) == 1 && own[0].ID != caller.ID {
					direct(own[0].ID, parse.ProvenanceInferred)
					return nil
				}
				if overloadsTie(caller, own, args, propTypesByFamily["cs"], csHier) {
					tiedTo(own, "")
					return nil
				}
			}
			if q, _ := splitCalleeQualifier(calleeName); isCS && csHier.types[q] {
				// A static call that several overloads fit: `Mapper.From(x)`.
				if own := csMethodsOn(q, nameDefs, csHier); overloadsTie(caller, own, args, propTypesByFamily["cs"], csHier) {
					tiedTo(own, "")
					return nil
				}
			}
			if exts := csExts[memberName]; isCS && len(exts) > 0 {
				if typ, ok := csCallReceiver(caller, called, propTypesByFamily["cs"], csHier); ok {
					n, argTypes := csExtensionArgs(caller, args, propTypesByFamily["cs"], csHier)
					picked := pickExtension(nil, caller, exts, csHier.receiver(typ), argTypes, n, csScope, csHier, func(t string) bool { return csHier.types[t] }, csMembers[memberName])
					for _, m := range picked {
						if _, seen := desired[m.ID]; !seen {
							desired[m.ID] = parse.ProvenanceInferred
							extension[m.ID] = true
							tied[m.ID] = len(picked) > 1
						}
					}
					if len(picked) > 0 {
						return nil
					}
				}
			}
			symID := graph.NodeID("symbol:" + calleeName)
			if !existingSymbols[symID] {
				if err := idx.store.PutNode(graph.Node{
					ID:   symID,
					Kind: parse.KindSymbol,
					Name: calleeName,
				}); err != nil {
					return err
				}
				existingSymbols[symID] = true
			}
			direct(symID, parse.ProvenanceExtracted)
			return nil
		}
		for _, calleeName := range calleeNames {
			calleeName = strings.TrimSpace(calleeName)
			if calleeName == "" {
				continue
			}
			if calls := typedCalls[calleeName]; len(calls) > 0 {
				// Java calls through a variable with a declared type.
				all := true
				for _, c := range calls {
					matches, recvType, ok := jvm.resolve(caller, calleeName, c)
					if !ok {
						all = false
						continue
					}
					for _, m := range matches {
						if len(matches) == 1 {
							if m.ID != caller.ID {
								direct(m.ID, parse.ProvenanceInferred)
							}
						} else if _, seen := desired[m.ID]; !seen && m.ID != caller.ID {
							desired[m.ID] = parse.ProvenanceInferred
							tied[m.ID] = true
						}
						for _, impl := range jvm.dispatch(caller, m, recvType) {
							if _, seen := desired[impl]; !seen && impl != caller.ID {
								desired[impl] = parse.ProvenanceInferred
								via[impl] = m.ID
								if len(matches) > 1 {
									tied[impl] = true
								}
							}
						}
					}
				}
				if all {
					continue
				}
			}
			// Each distinct argument list is a call of its own: `Save()` and
			// `Save(order)` may go to different overloads.
			passes := argLists[calleeName]
			if len(passes) == 0 {
				passes = [][]string{nil}
			}
			for _, args := range passes {
				if err := resolveOne(calleeName, args); err != nil {
					return err
				}
			}
		}

		// Method groups come last: a target the caller also calls by name
		// keeps its plain call edge.
		if isCS && caller.Props[parse.PropMethodGroups] != "" {
			for _, name := range strings.Split(caller.Props[parse.PropMethodGroups], ",") {
				matches, recvType := methodGroupTargets(caller, name, defsByName, propTypesByFamily["cs"], csHier)
				if len(matches) > 1 {
					// Which overload depends on the parameter's delegate type.
					tiedTo(matches, recvType)
					continue
				}
				for _, m := range matches {
					if m.ID == caller.ID {
						continue
					}
					if _, seen := desired[m.ID]; !seen {
						desired[m.ID] = parse.ProvenanceInferred
						group[m.ID] = true
					}
					if recvType == "" {
						continue
					}
					for _, impl := range dispatchTargets(caller, m, recvType, defsByName[m.Name], csHier) {
						if _, seen := desired[impl]; !seen && impl != caller.ID {
							desired[impl] = parse.ProvenanceInferred
							via[impl] = m.ID
							group[impl] = true
						}
					}
				}
			}
		}

		if languageFamily(caller.Path) == "py" && caller.Props[parse.PropMethodGroups] != "" {
			for _, name := range strings.Split(caller.Props[parse.PropMethodGroups], ",") {
				m, ok := pickPythonPassed(caller, name, defsByName, pyFuncs, typesByFamily["py"], pyNames)
				if !ok || m.ID == caller.ID {
					continue
				}
				if _, seen := desired[m.ID]; !seen {
					desired[m.ID] = parse.ProvenanceInferred
					group[m.ID] = true
				}
			}
		}

		outEdges, err := idx.store.OutEdges(caller.ID, parse.EdgeCalls)
		if err != nil {
			return err
		}
		for _, e := range outEdges {
			if _, keep := desired[e.To]; !keep {
				if err := idx.store.DeleteEdge(caller.ID, e.To, parse.EdgeCalls); err != nil {
					return err
				}
			}
		}

		targetIDs := make([]graph.NodeID, 0, len(desired))
		for id := range desired {
			targetIDs = append(targetIDs, id)
		}
		sort.Slice(targetIDs, func(i, j int) bool { return targetIDs[i] < targetIDs[j] })
		for _, to := range targetIDs {
			props := map[string]string{parse.PropProvenance: desired[to]}
			if v, ok := via[to]; ok {
				props[parse.PropDispatch] = parse.DispatchImplementation
				props[parse.PropVia] = string(v)
			}
			if group[to] {
				props[parse.PropMatch] = parse.MatchMethodGroup
			}
			if extension[to] {
				props[parse.PropMatch] = parse.MatchExtension
			}
			if tied[to] {
				props[parse.PropMatch] = parse.MatchTiedOverload
			}
			if err := idx.store.PutEdge(graph.Edge{
				From:  caller.ID,
				To:    to,
				Type:  parse.EdgeCalls,
				Props: props,
			}); err != nil {
				return err
			}
		}
	}

	// external makes (once) the stub for a C# type name no indexed file
	// declares, so its users can be listed.
	external := func(name string) (graph.NodeID, bool, error) {
		if !externalTypeCandidate(name) {
			return "", false, nil
		}
		id := ExternalTypeID(name)
		if !externals[id] {
			if err := idx.store.PutNode(externalTypeNode(idx.repo, name)); err != nil {
				return "", false, err
			}
			externals[id] = true
		}
		return id, true, nil
	}
	sort.Slice(typeUsers, func(i, j int) bool { return typeUsers[i].ID < typeUsers[j].ID })
	for _, user := range typeUsers {
		fam := languageFamily(user.Path)
		ext := external
		if fam != "cs" {
			ext = nil
		}
		if err := idx.resolveTypeEdges(user, typesByFamily[fam], constsByFamily[fam], constScope{imports: importsByFile[user.Path], goPkgs: goPkgs, goFuncs: goFuncs, jvmPkgs: jvmPkgs, cs: csScope, py: pyNames}, ext); err != nil {
			return err
		}
	}

	// Prune external type stubs nothing uses any more.
	extIDs := make([]graph.NodeID, 0, len(externals))
	for id := range externals {
		extIDs = append(extIDs, id)
	}
	sort.Slice(extIDs, func(i, j int) bool { return extIDs[i] < extIDs[j] })
	for _, id := range extIDs {
		inEdges, err := idx.store.InEdges(id, "")
		if err != nil {
			return err
		}
		if len(inEdges) > 0 {
			continue
		}
		if err := idx.store.DeleteNode(id); err != nil && err != graph.ErrNotFound {
			return err
		}
	}

	// Prune orphan symbol:<Name> nodes that no longer have any incident edges.
	symIDs := make([]graph.NodeID, 0, len(existingSymbols))
	for id := range existingSymbols {
		symIDs = append(symIDs, id)
	}
	sort.Slice(symIDs, func(i, j int) bool { return symIDs[i] < symIDs[j] })
	for _, symID := range symIDs {
		inEdges, err := idx.store.InEdges(symID, "")
		if err != nil {
			return err
		}
		if len(inEdges) > 0 {
			continue
		}
		outEdges, err := idx.store.OutEdges(symID, "")
		if err != nil {
			return err
		}
		if len(outEdges) > 0 {
			continue
		}
		if err := idx.store.DeleteNode(symID); err != nil && err != graph.ErrNotFound {
			return err
		}
	}
	return nil
}

// resolveTypeEdges links a declaration's recorded type names to type nodes:
// type_refs become references edges and supertypes become inherits edges.
// Names resolve within the declaration's language family (typesByName), and
// only when exactly one repo type declares them (String, Codable, Promise
// produce no edge and no placeholder node). Go, Java, Kotlin, Python and C#
// look in the file's own scope first (pickGoType, pickJVMType,
// pickPythonType, csNameScope).
//
// const_refs also become references edges, to the one constant of that name:
// in the same directory for a bare Go name, in the directory of package
// pkg for pkg.Name, through pickMemberConstant for C#, Java and Kotlin, and
// anywhere in the language family otherwise.
//
// external, when set (C#), gives the stub for a name no repo type declares;
// a name declared more than once stays unlinked.
func (idx *Indexer) resolveTypeEdges(user graph.Node, typesByName, constsByName map[string][]graph.Node, scope constScope, external func(string) (graph.NodeID, bool, error)) error {
	for _, spec := range []struct {
		prop string
		typ  graph.EdgeType
	}{
		{parse.PropTypeRefs, parse.EdgeReferences},
		{parse.PropSupertypes, parse.EdgeInherits},
	} {
		desired := map[graph.NodeID]string{}
		for _, name := range strings.Split(user.Props[spec.prop], ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if strings.EqualFold(filepath.Ext(user.Path), ".go") {
				if t, ok := pickGoType(user, name, typesByName, scope); ok {
					prov := parse.ProvenanceInferred
					if t.Path == user.Path {
						prov = parse.ProvenanceExtracted
					}
					desired[t.ID] = prov
				}
				continue
			}
			if languageFamily(user.Path) == "jvm" {
				// Java and Kotlin: only a type in scope (same file, an import,
				// the same package), never the one repo type of that name.
				t, ok := pickJVMType(user, name, typesByName, scope)
				if !ok || t.ID == user.ID || (user.Kind == parse.KindModule && t.Path == user.Path) {
					continue
				}
				prov := parse.ProvenanceInferred
				if t.Path == user.Path {
					prov = parse.ProvenanceExtracted
				}
				desired[t.ID] = prov
				continue
			}
			// used is the name as recorded: with its target for a C# alias.
			used, aliased := name, false
			if languageFamily(user.Path) == "cs" {
				leaf, target := parse.SplitAliasedType(name)
				name, aliased = leaf, target != ""
			}
			types := typesByName[name]
			if languageFamily(user.Path) == "py" {
				// The class the file's own imports lead to, so a second class
				// of that name (a test fake) does not hide the first.
				types = nil
				if t, ok := pickPythonType(user, name, typesByName, scope.py); ok {
					types = []graph.Node{t}
				}
			}
			if len(types) == 0 && external != nil {
				id, ok, err := external(name)
				if err != nil {
					return err
				}
				if ok {
					desired[id] = parse.ProvenanceInferred
				}
				continue
			}
			if scope.cs != nil && languageFamily(user.Path) == "cs" && (len(types) > 1 || aliased) {
				// Same-named C# types: the one C# name lookup finds from
				// this file (own namespace, then usings), if exactly one.
				// A name from a using alias means only the alias target.
				if t, _, ok := scope.cs.pick(user.Path, used, types, func(t graph.Node) []string { return scope.cs.namespaces[t.Path] }); ok {
					types = []graph.Node{t}
				} else if aliased {
					continue
				}
			}
			if len(types) != 1 || types[0].ID == user.ID {
				continue
			}
			// A module using a type it declares itself says nothing about impact.
			if user.Kind == parse.KindModule && types[0].Path == user.Path {
				continue
			}
			prov := parse.ProvenanceInferred
			if types[0].Path == user.Path {
				prov = parse.ProvenanceExtracted
			}
			desired[types[0].ID] = prov
		}
		if spec.typ == parse.EdgeReferences && languageFamily(user.Path) == "cs" {
			// Attributes and nameof(...) link to repo types only.
			for _, cands := range csRepoOnlyRefs(user) {
				t, ok := pickCSRepoOnlyType(cands, typesByName)
				if !ok || t.ID == user.ID || (user.Kind == parse.KindModule && t.Path == user.Path) {
					continue
				}
				prov := parse.ProvenanceInferred
				if t.Path == user.Path {
					prov = parse.ProvenanceExtracted
				}
				desired[t.ID] = prov
			}
		}
		if spec.typ == parse.EdgeReferences {
			for _, ref := range strings.Split(user.Props[parse.PropConstRefs], ",") {
				ref = strings.TrimSpace(ref)
				c, ok := pickConstant(user, ref, constsByName, scope)
				if !ok {
					// A Go name that is no constant may be a function used
					// as a value.
					c, ok = pickGoFuncValue(user, ref, scope)
				}
				if !ok || ((user.Kind == parse.KindModule || user.Kind == parse.KindPackage) && c.Path == user.Path) {
					continue
				}
				// A type using its own constant (a field initializer) says
				// nothing about impact either.
				if user.Kind == parse.KindType && c.Path == user.Path && c.Props[parse.PropConstContainer] == user.Name {
					continue
				}
				prov := parse.ProvenanceInferred
				if c.Path == user.Path {
					prov = parse.ProvenanceExtracted
				}
				desired[c.ID] = prov
			}
		}
		existing, err := idx.store.OutEdges(user.ID, spec.typ)
		if err != nil {
			return err
		}
		for _, e := range existing {
			if _, keep := desired[e.To]; !keep {
				if err := idx.store.DeleteEdge(e.From, e.To, e.Type); err != nil && err != graph.ErrNotFound {
					return err
				}
			}
		}
		targets := make([]graph.NodeID, 0, len(desired))
		for id := range desired {
			targets = append(targets, id)
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i] < targets[j] })
		for _, to := range targets {
			if err := idx.store.PutEdge(graph.Edge{
				From:  user.ID,
				To:    to,
				Type:  spec.typ,
				Props: map[string]string{parse.PropProvenance: desired[to]},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// pickConstant resolves one const_refs entry to a constant node.
func pickConstant(user graph.Node, ref string, constsByName map[string][]graph.Node, scope constScope) (graph.Node, bool) {
	if ref == "" || len(constsByName) == 0 {
		return graph.Node{}, false
	}
	qualifier, name := "", ref
	if i := strings.LastIndexByte(ref, '.'); i >= 0 {
		qualifier, name = ref[:i], ref[i+1:]
	}
	cands := constsByName[name]
	if len(cands) == 0 {
		return graph.Node{}, false
	}
	switch languageFamily(user.Path) {
	case "cs", "jvm":
		return pickMemberConstant(user, qualifier, cands, scope.imports)
	}
	if strings.EqualFold(filepath.Ext(user.Path), ".go") {
		userDir := filepath.ToSlash(filepath.Dir(user.Path))
		var hit []graph.Node
		for _, c := range cands {
			dir := filepath.ToSlash(filepath.Dir(c.Path))
			if qualifier == "" && dir == userDir || qualifier != "" && scope.goPkgs.named(dir, qualifier) && dir != userDir {
				hit = append(hit, c)
			}
		}
		cands = hit
	}
	if len(cands) != 1 {
		return graph.Node{}, false
	}
	return cands[0], true
}

func splitCalleeQualifier(calleeName string) (qualifier, member string) {
	if i := strings.LastIndex(calleeName, "::"); i >= 0 {
		return calleeName[:i], calleeName[i+2:]
	}
	if i := strings.LastIndexByte(calleeName, '.'); i >= 0 {
		return calleeName[:i], calleeName[i+1:]
	}
	return "", calleeName
}

func pickCalleeTarget(caller graph.Node, calleeName string, candidates []graph.Node, fileImports []string, goPkgs goPackageNames) (graph.NodeID, string, bool) {
	if len(candidates) == 0 {
		return "", "", false
	}

	qualifier, _ := splitCalleeQualifier(calleeName)
	isBare := qualifier == ""

	if isBare {
		// Tier 1: Same file.
		var sameFile []graph.Node
		for _, c := range candidates {
			if c.Path == caller.Path {
				sameFile = append(sameFile, c)
			}
		}
		if len(sameFile) == 1 {
			return sameFile[0].ID, parse.ProvenanceExtracted, true
		}
		if len(sameFile) > 1 {
			if id, ok := disambiguateCandidates(caller, sameFile); ok {
				return id, parse.ProvenanceExtracted, true
			}
			return "", "", false
		}

		// Tier 1b: Same receiver type across files (e.g. Swift extensions, C# partial types).
		if recv := implicitSelfReceiver(caller); recv != "" {
			var sameRecv []graph.Node
			for _, c := range candidates {
				if methodReceiver(c) == recv {
					sameRecv = append(sameRecv, c)
				}
			}
			if len(sameRecv) == 1 {
				return sameRecv[0].ID, parse.ProvenanceInferred, true
			}
			if len(sameRecv) > 1 {
				return "", "", false
			}
		}

		// Tier 2: Same directory / package.
		callerDir := filepath.ToSlash(filepath.Dir(caller.Path))
		var sameDir []graph.Node
		for _, c := range candidates {
			if filepath.ToSlash(filepath.Dir(c.Path)) == callerDir {
				sameDir = append(sameDir, c)
			}
		}
		if len(sameDir) == 1 {
			return sameDir[0].ID, parse.ProvenanceInferred, true
		}
		if len(sameDir) > 1 {
			if id, ok := disambiguateCandidates(caller, sameDir); ok {
				return id, parse.ProvenanceInferred, true
			}
			return "", "", false
		}
	}

	// Tier 3: Imported package / module.
	if len(fileImports) > 0 {
		var imported []graph.Node
		for _, c := range candidates {
			if matchesImport(caller.Path, c.Path, qualifier, fileImports, goPkgs) {
				imported = append(imported, c)
			}
		}
		if len(imported) == 1 {
			return imported[0].ID, parse.ProvenanceInferred, true
		}
		if len(imported) > 1 {
			if id, ok := disambiguateCandidates(caller, imported); ok {
				return id, parse.ProvenanceInferred, true
			}
			return "", "", false
		}
	}

	// Tier 3b: Type-qualified call (Type.method, Type.shared.method, self.method)
	// where exactly one candidate's receiver is named by the qualifier.
	if !isBare {
		if id, ok := pickByQualifierReceiver(caller, qualifier, candidates); ok {
			return id, parse.ProvenanceInferred, true
		}
	}

	// Tier 4: Unique top-level function across the repository (excluding common language builtins).
	if isBare && !isCommonBuiltin(calleeName) && len(candidates) == 1 && candidates[0].Kind == parse.KindFunction {
		return candidates[0].ID, parse.ProvenanceInferred, true
	}

	return "", "", false
}

// pickByQualifierReceiver matches a qualified call to the one candidate method
// whose receiver type is a segment of the qualifier. Bare "self" and "this"
// qualifiers stand for the caller's own receiver; chained field accesses like
// "self.store.refreshAll" do not map "self" to the caller's receiver.
func pickByQualifierReceiver(caller graph.Node, qualifier string, candidates []graph.Node) (graph.NodeID, bool) {
	segs := map[string]bool{}
	switch qualifier {
	case "self", "this", "Self":
		if recv := methodReceiver(caller); recv != "" {
			segs[recv] = true
		}
	default:
		for i, seg := range strings.FieldsFunc(qualifier, func(r rune) bool { return r == '.' || r == ':' }) {
			switch seg {
			case "self", "this":
				// Property chain on self/this: the method receiver is the property, not caller.
			case "Self":
				if i == 0 {
					if recv := methodReceiver(caller); recv != "" {
						segs[recv] = true
					}
				}
			default:
				segs[seg] = true
			}
		}
	}
	var match []graph.Node
	for _, c := range candidates {
		if c.Kind == parse.KindMethod && segs[methodReceiver(c)] {
			match = append(match, c)
		}
	}
	if len(match) == 1 {
		return match[0].ID, true
	}
	return "", false
}

// pickSwiftModuleTarget resolves calls the generic tiers cannot: every file in a
// Swift module sees every other without imports, so a name that is unique among
// the repository's Swift declarations is taken as the target. Bare calls to a
// type name are initializers and link to the type. Qualifiers rooted at an
// unknown capitalized name are treated as external types and left unresolved.
func pickSwiftModuleTarget(caller graph.Node, calleeName string, candidates []graph.Node, swiftTypesByName map[string][]graph.Node) (graph.NodeID, string, bool) {
	qualifier, member := splitCalleeQualifier(calleeName)
	var swiftDefs []graph.Node
	for _, c := range candidates {
		if isSwiftPath(c.Path) {
			swiftDefs = append(swiftDefs, c)
		}
	}

	if qualifier == "" {
		if recv := methodReceiver(caller); recv != "" {
			var sameRecv []graph.Node
			for _, c := range swiftDefs {
				if methodReceiver(c) == recv {
					sameRecv = append(sameRecv, c)
				}
			}
			if len(sameRecv) == 1 {
				return sameRecv[0].ID, parse.ProvenanceInferred, true
			}
		}
		if len(swiftDefs) == 1 {
			return swiftDefs[0].ID, parse.ProvenanceInferred, true
		}
		if len(swiftDefs) == 0 {
			if types := swiftTypesByName[member]; len(types) == 1 {
				return types[0].ID, parse.ProvenanceInferred, true
			}
		}
		return "", "", false
	}

	switch qualifier {
	case "self", "this", "Self", "super":
		// Direct receiver calls were already checked against caller's receiver by Tier 3b.
		return "", "", false
	}

	root := qualifier
	if i := strings.IndexByte(root, '.'); i >= 0 {
		root = root[:i]
	}
	if root == "" || root == "_" {
		return "", "", false
	}
	if unicode.IsUpper([]rune(root)[0]) {
		if len(swiftTypesByName[root]) == 0 {
			return "", "", false
		}
		// A direct Type.method() call was already checked against Type by Tier 3b;
		// do not fall through to an unrelated type's method of the same name.
		if !strings.Contains(qualifier, ".") {
			if member == "init" && len(swiftDefs) == 0 && len(swiftTypesByName[qualifier]) == 1 {
				return swiftTypesByName[qualifier][0].ID, parse.ProvenanceInferred, true
			}
			return "", "", false
		}
	}
	if len(swiftDefs) == 1 {
		return swiftDefs[0].ID, parse.ProvenanceInferred, true
	}
	if len(swiftDefs) > 1 {
		lastSeg := qualifier
		if i := strings.LastIndexByte(lastSeg, '.'); i >= 0 {
			lastSeg = lastSeg[i+1:]
		}
		// Match the property name to the end of the receiver type, so
		// `repository.save` picks WeatherRepository.save; ambiguity stays unresolved.
		lastSeg = strings.ToLower(lastSeg)
		var byPropName []graph.Node
		for _, c := range swiftDefs {
			if lastSeg != "" && strings.HasSuffix(strings.ToLower(methodReceiver(c)), lastSeg) {
				byPropName = append(byPropName, c)
			}
		}
		if len(byPropName) == 1 {
			return byPropName[0].ID, parse.ProvenanceInferred, true
		}
	}
	return "", "", false
}

// addVarTypes adds the "name:Type" pairs of a var_types prop to byName.
func addVarTypes(byName map[string][]string, raw string) {
	for _, pair := range strings.Split(raw, ",") {
		name, typ, ok := strings.Cut(pair, ":")
		if !ok || name == "" || typ == "" {
			continue
		}
		known := false
		for _, t := range byName[name] {
			if t == typ {
				known = true
			}
		}
		if !known {
			byName[name] = append(byName[name], typ)
		}
	}
}

// typedReceiverFamily returns the language family whose extractor records
// var_types (Swift, C#, Go), or "".
func typedReceiverFamily(p string) string {
	switch fam := languageFamily(p); fam {
	case "swift", "cs", "go":
		return fam
	}
	return ""
}

// varTypes returns the declared types of the variable name as caller sees
// it: a parameter or local (unless viaSelf), else a field or property of the
// caller's type or, with a hierarchy, of its nearest base type declaring it.
func varTypes(caller graph.Node, name string, viaSelf bool, propTypes map[string]map[string][]string, hier *typeHierarchy) []string {
	var types []string
	if !viaSelf {
		local := map[string][]string{}
		addVarTypes(local, caller.Props[parse.PropVarTypes])
		types = local[name]
	}
	if len(types) == 0 {
		if recv := methodReceiver(caller); recv != "" {
			types = propTypes[recv][name]
			if len(types) == 0 && hier != nil {
				// A field or property inherited from a base type.
				for _, level := range hier.ancestors(recv) {
					var found []string
					for _, base := range level {
						for _, t := range propTypes[base][name] {
							if !containsString(found, t) {
								found = append(found, t)
							}
						}
					}
					if len(found) > 0 {
						types = found
						break
					}
				}
			}
		}
	}
	// Same-named classes share their fields here: one written with a using
	// alias and one without still give one name.
	if len(types) > 1 {
		leaf := parse.TypeLeaf(types[0])
		for _, t := range types[1:] {
			if parse.TypeLeaf(t) != leaf {
				return types
			}
		}
		return []string{leaf}
	}
	return types
}

// pickTypedReceiver resolves `x.method()` and `self.x.method()` (C#
// `this.x.method()`, Go `recv.method()`) through the declared type of x: a
// receiver, parameter or local of
// the caller, or a stored property or field of the caller's type. It links
// only when x has exactly one known type and that type declares exactly one
// method of the name in the caller's language family. A Swift protocol type
// gives its requirement; a C# interface gives its method.
//
// With a C# hierarchy (hier non-nil), a field declared on a base type of the
// caller's type and a method declared on a base type of x's type also
// resolve, nearest base first, and impls lists the methods that override or
// implement the target on types inheriting x's type (see dispatchTargets).
func pickTypedReceiver(caller graph.Node, calleeName string, candidates []graph.Node, propTypes map[string]map[string][]string, hier *typeHierarchy) (graph.NodeID, []graph.NodeID, bool) {
	match, recvType := typedReceiverMatches(caller, calleeName, candidates, propTypes, hier)
	if len(match) != 1 {
		return "", nil, false
	}
	var impls []graph.NodeID
	if hier != nil {
		impls = dispatchTargets(caller, match[0], recvType, candidates, hier)
	}
	return match[0].ID, impls, true
}

// typedReceiverMatches returns the methods pickTypedReceiver chooses from:
// those of the name declared on the one known type of the receiver, or on
// its nearest base type that declares any, and that type's name.
func typedReceiverMatches(caller graph.Node, calleeName string, candidates []graph.Node, propTypes map[string]map[string][]string, hier *typeHierarchy) ([]graph.Node, string) {
	qualifier, _ := splitCalleeQualifier(calleeName)
	if qualifier == "" {
		return nil, ""
	}
	segs := strings.Split(qualifier, ".")
	self := "self"
	if languageFamily(caller.Path) == "cs" {
		self = "this"
	}
	viaSelf := segs[0] == self
	if viaSelf {
		segs = segs[1:]
	}
	if len(segs) != 1 {
		return nil, ""
	}
	name := strings.TrimRight(segs[0], "?!")
	if name == "" {
		return nil, ""
	}
	types := varTypes(caller, name, viaSelf, propTypes, hier)
	if len(types) != 1 {
		return nil, ""
	}
	fam := languageFamily(caller.Path)
	recvType := types[0]
	if fam == "cs" && hier != nil {
		candidates = hier.scope.onTarget(caller.Path, recvType, candidates)
		recvType = parse.TypeLeaf(recvType)
	}
	// Go records only types of the caller's own package, so the method is
	// declared in the caller's directory.
	callerDir := filepath.ToSlash(filepath.Dir(caller.Path))
	declaredOn := func(owners []string) []graph.Node {
		var match []graph.Node
		for _, c := range candidates {
			if fam == "go" && filepath.ToSlash(filepath.Dir(c.Path)) != callerDir {
				continue
			}
			if c.Kind == parse.KindMethod && languageFamily(c.Path) == fam && containsString(owners, methodReceiver(c)) {
				match = append(match, c)
			}
		}
		return match
	}
	match := declaredOn([]string{recvType})
	if len(match) == 0 && hier != nil {
		// A method inherited from a base type: the nearest level decides.
		for _, level := range hier.ancestors(recvType) {
			if match = declaredOn(level); len(match) > 0 {
				break
			}
		}
	}
	return match, recvType
}

// methodSig returns the parameter list in a method node ID ("(string,int)"),
// or "".
func methodSig(n graph.Node) string {
	id := string(n.ID)
	if i := strings.LastIndexByte(id, '#'); i >= 0 {
		id = id[i+1:]
	}
	if j := strings.IndexByte(id, '('); j >= 0 {
		return id[j:]
	}
	return ""
}

// typeHierarchy holds base lists by type name (partial declarations merge).
type typeHierarchy struct {
	supers map[string][]string
	subs   map[string][]string
	// ifaces holds the names declared as interfaces; types every declared name.
	ifaces map[string]bool
	types  map[string]bool
	// converts holds the C# types that declare an implicit conversion.
	converts map[string]bool
	// scope tells the target of a using alias from other types of its name.
	scope *csNameScope
	// all, when set, is the hierarchy of every workspace member's types, and
	// props the types of their fields and properties. Whether an argument
	// fits a parameter is decided with them.
	all   *typeHierarchy
	props map[string]map[string][]string
}

// closed reports whether the index holds every type that name inherits.
func (h *typeHierarchy) closed(name string) bool {
	if !h.types[name] {
		return false
	}
	for _, level := range h.ancestors(name) {
		for _, t := range level {
			if !h.types[t] {
				return false
			}
		}
	}
	return true
}

// memberType returns the one type of the field or property name of type typ,
// its own or inherited, or "".
func (h *typeHierarchy) memberType(typ, name string, propTypes map[string]map[string][]string) string {
	if h.all != nil {
		h, propTypes = h.all, h.all.props
	}
	for _, level := range append([][]string{{typ}}, h.ancestors(typ)...) {
		var found []string
		for _, t := range level {
			for _, p := range propTypes[t][name] {
				if p = parse.TypeLeaf(p); !containsString(found, p) {
					found = append(found, p)
				}
			}
		}
		if len(found) == 1 {
			return found[0]
		} else if len(found) > 1 {
			return ""
		}
	}
	return ""
}

func newTypeHierarchy() *typeHierarchy {
	return &typeHierarchy{supers: map[string][]string{}, subs: map[string][]string{}, ifaces: map[string]bool{}, types: map[string]bool{}, converts: map[string]bool{}}
}

// add records the comma-separated supertypes of the type named name.
func (h *typeHierarchy) add(name, raw string) {
	for _, s := range strings.Split(raw, ",") {
		s = parse.TypeLeaf(strings.TrimSpace(s))
		if s == "" || s == name || containsString(h.supers[name], s) {
			continue
		}
		h.supers[name] = append(h.supers[name], s)
		h.subs[s] = append(h.subs[s], name)
	}
}

// ancestors returns the supertypes of name level by level, nearest first,
// each type once.
func (h *typeHierarchy) ancestors(name string) [][]string {
	seen := map[string]bool{name: true}
	var levels [][]string
	cur := []string{name}
	for len(cur) > 0 {
		var next []string
		for _, t := range cur {
			for _, s := range h.supers[t] {
				if !seen[s] {
					seen[s] = true
					next = append(next, s)
				}
			}
		}
		if len(next) > 0 {
			levels = append(levels, next)
		}
		cur = next
	}
	return levels
}

// descendants returns every type that inherits name, directly or not, sorted.
func (h *typeHierarchy) descendants(name string) []string {
	seen := map[string]bool{name: true}
	var out []string
	stack := []string{name}
	for len(stack) > 0 {
		t := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, s := range h.subs[t] {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
				stack = append(stack, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

func containsString(xs []string, x string) bool {
	for _, s := range xs {
		if s == x {
			return true
		}
	}
	return false
}

// isRequirementIn reports whether id is a protocol requirement among nodes.
func isRequirementIn(nodes []graph.Node, id graph.NodeID) bool {
	for _, n := range nodes {
		if n.ID == id {
			return n.Props[parse.PropRequirement] != ""
		}
	}
	return false
}

// methodReceiver returns the receiver type encoded in a method node ID
// ("method:path#Recv.name" or "method:path#Recv.name(sig)"), or "".
func methodReceiver(n graph.Node) string {
	if n.Kind != parse.KindMethod {
		return ""
	}
	if n.Props != nil && n.Props["receiver"] != "" {
		return n.Props["receiver"]
	}
	id := string(n.ID)
	i := strings.LastIndexByte(id, '#')
	if i < 0 {
		return ""
	}
	sym := id[i+1:]
	if j := strings.IndexByte(sym, '('); j >= 0 {
		sym = sym[:j]
	}
	if j := strings.LastIndexByte(sym, '.'); j > 0 {
		return sym[:j]
	}
	return ""
}

// implicitSelfReceiver returns the caller's receiver type when its language
// resolves a bare call inside a method against the method's own type first
// (Swift, Kotlin, Java, C#, C++, Ruby). In Go, Python, JavaScript, TypeScript
// and PHP a bare call never means self.method, so it returns "".
func implicitSelfReceiver(caller graph.Node) string {
	switch strings.ToLower(filepath.Ext(caller.Path)) {
	case ".swift", ".kt", ".kts", ".java", ".cs", ".rb",
		".cc", ".cpp", ".cxx", ".hpp", ".hh", ".hxx":
		return methodReceiver(caller)
	default:
		return ""
	}
}

// languageFamily groups files whose type names resolve against each other:
// Swift; JavaScript and TypeScript; Python; C#; Go (resolved by directory
// and import path, pickGoType); Java and Kotlin; Clojure.
func languageFamily(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".swift":
		return "swift"
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return "js"
	case ".py":
		return "py"
	case ".cs":
		return "cs"
	case ".go":
		return "go"
	case ".java", ".kt", ".kts":
		// Java and Kotlin share one family: Kotlin code reads Java constants
		// and the other way round.
		return "jvm"
	case ".clj", ".cljc", ".cljs":
		return "clj"
	}
	return ""
}

func isSwiftPath(p string) bool {
	return strings.EqualFold(filepath.Ext(p), ".swift")
}

func disambiguateCandidates(caller graph.Node, candidates []graph.Node) (graph.NodeID, bool) {
	if recv := implicitSelfReceiver(caller); recv != "" {
		var byRecv []graph.Node
		for _, c := range candidates {
			if methodReceiver(c) == recv {
				byRecv = append(byRecv, c)
			}
		}
		if len(byRecv) == 1 {
			return byRecv[0].ID, true
		}
	}
	var funcs []graph.Node
	for _, c := range candidates {
		if c.Kind == parse.KindFunction {
			funcs = append(funcs, c)
		}
	}
	if len(funcs) == 1 {
		return funcs[0].ID, true
	}
	return "", false
}

func matchesImport(callerPath, defPath, qualifier string, fileImports []string, goPkgs goPackageNames) bool {
	callerDir := filepath.ToSlash(filepath.Dir(callerPath))
	defDir := filepath.ToSlash(filepath.Dir(defPath))
	defNoExt := strings.TrimSuffix(filepath.ToSlash(defPath), filepath.Ext(defPath))
	slashQual := strings.ReplaceAll(strings.ReplaceAll(qualifier, "::", "/"), ".", "/")

	for _, rawImp := range fileImports {
		imp := strings.Trim(strings.TrimSpace(rawImp), "\"'`")
		if imp == "" {
			continue
		}
		if strings.HasPrefix(imp, ".") {
			resolved := filepath.ToSlash(filepath.Clean(filepath.Join(callerDir, imp)))
			if resolved == defDir || resolved == defNoExt || resolved == filepath.ToSlash(defPath) {
				if slashQual == "" || resolved == slashQual || strings.HasSuffix(resolved, "/"+slashQual) {
					return true
				}
			}
			continue
		}
		slashImp := strings.ReplaceAll(imp, ".", "/")
		if defDir != "." && (imp == defDir || strings.HasSuffix(imp, "/"+defDir) || slashImp == defDir || strings.HasSuffix(slashImp, "/"+defDir)) {
			if slashQual == "" || defDir == slashQual || strings.HasSuffix(defDir, "/"+slashQual) {
				return true
			}
			// Go: the qualifier is the package name, which need not be the
			// directory's name.
			if goPkgs.has(defDir, qualifier) {
				return true
			}
		}
	}
	return false
}

func isCommonBuiltin(name string) bool {
	switch name {
	case "append", "cap", "clear", "close", "complex", "copy", "delete",
		"error", "imag", "len", "log", "make", "max", "min", "new",
		"panic", "print", "printf", "println", "real", "recover", "require":
		return true
	default:
		return false
	}
}
