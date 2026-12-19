package index_test

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// SYN-145: Java and Kotlin record type references (fields, parameters,
// returns, `new` and Kotlin constructor calls, generic arguments, static
// receivers) and supertypes, resolved only through the file, its imports,
// its package, or (Kotlin without a package) its directory.
func TestIndexerJVMTypeRefs(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "fixtures", "jvm-types")
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	in := func(id string, typ graph.EdgeType) string {
		t.Helper()
		edges, err := store.InEdges(graph.NodeID(id), typ)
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
	const (
		svc = "javaapp/src/shop/orders/OrderService.java"
		inv = "ktapp/shop/billing/Invoice.kt"
	)
	refs := map[string]string{
		// A field, a constructor parameter (Java), a primary constructor
		// parameter (Kotlin, on the class) and a Kotlin function parameter;
		// Kotlin reaches the Java interface through its import.
		"type:javaapp/src/shop/store/Store.java#Store": "func:ktapp/shop/billing/Billing.kt#bill(Order,Store) method:" + svc + "#OrderService.OrderService(Store) type:" + inv + "#Invoice type:" + svc + "#OrderService",
		// Wildcard import (Java), generic argument, parameter; single-type
		// import (Kotlin). other.Order is not imported anywhere.
		"type:javaapp/src/shop/model/Order.java#Order": "func:ktapp/shop/billing/Billing.kt#bill(Order,Store) method:" + svc + "#OrderService.place(Order) type:" + inv + "#Invoice type:" + svc + "#OrderService",
		"type:javaapp/src/other/Order.java#Order":      "",
		// Return type and `new`, same package without an import.
		"type:javaapp/src/shop/orders/Receipt.java#Receipt": "method:" + svc + "#OrderService.place(Order)",
		// Fully qualified field type.
		"type:javaapp/src/shop/util/Clock.java#Clock": "method:javaapp/src/shop/util/Clock.java#Clock.system() type:" + svc + "#OrderService",
		// Static receivers: `Status.PAID` and `Status.valueOf(...)`.
		"type:javaapp/src/shop/model/Status.java#Status": "method:" + svc + "#OrderService.place(Order) method:" + svc + "#OrderService.warm()",
		// java.util.List is not other.List; a type parameter is not the
		// same-package class of that name.
		"type:javaapp/src/other/List.java#List":             "",
		"type:javaapp/src/shop/orders/Payload.java#Payload": "",
		// A nested type by its qualified name only, and only where Parts is in
		// scope: the bare Header in tagBare, com.acme.Parts.Header in
		// tagForeign and Parts.Header in Tagger (no import) are other types.
		"type:javaapp/src/shop/orders/Parts.java#Header": "method:" + svc + "#OrderService.tagFull(shop.orders.Parts.Header) method:" + svc + "#OrderService.tagQualified(Parts.Header) method:javaapp/src/shop/util/ImportingTagger.java#ImportingTagger.tag(Parts.Header)",
		// An import of a library type shadows the same-package class.
		"type:javaapp/src/shop/orders/Clock.java#Clock": "",
		// Kotlin: return type and constructor call; generic argument in the
		// same file; same folder, both without a package (Packaged.kt
		// declares one, so it does not see Helper).
		"type:" + inv + "#Invoice":            "func:ktapp/shop/billing/Billing.kt#bill(Order,Store)",
		"type:" + inv + "#Line":               "method:" + inv + "#Invoice.total(List<Line>)",
		"type:ktapp/scripts/Helper.kt#Helper": "func:ktapp/scripts/Tool.kt#main()",
	}
	for id, want := range refs {
		w := strings.Fields(want)
		sort.Strings(w)
		want = strings.Join(w, " ")
		if got := in(id, parse.EdgeReferences); got != want {
			t.Errorf("references into %s:\n got  %s\n want %s", id, got, want)
		}
	}
	inherits := map[string]string{
		"type:javaapp/src/shop/store/Store.java#Store": "type:javaapp/src/shop/store/MemoryStore.java#MemoryStore",
		"type:ktapp/shop/billing/Base.kt#Base":         "type:" + inv + "#Invoice",
	}
	for id, want := range inherits {
		if got := in(id, parse.EdgeInherits); got != want {
			t.Errorf("inherits into %s:\n got  %s\n want %s", id, got, want)
		}
	}
}

// SYN-167: a Kotlin `fun interface` is a type: an implementing class
// inherits it, and parameter, return and SAM-constructor uses reference it.
func TestIndexerKotlinFunInterface(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "fixtures", "kotlin", "sample")
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	const pricer = graph.NodeID("type:FunInterface.kt#Pricer")
	if n, err := store.GetNode(pricer); err != nil || n.Name != "Pricer" {
		t.Fatalf("fun interface Pricer not indexed: %v", err)
	}
	from := func(typ graph.EdgeType) string {
		t.Helper()
		edges, err := store.InEdges(pricer, typ)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range edges {
			ids = append(ids, string(e.From))
		}
		sort.Strings(ids)
		return strings.Join(ids, " ")
	}
	if got, want := from(parse.EdgeInherits), "type:FunInterface.kt#FlatPricer"; got != want {
		t.Errorf("inherits into Pricer:\n got  %s\n want %s", got, want)
	}
	if got, want := from(parse.EdgeReferences), "func:FunInterface.kt#charge(Pricer,Long) func:FunInterface.kt#halfPrice()"; got != want {
		t.Errorf("references into Pricer:\n got  %s\n want %s", got, want)
	}
}
