package index_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func indexFiles(t *testing.T, files map[string]string) *memory.Store {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 1, Repo: "app"}); err != nil {
		t.Fatal(err)
	}
	return store
}

func affectedFiles(t *testing.T, store graph.Store, query string) (graph.NodeID, string) {
	t.Helper()
	seed, err := rank.ResolveSeed(store, query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	res, err := rank.Affected(store, seed, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, f := range res.Files {
		files = append(files, f.Path)
	}
	return seed, strings.Join(files, ",")
}

// v0.6.3 feedback: `affected IStockLookup` picked the module of a file whose
// whole body is commented out, and answered with no files.
func TestAffectedSkipsCommentedOutFile(t *testing.T) {
	store := indexFiles(t, map[string]string{
		"src/IStockLookup.cs": "// namespace Shop\n// {\n//     public interface IStockLookup { int Find(string id); }\n// }\n",
		"src/Handler.cs": `using Shop.Lib;
namespace Shop
{
    public class Handler
    {
        private readonly IStockLookup _stock;
        public Handler(IStockLookup stock) { _stock = stock; }
    }
}
`,
	})
	seed, files := affectedFiles(t, store, "IStockLookup")
	if seed != index.ExternalTypeID("IStockLookup") || files != "src/Handler.cs" {
		t.Fatalf("seed = %s, files = %s", seed, files)
	}
}

// v0.6.3 feedback: `affected ranker` picked a pytest fixture over the module
// app/recs/ranker.py, a file path was not a seed, and `from app.recs import
// ranker` did not count as a use of the module.
func TestAffectedPythonModule(t *testing.T) {
	for _, layout := range []struct {
		name  string
		extra map[string]string
	}{
		{"package", map[string]string{"app/__init__.py": "", "app/recs/__init__.py": ""}},
		{"namespace package", nil},
		{"re-exported by the package", map[string]string{"app/__init__.py": "", "app/recs/__init__.py": "from . import ranker\n"}},
	} {
		t.Run(layout.name, func(t *testing.T) {
			files := map[string]string{
				"app/recs/ranker.py": "def score(item):\n    return item\n",
				"app/views.py":       "from app.recs import ranker\n\ndef show(i):\n    return ranker.score(i)\n",
				"app/jobs.py":        "from .recs import ranker as r\n\ndef run(i):\n    return r.score(i)\n",
				"tests/test_recs.py": "import pytest\n\nclass TestRecs:\n    @pytest.fixture\n    def ranker(self):\n        return object()\n",
			}
			want := "app/jobs.py,app/views.py"
			for p, body := range layout.extra {
				files[p] = body
				if body != "" {
					want = "app/jobs.py," + p + ",app/views.py"
				}
			}
			store := indexFiles(t, files)
			for _, q := range []string{"ranker", "app/recs/ranker.py"} {
				seed, got := affectedFiles(t, store, q)
				if seed != "module:app/recs/ranker.py" || got != want {
					t.Errorf("%s: seed = %s, files = %s; want %s", q, seed, got, want)
				}
			}
		})
	}
}

// `from pkg import name` is not a use of pkg/name.py when pkg/__init__.py
// gives that name to something else.
func TestPythonPackageNameHidesSubmodule(t *testing.T) {
	for name, init := range map[string]string{
		"import from the module": "from .client import client\n",
		"own function":           "def client():\n    pass\n",
		// Two packages that import the name from each other must not loop.
		"import cycle": "from other import client\n",
	} {
		t.Run(name, func(t *testing.T) {
			store := indexFiles(t, map[string]string{
				"libs/__init__.py":  init,
				"libs/client.py":    "def client():\n    pass\n",
				"other/__init__.py": "from libs import client\n",
				"other/client.py":   "def client():\n    pass\n",
				"use.py":            "from libs import client\n",
			})
			edges, err := store.OutEdges("module:use.py", "imports")
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range edges {
				if e.To == "module:libs/client.py" {
					t.Fatalf("use.py linked to %s", e.To)
				}
			}
		})
	}
}
