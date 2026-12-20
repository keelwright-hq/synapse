// Package usage keeps local counts of MCP tool calls in <data-dir>/usage.json:
// per tool, how many calls answered, came back empty, were answered for one
// of several matching names, or failed, and what the agent's next Synapse
// call was after a failure. It records no query text, symbol names or paths,
// and it makes no network call. `synapse feedback coverage` reads the file,
// so the counts leave the machine only when the user shares that report.
//
// Why: the coverage report shows the gaps in the graph; these counts show
// which of them an agent ran into. In the eShop bench (q4), agents retried
// none of 9 Synapse errors, and we learned that only from our own
// transcripts.
package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// FileName is the counters file inside the data dir.
const FileName = "usage.json"

// Format names the file layout.
const Format = "synapse.usage/1"

// EnvVar turns the counters off when set to off, 0 or false.
const EnvVar = "SYNAPSE_USAGE"

// Outcomes of one tool call. A tool handler tags its result with one of
// these (see internal/mcp); an untagged result is OK, Empty or ErrOther.
const (
	// OK is an answer with at least one item.
	OK = "ok"
	// Empty is an answer with no items (no callers, no hits).
	Empty = "empty"
	// Picked: the name matched several symbols and the answer is for the
	// best one, with the others listed.
	Picked = "picked"
	// Copies: the name matched copies of one declaration (one per service)
	// and the answer merges them.
	Copies = "copies"
	// Closest: no symbol had the name and the answer is for the closest
	// declaration.
	Closest = "closest"
	// ErrNotFound: nothing matched the name, route or member.
	ErrNotFound = "error_not_found"
	// ErrAmbiguous: several symbols matched and none was answered.
	ErrAmbiguous = "error_ambiguous"
	// ErrNoPath: shortest_path found no path.
	ErrNoPath = "error_no_path"
	// ErrArgs: a required argument was missing or invalid.
	ErrArgs = "error_args"
	// ErrOther is any other failure (index missing, store error).
	ErrOther = "error_other"
)

// IsError reports whether outcome is one of the error outcomes.
func IsError(outcome string) bool { return strings.HasPrefix(outcome, "error_") }

// Size buckets, by characters returned to the agent.
var sizeBuckets = []struct {
	max  int
	name string
}{
	{1 << 10, "<1k"},
	{4 << 10, "1k-4k"},
	{16 << 10, "4k-16k"},
	{64 << 10, "16k-64k"},
}

// SizeBucket names the bucket for a result of chars characters.
func SizeBucket(chars int) string {
	for _, b := range sizeBuckets {
		if chars < b.max {
			return b.name
		}
	}
	return ">=64k"
}

// SizeBucketNames lists the buckets, smallest first.
func SizeBucketNames() []string {
	out := make([]string, 0, len(sizeBuckets)+1)
	for _, b := range sizeBuckets {
		out = append(out, b.name)
	}
	return append(out, ">=64k")
}

// FollowWindow is how soon the next Synapse call must come after an error
// to count as the agent's follow-up to it.
const FollowWindow = 5 * time.Minute

// File is usage.json.
type File struct {
	Format string `json:"format"`
	// Since and Updated are the first and last days counted (UTC,
	// YYYY-MM-DD).
	Since   string `json:"since,omitempty"`
	Updated string `json:"updated,omitempty"`
	// Sessions counts MCP server starts that made at least one call.
	Sessions int                    `json:"sessions"`
	Tools    map[string]*ToolCounts `json:"tools"`
}

// ToolCounts are one tool's counters.
type ToolCounts struct {
	Calls int `json:"calls"`
	// Outcomes counts calls by outcome (OK, Empty, Picked, ErrNotFound...).
	Outcomes map[string]int `json:"outcomes,omitempty"`
	// Sizes counts answers by characters returned (SizeBucket).
	Sizes map[string]int `json:"sizes,omitempty"`
	// AfterError says what the next Synapse call within FollowWindow was
	// after this tool failed. Errors with neither had no Synapse call in
	// the window: the agent used another tool, or stopped.
	AfterError FollowUp `json:"after_error"`
}

// FollowUp counts the next Synapse call after an error.
type FollowUp struct {
	// SameTool: the agent called the tool that failed again;
	// SameToolOK of those did not fail.
	SameTool   int `json:"same_tool"`
	SameToolOK int `json:"same_tool_ok"`
	// OtherTool: the agent called another Synapse tool (often search_graph).
	OtherTool int `json:"other_tool"`
}

// Errors returns the number of failed calls.
func (t *ToolCounts) Errors() int {
	n := 0
	for k, v := range t.Outcomes {
		if IsError(k) {
			n += v
		}
	}
	return n
}

