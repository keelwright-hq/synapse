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
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// cliRepo builds a repo with the git CLI, oldest first: init (b.py, c.py,
// README.md), a0 (a.py alone), 3 x bc (b.py, c.py, README.md), ac (a.py,
// c.py), 5 x a (a.py alone). 11 commits.
func cliRepo(t *testing.T) (root string, runGit func(dir string, args ...string)) {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git CLI not available")
	}
	runGit = func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command(gitBin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	root = t.TempDir()
	touch := func(files ...string) {
		t.Helper()
		for _, f := range files {
			p := filepath.Join(root, f)
			b, _ := os.ReadFile(p)
			if err := os.WriteFile(p, append(b, 'x'), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	runGit(root, "init", "-q", "-b", "main")
	touch("b.py", "c.py", "README.md")
	runGit(root, "add", ".")
	runGit(root, "commit", "-q", "-m", "init")
	touch("a.py")
	runGit(root, "add", "a.py")
	runGit(root, "commit", "-q", "-m", "a0")
	for i := 0; i < 3; i++ {
		touch("b.py", "c.py", "README.md")
		runGit(root, "commit", "-q", "-am", "bc")
	}
	touch("a.py", "c.py")
	runGit(root, "commit", "-q", "-am", "ac")
	for i := 0; i < 5; i++ {
		touch("a.py")
		runGit(root, "commit", "-q", "-am", "a")
	}
	return root, runGit
}

func storeWithFiles(t *testing.T, paths ...string) graph.Store {
	t.Helper()
	s := memory.New()
	for _, p := range paths {
		if err := s.PutNode(graph.Node{ID: graph.NodeID("file:" + p), Kind: parse.KindFile, Name: p, Path: p,
			Props: map[string]string{"keep": "1"}}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func fileNode(t *testing.T, s graph.Store, p string) graph.Node {
	t.Helper()
	n, err := s.GetNode(graph.NodeID("file:" + p))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAnalyzeReportExplainsSkippedCommits(t *testing.T) {
	root, _ := cliRepo(t)
	s := storeWithFiles(t, "a.py", "b.py", "c.py") // README.md is not a graph file
	rep := synapsegit.AnalyzeReport(s, root, synapsegit.Options{})
	if rep.Status != synapsegit.StatusOK || rep.Err != nil {
		t.Fatalf("report = %+v", rep)
	}
	if rep.Scanned != 11 || rep.Solo != 6 || rep.MultiFile != 5 || rep.Edges != 1 {
		t.Fatalf("report counts = %+v", rep)
	}
	if d := rep.Degraded(); d != "" {
		t.Fatalf("full history should not be degraded: %q", d)
	}

	a := synapsegit.Explain(fileNode(t, s, "a.py"), 0)
	if a.Commits != 7 || a.Solo != 6 || a.LowSupport != 1 {
		t.Fatalf("a.py explain = %+v", a)
	}
	joined := strings.Join(a.Reasons, "\n")
	for _, want := range []string{"6 commits of 7 changed only this file", "1 file changed with it fewer than 2 times"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("a.py reasons missing %q:\n%s", want, joined)
		}
	}
	if n := fileNode(t, s, "a.py"); n.Props["keep"] != "1" {
		t.Fatal("existing file props were dropped")
	}

	b := synapsegit.Explain(fileNode(t, s, "b.py"), 1)
	if b.Unindexed != 1 || !strings.Contains(strings.Join(b.Reasons, "\n"), "1 file changed with it often enough but is not in the graph") {
		t.Fatalf("b.py explain = %+v", b)
	}
}

func TestAnalyzeReportShallowClone(t *testing.T) {
	root, runGit := cliRepo(t)
	parent := t.TempDir()

	runGit(parent, "clone", "-q", "--depth", "1", "file://"+root, "d1")
	s1 := storeWithFiles(t, "a.py", "b.py", "c.py")
	rep := synapsegit.AnalyzeReport(s1, filepath.Join(parent, "d1"), synapsegit.Options{})
	if rep.Status != synapsegit.StatusShallow || rep.Err != nil || rep.Scanned != 1 || rep.Boundary != 1 {
		t.Fatalf("depth 1 report = %+v (err %v)", rep, rep.Err)
	}
	if d := rep.Degraded(); !strings.Contains(d, "co-change skipped (shallow clone: 1 commit of history") {
		t.Fatalf("depth 1 degraded = %q", d)
	}
	if e := synapsegit.Explain(fileNode(t, s1, "b.py"), 0); !strings.Contains(strings.Join(e.Reasons, "\n"), "shallow clone with 1 commit") {
		t.Fatalf("depth 1 explain = %+v", e)
	}

	// Depth 9 keeps the three b.py+c.py commits after the boundary, so the
	// pair survives instead of the whole analysis failing on a missing parent.
	runGit(parent, "clone", "-q", "--depth", "9", "file://"+root, "d9")
	s9 := storeWithFiles(t, "a.py", "b.py", "c.py")
	rep = synapsegit.AnalyzeReport(s9, filepath.Join(parent, "d9"), synapsegit.Options{})
	if rep.Status != synapsegit.StatusShallow || rep.Err != nil || rep.Scanned != 9 || rep.Edges != 1 {
		t.Fatalf("depth 9 report = %+v (err %v)", rep, rep.Err)
	}
	if d := rep.Degraded(); !strings.Contains(d, "co-change partial (shallow clone: 9 commits of history)") {
		t.Fatalf("depth 9 degraded = %q", d)
	}
	n, err := synapsegit.Analyze(s9, filepath.Join(parent, "d9"), synapsegit.Options{})
	if err != nil || n != 1 {
		t.Fatalf("Analyze on shallow clone = %d, %v", n, err)
	}
}

func TestAnalyzeReportNotGitAndUnrecorded(t *testing.T) {
	s := storeWithFiles(t, "a.py")
	rep := synapsegit.AnalyzeReport(s, t.TempDir(), synapsegit.Options{})
	if rep.Status != synapsegit.StatusNotGit || rep.Degraded() != "co-change skipped (no git repository at or above the index root)" {
		t.Fatalf("report = %+v", rep)
	}
	if e := synapsegit.Explain(fileNode(t, s, "a.py"), 0); !strings.Contains(e.Reasons[0], "no git repository at or above the index root") {
		t.Fatalf("explain = %+v", e)
	}
	e := synapsegit.Explain(graph.Node{ID: "file:x.py", Kind: parse.KindFile, Path: "x.py"}, 0)
	if e.Recorded || !strings.Contains(e.Reasons[0], "re-run `synapse index`") {
		t.Fatalf("unrecorded explain = %+v", e)
	}
}

type countingStore struct {
	graph.Store
	puts int
}

func (c *countingStore) PutNode(n graph.Node) error {
	c.puts++
	return c.Store.PutNode(n)
}

func TestAnalyzeReportRecordsBulkThresholdAndSkipsUnchangedWrites(t *testing.T) {
	root, _ := cliRepo(t)
	s := &countingStore{Store: storeWithFiles(t, "a.py", "b.py", "c.py")}
	opts := synapsegit.Options{MaxFilesPerCommit: 2}
	rep := synapsegit.AnalyzeReport(s, root, opts)
	if rep.Err != nil || rep.MaxFiles != 2 || rep.Bulk != 4 {
		t.Fatalf("report = %+v", rep)
	}
	b := synapsegit.Explain(fileNode(t, s, "b.py"), 0)
	if b.MaxFiles != 2 || !strings.Contains(strings.Join(b.Reasons, "\n"), "4 commits of 4 touched more than 2 files") {
		t.Fatalf("b.py explain = %+v", b)
	}
	if s.puts != 3 {
		t.Fatalf("first run wrote %d file nodes, want 3", s.puts)
	}
	s.puts = 0
	synapsegit.AnalyzeReport(s, root, opts)
	if s.puts != 0 {
		t.Fatalf("unchanged re-run wrote %d file nodes, want 0", s.puts)
	}
}

func TestAnalyzeReportRecordsCoChangeWindow(t *testing.T) {
	root, _ := cliRepo(t)
	s := storeWithFiles(t, "a.py", "b.py", "c.py")
	rep := synapsegit.AnalyzeReport(s, root, synapsegit.Options{MaxCommits: 2})
	if !rep.Truncated || rep.MaxCommits != 2 || rep.MultiFile != 2 {
		t.Fatalf("report = %+v", rep)
	}
	b := synapsegit.Explain(fileNode(t, s, "b.py"), 0)
	if b.Window != "truncated" || b.MaxCommits != 2 {
		t.Fatalf("b.py explain = %+v", b)
	}
	if joined := strings.Join(b.Reasons, "\n"); !strings.Contains(joined, "the window is the newest 2 multi-file commits") ||
		!strings.Contains(joined, "--cochange-commits") {
		t.Fatalf("b.py reasons do not name the window:\n%s", joined)
	}

	full := storeWithFiles(t, "a.py", "b.py", "c.py")
	if rep := synapsegit.AnalyzeReport(full, root, synapsegit.Options{}); rep.MaxCommits != synapsegit.DefaultMaxCommits || rep.Truncated {
		t.Fatalf("default report = %+v", rep)
	}
}
