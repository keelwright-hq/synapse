package feedback

import "testing"

func TestRedactor(t *testing.T) {
	r := newRedactor(false)
	if got := r.route("/api/v1/orders/{}/lines"); got != "/api/v1/{seg}/{param}/{seg}" {
		t.Fatalf("route: %s", got)
	}
	if a, b := r.env("orders_url"), r.env("ORDERS_URL"); a != "ENV#1" || b != a {
		t.Fatalf("env: %s %s", a, b)
	}
	if got := r.file("orders", "src/Api/Orders.cs"); got != "member#1/…/File#1.cs" {
		t.Fatalf("file: %s", got)
	}
	if got := r.file("orders", "src/Api/Orders.cs"); got != "member#1/…/File#1.cs" {
		t.Fatalf("file not stable: %s", got)
	}
	if got := r.symbol("OrderService.Place", "method"); got != "Type#1.Method#1" {
		t.Fatalf("symbol: %s", got)
	}
	n := newRedactor(true)
	if n.route("/api/orders/{}") != "/api/orders/{}" || n.member("orders") != "orders" || n.file("orders", "a.cs") != "orders/a.cs" {
		t.Fatal("--names must keep names")
	}
}

func TestOneSegmentOff(t *testing.T) {
	for _, c := range []struct {
		route, tail string
		want        bool
	}{
		{"/api/orders/{}", "/carts/{}", true},
		{"/api/orders/{}", "/orders/{}", false},             // same path: a tie, not a near miss
		{"/api/orders/{}/lines", "/orders/{}/items", false}, // differs after the first segment
		{"/api/users/{}/orders", "/scores/player/{}", false},
	} {
		if got := oneSegmentOff(segments(c.route), segments(c.tail), false); got != c.want {
			t.Fatalf("%s vs %s: %v", c.route, c.tail, got)
		}
	}
}

func TestHintsCappedPerKind(t *testing.T) {
	b := &builder{max: 2, rep: &Report{}}
	for i := 0; i < 3; i++ {
		b.hint(Card{Kind: "a"})
	}
	b.hint(Card{Kind: "b"})
	if len(b.rep.Hints) != 3 || b.hintCounts["a"] != 3 || b.hintCounts["b"] != 1 {
		t.Fatalf("hints %d, counts %v", len(b.rep.Hints), b.hintCounts)
	}
}
