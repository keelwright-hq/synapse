package rank_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func TestNeighborhoodGolden(t *testing.T) {
	store := memory.New()
	seed := graph.NodeID("func:a.go#Alpha")
	mustPut(t, store, graph.Node{ID: "file:a.go", Kind: parse.KindFile, Name: "a.go", Path: "a.go"})
	mustPut(t, store, graph.Node{ID: seed, Kind: parse.KindFunction, Name: "Alpha", Path: "a.go",
		Props: map[string]string{"start_line": "3", "end_line": "5"}})
	mustPut(t, store, graph.Node{ID: "func:a.go#Beta", Kind: parse.KindFunction, Name: "Beta", Path: "a.go"})
	mustPut(t, store, graph.Node{ID: "symbol:Printf", Kind: parse.KindSymbol, Name: "Printf"})
	mustEdge(t, store, graph.Edge{From: "file:a.go", To: seed, Type: parse.EdgeContains})
	mustEdge(t, store, graph.Edge{From: "file:a.go", To: "func:a.go#Beta", Type: parse.EdgeContains})
	mustEdge(t, store, graph.Edge{From: seed, To: "symbol:Printf", Type: parse.EdgeCalls})

	res, err := rank.Neighborhood(store, seed, rank.Options{Depth: 2, MaxNodes: 10})
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.MarshalIndent(stabilize(res), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')

	golden := filepath.Join("testdata", "neighborhood.golden.json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run UPDATE_GOLDEN=1): %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("golden mismatch\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestPackBudgetTightTruncatesSnippet(t *testing.T) {
	hits := []rank.Hit{
		{ID: "a", Kind: "function", Name: "A", Snippet: strings.Repeat("x", 200)},
	}
	out, trunc := rank.PackBudget(hits, 40)
	if !trunc || len(out) != 1 {
		t.Fatalf("got out=%v trunc=%v", out, trunc)
	}
	if len(out[0].Snippet) >= 200 {
		t.Fatalf("expected truncated snippet, got len=%d", len(out[0].Snippet))
	}
}

func TestPackBudgetDeterministic(t *testing.T) {
	hits := []rank.Hit{
		{ID: "a", Kind: "function", Name: "A", Snippet: "aaaaaaaaaa"},
		{ID: "b", Kind: "function", Name: "B", Snippet: "bbbbbbbbbb"},
		{ID: "c", Kind: "function", Name: "C", Snippet: "cccccccccc"},
	}
	out1, trunc1 := rank.PackBudget(hits, 120)
	out2, trunc2 := rank.PackBudget(hits, 120)
	if trunc1 != trunc2 || len(out1) != len(out2) {
		t.Fatalf("nondeterministic: %v/%v vs %v/%v", out1, trunc1, out2, trunc2)
	}
	if !trunc1 || len(out1) >= len(hits) {
		// budget is tight enough to truncate at least one
		if len(out1) == 0 {
			t.Fatal("expected at least one hit")
		}
	}
	b1, _ := json.Marshal(out1)
	b2, _ := json.Marshal(out2)
	if string(b1) != string(b2) {
		t.Fatalf("pack mismatch")
	}
}

func TestSnippetUsesLineRange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.go")
	body := "package p\n\nfunc Alpha() {\n\treturn\n}\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	store := memory.New()
	seed := graph.NodeID("func:a.go#Alpha")
	mustPut(t, store, graph.Node{ID: seed, Kind: parse.KindFunction, Name: "Alpha", Path: "a.go",
		Props: map[string]string{"start_line": "3", "end_line": "5"}})
	res, err := rank.Neighborhood(store, seed, rank.Options{Depth: 1, RootDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) == 0 || res.Hits[0].Snippet == "" {
		t.Fatalf("expected snippet, got %+v", res.Hits)
	}
	if res.Hits[0].StartLine != 3 || res.Hits[0].EndLine != 5 {
		t.Fatalf("line range: %+v", res.Hits[0])
	}
}

func stabilize(r rank.Result) rank.Result {
	for i := range r.Hits {
		r.Hits[i].Snippet = "" // root-dependent
	}
	return r
}

func mustPut(t *testing.T, s *memory.Store, n graph.Node) {
	t.Helper()
	if err := s.PutNode(n); err != nil {
		t.Fatal(err)
	}
}

func mustEdge(t *testing.T, s *memory.Store, e graph.Edge) {
	t.Helper()
	if err := s.PutEdge(e); err != nil {
		t.Fatal(err)
	}
}

func TestResolveSeedPrefersDefinitionOverSymbolPlaceholder(t *testing.T) {
	store := memory.New()
	mustPut(t, store, graph.Node{ID: "func:greet.go#helper", Kind: parse.KindFunction, Name: "helper", Path: "greet.go"})
	mustPut(t, store, graph.Node{ID: "symbol:helper", Kind: parse.KindSymbol, Name: "helper"})

	id, err := rank.ResolveSeed(store, "helper")
	if err != nil {
		t.Fatalf("ResolveSeed failed when symbol placeholder existed: %v", err)
	}
	if id != "func:greet.go#helper" {
		t.Fatalf("got %q, want func:greet.go#helper", id)
	}
}

func TestFindReferencesUnlinkedSymbolFallback(t *testing.T) {
	store := memory.New()
	mustPut(t, store, graph.Node{ID: "func:greet.go#Greet", Kind: parse.KindFunction, Name: "Greet", Path: "greet.go"})
	mustPut(t, store, graph.Node{ID: "func:greet.go#helper", Kind: parse.KindFunction, Name: "helper", Path: "greet.go"})
	mustPut(t, store, graph.Node{ID: "symbol:helper", Kind: parse.KindSymbol, Name: "helper"})
	mustEdge(t, store, graph.Edge{From: "func:greet.go#Greet", To: "symbol:helper", Type: parse.EdgeCalls})

	refs, err := rank.FindReferences(store, "func:greet.go#helper", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 1 || refs[0].From != "func:greet.go#Greet" {
		t.Fatalf("expected fallback incoming call from Greet, got %+v", refs)
	}
}

func TestNeighborhoodDirectSemanticNeighborsBeatTwoHopContainsSiblings(t *testing.T) {
	store := memory.New()
	seed := graph.NodeID("func:a.go#Alpha")
	fileA := graph.NodeID("file:a.go")
	sibling := graph.NodeID("func:a.go#Sibling")
	callee := graph.NodeID("func:b.go#Callee")
	docNode := graph.NodeID("doc:README.md#README")
	pkgNode := graph.NodeID("pkg:fmt")

	for _, n := range []graph.Node{
		{ID: fileA, Kind: parse.KindFile, Name: "a.go", Path: "a.go"},
		{ID: seed, Kind: parse.KindFunction, Name: "Alpha", Path: "a.go"},
		{ID: sibling, Kind: parse.KindFunction, Name: "Sibling", Path: "a.go"},
		{ID: callee, Kind: parse.KindFunction, Name: "Callee", Path: "b.go"},
		{ID: docNode, Kind: parse.KindDoc, Name: "README", Path: "README.md"},
		{ID: pkgNode, Kind: parse.KindPackage, Name: "fmt"},
	} {
		mustPut(t, store, n)
	}
	mustEdge(t, store, graph.Edge{From: fileA, To: seed, Type: parse.EdgeContains})
	mustEdge(t, store, graph.Edge{From: fileA, To: sibling, Type: parse.EdgeContains})
	mustEdge(t, store, graph.Edge{From: seed, To: callee, Type: parse.EdgeCalls})
	mustEdge(t, store, graph.Edge{From: docNode, To: seed, Type: parse.EdgeDocuments})
	mustEdge(t, store, graph.Edge{From: seed, To: pkgNode, Type: parse.EdgeImports})

	res, err := rank.Neighborhood(store, seed, rank.Options{Depth: 2, MaxNodes: 10})
	if err != nil {
		t.Fatal(err)
	}
	scores := map[graph.NodeID]float64{}
	for _, h := range res.Hits {
		scores[h.ID] = h.Score
	}
	if scores[callee] <= scores[sibling] {
		t.Fatalf("expected direct call neighbor (%v) > 2-hop sibling (%v)", scores[callee], scores[sibling])
	}
	if scores[docNode] <= scores[sibling] {
		t.Fatalf("expected direct doc neighbor (%v) > 2-hop sibling (%v)", scores[docNode], scores[sibling])
	}
	if scores[pkgNode] <= scores[sibling] {
		t.Fatalf("expected direct import neighbor (%v) > 2-hop sibling (%v)", scores[pkgNode], scores[sibling])
	}
}

func TestNeighborhoodIncorporatesEdgeWeightAndCount(t *testing.T) {
	store := memory.New()
	seed := graph.NodeID("func:a.go#Alpha")
	low := graph.NodeID("func:a.go#Low")
	high := graph.NodeID("func:a.go#High")
	docNeighbor := graph.NodeID("doc:README.md#Doc")
	heavyImport := graph.NodeID("pkg:heavy")

	mustPut(t, store, graph.Node{ID: seed, Kind: parse.KindFunction, Name: "Alpha", Path: "a.go"})
	mustPut(t, store, graph.Node{ID: low, Kind: parse.KindFunction, Name: "Low", Path: "a.go"})
	mustPut(t, store, graph.Node{ID: high, Kind: parse.KindFunction, Name: "High", Path: "a.go"})
	mustPut(t, store, graph.Node{ID: docNeighbor, Kind: parse.KindDoc, Name: "Doc", Path: "README.md"})
	mustPut(t, store, graph.Node{ID: heavyImport, Kind: parse.KindPackage, Name: "heavy"})

	mustEdge(t, store, graph.Edge{
		From: seed, To: low, Type: parse.EdgeObservedCalls,
		Props: map[string]string{parse.PropCount: "1"},
	})
	mustEdge(t, store, graph.Edge{
		From: seed, To: high, Type: parse.EdgeObservedCalls,
		Props: map[string]string{parse.PropCount: "25"},
	})
	mustEdge(t, store, graph.Edge{
		From: docNeighbor, To: seed, Type: parse.EdgeDocuments,
	})
	mustEdge(t, store, graph.Edge{
		From: seed, To: heavyImport, Type: parse.EdgeImports,
		Props: map[string]string{parse.PropCount: "32"},
	})

	res, err := rank.Neighborhood(store, seed, rank.Options{Depth: 1, MaxNodes: 10})
	if err != nil {
		t.Fatal(err)
	}
	scores := map[graph.NodeID]float64{}
	for _, h := range res.Hits {
		scores[h.ID] = h.Score
	}
	if scores[high] <= scores[low] {
		t.Fatalf("expected High (%v) to rank above Low (%v)", scores[high], scores[low])
	}
	if scores[heavyImport] <= scores[docNeighbor] {
		t.Fatalf("expected high-count import (%v) to outrank baseline documents edge (%v)", scores[heavyImport], scores[docNeighbor])
	}
}

// A symbol:<name> placeholder is shared by every call to that name, so the
// walk must not go through it: callers of len elsewhere are not neighbors.
func TestNeighborhoodPlaceholderIsLeaf(t *testing.T) {
	store := memory.New()
	seed := graph.NodeID("func:a.go#Alpha")
	mustPut(t, store, graph.Node{ID: seed, Kind: parse.KindFunction, Name: "Alpha", Path: "a.go"})
	mustPut(t, store, graph.Node{ID: "func:b.go#Other", Kind: parse.KindFunction, Name: "Other", Path: "b.go"})
	mustPut(t, store, graph.Node{ID: "symbol:len", Kind: parse.KindSymbol, Name: "len"})
	mustPut(t, store, graph.Node{ID: "symbol:append", Kind: parse.KindSymbol, Name: "append"})
	mustEdge(t, store, graph.Edge{From: seed, To: "symbol:len", Type: parse.EdgeCalls})
	mustEdge(t, store, graph.Edge{From: seed, To: "symbol:append", Type: parse.EdgeCalls})
	mustEdge(t, store, graph.Edge{From: "func:b.go#Other", To: "symbol:len", Type: parse.EdgeCalls})

	for _, include := range []bool{false, true} {
		res, err := rank.Neighborhood(store, seed, rank.Options{Depth: 2, MaxNodes: 10, IncludeExternal: include})
		if err != nil {
			t.Fatal(err)
		}
		ids := map[graph.NodeID]bool{}
		for _, h := range res.Hits {
			ids[h.ID] = true
		}
		if ids["func:b.go#Other"] {
			t.Fatalf("include=%v: walked through symbol:len to an unrelated caller: %+v", include, res.Hits)
		}
		if include {
			if !ids["symbol:len"] || len(res.External) != 0 {
				t.Fatalf("IncludeExternal should list placeholders as hits: %+v external=%v", res.Hits, res.External)
			}
		} else {
			if ids["symbol:len"] || strings.Join(res.External, ",") != "append,len" {
				t.Fatalf("placeholders should be named in External only: %+v external=%v", res.Hits, res.External)
			}
		}
	}
}

// Walking up to the seed's file must not walk back down to everything else in
// it, and a container whose file another hit already names is left out.
func TestNeighborhoodContainersDoNotListSiblings(t *testing.T) {
	store := memory.New()
	seed := graph.NodeID("func:a.go#Alpha")
	mustPut(t, store, graph.Node{ID: "file:a.go", Kind: parse.KindFile, Name: "a.go", Path: "a.go"})
	mustPut(t, store, graph.Node{ID: "file:b.go", Kind: parse.KindFile, Name: "b.go", Path: "b.go"})
	mustPut(t, store, graph.Node{ID: seed, Kind: parse.KindFunction, Name: "Alpha", Path: "a.go"})
	mustPut(t, store, graph.Node{ID: "func:a.go#Sibling", Kind: parse.KindFunction, Name: "Sibling", Path: "a.go"})
	mustPut(t, store, graph.Node{ID: "func:b.go#Caller", Kind: parse.KindFunction, Name: "Caller", Path: "b.go"})
	mustEdge(t, store, graph.Edge{From: "file:a.go", To: seed, Type: parse.EdgeContains})
	mustEdge(t, store, graph.Edge{From: "file:a.go", To: "func:a.go#Sibling", Type: parse.EdgeContains})
	mustEdge(t, store, graph.Edge{From: "file:b.go", To: "func:b.go#Caller", Type: parse.EdgeContains})
	mustEdge(t, store, graph.Edge{From: "func:b.go#Caller", To: seed, Type: parse.EdgeCalls})

	res, err := rank.Neighborhood(store, seed, rank.Options{Depth: 2, MaxNodes: 10})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range res.Hits {
		got = append(got, string(h.ID))
	}
	if strings.Join(got, ",") != "func:a.go#Alpha,func:b.go#Caller" {
		t.Fatalf("hits = %v, want the seed and its caller only", got)
	}

	// A file seed still lists what it contains.
	res, err = rank.Neighborhood(store, "file:a.go", rank.Options{Depth: 1, MaxNodes: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 3 {
		t.Fatalf("file seed hits = %+v, want the file and both functions", res.Hits)
	}
}
