package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/cli"
)

func resetShareFlags(t *testing.T) {
	t.Helper()
	c, _, err := cli.RootCommand().Find([]string{"feedback", "share"})
	if err != nil {
		t.Fatal(err)
	}
	if fl := c.Flags().Lookup("no-open"); fl != nil {
		_ = fl.Value.Set(fl.DefValue)
		fl.Changed = false
	}
}

// coverageInto indexes the workspace-mocks web fixture and writes its
// coverage report into out.
func coverageInto(t *testing.T, out string, flags ...string) {
	t.Helper()
	root := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-mocks", "web")
	data := t.TempDir()
	runCLI(t, "--repo", "web", "--data-dir", data, "index", root)
	c, _, err := cli.RootCommand().Find([]string{"feedback", "coverage"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"names", "snippets", "out", "max-items"} {
		if fl := c.Flags().Lookup(f); fl != nil {
			_ = fl.Value.Set(fl.DefValue)
			fl.Changed = false
		}
	}
	runCLI(t, append([]string{"feedback", "coverage", "--data-dir", data, "--out", out}, append(flags, root)...)...)
}

func TestFeedbackShare(t *testing.T) {
	out := t.TempDir()
	coverageInto(t, out)
	resetShareFlags(t)
	stdout := string(runCLI(t, "feedback", "share", "--no-open", out))
	js, _ := filepath.Abs(filepath.Join(out, "synapse-feedback.json"))
	md, _ := filepath.Abs(filepath.Join(out, "synapse-feedback.md"))
	for _, want := range []string{
		"attach: " + js + "\n",
		"read first: " + md,
		"summary: Synapse ",
		"nothing is sent until you submit",
		"https://github.com/keelwright-hq/synapse/issues/new?",
		"template=feedback.yml",
	} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("share output lacks %q:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, "warning:") {
		t.Fatalf("redacted report got a warning:\n%s", stdout)
	}
}

func TestFeedbackShareWarnsOnNames(t *testing.T) {
	out := t.TempDir()
	coverageInto(t, out, "--names")
	resetShareFlags(t)
	stdout := string(runCLI(t, "feedback", "share", "--no-open", filepath.Join(out, "synapse-feedback.json")))
	if !strings.Contains(stdout, "warning: this report has real names (--names)") {
		t.Fatalf("no names warning:\n%s", stdout)
	}
}

func TestFeedbackShareMissingReport(t *testing.T) {
	resetShareFlags(t)
	_, err := runIndexCLI(t, "feedback", "share", "--no-open", filepath.Join(t.TempDir(), "synapse-feedback.json"))
	if err == nil || !strings.Contains(err.Error(), "run synapse feedback coverage first") {
		t.Fatalf("err = %v", err)
	}
}

func TestFeedbackShareRejectsOtherJSON(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	if err := os.WriteFile(p, []byte(`{"header":{"format":"other"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	resetShareFlags(t)
	_, err := runIndexCLI(t, "feedback", "share", "--no-open", p)
	if err == nil || !strings.Contains(err.Error(), "not a coverage report") {
		t.Fatalf("err = %v", err)
	}
}