// ToolNames returns the counted tools, sorted.
func (f *File) ToolNames() []string {
	out := make([]string, 0, len(f.Tools))
	for n := range f.Tools {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

func (f *File) tool(name string) *ToolCounts {
	if f.Tools == nil {
		f.Tools = map[string]*ToolCounts{}
	}
	t := f.Tools[name]
	if t == nil {
		t = &ToolCounts{}
		f.Tools[name] = t
	}
	return t
}

func addMap(dst *map[string]int, src map[string]int) {
	if len(src) == 0 {
		return
	}
	if *dst == nil {
		*dst = map[string]int{}
	}
	for k, v := range src {
		(*dst)[k] += v
	}
}

// Add adds o's counts to f.
func (f *File) Add(o *File) {
	if o == nil {
		return
	}
	f.Format = Format
	if o.Since != "" && (f.Since == "" || o.Since < f.Since) {
		f.Since = o.Since
	}
	if o.Updated > f.Updated {
		f.Updated = o.Updated
	}
	f.Sessions += o.Sessions
	for name, oc := range o.Tools {
		if oc == nil {
			continue
		}
		t := f.tool(name)
		t.Calls += oc.Calls
		addMap(&t.Outcomes, oc.Outcomes)
		addMap(&t.Sizes, oc.Sizes)
		t.AfterError.SameTool += oc.AfterError.SameTool
		t.AfterError.SameToolOK += oc.AfterError.SameToolOK
		t.AfterError.OtherTool += oc.AfterError.OtherTool
	}
}

// Empty reports whether f counts no call.
func (f *File) Empty() bool {
	for _, t := range f.Tools {
		if t != nil && t.Calls > 0 {
			return false
		}
	}
	return true
}

// Load reads a usage file. A missing file is (nil, nil).
func Load(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("usage: %s: %w", path, err)
	}
	if f.Format != "" && f.Format != Format {
		return nil, fmt.Errorf("usage: %s: format %q, want %q", path, f.Format, Format)
	}
	return &f, nil
}

// Disabled reports whether the environment turns the counters off.
func Disabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvVar))) {
	case "off", "0", "false", "no":
		return true
	}
	return false
}

// Recorder counts the calls of one MCP server process and adds them to
// usage.json after each call. It is safe for concurrent use. A nil
// Recorder records nothing.
type Recorder struct {
	path string
	now  func() time.Time

	mu      sync.Mutex
	pending File // counts not yet written
	started bool // the session was counted
	lastErr *errMark
	// failed is set after a write fails, so the server warns once.
	failed bool
	// Warn, if set, is called once when the file cannot be written.
	Warn func(error)
}

type errMark struct {
	tool string
	at   time.Time
}

// NewRecorder returns a recorder that writes <dataDir>/usage.json, or nil
// when the counters are turned off (Disabled) or dataDir is empty.
func NewRecorder(dataDir string) *Recorder {
	if dataDir == "" || Disabled() {
		return nil
	}
	return &Recorder{path: filepath.Join(dataDir, FileName), now: time.Now}
}

// Path returns the file the recorder writes.
func (r *Recorder) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

// Record counts one call of tool with outcome, which returned chars
// characters, and writes the counts.
func (r *Recorder) Record(tool, outcome string, chars int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	day := now.UTC().Format("2006-01-02")
	p := &r.pending
	p.Format = Format
	if p.Since == "" {
		p.Since = day
	}
	p.Updated = day
	if !r.started {
		r.started = true
		p.Sessions++
	}
	if m := r.lastErr; m != nil {
		if now.Sub(m.at) <= FollowWindow {
			fu := &p.tool(m.tool).AfterError
			if m.tool == tool {
				fu.SameTool++
				if !IsError(outcome) {
					fu.SameToolOK++
				}
			} else {
				fu.OtherTool++
			}
		}
		r.lastErr = nil
	}
	t := p.tool(tool)
	t.Calls++
	addMap(&t.Outcomes, map[string]int{outcome: 1})
	if !IsError(outcome) {
		addMap(&t.Sizes, map[string]int{SizeBucket(chars): 1})
	}
	if IsError(outcome) {
		r.lastErr = &errMark{tool: tool, at: now}
	}
	if err := r.flushLocked(); err != nil && !r.failed {
		r.failed = true
		if r.Warn != nil {
			r.Warn(err)
		}
	}
}

// flushLocked adds the pending counts to the file. On failure the counts
// stay pending for the next call.
func (r *Recorder) flushLocked() error {
	if r.pending.Empty() && r.pending.Sessions == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	unlock, err := lockFile(r.path+".lock", r.now)
	if err != nil {
		return err
	}
	defer unlock()
	cur, err := Load(r.path)
	if err != nil {
		// A damaged file is replaced rather than blocking counts forever.
		cur = nil
	}
	merged := &File{Format: Format}
	merged.Add(cur)
	merged.Add(&r.pending)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // keep "<1k" readable
	enc.SetIndent("", "  ")
	if err := enc.Encode(merged); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(r.path), ".usage-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), r.path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	r.pending = File{}
	return nil
}

// staleLock is how old a lock file must be before another process breaks
// it (its owner died between create and remove).
const staleLock = 10 * time.Second

// lockFile takes an exclusive lock between processes (two agents, or an
// agent and `synapse feedback usage --reset`) by creating path. It waits up
// to one second.
func lockFile(path string, now func() time.Time) (func(), error) {
	deadline := time.Now().Add(time.Second)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			f.Close()
			return func() { os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if fi, serr := os.Stat(path); serr == nil && now().Sub(fi.ModTime()) > staleLock {
			os.Remove(path)
			continue
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("usage: %s is locked", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Reset removes the counters file under dataDir.
func Reset(dataDir string) error {
	path := filepath.Join(dataDir, FileName)
	unlock, err := lockFile(path+".lock", time.Now)
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
