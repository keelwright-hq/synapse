package git

import (
	"fmt"
	"strconv"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// DefaultMinSupport is the number of shared commits a file pair needs before
// it becomes a co_committed edge.
const DefaultMinSupport = 2

// History status values recorded by AnalyzeReport.
const (
	StatusOK        = "ok"
	StatusShallow   = "shallow"
	StatusNotGit    = "not_git"
	StatusNoCommits = "no_commits"
	StatusError     = "error"
)

// File-node props written by AnalyzeReport. Repo-level values are repeated on
// every file node so a query needs only the seed file's node to explain itself.
const (
	PropCommits    = "git_commits"     // non-merge commits in the window touching the file
	PropSolo       = "git_solo"        // ...that touched only this file
	PropBulk       = "git_bulk"        // ...that touched more than MaxFilesPerCommit files
	PropLowSupport = "git_low_support" // partner files sharing fewer than MinSupport commits
	PropUnindexed  = "git_unindexed"   // partner files above support that are not graph files
	PropHistory    = "git_history"     // StatusOK, StatusShallow, StatusNotGit, StatusNoCommits
	PropScanned    = "git_scanned"     // commits inspected
	PropWindow     = "git_window"      // "complete" or "truncated"
	PropMinSupport = "git_min_support" // MinSupport used
	PropMaxFiles   = "git_max_files"   // MaxFilesPerCommit used (bulk threshold)
	PropMaxCommits = "git_max_commits" // MaxCommits used (window size in multi-file commits)
)

var gitProps = []string{PropCommits, PropSolo, PropBulk, PropLowSupport, PropUnindexed,
	PropHistory, PropScanned, PropWindow, PropMinSupport, PropMaxFiles, PropMaxCommits}

// FileStats counts the commits in the scanned window that touched one path.
type FileStats struct {
	Commits int
	Solo    int
	Bulk    int
}

// WalkStats explains what a history walk read and skipped.
type WalkStats struct {
	Scanned    int
	MultiFile  int
	Solo       int
	Bulk       int
	Merges     int
	Boundary   int // shallow-clone boundary commits (parent missing, not diffed)
	Unreadable int
	Outside    int  // commits that touched only files outside the index root (subdirectory indexes)
	Truncated  bool // stopped at MaxCommits, MaxScanCommits or Since
	Shallow    bool
	PerFile    map[string]*FileStats
}

// Report summarizes one AnalyzeReport run.
type Report struct {
	Status     string `json:"status"`
	Err        error  `json:"-"`
	Scanned    int    `json:"scanned"`
	MultiFile  int    `json:"multi_file"`
	Solo       int    `json:"solo"`
	Bulk       int    `json:"bulk"`
	Merges     int    `json:"merges"`
	Boundary   int    `json:"boundary"`
	Unreadable int    `json:"unreadable"`
	Outside    int    `json:"outside_root"`
	Truncated  bool   `json:"truncated"`
	// GitRoot is the worktree root of the repository that holds the index
	// root; Subdir is the index root relative to it ("" when they match).
	GitRoot    string `json:"git_root,omitempty"`
	Subdir     string `json:"subdir,omitempty"`
	Edges      int    `json:"edges"`
	MinSupport int    `json:"min_support"`
	MaxFiles   int    `json:"max_files_per_commit"`
	MaxCommits int    `json:"max_commits"`
}

// Degraded returns a one-line description when co-change is partial or was
// skipped, or "" when history was read normally.
func (r Report) Degraded() string {
	switch r.Status {
	case StatusShallow:
		if r.MultiFile == 0 {
			return fmt.Sprintf("co-change skipped (shallow clone: %s of history, none usable); run `git fetch --unshallow` and re-index", plural(r.Scanned, "commit"))
		}
		return fmt.Sprintf("co-change partial (shallow clone: %s of history); run `git fetch --unshallow` and re-index for full history", plural(r.Scanned, "commit"))
	case StatusNotGit:
		return "co-change skipped (no git repository at or above the index root)"
	case StatusNoCommits:
		return "co-change skipped (repository has no commits)"
	case StatusError:
		return fmt.Sprintf("co-change failed (%v); co-change edges from the previous index were kept", r.Err)
	}
	return ""
}

func writeFileStats(store graph.Store, rep Report, ws WalkStats, low, unindexed map[string]int) error {
	var files []graph.Node
	if err := store.ForEachNode(func(n graph.Node) bool {
		if n.Kind == parse.KindFile {
			files = append(files, n)
		}
		return true
	}); err != nil {
		return err
	}
	window := "complete"
	if rep.Truncated {
		window = "truncated"
	}
	for _, n := range files {
		props := make(map[string]string, len(n.Props)+len(gitProps))
		for k, v := range n.Props {
			props[k] = v
		}
		fs := ws.PerFile[n.Path]
		if fs == nil {
			fs = &FileStats{}
		}
		props[PropHistory] = rep.Status
		props[PropScanned] = strconv.Itoa(rep.Scanned)
		props[PropWindow] = window
		props[PropMinSupport] = strconv.Itoa(rep.MinSupport)
		props[PropMaxFiles] = strconv.Itoa(rep.MaxFiles)
		props[PropMaxCommits] = strconv.Itoa(rep.MaxCommits)
		props[PropCommits] = strconv.Itoa(fs.Commits)
		props[PropSolo] = strconv.Itoa(fs.Solo)
		props[PropBulk] = strconv.Itoa(fs.Bulk)
		props[PropLowSupport] = strconv.Itoa(low[n.Path])
		props[PropUnindexed] = strconv.Itoa(unindexed[n.Path])
		if sameGitProps(n.Props, props) {
			continue // unchanged since the last index: skip the write
		}
		n.Props = props
		if err := store.PutNode(n); err != nil {
			return err
		}
	}
	return nil
}

// Explanation says what the last index recorded about a file's history.
type Explanation struct {
	Recorded   bool     `json:"recorded"`
	History    string   `json:"history,omitempty"`
	Scanned    int      `json:"commits_scanned"`
	Window     string   `json:"window,omitempty"`
	Commits    int      `json:"commits_touching_file"`
	Solo       int      `json:"single_file_commits"`
	Bulk       int      `json:"bulk_commits"`
	LowSupport int      `json:"partners_below_min_support"`
	Unindexed  int      `json:"partners_not_indexed"`
	MinSupport int      `json:"min_support"`
	MaxFiles   int      `json:"max_files_per_commit"`
	MaxCommits int      `json:"max_commits"`
	Reasons    []string `json:"reasons"`
}

// Explain reads the props AnalyzeReport wrote on a file node. found is the
// number of co-change neighbors the query returned; Reasons explain what was
// left out (all of them when found is 0).
func Explain(file graph.Node, found int) Explanation {
	p := file.Props
	if p == nil || p[PropHistory] == "" {
		return Explanation{Reasons: []string{"no co-change data recorded for this file; re-run `synapse index` (needs Synapse with co-change explain support)"}}
	}
	atoi := func(k string) int { v, _ := strconv.Atoi(p[k]); return v }
	e := Explanation{
		Recorded:   true,
		History:    p[PropHistory],
		Scanned:    atoi(PropScanned),
		Window:     p[PropWindow],
		Commits:    atoi(PropCommits),
		Solo:       atoi(PropSolo),
		Bulk:       atoi(PropBulk),
		LowSupport: atoi(PropLowSupport),
		Unindexed:  atoi(PropUnindexed),
		MinSupport: atoi(PropMinSupport),
		MaxFiles:   atoi(PropMaxFiles),
		MaxCommits: atoi(PropMaxCommits),
	}
	if e.MinSupport <= 0 {
		e.MinSupport = DefaultMinSupport
	}
	if e.MaxFiles <= 0 {
		e.MaxFiles = DefaultMaxFilesPerCommit
	}
	if e.MaxCommits <= 0 {
		e.MaxCommits = DefaultMaxCommits // indexes written before the window was recorded used the default
	}
	switch e.History {
	case StatusNotGit:
		e.Reasons = append(e.Reasons, "there was no git repository at or above the index root when it was indexed")
		return e
	case StatusNoCommits:
		e.Reasons = append(e.Reasons, "the repository had no commits when it was indexed")
		return e
	case StatusShallow:
		e.Reasons = append(e.Reasons, fmt.Sprintf("shallow clone with %s of history; run `git fetch --unshallow` and re-index", plural(e.Scanned, "commit")))
	}
	if e.Commits == 0 {
		if e.Window == "truncated" {
			e.Reasons = append(e.Reasons, fmt.Sprintf("no commit in the newest %s scanned touched this file; %s", plural(e.Scanned, "commit"), e.widenHint()))
		} else if e.History != StatusShallow {
			e.Reasons = append(e.Reasons, fmt.Sprintf("no commit in history touched this file (%s scanned); it may be uncommitted", plural(e.Scanned, "commit")))
		}
		return e
	}
	if e.Solo > 0 {
		e.Reasons = append(e.Reasons, fmt.Sprintf("%s of %d changed only this file (single-file commits are not counted)", plural(e.Solo, "commit"), e.Commits))
	}
	if e.Bulk > 0 {
		e.Reasons = append(e.Reasons, fmt.Sprintf("%s of %d touched more than %d files and were skipped as bulk changes", plural(e.Bulk, "commit"), e.Commits, e.MaxFiles))
	}
	if e.LowSupport > 0 {
		e.Reasons = append(e.Reasons, fmt.Sprintf("%s changed with it fewer than %d times (below minimum support)", plural(e.LowSupport, "file"), e.MinSupport))
	}
	if e.Unindexed > 0 {
		e.Reasons = append(e.Reasons, fmt.Sprintf("%s changed with it often enough but %s not in the graph (docs, config, or deleted files)", plural(e.Unindexed, "file"), isAre(e.Unindexed)))
	}
	if e.Window == "truncated" {
		e.Reasons = append(e.Reasons, fmt.Sprintf("only the newest %s were scanned; %s", plural(e.Scanned, "commit"), e.widenHint()))
	}
	return e
}

// widenHint says how large the window was and how to change it.
func (e Explanation) widenHint() string {
	return fmt.Sprintf("the window is the newest %s (widen it with `synapse index --cochange-commits N` or cochange.max_commits in synapse.yaml)",
		plural(e.MaxCommits, "multi-file commit"))
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func sameGitProps(old, next map[string]string) bool {
	if old == nil {
		return false
	}
	for _, k := range gitProps {
		if old[k] != next[k] {
			return false
		}
	}
	return true
}
