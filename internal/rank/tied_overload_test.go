package rank_test

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// A C# call linked to tied overloads shows in affected and path as
// calls_tied_overload, so the reader knows the overload is not resolved.
func TestTiedOverloadEdgeLabel(t *testing.T) {
	s := memory.New()
	for _, n := range []graph.Node{
		{ID: "method:App.cs#Repo.Save()", Kind: parse.KindMethod, Name: "Save", Path: "App.cs"},
		{ID: "method:Http.cs#Http.Send(string,string)", Kind: parse.KindMethod, Name: "Send", Path: "Http.cs"},
		{ID: "method:Http.cs#Http.Send(string,int)", Kind: parse.KindMethod, Name: "Send", Path: "Http.cs"},
	} {
		if err := s.PutNode(n); err != nil {
			t.Fatal(err)
		}
	}
	for _, to := range []graph.NodeID{"method:Http.cs#Http.Send(string,string)", "method:Http.cs#Http.Send(string,int)"} {
		if err := s.PutEdge(graph.Edge{From: "method:App.cs#Repo.Save()", To: to, Type: parse.EdgeCalls,
			Props: map[string]string{parse.PropMatch: parse.MatchTiedOverload}}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := rank.Affected(s, "method:Http.cs#Http.Send(string,int)", 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 1 || len(res.Files[0].Symbols) != 1 || res.Files[0].Symbols[0].Edge != rank.EdgeCallsTied {
		t.Fatalf("affected: %+v", res.Files)
	}
	p, err := rank.ShortestPath(s, "method:App.cs#Repo.Save()", "method:Http.cs#Http.Send(string,string)", 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps) != 2 || p.Steps[1].Edge != rank.EdgeCallsTied {
		t.Fatalf("path: %+v", p.Steps)
	}
}
