package feedback

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

func TestUndecidedCall(t *testing.T) {
	const passOn = "wrapper|Get|0|GET|||0|7"
	const helper = "wrapper|Send|0|*|ITEMS|||9||⟦Items⟧"
	const constant = "wrapper|Send|0|*|BASE|||9|BASE|§Routes.Items§/{}"
	for _, c := range []struct {
		path, rec, clients string
		want               bool
	}{
		{"A.cs", passOn, "", true},
		{"A.cs", passOn, "GET||/api/items|7", false},
		{"A.cs", helper, "GET||/api/items|7", true},
		{"A.cs", helper, "GET||/api/items|9", false},
		{"A.cs", constant, "", false},
		{"A.cs", "wrapper|Send|0|*||/api/items||9", "", false},
		{"a.ts", passOn, "", false},
	} {
		n := graph.Node{Path: c.path, Props: map[string]string{parse.PropHTTPClients: c.clients}}
		if got := undecidedCall(n, parse.DecodeRecords(c.rec)[0]); got != c.want {
			t.Errorf("undecidedCall(%s, %s, %q) = %v, want %v", c.path, c.rec, c.clients, got, c.want)
		}
	}
}
