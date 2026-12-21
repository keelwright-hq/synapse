package rank

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// Candidate is one node a seed query could mean, as listed by AmbiguousError.
type Candidate struct {
	ID   graph.NodeID `json:"id"`
	URI  string       `json:"uri,omitempty"`
	Kind string       `json:"kind"`
	Name string       `json:"name"`
	Path string       `json:"path,omitempty"`
	Line int          `json:"line,omitempty"`
	// Test marks test, mock or fixture code (a mock route, a file under test/).
	Test bool `json:"test,omitempty"`
	// ctor marks a constructor listed with its own type (see PickSeeds).
	ctor bool
}

// Ref is what to pass back as a seed to pick this candidate: its repo:// URI,
// or its node ID in a graph without URIs.
func (c Candidate) Ref() string {
	if c.URI != "" {
		return c.URI
	}
	return string(c.ID)
}

// maxCandidates caps the list an AmbiguousError prints.
const maxCandidates = 10

// WriteCandidates writes one numbered line per candidate: the ref to pass
// back, then kind, path and line.
func WriteCandidates(b *strings.Builder, cands []Candidate) {
	WriteCandidatesFrom(b, cands, 1)
}

// WriteCandidatesFrom is WriteCandidates numbered from start.
func WriteCandidatesFrom(b *strings.Builder, cands []Candidate, start int) {
	for i, c := range cands {
		i += start - 1
		where := c.Path
		if c.Line > 0 {
			where = fmt.Sprintf("%s:%d", c.Path, c.Line)
		}
		flag := ""
		if c.Test {
			flag = " [test/mock]"
		}
		ref := c.Ref()
		// A repo:// ref already names the path and kind; add only the line.
		if strings.Contains(ref, c.Path+"#"+c.Kind+":") {
			where = ""
			if c.Line > 0 {
				where = fmt.Sprintf(" L%d", c.Line)
			}
			fmt.Fprintf(b, "\n  %d. %s%s%s", i+1, ref, where, flag)
			continue
		}
		fmt.Fprintf(b, "\n  %d. %s  (%s %s%s)", i+1, ref, c.Kind, where, flag)
	}
}

// AmbiguousError reports a seed that matches more than one node, with the
// matches ranked best first so a caller can pick one.
type AmbiguousError struct {
	Query      string      `json:"query"`
	Total      int         `json:"total"`
	Candidates []Candidate `json:"candidates"`
}

func (e *AmbiguousError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "rank: ambiguous symbol %q (%d matches, best first); pass one of these as the symbol, or --repo to scope:", e.Query, e.Total)
	WriteCandidates(&b, e.Candidates)
	if e.Total > len(e.Candidates) {
		fmt.Fprintf(&b, "\n  +%d more", e.Total-len(e.Candidates))
	}
	return b.String()
}

func newAmbiguousError(query string, matches []graph.Node) *AmbiguousError {
	cands := make([]Candidate, 0, len(matches))
	for _, m := range matches {
		cands = append(cands, Candidate{
			ID: m.ID, URI: propURI(m), Kind: m.Kind, Name: m.Name, Path: m.Path,
			Line: propInt(m.Props, "start_line"), Test: isTestNode(m),
		})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.Test != b.Test {
			return !a.Test
		}
		if ra, rb := kindRank(a.Kind), kindRank(b.Kind); ra != rb {
			return ra < rb
		}
		return a.Ref() < b.Ref()
	})
	err := &AmbiguousError{Query: query, Total: len(cands), Candidates: cands}
	if len(err.Candidates) > maxCandidates {
		err.Candidates = err.Candidates[:maxCandidates]
	}
	return err
}

// kindRank orders candidates: definitions, then members, then containers.
func kindRank(kind string) int {
	switch kind {
	case parse.KindOperation, parse.KindType, parse.KindFunction, parse.KindMethod, parse.KindConstant:
		return 0
	case parse.KindSchema, parse.KindField:
		return 1
	case parse.KindModule, parse.KindFile, parse.KindPackage:
		return 2
	}
	return 3
}

// isTestNode reports a node in test, mock or fixture code: a route marked
// test at index time, or a node whose file is a test path.
func isTestNode(n graph.Node) bool {
	if n.Props["test"] == "1" {
		return true
	}
	return n.Path != "" && parse.IsTestPath(n.Path)
}

// productionOnly drops test and mock nodes.
func productionOnly(matches []graph.Node) []graph.Node {
	var out []graph.Node
	for _, m := range matches {
		if !isTestNode(m) {
			out = append(out, m)
		}
	}
	return out
}

// parseRouteQuery splits "GET /api/orders", "/api/orders/{id}" or a full URL
// into an upper-case method ("" for any) and a normalized path. ok is false
// when the query is not shaped like a route.
func parseRouteQuery(q string) (method, path string, ok bool) {
	q = strings.TrimSpace(q)
	if m, rest, found := strings.Cut(q, " "); found {
		rest = strings.TrimSpace(rest)
		if !isMethodWord(m) {
			return "", "", false
		}
		method, q = strings.ToUpper(m), rest
	}
	if strings.HasPrefix(q, "http://") || strings.HasPrefix(q, "https://") {
		u, err := url.Parse(q)
		if err != nil {
			return "", "", false
		}
		q = u.Path
		if q == "" {
			q = "/"
		}
	}
	if !strings.HasPrefix(q, "/") || strings.ContainsAny(q, " \t") {
		return "", "", false
	}
	return method, parse.NormalizeHTTPPath(q), true
}

