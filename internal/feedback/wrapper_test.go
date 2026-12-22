package feedback

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// A graph indexed before the reasons were recorded asks for a re-index
// instead of reporting 0.
func TestWrapperCallsOldGraph(t *testing.T) {
	b := &builder{r: newRedactor(false), reg: parse.NewRegistry(), max: 25, rep: &Report{}}
	n := graph.Node{ID: "func:a.ts#load", Kind: parse.KindFunction, Path: "a.ts", Props: map[string]string{
		parse.PropHTTPCalls:   "wrapper|apiGet|0|GET||/users||3,wrapper|apiGet|0|GET||/items||4,wrapper|apiGet|0|GET|||0|5",
		parse.PropHTTPClients: "GET||/items|4",
	}}
	w := b.wrapperCalls("web", []graph.Node{n})
	if w.Sites != 3 || w.Resolved != 1 || w.PassedOn != 1 || w.Unresolved != 1 || w.Reasons[0].Name != reasonUnknown || !b.rep.HTTP.IndexedBefore {
		t.Fatalf("%+v", w)
	}
}
