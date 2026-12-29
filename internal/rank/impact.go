package rank

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// dependencyEdges are the static and runtime edges that mean "uses": a change
// to the target can affect the source.
// Ordered strongest first: when a symbol is reached by two relations, the
// result labels it with the first (a subclass that also mentions its base is
// shown as inherits, not references).
var dependencyEdges = []graph.EdgeType{
	parse.EdgeInherits,
	parse.EdgeImplements,
	parse.EdgeConsumes,
	parse.EdgeCalls,
	parse.EdgeTriggers,
	parse.EdgeObservedCalls,
	parse.EdgeReferences,
	parse.EdgeImports, // module -> module, resolved at index time
}

// FileGroup lists the symbols in one file reached by an impact or dependency query.
type FileGroup struct {
	Repo    string      `json:"repo,omitempty"` // workspace member, in a federated query
	Path    string      `json:"path"`
	Depth   int         `json:"depth"`
	Symbols []SymbolRef `json:"symbols"`
}

// SymbolRef is one symbol and the edge that connected it.
type SymbolRef struct {
	ID    graph.NodeID `json:"id"`
	Repo  string       `json:"repo,omitempty"`
	Name  string       `json:"name"`
	Kind  string       `json:"kind"`
	Edge  string       `json:"edge"`
	Line  int          `json:"line,omitempty"`
	Depth int          `json:"depth"`
	// At and Code are the line where the use happens and its text, set by
	// AddSites: in the symbol for affected, in the caller (In, when it is not
	// the seed) for dependencies.
	At   int    `json:"at,omitempty"`
	Code string `json:"code,omitempty"`
	In   string `json:"in,omitempty"`
	// Event names the message types a triggers edge carries (the event or
	// MediatR request), so the answer says which event links the two ends.
	Event string `json:"event,omitempty"`
	// Route lists the API operations the symbol serves, and Through names
	// what it uses on the way to the seed. EntryPoints sets both.
	Route   string `json:"route,omitempty"`
	Through string `json:"through,omitempty"`

	site siteRef
}

// siteRef is what AddSites needs to find the line of one use: the using
// declaration (its repo, file and line span) and the names to look for.
type siteRef struct {
	repo, path string
	start, end int
	tokens     []string
}

// ImpactResult is the file-grouped answer to an affected or dependencies query.
type ImpactResult struct {
	Seed       graph.NodeID `json:"seed"`
	Direction  string       `json:"direction"`
	Files      []FileGroup  `json:"files"`
	Symbols    int          `json:"symbols"`     // symbols in the returned files
	TotalFiles int          `json:"total_files"` // files before --limit
	Truncated  bool         `json:"truncated,omitempty"`
	// Note explains an empty answer whose cause is in the index, not the
	// code (see SeedNote).
	Note string `json:"note,omitempty"`
	// Walked counts the symbols EntryPoints went through, and Tests the uses
	// in test files it left out.
	Walked int `json:"walked,omitempty"`
	Tests  int `json:"tests_left_out,omitempty"`
}

// SeedNote explains an empty impact result for a name that resolved to a
// file's module (ITenantStore -> module ITenantStore.cs) because no type of
// that name was parsed in the file: the usual cause is a parse error in that
// file during indexing. It returns "" in every other case.
func SeedNote(store graph.Store, query string, res ImpactResult) string {
	if len(res.Files) > 0 || query == "" || strings.Contains(query, "://") || string(res.Seed) == query {
		return ""
	}
	seed, err := store.GetNode(res.Seed)
	if err != nil || (seed.Kind != parse.KindModule && seed.Kind != parse.KindFile) || seed.Path == "" {
		return ""
	}
	if pathQuery(query) == seed.Path {
		return "" // asked for the file, got the file
	}
	declared := false
	_ = store.ForEachNode(func(n graph.Node) bool {
		if n.Path == seed.Path && n.Name == query && n.Kind != parse.KindModule && n.Kind != parse.KindFile {
			declared = true
			return false
		}
		return true
	})
	if declared {
		return ""
	}
	return fmt.Sprintf("%q matched the file %s, not a declaration: no type or function named %s was parsed in that file. If the index run logged \"index parse failed\" for it, the file did not parse; fix or report that and re-index.", query, seed.Path, query)
}

