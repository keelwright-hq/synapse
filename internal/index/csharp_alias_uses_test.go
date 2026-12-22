package index_test

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/rank"
)

// edgesInto lists who `affected seed` names, with the edge label.
func edgesInto(t *testing.T, store graph.Store, seed graph.NodeID) map[graph.NodeID]string {
	t.Helper()
	// The type's own edges only: `affected` on a type also covers its methods.
	res, err := rank.Affected(store, seed, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[graph.NodeID]string{}
	for _, f := range res.Files {
		for _, s := range f.Symbols {
			out[s.ID] = s.Edge
		}
	}
	return out
}

func wantOnly(t *testing.T, what string, got map[graph.NodeID]string, want ...graph.NodeID) {
	t.Helper()
	for _, id := range want {
		if got[id] == "" {
			t.Errorf("%s misses %s: %v", what, id, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%s = %v, want only %v", what, got, want)
	}
}

// `using PremiumPlan = Shop.Premium.Plan;` says nothing about other uses of
// the name Plan in that file: bare, qualified, or through a second alias.
func TestCSharpUsingAliasLeavesOtherTypesOfTheName(t *testing.T) {
	store := indexSources(t, map[string]string{
		"Plans.cs": `namespace Shop.Static { public class Plan { public bool HasSeats() => true; public int Same() => 1; } }
`,
		"Premium.cs": `namespace Shop.Premium { public class Plan { public decimal Price() => 1; public int Same() => 2; } }
`,
		"Upgrade.cs": `using PremiumPlan = Shop.Premium.Plan;
namespace Shop;
public class Upgrade
{
    public bool Qualified(Shop.Static.Plan target) => target.HasSeats();
    public decimal ViaAlias(PremiumPlan p) => p.Price();
}
`,
		"Bare.cs": `using Shop.Static;
using PremiumPlan = Shop.Premium.Plan;
namespace Shop.Mail;
public class Bare
{
    public bool Run(Plan plan) => plan.HasSeats();
    public decimal ViaAlias(PremiumPlan p) => p.Price();
}
`,
		"TwoAliases.cs": `using Plan = Shop.Static.Plan;
using PremiumPlan = Shop.Premium.Plan;
namespace Shop.Jobs;
public class TwoAliases
{
    public bool Run(Plan plan) => plan.HasSeats();
    public decimal ViaAlias(PremiumPlan p) => p.Price();
}
`,
		"Renamed.cs": `using StaticPlan = Shop.Static.Plan;
using PremiumPlan = Shop.Premium.Plan;
namespace Shop.Pricing;
public class Renamed
{
    private readonly StaticPlan _s;
    private readonly PremiumPlan _p;
    public int First() => _s.Same();
    public int Second() => _p.Same();
}
`,
		"Relative.cs": `namespace Shop.Billing;
using StaticPlan = Static.Plan;
public class Relative
{
    public bool Run(StaticPlan plan) => plan.HasSeats();
}
`,
		"Undotted.cs": `using Shop.Static;
namespace Shop.Mail;
using StaticPlan = Plan;
public class Undotted
{
    public bool Run(StaticPlan plan) => plan.HasSeats();
}
`,
	})
	const (
		staticPlan  = graph.NodeID("type:Plans.cs#Plan")
		premiumPlan = graph.NodeID("type:Premium.cs#Plan")
	)
	wantOnly(t, "HasSeats", edgesInto(t, store, "method:Plans.cs#Plan.HasSeats()"),
		"method:Upgrade.cs#Upgrade.Qualified(Shop.Static.Plan)", "method:Bare.cs#Bare.Run(Plan)",
		"method:TwoAliases.cs#TwoAliases.Run(Plan)", "method:Relative.cs#Relative.Run(StaticPlan)",
		"method:Undotted.cs#Undotted.Run(StaticPlan)")
	wantOnly(t, "Price", edgesInto(t, store, "method:Premium.cs#Plan.Price()"),
		"method:Upgrade.cs#Upgrade.ViaAlias(PremiumPlan)", "method:Bare.cs#Bare.ViaAlias(PremiumPlan)",
		"method:TwoAliases.cs#TwoAliases.ViaAlias(PremiumPlan)")
	// Each field's own alias decides, also when both types declare the method.
	wantOnly(t, "Static Same", edgesInto(t, store, "method:Plans.cs#Plan.Same()"), "method:Renamed.cs#Renamed.First()")
	wantOnly(t, "Premium Same", edgesInto(t, store, "method:Premium.cs#Plan.Same()"), "method:Renamed.cs#Renamed.Second()")

	refs := func(typ graph.NodeID) map[graph.NodeID]string {
		in, err := store.InEdges(typ, "references")
		if err != nil {
			t.Fatal(err)
		}
		out := map[graph.NodeID]string{}
		for _, e := range in {
			out[e.From] = "references"
		}
		return out
	}
	// The qualified Shop.Static.Plan in Upgrade links to neither type:
	// namespaces written in the code are not used to pick.
	wantOnly(t, "references to Static.Plan", refs(staticPlan), "method:Bare.cs#Bare.Run(Plan)",
		"method:TwoAliases.cs#TwoAliases.Run(Plan)", "method:Relative.cs#Relative.Run(StaticPlan)", "type:Renamed.cs#Renamed",
		"method:Undotted.cs#Undotted.Run(StaticPlan)")
	wantOnly(t, "references to Premium.Plan", refs(premiumPlan), "method:Upgrade.cs#Upgrade.ViaAlias(PremiumPlan)",
		"method:Bare.cs#Bare.ViaAlias(PremiumPlan)", "method:TwoAliases.cs#TwoAliases.ViaAlias(PremiumPlan)", "type:Renamed.cs#Renamed")
}
