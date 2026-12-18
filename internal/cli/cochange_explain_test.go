package cli_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/cli"
)

func runCoChangeCLI(t *testing.T, args ...string) string {
	t.Helper()
	cmd := cli.RootCommand()
	buf := new(bytes.Buffer)
	cmd.SetOut(buf)
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, buf.String())
	}
	return buf.String()
}

func TestIndexReportsDegradedCoChangeOutsideGit(t *testing.T) {
	repo := t.TempDir()
	writeTinyGoRepo(t, repo)
	t.Chdir(repo)
	clearDataDirFlag(t)

	out := runCoChangeCLI(t, "index", ".", "--repo", "sample")
	if !strings.Contains(out, "index complete:") || !strings.Contains(out, "degraded: co-change skipped (no git repository at the index root)") {
		t.Fatalf("index output:\n%s", out)
	}
	out = runCoChangeCLI(t, "query", "co-changes", "hello.go", "--repo", "sample")
	if !strings.Contains(out, "no co-change neighbors:") || !strings.Contains(out, "no git repository at the index root") {
		t.Fatalf("co-changes output:\n%s", out)
	}
}

func TestCoChangesExplainsSingleFileCommits(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git CLI not available")
	}
	repo := t.TempDir()
	writeTinyGoRepo(t, repo)
	git := func(args ...string) {
		t.Helper()
		c := exec.Command(gitBin, args...)
		c.Dir = repo
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	for i := 0; i < 3; i++ {
		f, err := os.OpenFile(filepath.Join(repo, "hello.go"), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("// edit\n")
		_ = f.Close()
		git("commit", "-q", "-am", "edit")
	}
	t.Chdir(repo)
	clearDataDirFlag(t)

	out := runCoChangeCLI(t, "index", ".", "--repo", "sample")
	if strings.Contains(out, "degraded:") {
		t.Fatalf("full history should not be degraded:\n%s", out)
	}
	out = runCoChangeCLI(t, "query", "co-changes", "hello.go", "--repo", "sample")
	if !strings.Contains(out, "4 commits of 4 changed only this file") {
		t.Fatalf("co-changes output:\n%s", out)
	}
	out = runCoChangeCLI(t, "query", "co-changes", "hello.go", "--repo", "sample", "--json", "--explain")
	if !strings.Contains(out, `"single_file_commits": 4`) || !strings.Contains(out, `"co_changes": []`) {
		t.Fatalf("co-changes --json --explain output:\n%s", out)
	}
}
