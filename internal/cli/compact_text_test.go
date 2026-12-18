package cli

import (
	"reflect"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/rank"
)

func TestSnippetRedundant(t *testing.T) {
	cases := []struct {
		snip string
		id   graph.NodeID
		want bool
	}{
		{"public class Order…", "type:src/Models/Order.cs#Order", true},
		{"export interface OrderSummary {…", "type:src/api/orders.ts#OrderSummary", true},
		{"public record OrderSummary(int Count, decimal Revenue);", "type:src/Models/OrderSummary.cs#OrderSummary", false},
		{"export async function submitOrder(customerId: string, lines: unknown[]) {…", "func:src/api/orders.ts#submitOrder", false},
	}
	for _, c := range cases {
		if got := snippetRedundant(c.snip, c.id); got != c.want {
			t.Errorf("snippetRedundant(%q, %q) = %v, want %v", c.snip, c.id, got, c.want)
		}
	}
}

func TestShowSnippet(t *testing.T) {
	cases := []struct {
		hit  rank.Hit
		all  bool
		want bool
	}{
		{rank.Hit{ID: "func:a.ts#f", Kind: "function", Depth: 1}, false, true},
		{rank.Hit{ID: "func:a.ts#f", Kind: "function", Depth: 2}, false, false},
		{rank.Hit{ID: "func:a.ts#f", Kind: "function", Depth: 2}, true, true},
		// The id holds the parameter types already.
		{rank.Hit{ID: "method:C.cs#C.M(string)", Kind: "method", Depth: 1}, false, false},
		// The id holds METHOD /path already.
		{rank.Hit{ID: "operation:C.cs#GET /x", Kind: "operation", Depth: 0}, false, false},
	}
	for _, c := range cases {
		if got := showSnippet(c.hit, c.all); got != c.want {
			t.Errorf("showSnippet(%s d=%d, all=%v) = %v, want %v", c.hit.ID, c.hit.Depth, c.all, got, c.want)
		}
	}
}

func TestShareOwner(t *testing.T) {
	got := shareOwner([]string{
		"SqlOrderRepository L8", "SqlOrderRepository.Find L12", "SqlOrderRepository.All L17",
		"Other.Save(Order) L22", "Other.Load L30", "Program",
	})
	want := []string{
		"SqlOrderRepository L8", ".Find L12", ".All L17",
		"Other.Save(Order) L22", ".Load L30", "Program",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("shareOwner = %q, want %q", got, want)
	}
}

func TestSharedRouteFile(t *testing.T) {
	same := []rank.ServiceSite{
		{Route: "GET /a", RouteFile: "C.cs"},
		{Env: "API_URL"},
		{Route: "POST /a", RouteFile: "C.cs"},
	}
	if got := sharedRouteFile(same, 10); got != "C.cs" {
		t.Errorf("shared file = %q, want C.cs", got)
	}
	mixed := append([]rank.ServiceSite{}, same...)
	mixed[2].RouteFile = "D.cs"
	if got := sharedRouteFile(mixed, 10); got != "" {
		t.Errorf("mixed files = %q, want empty", got)
	}
	// One route site: the file stays on its line.
	if got := sharedRouteFile(same[:2], 10); got != "" {
		t.Errorf("single site = %q, want empty", got)
	}
	// Only printed sites count.
	if got := sharedRouteFile(mixed, 2); got != "" {
		t.Errorf("limit 2 = %q, want empty (one printed route site)", got)
	}
}
