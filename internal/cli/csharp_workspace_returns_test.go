package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// affectedSymbols runs `query affected` in the workspace and returns the
// names of the symbols that reach symbol at depth 1.
func affectedSymbols(t *testing.T, ws, data, symbol string) []string {
	t.Helper()
	out := runCLI(t, "query", "affected", "--workspace", ws, "--data-dir", data, symbol, "--json")
	var res rank.ImpactResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode %s: %v\n%s", symbol, err, out)
	}
	var got []string
	for _, f := range res.Files {
		for _, s := range f.Symbols {
			if s.Depth == 1 {
				got = append(got, f.Repo+" "+s.Name)
			}
		}
	}
	sort.Strings(got)
	return got
}

// eShop: `var order = await _orderRepository.GetAsync(id); order.SetPaidStatus()`
// in ordering-api had no edge to ordering-domain's Order.SetPaidStatus,
// because the local's type comes from another member's method return type.
func TestWorkspaceCSharpCallsThroughReturnTypes(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-returns")
	data := t.TempDir()
	// Twice: the second run has no changed files and must give the same graph.
	for run := 0; run < 2; run++ {
		runCLI(t, "index", "--workspace", ws, "--data-dir", data)

		want := map[string][]string{
			// await on Task<Order>, with the api member declaring its own
			// Order record in another namespace.
			"repo://domain/src/Orders.cs#method:Order.SetPaidStatus()": {"api PaidHandler.Handle"},
			// Order? return; ShipPending's un-awaited Task is not an Order.
			"repo://domain/src/Orders.cs#method:Order.Ship()": {"api PaidHandler.ShipNow"},
			// A chain through the first local, and a static factory.
			"repo://domain/src/Orders.cs#method:OrderLine.Cancel()": {"api PaidHandler.Handle", "api PaidHandler.NewLine"},
			// The receiver's type is in the caller's member, the return type
			// in another.
			"repo://domain/src/Buyers.cs#method:Buyer.Verify()": {"api PaidHandler.VerifyBuyer"},
		}
		for sym, callers := range want {
			if got := affectedSymbols(t, ws, data, sym); strings.Join(got, "\n") != strings.Join(callers, "\n") {
				t.Fatalf("run %d: affected %s:\n%s\nwant:\n%s", run, sym, strings.Join(got, "\n"), strings.Join(callers, "\n"))
			}
		}
	}
}
