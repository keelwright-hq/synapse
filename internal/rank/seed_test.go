package rank_test

import (
	"errors"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func TestResolveSeedPrefersDeclarations(t *testing.T) {
	node := func(id, kind, name, path string) graph.Node {
		return graph.Node{ID: graph.NodeID(id), Kind: kind, Name: name, Path: path}
	}
	edge := func(from, to string, et graph.EdgeType) graph.Edge {
		return graph.Edge{From: graph.NodeID(from), To: graph.NodeID(to), Type: et}
	}
	stub := graph.Node{ID: "type:external#IFoo", Kind: parse.KindType, Name: "IFoo", Props: map[string]string{parse.PropExternal: "1"}}
	stubUse := edge("type:src/User.cs#User", "type:external#IFoo", parse.EdgeReferences)
	fooModule := node("module:src/IFoo.cs", parse.KindModule, "IFoo", "src/IFoo.cs")
	fooModuleCode := edge("module:src/IFoo.cs", "type:src/IFoo.cs#Other", parse.EdgeContains)
	ranker := node("module:app/ranker.py", parse.KindModule, "ranker", "app/ranker.py")
	rankerCode := edge("module:app/ranker.py", "func:app/ranker.py#score", parse.EdgeContains)
	fixture := node("method:tests/test_recs.py#TestRecs.ranker", parse.KindMethod, "ranker", "tests/test_recs.py")

	for _, c := range []struct {
		name  string
		query string
		nodes []graph.Node
		edges []graph.Edge
		want  graph.NodeID // "" for a ranked list
	}{
		{"commented-out file loses to the used stub", "IFoo",
			[]graph.Node{fooModule, stub}, []graph.Edge{stubUse}, "type:external#IFoo"},
		{"a file with other code still loses to the used stub", "IFoo",
			[]graph.Node{fooModule, stub}, []graph.Edge{stubUse, fooModuleCode}, "type:external#IFoo"},
		{"a stub nothing uses loses to a file with code", "IFoo",
			[]graph.Node{fooModule, stub}, []graph.Edge{fooModuleCode}, "module:src/IFoo.cs"},
		{"a declared type wins over the stub", "IFoo",
			[]graph.Node{stub, node("type:src/Foos.cs#IFoo", parse.KindType, "IFoo", "src/Foos.cs")}, []graph.Edge{stubUse}, "type:src/Foos.cs#IFoo"},
		{"also when the type is a shared test helper", "IFoo",
			[]graph.Node{stub, node("type:tests/Foos.cs#IFoo", parse.KindType, "IFoo", "tests/Foos.cs")}, []graph.Edge{stubUse}, "type:tests/Foos.cs#IFoo"},
		{"and when it is a schema in a test spec", "IFoo",
			[]graph.Node{stub, node("schema:testdata/foo.proto#IFoo", parse.KindSchema, "IFoo", "testdata/foo.proto")}, []graph.Edge{stubUse}, "schema:testdata/foo.proto#IFoo"},
		{"a test method does not win over the stub", "IFoo",
			[]graph.Node{stub, node("method:tests/T.cs#T.IFoo()", parse.KindMethod, "IFoo", "tests/T.cs")}, []graph.Edge{stubUse}, "type:external#IFoo"},
		{"production module wins over a test fixture", "ranker",
			[]graph.Node{fixture, ranker}, []graph.Edge{rankerCode}, "module:app/ranker.py"},
		{"production function wins over its module", "ranker",
			[]graph.Node{fixture, ranker, node("func:app/x.py#ranker", parse.KindFunction, "ranker", "app/x.py")}, []graph.Edge{rankerCode}, "func:app/x.py#ranker"},
		{"an empty production module does not win over test code", "ranker",
			[]graph.Node{fixture, ranker}, nil, "method:tests/test_recs.py#TestRecs.ranker"},
		{"two production modules stay a choice", "ranker",
			[]graph.Node{fixture, ranker, node("module:lib/ranker.py", parse.KindModule, "ranker", "lib/ranker.py")},
			[]graph.Edge{rankerCode, edge("module:lib/ranker.py", "func:lib/ranker.py#f", parse.EdgeContains)}, ""},
		{"an empty module and a package stay a choice", "IFoo",
			[]graph.Node{fooModule, node("package:lib/a.go#IFoo", parse.KindPackage, "IFoo", "lib/a.go"), node("module:tests/IFoo.py", parse.KindModule, "IFoo", "tests/IFoo.py")}, nil, ""},
		{"an empty module is all there is", "IFoo", []graph.Node{fooModule}, nil, "module:src/IFoo.cs"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := memory.New()
			for _, n := range c.nodes {
				mustPut(t, s, n)
			}
			for _, e := range c.edges {
				for _, id := range []graph.NodeID{e.From, e.To} {
					if _, err := s.GetNode(id); err != nil {
						mustPut(t, s, graph.Node{ID: id, Kind: parse.KindType, Name: "end of an edge"})
					}
				}
				if err := s.PutEdge(e); err != nil {
					t.Fatal(err)
				}
			}
			got, err := rank.ResolveSeed(s, c.query)
			if c.want == "" {
				var amb *rank.AmbiguousError
				if !errors.As(err, &amb) || !amb.Candidates[len(amb.Candidates)-1].Test {
					t.Fatalf("want a ranked list ending in test code, got %s %v", got, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("got %s, %v; want %s", got, err, c.want)
			}
		})
	}
}

func TestResolveSeedByFilePath(t *testing.T) {
	s := memory.New()
	mustPut(t, s, graph.Node{ID: "file:app/ranker.py", Kind: parse.KindFile, Name: "ranker.py", Path: "app/ranker.py"})
	mustPut(t, s, graph.Node{ID: "module:app/ranker.py", Kind: parse.KindModule, Name: "ranker", Path: "app/ranker.py"})
	mustPut(t, s, graph.Node{ID: "file:api/openapi.yaml", Kind: parse.KindFile, Name: "openapi.yaml", Path: "api/openapi.yaml"})
	for q, want := range map[string]graph.NodeID{
		"app/ranker.py":    "module:app/ranker.py",
		"./app/ranker.py":  "module:app/ranker.py",
		`app\ranker.py`:    "module:app/ranker.py",
		"api/openapi.yaml": "file:api/openapi.yaml", // a spec has no module
		"ranker.py":        "file:app/ranker.py",    // by name, as before
		"other/ranker.py":  "",
		"/app/ranker.py":   "", // a route
	} {
		got, err := rank.ResolveSeed(s, q)
		if want == "" {
			if !errors.Is(err, graph.ErrNotFound) {
				t.Errorf("%s: want not found, got %s %v", q, got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%s = %s, %v; want %s", q, got, err, want)
		}
	}
	// The caller asked for the file, so an empty answer needs no note.
	if n := rank.SeedNote(s, "app/ranker.py", rank.ImpactResult{Seed: "module:app/ranker.py"}); n != "" {
		t.Errorf("note for a path seed = %q", n)
	}
}

// "app/recs/ranker.py:score" names that file's function, not another file's.
func TestResolveSeedByFileAndName(t *testing.T) {
	s := memory.New()
	for _, p := range []string{"app/recs/ranker.py", "app/other/ranker.py", "lib/recs/ranker.py", "app/one.py"} {
		mustPut(t, s, graph.Node{ID: graph.NodeID("func:" + p + "#score"), Kind: parse.KindFunction, Name: "score", Path: p})
	}
	mustPut(t, s, graph.Node{ID: "method:app/one.py#Box.score", Kind: parse.KindMethod, Name: "score", Path: "app/one.py"})
	mustPut(t, s, graph.Node{ID: "method:src/S.cs#S.Find(string)", Kind: parse.KindMethod, Name: "Find", Path: "src/S.cs"})
	for q, want := range map[string]graph.NodeID{
		"app/recs/ranker.py:score":               "func:app/recs/ranker.py#score",
		"app/recs/ranker.py#score":               "func:app/recs/ranker.py#score",
		"app/recs/ranker.py::score()":            "func:app/recs/ranker.py#score",
		"./app/recs/ranker.py:score":             "func:app/recs/ranker.py#score",
		"other/ranker.py:score":                  "func:app/other/ranker.py#score",
		"/home/me/repo/app/recs/ranker.py:score": "func:app/recs/ranker.py#score",
		"one.py:Box.score":                       "method:app/one.py#Box.score",
		"one.py::Box::score":                     "method:app/one.py#Box.score",
		"src/S.cs:S.Find":                        "method:src/S.cs#S.Find(string)",
		"method:src/S.cs#S.Find":                 "method:src/S.cs#S.Find(string)",
	} {
		if got, err := rank.ResolveSeed(s, q); err != nil || got != want {
			t.Errorf("%s = %s, %v; want %s", q, got, err, want)
		}
	}
	var amb *rank.AmbiguousError
	if _, err := rank.ResolveSeed(s, "recs/ranker.py:score"); !errors.As(err, &amb) || len(amb.Candidates) != 2 {
		t.Errorf("partial path of two files: %v, want 2 candidates", err)
	}
	for _, q := range []string{"app/recs/ranker.py:gone", "app/recs/ranker.py:12", "app/recs/ranker.py#gone"} {
		if got, err := rank.ResolveSeed(s, q); !errors.Is(err, graph.ErrNotFound) {
			t.Errorf("%s = %s, %v; want not found", q, got, err)
		}
	}
}
