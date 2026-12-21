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

// SYN-181: a Java call through a field, parameter or local reaches the
// method of its declared type and, by dispatch, the implementations.
func TestIndexerJavaTypedCalls(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "fixtures", "java-calls")
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	const (
		iface  = "method:src/shop/items/ItemRepository.java#ItemRepository."
		sql    = "method:src/shop/store/SqlItemRepository.java#SqlItemRepository."
		cached = "method:src/shop/store/CachedItemRepository.java#CachedItemRepository."
		fake   = "method:src/test/java/shop/FakeItemRepository.java#FakeItemRepository."
		ctl    = "method:src/shop/web/ItemController.java#"
	)
	// callees lists the methods a caller reaches; "~" marks dispatch, "="
	// a tie. Unresolved symbols are left out.
	callees := func(id string) string {
		t.Helper()
		if _, err := store.GetNode(graph.NodeID(id)); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		edges, err := store.OutEdges(graph.NodeID(id), parse.EdgeCalls)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range edges {
			to := string(e.To)
			if strings.HasPrefix(to, "symbol:") {
				continue
			}
			if e.Props[parse.PropMatch] == parse.MatchTiedOverload {
				to = "=" + to
			}
			if e.Props[parse.PropDispatch] != "" {
				to = "~" + to
				if !strings.HasPrefix(e.Props[parse.PropVia], "method:") {
					t.Errorf("%s -> %s: via = %q", id, e.To, e.Props[parse.PropVia])
				}
			}
			out = append(out, to)
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}
	set := func(xs ...string) string { sort.Strings(xs); return strings.Join(xs, " ") }

	all := set(iface+"all()", "~"+sql+"all()", "~"+cached+"all()")
	want := map[string]string{
		"ItemController.viaField()":                    all,
		"ItemController.viaThis()":                     all,
		"ItemController.viaParameter(ItemRepository)":  all,
		"ItemController.viaLocal(Object)":              all,
		"ItemController.viaLoop(List<ItemRepository>)": all,
		"ItemController.viaPattern(Object)":            all,
		"ItemController.viaInheritedField()":           all,
		"Inner.viaOuterField()":                        all,
		// A class: its own method, not the interface's.
		"ItemController.viaClass(CachedItemRepository)": cached + "all()",
		"ItemController.viaVarNew()":                    set(cached + "all()"),
		// Declared on a generic super-interface, implemented with Long.
		"ItemController.inheritedMethod()": set("method:src/shop/items/Reader.java#Reader.find(K)", "~"+sql+"find(Long)"),
		// Overloads by argument count, by argument type, and a tie.
		"ItemController.oneArgument(Item)":  set(iface+"save(Item)", "~"+sql+"save(Item)"),
		"ItemController.twoArguments(Item)": set(iface+"save(Item,boolean)", "~"+sql+"save(Item,boolean)"),
		"ItemController.byArgumentType()":   set(iface+"tag(String)", "~"+sql+"tag(String)"),
		"ItemController.tie()": set("="+iface+"touch(Item)", "="+iface+"touch(Long)",
			"~="+sql+"touch(Item)", "~="+sql+"touch(Long)"),
		// Another variable of the name, or no typed receiver.
		"ItemController.shadowed(List<Item>)":          "",
		"ItemController.array(ItemRepository[])":       "",
		"ItemController.typeParameter(ItemRepository)": "",
		"ItemController.privateInSupertype()":          "",
		"ItemController.library()":                     "",
		"ItemController.siblingBlocks(Object)":         "",
		"ItemController.notDeclared()":                 "",
		// chained() calls find on the repository, and all() on its result.
		"ItemController.chained()": set("method:src/shop/items/Reader.java#Reader.find(K)", "~"+sql+"find(Long)"),
	}
	for id, w := range want {
		if got := callees(ctl + id); got != w {
			t.Errorf("%s calls\n got %q\nwant %q", id, got, w)
		}
	}
	// The anonymous class's run() is recorded as ItemController.run(); its
	// own repo field hides the controller's.
	if got := callees(ctl + "ItemController.run()"); got != "" {
		t.Errorf("anonymous run() calls %q", got)
	}
	for id, w := range map[string]string{
		"ItemController.viaLambda(Supplier<Item>)": all,
		"ItemController.lambdaShadow()":            "",
	} {
		var got []string
		for _, c := range strings.Fields(callees(ctl + id)) {
			if !strings.HasSuffix(c, ".run()") {
				got = append(got, c)
			}
		}
		if g := strings.Join(got, " "); g != w {
			t.Errorf("%s calls\n got %q\nwant %q", id, g, w)
		}
	}
	// A test double counts for callers in tests only.
	if got, w := callees("method:src/test/java/shop/ItemRepositoryTest.java#ItemRepositoryTest.readsAll(ItemRepository)"),
		set(iface+"all()", "~"+sql+"all()", "~"+cached+"all()", "~"+fake+"all()"); got != w {
		t.Errorf("test caller\n got %q\nwant %q", got, w)
	}
}