// Edge labels for hops across an API contract (code route or spec
// operation): a client reached from the handler it calls, and the handler
// reached from a client.
const (
	EdgeCallsAPI  = "calls_api"
	EdgeHandledBy = "handled_by"
	// EdgeCallsImpl labels a calls edge that reaches an override or
	// implementation of the method the call names (C# dispatch through an
	// interface or base type), not the named method itself.
	EdgeCallsImpl = "calls_impl"
	// EdgeCallsTied labels a C# call that fits several overloads of one
	// method equally (overload not resolved) and is linked to each.
	EdgeCallsTied = "calls_tied_overload"
	// EdgeCallsGroup labels a C# method or Python function passed as an
	// argument (`Execute(_client.FindAsync, id)`, `add_task(send, id)`): the
	// caller hands it over and does not call it by name.
	EdgeCallsGroup = "calls_method_group"
)

// edgeLabel names an edge in query output: its type, calls_impl for a
// dispatch call, calls_tied_overload for a call whose overload is not
// resolved, or calls_method_group for a method passed as an argument.
func edgeLabel(e graph.Edge) string {
	if e.Type == parse.EdgeCalls && e.Props[parse.PropMatch] == parse.MatchTiedOverload {
		return EdgeCallsTied
	}
	if e.Type == parse.EdgeCalls && e.Props[parse.PropDispatch] != "" {
		return EdgeCallsImpl
	}
	if e.Type == parse.EdgeCalls && e.Props[parse.PropMatch] == parse.MatchMethodGroup {
		return EdgeCallsGroup
	}
	return string(e.Type)
}

// Affected walks dependency edges backwards from seed: everything that calls,
// references, inherits from, implements or imports it, up to depth hops. Every
// type on the walk includes its members (also those declared in Swift
// extensions in other files), so callers of a type's methods count as
// affected. A file seed includes everything it declares; a module reached
// later through an import stands only for its own imports and top-level code.
// A route handler's clients count too: code that consumes an API operation the
// handler implements, in this repo or (in a workspace) another one.
func Affected(store graph.Store, seed graph.NodeID, depth, limit int) (ImpactResult, error) {
	return walkDependencies(store, seed, depth, limit, "in", nil)
}

// Dependencies walks dependency edges forwards from seed (and a type's
// members): everything it calls, references, inherits from or implements,
// including the handlers of the API operations it consumes.
func Dependencies(store graph.Store, seed graph.NodeID, depth, limit int) (ImpactResult, error) {
	return walkDependencies(store, seed, depth, limit, "out", nil)
}

// view reads a store per repo: in a federated workspace store node IDs repeat
// across members, so every read names the member it is in.
type view struct {
	store graph.Store
	rs    repoScopedStore
}

func newView(store graph.Store) view {
	v := view{store: store}
	v.rs, _ = store.(repoScopedStore)
	return v
}

func (v view) node(repo string, id graph.NodeID) (graph.Node, error) {
	if v.rs != nil && repo != "" {
		return v.rs.GetNodeInRepo(repo, id)
	}
	return v.store.GetNode(id)
}

func (v view) edges(repo string, id graph.NodeID, et graph.EdgeType, dir string) ([]graph.Edge, error) {
	if v.rs != nil && repo != "" {
		if dir == "in" {
			return v.rs.InEdgesInRepo(repo, id, et)
		}
		return v.rs.OutEdgesInRepo(repo, id, et)
	}
	if dir == "in" {
		return v.store.InEdges(id, et)
	}
	return v.store.OutEdges(id, et)
}

