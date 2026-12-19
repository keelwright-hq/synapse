package parse

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func TestWalkFilesUnderPrunesToIncludes(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{"a/x.go", "a/deep/y.go", "b/z.go", "c/skip.go", "top.go", "b/gen/out.go"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("gen/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var got []string
	include := []string{filepath.Join(root, "a"), filepath.Join(root, "b", "z.go"), filepath.Join(root, "b")}
	err := WalkFilesUnder(root, include, nil, func(path string, d fs.DirEntry) error {
		rel, _ := filepath.Rel(root, path)
		got = append(got, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	want := []string{"a/deep/y.go", "a/x.go", "b/z.go"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}
