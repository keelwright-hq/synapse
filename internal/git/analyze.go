// Package git correlates commit history into weighted co_committed graph edges (SYN-14).
package git

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// DefaultMaxFilesPerCommit caps the number of files in a single commit that
// contribute to pairwise co-change edges, preventing O(k^2) explosions on
// bulk formatting or initial-import commits.
const DefaultMaxFilesPerCommit = 100

// DefaultMaxCommits is the default co-change window: the newest this many
// multi-file commits are aggregated.
const DefaultMaxCommits = 500

// DefaultMaxScanCommits caps the total number of commits inspected (including
// single-file and bulk commits) so Walk remains bounded when recent history
// contains few multi-file commits.
const DefaultMaxScanCommits = 2000

var errStopWalk = errors.New("git: stop")

// ErrNoCommits is returned by Analyze when the repository has no commits yet
// (empty or unborn HEAD), so callers can warn instead of silently skipping.
var ErrNoCommits = errors.New("git: repository has no commits")

// outsideScanFactor bounds how many commits that do not touch the index root
// a walk may skip, as a multiple of the scan budget, so a subdirectory index
// in a large monorepo stays bounded.
const outsideScanFactor = 10

// scope is the git repository that holds an index root, and where the index
// root sits inside its worktree.
type scope struct {
	repo    *git.Repository
	gitRoot string // worktree root (absolute, symlinks resolved)
	prefix  string // index root relative to gitRoot, slash form; "" when they are the same
}

// errOutsideWorktree means the index root is not inside the worktree that git
// detection found (for example a symlink that leaves it).
var errOutsideWorktree = errors.New("git: index root is outside the repository worktree")

// openScope opens the git repository at indexRoot or the nearest parent that
// has one, resolving linked worktrees (whose refs live in the main
// repository's common .git directory). Bare repositories have no worktree and
// are reported as errors.
func openScope(indexRoot string) (scope, error) {
	// Resolve symlinks first: go-git walks up the path as written, so a
	// symlink to a subdirectory would otherwise never reach its .git.
	idx, err := realPath(indexRoot)
	if err != nil {
		return scope{}, err
	}
	r, err := git.PlainOpenWithOptions(idx, &git.PlainOpenOptions{DetectDotGit: true, EnableDotGitCommonDir: true})
	if err != nil {
		return scope{}, err
	}
	wt, err := r.Worktree()
	if err != nil {
		return scope{}, err
	}
	gitRoot, err := realPath(wt.Filesystem.Root())
	if err != nil {
		return scope{}, err
	}
	rel, err := filepath.Rel(gitRoot, idx)
	if err != nil {
		return scope{}, err
	}
	rel = filepath.ToSlash(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return scope{}, errOutsideWorktree
	}
	if rel == "." {
		rel = ""
	}
	return scope{repo: r, gitRoot: gitRoot, prefix: rel}, nil
}

func realPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// Options configure history walking and co-change aggregation.
type Options struct {
	// MaxCommits caps the number of qualifying multi-file commits returned (default: DefaultMaxCommits).
	MaxCommits int
	// MaxScanCommits caps total commits inspected before stopping (default: max(4*MaxCommits, 2000)).
	MaxScanCommits int
	// MaxFilesPerCommit skips commits touching more than this many files (default: 100).
	MaxFilesPerCommit int
	Since             time.Time
	MinSupport        int
	// HalfLifeDays controls recency decay (weight *= 0.5^(ageDays/HalfLifeDays)).
	HalfLifeDays float64
}

// CommitFiles is one commit's touched paths (repo-relative slash paths).
type CommitFiles struct {
	Hash  string
	When  time.Time
	Paths []string
}

// Pair is an aggregated co-change between two file paths.
type Pair struct {
	A, B     string
	Support  int
	Weight   float64
	LastHash string
}

// Walk returns commit file sets via go-git (no git CLI). When repoRoot is a
// subdirectory of a git worktree, only commits touching it are returned, with
// paths relative to repoRoot.
func Walk(repoRoot string, opts Options) ([]CommitFiles, error) {
	sc, err := openScope(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("git walk: %w", err)
	}
	out, _, err := walk(sc, opts)
	return out, err
}

