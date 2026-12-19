package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/cli"
)

// writeFile creates parent folders and writes body to root/rel.
func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeTwoServiceRepo builds a synthetic repo: services/api calls a Go
// function in services/worker; tools/ must stay out of a two-path index.
func writeTwoServiceRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "mono")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, repo, "go.mod", "module example.com/mono\n\ngo 1.22\n")
	writeFile(t, repo, "services/api/handler.go", `package api

import "example.com/mono/services/worker"

func HandleOrder() {
	worker.ProcessOrder()
}
`)
	writeFile(t, repo, "services/worker/process.go", `package worker

func ProcessOrder() {}
`)
	writeFile(t, repo, "tools/gen.go", `package tools

func Generate() {}
`)
	return repo
}

func runIndexCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	clearDataDirFlag(t)
	cmd := cli.RootCommand()
	for _, sub := range [][]string{{"query", "affected"}, {"query", "neighborhood"}} {
		if c, _, err := cmd.Find(sub); err == nil {
			_ = c.Flags().Set("json", "false")
			_ = c.Flags().Set("root", ".")
			_ = c.Flags().Set("repo", "")
			_ = c.Flags().Set("consumers-of", "")
			_ = c.Flags().Set("calls-from", "")
			_ = c.Flags().Set("endpoint", "")
		}
	}
	buf := new(bytes.Buffer)
	cmd.SetOut(buf)
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs(args)
	err := cmd.Execute()
	return buf.String(), err
}

func TestIndexSeveralPathsBuildsOneGraph(t *testing.T) {
	repo := writeTwoServiceRepo(t)
	t.Chdir(repo)

	out, err := runIndexCLI(t, "index", "services/api", "services/worker")
	if err != nil {
		t.Fatalf("index two paths: %v\n%s", err, out)
	}
	if !strings.Contains(out, "data-dir="+filepath.Join(repo, ".synapse")) || !strings.Contains(out, "repo=mono") {
		t.Fatalf("want data-dir at the git root and repo=mono, got:\n%s", out)
	}
	if !strings.Contains(out, "graph root: "+repo) {
		t.Fatalf("want graph root line, got:\n%s", out)
	}
	if !strings.Contains(out, "processed=2 ") {
		t.Fatalf("want exactly the 2 files under the two paths, got:\n%s", out)
	}

	// The call from api into worker resolves inside the one graph, with
	// repo-relative paths.
	q, err := runIndexCLI(t, "query", "affected", "ProcessOrder")
	if err != nil {
		t.Fatalf("query affected: %v\n%s", err, q)
	}
	if !strings.Contains(q, "services/api/handler.go") || !strings.Contains(q, "HandleOrder") {
		t.Fatalf("want HandleOrder in services/api/handler.go to call ProcessOrder, got:\n%s", q)
	}
	q, _ = runIndexCLI(t, "query", "neighborhood", "Generate")
	if strings.Contains(q, "tools/gen.go") {
		t.Fatalf("tools/ was not named and must not be indexed, got:\n%s", q)
	}
}

func TestIndexSeveralPathsDropsPathRemovedLater(t *testing.T) {
	repo := writeTwoServiceRepo(t)
	t.Chdir(repo)

	if out, err := runIndexCLI(t, "index", "services/api", "services/worker", "tools"); err != nil {
		t.Fatalf("index three paths: %v\n%s", err, out)
	}
	out, err := runIndexCLI(t, "index", "services/api", "services/worker")
	if err != nil {
		t.Fatalf("re-index two paths: %v\n%s", err, out)
	}
	if !strings.Contains(out, "skipped=2 deleted=1 ") {
		t.Fatalf("want 2 unchanged files and tools/gen.go deleted, got:\n%s", out)
	}
}

func TestIndexSeveralPathsKeepsGitignoreAndNamedPaths(t *testing.T) {
	repo := writeTwoServiceRepo(t)
	// Root .gitignore drops generated code everywhere, including inside a
	// named path, but a path the user names itself is never dropped.
	writeFile(t, repo, ".gitignore", "gen/\nservices/worker/\n")
	writeFile(t, repo, "services/api/gen/out.go", "package gen\n\nfunc Out() {}\n")
	t.Chdir(repo)

	out, err := runIndexCLI(t, "index", "services/api", "services/worker")
	if err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	if !strings.Contains(out, "processed=2 ") {
		t.Fatalf("want handler.go and process.go only (gen/ ignored, named worker kept), got:\n%s", out)
	}
}

func TestIndexSeveralPathsWithoutGitUsesCommonFolder(t *testing.T) {
	base := t.TempDir()
	writeFile(t, base, "proj/a/a.go", "package a\n\nfunc A() {}\n")
	writeFile(t, base, "proj/b/b.go", "package b\n\nfunc B() {}\n")
	t.Chdir(base)

	out, err := runIndexCLI(t, "index", "proj/a", "proj/b/")
	if err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}
	want := filepath.Join(base, "proj")
	if !strings.Contains(out, "data-dir="+filepath.Join(want, ".synapse")) || !strings.Contains(out, "repo=proj") {
		t.Fatalf("want root %s, got:\n%s", want, out)
	}
}

func TestIndexSeveralPathsErrors(t *testing.T) {
	repo := writeTwoServiceRepo(t)
	t.Chdir(repo)

	if out, err := runIndexCLI(t, "index", "services/api", "services/missing"); err == nil || !strings.Contains(err.Error(), "services/missing") {
		t.Fatalf("want error naming the missing path, got %v\n%s", err, out)
	}
	if out, err := runIndexCLI(t, "index", repo, string(filepath.Separator)); err == nil || !strings.Contains(err.Error(), "--workspace") {
		t.Fatalf("want error pointing at --workspace when paths share only the filesystem root, got %v\n%s", err, out)
	}
	ws := filepath.Join(repo, "synapse.yaml")
	writeFile(t, repo, "synapse.yaml", "repos:\n  - name: api\n    path: services/api\n")
	if out, err := runIndexCLI(t, "index", "--workspace", ws, "services/api", "services/worker"); err == nil || !strings.Contains(err.Error(), "--workspace") {
		t.Fatalf("want paths refused with --workspace, got %v\n%s", err, out)
	}
}