// otherRepo is the member at the far end of e, read from the federated
// store's stamps (empty for a single store).
func otherRepo(e graph.Edge, dir, cur string) string {
	key := "to_repo"
	if dir == "in" {
		key = "from_repo"
	}
	if r := e.Props[key]; r != "" {
		return r
	}
	return cur
}

// repoOf is the member a node belongs to, from its repo:// URI.
func repoOf(n graph.Node) string {
	if raw := n.Props[uri.PropKey]; raw != "" {
		if u, err := uri.Parse(raw); err == nil {
			return u.Repo
		}
	}
	return ""
}

type nodeKey struct {
	repo string
	id   graph.NodeID
}

type repoNode struct {
	repo string
	node graph.Node
}

func walkDependencies(store graph.Store, seed graph.NodeID, depth, limit int, dir string, entries *entryWalk) (ImpactResult, error) {
	if depth <= 0 {
		depth = 1
	}
	v := newView(store)
	seedNode, err := store.GetNode(seed)
	if err != nil {
		return ImpactResult{}, err
	}
	seedRepo := ""
	if v.rs != nil {
		if seedRepo = v.rs.PinnedRepo(seed); seedRepo == "" {
			seedRepo = repoOf(seedNode)
		}
	}
	mx, err := newMemberIndex(store)
	if err != nil {
		return ImpactResult{}, err
	}
	own, err := mx.withMembers(seedRepo, seedNode)
	if err != nil {
		return ImpactResult{}, err
	}
	isOwn := map[nodeKey]bool{}
	var frontier []repoNode
	for _, n := range own {
		isOwn[nodeKey{seedRepo, n.ID}] = true
		frontier = append(frontier, repoNode{seedRepo, n})
	}

	if entries != nil {
		entries.own = isOwn
	}

	reached := map[nodeKey]SymbolRef{}
	reachedNodes := map[nodeKey]graph.Node{}
	// reach records other (in repo) as reached from cur through label at
	// depth d.
	reach := func(repo string, id graph.NodeID, label string, d int, next *[]repoNode, cur repoNode, via *siteVia) error {
		k := nodeKey{repo, id}
		_, seen := reached[k]
		if entries != nil && !entries.follow(v, k, nodeKey{cur.repo, cur.node.ID}, label) {
			return nil
		}
		if isOwn[k] || seen {
			return nil
		}
		n, err := v.node(repo, id)
		if err != nil {
			if errors.Is(err, graph.ErrNotFound) {
				return nil
			}
			return err
		}
		// Unresolved placeholders and member stand-ins have no file to report.
		if n.Kind == parse.KindSymbol || n.Kind == parse.KindImport || n.Path == "" || n.Props[propHTTPService] == "1" {
			return nil
		}
		ref := SymbolRef{
			ID: n.ID, Name: symbolLabel(n), Kind: n.Kind, Edge: label,
			Line: propInt(n.Props, "start_line"), Depth: d,
		}
		if v.rs != nil {
			ref.Repo = repo
		}
		if via != nil {
			ref.site, ref.In = via.site(dir, repo, n, seed)
			if entries != nil && !isOwn[nodeKey{cur.repo, cur.node.ID}] {
				ref.Through = symbolLabel(cur.node)
			}
			if via.edge.Type == parse.EdgeTriggers {
				ref.Event = via.edge.Props["event"]
			}
		}
		reached[k] = ref
		reachedNodes[k] = n
		*next = append(*next, repoNode{repo, n})
		return nil
	}
	for d := 1; d <= depth && len(frontier) > 0; d++ {
		var next []repoNode
		var sources []repoNode
		// asMember marks sources that are here only as a member of a type.
		// The type's own edges already say which interfaces and
		// implementations it has, so its methods do not repeat it.
		asMember := map[nodeKey]bool{}
		for _, cur := range frontier {
			asMember[nodeKey{cur.repo, cur.node.ID}] = d == 1 && cur.node.ID != seedNode.ID
		}
		for _, cur := range frontier {
			// A file or module reached mid-walk (through an import) stands only
			// for itself: its imports and module-level code. Expanding it to
			// everything it declares would fan out across whole importers at
			// depth >= 2. The seed file was already expanded into own.
			// Neither does a class whose body only hands the seed over.
			registers := entries != nil && entries.regs[nodeKey{cur.repo, cur.node.ID}]
			if registers || d > 1 && (cur.node.Kind == parse.KindFile || cur.node.Kind == parse.KindModule) {
				sources = append(sources, cur)
				continue
			}
			// A type reached mid-walk also stands for its members.
			expanded, err := mx.withMembers(cur.repo, cur.node)
			if err != nil {
				return ImpactResult{}, err
			}
			for _, n := range expanded {
				sources = append(sources, repoNode{cur.repo, n})
				if k := (nodeKey{cur.repo, n.ID}); n.ID != cur.node.ID {
					if _, reachedToo := asMember[k]; !reachedToo {
						asMember[k] = true
					}
				}
				if dir != "out" {
					continue
				}
				// A function's body includes its nested functions and closures.
				nested, err := mx.nestedFuncs(cur.repo, n)
				if err != nil {
					return ImpactResult{}, err
				}
				for _, m := range nested {
					sources = append(sources, repoNode{cur.repo, m})
				}
			}
		}
		for _, cur := range sources {
			for _, et := range dependencyEdges {
				edges, err := v.edges(cur.repo, cur.node.ID, et, dir)
				if err != nil {
					return ImpactResult{}, err
				}
				for _, e := range edges {
					if e.Props[parse.PropMatch] == parse.MatchInterfaceMember && asMember[nodeKey{cur.repo, cur.node.ID}] {
						continue
					}
					other := e.From
					if dir == "out" {
						other = e.To
					}
					or := otherRepo(e, dir, cur.repo)
					via := &siteVia{edge: e, cur: cur}
					if err := reach(or, other, edgeLabel(e), d, &next, cur, via); err != nil {
						return ImpactResult{}, err
					}
					if dir != "in" {
						continue
					}
					// A use inside a nested function is also a use by the
					// function that defines it.
					outer, err := mx.enclosingFuncs(or, other)
					if err != nil {
						return ImpactResult{}, err
					}
					for _, o := range outer {
						if err := reach(or, o.ID, edgeLabel(e), d, &next, cur, &siteVia{edge: e, cur: cur}); err != nil {
							return ImpactResult{}, err
						}
					}
				}
			}
			// Across an API contract: from a handler to the clients of what it
			// implements, or from a client to the handlers of what it consumes.
			first, second, label := parse.EdgeImplements, parse.EdgeConsumes, EdgeCallsAPI
			if dir == "out" {
				first, second, label = parse.EdgeConsumes, parse.EdgeImplements, EdgeHandledBy
			}
			ops, err := v.edges(cur.repo, cur.node.ID, first, "out")
			if err != nil {
				return ImpactResult{}, err
			}
			for _, oe := range ops {
				opRepo := otherRepo(oe, "out", cur.repo)
				ends, err := v.edges(opRepo, oe.To, second, "in")
				if err != nil {
					if errors.Is(err, graph.ErrNotFound) {
						continue
					}
					return ImpactResult{}, err
				}
				for _, e := range ends {
					if err := reach(otherRepo(e, "in", opRepo), e.From, label, d, &next, cur, nil); err != nil {
						return ImpactResult{}, err
					}
				}
			}
		}
		frontier = next
	}

	res := ImpactResult{Seed: seed, Direction: dir}
	if entries != nil {
		res.Walked, res.Tests = len(reached), len(entries.tests)
		for _, n := range own {
			if route, err := servedRoutes(v, seedRepo, n.ID); err != nil {
				return ImpactResult{}, err
			} else if route != "" {
				k := nodeKey{seedRepo, n.ID}
				ref := SymbolRef{ID: n.ID, Name: symbolLabel(n), Kind: n.Kind, Edge: "self", Line: propInt(n.Props, "start_line")}
				if v.rs != nil {
					ref.Repo = seedRepo
				}
				reached[k], reachedNodes[k] = ref, n
			}
		}
		if err := entries.keep(v, mx, reached); err != nil {
			return ImpactResult{}, err
		}
	}

	type groupKey struct{ repo, path string }
	byPath := map[groupKey]*FileGroup{}
	for k, ref := range reached {
		n := reachedNodes[k]
		gk := groupKey{ref.Repo, n.Path}
		g := byPath[gk]
		if g == nil {
			g = &FileGroup{Repo: ref.Repo, Path: n.Path, Depth: ref.Depth}
			byPath[gk] = g
		}
		if ref.Depth < g.Depth {
			g.Depth = ref.Depth
		}
		g.Symbols = append(g.Symbols, ref)
	}
	for _, g := range byPath {
		sort.Slice(g.Symbols, func(i, j int) bool {
			if g.Symbols[i].Line != g.Symbols[j].Line {
				return g.Symbols[i].Line < g.Symbols[j].Line
			}
			return g.Symbols[i].ID < g.Symbols[j].ID
		})
		res.Files = append(res.Files, *g)
	}
	sort.Slice(res.Files, func(i, j int) bool {
		if res.Files[i].Depth != res.Files[j].Depth {
			return res.Files[i].Depth < res.Files[j].Depth
		}
		if res.Files[i].Repo != res.Files[j].Repo {
			return res.Files[i].Repo < res.Files[j].Repo
		}
		return res.Files[i].Path < res.Files[j].Path
	})
	res.TotalFiles = len(res.Files)
	if limit > 0 && len(res.Files) > limit {
		res.Files = res.Files[:limit]
		res.Truncated = true
	}
	for _, g := range res.Files {
		res.Symbols += len(g.Symbols)
	}
	return res, nil
}

