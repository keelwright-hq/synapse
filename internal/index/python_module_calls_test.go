package index_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

// A call on an imported module goes to that module's function, whatever else
// in the repository has the same name.
func TestPythonCallsOnImportedModules(t *testing.T) {
	const score = "def score(i):\n    return i\n"
	store := indexSources(t, map[string]string{
		"app/__init__.py":          "",
		"app/recs/__init__.py":     "",
		"app/recs/ranker.py":       score,
		"app/recs/facade.py":       "from .ranker import score\n",
		"app/recs/star.py":         "from app.recs.ranker import *\n",
		"app/exports/__init__.py":  "from app.recs import ranker\n",
		"app/builders/__init__.py": "from .build import build\n",
		"app/builders/build.py":    "def build():\n    return 1\n\n" + score,
		"tests/fakes.py":           score,

		"app/from_pkg.py":      "from app.recs import ranker\n\ndef use(i):\n    return ranker.score(i)\n",
		"app/alias.py":         "from app.recs import ranker as r\n\ndef use(i):\n    return r.score(i)\n",
		"app/dotted.py":        "import app.recs.ranker\n\ndef use(i):\n    return app.recs.ranker.score(i)\n",
		"app/import_as.py":     "import app.recs.ranker as rk\n\ndef use(i):\n    return rk.score(i)\n",
		"app/recs/sibling.py":  "from . import ranker\n\ndef use(i):\n    return ranker.score(i)\n",
		"app/inner_import.py":  "def use(i):\n    from app.recs import ranker\n    return ranker.score(i)\n",
		"app/reexport.py":      "from app.recs import facade\n\ndef use(i):\n    return facade.score(i)\n",
		"app/star_reexport.py": "from app.recs import star\n\ndef use(i):\n    return star.score(i)\n",
		"app/via_init.py":      "from app.exports import ranker\n\ndef use(i):\n    return ranker.score(i)\n",
		"app/optional.py":      "def use(i):\n    try:\n        from app.recs import ranker\n    except ImportError:\n        ranker = None\n    return ranker.score(i)\n",
		"app/attr_target.py":   "from app.recs import ranker\n\ndef use(o, i: ranker.T = 1):\n    o.ranker = i\n    return ranker.score(i)\n",
		"tests/test_fake.py":   "from tests import fakes\n\ndef use(i):\n    return fakes.score(i)\n",

		// The name is not the imported module, or not a module of this repo.
		"app/param.py":       "from app.recs import ranker\n\ndef use(ranker, i):\n    return ranker.score(i)\n",
		"app/typed_param.py": "from app.recs import ranker\n\ndef use(i, *, ranker: object = None):\n    return ranker.score(i)\n",
		"app/local.py":       "from app.recs import ranker\n\ndef use(i):\n    a, ranker = make(i)\n    return ranker.score(i)\n",
		"app/with_as.py":     "from app.recs import ranker\n\ndef use(i):\n    with make() as ranker:\n        return ranker.score(i)\n",
		"app/loop.py":        "from app.recs import ranker\n\ndef use(xs):\n    return [ranker.score(1) for ranker in xs]\n",
		"app/lambda_arg.py":  "from app.recs import ranker\n\ndef use(xs):\n    return map(lambda ranker: ranker.score(1), xs)\n",
		"app/closure.py":     "from app.recs import ranker\n\ndef outer(ranker):\n    def use(i):\n        return ranker.score(i)\n    return use\n",
		"app/library.py":     "from sklearn import ranker\n\ndef use(i):\n    return ranker.score(i)\n",
		"app/object.py":      "from app.builders import build\n\ndef use(i):\n    return build().score(i)\n",
		"app/missing.py":     "from app.recs import facade\n\ndef use(i):\n    return facade.other(i)\n",
	})
	real, fake := graph.NodeID("func:app/recs/ranker.py#score"), graph.NodeID("func:tests/fakes.py#score")
	built := graph.NodeID("func:app/builders/build.py#score")
	for file, want := range map[string]graph.NodeID{
		"app/from_pkg.py": real, "app/alias.py": real, "app/dotted.py": real, "app/import_as.py": real,
		"app/recs/sibling.py": real, "app/inner_import.py": real, "app/reexport.py": real,
		"app/star_reexport.py": real, "app/via_init.py": real, "app/optional.py": real,
		"app/attr_target.py": real, "tests/test_fake.py": fake,
		"app/param.py": "", "app/typed_param.py": "", "app/local.py": "", "app/with_as.py": "",
		"app/loop.py": "", "app/lambda_arg.py": "", "app/closure.py": "", "app/library.py": "",
		"app/object.py": "", "app/missing.py": "",
	} {
		got := edgeTargets(t, store, graph.NodeID("func:"+file+"#use"), parse.EdgeCalls)
		for _, id := range []graph.NodeID{real, fake, built} {
			if got[id] != (want == id) {
				t.Errorf("%s: calls %v, want %q", file, got, want)
				break
			}
		}
	}
	if got := affectedIDs(t, store, real, 1); !got["func:app/from_pkg.py#use"] {
		t.Errorf("affected score = %v, want the caller in app/from_pkg.py", got)
	}
}

// A method of the only class with that name is not the target of a call on a
// library's class.
func TestPythonCallOnLibraryNameDoesNotLinkByName(t *testing.T) {
	store := indexSources(t, map[string]string{
		"app/store.py":  "class Redis:\n    def from_url(self):\n        return 1\n",
		"app/lib.py":    "from redis import Redis\n\ndef use():\n    return Redis.from_url()\n",
		"app/own.py":    "from app.store import Redis\n\ndef use():\n    return Redis.from_url()\n",
		"app/redecl.py": "from redis import Redis\n\nclass Redis(Redis):\n    def make(self):\n        return 1\n\ndef use():\n    return Redis.make()\n",
	})
	if got := edgeTargets(t, store, "func:app/redecl.py#use", parse.EdgeCalls); !got["method:app/redecl.py#Redis.make"] {
		t.Errorf("a class the file declares itself lost its link: %v", got)
	}
	method := graph.NodeID("method:app/store.py#Redis.from_url")
	if got := edgeTargets(t, store, "func:app/lib.py#use", parse.EdgeCalls); got[method] {
		t.Errorf("library class call links to the repo's: %v", got)
	}
	if got := edgeTargets(t, store, "func:app/own.py#use", parse.EdgeCalls); !got[method] {
		t.Errorf("own class call lost its link: %v", got)
	}
}

// The link follows the function when only the module's file changes.
func TestPythonModuleCallAfterReindex(t *testing.T) {
	root := t.TempDir()
	write := func(rel, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, rel), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ranker.py", "def other():\n    return 1\n")
	write("views.py", "import ranker\n\ndef use(i):\n    return ranker.score(i)\n")
	store := memory.New()
	target := graph.NodeID("func:ranker.py#score")
	for i, want := range []bool{false, true} {
		if i == 1 {
			write("ranker.py", "def score(i):\n    return i\n")
		}
		if _, err := index.New(store).Run(root, index.Options{Workers: 1}); err != nil {
			t.Fatal(err)
		}
		if got := edgeTargets(t, store, "func:views.py#use", parse.EdgeCalls); got[target] != want {
			t.Errorf("run %d: calls %v, want link %v", i+1, got, want)
		}
	}
}
