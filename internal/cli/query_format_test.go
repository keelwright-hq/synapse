package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The text formats keep every answer but write each fact once: no kind or
// path column the id already carries, no seed row, unresolved calls on one
// external: line, and affected edges written once per group.
func TestQueryTextFormatsAreCompact(t *testing.T) {
	root := t.TempDir()
	src := map[string]string{
		"a.go": "package demo\n\nfunc Alpha(xs []int) int {\n\treturn len(xs) + Beta()\n}\n\nfunc Beta() int { return 1 }\n\nfunc Gamma() int { return 2 }\n",
		"b.go": "package demo\n\nfunc Delta(xs []int) int { return len(xs) + Beta() }\n",
	}
	for name, body := range src {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data := t.TempDir()
	runCLI(t, "index", root, "--data-dir", data, "--repo", "demo")

	out := string(runCLI(t, "query", "neighborhood", "Alpha", "--data-dir", data, "--repo", "demo", "--root", root, "--external=false"))
	for _, want := range []string{
		"seed=func:a.go#Alpha L3 hits=",
		"func Alpha(xs []int) int {",
		"  d1 func:a.go#Beta L7 (out:calls)\n    func Beta() int { return 1 }\n",
		"  d2 func:b.go#Delta L3 (in:calls)\n",
		"external: len\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("neighborhood missing %q:\n%s", want, out)
		}
	}
	// d2 hits are one line: no score column and no snippet.
	for _, bad := range []string{"(seed)", " function ", "symbol:len", "Gamma", "file:a.go", "truncated=false", "[0.", "func Delta("} {
		if strings.Contains(out, bad) {
			t.Errorf("neighborhood should not print %q:\n%s", bad, out)
		}
	}

	out = string(runCLI(t, "query", "neighborhood", "Alpha", "--data-dir", data, "--repo", "demo", "--root", root, "--external=false", "--snippets"))
	if !strings.Contains(out, "func Delta(xs []int) int {") {
		t.Errorf("--snippets should print the d2 snippet:\n%s", out)
	}
	out = string(runCLI(t, "query", "neighborhood", "Alpha", "--data-dir", data, "--repo", "demo", "--root", root, "--external=false", "--snippets=false", "--explain"))
	if !strings.Contains(out, "] func:a.go#Beta L7 (out:calls)") || !strings.Contains(out, "[0.") {
		t.Errorf("--explain should keep the score column:\n%s", out)
	}

	out = string(runCLI(t, "query", "neighborhood", "Alpha", "--data-dir", data, "--repo", "demo", "--root", root, "--explain=false", "--external"))
	if !strings.Contains(out, "symbol:len") || strings.Contains(out, "external:") {
		t.Errorf("--external should list symbol:len as a hit:\n%s", out)
	}

	out = string(runCLI(t, "query", "affected", "Beta", "--data-dir", data, "--repo", "demo"))
	if !strings.Contains(out, "  a.go: [calls] Alpha L3 at L4\n") || !strings.Contains(out, "  b.go: [calls] Delta L3\n") {
		t.Errorf("affected should group by edge:\n%s", out)
	}
}
