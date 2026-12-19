package rank_test

import (
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// Issue 5 of the v0.6.0 retest: `affected ITenantStore` resolved to the
// module ITenantStore.cs with 0 files and no hint why. When no declaration
// of that name was parsed in the file, the result says so.
func TestSeedNoteModuleWithoutDeclaration(t *testing.T) {
	store := memory.New()
	mod := graph.Node{ID: "module:src/ITenantStore.cs", Kind: parse.KindModule, Name: "ITenantStore", Path: "src/ITenantStore.cs"}
	if err := store.PutNode(mod); err != nil {
		t.Fatal(err)
	}
	seed, err := rank.ResolveSeed(store, "ITenantStore")
	if err != nil {
		t.Fatal(err)
	}
	res, err := rank.Affected(store, seed, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	note := rank.SeedNote(store, "ITenantStore", res)
	if !strings.Contains(note, "no type or function named ITenantStore was parsed") || !strings.Contains(note, "src/ITenantStore.cs") {
		t.Fatalf("note = %q", note)
	}
	// Asked by node ID, the caller meant the module: no note.
	if n := rank.SeedNote(store, string(mod.ID), res); n != "" {
		t.Fatalf("note for an ID query = %q", n)
	}

	// With the type parsed, an empty answer is just an empty answer.
	typ := graph.Node{ID: "type:src/ITenantStore.cs#ITenantStore", Kind: parse.KindType, Name: "ITenantStore", Path: "src/ITenantStore.cs"}
	if err := store.PutNode(typ); err != nil {
		t.Fatal(err)
	}
	if n := rank.SeedNote(store, "ITenantStore", rank.ImpactResult{Seed: mod.ID}); n != "" {
		t.Fatalf("note with a declaration = %q", n)
	}
}
