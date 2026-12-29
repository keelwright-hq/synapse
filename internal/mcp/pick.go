package mcpserver

import (
	"errors"
	"fmt"
	"strings"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/usage"
	"github.com/mark3labs/mcp-go/mcp"
)

// Agents do not retry a failed lookup: in the eShop bench (q4) 0 of 9
// "ambiguous" and "not found" errors were followed by the call the error
// named, even though the error listed the refs to pass. So a lookup that
// matches several nodes, or none but has a close declaration, is answered
// for the best match, and a note before the JSON says which match was used
// and lists the others with the call to make for them.

// answerFn runs one tool's query for a symbol argument.
type answerFn func(symbol string) (any, error)

// answerOrPick runs answer for query. When query is ambiguous, or unknown
// with a close declaration, it runs answer for the picked ref instead and
// puts a note before the result.
func answerOrPick(store graph.Store, mn memberNames, tool, arg, query string, paths rank.PathMapper, answer answerFn) *mcp.CallToolResult {
	out, err := lookup(store, mn, query, answer)
	if err == nil {
		return mustJSON(out)
	}
	p, ok := rank.PickSeeds(store, err, false)
	if !ok {
		return lookupErr(store, tool, arg, err, paths)
	}
	out, err2 := answer(p.Answered[0].Ref())
	if err2 != nil {
		// The pick failed too (no path, no data): report the first error so
		// the agent sees every candidate.
		return seedErr(tool, arg, err, paths)
	}
	p.MapPaths(paths)
	return tag(withNote(mustJSON(out), pickNote(tool, arg, p, mostConnected)), pickOutcome(p.NotFound, p.Copies))
}

// impactOrPick is answerOrPick for affected and dependencies: a name whose
// matches are copies of one declaration (an event class each service
// declares) is answered for every copy, merged. arg names what to set in the
// next call.
func impactOrPick(store graph.Store, mn memberNames, tool, arg, query string, limit int, paths rank.PathMapper, run func(ref string) (rank.ImpactResult, error), wrap func(rank.ImpactResult) any) *mcp.CallToolResult {
	res, err := lookup(store, mn, query, run)
	if err == nil {
		return mustJSON(wrap(res))
	}
	p, ok := rank.PickSeeds(store, err, true)
	if !ok {
		return lookupErr(store, tool, arg, err, paths)
	}
	var (
		results []rank.ImpactResult
		seeds   []graph.NodeID
	)
	for _, c := range p.Answered {
		r, err := run(c.Ref())
		if err != nil {
			continue
		}
		results = append(results, r)
		seeds = append(seeds, r.Seed)
	}
	if len(results) == 0 {
		return seedErr(tool, arg, err, paths)
	}
	merged := results[0]
	if len(results) > 1 {
		merged = rank.MergeImpact(results, seeds, limit)
	}
	p.MapPaths(paths)
	return tag(withNote(mustJSON(wrap(merged)), pickNote(tool, arg, p, mostConnected)), pickOutcome(p.NotFound, p.Copies))
}

// pathOrPick answers shortest_path when from or to is ambiguous: it tries
// the best few candidates of each side, best first, and keeps the shortest
// path found.
// It returns an error result, or the path, the note to put before it and
// the pick's usage outcome ("" and "" when both sides resolved).
func pathOrPick(store graph.Store, mn memberNames, fromArg, toArg string, maxHops int, paths rank.PathMapper) (*mcp.CallToolResult, rank.PathResult, string, string) {
	const perSide = 3
	side := func(arg, q string) ([]string, *rank.Pick, *mcp.CallToolResult) {
		ref, err := lookup(store, mn, q, func(r string) (string, error) {
			_, err := rank.ResolveSeed(store, r)
			return r, err
		})
		if err == nil {
			q = ref
		}
		if err != nil {
			p, ok := rank.PickSeeds(store, err, false)
			if !ok {
				return nil, nil, lookupErr(store, "shortest_path", arg, err, paths)
			}
			var refs []string
			for _, c := range append(append([]rank.Candidate(nil), p.Answered...), p.Alternatives...) {
				if len(refs) == perSide {
					break
				}
				refs = append(refs, c.Ref())
			}
			return refs, p, nil
		}
		return []string{q}, nil, nil
	}
	froms, fromPick, errRes := side("from", fromArg)
	if errRes != nil {
		return errRes, rank.PathResult{}, "", ""
	}
	tos, toPick, errRes := side("to", toArg)
	if errRes != nil {
		return errRes, rank.PathResult{}, "", ""
	}
	var (
		best             rank.PathResult
		bestFrom, bestTo string
		firstErr         error
	)
	for _, f := range froms {
		for _, t := range tos {
			from, err := rank.ResolveSeed(store, f)
			if err != nil {
				return lookupErr(store, "shortest_path", "from", err, paths), rank.PathResult{}, "", ""
			}
			to, err := rank.ResolveSeed(store, t)
			if err != nil {
				return lookupErr(store, "shortest_path", "to", err, paths), rank.PathResult{}, "", ""
			}
			res, err := rank.ShortestPath(store, from, to, maxHops)
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if best.Steps == nil || len(res.Steps) < len(best.Steps) {
				best, bestFrom, bestTo = res, f, t
			}
		}
	}
	if best.Steps == nil {
		if fromPick == nil && toPick == nil {
			res := seedErr("shortest_path", "from", firstErr, paths)
			if errors.Is(firstErr, graph.ErrNotFound) {
				// Both ends resolved, so not found means no path.
				tag(res, usage.ErrNoPath)
			}
			return res, rank.PathResult{}, "", ""
		}
		var b strings.Builder
		fmt.Fprintf(&b, "No dependency path within %d hops from any of %s to any of %s. Tried:", maxHops, quoteRefs(froms), quoteRefs(tos))
		b.WriteString("\n  from: " + strings.Join(froms, ", "))
		b.WriteString("\n  to: " + strings.Join(tos, ", "))
		b.WriteString("\nCall affected or dependencies on one end to see what it reaches.")
		return tag(mcp.NewToolResultError(b.String()), usage.ErrNoPath), rank.PathResult{}, "", ""
	}
	var (
		notes   []string
		outcome string
	)
	for _, s := range []struct {
		arg, ref string
		p        *rank.Pick
	}{{"from", bestFrom, fromPick}, {"to", bestTo, toPick}} {
		if s.p == nil {
			continue
		}
		// Report the candidate the path was found from, not the first pick.
		all := append(append([]rank.Candidate(nil), s.p.Answered...), s.p.Alternatives...)
		var used []rank.Candidate
		var rest []rank.Candidate
		for _, c := range all {
			if c.Ref() == s.ref {
				used = append(used, c)
			} else {
				rest = append(rest, c)
			}
		}
		s.p.Answered, s.p.Alternatives = used, rest
		if outcome == "" {
			outcome = pickOutcome(s.p.NotFound, s.p.Copies)
		}
		s.p.MapPaths(paths)
		notes = append(notes, pickNote("shortest_path", s.arg, s.p, "the one the shortest path "+map[string]string{"from": "starts at", "to": "ends at"}[s.arg]))
	}
	return nil, best, strings.Join(notes, "\n"), outcome
}

