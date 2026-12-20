package rank

import (
	"strings"
	"testing"
)

func TestFindSite(t *testing.T) {
	lines := []string{
		"void Run() {",
		"    // Save() is called below",
		"    var saved = SaveAll();",
		"    repo.Save(x);",
		"}",
	}
	if at, code := findSite(lines, 1, 5, []string{"Save"}); at != 4 || code != "repo.Save(x);" {
		t.Fatalf("Save: %d %q", at, code)
	}
	if at, _ := findSite(lines, 1, 5, []string{"Missing", "SaveAll"}); at != 3 {
		t.Fatalf("fallback token: %d", at)
	}
	// No end line: the start line only, not the rest of the file.
	if at, _ := findSite(lines, 3, 0, []string{"Save"}); at != 0 {
		t.Fatalf("no end line searched past start: %d", at)
	}
	if at, _ := findSite(lines, 4, 0, []string{"Save"}); at != 4 {
		t.Fatalf("no end line, hit on start line: %d", at)
	}
	if at, _ := findSite(lines, 1, 99, []string{"Nope"}); at != 0 {
		t.Fatalf("no match: %d", at)
	}
	long := strings.Repeat("é", 200)
	if c := clip(long, maxSiteCode); len(c) > maxSiteCode+len("…") || !strings.HasSuffix(c, "…") {
		t.Fatalf("clip: %d bytes", len(c))
	}
}
