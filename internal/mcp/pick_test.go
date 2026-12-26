package mcpserver_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// q4 eShop bench: agents retried 0 of 9 Synapse lookup errors. A lookup that
// matches several symbols, or none but a close one, answers instead.
func TestMCPAmbiguousLookupsAnswer(t *testing.T) {
	call, ws := csharpWorkspaceServer(t)
	abs := func(rel string) string { return filepath.ToSlash(ws) + "/" + rel }

	// Same-named methods of different types are not copies: one answer,
	// the others listed best first.
	text, isErr := call("get_symbol", map[string]any{"symbol": "Find"})
	if isErr || strings.Contains(text, "copies") || !strings.Contains(text, "\n  3. repo://") ||
		!strings.Contains(text, "call get_symbol again with symbol set to its ref:\n  2. ") ||
		!strings.Contains(text, `{"id":"method:`) {
		t.Fatalf("get_symbol Find: %s", text)
	}

	// shortest_path tries the candidates of an ambiguous end and keeps the
	// path it finds, naming the one used.
	text, isErr = call("shortest_path", map[string]any{"from": "Save", "to": "Tenant"})
	if isErr || !strings.Contains(text, `"Save" matches 3 symbols. This answer is for the one the shortest path starts at:`) || !strings.Contains(text, `"steps":[`) ||
		!strings.Contains(text, "call shortest_path again with from set to its ref:") {
		t.Fatalf("shortest_path Save -> Tenant: %s", text)
	}

	// No path from any candidate: say which were tried, as an error.
	text, isErr = call("shortest_path", map[string]any{"from": "Find", "to": "AuditEntry"})
	if !isErr || !strings.Contains(text, "No dependency path within 8 hops from any of 3 candidates") {
		t.Fatalf("shortest_path no path: %s", text)
	}

	// No declaration of that name, but names that contain it: list them
	// with refs and openable paths.
	text, isErr = call("affected", map[string]any{"symbol": "TenantStor"})
	if !isErr || !strings.Contains(text, `Names that contain "TenantStor"`) ||
		!strings.Contains(text, "repo://identity/src/ITenantStore.cs#type:ITenantStore") ||
		!strings.Contains(text, abs("identity/src/ITenantStore.cs")+":3") {
		t.Fatalf("substring hint: %s", text)
	}
}

// An event class each service declares for itself (eShop's
// ProductPriceChangedIntegrationEvent, q2) is one thing to an agent:
// affected answers for every copy, merged.
func TestMCPCopiedDeclarationsMerge(t *testing.T) {
	ws := t.TempDir()
	write := func(rel, src string) {
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("catalog/src/PriceChanged.cs", `namespace Catalog.Events;
public record PriceChanged(int ProductId, decimal Price) : IntegrationEvent;
`)
	write("catalog/src/Order.cs", `namespace Catalog.Model;
public sealed class Order : Entity
{
    public void Pay() { }
}
`)
	write("catalog/src/Pricing.cs", `namespace Catalog.Model;
public sealed class Pricing
{
    public decimal Quote(int id) => 1m;
    public decimal Quote(string sku) => 2m;
}
public sealed class Basket
{
    public decimal A(Pricing p) => p.Quote(1);
}
`)
	write("catalog/src/Publisher.cs", `namespace Catalog.Events;
public sealed class Publisher
{
    public PriceChanged Make(int id) => new PriceChanged(id, 1m);
}
`)
	write("basket/src/PriceChanged.cs", `namespace Basket.Events;
public record PriceChanged(int ProductId, decimal Price) : IntegrationEvent;
`)
	write("basket/src/Order.cs", `namespace Basket.Model;
public record Order(int Id)
{
    public void Pay() { }
}
`)
	write("basket/src/PriceHandler.cs", `namespace Basket.Events;
public sealed class PriceHandler
{
    public void Handle(PriceChanged e) { }
}
`)
	call := workspaceServer(t, ws, "catalog", "basket")

	text, isErr := call("affected", map[string]any{"symbol": "PriceChanged"})
	if isErr || !strings.HasPrefix(text, `"PriceChanged" names 2 copies of the same type`) ||
		!strings.Contains(text, "Publisher.cs") || !strings.Contains(text, "PriceHandler.cs") {
		t.Fatalf("copies: %s", text)
	}
	// Same name, different bases: namesakes, not copies. One answer.
	text, isErr = call("affected", map[string]any{"symbol": "Order"})
	if isErr || !strings.HasPrefix(text, `"Order" matches `) || strings.Contains(text, "copies") {
		t.Fatalf("namesakes: %s", text)
	}
	// Methods are never merged: not overloads in one file, and not
	// Order.Pay on two unrelated Order types.
	for _, q := range []string{"Pricing.Quote", "Pay", "Order.Pay"} {
		for _, tool := range []string{"affected", "dependencies"} {
			text, isErr = call(tool, map[string]any{"symbol": q})
			if isErr || strings.Contains(text, "copies") || !strings.Contains(text, "This answer is for the most connected one:") {
				t.Fatalf("%s %s merged or failed: %s", tool, q, text)
			}
		}
	}
	// A member the query names decides between namesakes (q5: the most
	// connected pick was ClientApp's CheckoutAsync where the question named
	// the WebApp): "member:Name", or a dotted member prefix when the name
	// is no namespace.
	for _, c := range []struct{ q, member string }{
		{"basket:Order.Pay", "basket"},
		{"catalog:Order.Pay", "catalog"},
		{"Basket.Order.Pay", "basket"},
		{"Catalog:Order", "catalog"},
	} {
		text, isErr = call("dependencies", map[string]any{"symbol": c.q})
		if isErr || strings.Contains(text, "This answer is for") || !strings.Contains(text, `"seed":"method:src/Order.cs#Order.Pay()"`) && !strings.Contains(text, `"seed":"type:src/Order.cs#Order"`) {
			t.Fatalf("dependencies %s: %s", c.q, text)
		}
		got, _ := call("get_symbol", map[string]any{"symbol": c.q})
		if !strings.Contains(got, "repo://"+c.member+"/src/Order.cs#") {
			t.Fatalf("get_symbol %s: want member %s, got %s", c.q, c.member, got)
		}
	}
	// The placeholder from the argument description, copied as written, is
	// dropped: the same answer as for the bare name, not for a similar one
	// (Bitwarden agent runs, 2026-12-26).
	for _, name := range []string{"Order.Pay", "Order", "Publisher.Run"} {
		plain, plainErr := call("dependencies", map[string]any{"symbol": name})
		for _, prefix := range []string{"member:", "Member:", "{member}:", "{member}: "} {
			text, isErr = call("dependencies", map[string]any{"symbol": prefix + name})
			// The result echoes the symbol as it was asked.
			text = strings.Replace(text, `"symbol":`+strconv.Quote(prefix+name), `"symbol":`+strconv.Quote(name), 1)
			if text != plain || isErr != plainErr {
				t.Fatalf("dependencies %s%s:\n%s\nwant the answer for %s:\n%s", prefix, name, text, name, plain)
			}
		}
	}
	// Not a member: the usual lookup and pick.
	text, isErr = call("dependencies", map[string]any{"symbol": "shipping:Order.Pay"})
	if !isErr && !strings.Contains(text, "This answer is for") {
		t.Fatalf("unknown member prefix should not scope: %s", text)
	}
	// get_symbol has one node to show: the best copy, the other listed.
	text, isErr = call("get_symbol", map[string]any{"symbol": "PriceChanged"})
	if isErr || strings.Contains(text, "copies") || !strings.Contains(text, "call get_symbol again") {
		t.Fatalf("get_symbol copies: %s", text)
	}
}
