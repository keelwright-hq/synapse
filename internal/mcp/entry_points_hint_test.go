package mcpserver_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Netflix/dispatch agent run (2026-12-28): asked which routes reach
// signal/service.py's get, an agent called affected with entry_points, got
// "133 matches ... call affected again with symbol set to", dropped
// entry_points and missed a route. The next call must keep it.
func TestMCPTooManyMatchesKeepsEntryPoints(t *testing.T) {
	ws := t.TempDir()
	for i := 0; i < 12; i++ {
		dir := filepath.Join(ws, "api", "app", fmt.Sprintf("m%d", i))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "service.py"), []byte("def get(id):\n    return id\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	call := workspaceServer(t, ws, "api")

	text, isErr := call("affected", map[string]any{"symbol": "get", "entry_points": true})
	if !isErr || !strings.Contains(text, `12 matches for "get". Call affected again with entry_points=true and symbol set to one of these refs`) ||
		!strings.Contains(text, "narrow with path/to/file:name") {
		t.Fatalf("with entry_points: %s", text)
	}
	text, isErr = call("affected", map[string]any{"symbol": "get"})
	if !isErr || !strings.Contains(text, "Call affected again with symbol set to one of these refs") {
		t.Fatalf("without entry_points: %s", text)
	}
	// What the hint offers works.
	if text, isErr = call("affected", map[string]any{"symbol": "app/m3/service.py:get", "entry_points": true}); isErr {
		t.Fatalf("path:name: %s", text)
	}
}
