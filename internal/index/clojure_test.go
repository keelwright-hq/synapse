package index_test

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// copyClojureFixture lays out testdata/fixtures/clojure/service plus the
// sample session namespace as one source tree.
func copyClojureFixture(t *testing.T) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	fixtures := filepath.Join(filepath.Dir(file), "..", "..", "testdata", "fixtures", "clojure")
	root := t.TempDir()
	err := filepath.WalkDir(filepath.Join(fixtures, "service"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(filepath.Join(fixtures, "service"), p)
		return copyFile(filepath.Join(root, rel), p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := copyFile(filepath.Join(root, "src/acme/api/session.clj"), filepath.Join(fixtures, "sample", "session.clj")); err != nil {
		t.Fatal(err)
	}
	return root
}

func copyFile(dst, src string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

func callTargets(t *testing.T, store graph.Store, from graph.NodeID) []string {
	t.Helper()
	edges, err := store.OutEdges(from, parse.EdgeCalls)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range edges {
		out = append(out, string(e.To))
	}
	sort.Strings(out)
	return out
}

func wantTargets(t *testing.T, got []string, want ...string) {
	t.Helper()
	have := map[string]bool{}
	for _, g := range got {
		have[g] = true
	}
	for _, w := range want {
		if !have[w] {
			t.Errorf("missing call edge to %s; have %v", w, got)
		}
	}
}

// Clojure calls resolve across files through :as aliases, :refer lists,
// :refer :all, reader conditionals and -> threading; vars named as values
// (a route map, middleware) count as calls.
func TestIndexerClojureCalls(t *testing.T) {
	root := copyClojureFixture(t)
	// A Ruby method with a Clojure function's name must not take its calls.
	if err := os.WriteFile(filepath.Join(root, "route.rb"), []byte("def route(m, p, h)\nend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := memory.New()
	stats, err := index.New(store).Run(root, index.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Errors != 0 || stats.Processed != 5 {
		t.Fatalf("stats = %+v", stats)
	}

	const (
		session  = "src/acme/api/session.clj"
		features = "src/acme/api/features.cljc"
		routes   = "src/acme/api/routes.clj"
		users    = "src/acme/db/users.clj"
	)
	fn := func(path, name string) string { return "func:" + path + "#" + name }

	// :refer [find-user] and users/touch! (alias), a same-file multimethod
	// and private helper, and a call to itself for the other arity.
	wantTargets(t, callTargets(t, store, graph.NodeID(fn(session, "post-feature"))),
		fn(users, "find-user"), fn(users, "touch!"), fn(session, "render-error"), fn(session, "new-id"))
	// Middleware through -> and a handler named in a route map.
	wantTargets(t, callTargets(t, store, graph.NodeID(fn(session, "app"))),
		fn(session, "post-feature"), fn(session, "wrap-session"))
	// A protocol method called as a function; a string def is a constant ref.
	wantTargets(t, callTargets(t, store, graph.NodeID(fn(session, "wrap-session"))), fn(session, "load-session"))
	// u/find-user in a .cljc file, and route behind #?(:clj ...).
	wantTargets(t, callTargets(t, store, graph.NodeID(fn(features, "feature-flags"))),
		fn(users, "find-user"), fn(users, "touch!"), fn(routes, "route"))
	// :refer :all: bare enabled? and feature-flags from the required namespace.
	wantTargets(t, callTargets(t, store, graph.NodeID(fn(routes, "flags-handler"))),
		fn(features, "enabled?"), fn(features, "feature-flags"))
	// A var named as a value inside a vector: the handler.
	wantTargets(t, callTargets(t, store, graph.NodeID(fn(routes, "routes"))), fn(routes, "route"), fn(routes, "flags-handler"))

	// extend-protocol on a Java class: the method is kept and its calls link.
	wantTargets(t, callTargets(t, store, graph.NodeID("method:"+users+"#java.util.Map.key-of")), fn(users, "find-user"))

	for _, from := range []string{fn(routes, "routes"), fn(features, "feature-flags")} {
		for _, to := range callTargets(t, store, graph.NodeID(from)) {
			if strings.HasSuffix(to, ".rb#route") {
				t.Errorf("%s calls Ruby %s", from, to)
			}
		}
	}
	// Locals and core functions leave no placeholder: (get-in request ..),
	// (handler ...) where handler is a parameter.
	for _, to := range callTargets(t, store, graph.NodeID(fn(session, "wrap-session"))) {
		if to == "symbol:handler" || to == "symbol:get-in" || to == "symbol:assoc" {
			t.Errorf("wrap-session has a call edge to %s", to)
		}
	}

	// Modules import each other by namespace.
	imps, err := store.OutEdges(graph.NodeID("module:"+features), parse.EdgeImports)
	if err != nil {
		t.Fatal(err)
	}
	var modImports []string
	for _, e := range imps {
		if strings.HasPrefix(string(e.To), "module:") {
			modImports = append(modImports, string(e.To))
		}
	}
	sort.Strings(modImports)
	if want := []string{"module:" + routes, "module:" + users}; strings.Join(modImports, ",") != strings.Join(want, ",") {
		t.Errorf("features imports %v, want %v", modImports, want)
	}

	// affected answers "what breaks if find-user changes" across files.
	aff, err := rank.Affected(store, graph.NodeID(fn(users, "find-user")), 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	names := "," + impactNames(aff) + ","
	for _, w := range []string{"post-feature", "feature-flags", "app", "flags-handler"} {
		if !strings.Contains(names, ","+w+",") {
			t.Errorf("affected(find-user) = %s, misses %s", names, w)
		}
	}
}

// An index run names the languages it has no parser for.
func TestIndexerReportsUnsupportedLanguages(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"a.rs":      "fn main() {}\n",
		"b.rs":      "fn b() {}\n",
		"lib.ex":    "defmodule A do end\n",
		"main.go":   "package main\n\nfunc main() {}\n",
		"notes.txt": "not source\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := index.New(memory.New()).Run(root, index.Options{Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := parse.FormatSkippedLanguages(stats.Unsupported); got != "rust (2 .rs files), elixir (1 .ex file)" {
		t.Errorf("unsupported = %q", got)
	}
}
