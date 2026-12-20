package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	mcpserver "github.com/keelwright-hq/synapse/internal/mcp"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// definitionBudget caps what a client loads into the model's context for this
// server on every run, used or not: the initialize instructions plus each
// tool's name, description and input schema, as compact JSON. It was 6,241
// characters with no instructions before SYN-143. Raise it only on purpose.
const definitionBudget = 4600

// workspaceDefinitionBudget is the same cap in workspace mode, which adds the
// services tool and its instruction line (q5 eShop bench: the breadth
// questions had no MCP route).
const workspaceDefinitionBudget = 5200

type toolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations struct {
		ReadOnlyHint    *bool `json:"readOnlyHint"`
		DestructiveHint *bool `json:"destructiveHint"`
	} `json:"annotations"`
}

func loadDefinitions(t *testing.T) (string, []toolDef) {
	t.Helper()
	return loadDefinitionsWith(t, mcpserver.Options{Store: memory.New(), RootDir: "."})
}

func loadDefinitionsWith(t *testing.T, opts mcpserver.Options) (string, []toolDef) {
	t.Helper()
	s := mcpserver.New(opts)
	var initMsg struct {
		Result struct {
			Instructions string `json:"instructions"`
		} `json:"result"`
	}
	b, _ := json.Marshal(s.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`)))
	if err := json.Unmarshal(b, &initMsg); err != nil {
		t.Fatal(err)
	}
	var listMsg struct {
		Result struct {
			Tools []toolDef `json:"tools"`
		} `json:"result"`
	}
	b, _ = json.Marshal(s.HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)))
	if err := json.Unmarshal(b, &listMsg); err != nil {
		t.Fatal(err)
	}
	return initMsg.Result.Instructions, listMsg.Result.Tools
}

func TestDefinitionsFitBudget(t *testing.T) {
	instr, tools := loadDefinitions(t)
	checkBudget(t, instr, tools, definitionBudget)
	instr, tools = loadDefinitionsWith(t, mcpserver.Options{Store: memory.New(), RootDir: ".", RepoRoots: map[string]string{"a": "a"}})
	checkBudget(t, instr, tools, workspaceDefinitionBudget)
	if !strings.Contains(instr, ": services") {
		t.Fatalf("workspace instructions do not name services: %q", instr)
	}
}

func checkBudget(t *testing.T, instr string, tools []toolDef, definitionBudget int) {
	t.Helper()
	size := len(instr)
	for _, tool := range tools {
		b, _ := json.Marshal(map[string]any{"name": tool.Name, "description": tool.Description, "input_schema": tool.InputSchema})
		size += len(b)
		t.Logf("%-18s %4d chars", tool.Name, len(b))
	}
	t.Logf("tools=%d instructions=%d chars total=%d chars", len(tools), len(instr), size)
	if size > definitionBudget {
		t.Fatalf("model-visible definitions are %d chars, budget %d", size, definitionBudget)
	}
}

func TestInstructionsNameRealTools(t *testing.T) {
	instr, tools := loadDefinitions(t)
	if instr == "" || instr != mcpserver.Instructions {
		t.Fatalf("initialize should return the server instructions, got %q", instr)
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	for _, line := range strings.Split(instr, "\n") {
		if !strings.HasPrefix(line, "- ") {
			continue
		}
		i := strings.LastIndex(line, ": ")
		if i < 0 || !names[line[i+2:]] {
			t.Fatalf("instruction line %q does not end in a registered tool", line)
		}
	}
}

func TestToolsAreReadOnly(t *testing.T) {
	_, tools := loadDefinitions(t)
	for _, tool := range tools {
		ro, de := tool.Annotations.ReadOnlyHint, tool.Annotations.DestructiveHint
		if ro == nil || !*ro || de == nil || *de {
			t.Fatalf("%s should be annotated read-only and not destructive", tool.Name)
		}
	}
}
