package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/keelwright-hq/synapse/internal/cli"
)

// coChangeJSON is the object `query co-changes --json` prints.
type coChangeJSON struct {
	CoChanges []struct {
		Path    string `json:"path"`
		Support int    `json:"support"`
	} `json:"co_changes"`
	Explain *struct {
		Window     string   `json:"window"`
		Scanned    int      `json:"commits_scanned"`
		MaxCommits int      `json:"max_commits"`
		Reasons    []string `json:"reasons"`
	} `json:"explain"`
}

func parseCoChangeJSON(t *testing.T, out string) coChangeJSON {
	t.Helper()
	var v coChangeJSON
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("co-changes --json is not the object form: %v\n%s", err, out)
	}
	if v.Explain == nil {
		t.Fatalf("co-changes --json has no explain:\n%s", out)
	}
	return v
}

func resetCoChangeFlags(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		root := cli.RootCommand()
		for _, path := range [][]string{{"index"}, {"query", "co-changes"}} {
			c, _, err := root.Find(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"cochange-commits", "json", "explain"} {
				if f := c.Flags().Lookup(name); f != nil {
					_ = f.Value.Set(f.DefValue)
					f.Changed = false
				}
			}
		}
	})
}

// writePairedHistory makes old commits that change a.go and b.go together,
// then newer commits that change c.go and d.go together: the shape of a file
// pair whose history falls outside a small co-change window.
func writePairedHistory(t *testing.T, repo string, oldPairs, newPairs int) {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git CLI not available")
	}
	for _, f := range []string{"a", "b", "c", "d"} {
		body := fmt.Sprintf("package sample\n\nfunc %s() {}\n", f)
		if err := os.WriteFile(filepath.Join(repo, f+".go"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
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
	appendTo := func(name string, i int) {
		f, err := os.OpenFile(filepath.Join(repo, name), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(f, "// edit %d\n", i)
		_ = f.Close()
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "init")
	for i := 0; i < oldPairs; i++ {
		appendTo("a.go", i)
		appendTo("b.go", i)
		git("commit", "-q", "-am", "pair a b")
	}
	for i := 0; i < newPairs; i++ {
		appendTo("c.go", i)
		appendTo("d.go", i)
		git("commit", "-q", "-am", "pair c d")
	}
}

// The tester's repro, scaled down: a.go and b.go changed together only in
// old commits. With a 10-commit window plain --json still says why nothing
// came back; widening the window finds the pair.
func TestCoChangesJSONExplainsWindowAndFlagWidensIt(t *testing.T) {
	repo := t.TempDir()
	writePairedHistory(t, repo, 5, 20)
	t.Chdir(repo)
	clearDataDirFlag(t)
	resetCoChangeFlags(t)

	runCoChangeCLI(t, "index", ".", "--repo", "sample", "--cochange-commits", "10")
	v := parseCoChangeJSON(t, runCoChangeCLI(t, "query", "co-changes", "a.go", "--repo", "sample", "--json"))
	if len(v.CoChanges) != 0 {
		t.Fatalf("a.go should have no partners in a 10-commit window: %+v", v.CoChanges)
	}
	if v.Explain.Window != "truncated" || v.Explain.MaxCommits != 10 || len(v.Explain.Reasons) == 0 {
		t.Fatalf("explain = %+v", *v.Explain)
	}

	runCoChangeCLI(t, "index", ".", "--repo", "sample", "--cochange-commits", "100")
	v = parseCoChangeJSON(t, runCoChangeCLI(t, "query", "co-changes", "a.go", "--repo", "sample", "--json"))
	if len(v.CoChanges) != 1 || v.CoChanges[0].Path != "b.go" || v.CoChanges[0].Support != 6 { // 5 pair commits plus the initial commit
		t.Fatalf("a.go partners with a 100-commit window = %+v", v.CoChanges)
	}
	if v.Explain.Window != "complete" || v.Explain.MaxCommits != 100 {
		t.Fatalf("explain = %+v", *v.Explain)
	}
}

func TestIndexRejectsNegativeCoChangeCommits(t *testing.T) {
	repo := t.TempDir()
	writeTinyGoRepo(t, repo)
	t.Chdir(repo)
	clearDataDirFlag(t)
	resetCoChangeFlags(t)
	cmd := cli.RootCommand()
	cmd.SetArgs([]string{"index", ".", "--repo", "sample", "--cochange-commits", "-1"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("index --cochange-commits -1 should fail")
	}
}

// synapse.yaml sets the window per member; the flag overrides it.
func TestWorkspaceCoChangeWindowFromConfig(t *testing.T) {
	root := t.TempDir()
	svc := filepath.Join(root, "svc")
	if err := os.MkdirAll(svc, 0o755); err != nil {
		t.Fatal(err)
	}
	writePairedHistory(t, svc, 5, 20)
	cfg := "version: 1\ncochange:\n  max_commits: 100\nrepos:\n  - name: svc\n    path: svc\n    cochange:\n      max_commits: 10\n"
	if err := os.WriteFile(filepath.Join(root, "synapse.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	clearDataDirFlag(t)
	resetCoChangeFlags(t)
	t.Cleanup(func() { _ = cli.RootCommand().PersistentFlags().Set("workspace", "") })

	runCoChangeCLI(t, "index", "--workspace", ".", "--data-dir", filepath.Join(root, ".synapse"))
	v := parseCoChangeJSON(t, runCoChangeCLI(t, "query", "co-changes", "a.go", "--workspace", ".", "--data-dir", filepath.Join(root, ".synapse"), "--repo", "svc", "--json"))
	if len(v.CoChanges) != 0 || v.Explain.MaxCommits != 10 {
		t.Fatalf("member max_commits 10: co_changes=%+v explain=%+v", v.CoChanges, *v.Explain)
	}

	runCoChangeCLI(t, "index", "--workspace", ".", "--data-dir", filepath.Join(root, ".synapse"), "--cochange-commits", "100")
	v = parseCoChangeJSON(t, runCoChangeCLI(t, "query", "co-changes", "a.go", "--workspace", ".", "--data-dir", filepath.Join(root, ".synapse"), "--repo", "svc", "--json"))
	if len(v.CoChanges) != 1 || v.Explain.MaxCommits != 100 {
		t.Fatalf("--cochange-commits 100: co_changes=%+v explain=%+v", v.CoChanges, *v.Explain)
	}
}
