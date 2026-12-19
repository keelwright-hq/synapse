package cli_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/cli"
)

// A workspace with one broken file in one member: the error lines name the
// member as repo:path, and the per-member log line no longer says
// "index complete".
func TestWorkspaceIndexErrorsNameTheMember(t *testing.T) {
	ws := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("synapse.yaml", "version: 1\nrepos:\n  - name: alpha\n    path: alpha\n  - name: beta\n    path: beta\n")
	write("alpha/main.go", "package main\n\nfunc main() {}\n")
	write("beta/main.go", "package main\n\nfunc main() {}\n")
	write("beta/api/schema.graphql", "type Query {\n  widget(id: ID!): Widget\n\ntype Widget {\n")

	cmd := cli.RootCommand()
	stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	resetPersistentFlags(t, cmd)
	cmd.SetArgs([]string{"index", "--workspace", filepath.Join(ws, "synapse.yaml"), "--data-dir", t.TempDir()})
	err := cmd.Execute()
	if err == nil {
		t.Fatalf("want an error for the broken schema\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	if !strings.Contains(err.Error(), "across 1 repo(s): beta") {
		t.Fatalf("error should name the failed member: %v", err)
	}
	out, logs := stdout.String(), stderr.String()
	if !strings.Contains(out, "error: beta:api/schema.graphql: parse: ") {
		t.Fatalf("stdout should list the failed file as repo:path:\n%s", out)
	}
	if strings.Contains(out, "error: alpha:") {
		t.Fatalf("alpha has no errors:\n%s", out)
	}
	if !strings.Contains(logs, `msg="index parse failed" repo=beta file=beta:api/schema.graphql path=api/schema.graphql`) {
		t.Fatalf("parse failure log line should carry repo and file:\n%s", logs)
	}
	if strings.Contains(logs, `msg="index complete"`) {
		t.Fatalf("per-member log line still reads like the final summary:\n%s", logs)
	}
	for _, m := range []string{"alpha", "beta"} {
		if !strings.Contains(logs, `msg="index repo files done" repo=`+m+" ") {
			t.Fatalf("missing per-member done line for %s:\n%s", m, logs)
		}
	}
	// Exactly one summary line, and it comes after the member lines.
	if strings.Count(out, "workspace index complete:") != 1 || strings.Index(out, "error: beta:") < strings.Index(out, "workspace index complete:") {
		t.Fatalf("summary then error lines expected:\n%s", out)
	}
}

// A member whose only file fails must not stop the run: the next member is
// still indexed and the failed file is listed.
func TestWorkspaceIndexContinuesPastAllFailedMember(t *testing.T) {
	ws := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("synapse.yaml", "version: 1\nrepos:\n  - name: beta\n    path: beta\n  - name: gamma\n    path: gamma\n")
	write("beta/schema.graphql", "type Query {\n")
	write("gamma/main.go", "package main\n\nfunc main() {}\n")

	cmd := cli.RootCommand()
	stdout := new(bytes.Buffer)
	cmd.SetOut(stdout)
	cmd.SetErr(new(bytes.Buffer))
	resetPersistentFlags(t, cmd)
	cmd.SetArgs([]string{"index", "--workspace", filepath.Join(ws, "synapse.yaml"), "--data-dir", t.TempDir()})
	err := cmd.Execute()
	out := stdout.String()
	if err == nil || !strings.Contains(err.Error(), "across 1 repo(s): beta") {
		t.Fatalf("want the member-level error, got %v\n%s", err, out)
	}
	for _, want := range []string{"indexed beta: processed=0", "indexed gamma: processed=1", "workspace index complete:", "error: beta:schema.graphql: parse: "} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
}

func TestIndexAllFilesFailedListsThem(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "schema.graphql"), []byte("type Query {\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(repo)
	clearDataDirFlag(t)
	cmd := cli.RootCommand()
	stdout := new(bytes.Buffer)
	cmd.SetOut(stdout)
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs([]string{"index", ".", "--repo", "solo"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "no file indexed") {
		t.Fatalf("want an all-failed error, got %v", err)
	}
	if !strings.Contains(stdout.String(), "error: solo:schema.graphql: parse: ") {
		t.Fatalf("missing error line:\n%s", stdout)
	}
}

// Re-indexing a member whose only file now fails removes that file's earlier
// graph, and the error line says so.
func TestWorkspaceReindexSaysPreviousIndexRemoved(t *testing.T) {
	ws := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(ws, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("synapse.yaml", "version: 1\nrepos:\n  - name: beta\n    path: beta\n  - name: gamma\n    path: gamma\n")
	write("beta/schema.graphql", "type Query {\n  users: [User!]!\n}\n\ntype User {\n  id: ID!\n}\n")
	write("gamma/main.go", "package main\n\nfunc main() {}\n")
	dataDir := t.TempDir()
	run := func() (string, error) {
		cmd := cli.RootCommand()
		stdout := new(bytes.Buffer)
		cmd.SetOut(stdout)
		cmd.SetErr(new(bytes.Buffer))
		resetPersistentFlags(t, cmd)
		cmd.SetArgs([]string{"index", "--workspace", filepath.Join(ws, "synapse.yaml"), "--data-dir", dataDir})
		err := cmd.Execute()
		return stdout.String(), err
	}
	if out, err := run(); err != nil {
		t.Fatalf("first run: %v\n%s", err, out)
	}
	write("beta/schema.graphql", "type Query {\n")
	out, err := run()
	if err == nil || !strings.Contains(err.Error(), "across 1 repo(s): beta") {
		t.Fatalf("want the member-level error, got %v\n%s", err, out)
	}
	if !strings.Contains(out, "error: beta:schema.graphql: parse: ") || !strings.Contains(out, "(previous index of this file removed)") {
		t.Fatalf("error line should say the previous index was removed:\n%s", out)
	}
}
