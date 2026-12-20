package rank_test

import (
	"path/filepath"
	"testing"

	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// Each symbol in affected and dependencies carries the line of the use and
// its code, so an agent can cite the call without reading the file. For a
// triggers edge the line is where the message is built or sent.
func TestImpactSites(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "fixtures", "csharp", "messaging")
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	// A nil mapper opens paths as stored (relative to the working
	// directory): no panic, and no sites for paths that do not open.
	if seed, err := rank.ResolveSeed(store, "OrdersApi.CreateOrder"); err == nil {
		if res, err := rank.Dependencies(store, seed, 1, 0); err == nil {
			res.AddSites(nil)
		}
	}
	sites := func(res rank.ImpactResult) map[string]rank.SymbolRef {
		res.AddSites(rank.AbsolutePaths(root, nil))
		out := map[string]rank.SymbolRef{}
		for _, f := range res.Files {
			for _, s := range f.Symbols {
				out[s.Name] = s
			}
		}
		return out
	}

	seed, err := rank.ResolveSeed(store, "OrdersApi.CreateOrder")
	if err != nil {
		t.Fatal(err)
	}
	deps, err := rank.Dependencies(store, seed, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := sites(deps)
	for name, want := range map[string]struct {
		at   int
		code string
		in   string
	}{
		// Built on line 12, sent on 13: the line that names the message wins.
		"CreateOrderIdentifiedCommandHandler": {12, "var request = new IdentifiedCommand<CreateOrderCommand, bool>(command, requestId);", ""},
		"CreateOrderCommand":                  {11, "var command = new CreateOrderCommand(userId);", ""},
	} {
		s, ok := got[name]
		if !ok {
			t.Errorf("dependencies CreateOrder: no %s in %v", name, got)
			continue
		}
		if s.At != want.at || s.Code != want.code || s.In != want.in {
			t.Errorf("%s: at=%d code=%q in=%q, want %d %q %q", name, s.At, s.Code, s.In, want.at, want.code, want.in)
		}
	}
	// A triggers edge names the message it carries.
	if s := got["CreateOrderIdentifiedCommandHandler"]; s.Edge != "triggers" || s.Event != "IdentifiedCommand<CreateOrderCommand,bool>" {
		t.Errorf("triggers event: edge=%s event=%q", s.Edge, s.Event)
	}
	if s := got["CreateOrderCommand"]; s.Event != "" {
		t.Errorf("references edge has event %q", s.Event)
	}
	// Depth 2 names the caller the line is in.
	if s := got["CreateOrderCommandHandler.Handle"]; s.In != "CreateOrderIdentifiedCommandHandler" || s.At == 0 {
		t.Errorf("depth-2 handler: in=%q at=%d", s.In, s.At)
	}

	seed, err = rank.ResolveSeed(store, "CancelOrderCommandHandler.Handle")
	if err != nil {
		t.Fatal(err)
	}
	aff, err := rank.Affected(store, seed, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	got = sites(aff)
	if s := got["OrdersApi.CancelInline"]; s.At != 18 || s.Code != "public Task<bool> CancelInline(int n) => _mediator.Send(new CancelOrderCommand(n));" {
		t.Errorf("affected CancelOrderCommandHandler.Handle: CancelInline at=%d code=%q", s.At, s.Code)
	}
}
