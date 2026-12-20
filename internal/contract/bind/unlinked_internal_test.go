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
	members := []*httpMember{web, orders, billing, ledger, ties}
	for _, c := range []struct {
		name     string
		self     *httpMember
		tail     string
		absolute bool
		want     string
	}{
		{"generic helper", web, "/api/{}/{}", false, "dynamic_path"},
		{"one literal names the member that would serve it", web, "/api/invoices/{}", false, "dynamic_path:billing"},
		{"two members serve it", web, "/shared/list", false, "tie_members:billing;ledger"},
		{"one member, two tied routes", web, "/dup/items", false, "tie_routes:ties"},
		{"own member serves it", orders, "/orders/summary", false, "own_member"},
		{"only a mock serves it", billing, "/api/cart/items", false, "mock_only:web"},
		{"route ends with it after an uncommon prefix", web, "/orders/report", false, "base_prefix:orders"},
		{"nothing serves it", web, "/payments/refunds", false, "no_route"},
	} {
		t.Run(c.name, func(t *testing.T) {
			reason, detail := explainUndeclared(members, c.self, "GET", pathSegments(c.tail), c.absolute)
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
