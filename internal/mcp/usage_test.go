package mcpserver_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	mcpserver "github.com/keelwright-hq/synapse/internal/mcp"
	"github.com/keelwright-hq/synapse/internal/usage"
)

// The server counts each tool call by outcome in usage.json, with no
// query text, and the outcome tag never reaches the client (checked in
// workspaceServerWith's call).
func TestMCPUsageCounters(t *testing.T) {
	_, ws := csharpWorkspaceServer(t)
	dir := t.TempDir()
	call := workspaceServerWith(t, ws, func(o *mcpserver.Options) {
		o.Usage = usage.NewRecorder(dir)
	}, "identity", "edge", "billing")

	steps := []struct {
		tool  string
		args  map[string]any
		isErr bool
	}{
		{"get_symbol", map[string]any{"symbol": "Find"}, false},                           // picked
		{"affected", map[string]any{"symbol": "Identity.Tenants.ITenantStore"}, false},    // ok
		{"affected", map[string]any{"symbol": "TenantStor"}, true},                        // not found
		{"search_graph", map[string]any{"query": "TenantStore"}, false},                   // other tool after error
		{"search_graph", map[string]any{"query": "zzzNoSuchNamezzz"}, false},              // empty
		{"shortest_path", map[string]any{"from": "Find", "to": "ITenantStore"}, true},     // no path
		{"shortest_path", map[string]any{"from": "Save", "to": "Tenant"}, false},          // same tool, ok
		{"services", map[string]any{"member": "nope"}, true},                              // not found
		{"services", map[string]any{"member": "identity", "direction": "sideways"}, true}, // same tool, args
		{"get_symbol", map[string]any{}, true},                                            // args
	}
	for _, s := range steps {
		if _, isErr := call(s.tool, s.args); isErr != s.isErr {
			t.Fatalf("%s %v: isErr=%v, want %v", s.tool, s.args, isErr, s.isErr)
		}
	}

	raw, err := os.ReadFile(filepath.Join(dir, usage.FileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"Find", "TenantStor", "zzzNoSuchName", "identity", "sideways", ws} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("usage.json holds %q:\n%s", leak, raw)
		}
	}
	f, err := usage.Load(filepath.Join(dir, usage.FileName))
	if err != nil || f == nil {
		t.Fatalf("load: %v", err)
	}
	if f.Sessions != 1 {
		t.Fatalf("sessions = %d", f.Sessions)
	}
	want := map[string]map[string]int{
		"get_symbol":    {usage.Picked: 1, usage.ErrArgs: 1},
		"affected":      {usage.OK: 1, usage.ErrNotFound: 1},
		"search_graph":  {usage.OK: 1, usage.Empty: 1},
		"shortest_path": {usage.ErrNoPath: 1, usage.Picked: 1},
		"services":      {usage.ErrNotFound: 1, usage.ErrArgs: 1},
	}
	for tool, outcomes := range want {
		tc := f.Tools[tool]
		if tc == nil {
			t.Fatalf("no counts for %s:\n%s", tool, raw)
		}
		calls := 0
		for o, n := range outcomes {
			calls += n
			if tc.Outcomes[o] != n {
				t.Fatalf("%s %s = %d, want %d:\n%s", tool, o, tc.Outcomes[o], n, raw)
			}
		}
		if tc.Calls != calls {
			t.Fatalf("%s calls = %d, want %d", tool, tc.Calls, calls)
		}
	}
	if fu := f.Tools["affected"].AfterError; fu.OtherTool != 1 || fu.SameTool != 0 {
		t.Fatalf("affected after error: %+v", fu)
	}
	if fu := f.Tools["shortest_path"].AfterError; fu.SameTool != 1 || fu.SameToolOK != 1 {
		t.Fatalf("shortest_path after error: %+v", fu)
	}
	// services failed twice in a row: the second call is a retry that
	// failed; then get_symbol came next.
	if fu := f.Tools["services"].AfterError; fu.SameTool != 1 || fu.SameToolOK != 0 || fu.OtherTool != 1 {
		t.Fatalf("services after error: %+v", fu)
	}
	if n := f.Tools["search_graph"].Sizes["<1k"] + f.Tools["search_graph"].Sizes["1k-4k"]; n != 2 {
		t.Fatalf("search_graph sizes: %v", f.Tools["search_graph"].Sizes)
	}
}
