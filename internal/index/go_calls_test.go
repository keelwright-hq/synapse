package index_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// A Go call through an aliased import (synapsegit.AnalyzeReport) resolves
// like one through the package's own name, and a call inside a func literal
// in a package-level var (a cobra RunE) belongs to that var.
func TestIndexerGoAliasedImportsAndFuncLiterals(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"internal/git", "internal/cli", "internal/other/git"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeGo(t, filepath.Join(root, "internal/git/analyze.go"), `package git

const StatusError = "error"

func AnalyzeReport() string { return StatusError }
`)
	// A second package named git that is not imported must not be picked.
	writeGo(t, filepath.Join(root, "internal/other/git/analyze.go"), `package git

func AnalyzeReport() string { return "" }
`)
	writeGo(t, filepath.Join(root, "internal/cli/index.go"), `package cli

import (
	synapsegit "example.com/demo/internal/git"
	"github.com/spf13/cobra"
)

var indexCmd = &cobra.Command{
	Use:  "index",
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		runWorkspaceIndex()
		return nil
	},
}

var report = func() string { return synapsegit.AnalyzeReport() }

// Not a func literal: stays with the package, as before.
var plain = synapsegit.StatusError

func runWorkspaceIndex() {
	if synapsegit.AnalyzeReport() == synapsegit.StatusError {
		return
	}
}

func newQueryCmd() *cobra.Command {
	return &cobra.Command{
		RunE: func(cmd *cobra.Command, args []string) error {
			runWorkspaceIndex()
			return nil
		},
	}
}
`)

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}

	aff, err := rank.Affected(store, "func:internal/git/analyze.go#AnalyzeReport", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := impactNames(aff); got != "report,runWorkspaceIndex" {
		t.Fatalf("affected by AnalyzeReport = %q, want report,runWorkspaceIndex", got)
	}
	other, err := store.InEdges("func:internal/other/git/analyze.go#AnalyzeReport", "calls")
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Fatalf("unimported git.AnalyzeReport has callers %+v", other)
	}

	aff, err = rank.Affected(store, "func:internal/cli/index.go#runWorkspaceIndex", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := impactNames(aff); got != "indexCmd,newQueryCmd" {
		t.Fatalf("affected by runWorkspaceIndex = %q, want indexCmd,newQueryCmd", got)
	}

	// The constant is referenced through the alias too.
	refs, err := store.InEdges("const:internal/git/analyze.go#StatusError", "references")
	if err != nil {
		t.Fatal(err)
	}
	from := map[graph.NodeID]bool{}
	for _, e := range refs {
		from[e.From] = true
	}
	if !from["func:internal/cli/index.go#runWorkspaceIndex"] {
		t.Fatalf("StatusError references = %+v, want runWorkspaceIndex", refs)
	}
}

// A Go call through the receiver (idx.resolve()), a parameter of a type of
// the same package (s *Store), or a local made from a composite literal
// (w := &worker{}) resolves to that type's method, even when another type
// declares a method of the same name. A function used as a value (a struct
// field, an argument, pkg.Func) gets a references edge.
func TestIndexerGoReceiverCallsAndFuncValues(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"app", "handlers", "other"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeGo(t, filepath.Join(root, "app/indexer.go"), `package app

import "example.com/demo/handlers"

type Indexer struct{}
type Store struct{}
type worker struct{}

func (idx *Indexer) Run() { idx.resolve() }
func (idx *Indexer) resolve() {}
func (s *Store) resolve() {}
func (w worker) resolve() {}

func useStore(s *Store) { s.resolve() }

func useWorker() {
	w := &worker{}
	w.resolve()
}

type Language struct {
	Extract func(string) string
}

func extractClojure(s string) string { return s }

func NewRegistry() []Language {
	run(handlers.Serve)
	return []Language{{Extract: extractClojure}}
}

func run(f func()) { f() }
`)
	writeGo(t, filepath.Join(root, "handlers/serve.go"), `package handlers

func Serve() {}
`)
	// Same names in another package must not be picked.
	writeGo(t, filepath.Join(root, "other/indexer.go"), `package other

type Indexer struct{}

func (idx *Indexer) resolve() {}
func extractClojure(s string) string { return s }
`)

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}

	for seed, want := range map[graph.NodeID]string{
		"method:app/indexer.go#Indexer.resolve":   "Indexer.Run",
		"method:app/indexer.go#Store.resolve":     "useStore",
		"method:app/indexer.go#worker.resolve":    "useWorker",
		"func:app/indexer.go#extractClojure":      "NewRegistry",
		"func:handlers/serve.go#Serve":            "NewRegistry",
		"method:other/indexer.go#Indexer.resolve": "",
		"func:other/indexer.go#extractClojure":    "",
	} {
		aff, err := rank.Affected(store, seed, 1, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := impactNames(aff); got != want {
			t.Errorf("affected by %s = %q, want %q", seed, got, want)
		}
	}
}