func quoteRefs(refs []string) string {
	if len(refs) == 1 {
		return "1 candidate"
	}
	return fmt.Sprintf("%d candidates", len(refs))
}

// pickNote says, in a few lines an agent reads before the JSON, which match
// the answer is for and how to ask for another.
// mostConnected is why answerOrPick and impactOrPick chose their match.
const mostConnected = "the most connected one"

// why names the rule that chose a single match ("the most connected one").
func pickNote(tool, arg string, p *rank.Pick, why string) string {
	var b strings.Builder
	switch {
	case p.NotFound:
		fmt.Fprintf(&b, "No symbol named %q. This answer is for the closest declaration:", p.Query)
	case p.Copies:
		fmt.Fprintf(&b, "%q names %d copies of the same %s (one per file or service). This answer covers all of them, merged:", p.Query, len(p.Answered), p.Answered[0].Kind)
	default:
		fmt.Fprintf(&b, "%q matches %d symbols. This answer is for %s:", p.Query, p.Total, why)
	}
	rank.WriteCandidates(&b, p.Answered)
	if len(p.Alternatives) > 0 {
		fmt.Fprintf(&b, "\nIf the question meant another, call %s again with %s set to its ref:", tool, arg)
		rank.WriteCandidatesFrom(&b, p.Alternatives, len(p.Answered)+1)
	}
	return b.String()
}

// lookupErr is seedErr, except that a name with no close declaration lists
// the indexed names that contain it, so the agent has refs and paths
// without another call.
func lookupErr(store graph.Store, tool, arg string, err error, paths rank.PathMapper) *mcp.CallToolResult {
	var nf *rank.NotFoundError
	if !errors.As(err, &nf) || len(nf.Suggestions) > 0 {
		return seedErr(tool, arg, err, paths)
	}
	q := strings.TrimSuffix(strings.TrimSpace(nf.Query), "()")
	if i := strings.LastIndexAny(q, ".:"); i >= 0 && i < len(q)-1 {
		q = q[i+1:]
	}
	if len(q) < 3 {
		return seedErr(tool, arg, err, paths)
	}
	nodes, total, serr := rank.SearchRanked(store, q, 5)
	if serr != nil || len(nodes) == 0 {
		return seedErr(tool, arg, err, paths)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "No symbol named %q. Names that contain %q (call %s again with %s set to a ref, or Read the path):", nf.Query, q, tool, arg)
	for i, n := range rank.Briefs(nodes, paths) {
		where := n.Path
		if n.Line > 0 {
			where = fmt.Sprintf("%s:%d", n.Path, n.Line)
		}
		fmt.Fprintf(&b, "\n  %d. %s  (%s %s)", i+1, n.Ref, n.Kind, where)
	}
	if total > len(nodes) {
		fmt.Fprintf(&b, "\n  +%d more: call search_graph", total-len(nodes))
	}
	return tag(mcp.NewToolResultError(b.String()), usage.ErrNotFound)
}

// withNote puts note before the result's content as its own text block.
func withNote(res *mcp.CallToolResult, note string) *mcp.CallToolResult {
	if res == nil || res.IsError || note == "" {
		return res
	}
	res.Content = append([]mcp.Content{mcp.NewTextContent(note)}, res.Content...)
	return res
}

func mustJSON(v any) *mcp.CallToolResult {
	res, _ := jsonResult(v)
	return res
}
