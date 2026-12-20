package mcpserver_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/index"
	mcpserver "github.com/keelwright-hq/synapse/internal/mcp"
	"github.com/keelwright-hq/synapse/internal/store/federated"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// csharpWorkspaceServer serves testdata/fixtures/workspace-csharp (members
// identity, edge, billing under one root) the way `synapse mcp --workspace
// --root <ws>` does.
func csharpWorkspaceServer(t *testing.T) (func(tool string, args map[string]any) (string, bool), string) {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	ws, err := filepath.Abs(filepath.Join(filepath.Dir(file), "..", "..", "testdata", "fixtures", "workspace-csharp"))
	if err != nil {
		t.Fatal(err)
	}
	return workspaceServer(t, ws, "identity", "edge", "billing"), ws
}

// workspaceServer indexes each member directory under ws alone and serves
// them the way `synapse mcp --workspace --root <ws>` does. The call it
// returns gives every text block of the result, joined by newlines.
func workspaceServer(t *testing.T, ws string, names ...string) func(tool string, args map[string]any) (string, bool) {
	t.Helper()
	return workspaceServerWith(t, ws, nil, names...)
}

// workspaceServerWith is workspaceServer with opts changed by set (nil:
// unchanged) before the server starts.
func workspaceServerWith(t *testing.T, ws string, set func(*mcpserver.Options), names ...string) func(tool string, args map[string]any) (string, bool) {
	t.Helper()
	roots := map[string]string{}
	var members []federated.Member
	for _, name := range names {
		st := memory.New()
		root := filepath.Join(ws, name)
		if _, err := index.New(st).Run(root, index.Options{Repo: name, Workers: 1}); err != nil {
			t.Fatal(err)
		}
		roots[name] = root
		members = append(members, federated.Member{Name: name, Store: st})
	}
	fed, err := federated.New(members)
	if err != nil {
		t.Fatal(err)
	}
	opts := mcpserver.Options{Federated: fed, RootDir: ws, RepoRoots: roots}
	if set != nil {
		set(&opts)
	}
	s := mcpserver.New(opts)
	_ = s.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`))
	id := 0
	return func(tool string, args map[string]any) (string, bool) {
		id++
		msg := s.HandleMessage(context.Background(), []byte(mustJSON(t, map[string]any{
			"jsonrpc": "2.0", "id": id, "method": "tools/call",
			"params": map[string]any{"name": tool, "arguments": args},
		})))
		var resp struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		b, _ := json.Marshal(msg)
		if err := json.Unmarshal(b, &resp); err != nil || len(resp.Result.Content) == 0 {
			t.Fatalf("%s %v: bad response %s", tool, args, b)
		}
		// The usage outcome tag is for countCalls only.
		if strings.Contains(string(b), "synapse/outcome") {
			t.Fatalf("%s %v: outcome tag reached the client: %s", tool, args, b)
		}
		// A picked answer is a note block, then the JSON block.
		var texts []string
		for _, c := range resp.Result.Content {
			texts = append(texts, c.Text)
		}
		return strings.Join(texts, "\n"), resp.Result.IsError
	}
}

// The eShop agent bench (bench/harness/agent_run.py, q2): agents could not
// open member-relative paths, gave up on bare "ambiguous" and "not found"
// errors, and could not pass namespace-qualified C# names.
func TestMCPAgentFacingLookups(t *testing.T) {
	call, ws := csharpWorkspaceServer(t)
	abs := func(rel string) string { return filepath.ToSlash(ws) + "/" + rel }

	// Namespace-qualified name; paths are absolute, so an agent has nothing
	// to join. (Members are indexed alone here, so only same-member users are
	// linked.)
	text, isErr := call("affected", map[string]any{"symbol": "Identity.Tenants.ITenantStore"})
	if isErr || !strings.Contains(text, `"path":"`+abs("identity/src/SqlTenantStore.cs")+`"`) {
		t.Fatalf("qualified affected: err=%v %s", isErr, text)
	}

	// Wrong namespace: answer for the closest declaration and say so.
	text, isErr = call("affected", map[string]any{"symbol": "Wrong.ITenantStore"})
	if isErr || !strings.HasPrefix(text, `No symbol named "Wrong.ITenantStore". This answer is for the closest declaration:`) ||
		!strings.Contains(text, "repo://identity/src/ITenantStore.cs#type:ITenantStore") ||
		!strings.Contains(text, abs("identity/src/ITenantStore.cs")+":3") ||
		!strings.Contains(text, `"path":"`+abs("identity/src/SqlTenantStore.cs")+`"`) {
		t.Fatalf("not found: %s", text)
	}

	// Nothing alike: point at search_graph.
	text, isErr = call("dependencies", map[string]any{"symbol": "NoSuchThing"})
	if !isErr || !strings.Contains(text, "search_graph") {
		t.Fatalf("unknown name: %s", text)
	}

	// Ambiguous: an answer for one match, then the others with
	// absolute paths and the call to make; no CLI flag an MCP client cannot
	// pass.
	text, isErr = call("affected", map[string]any{"symbol": "Find"})
	if isErr || !strings.HasPrefix(text, `"Find" matches 3 symbols. This answer is for the most connected one:`) ||
		!strings.Contains(text, "If the question meant another, call affected again with symbol set to its ref:") ||
		!strings.Contains(text, abs("identity/src/")) || strings.Contains(text, "--repo") ||
		!strings.Contains(text, `"result":`) {
		t.Fatalf("ambiguous: %s", text)
	}

	// search_graph: exact match first, short nodes, openable paths.
	text, isErr = call("search_graph", map[string]any{"query": "ITenantStore", "limit": 3})
	var res struct {
		Results []struct {
			Ref, Kind, Name, Repo, Path string
		} `json:"results"`
		Total int `json:"total"`
	}
	if isErr || json.Unmarshal([]byte(text), &res) != nil || len(res.Results) == 0 {
		t.Fatalf("search: %s", text)
	}
	first := res.Results[0]
	if first.Kind != "type" || first.Name != "ITenantStore" || first.Repo != "identity" || first.Path != abs("identity/src/ITenantStore.cs") ||
		!strings.HasPrefix(first.Ref, "repo://identity/") {
		t.Fatalf("search first result: %+v (all: %s)", first, text)
	}
	for _, bad := range []string{"git_", "call_args", "var_types", "type_refs"} {
		if strings.Contains(text, bad) {
			t.Fatalf("search result carries %s: %s", bad, text)
		}
	}
}
