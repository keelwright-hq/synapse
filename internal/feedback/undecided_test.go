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

// A call the index settled as an HttpClient call counts once, as direct: its
// wrapper record is the same call. Other records on the line keep their kind.
func TestSettledCall(t *testing.T) {
	const maybe = "maybe|GetAsync|member:Items._http|GET||/api/items||7"
	const same = "wrapper|GetAsync|0|GET||/api/items||7"
	const other = "wrapper|Load|0|GET||/api/other||7"
	for _, c := range []struct {
		rec, settled string
		want         bool
	}{
		{maybe, "7", true},
		{same, "7", true},
		{other, "7", false},
		{maybe, "", false},
		{same, "9", false},
	} {
		n := graph.Node{Path: "A.cs", Props: map[string]string{parse.PropHTTPCalls: maybe + "," + same + "," + other, parse.PropHTTPSettled: c.settled}}
		if got := settledCall(n, parse.DecodeRecords(c.rec)[0]); got != c.want {
			t.Errorf("settledCall(%s, settled %q) = %v, want %v", c.rec, c.settled, got, c.want)
		}
	}
}
