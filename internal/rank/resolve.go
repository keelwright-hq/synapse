package rank

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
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
	for i, c := range e.Candidates {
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
			fmt.Fprintf(&b, "\n  %d. %s%s%s", i+1, ref, where, flag)
			continue
		}
		fmt.Fprintf(&b, "\n  %d. %s  (%s %s%s)", i+1, ref, c.Kind, where, flag)
	}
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