func isMethodWord(s string) bool {
	switch strings.ToUpper(s) {
	case "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "*", "ANY":
		return true
	}
	return false
}

// routeMatches finds code and contract operations serving a route-shaped
// query. A query without a method matches every method on that path.
func routeMatches(store graph.Store, query string) ([]graph.Node, error) {
	method, path, ok := parseRouteQuery(query)
	if !ok {
		return nil, nil
	}
	var out []graph.Node
	err := store.ForEachNode(func(n graph.Node) bool {
		if n.Kind != parse.KindOperation || n.Props["path"] == "" {
			return true
		}
		if parse.NormalizeHTTPPath(n.Props["path"]) != path {
			return true
		}
		if method != "" && method != "*" && method != "ANY" && !strings.EqualFold(n.Props["method"], method) {
			return true
		}
		out = append(out, n)
		return true
	})
	return out, err
}

// constantValueMatches finds constants whose string value is the query, with
// or without surrounding quotes.
func constantValueMatches(store graph.Store, query string) ([]graph.Node, error) {
	v := strings.TrimSpace(query)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'' || v[0] == '`') && v[len(v)-1] == v[0] {
		v = v[1 : len(v)-1]
	}
	if v == "" {
		return nil, nil
	}
	var out []graph.Node
	err := store.ForEachNode(func(n graph.Node) bool {
		if n.Kind == parse.KindConstant && n.Props[parse.PropConstValue] == v {
			out = append(out, n)
		}
		return true
	})
	return out, err
}

// NotFoundError reports a seed that matches no node. Suggestions lists the
// declarations a mistyped or over-qualified name most likely meant: the same
// name in another case, or the last part of a qualified name
// ("Wrong.Ns.ICatalogService" suggests every ICatalogService). It wraps
// graph.ErrNotFound.
type NotFoundError struct {
	Query       string      `json:"query"`
	Suggestions []Candidate `json:"suggestions,omitempty"`
}

func (e *NotFoundError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v: symbol %q", graph.ErrNotFound, e.Query)
	if len(e.Suggestions) > 0 {
		b.WriteString("; similar declarations (pass one as the symbol):")
		WriteCandidates(&b, e.Suggestions)
	}
	return b.String()
}

func (e *NotFoundError) Unwrap() error { return graph.ErrNotFound }

// MapPaths rewrites every suggestion path in e with m.
func (e *NotFoundError) MapPaths(m PathMapper) {
	if m == nil {
		return
	}
	for i := range e.Suggestions {
		e.Suggestions[i].Path = m.Map(repoOfURI(e.Suggestions[i].URI), e.Suggestions[i].Path)
	}
}

// newNotFoundError builds a NotFoundError with up to maxCandidates
// suggestions.
func newNotFoundError(store graph.Store, query string) *NotFoundError {
	e := &NotFoundError{Query: query}
	q := strings.TrimSuffix(strings.TrimSpace(query), "()")
	member := "" // Type.Member of a repo:// URI or node ID
	if _, decl, ok := strings.Cut(q, "#"); ok {
		// "method:Store.Find(string)" in a URI, "Store.Find(string)" in an ID.
		decl, _, _ = strings.Cut(decl, "(")
		if strings.HasPrefix(q, uri.Scheme+"://") {
			_, decl, _ = strings.Cut(decl, ":") // "" for "#file"
		}
		q, member = decl, decl
	}
	if q == "" || strings.Contains(q, "://") || strings.HasPrefix(q, "/") {
		return e
	}
	last := q
	if i := strings.LastIndexAny(q, ".:\\"); i >= 0 && i < len(q)-1 {
		last = q[i+1:]
	}
	var matches []graph.Node
	_ = store.ForEachNode(func(n graph.Node) bool {
		switch n.Kind {
		case parse.KindFunction, parse.KindMethod, parse.KindType, parse.KindConstant, parse.KindOperation:
		default:
			return true
		}
		if n.Name == "" || n.Props[parse.PropExternal] == "1" {
			return true
		}
		if strings.EqualFold(n.Name, q) || (last != q && strings.EqualFold(n.Name, last)) {
			matches = append(matches, n)
		}
		return true
	})
	if len(matches) == 0 {
		return e
	}
	// A stale or mistyped URI names its declaration in full: the same
	// Type.Member elsewhere beats every other member of that name.
	var same []graph.Node
	for _, m := range matches {
		if member != "" && declFragment(m.ID) == member {
			same = append(same, m)
		}
	}
	if len(same) > 0 {
		matches = same
	}
	amb := newAmbiguousError(query, matches)
	e.Suggestions = amb.Candidates
	return e
}