// propHTTPService marks a workspace member's stand-in node (bind.ServiceNodeID).
const propHTTPService = "http_service"

// memberIndex finds a type's members: what it contains, plus, when the name
// has exactly one declaration in its repo, the Swift extensions of that name
// and what they contain (extension methods hang off the extension file's type
// node).
type memberIndex struct {
	view       view
	decls      map[string][]graph.NodeID
	extensions map[string][]graph.NodeID
	// methods holds C# and Java methods by their declaring type, read from
	// the method ID: those extractors attach methods to the module, not to
	// the type, so no contains edge leads from a type to its methods.
	methods map[string][]ownedMethod
	// partial marks C# type declarations with the partial modifier.
	partial map[graph.NodeID]bool
}

type ownedMethod struct {
	id   graph.NodeID
	path string
}

func memberKey(repo, name string) string { return repo + "\x00" + name }

// repoOf is the member a node is in on a federated store ("" otherwise),
// the key its type's declarations are indexed under.
func (mx *memberIndex) repoOf(n graph.Node) string {
	if mx.view.rs == nil {
		return ""
	}
	return repoOf(n)
}

func newMemberIndex(store graph.Store) (*memberIndex, error) {
	mx := &memberIndex{
		view:       newView(store),
		decls:      map[string][]graph.NodeID{},
		extensions: map[string][]graph.NodeID{},
		methods:    map[string][]ownedMethod{},
		partial:    map[graph.NodeID]bool{},
	}
	err := store.ForEachNode(func(n graph.Node) bool {
		if n.Kind == parse.KindMethod && methodsOnModule(n.Path) {
			if owner := methodOwner(n.ID); owner != "" {
				repo := ""
				if mx.view.rs != nil {
					repo = repoOf(n)
				}
				k := memberKey(repo, owner)
				mx.methods[k] = append(mx.methods[k], ownedMethod{id: n.ID, path: n.Path})
			}
			return true
		}
		if n.Kind != parse.KindType || n.Name == "" {
			return true
		}
		repo := ""
		if mx.view.rs != nil {
			repo = repoOf(n)
		}
		if hasModifier(n, "partial") {
			mx.partial[n.ID] = true
		}
		k := memberKey(repo, n.Name)
		if n.Props[parse.PropExtension] != "" {
			mx.extensions[k] = append(mx.extensions[k], n.ID)
		} else {
			mx.decls[k] = append(mx.decls[k], n.ID)
		}
		return true
	})
	return mx, err
}

