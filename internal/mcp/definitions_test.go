package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	mcpserver "github.com/keelwright-hq/synapse/internal/mcp"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// definitionBudget caps what a client loads into the model's context for this
// server on every run, used or not: the initialize instructions plus each
// tool's name, description and input schema, as compact JSON. It was 6,241
// characters with no instructions before SYN-143. Raise it only on purpose.
const definitionBudget = 2450

// allToolsBudget is the same cap with --all-tools.
const allToolsBudget = 4850

// workspaceDefinitionBudget is the same cap in workspace mode, which adds the
// services tool and its instruction line (q5 eShop bench: the breadth
// questions had no MCP route).
const workspaceDefinitionBudget = 3000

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
	allInstr, all := loadDefinitionsWith(t, mcpserver.Options{Store: memory.New(), RootDir: ".", AllTools: true})
	checkBudget(t, allInstr, all, allToolsBudget)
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

func TestInstructionsNameListedTools(t *testing.T) {
	instr, tools := loadDefinitions(t)
	if instr == "" || instr != mcpserver.Instructions {
		t.Fatalf("initialize should return the server instructions, got %q", instr)
	}
	checkInstructions(t, instr, tools)
	instr, tools = loadDefinitionsWith(t, mcpserver.Options{Store: memory.New(), RootDir: ".", AllTools: true, RepoRoots: map[string]string{"a": "a"}})
	if len(tools) != 11 {
		t.Fatalf("AllTools with a workspace lists %d tools, want 11", len(tools))
	}
	checkInstructions(t, instr, tools)
}

func checkInstructions(t *testing.T, instr string, tools []toolDef) {
	t.Helper()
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
			t.Fatalf("instruction line %q does not end in a listed tool", line)
		}
	}
}

// The tools agents never called are not listed by default, and still answer.
func TestUnlistedToolsStillAnswer(t *testing.T) {
	store := memory.New()
	mustPut(t, store, graph.Node{ID: "func:a.go#Alpha", Kind: parse.KindFunction, Name: "Alpha", Path: "a.go"})
	opts := mcpserver.Options{Store: store, RootDir: "."}
	_, tools := loadDefinitionsWith(t, opts)
	var names []string
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	if got := strings.Join(names, " "); got != "affected dependencies resolve_api search_graph" {
		t.Fatalf("listed tools: %s", got)
	}
	b, _ := json.Marshal(mcpserver.New(opts).HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_symbol","arguments":{"symbol":"Alpha"}}}`)))
	if !strings.Contains(string(b), "func:a.go#Alpha") {
		t.Fatalf("get_symbol: %s", b)
	}
}

// Agents set a depth of 6 or 10 and lost the endpoints beyond it.
func TestEntryPointsIgnoreDepth(t *testing.T) {
	store := memory.New()
	for _, n := range []string{"Seed", "Mid", "Far", "Start"} {
		mustPut(t, store, graph.Node{ID: graph.NodeID("func:a.go#" + n), Kind: parse.KindFunction, Name: n, Path: "a.go"})
	}
	for _, e := range [][2]string{{"Mid", "Seed"}, {"Far", "Mid"}, {"Start", "Far"}} {
		mustEdge(t, store, graph.Edge{From: graph.NodeID("func:a.go#" + e[0]), To: graph.NodeID("func:a.go#" + e[1]), Type: parse.EdgeCalls})
	}
	b, _ := json.Marshal(mcpserver.New(mcpserver.Options{Store: store, RootDir: "."}).HandleMessage(context.Background(), []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"affected","arguments":{"symbol":"Seed","entry_points":true,"depth":1}}}`)))
	if got := string(b); !strings.Contains(got, `\"name\":\"Start\"`) || strings.Contains(got, `\"name\":\"Mid\"`) {
		t.Fatalf("affected: %s", got)
	}
}

func TestToolsAreReadOnly(t *testing.T) {
	_, tools := loadDefinitionsWith(t, mcpserver.Options{Store: memory.New(), RootDir: ".", AllTools: true})
	for _, tool := range tools {
		ro, de := tool.Annotations.ReadOnlyHint, tool.Annotations.DestructiveHint
		if ro == nil || !*ro || de == nil || *de {
			t.Fatalf("%s should be annotated read-only and not destructive", tool.Name)
		}
	}
}
