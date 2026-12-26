package mcpserver

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/uri"
)

// memberNames lets a symbol argument name the workspace member it means:
// "webapp:CheckoutAsync", or a dotted prefix that is a member or project
// folder name ("WebAppComponents.CatalogService.GetCatalogItems",
// "Ordering.API.CreateOrderAsync"). In the q5 eShop bench the single pick
// chose the most connected match, ClientApp's or HybridApp's copy, in 2 of 3
// ambiguous lookups where the question named the app; a named member now
// decides. Keys are normalized names (lower case, letters and digits only).
type memberNames map[string]string

func newMemberNames(roots map[string]string) memberNames {
	if len(roots) == 0 {
		return nil
	}
	mn := memberNames{}
	names := make([]string, 0, len(roots))
	for name := range roots {
		names = append(names, name)
	}
	sort.Strings(names)
	// Member names first, then folder names; a key two members share
	// (web-app and webapp) names neither, so the lookup falls back to the
	// plain name instead of guessing.
	clash := map[string]bool{}
	for _, pass := range []func(string) string{
		func(name string) string { return name },
		func(name string) string { return filepath.Base(roots[name]) },
	} {
		added := map[string]string{}
		for _, name := range names {
			k := normMember(pass(name))
			if k == "" {
				continue
			}
			if _, done := mn[k]; done || clash[k] {
				continue // set by member names, or already a clash
			}
			if other, ok := added[k]; ok && other != name {
				clash[k] = true
				continue
			}
			added[k] = name
		}
		for k, name := range added {
			if !clash[k] {
				mn[k] = name
			}
		}
	}
	return mn
}

func normMember(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// dropPlaceholder removes a literal "member:" (or "{member}:") in front of a
// name: the placeholder from the argument description, copied as written. A
// workspace that has a member of that name keeps it.
func (mn memberNames) dropPlaceholder(query string) string {
	i := strings.IndexByte(query, ':')
	if len(mn) == 0 || i < 0 || normMember(query[:i]) != "member" || mn["member"] != "" ||
		strings.HasPrefix(query[i:], "::") || strings.HasPrefix(query[i:], "://") {
		return query
	}
	if rest := strings.TrimSpace(query[i+1:]); rest != "" {
		return rest
	}
	return query
}

// split returns the member query names and the rest of the query. explicit
// is true for the "member:Name" form, which is tried before the plain
// lookup; a dotted prefix is only tried when the whole query does not
// resolve (it may be a namespace).
func (mn memberNames) split(query string) (member, rest string, explicit bool) {
	if len(mn) == 0 || strings.Contains(query, "://") {
		return "", "", false
	}
	if i := strings.IndexByte(query, ':'); i > 0 && i < len(query)-1 && query[i+1] != ':' {
		if m, ok := mn[normMember(query[:i])]; ok {
			return m, strings.TrimSpace(query[i+1:]), true
		}
		return "", "", false
	}
	if strings.ContainsAny(query, " /") {
		return "", "", false // a route or a path
	}
	segs := strings.Split(query, ".")
	for k := len(segs) - 1; k >= 1; k-- {
		if m, ok := mn[normMember(strings.Join(segs[:k], "."))]; ok {
			return m, strings.Join(segs[k:], "."), false
		}
	}
	return "", "", false
}

// resolveInMember looks query up in the member it names. ok is false when
// it names no member. On success ref is the node's repo:// URI.
func (mn memberNames) resolveInMember(store graph.Store, query string, explicitOnly bool) (ref string, err error, ok bool) {
	member, rest, explicit := mn.split(query)
	if member == "" || rest == "" || (explicitOnly && !explicit) {
		return "", nil, false
	}
	id, err := rank.ResolveSeedInRepo(store, member, rest)
	if err != nil {
		return "", err, true
	}
	ref = string(id)
	if ri, isFed := store.(interface {
		GetNodeInRepo(string, graph.NodeID) (graph.Node, error)
	}); isFed {
		if n, gerr := ri.GetNodeInRepo(member, id); gerr == nil && n.Props[uri.PropKey] != "" {
			ref = n.Props[uri.PropKey]
		}
	}
	return ref, nil, true
}

// lookup runs answer for query, honoring a member the query names: the
// "member:Name" form first, a dotted member prefix when the plain query
// fails. It returns the answer, or the error to pick from: the member's
// error when the query named a member and the lookup there is ambiguous
// or unknown.
func lookup[T any](store graph.Store, mn memberNames, query string, answer func(string) (T, error)) (T, error) {
	var zero T
	query = mn.dropPlaceholder(query)
	if ref, merr, ok := mn.resolveInMember(store, query, true); ok {
		if merr != nil {
			return zero, merr
		}
		return answer(ref)
	}
	out, err := answer(query)
	if err == nil {
		return out, nil
	}
	ref, merr, ok := mn.resolveInMember(store, query, false)
	if !ok {
		return zero, err
	}
	if merr != nil {
		if _, pickable := rank.PickSeeds(store, merr, false); pickable {
			return zero, merr
		}
		return zero, err
	}
	return answer(ref)
}