// withMembers returns n plus, for a type, its members and its extensions;
// for a file or module, everything it declares (and those types' members).
func (mx *memberIndex) withMembers(repo string, n graph.Node) ([]graph.Node, error) {
	if n.Kind == parse.KindFile || n.Kind == parse.KindModule {
		return mx.containedClosure(repo, n)
	}
	out := []graph.Node{n}
	if n.Kind != parse.KindType {
		return out, nil
	}
	containers := []graph.NodeID{n.ID}
	k := memberKey(repo, n.Name)
	if mx.view.rs == nil {
		k = memberKey("", n.Name)
	}
	if len(mx.decls[k]) == 1 {
		for _, id := range append(append([]graph.NodeID{}, mx.decls[k]...), mx.extensions[k]...) {
			if id == n.ID {
				continue
			}
			if m, err := mx.view.node(repo, id); err == nil {
				out = append(out, m)
				containers = append(containers, id)
			}
		}
	}
	seen := map[graph.NodeID]bool{}
	for _, m := range out {
		seen[m.ID] = true
	}
	for _, c := range containers {
		edges, err := mx.view.edges(repo, c, parse.EdgeContains, "out")
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			if seen[e.To] {
				continue
			}
			if m, err := mx.view.node(repo, e.To); err == nil {
				seen[m.ID] = true
				out = append(out, m)
			}
		}
	}
	for _, id := range mx.ownedMethods(repo, k, n) {
		if seen[id] {
			continue
		}
		if m, err := mx.view.node(repo, id); err == nil {
			seen[id] = true
			out = append(out, m)
		}
	}
	return out, nil
}

