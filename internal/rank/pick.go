package rank

import (
	"errors"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// Pick says which seeds a lookup that matched several nodes, or none, was
// answered for instead of failing. Agents in the eShop bench retried 0 of 9
// "ambiguous" and "not found" errors even when the error named the call to
// make (bench/harness/agent_run.py, q4), so the MCP server answers for the
// best match and lists the others.
type Pick struct {
	Query string `json:"query"`
	// NotFound is true when nothing had the name and the answer is for the
	// closest declaration (NotFoundError.Suggestions).
	NotFound bool `json:"not_found,omitempty"`
	// Copies is true when every production match is a copy of one type
	// (an event class each service declares, with the same base types), so
	// the answer covers all of them. Methods are never merged.
	Copies bool `json:"copies,omitempty"`
	// Total counts every match, including ones not listed.
	Total        int         `json:"total"`
	Answered     []Candidate `json:"answered"`
	Alternatives []Candidate `json:"alternatives,omitempty"`
}

// maxCopies caps how many copies one answer merges.
const maxCopies = 6

// PickSeeds turns an AmbiguousError or a NotFoundError with suggestions
// into seeds to answer for, when every match is listed (at most 10). With
// copies set, a name whose production matches are all copies of one
// declaration (see sameDeclaration, sameShape) answers for all of them;
// otherwise the answer is for one candidate: production before tests,
// definitions before containers, then the one with the most dependency
// edges (calls, references, inherits, ...), on the guess that the name an
// agent asks about is the one the code uses most. It reports false for any
// other error.
func PickSeeds(store graph.Store, err error, copies bool) (*Pick, bool) {
	var (
		amb *AmbiguousError
		nf  *NotFoundError
		p   Pick
	)
	var cands []Candidate
	switch {
	case errors.As(err, &amb) && len(amb.Candidates) > 0:
		cands, p.Query, p.Total = amb.Candidates, amb.Query, amb.Total
	case errors.As(err, &nf) && len(nf.Suggestions) > 0:
		cands, p.Query, p.Total, p.NotFound = nf.Suggestions, nf.Query, len(nf.Suggestions), true
	default:
		return nil, false
	}
	if p.Total > len(cands) {
		// More matches than listed ("Handle" names 39 methods in eShop):
		// any pick is a guess among candidates nobody ranked, so the error
		// stands and asks for a narrower name.
		return nil, false
	}
	cands = constructorsLast(cands)
	pool := make([]Candidate, 0, len(cands))
	for _, c := range cands {
		if c.ctor {
			continue
		}
		if !c.Test {
			pool = append(pool, c)
		}
	}
	if len(pool) == 0 {
		pool = cands
	}
	// Copies are compared among definitions only: the module a file named
	// PriceChanged.cs makes is not a copy of the type in it.
	best := kindRank(pool[0].Kind)
	for _, c := range pool {
		if r := kindRank(c.Kind); r < best {
			best = r
		}
	}
	top := pool[:0:0]
	for _, c := range pool {
		if kindRank(c.Kind) == best {
			top = append(top, c)
		}
	}
	pool = top
	if copies && len(pool) > 1 && len(pool) <= maxCopies && sameDeclaration(pool) && sameShape(store, pool) {
		p.Copies = true
		p.Answered = pool
		p.Alternatives = without(cands, pool)
		return &p, true
	}
	ranked := RankCandidates(store, cands)
	p.Answered = ranked[:1]
	p.Alternatives = ranked[1:]
	return &p, true
}

// constructorsLast marks and moves to the end every constructor
// (Order.Order()) whose type is also a candidate: "Order" names the type.
func constructorsLast(cands []Candidate) []Candidate {
	types := map[string]bool{}
	for _, c := range cands {
		if c.Kind == parse.KindType {
			types[c.Name] = true
		}
	}
	var head, tail []Candidate
	for _, c := range cands {
		if c.Kind == parse.KindMethod && types[c.Name] && declFragment(c.ID) == c.Name+"."+c.Name {
			c.ctor = true
			tail = append(tail, c)
			continue
		}
		head = append(head, c)
	}
	return append(head, tail...)
}

// RankCandidates orders candidates best first: production before tests,
// definitions before members before containers, then more dependency edges
// first. Ties keep their order.
func RankCandidates(store graph.Store, cands []Candidate) []Candidate {
	out := append([]Candidate(nil), cands...)
	deg := make(map[string]int, len(out))
	for _, c := range out {
		deg[c.Ref()] = degree(store, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.ctor != b.ctor {
			return !a.ctor
		}
		if a.Test != b.Test {
			return !a.Test
		}
		if ra, rb := kindRank(a.Kind), kindRank(b.Kind); ra != rb {
			return ra < rb
		}
		return deg[a.Ref()] > deg[b.Ref()]
	})
	return out
}

// degree counts the dependency edges into and out of a candidate, in its
// own workspace member.
func degree(store graph.Store, c Candidate) int {
	v, repo := newView(store), repoOfURI(c.URI)
	n := 0
	for _, et := range dependencyEdges {
		for _, dir := range []string{"in", "out"} {
			if es, err := v.edges(repo, c.ID, et, dir); err == nil {
				n += len(es)
			}
		}
	}
	return n
}

// sameDeclaration reports whether every candidate is a type with the same
// name declared in a different member or file. Only types are merged:
// methods are not, because two Foo.Bar overloads, or Order.Pay on two
// unrelated Order types, share a name without being copies, and the owner
// type's identity is not checked here.
func sameDeclaration(cands []Candidate) bool {
	seen := map[string]bool{}
	frag := declFragment(cands[0].ID)
	for _, c := range cands {
		if c.Kind != parse.KindType || c.Name == "" || frag == "" || declFragment(c.ID) != frag {
			return false
		}
		where := repoOfURI(c.URI) + "\x00" + c.Path
		if seen[where] {
			return false
		}
		seen[where] = true
	}
	return true
}

// sameShape reports whether types are copies of one declaration rather
// than unrelated types that share a name: every candidate must name the
// same non-empty set of base types. An integration event copied into each
// service keeps its ": IntegrationEvent"; a read model and a domain
// aggregate both called Order do not share bases (eShop). Types without a
// base are not merged: nothing tells their copies apart from namesakes.
// Anything but a type fails.
func sameShape(store graph.Store, cands []Candidate) bool {
	if cands[0].Kind != parse.KindType {
		return false
	}
	var first string
	for i, c := range cands {
		bases := baseNames(store, c)
		if bases == "" {
			return false
		}
		if i == 0 {
			first = bases
		} else if bases != first {
			return false
		}
	}
	return true
}

// baseNames is the sorted, comma-joined short names of the types c
// inherits or implements.
func baseNames(store graph.Store, c Candidate) string {
	v, repo := newView(store), repoOfURI(c.URI)
	var names []string
	for _, et := range []graph.EdgeType{parse.EdgeInherits, parse.EdgeImplements} {
		edges, err := v.edges(repo, c.ID, et, "out")
		if err != nil {
			continue
		}
		for _, e := range edges {
			name := string(e.To)
			if i := strings.LastIndexAny(name, "#:"); i >= 0 {
				name = name[i+1:]
			}
			if i := strings.IndexByte(name, '<'); i >= 0 {
				name = name[:i]
			}
			if i := strings.LastIndexByte(name, '.'); i >= 0 {
				name = name[i+1:]
			}
			if name != "" {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

func without(all, drop []Candidate) []Candidate {
	skip := map[string]bool{}
	for _, c := range drop {
		skip[c.Ref()] = true
	}
	var out []Candidate
	for _, c := range all {
		if !skip[c.Ref()] {
			out = append(out, c)
		}
	}
	return out
}

// MapPaths rewrites every candidate path in p with m.
func (p *Pick) MapPaths(m PathMapper) {
	if m == nil {
		return
	}
	for _, list := range [][]Candidate{p.Answered, p.Alternatives} {
		for i := range list {
			list[i].Path = m.Map(repoOfURI(list[i].URI), list[i].Path)
		}
	}
}

// MergeImpact merges the answers for several seeds (Pick.Copies) into one:
// files are grouped again, a symbol reached from two seeds keeps its
// shallowest depth, and limit applies to the merged files. The seeds
// themselves are dropped from the files.
func MergeImpact(results []ImpactResult, seeds []graph.NodeID, limit int) ImpactResult {
	if len(results) == 0 {
		return ImpactResult{}
	}
	isSeed := map[graph.NodeID]bool{}
	for _, s := range seeds {
		isSeed[s] = true
	}
	type fileKey struct{ repo, path string }
	type symKey struct {
		repo string
		id   graph.NodeID
	}
	groups := map[fileKey]*FileGroup{}
	syms := map[symKey]int{} // index into the group's Symbols
	var order []fileKey
	for _, r := range results {
		for _, f := range r.Files {
			fk := fileKey{f.Repo, f.Path}
			g, ok := groups[fk]
			if !ok {
				g = &FileGroup{Repo: f.Repo, Path: f.Path, Depth: f.Depth}
				groups[fk] = g
				order = append(order, fk)
			}
			for _, s := range f.Symbols {
				if isSeed[s.ID] {
					continue
				}
				sk := symKey{s.Repo, s.ID}
				if i, ok := syms[sk]; ok {
					if s.Depth < g.Symbols[i].Depth {
						g.Symbols[i] = s
					}
					continue
				}
				syms[sk] = len(g.Symbols)
				g.Symbols = append(g.Symbols, s)
			}
		}
	}
	out := ImpactResult{Seed: results[0].Seed, Direction: results[0].Direction}
	for _, fk := range order {
		g := groups[fk]
		if len(g.Symbols) == 0 {
			continue
		}
		g.Depth = g.Symbols[0].Depth
		for _, s := range g.Symbols {
			if s.Depth < g.Depth {
				g.Depth = s.Depth
			}
		}
		sort.Slice(g.Symbols, func(i, j int) bool {
			if g.Symbols[i].Line != g.Symbols[j].Line {
				return g.Symbols[i].Line < g.Symbols[j].Line
			}
			return g.Symbols[i].ID < g.Symbols[j].ID
		})
		out.Files = append(out.Files, *g)
	}
	sort.SliceStable(out.Files, func(i, j int) bool {
		if out.Files[i].Depth != out.Files[j].Depth {
			return out.Files[i].Depth < out.Files[j].Depth
		}
		if out.Files[i].Repo != out.Files[j].Repo {
			return out.Files[i].Repo < out.Files[j].Repo
		}
		return out.Files[i].Path < out.Files[j].Path
	})
	out.TotalFiles = len(out.Files)
	for _, r := range results {
		out.Truncated = out.Truncated || r.Truncated
		out.Walked += r.Walked
		out.Tests += r.Tests
	}
	if limit > 0 && len(out.Files) > limit {
		out.Files = out.Files[:limit]
		out.Truncated = true
	}
	for _, g := range out.Files {
		out.Symbols += len(g.Symbols)
	}
	return out
}
