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
		"] func:a.go#Beta L7 (out:calls)",
		"external: len\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("neighborhood missing %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"(seed)", " function ", "symbol:len", "Gamma", "file:a.go", "truncated=false"} {
		if strings.Contains(out, bad) {
			t.Errorf("neighborhood should not print %q:\n%s", bad, out)
		}
	}

	out = string(runCLI(t, "query", "neighborhood", "Alpha", "--data-dir", data, "--repo", "demo", "--root", root, "--external"))
	if !strings.Contains(out, "symbol:len") || strings.Contains(out, "external:") {
		t.Errorf("--external should list symbol:len as a hit:\n%s", out)
	}

	out = string(runCLI(t, "query", "affected", "Beta", "--data-dir", data, "--repo", "demo"))
	if !strings.Contains(out, "  a.go: [calls] Alpha L3\n") || !strings.Contains(out, "  b.go: [calls] Delta L3\n") {
		t.Errorf("affected should group by edge:\n%s", out)
	}
}