// ownedMethods returns the C# and Java methods declared by the type n, read
// from method IDs. A method counts when it is in n's file, or, for a C#
// partial type, in a file that holds another partial part of the same name
// in the same namespace.
// A nested type's methods carry the nested type's name, so they are never
// counted as the outer type's.
func (mx *memberIndex) ownedMethods(repo, k string, n graph.Node) []graph.NodeID {
	if !methodsOnModule(n.Path) {
		return nil
	}
	parts := map[string]bool{n.Path: true}
	if mx.partial[n.ID] {
		for _, id := range mx.decls[k] {
			if !mx.partial[id] {
				continue
			}
			if d, err := mx.view.node(repo, id); err == nil && d.Props[parse.PropNamespace] == n.Props[parse.PropNamespace] {
				parts[d.Path] = true
			}
		}
	}
	var out []graph.NodeID
	for _, m := range mx.methods[k] {
		if parts[m.path] {
			out = append(out, m.id)
		}
	}
	return out
}

// methodsOnModule reports whether a file's extractor attaches methods to the
// module rather than to their type (C# and Java).
func methodsOnModule(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cs", ".java":
		return true
	}
	return false
}

// methodOwner is the declaring type's name in a method ID
// (method:src/IStore.cs#IStore.Find(string) -> IStore).
func methodOwner(id graph.NodeID) string {
	d := string(id)
	i := strings.IndexByte(d, '#')
	if i < 0 {
		return ""
	}
	d = d[i+1:]
	if j := strings.IndexByte(d, '('); j >= 0 {
		d = d[:j]
	}
	j := strings.LastIndexByte(d, '.')
	if j <= 0 {
		return ""
	}
	d = d[:j]
	if j := strings.LastIndexByte(d, '.'); j >= 0 {
		d = d[j+1:]
	}
	return d
}

func hasModifier(n graph.Node, mod string) bool {
	for _, m := range strings.Split(n.Props[parse.PropModifiers], ",") {
		if m == mod {
			return true
		}
	}
	return false
}

