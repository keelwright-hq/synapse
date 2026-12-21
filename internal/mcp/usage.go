package mcpserver

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/keelwright-hq/synapse/internal/usage"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// outcomeKey is the _meta key a handler uses to tell countCalls how a call
// ended. countCalls removes it, so it never reaches the client.
const outcomeKey = "synapse/outcome"

// tag records outcome on res for countCalls.
func tag(res *mcp.CallToolResult, outcome string) *mcp.CallToolResult {
	if res == nil {
		return nil
	}
	if res.Meta == nil {
		res.Meta = map[string]any{}
	}
	res.Meta[outcomeKey] = outcome
	return res
}

// argErr is the result for a missing or invalid argument.
func argErr(msg string) *mcp.CallToolResult {
	return tag(mcp.NewToolResultError(msg), usage.ErrArgs)
}

// countCalls counts each tool call in rec (usage.json) and strips the
// outcome tag from the result. It records the tool name, the outcome and
// the size of the answer, never the arguments.
func countCalls(rec *usage.Recorder) server.ToolHandlerMiddleware {
	return func(next server.ToolHandlerFunc) server.ToolHandlerFunc {
		return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			res, err := next(ctx, req)
			outcome := takeOutcome(res)
			if rec == nil {
				return res, err
			}
			tool := req.Params.Name
			switch {
			case err != nil:
				rec.Record(tool, usage.ErrOther, 0)
			case res == nil:
				rec.Record(tool, usage.ErrOther, 0)
			default:
				if outcome == "" {
					outcome = classify(tool, res)
				}
				rec.Record(tool, outcome, resultChars(res))
			}
			return res, err
		}
	}
}

// takeOutcome removes and returns the outcome tag.
func takeOutcome(res *mcp.CallToolResult) string {
	if res == nil || res.Meta == nil {
		return ""
	}
	o, _ := res.Meta[outcomeKey].(string)
	delete(res.Meta, outcomeKey)
	if len(res.Meta) == 0 {
		res.Meta = nil
	}
	return o
}

// classify gives an untagged result its outcome: an error, an empty
// answer, or OK.
func classify(tool string, res *mcp.CallToolResult) string {
	if res.IsError {
		return usage.ErrOther
	}
	if isEmpty(tool, res) {
		return usage.Empty
	}
	return usage.OK
}

func resultChars(res *mcp.CallToolResult) int {
	n := 0
	for _, c := range res.Content {
		if t, ok := c.(mcp.TextContent); ok {
			n += len(t.Text)
		}
	}
	return n
}

// emptyWhen lists, per tool, the JSON fields of the answer that all hold no
// items when the answer is empty. A tool not listed is never empty.
var emptyWhen = map[string][]string{
	"get_neighborhood": {"hits"},
	"affected":         {"result.files"},
	"dependencies":     {"result.files"},
	"co_changes":       {"co_changes"},
	"hot_paths":        {"hot_paths"},
	"docs_for_symbol":  {"docs"},
	"search_graph":     {"results"},
	"resolve_api":      {"providers", "consumers"},
	"services":         {"result.services"},
	"shortest_path":    {"path.steps"},
}

// isEmpty reports whether the JSON answer (the last text block; a pick
// note comes before it) has no items in any of the tool's emptyWhen fields.
func isEmpty(tool string, res *mcp.CallToolResult) bool {
	fields := emptyWhen[tool]
	if len(fields) == 0 || len(res.Content) == 0 {
		return false
	}
	t, ok := res.Content[len(res.Content)-1].(mcp.TextContent)
	if !ok {
		return false
	}
	var doc map[string]any
	if json.Unmarshal([]byte(t.Text), &doc) != nil {
		return false
	}
	for _, f := range fields {
		var v any = doc
		for _, k := range strings.Split(f, ".") {
			m, ok := v.(map[string]any)
			if !ok {
				v = nil
				break
			}
			v = m[k]
		}
		switch x := v.(type) {
		case nil:
		case []any:
			if len(x) > 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// pickOutcome is the outcome of an answer given for a picked match.
func pickOutcome(notFound, copies bool) string {
	switch {
	case notFound:
		return usage.Closest
	case copies:
		return usage.Copies
	}
	return usage.Picked
}
