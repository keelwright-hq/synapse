package index_test

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// Batch 4: C#, Java and Kotlin string constants get the name and value
// lookup Go, Python and JS/TS have. Locals, parameters and block-scoped
// declarations must not become constants or uses (the PR 50 review
// findings, for these languages).
func TestIndexerMemberConstants(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "fixtures", "constants-members")
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}

	consts := map[string]string{}
	_ = store.ForEachNode(func(n graph.Node) bool {
		if n.Kind == parse.KindConstant {
			consts[string(n.ID)] = n.Props[parse.PropConstValue]
		}
		return true
	})
	want := map[string]string{
		"const:csapp/Topics.cs#Topics.OrderCreated":               "orders.created",
		"const:csapp/Topics.cs#Topics.OrderPaid":                  "orders.paid",
		"const:csapp/Topics.cs#Topics.Verbatim":                   `C:\shop`,
		"const:csapp/Topics.cs#Routes.Orders":                     "/api/orders",
		"const:csapp/Publisher.cs#Publisher.Own":                  "publisher.own",
		"const:javaapp/src/shop/Topics.java#Topics.ORDER_CREATED": "orders.created.java",
		"const:javaapp/src/shop/Topics.java#Topics.PAYMENT":       "payments.done",
		"const:javaapp/src/shop/Keys.java#Keys.CACHE_KEY":         "cache.orders",
		"const:ktapp/events/Events.kt#TOP_TOPIC":                  "kotlin.top",
		"const:ktapp/events/Events.kt#Topics.SHIPPED":             "orders.shipped",
		"const:ktapp/events/Events.kt#Topics.LABEL":               "label.v1",
		"const:ktapp/events/Events.kt#Order.KIND":                 "order.kind",
	}
	for id, v := range want {
		if consts[id] != v {
			t.Errorf("constant %s = %q, want %q", id, consts[id], v)
		}
	}
	if len(consts) != len(want) {
		var extra []string
		for id := range consts {
			if _, ok := want[id]; !ok {
				extra = append(extra, id)
			}
		}
		sort.Strings(extra)
		t.Errorf("unexpected constants (locals, mutable or instance fields, templates): %v", extra)
	}

	refsTo := func(id string) string {
		t.Helper()
		edges, err := store.InEdges(graph.NodeID(id), parse.EdgeReferences)
		if err != nil {
			t.Fatal(err)
		}
		var from []string
		for _, e := range edges {
			from = append(from, string(e.From))
		}
		sort.Strings(from)
		return strings.Join(from, " ")
	}
	for id, wantFrom := range map[string]string{
		// Qualified uses, and an attribute argument.
		"const:csapp/Topics.cs#Topics.OrderCreated": "method:csapp/Publisher.cs#Publisher.Publish(IBus)",
		"const:csapp/Topics.cs#Topics.OrderPaid":    "method:csapp/Publisher.cs#Publisher.Paid(IBus)",
		"const:csapp/Topics.cs#Routes.Orders":       "method:csapp/Publisher.cs#Publisher.Publish(IBus)",
		// Bare use in its own type; the shadowing parameter, local, lambda
		// parameter and foreach variable are not uses.
		"const:csapp/Publisher.cs#Publisher.Own": "method:csapp/Publisher.cs#Publisher.Publish(IBus)",
		// Java: qualified, static import, interface constant.
		"const:javaapp/src/shop/Topics.java#Topics.ORDER_CREATED": "method:javaapp/src/shop/Worker.java#Worker.handle()",
		"const:javaapp/src/shop/Topics.java#Topics.PAYMENT":       "method:javaapp/src/shop/Worker.java#Worker.handle()",
		"const:javaapp/src/shop/Keys.java#Keys.CACHE_KEY":         "method:javaapp/src/shop/Worker.java#Worker.keys()",
		// Kotlin: object member, companion through the outer class,
		// top-level in the same package and through an import.
		"const:ktapp/events/Events.kt#Topics.SHIPPED": "method:ktapp/events/Shipper.kt#Shipper.ship()",
		"const:ktapp/events/Events.kt#Order.KIND":     "method:ktapp/events/Shipper.kt#Shipper.ship()",
		"const:ktapp/events/Events.kt#TOP_TOPIC":      "func:ktapp/other/Use.kt#useTop() method:ktapp/events/Shipper.kt#Shipper.ship()",
	} {
		if got := refsTo(id); got != wantFrom {
			t.Errorf("references to %s:\n got  %s\n want %s", id, got, wantFrom)
		}
	}

	// A C# property named like a constant is not that constant.
	out, err := store.OutEdges("method:csapp/Topics.cs#Order.Describe()", parse.EdgeReferences)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range out {
		if parse.KindConstant == nodeKind(t, store, e.To) {
			t.Errorf("Order.Describe references constant %s through its own property", e.To)
		}
	}

	// Lookup by value, quoted or not, and by name.
	for q, wantID := range map[string]string{
		"orders.shipped":      "const:ktapp/events/Events.kt#Topics.SHIPPED",
		`"payments.done"`:     "const:javaapp/src/shop/Topics.java#Topics.PAYMENT",
		"/api/orders":         "const:csapp/Topics.cs#Routes.Orders",
		"CACHE_KEY":           "const:javaapp/src/shop/Keys.java#Keys.CACHE_KEY",
		"orders.created":      "const:csapp/Topics.cs#Topics.OrderCreated",
		"publisher.own":       "const:csapp/Publisher.cs#Publisher.Own",
		"order.kind":          "const:ktapp/events/Events.kt#Order.KIND",
		"cache.orders":        "const:javaapp/src/shop/Keys.java#Keys.CACHE_KEY",
		"kotlin.top":          "const:ktapp/events/Events.kt#TOP_TOPIC",
		"orders.paid":         "const:csapp/Topics.cs#Topics.OrderPaid",
		`C:\shop`:             "const:csapp/Topics.cs#Topics.Verbatim",
		"label.v1":            "const:ktapp/events/Events.kt#Topics.LABEL",
		"orders.created.java": "const:javaapp/src/shop/Topics.java#Topics.ORDER_CREATED",
	} {
		id, err := rank.ResolveSeed(store, q)
		if err != nil || string(id) != wantID {
			t.Errorf("ResolveSeed(%s) = %s, %v; want %s", q, id, err, wantID)
		}
	}
	// `affected` on a constant reaches the files that use it.
	seed, err := rank.ResolveSeed(store, "kotlin.top")
	if err != nil {
		t.Fatal(err)
	}
	aff, err := rank.Affected(store, seed, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range aff.Files {
		files = append(files, f.Path)
	}
	sort.Strings(files)
	if got := strings.Join(files, ","); got != "ktapp/events/Shipper.kt,ktapp/other/Use.kt" {
		t.Errorf("affected kotlin.top = %s", got)
	}
}

func nodeKind(t *testing.T, s graph.Store, id graph.NodeID) string {
	t.Helper()
	n, err := s.GetNode(id)
	if err != nil {
		return ""
	}
	return n.Kind
}

// Go: pkg.Name resolves when the package is not named after its folder
// (go-client/ declares package client; store/v2/ declares package store).
func TestIndexerGoPackageNameDiffersFromDir(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "fixtures", "go-pkgname")
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	out := func(typ graph.EdgeType) string {
		t.Helper()
		edges, err := store.OutEdges("func:app/main.go#run", typ)
		if err != nil {
			t.Fatal(err)
		}
		var to []string
		for _, e := range edges {
			to = append(to, string(e.To))
		}
		sort.Strings(to)
		return strings.Join(to, " ")
	}
	if got, want := out(parse.EdgeCalls), "func:go-client/client.go#Do func:store/v2/store.go#Save"; got != want {
		t.Errorf("calls from run:\n got  %s\n want %s", got, want)
	}
	if got, want := out(parse.EdgeReferences), "const:go-client/client.go#Endpoint"; got != want {
		t.Errorf("references from run:\n got  %s\n want %s", got, want)
	}
}
