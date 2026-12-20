package rank

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
)

func TestMergeImpactKeepsShallowestAndDropsSeeds(t *testing.T) {
	a := ImpactResult{Seed: "type:a#E", Direction: "in", Files: []FileGroup{
		{Repo: "a", Path: "x.cs", Depth: 2, Symbols: []SymbolRef{{ID: "m:x#X.Run", Repo: "a", Depth: 2, Line: 3}}},
		{Repo: "b", Path: "e.cs", Depth: 1, Symbols: []SymbolRef{{ID: "type:b#E", Repo: "b", Depth: 1}}},
	}}
	b := ImpactResult{Seed: "type:b#E", Direction: "in", Files: []FileGroup{
		{Repo: "a", Path: "x.cs", Depth: 1, Symbols: []SymbolRef{{ID: "m:x#X.Run", Repo: "a", Depth: 1, Line: 3}}},
		{Repo: "b", Path: "h.cs", Depth: 1, Symbols: []SymbolRef{{ID: "m:h#H.Handle", Repo: "b", Depth: 1, Line: 4}}},
	}}
	got := MergeImpact([]ImpactResult{a, b}, []graph.NodeID{"type:a#E", "type:b#E"}, 0)
	if len(got.Files) != 2 || got.Symbols != 2 || got.TotalFiles != 2 {
		t.Fatalf("merged: %+v", got)
	}
	for _, f := range got.Files {
		if f.Path == "x.cs" && (f.Depth != 1 || f.Symbols[0].Depth != 1) {
			t.Fatalf("x.cs keeps depth 1: %+v", f)
		}
		if f.Path == "e.cs" {
			t.Fatalf("seed copy listed: %+v", f)
		}
	}
	if got = MergeImpact([]ImpactResult{a, b}, nil, 1); !got.Truncated || len(got.Files) != 1 {
		t.Fatalf("limit: %+v", got)
	}
}

func TestPickSeedsKeepsErrorWhenMatchesAreNotAllListed(t *testing.T) {
	err := &AmbiguousError{Query: "Handle", Total: 39, Candidates: make([]Candidate, maxCandidates)}
	if p, ok := PickSeeds(nil, err, true); ok {
		t.Fatalf("picked from a partial list: %+v", p)
	}
}