func isFuncKind(k string) bool { return k == parse.KindFunction || k == parse.KindMethod }

// nestedFuncs returns the functions defined inside the function or method n,
// at any depth.
func (mx *memberIndex) nestedFuncs(repo string, n graph.Node) ([]graph.Node, error) {
	if !isFuncKind(n.Kind) {
		return nil, nil
	}
	var out []graph.Node
	seen := map[graph.NodeID]bool{n.ID: true}
	queue := []graph.NodeID{n.ID}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		edges, err := mx.view.edges(repo, id, parse.EdgeContains, "out")
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			if seen[e.To] {
				continue
			}
			seen[e.To] = true
			if m, err := mx.view.node(repo, e.To); err == nil && isFuncKind(m.Kind) {
				out = append(out, m)
				queue = append(queue, m.ID)
			}
		}
	}
	return out, nil
}

// enclosingFuncs returns the functions or methods that the function id is
// defined inside, innermost first.
func (mx *memberIndex) enclosingFuncs(repo string, id graph.NodeID) ([]graph.Node, error) {
	var out []graph.Node
	seen := map[graph.NodeID]bool{id: true}
	queue := []graph.NodeID{id}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		edges, err := mx.view.edges(repo, cur, parse.EdgeContains, "in")
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			if seen[e.From] {
				continue
			}
			seen[e.From] = true
			if m, err := mx.view.node(repo, e.From); err == nil && isFuncKind(m.Kind) {
				out = append(out, m)
				queue = append(queue, m.ID)
			}
		}
	}
	return out, nil
}

// containedClosure walks contains edges from a file or module down to its
// declarations and their members.
func (mx *memberIndex) containedClosure(repo string, root graph.Node) ([]graph.Node, error) {
	out := []graph.Node{root}
	seen := map[graph.NodeID]bool{root.ID: true}
	for i := 0; i < len(out); i++ {
		edges, err := mx.view.edges(repo, out[i].ID, parse.EdgeContains, "out")
		if err != nil {
			return nil, err
		}
		for _, e := range edges {
			if seen[e.To] {
				continue
			}
			seen[e.To] = true
			if m, err := mx.view.node(repo, e.To); err == nil {
				out = append(out, m)
			}
		}
	}
	return out, nil
}

// PathStep is one hop of a path result.
type PathStep struct {
	ID   graph.NodeID `json:"id"`
	Name string       `json:"name"`
	Kind string       `json:"kind"`
	Path string       `json:"path,omitempty"`
	Line int          `json:"line,omitempty"`
	Edge string       `json:"edge,omitempty"` // edge taken to reach this step
}

// PathResult is the shortest directed dependency path between two symbols.
type PathResult struct {
	From  graph.NodeID `json:"from"`
	To    graph.NodeID `json:"to"`
	Steps []PathStep   `json:"steps"`
}

