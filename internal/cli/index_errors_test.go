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
