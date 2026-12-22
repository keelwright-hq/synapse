package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/rank"
)

// Every client call is linked or has a reason, and the index summary and the
// coverage report count the same calls (SYN-185): one function calling one
// route on two lines, a call to a route of the caller's own member, one with
// an unknown method that only a parameter would match, and one with no route.
func TestHTTPLinkTotalsAgree(t *testing.T) {
	ws, data := t.TempDir(), t.TempDir()
	for rel, src := range map[string]string{
		"synapse.yaml": "version: 1\nrepos:\n  - name: api\n    path: api\n  - name: web\n    path: web\n",
		"api/server.js": `const express = require('express');
const app = express();
app.get('/api/shop/items/:id', (req, res) => res.json({}));
app.get('/api/shop/orders/:id', (req, res) => res.json({}));
`,
		"api/client.js": `const base = process.env.SHOP_URL;
export function ownItem(id) { return fetch(` + "`${base}/api/shop/items/${id}`" + `); }
`,
		"web/client.js": `const base = process.env.SHOP_URL;
export async function twice(a, b) {
  await fetch(` + "`${base}/api/shop/orders/${a}`" + `);
  await fetch(` + "`${base}/api/shop/orders/${b}`" + `);
}
export function unknown(opts) { return fetch(` + "`${base}/api/shop/orders/active`" + `, { method: opts.method }); }
export function nowhere() { return fetch(` + "`${base}/api/shop/missing/thing`" + `); }
`,
	} {
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := string(runCLI(t, "index", "--workspace", ws, "--data-dir", data))
	if want := "http client calls: 5, linked to a route: 3, not linked: 2"; !strings.Contains(out, want) {
		t.Fatalf("no %q in:\n%s", want, out)
	}
	rep, _, stdout := runCoverage(t, "--workspace", ws, "--data-dir", data)
	reasons := map[string]int{}
	for _, c := range rep.HTTP.Unlinked {
		reasons[c.Name] = c.Count
	}
	if rep.HTTP.ClientCalls != 5 || rep.HTTP.Linked != 3 || rep.HTTP.IndexedBefore || strings.Contains(string(stdout), "index again") ||
		len(reasons) != 2 || reasons[bind.UnlinkedAnyMethodParam] != 1 || reasons[bind.UnlinkedNoRoute] != 1 {
		t.Fatalf("coverage: %+v\n%s", rep.HTTP, stdout)
	}

	var res rank.EndpointResult
	raw := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "GET /api/shop/orders/{id}", "--json")
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("%v\n%s", err, raw)
	}
	for _, s := range res.Unlinked {
		if s.Symbol == "twice" {
			t.Fatalf("a linked call listed as unlinked:\n%s", raw)
		}
	}
}
