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

// Go type usages become references edges: fields, embedded types, params,
// returns, composite literals and conversions. A pkg.T resolves only to the
// directory the file imports (third/model declares the same names and is
// not imported); a bare T only to the user's own directory. An import
// path names the longest repo directory it ends in (internal/model, not
// model/).
func TestIndexerGoTypeReferences(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "fixtures", "go-typerefs")
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	refs := func(from string) string {
		t.Helper()
		edges, err := store.OutEdges(graph.NodeID(from), parse.EdgeReferences)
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
	for from, want := range map[string]string{
		"type:app/app.go#Service":         "type:app/app.go#Cache type:model/order.go#Order",
		"type:app/app.go#Handler":         "type:model/order.go#Line",
		"func:app/app.go#New":             "type:app/app.go#Service",
		"func:app/app.go#Parse":           "type:model/order.go#Status",
		"method:app/app.go#Service.Total": "type:model/order.go#Line type:model/order.go#Order",
		"func:app/app.go#Generic":         "",
		"func:app/app.go#toStatus":        "type:app/app.go#status",
		"func:app/alias.go#useAlias":      "type:model/order.go#Status",
		// example.com/shop/internal/model names internal/model, never the
		// root model/ that is also a suffix of the import path.
		"func:nested/nested.go#Bill": "type:internal/model/model.go#Invoice",
		"func:nested/nested.go#Ship": "",
	} {
		if got := refs(from); got != want {
			t.Errorf("references from %s:\n got  %s\n want %s", from, got, want)
		}
	}
	for _, decoy := range []string{"type:third/model/order.go#Order", "type:third/model/order.go#Line"} {
		in, err := store.InEdges(graph.NodeID(decoy), parse.EdgeReferences)
		if err != nil {
			t.Fatal(err)
		}
		if len(in) != 0 {
			t.Errorf("%s has references from %v; app does not import third/model", decoy, in)
		}
	}
}
