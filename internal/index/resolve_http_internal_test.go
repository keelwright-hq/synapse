package index

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

func TestNextRoutePath(t *testing.T) {
	for _, c := range []struct {
		file, want string
		ok         bool
	}{
		{"src/app/api/users/[id]/route.ts", "/api/users/{}", true},
		{"app/(marketing)/api/apply/route.js", "/api/apply", true},
		{"app/@modal/api/x/route.ts", "/api/x", true},
		{"pages/api/whitepaper.ts", "/api/whitepaper", true},
		{"pages/api/users/index.ts", "/api/users", true},
		{"src/app/api/users/page.tsx", "", false},
		{"src/lib/route.ts", "", false},
	} {
		got, ok := nextRoutePath(c.file)
		if got != c.want || ok != c.ok {
			t.Errorf("nextRoutePath(%q) = %q, %v; want %q, %v", c.file, got, ok, c.want, c.ok)
		}
	}
}

func TestComposeRoutesPrefersRealRouteOverMock(t *testing.T) {
	mod := graph.Node{Path: "src/server.ts", Props: map[string]string{
		parse.PropHTTPRoutes: parse.EncodeRecord("GET", "/api/orders", "http", "", "3", parse.RouteTagMSW) + "," +
			parse.EncodeRecord("GET", "/api/orders", "app", "listOrders", "9"),
	}}
	routes := composeRoutes(map[string]graph.Node{"src/server.ts": mod}, map[string]bool{"src/server.ts": true})
	if len(routes) != 1 || routes[0].testReason != "" || routes[0].handler != "listOrders" {
		t.Fatalf("routes = %+v, want the real listOrders route", routes)
	}
}
