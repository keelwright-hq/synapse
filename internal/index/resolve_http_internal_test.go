package index

import (
	"strings"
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

func TestComposeRoutesRubyApps(t *testing.T) {
	rec := parse.EncodeRecord
	mods := map[string]graph.Node{
		// Declared in one file, given routes in another (Padrino controllers
		// named relative to the module: App inside module Widgets).
		"app/app.rb": {Path: "app/app.rb", Props: map[string]string{
			parse.PropHTTPRouters: rec("::Widgets::App", "", "", "app"),
			parse.PropHTTPRoutes:  rec("GET", "/health", "::Widgets::App", "", "3"),
		}},
		"app/controllers/widgets.rb": {Path: "app/controllers/widgets.rb", Props: map[string]string{
			parse.PropHTTPRoutes: rec("GET", "/v1/widgets/suggest", "::App", "", "2"),
		}},
		"config/apps.rb": {Path: "config/apps.rb", Props: map[string]string{
			parse.PropHTTPMounts: rec("/api", "", "::Widgets::App", ""),
		}},
		// Grape: a mounted API is served under the mounting API's prefix.
		"api/root.rb": {Path: "api/root.rb", Props: map[string]string{
			parse.PropHTTPRouters: rec("::Api::Root", "/api/v2", "", "app") + "," + rec("::Api::V3::Things", "", "", "app"),
			parse.PropHTTPMounts:  rec("/things", "::Api::Root", "::V3::Things", ""),
			parse.PropHTTPRoutes:  rec("POST", "/x", "::Api::V3::Things", "", "9"),
		}},
		// Unmounted classic Sinatra keeps its own paths.
		"classic.rb": {Path: "classic.rb", Props: map[string]string{
			parse.PropHTTPRoutes: rec("GET", "/hi/:name", "::Sinatra::Application", "", "2"),
		}},
	}
	files := map[string]bool{}
	for p := range mods {
		files[p] = true
	}
	var got []string
	for _, r := range composeRoutes(mods, files) {
		if r.unmounted {
			t.Errorf("%s %s is unmounted", r.method, r.path)
		}
		got = append(got, r.method+" "+r.path+" "+r.module)
	}
	want := []string{
		"POST /api/v2/things/x api/root.rb",
		"GET /api/health app/app.rb",
		"GET /api/v1/widgets/suggest app/controllers/widgets.rb",
		"GET /hi/{} classic.rb",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("routes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestResolveRubyConst(t *testing.T) {
	apps := []string{"::Api::App", "::Admin::App", "::Widgets::Root"}
	for name, want := range map[string]string{
		"::Api::App":    "::Api::App",
		"::Root":        "::Widgets::Root",
		"::App":         "::App", // ambiguous: left as written
		"::Unknown::Rb": "::Unknown::Rb",
	} {
		if got := resolveRubyConst(name, apps); got != want {
			t.Errorf("resolveRubyConst(%q) = %q, want %q", name, got, want)
		}
	}
}
