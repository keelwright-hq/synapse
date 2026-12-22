package index

import (
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// csClientTypes finds the HttpClient members of C# types that calls in other
// files go through: `_http.GetAsync(...)` where a base class, or another part
// of the same partial class, declares `_http`.
type csClientTypes struct {
	store graph.Store
	types map[graph.NodeID]graph.Node
	// parts are the parts of a partial type, by namespace and name.
	parts map[string][]graph.NodeID
}

// csClientMember is an HttpClient member and the BaseAddress its class sets.
type csClientMember struct {
	private bool
	base    string // literal
	tokens  []string
	tail    string
}

func newCSClientTypes(store graph.Store) *csClientTypes {
	return &csClientTypes{store: store, types: map[graph.NodeID]graph.Node{}, parts: map[string][]graph.NodeID{}}
}

func (t *csClientTypes) add(n graph.Node) {
	if languageFamily(n.Path) != "cs" {
		return
	}
	t.types[n.ID] = n
	if hasModifier(n, "partial") {
		k := partKey(n)
		t.parts[k] = append(t.parts[k], n.ID)
	}
}

func partKey(n graph.Node) string { return n.Props[parse.PropNamespace] + "\x00" + n.Name }

// withParts is id and, for a partial type, its other parts.
func (t *csClientTypes) withParts(id graph.NodeID) []graph.NodeID {
	n := t.types[id]
	if !hasModifier(n, "partial") {
		return []graph.NodeID{id}
	}
	return t.parts[partKey(n)]
}

// receiver decides an HTTPCallMaybe receiver of a call in caller. ok is
// false when it is not known to be an HttpClient. callees returns the
// methods of a name that caller calls.
func (t *csClientTypes) receiver(caller graph.Node, ref string, callees func(string) ([]graph.Node, error)) (m csClientMember, ok bool, err error) {
	if name, isResult := strings.CutPrefix(ref, parse.ReceiverResult); isResult {
		methods, err := callees(name)
		if err != nil || len(methods) == 0 {
			return csClientMember{}, false, err
		}
		for _, n := range methods {
			if parse.TypeLeaf(strings.TrimPrefix(n.Props[parse.PropReturns], "await:")) != "HttpClient" {
				return csClientMember{}, false, nil
			}
		}
		return csClientMember{}, true, nil
	}
	class, name, _ := strings.Cut(strings.TrimPrefix(ref, parse.ReceiverMember), ".")
	return t.member(graph.NodeID("type:"+caller.Path+"#"+class), name)
}

// member finds the member name as code in type id sees it: in any part of
// the type, else in the nearest base type that lets derived types use it. A
// nearer member of another type hides it.
func (t *csClientTypes) member(id graph.NodeID, name string) (csClientMember, bool, error) {
	seen := map[graph.NodeID]bool{}
	level := t.withParts(id)
	for own := true; len(level) > 0; own = false {
		hidden := false
		var next []graph.NodeID
		for _, tid := range level {
			if seen[tid] {
				continue
			}
			seen[tid] = true
			n := t.types[tid]
			m, isClient := clientMember(n, name)
			if isClient && (own || !m.private) {
				return m, true, nil
			}
			if !isClient {
				vars := map[string][]string{}
				addVarTypes(vars, n.Props[parse.PropVarTypes])
				hidden = hidden || len(vars[name]) > 0
			}
			edges, err := t.store.OutEdges(tid, parse.EdgeInherits)
			if err != nil {
				return csClientMember{}, false, err
			}
			for _, e := range edges {
				next = append(next, t.withParts(e.To)...)
			}
		}
		if hidden {
			break
		}
		level = next
	}
	return csClientMember{}, false, nil
}

// clientMember reads type n's PropHTTPClientMembers record for name.
func clientMember(n graph.Node, name string) (csClientMember, bool) {
	for _, rec := range parse.DecodeRecords(n.Props[parse.PropHTTPClientMembers]) {
		if len(rec) >= 5 && rec[0] == name {
			return csClientMember{private: rec[1] == "1", base: rec[2], tokens: parse.SplitTokens(rec[3]), tail: rec[4]}, true
		}
	}
	return csClientMember{}, false
}

// applyBase puts the BaseAddress the member's class sets in place of the
// call's TypedClientToken. A call without that token has its base from its
// own file, or an absolute URL.
func (m csClientMember) applyBase(tokens []string, tail string) ([]string, string) {
	typed := ""
	var rest []string
	for _, tok := range tokens {
		if !strings.HasPrefix(tok, parse.TypedClientPrefix) {
			rest = append(rest, tok)
		} else if tok != parse.TypedClientRootedToken {
			typed = tok
		}
	}
	switch {
	case typed == "":
		return tokens, tail
	case m.base != "":
		return applyTypedClientBase(map[string]string{typed: m.base}, tokens, tail)
	case len(m.tokens) > 0:
		if tail != "" && m.tail != "" {
			tail = parse.NormalizeHTTPPath(m.tail + "/" + tail)
		}
		return unionTokens(rest, m.tokens), tail
	}
	return tokens, tail
}

// wrapperTokens is applyBase for a method that sends a request to the path in
// its parameter. A wrapper carries no base path, so a literal base leaves it
// with an unknown one, as when the member is declared in the same file.
func (m csClientMember) wrapperTokens(tokens []string) []string {
	if m.base == "" {
		tokens, _ = m.applyBase(tokens, "")
		return tokens
	}
	var rest []string
	for _, tok := range tokens {
		if !strings.HasPrefix(tok, parse.TypedClientPrefix) {
			rest = append(rest, tok)
		}
	}
	return rest
}
