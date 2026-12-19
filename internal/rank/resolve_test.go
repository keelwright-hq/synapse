package rank_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func routeStore(t *testing.T) *memory.Store {
	t.Helper()
	s := memory.New()
	op := func(id, path, method, route string, test bool) {
		props := map[string]string{"method": method, "path": route, "source": "code"}
		if test {
			props["test"] = "1"
		}
		mustPut(t, s, graph.Node{ID: graph.NodeID(id), Kind: parse.KindOperation, Name: method + " " + route, Path: path, Props: props})
	}
	op("operation:Orders.cs#GET /api/orders", "Orders.cs", "GET", "/api/orders", false)
	op("operation:Orders.cs#POST /api/orders", "Orders.cs", "POST", "/api/orders", false)
	op("operation:Orders.cs#GET /api/orders/{}", "Orders.cs", "GET", "/api/orders/{}", false)
	op("operation:mocks/handlers.ts#POST /api/orders", "mocks/handlers.ts", "POST", "/api/orders", true)
	op("operation:mocks/handlers.ts#GET /api/health", "mocks/handlers.ts", "GET", "/api/health", true)
	return s
}

// v0.5.2 feedback item 4: a route path alone said "symbol not found".
func TestResolveSeedByRoute(t *testing.T) {
	s := routeStore(t)
	for q, want := range map[string]graph.NodeID{
		// The exact name matches the controller and the MSW mock; the
		// production route wins.
		"POST /api/orders":                        "operation:Orders.cs#POST /api/orders",
		"post /api/orders/":                       "operation:Orders.cs#POST /api/orders",
		"/api/orders/{id}":                        "operation:Orders.cs#GET /api/orders/{}",
		"GET /api/orders/:orderId":                "operation:Orders.cs#GET /api/orders/{}",
		"https://orders.internal/api/orders/42x?": "",
		"https://orders.internal/api/orders/{id}": "operation:Orders.cs#GET /api/orders/{}",
		// Only a mock serves it: still found, it is all there is.
		"/api/health": "operation:mocks/handlers.ts#GET /api/health",
	} {
		got, err := rank.ResolveSeed(s, q)
		if want == "" {
			if !errors.Is(err, graph.ErrNotFound) {
				t.Errorf("%s: want not found, got %s %v", q, got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%s = %s, %v; want %s", q, got, err, want)
		}
	}
}

// v0.5.2 feedback item 5: an ambiguous name is a ranked list to pick from.
func TestResolveSeedAmbiguousIsRanked(t *testing.T) {
	s := routeStore(t)
	_, err := rank.ResolveSeed(s, "/api/orders")
	var amb *rank.AmbiguousError
	if !errors.As(err, &amb) {
		t.Fatalf("want AmbiguousError, got %v", err)
	}
	var got []string
	for _, c := range amb.Candidates {
		got = append(got, c.Ref())
	}
	want := "operation:Orders.cs#GET /api/orders,operation:Orders.cs#POST /api/orders,operation:mocks/handlers.ts#POST /api/orders"
	if strings.Join(got, ",") != want {
		t.Fatalf("candidates = %v\nwant %s", got, want)
	}
	if !amb.Candidates[2].Test || amb.Total != 3 {
		t.Fatalf("mock not flagged or total wrong: %+v", amb)
	}
	msg := err.Error()
	if !strings.Contains(msg, "ambiguous symbol") || !strings.Contains(msg, "3. operation:mocks/handlers.ts#POST /api/orders  (operation mocks/handlers.ts [test/mock])") {
		t.Fatalf("message:\n%s", msg)
	}

	// Definitions rank above containers; a list never exceeds the cap.
	for i := 0; i < 12; i++ {
		mustPut(t, s, graph.Node{ID: graph.NodeID("type:t" + string(rune('a'+i)) + ".go#Dup"), Kind: parse.KindType, Name: "Dup", Path: "t" + string(rune('a'+i)) + ".go"})
	}
	_, err = rank.ResolveSeed(s, "Dup")
	if !errors.As(err, &amb) || amb.Total != 12 || len(amb.Candidates) != 10 || !strings.Contains(err.Error(), "+2 more") {
		t.Fatalf("cap: %v", err)
	}
}

// A test helper and a production function with one name: production wins.
func TestResolveSeedPrefersProductionOverTests(t *testing.T) {
	s := memory.New()
	mustPut(t, s, graph.Node{ID: "func:src/orders.ts#build", Kind: parse.KindFunction, Name: "build", Path: "src/orders.ts"})
	mustPut(t, s, graph.Node{ID: "func:src/orders.test.ts#build", Kind: parse.KindFunction, Name: "build", Path: "src/orders.test.ts"})
	if got, err := rank.ResolveSeed(s, "build"); err != nil || got != "func:src/orders.ts#build" {
		t.Fatalf("build = %s, %v", got, err)
	}
}

// A repo:// ref already names the path and kind, so the candidate line adds
// only the line number.
func TestAmbiguousErrorURIRefsAddOnlyTheLine(t *testing.T) {
	e := &rank.AmbiguousError{Query: "PlaceOrder", Total: 2, Candidates: []rank.Candidate{
		{ID: "method:src/I.cs#I.PlaceOrder()", URI: "repo://api/src/I.cs#method:I.PlaceOrder()", Kind: "method", Path: "src/I.cs", Line: 10},
		{ID: "method:src/S.cs#S.PlaceOrder()", URI: "repo://api/src/S.cs#method:S.PlaceOrder()", Kind: "method", Path: "src/S.cs", Line: 26, Test: true},
	}}
	msg := e.Error()
	for _, want := range []string{
		"\n  1. repo://api/src/I.cs#method:I.PlaceOrder() L10\n",
		"\n  2. repo://api/src/S.cs#method:S.PlaceOrder() L26 [test/mock]",
	} {
		if !strings.Contains(msg+"\n", want) {
			t.Errorf("missing %q in:\n%s", want, msg)
		}
	}
}

// Retest follow-up: `affected ITenantStore.Find` said "symbol not found".
// A Type.Member seed matches the declaration part of node IDs, in every
// language's spelling.
func TestResolveSeedTypeMember(t *testing.T) {
	s := memory.New()
	put := func(id string, kind string, name, path string) {
		mustPut(t, s, graph.Node{ID: graph.NodeID(id), Kind: kind, Name: name, Path: path})
	}
	put("method:src/ITenantStore.cs#ITenantStore.Find(string)", parse.KindMethod, "Find", "src/ITenantStore.cs")
	put("method:src/SqlTenantStore.cs#SqlTenantStore.Find(string)", parse.KindMethod, "Find", "src/SqlTenantStore.cs")
	put("method:index/resolve.go#Indexer.resolve", parse.KindMethod, "resolve", "index/resolve.go")
	put("method:store.cpp#Store.save", parse.KindMethod, "save", "store.cpp")
	put("method:App.java#App.Inner.run", parse.KindMethod, "run", "App.java")
	put("method:a.java#Overloaded.go(int)", parse.KindMethod, "go", "a.java")
	put("method:a.java#Overloaded.go(String)", parse.KindMethod, "go", "a.java")
	for q, want := range map[string]graph.NodeID{
		"ITenantStore.Find":    "method:src/ITenantStore.cs#ITenantStore.Find(string)",
		"ITenantStore.Find()":  "method:src/ITenantStore.cs#ITenantStore.Find(string)",
		"Indexer.resolve":      "method:index/resolve.go#Indexer.resolve",
		"(*Indexer).resolve":   "method:index/resolve.go#Indexer.resolve",
		"Store::save":          "method:store.cpp#Store.save",
		"Inner.run":            "method:App.java#App.Inner.run",
		"App.Inner.run":        "method:App.java#App.Inner.run",
		"Missing.Find":         "",
		"ITenantStore.Missing": "",
	} {
		got, err := rank.ResolveSeed(s, q)
		if want == "" {
			if !errors.Is(err, graph.ErrNotFound) {
				t.Errorf("%s: want not found, got %s %v", q, got, err)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("%s = %s, %v; want %s", q, got, err, want)
		}
	}
	// Overloads stay a ranked choice.
	var amb *rank.AmbiguousError
	if _, err := rank.ResolveSeed(s, "Overloaded.go"); !errors.As(err, &amb) {
		t.Fatalf("Overloaded.go: want ambiguous, got %v", err)
	}
}
