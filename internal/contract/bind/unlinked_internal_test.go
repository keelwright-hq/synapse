package bind

import (
	"strings"
	"testing"
)

func testMember(name string, routes ...string) *httpMember {
	hm := &httpMember{m: Member{Name: name}}
	for _, r := range testRoutes(routes...) {
		r.repo = name
		if strings.Contains(r.key, "mock") {
			r.test = true
			hm.mocks = append(hm.mocks, r)
			continue
		}
		hm.routes = append(hm.routes, r)
	}
	hm.common = commonPrefixes(hm.routes)
	return hm
}

func TestExplainUndeclared(t *testing.T) {
	web := testMember("web", "GET /api/cart/items cart#mock")
	orders := testMember("orders",
		"GET /api/orders/{} orders#GET/{}",
		"GET /api/orders/summary orders#GET/summary",
		"GET /internal/orders/report orders#report",
	)
	billing := testMember("billing", "GET /api/invoices/{} invoices#GET/{}", "GET /api/shared/list shared#a")
	ledger := testMember("ledger", "GET /api/shared/list shared#b", "GET /api/ledger/{} ledger#GET/{}")
	ties := testMember("ties", "GET /api/dup/items dup#1", "GET /v2/dup/items dup#2", "GET /api/one/x a#x", "GET /v2/one/y b#y")
	reportsA := testMember("reports-a", "GET /reports/{} ra#1", "GET /api/ra/list ra#2")
	reportsB := testMember("reports-b", "GET /reports/{} rb#1", "GET /api/rb/list rb#2")
	solo := testMember("solo", "GET /audit/{} audit#1", "GET /api/solo/list solo#2")
	members := []*httpMember{web, orders, billing, ledger, ties, reportsA, reportsB, solo}
	for _, c := range []struct {
		name       string
		self       *httpMember
		tail       string
		sameOrigin bool
		absolute   bool
		want       string
	}{
		{"generic helper", web, "/api/{}/{}", false, false, "dynamic_path"},
		{"one literal names the member that would serve it", web, "/api/invoices/{}", false, false, "dynamic_path:billing"},
		{"two members serve it", web, "/shared/list", false, false, "tie_members:billing;ledger"},
		{"one member, two tied routes", web, "/dup/items", false, false, "tie_routes:ties"},
		{"own member serves it", orders, "/orders/summary", false, false, "own_member"},
		{"only a mock serves it", billing, "/api/cart/items", false, false, "mock_only:web"},
		{"route ends with it after an uncommon prefix", web, "/orders/report", false, false, "base_prefix:orders"},
		{"nothing serves it", web, "/payments/refunds", false, false, "no_route"},
		// Root-relative: same-origin wants the exact path, and its own
		// member's longer route stops inference too.
		{"root-relative, own member serves a longer path", orders, "/orders/summary", true, false, "same_origin_suffix"},
		{"root-relative, nothing serves it", web, "/payments/refunds", true, false, "no_route"},
		// Absolute URL with one specific literal: only the exact path in one
		// other member could link it.
		{"absolute, a route only ends with it", web, "/orders/{}", false, true, "dynamic_path:orders"},
		{"absolute, two members serve the exact path", web, "/reports/{}", false, true, "tie_members:reports-a;reports-b"},
		{"absolute, own member and another serve it", reportsA, "/reports/{}", false, true, "own_and_other:reports-b"},
		{"absolute, own member serves it", solo, "/audit/{}", false, true, "own_member"},
		{"absolute, nothing specific", web, "/api/{}", false, true, "dynamic_path"},
		{"absolute, two literals, own member serves it by suffix", orders, "/orders/summary", false, true, "own_member"},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The case must be one the binder leaves unlinked.
			hits, _, _, ambiguous := matchUndeclared(members, c.self, "GET", pathSegments(c.tail), c.sameOrigin, c.absolute)
			if len(hits) > 0 || ambiguous {
				t.Fatalf("binder links it (%d hits, ambiguous %v)", len(hits), ambiguous)
			}
			reason, detail := explainUndeclared(members, c.self, "GET", pathSegments(c.tail), c.sameOrigin, c.absolute)
			got := reason
			if len(detail) > 0 {
				got += ":" + strings.Join(detail, ";")
			}
			if got != c.want {
				t.Fatalf("got %s, want %s", got, c.want)
			}
		})
	}
}

func TestDecodeUnlinked(t *testing.T) {
	got := DecodeUnlinked("GET|/a%7Cb|12|tie_members|z;a,POST|/c|3|no_route|")
	if len(got) != 2 || got[0].Tail != "/a|b" || got[0].Line != 12 || strings.Join(got[0].Detail, ",") != "a,z" || got[1].Reason != "no_route" || got[1].Detail != nil {
		t.Fatalf("%+v", got)
	}
}
