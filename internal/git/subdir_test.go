package git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	synapsegit "github.com/keelwright-hq/synapse/internal/git"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// monorepo builds a git repo whose index root will be svc/api, oldest first:
//
//	init:  svc/api/a.go svc/api/b.go svc/web/x.go svc/web/y.go (4 files)
//	2 x ab: svc/api/a.go svc/api/b.go
//	3 x xy: svc/web/x.go svc/web/y.go          (outside the index root)
//	cross:  svc/api/a.go svc/web/x.go          (1 file inside: single-file)
//	wide:   a.go b.go x.go y.go README.md      (5 files: bulk at MaxFilesPerCommit=4)
//
// 8 commits; 5 touch svc/api.
func monorepo(t *testing.T) string {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git CLI not available")
	}
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	touch := func(files ...string) {
		t.Helper()
		for _, f := range files {
			p := filepath.Join(root, f)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			b, _ := os.ReadFile(p)
			if err := os.WriteFile(p, append(b, 'x'), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		run(append([]string{"add"}, files...)...)
	}
	const a, b, x, y = "svc/api/a.go", "svc/api/b.go", "svc/web/x.go", "svc/web/y.go"
	run("init", "-q", "-b", "main")
	touch(a, b, x, y)
	run("commit", "-q", "-m", "init")
	for i := 0; i < 2; i++ {
		touch(a, b)
		run("commit", "-q", "-m", "ab")
	}
	for i := 0; i < 3; i++ {
		touch(x, y)
		run("commit", "-q", "-m", "xy")
	}
	touch(a, x)
	run("commit", "-q", "-m", "cross")
	touch(a, b, x, y, "README.md")
	run("commit", "-q", "-m", "wide")
	return root
}

func TestAnalyzeReportFindsGitRootAboveSubdirectory(t *testing.T) {
	root := monorepo(t)
	idx := filepath.Join(root, "svc", "api")
	s := storeWithFiles(t, "a.go", "b.go") // paths are relative to the index root
	rep := synapsegit.AnalyzeReport(s, idx, synapsegit.Options{MaxFilesPerCommit: 4})
	if rep.Status != synapsegit.StatusOK || rep.Err != nil || rep.Degraded() != "" {
		t.Fatalf("report = %+v (err %v)", rep, rep.Err)
	}
	if rep.Subdir != "svc/api" {
		t.Fatalf("subdir = %q, want svc/api", rep.Subdir)
	}
	if want, _ := filepath.EvalSymlinks(root); rep.GitRoot != want {
		t.Fatalf("git root = %q, want %q", rep.GitRoot, want)
	}
	// init + 2 x ab are multi-file, cross is single-file inside the root,
	// wide is bulk because the whole commit touched 5 files; xy commits are outside.
	if rep.Scanned != 5 || rep.MultiFile != 3 || rep.Solo != 1 || rep.Bulk != 1 || rep.Outside != 3 || rep.Edges != 1 {
		t.Fatalf("report counts = %+v", rep)
	}
	edges, err := synapsegit.TopCoChanges(s, "a.go", 10)
	if err != nil || len(edges) != 1 || edges[0].Props[parse.PropSupport] != "3" {
		t.Fatalf("a.go co-changes = %+v, %v", edges, err)
	}
	if other := edges[0].To; edges[0].From != "file:a.go" && other != "file:a.go" || edges[0].From != "file:b.go" && other != "file:b.go" {
		t.Fatalf("edge = %+v, want a.go <-> b.go with index-root-relative ids", edges[0])
	}
	e := synapsegit.Explain(fileNode(t, s, "a.go"), 1)
	if e.Commits != 5 || e.Solo != 1 || e.Bulk != 1 {
		t.Fatalf("a.go explain = %+v", e)
	}
}

func TestWalkSubdirectoryPathsAreRelativeToIndexRoot(t *testing.T) {
	root := monorepo(t)
	commits, err := synapsegit.Walk(filepath.Join(root, "svc", "web"), synapsegit.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// wide, 3 x xy, init (cross touches one file under svc/web: single-file).
	if len(commits) != 5 {
		t.Fatalf("commits = %d, want 5: %+v", len(commits), commits)
	}
	for _, c := range commits {
		for _, p := range c.Paths {
			if p != "x.go" && p != "y.go" {
				t.Fatalf("path %q is not relative to svc/web", p)
			}
		}
	}
}

func TestAnalyzeReportSubdirectoryEdgeCases(t *testing.T) {
	root := monorepo(t)

	// A symlink to the subdirectory resolves to the same subtree.
	link := filepath.Join(t.TempDir(), "api-link")
	if err := os.Symlink(filepath.Join(root, "svc", "api"), link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	s := storeWithFiles(t, "a.go", "b.go")
	rep := synapsegit.AnalyzeReport(s, link, synapsegit.Options{})
	if rep.Status != synapsegit.StatusOK || rep.Subdir != "svc/api" || rep.Edges != 1 {
		t.Fatalf("symlinked root report = %+v (err %v)", rep, rep.Err)
	}

	// A folder with no committed files: history is read, nothing touches it.
	fresh := filepath.Join(root, "svc", "new")
	if err := os.MkdirAll(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	s = storeWithFiles(t, "n.go")
	rep = synapsegit.AnalyzeReport(s, fresh, synapsegit.Options{})
	if rep.Status != synapsegit.StatusOK || rep.Scanned != 0 || rep.Outside != 8 || rep.Edges != 0 {
		t.Fatalf("uncommitted folder report = %+v (err %v)", rep, rep.Err)
	}
	if e := synapsegit.Explain(fileNode(t, s, "n.go"), 0); !strings.Contains(strings.Join(e.Reasons, "\n"), "no commit in history touched this file") {
		t.Fatalf("uncommitted folder explain = %+v", e)
	}

	// Indexing the git root itself is unchanged: full paths, no subdir.
	s = storeWithFiles(t, "svc/api/a.go", "svc/api/b.go")
	rep = synapsegit.AnalyzeReport(s, root, synapsegit.Options{MaxFilesPerCommit: 4})
	if rep.Subdir != "" || rep.Outside != 0 || rep.Scanned != 8 || rep.Edges != 1 {
		t.Fatalf("git root report = %+v (err %v)", rep, rep.Err)
	}
	if _, err := s.GetNode(graph.NodeID("file:svc/api/a.go")); err != nil {
		t.Fatal(err)
	}
}

func TestAnalyzeReportOutsideCommitsAreBounded(t *testing.T) {
	root := monorepo(t)
	// Scan budget 1 allows 10 outside commits; the uncommitted folder sees 8,
	// so the walk is complete. Budget is per touching commit, not total.
	fresh := filepath.Join(root, "svc", "none")
	if err := os.MkdirAll(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	rep := synapsegit.AnalyzeReport(storeWithFiles(t), fresh, synapsegit.Options{MaxScanCommits: 1})
	if rep.Truncated || rep.Outside != 8 {
		t.Fatalf("report = %+v", rep)
	}
	// svc/api with budget 2: the 2 newest touching commits (wide, cross) are
	// scanned even though 3 xy commits sit between them and the older ones.
	rep = synapsegit.AnalyzeReport(storeWithFiles(t, "a.go", "b.go"), filepath.Join(root, "svc", "api"), synapsegit.Options{MaxScanCommits: 2})
	if !rep.Truncated || rep.Scanned != 2 {
		t.Fatalf("budgeted report = %+v", rep)
	}
}
