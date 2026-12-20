package mcpserver_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/index"
	mcpserver "github.com/keelwright-hq/synapse/internal/mcp"
	"github.com/keelwright-hq/synapse/internal/store/federated"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func TestMCPResolveAPIWorkspaceOpenAPIandGRPC(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	wsRoot := filepath.Join(filepath.Dir(file), "..", "..", "testdata", "fixtures", "workspace")
	apiRoot := filepath.Join(wsRoot, "api")
	workerRoot := filepath.Join(wsRoot, "worker")

	apiStore := memory.New()
	workerStore := memory.New()
	overlay := memory.New()
	if _, err := index.New(apiStore).Run(apiRoot, index.Options{Repo: "api", Workers: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := index.New(workerStore).Run(workerRoot, index.Options{Repo: "worker", Workers: 1}); err != nil {
		t.Fatal(err)
	}
	if err := bind.Bind(bind.Options{
		Members: []bind.Member{
			{Name: "api", Root: apiRoot, Store: apiStore},
			{Name: "worker", Root: workerRoot, Store: workerStore},
		},
		Overlay: overlay,
	}); err != nil {
		t.Fatal(err)
	}
	fed, err := federated.NewWithOverlay([]federated.Member{
		{Name: "api", Store: apiStore},
		{Name: "worker", Store: workerStore},
	}, overlay)
	if err != nil {
		t.Fatal(err)
	}

	s := mcpserver.New(mcpserver.Options{
		Federated: fed,
		RepoRoots: map[string]string{"api": apiRoot, "worker": workerRoot},
	})
	_ = s.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`))

	list := s.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	listBody, _ := json.Marshal(list)
	if !strings.Contains(string(listBody), "resolve_api") {
		t.Fatalf("missing tool resolve_api: %s", listBody)
	}

	// OpenAPI resolve_api
	call := s.HandleMessage(context.Background(), []byte(mustJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      10,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "resolve_api",
			"arguments": map[string]any{"query": "GET /users"},
		},
	})))
	body, _ := json.Marshal(call)
	text := string(body)
	if !strings.Contains(text, "repo://api/") {
		t.Fatalf("openapi resolve missing api uri: %s", text)
	}
	if !strings.Contains(text, "repo://worker/") {
		t.Fatalf("openapi resolve missing worker uri: %s", text)
	}
	if !strings.Contains(text, "providers") || !strings.Contains(text, "consumers") {
		t.Fatalf("openapi resolve missing providers/consumers: %s", text)
	}
	// How each hit was linked (a heuristic): operation_id or path_literal.
	if !strings.Contains(text, `\"match\":\"operation_id\"`) || !strings.Contains(text, `\"match\":\"path_literal\"`) {
		t.Fatalf("openapi resolve missing match kinds: %s", text)
	}

	// gRPC resolve_api
	call = s.HandleMessage(context.Background(), []byte(mustJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      11,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "resolve_api",
			"arguments": map[string]any{
				"query": "repo://api/users.proto#operation:UserService.ListUsers",
			},
		},
	})))
	body, _ = json.Marshal(call)
	text = string(body)
	if !strings.Contains(text, "UserService") && !strings.Contains(text, "ListUsers") {
		t.Fatalf("grpc resolve: %s", text)
	}
	if !strings.Contains(text, "repo://") {
		t.Fatalf("grpc resolve missing repo://: %s", text)
	}
}
