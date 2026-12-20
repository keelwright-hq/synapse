package cli_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// A call on a generated gRPC client in webapp (through a using alias of
// Basket.BasketClient) reaches the server override in basket-api, and
// dependencies follows it to the repository implementation.
func TestWorkspaceCSharpGRPCClientToServer(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-grpc")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	out := string(runCLI(t, "query", "dependencies", "--workspace", ws, "--data-dir", data,
		"repo://webapp/Services/BasketService.cs#method:BasketService.DeleteBasketAsync()", "--depth", "3"))
	for _, want := range []string{
		"[calls] BasketService.DeleteBasket",
		"RedisBasketRepository.DeleteBasketAsync",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dependencies DeleteBasketAsync: missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "BasketService.GetBasket ") {
		t.Errorf("dependencies DeleteBasketAsync reaches GetBasket:\n%s", out)
	}
	out = string(runCLI(t, "query", "dependencies", "--workspace", ws, "--data-dir", data,
		"repo://webapp/Services/BasketService.cs#method:BasketService.Other()"))
	if strings.Contains(out, "basket-api") {
		t.Errorf("Other links to basket-api:\n%s", out)
	}
}
