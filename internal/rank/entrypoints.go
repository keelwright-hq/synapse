package rank

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// maxEntryDepth bounds EntryPoints when the caller gives no depth: call
// chains in the repos seen so far end well before it.
const maxEntryDepth = 64

// EntryPoints answers "which endpoints can reach this": it walks like
// Affected, to the end of every chain (depth 0) and past test files, and
// lists only where the chains start:
//
//   - functions and methods that serve an API operation (Route is set), also
//     when other code calls them;
//   - functions, methods and top-level code that nothing in the index calls:
//     a job, a command, a handler the framework runs, or unused code. A
//     function that top-level code only hands over (a Django view in urls.py)
//     counts as one;
//   - a class whose body hands the symbol itself to a call.
//
// With a depth, a chain that is longer is left out, and the note says so.
//
// Through names the symbol the entry uses on its shortest chain to the seed.
func EntryPoints(store graph.Store, seed graph.NodeID, depth, limit int) (ImpactResult, error) {
	if depth <= 0 {
		depth = maxEntryDepth
	}
	w := &entryWalk{depth: depth, used: map[nodeKey]bool{}, tests: map[nodeKey]bool{}, regs: map[nodeKey]bool{}}
	res, err := walkDependencies(store, seed, depth, limit, "in", w)
	switch {
	case err != nil:
	case w.cut:
		res.Note = fmt.Sprintf("Followed for %d hops only: chains that go on after that are not listed. Leave the depth out to follow them to the end.", depth)
	case len(res.Files) == 0:
		res.Note = "No use outside test files leads to it in the index."
	}
	return res, err
}

// entryWalk is what walkDependencies notes for EntryPoints.
type entryWalk struct {
	depth int
	cut   bool             // a chain was still open at depth
	used  map[nodeKey]bool // something outside the tests uses it
	tests map[nodeKey]bool // test code, not walked
	own   map[nodeKey]bool // the seed and its members
	regs  map[nodeKey]bool // classes whose body hands the seed over
}

// follow notes that user uses the symbol used, and reports whether the walk
// goes on to user: not when it is test code.
func (w *entryWalk) follow(v view, user, used nodeKey, label string) bool {
	if w.tests[user] {
		return false
	}
	n, err := v.node(user.repo, user.id)
	if err != nil {
		return true // reach handles it
	}
	if parse.IsTestPath(n.Path) {
		w.tests[user] = true
		return false
	}
	if label == string(parse.EdgeImports) {
		return false // importing a file does not run what is in it
	}
	if w.regs[used] {
		return false // a class body runs on import, not where the class is used
	}
	if label == EdgeCallsGroup && !isFuncKind(n.Kind) {
		// Top-level or class-body code that hands a function over registers it
		// (`path("users/", list_users)`): the function is where the chain starts.
		if !w.own[used] {
			return false
		}
		if n.Kind == parse.KindType {
			w.regs[user] = true
		}
	}
	if user != used && n.Path != "" && n.Kind != parse.KindSymbol && label != string(parse.EdgeImplements) && label != string(parse.EdgeInherits) {
		w.used[used] = true
	}
	return true
}

// keep drops from reached everything that is not an entry point.
func (w *entryWalk) keep(v view, mx *memberIndex, reached map[nodeKey]SymbolRef) error {
	for k, ref := range reached {
		route := ""
		if isFuncKind(ref.Kind) {
			var err error
			if route, err = servedRoutes(v, k.repo, k.id); err != nil {
				return err
			}
		}
		if route != "" {
			ref.Route = route
			reached[k] = ref
			w.cut = w.cut || ref.Depth >= w.depth
			continue
		}
		if ref.Depth >= w.depth {
			// The walk stopped here, so what uses it is not known.
			w.cut = true
			delete(reached, k)
			continue
		}
		start := !w.used[k] && ref.Edge != string(parse.EdgeImplements) && ref.Edge != string(parse.EdgeInherits)
		switch {
		case !start:
		case isFuncKind(ref.Kind):
			// A closure is reached together with the function around it.
			outer, err := mx.enclosingFuncs(k.repo, k.id)
			if err != nil {
				return err
			}
			start = len(outer) == 0
		case ref.Kind == parse.KindModule || ref.Kind == parse.KindFile:
			start = strings.HasPrefix(ref.Edge, string(parse.EdgeCalls)) || ref.Edge == string(parse.EdgeObservedCalls)
		default:
			// A type or constant does not run, but a class body does.
			start = w.regs[k]
		}
		if !start {
			delete(reached, k)
		}
	}
	return nil
}

// servedRoutes names the API operations a handler serves, joined with ", ".
func servedRoutes(v view, repo string, id graph.NodeID) (string, error) {
	edges, err := v.edges(repo, id, parse.EdgeImplements, "out")
	if err != nil {
		if errors.Is(err, graph.ErrNotFound) {
			return "", nil
		}
		return "", err
	}
	var routes []string
	for _, e := range edges {
		op, err := v.node(otherRepo(e, "out", repo), e.To)
		if err != nil || op.Kind != parse.KindOperation || containsString(routes, op.Name) {
			continue
		}
		routes = append(routes, op.Name)
	}
	sort.Strings(routes)
	return strings.Join(routes, ", "), nil
}

// EntryList is the short form of an EntryPoints answer.
type EntryList struct {
	Seed graph.NodeID `json:"seed"`
	// Entries counts the entry points in Files.
	Entries    int         `json:"entries"`
	Files      []EntryFile `json:"files"`
	TotalFiles int         `json:"total_files"`
	Truncated  bool        `json:"truncated,omitempty"`
	Walked     int         `json:"walked"`
	Tests      int         `json:"tests_left_out"`
	Note       string      `json:"note,omitempty"`
}

// EntryFile lists the entry points in one file.
type EntryFile struct {
	Repo    string  `json:"repo,omitempty"`
	Path    string  `json:"path"`
	Entries []Entry `json:"entries"`
}

// Entry is one entry point. Without a Route nothing in the index calls it.
type Entry struct {
	Name    string `json:"name"`
	Line    int    `json:"line,omitempty"`
	Route   string `json:"route,omitempty"`
	Hops    int    `json:"hops"`
	Through string `json:"through,omitempty"`
}

// Entries gives the short form of an EntryPoints result.
func (r ImpactResult) Entries() EntryList {
	out := EntryList{Seed: r.Seed, Entries: r.Symbols, Files: []EntryFile{}, TotalFiles: r.TotalFiles, Truncated: r.Truncated, Walked: r.Walked, Tests: r.Tests, Note: r.Note}
	for _, f := range r.Files {
		g := EntryFile{Repo: f.Repo, Path: f.Path}
		for _, s := range f.Symbols {
			g.Entries = append(g.Entries, Entry{Name: s.Name, Line: s.Line, Route: s.Route, Hops: s.Depth, Through: s.Through})
		}
		out.Files = append(out.Files, g)
	}
	return out
}