// walk is Walk plus the counts that explain what was skipped and why. In a
// shallow clone it stops at the shallow boundary instead of failing on the
// missing parent objects, so co-change uses the history that is present.
// With a non-empty sc.prefix, commits that do not touch the prefix subtree are
// skipped (counted in Outside) and do not use the scan budget.
func walk(sc scope, opts Options) ([]CommitFiles, WalkStats, error) {
	st := WalkStats{PerFile: map[string]*FileStats{}}
	if opts.MaxCommits <= 0 {
		opts.MaxCommits = DefaultMaxCommits
	}
	maxScan := opts.MaxScanCommits
	if maxScan <= 0 {
		maxScan = opts.MaxCommits * 4
		if maxScan < DefaultMaxScanCommits {
			maxScan = DefaultMaxScanCommits
		}
	}
	maxFiles := opts.MaxFilesPerCommit
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFilesPerCommit
	}
	r := sc.repo
	head, err := r.Head()
	if err != nil {
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			return nil, st, nil
		}
		return nil, st, fmt.Errorf("git log: %w", err)
	}
	headCommit, err := r.CommitObject(head.Hash())
	if err != nil {
		return nil, st, fmt.Errorf("git log: %w", err)
	}
	// Parents of shallow commits are not in the object store. Mark them seen so
	// the walk ends at the boundary instead of failing with "object not found".
	boundary := map[plumbing.Hash]bool{}
	var ignore []plumbing.Hash
	if shallow, err := r.Storer.Shallow(); err == nil && len(shallow) > 0 {
		st.Shallow = true
		for _, h := range shallow {
			boundary[h] = true
			if c, err := r.CommitObject(h); err == nil {
				ignore = append(ignore, c.ParentHashes...)
			}
		}
	}
	iter := object.NewCommitIterCTime(headCommit, nil, ignore)
	defer iter.Close()

	var out []CommitFiles
	err = iter.ForEach(func(c *object.Commit) error {
		if !opts.Since.IsZero() && c.Committer.When.Before(opts.Since) {
			st.Truncated = true
			return errStopWalk
		}
		if st.Scanned >= maxScan || st.Outside >= maxScan*outsideScanFactor {
			st.Truncated = true
			return errStopWalk
		}
		// Merge commits replay changes already counted on the merged branch's
		// own commits; counting them too would double co-change support.
		if c.NumParents() > 1 {
			st.Scanned++
			st.Merges++
			return nil
		}
		// A shallow boundary commit has no parent to diff against; diffing it
		// against the empty tree would make one bogus all-files commit.
		if boundary[c.Hash] && c.NumParents() > 0 {
			st.Scanned++
			st.Boundary++
			return nil
		}
		names, total, err := changedPaths(c, sc.prefix)
		if err != nil {
			// Empty trees / unreadable diffs — counted, otherwise skipped.
			st.Scanned++
			st.Unreadable++
			return nil
		}
		if len(names) == 0 && sc.prefix != "" {
			// Touches only files outside the index root.
			st.Outside++
			return nil
		}
		st.Scanned++
		paths := make([]string, 0, len(names))
		seen := map[string]struct{}{}
		for _, name := range names {
			p := filepath.ToSlash(name)
			if p == "" {
				continue
			}
			if _, ok := seen[p]; ok {
				continue
			}
			seen[p] = struct{}{}
			paths = append(paths, p)
		}
		if len(paths) == 0 {
			return nil
		}
		kind := commitMulti
		switch {
		case len(paths) == 1:
			kind = commitSolo
			st.Solo++
		case len(paths) > maxFiles || total > maxFiles:
			// A repo-wide change (formatting, renames) stays bulk even when
			// only a few of its files are under the index root.
			kind = commitBulk
			st.Bulk++
		default:
			st.MultiFile++
		}
		for _, p := range paths {
			fs := st.PerFile[p]
			if fs == nil {
				fs = &FileStats{}
				st.PerFile[p] = fs
			}
			fs.Commits++
			switch kind {
			case commitSolo:
				fs.Solo++
			case commitBulk:
				fs.Bulk++
			}
		}
		if kind != commitMulti {
			return nil
		}
		sort.Strings(paths)
		out = append(out, CommitFiles{
			Hash:  c.Hash.String(),
			When:  c.Committer.When,
			Paths: paths,
		})
		if len(out) >= opts.MaxCommits {
			st.Truncated = true
			return errStopWalk
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStopWalk) {
		return nil, st, err
	}
	return out, st, nil
}

type commitKind int

const (
	commitMulti commitKind = iota
	commitSolo
	commitBulk
)

// Aggregate builds pairwise co-change weights with recency decay and min-support.
func Aggregate(commits []CommitFiles, opts Options) []Pair {
	out, _ := aggregate(commits, opts)
	return out
}

// aggregate is Aggregate plus, per path, how many partner files were dropped
// for sharing fewer than MinSupport commits with it.
func aggregate(commits []CommitFiles, opts Options) ([]Pair, map[string]int) {
	if opts.MinSupport <= 0 {
		opts.MinSupport = DefaultMinSupport
	}
	if opts.HalfLifeDays <= 0 {
		opts.HalfLifeDays = 90
	}
	maxFiles := opts.MaxFilesPerCommit
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFilesPerCommit
	}
	now := time.Now()
	type acc struct {
		support  int
		weight   float64
		lastHash string
		lastWhen time.Time
	}
	pairs := map[string]*acc{}
	keyOf := func(a, b string) string {
		if a > b {
			a, b = b, a
		}
		return a + "\x00" + b
	}
	for _, c := range commits {
		if len(c.Paths) < 2 || len(c.Paths) > maxFiles {
			continue
		}
		ageDays := now.Sub(c.When).Hours() / 24
		if ageDays < 0 {
			ageDays = 0
		}
		decay := math.Pow(0.5, ageDays/opts.HalfLifeDays)
		for i := 0; i < len(c.Paths); i++ {
			for j := i + 1; j < len(c.Paths); j++ {
				k := keyOf(c.Paths[i], c.Paths[j])
				a := pairs[k]
				if a == nil {
					a = &acc{}
					pairs[k] = a
				}
				a.support++
				a.weight += decay
				if c.When.After(a.lastWhen) {
					a.lastWhen = c.When
					a.lastHash = c.Hash
				}
			}
		}
	}
	out := make([]Pair, 0, len(pairs))
	low := map[string]int{}
	for k, a := range pairs {
		parts := strings.SplitN(k, "\x00", 2)
		if a.support < opts.MinSupport {
			low[parts[0]]++
			low[parts[1]]++
			continue
		}
		out = append(out, Pair{
			A: parts[0], B: parts[1],
			Support: a.support, Weight: a.weight, LastHash: a.lastHash,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Weight != out[j].Weight {
			return out[i].Weight > out[j].Weight
		}
		return out[i].A+out[i].B < out[j].A+out[j].B
	})
	return out, low
}

// Analyze walks history and upserts co_committed edges between existing file nodes.
// Soft-skips when repoRoot is not a git repository. Writes to the member store only.
func Analyze(store graph.Store, repoRoot string, opts Options) (int, error) {
	rep := AnalyzeReport(store, repoRoot, opts)
	switch rep.Status {
	case StatusNoCommits:
		return 0, ErrNoCommits
	case StatusError:
		return 0, rep.Err
	}
	return rep.Edges, nil
}

// AnalyzeReport is Analyze with a report of what history was read and what was
// skipped. It also records per-file counts on file nodes (see Explain), so a
// later empty co-change query can say why it is empty.
func AnalyzeReport(store graph.Store, repoRoot string, opts Options) Report {
	if opts.MinSupport <= 0 {
		opts.MinSupport = DefaultMinSupport
	}
	if opts.MaxFilesPerCommit <= 0 {
		opts.MaxFilesPerCommit = DefaultMaxFilesPerCommit
	}
	if opts.MaxCommits <= 0 {
		opts.MaxCommits = DefaultMaxCommits
	}
	rep := Report{Status: StatusOK, MinSupport: opts.MinSupport, MaxFiles: opts.MaxFilesPerCommit, MaxCommits: opts.MaxCommits}
	sc, err := openScope(repoRoot)
	if err != nil {
		rep.Status = StatusNotGit
		rep.Err = writeFileStats(store, rep, WalkStats{}, nil, nil)
		if rep.Err != nil {
			rep.Status = StatusError
		}
		return rep
	}
	rep.GitRoot, rep.Subdir = sc.gitRoot, sc.prefix
	if _, err := sc.repo.Head(); errors.Is(err, plumbing.ErrReferenceNotFound) {
		rep.Status = StatusNoCommits
		if err := writeFileStats(store, rep, WalkStats{}, nil, nil); err != nil {
			rep.Status, rep.Err = StatusError, err
		}
		return rep
	}
	commits, ws, err := walk(sc, opts)
	if err != nil {
		rep.Status, rep.Err = StatusError, err
		return rep
	}
	rep.Scanned, rep.MultiFile, rep.Solo, rep.Bulk = ws.Scanned, ws.MultiFile, ws.Solo, ws.Bulk
	rep.Merges, rep.Boundary, rep.Truncated = ws.Merges, ws.Boundary, ws.Truncated
	rep.Unreadable, rep.Outside = ws.Unreadable, ws.Outside
	if ws.Shallow {
		rep.Status = StatusShallow
	}
	if err := clearCoCommittedEdges(store); err != nil {
		rep.Status, rep.Err = StatusError, err
		return rep
	}
	pairs, low := aggregate(commits, opts)
	unindexed := map[string]int{}
	for _, p := range pairs {
		fromID := graph.NodeID("file:" + p.A)
		toID := graph.NodeID("file:" + p.B)
		_, errA := store.GetNode(fromID)
		_, errB := store.GetNode(toID)
		if errA != nil || errB != nil {
			// The partner is not a graph file (docs, config, deleted path).
			if errA == nil {
				unindexed[p.A]++
			}
			if errB == nil {
				unindexed[p.B]++
			}
			continue
		}
		edge := graph.Edge{
			From: fromID,
			To:   toID,
			Type: parse.EdgeCoCommitted,
			Props: map[string]string{
				parse.PropProvenance: parse.ProvenanceHistorical,
				parse.PropWeight:     strconv.FormatFloat(p.Weight, 'f', 4, 64),
				parse.PropSupport:    strconv.Itoa(p.Support),
				"last_commit":        p.LastHash,
			},
		}
		if err := store.PutEdge(edge); err != nil {
			rep.Status, rep.Err = StatusError, err
			return rep
		}
		rep.Edges++
	}
	if err := writeFileStats(store, rep, ws, low, unindexed); err != nil {
		rep.Status, rep.Err = StatusError, err
	}
	return rep
}

func clearCoCommittedEdges(s graph.Store) error {
	var ids []graph.NodeID
	err := s.ForEachNode(func(n graph.Node) bool {
		if n.Kind == parse.KindFile {
			ids = append(ids, n.ID)
		}
		return true
	})
	if err != nil {
		return err
	}
	for _, id := range ids {
		edges, err := s.OutEdges(id, parse.EdgeCoCommitted)
		if err != nil {
			return err
		}
		for _, e := range edges {
			if err := s.DeleteEdge(e.From, e.To, e.Type); err != nil && err != graph.ErrNotFound {
				return err
			}
		}
	}
	return nil
}

// TopCoChanges returns co_committed neighbors for a file path or file node id, sorted by weight.
func TopCoChanges(store graph.Store, pathOrID string, limit int) ([]graph.Edge, error) {
	if limit <= 0 {
		limit = 20
	}
	id := graph.NodeID(pathOrID)
	if !strings.HasPrefix(pathOrID, "file:") {
		id = graph.NodeID("file:" + filepath.ToSlash(pathOrID))
	}
	out, err := store.OutEdges(id, parse.EdgeCoCommitted)
	if err != nil {
		return nil, err
	}
	in, err := store.InEdges(id, parse.EdgeCoCommitted)
	if err != nil {
		return nil, err
	}
	all := append(out, in...)
	sort.Slice(all, func(i, j int) bool {
		wi, _ := strconv.ParseFloat(all[i].Props[parse.PropWeight], 64)
		wj, _ := strconv.ParseFloat(all[j].Props[parse.PropWeight], 64)
		return wi > wj
	})
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// changedPaths lists the files a commit touched by diffing its tree against its
// parent's (or the empty tree for a root commit). It compares tree entries only;
// unlike Commit.Stats it never computes line-level patches, which made commits
// touching thousands of files cost seconds each before the size cap applied.
//
// With a non-empty prefix it diffs only that subtree and returns paths relative
// to it; total is then the number of files the whole commit touched (computed
// only when the subtree changed). With an empty prefix total == len(paths).
func changedPaths(c *object.Commit, prefix string) (paths []string, total int, err error) {
	tree, err := c.Tree()
	if err != nil {
		return nil, 0, err
	}
	var parentTree *object.Tree
	if c.NumParents() > 0 {
		parent, err := c.Parent(0)
		if err != nil {
			return nil, 0, err
		}
		if parentTree, err = parent.Tree(); err != nil {
			return nil, 0, err
		}
	}
	if prefix == "" {
		names, err := diffNames(parentTree, tree)
		return names, len(names), err
	}
	sub, err := subtree(tree, prefix)
	if err != nil {
		return nil, 0, err
	}
	parentSub, err := subtree(parentTree, prefix)
	if err != nil {
		return nil, 0, err
	}
	if sub == nil && parentSub == nil {
		return nil, 0, nil
	}
	if sub != nil && parentSub != nil && sub.Hash == parentSub.Hash {
		return nil, 0, nil
	}
	paths, err = diffNames(parentSub, sub)
	if err != nil || len(paths) == 0 {
		return nil, 0, err
	}
	all, err := diffNames(parentTree, tree)
	if err != nil {
		return nil, 0, err
	}
	return paths, len(all), nil
}

// subtree returns the tree at dir inside t, or nil when t is nil or has no
// such directory (the index root did not exist yet at that commit).
func subtree(t *object.Tree, dir string) (*object.Tree, error) {
	if t == nil {
		return nil, nil
	}
	st, err := t.Tree(dir)
	if errors.Is(err, object.ErrDirectoryNotFound) || errors.Is(err, object.ErrEntryNotFound) {
		return nil, nil
	}
	return st, err
}

func diffNames(from, to *object.Tree) ([]string, error) {
	changes, err := object.DiffTree(from, to)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(changes))
	for _, ch := range changes {
		name := ch.To.Name
		if name == "" {
			name = ch.From.Name // deletion
		}
		out = append(out, name)
	}
	return out, nil
}