// ShortestPath finds the fewest-hop path from `from` to `to` along dependency
// edges in their own direction. A type may step into its members (a contains
// hop, counted like any other), and the search also ends on any member of a
// type target, so "A reaches Repository" means A reaches one of Repository's
// methods. A client call steps into the route it consumes and from there to the
// route's handler (handled_by). It never climbs from a member up to its owner type, which would
// turn "lives in the same type" into a path.
func ShortestPath(store graph.Store, from, to graph.NodeID, maxDepth int) (PathResult, error) {
	if maxDepth <= 0 {
		maxDepth = 8
	}
	if _, err := store.GetNode(from); err != nil {
		return PathResult{}, err
	}
	target, err := store.GetNode(to)
	if err != nil {
		return PathResult{}, err
	}
	mx, err := newMemberIndex(store)
	if err != nil {
		return PathResult{}, err
	}
	goal := map[graph.NodeID]bool{to: true}
	members, err := mx.withMembers(mx.repoOf(target), target)
	if err != nil {
		return PathResult{}, err
	}
	for _, m := range members {
		goal[m.ID] = true
	}

	type hop struct {
		prev graph.NodeID
		edge string
	}
	prev := map[graph.NodeID]hop{from: {}}
	frontier := []graph.NodeID{from}
	var found graph.NodeID
	if goal[from] {
		// Already there: from is the target or one of its members.
		found = from
	}
	for d := 0; d < maxDepth && found == "" && len(frontier) > 0; d++ {
		var next []graph.NodeID
		for _, cur := range frontier {
			n, err := store.GetNode(cur)
			if err != nil {
				continue
			}
			var edges []graph.Edge
			for _, et := range dependencyEdges {
				es, err := store.OutEdges(cur, et)
				if err != nil {
					return PathResult{}, err
				}
				edges = append(edges, es...)
			}
			if n.Kind == parse.KindType {
				// Step into members, including those declared in extensions.
				members, err := mx.withMembers(mx.repoOf(n), n)
				if err != nil {
					return PathResult{}, err
				}
				for _, m := range members[1:] {
					edges = append(edges, graph.Edge{From: cur, To: m.ID, Type: parse.EdgeContains})
				}
			}
			if isFuncKind(n.Kind) {
				// Step into nested functions: a closure a function builds and
				// returns is part of what the function does.
				nested, err := mx.nestedFuncs(mx.repoOf(n), n)
				if err != nil {
					return PathResult{}, err
				}
				for _, m := range nested {
					edges = append(edges, graph.Edge{From: cur, To: m.ID, Type: parse.EdgeContains})
				}
			}
			if n.Kind == parse.KindOperation && prev[cur].edge == string(parse.EdgeConsumes) {
				// Across an API contract, as Dependencies does: from a route a
				// client consumes to the code that handles it. Not from a
				// route reached through its own handler, which would link two
				// handlers of one operation.
				impl, err := store.InEdges(cur, parse.EdgeImplements)
				if err != nil {
					return PathResult{}, err
				}
				for _, e := range impl {
					edges = append(edges, graph.Edge{From: cur, To: e.From, Type: EdgeHandledBy})
				}
			}
			sort.Slice(edges, func(i, j int) bool {
				if edges[i].To != edges[j].To {
					return edges[i].To < edges[j].To
				}
				return edges[i].Type < edges[j].Type
			})
			for _, e := range edges {
				if _, seen := prev[e.To]; seen {
					continue
				}
				prev[e.To] = hop{prev: cur, edge: edgeLabel(e)}
				if goal[e.To] && e.To != from {
					found = e.To
					break
				}
				next = append(next, e.To)
			}
			if found != "" {
				break
			}
		}
		frontier = next
	}
	if found == "" {
		return PathResult{}, fmt.Errorf("%w: no dependency path from %s to %s within %d hops", graph.ErrNotFound, from, to, maxDepth)
	}
	var chain []graph.NodeID
	for id := found; ; id = prev[id].prev {
		chain = append([]graph.NodeID{id}, chain...)
		if id == from {
			break
		}
	}
	res := PathResult{From: from, To: to}
	for _, id := range chain {
		n, err := store.GetNode(id)
		if err != nil {
			return PathResult{}, err
		}
		res.Steps = append(res.Steps, PathStep{
			ID: id, Name: symbolLabel(n), Kind: n.Kind, Path: n.Path,
			Line: propInt(n.Props, "start_line"), Edge: prev[id].edge,
		})
	}
	return res, nil
}

// symbolLabel names a method as Type.method when its ID carries the receiver.
func symbolLabel(n graph.Node) string {
	if n.Kind != parse.KindMethod {
		return n.Name
	}
	id := string(n.ID)
	for i := len(id) - 1; i >= 0; i-- {
		if id[i] == '#' {
			sym := id[i+1:]
			for j := 0; j < len(sym); j++ {
				if sym[j] == '(' {
					sym = sym[:j]
					break
				}
			}
			return sym
		}
	}
	return n.Name
}
