package docs

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// minLiteralLen is the shortest constant value or route path that docs link
// by value. Shorter strings ("/", "v1", "id") match too much prose.
const minLiteralLen = 5

// LinkableLiteral reports a string value specific enough to link prose to:
// at least minLiteralLen bytes, no whitespace, and at least one of / . : @ -
// so a plain word ("orders", "enabled") never links. Paths, URLs, topics
// ("orders.created") and service names ("assistant-service") pass.
func LinkableLiteral(v string) bool {
	if len(v) < minLiteralLen || strings.ContainsAny(v, " \t\r\n") {
		return false
	}
	return strings.ContainsAny(v, "/.:@-")
}

// tokenTrim is the punctuation stripped from both ends of a prose token
// before it is compared with a literal: quotes, Markdown emphasis, brackets,
// and sentence punctuation.
const tokenTrim = "\"'`*_()[]<>,;!|"

// LiteralTokens splits a line of prose into the strings a constant value or
// route path could equal: each whitespace-separated token with quotes,
// brackets and trailing sentence punctuation removed. For a URL it also
// yields its path, and for a path its form without a query or fragment.
func LiteralTokens(line string) []string {
	var out []string
	for _, raw := range strings.Fields(line) {
		tok := trimToken(raw)
		if tok == "" {
			continue
		}
		out = append(out, tok)
		if i := strings.Index(tok, "://"); i > 0 {
			rest := tok[i+3:]
			if j := strings.IndexByte(rest, '/'); j >= 0 {
				p := rest[j:]
				out = append(out, p)
				if k := strings.IndexAny(p, "?#"); k > 0 {
					out = append(out, p[:k])
				}
			}
			continue
		}
		if strings.HasPrefix(tok, "/") {
			if k := strings.IndexAny(tok, "?#"); k > 0 {
				out = append(out, tok[:k])
			}
		}
	}
	return out
}

func trimToken(s string) string {
	for {
		t := strings.Trim(s, tokenTrim)
		// A sentence ends "see /api/orders." or "orders.created:"; a value
		// rarely ends in . or : so drop one trailing mark.
		t = strings.TrimRight(t, ".:?")
		if t == s {
			return t
		}
		s = t
	}
}

// buildLiteralIndex maps linkable constant values and route paths to the nodes
// that carry them. A route path is keyed both as written and normalized
// ("{id}" and ":id" both become "{}"), so prose may use either style.
func buildLiteralIndex(store graph.Store) (map[string][]graph.NodeID, error) {
	idx := make(map[string][]graph.NodeID)
	add := func(key string, id graph.NodeID) {
		for _, have := range idx[key] {
			if have == id {
				return
			}
		}
		idx[key] = append(idx[key], id)
	}
	err := store.ForEachNode(func(n graph.Node) bool {
		switch n.Kind {
		case parse.KindConstant:
			if v := n.Props[parse.PropConstValue]; LinkableLiteral(v) {
				add(v, n.ID)
				if strings.HasPrefix(v, "/") {
					add(routeKey(v), n.ID)
				}
			}
		case parse.KindOperation:
			if p := n.Props["path"]; strings.HasPrefix(p, "/") && LinkableLiteral(p) {
				add(routeKey(p), n.ID)
			}
		}
		return true
	})
	return idx, err
}

// routeKey is the lookup key for a path: normalized and marked so it never
// collides with a constant value written the same way.
func routeKey(p string) string {
	return "route:" + parse.NormalizeHTTPPath(p)
}

// MatchLiteral reports whether a prose token equals the query literal: the
// same string, or the same route path after normalizing parameters.
func MatchLiteral(token, query string) bool {
	if token == query {
		return true
	}
	return strings.HasPrefix(token, "/") && strings.HasPrefix(query, "/") &&
		parse.NormalizeHTTPPath(token) == parse.NormalizeHTTPPath(query)
}

// maxLiteralTargets caps the nodes one value links to: a value shared by
// more constants than this is a convention ("application/json"), not a name.
const maxLiteralTargets = 5

// literalMatches returns the nodes a prose token names by value.
func literalMatches(idx map[string][]graph.NodeID, tok string) []graph.NodeID {
	if len(idx) == 0 || !LinkableLiteral(tok) {
		return nil
	}
	out := idx[tok]
	if strings.HasPrefix(tok, "/") {
		for _, id := range idx[routeKey(tok)] {
			dup := false
			for _, have := range out {
				if have == id {
					dup = true
					break
				}
			}
			if !dup {
				out = append(out, id)
			}
		}
	}
	if len(out) > maxLiteralTargets {
		return nil
	}
	return out
}
