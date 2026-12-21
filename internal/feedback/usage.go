package feedback

import (
	"io"
	"sort"

	"github.com/keelwright-hq/synapse/internal/usage"
)

// UsageReport is the MCP server's local call counts (usage.json): which
// tools the user's agent called and how often they came back empty,
// answered one of several matches, or failed. It holds no query text,
// names or paths.
type UsageReport struct {
	Since    string `json:"since"`
	Updated  string `json:"updated"`
	Sessions int    `json:"sessions"`
	// Files is how many usage.json files were added up.
	Files int         `json:"files"`
	Tools []ToolUsage `json:"tools"`
}

// ToolUsage is one tool's counts.
type ToolUsage struct {
	Tool  string `json:"tool"`
	Calls int    `json:"calls"`
	// Answered counts answers with items for the name as given.
	Answered int `json:"answered"`
	Empty    int `json:"empty"`
	// Picked, Copies and Closest are answers for a match Synapse chose:
	// one of several symbols, every copy of one declaration, or the
	// closest declaration to a name that matched nothing.
	Picked  int `json:"picked"`
	Copies  int `json:"copies"`
	Closest int `json:"closest"`
	Errors  int `json:"errors"`
	// ErrorKinds counts errors by kind (error_not_found, error_ambiguous,
	// error_no_path, error_args, error_other).
	ErrorKinds []Count `json:"error_kinds,omitempty"`
	// Sizes counts answers by characters returned.
	Sizes []Count `json:"sizes,omitempty"`
	// After an error: the next Synapse call within 5 minutes was the same
	// tool (and of those, how many did not fail), another Synapse tool, or
	// none.
	RetrySame   int `json:"after_error_same_tool"`
	RetrySameOK int `json:"after_error_same_tool_ok"`
	RetryOther  int `json:"after_error_other_tool"`
	NoFollowUp  int `json:"after_error_none"`
}

// usageReport summarises f; nil when f counts no call.
func usageReport(f *usage.File, files int) *UsageReport {
	if f == nil || f.Empty() {
		return nil
	}
	u := &UsageReport{Since: f.Since, Updated: f.Updated, Sessions: f.Sessions, Files: files}
	for _, name := range f.ToolNames() {
		t := f.Tools[name]
		if t == nil || t.Calls == 0 {
			continue
		}
		row := ToolUsage{
			Tool: name, Calls: t.Calls,
			Answered: t.Outcomes[usage.OK], Empty: t.Outcomes[usage.Empty],
			Picked: t.Outcomes[usage.Picked], Copies: t.Outcomes[usage.Copies], Closest: t.Outcomes[usage.Closest],
			Errors:      t.Errors(),
			RetrySame:   t.AfterError.SameTool,
			RetrySameOK: t.AfterError.SameToolOK,
			RetryOther:  t.AfterError.OtherTool,
		}
		row.NoFollowUp = max(0, row.Errors-row.RetrySame-row.RetryOther)
		for k, v := range t.Outcomes {
			if usage.IsError(k) && v > 0 {
				row.ErrorKinds = append(row.ErrorKinds, Count{Name: k, Count: v})
			}
		}
		sort.Slice(row.ErrorKinds, func(i, j int) bool {
			a, b := row.ErrorKinds[i], row.ErrorKinds[j]
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			return a.Name < b.Name
		})
		for _, b := range usage.SizeBucketNames() {
			if n := t.Sizes[b]; n > 0 {
				row.Sizes = append(row.Sizes, Count{Name: b, Count: n})
			}
		}
		u.Tools = append(u.Tools, row)
	}
	sort.SliceStable(u.Tools, func(i, j int) bool { return u.Tools[i].Calls > u.Tools[j].Calls })
	return u
}

// WriteUsage renders the counts in f as the report's usage section.
func WriteUsage(w io.Writer, f *usage.File) error {
	p := &mdWriter{w: w}
	p.usage(usageReport(f, 1))
	return p.err
}

// usage renders the usage section.
func (p *mdWriter) usage(u *UsageReport) {
	p.f("## Agent tool calls (local counters)\n\n")
	if u == nil {
		p.f("No counts: no MCP server has written `usage.json` in this data dir. `synapse mcp` counts its tool calls there unless `--no-usage` or `SYNAPSE_USAGE=off` is set.\n\n")
		return
	}
	p.f("Counted by `synapse mcp` on this machine from %s to %s, %d session(s). Tool names and outcomes only; no queries, names or paths.\n\n", u.Since, u.Updated, u.Sessions)
	p.f("| Tool | Calls | Answered | Empty | Answered a picked match | Errors | After an error: same tool (ok) | Other Synapse tool | No Synapse call in 5 min |\n|---|---|---|---|---|---|---|---|---|\n")
	for _, t := range u.Tools {
		p.f("| %s | %d | %d | %d | %d | %d | %d (%d) | %d | %d |\n",
			t.Tool, t.Calls, t.Answered, t.Empty, t.Picked+t.Copies+t.Closest, t.Errors, t.RetrySame, t.RetrySameOK, t.RetryOther, t.NoFollowUp)
	}
	p.f("\n\"Answered a picked match\": the name matched several symbols (or none, and the closest declaration was used), and the answer says which one it covers. \"No Synapse call in 5 min\" means the agent used another tool, such as Grep, or stopped.\n\n")
	for _, t := range u.Tools {
		if len(t.ErrorKinds) == 0 && len(t.Sizes) == 0 {
			continue
		}
		line := "- " + t.Tool + ":"
		if len(t.ErrorKinds) > 0 {
			line += " errors " + joinCounts(t.ErrorKinds) + "."
		}
		if len(t.Sizes) > 0 {
			line += " Answer sizes (characters) " + joinCounts(t.Sizes) + "."
		}
		p.f("%s\n", line)
	}
	p.f("\n")
}
