package index_test

import (
	"fmt"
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

// A bare call goes to the function the file's own scope gives the name:
// declared here or imported, never the one that happens to share the folder.
func TestPythonBareCalls(t *testing.T) {
	const score = "def score(i):\n    return i\n"
	store := indexSources(t, map[string]string{
		"app/__init__.py":        "from .ranker import score\n",
		"app/ranker.py":          score,
		"app/star.py":            "from app.ranker import *\n",
		"app/model.py":           "class score:\n    pass\n",
		"app/assigned.py":        "import json\n\nscore = json.dumps\n",
		"tests/fakes.py":         score,
		"web/by_name.py":         "from app.ranker import score\n\ndef use(i):\n    return score(i)\n",
		"web/alias.py":           "from app.ranker import score as s\n\ndef use(i):\n    return s(i)\n",
		"web/reexport.py":        "from app import score\n\ndef use(i):\n    return score(i)\n",
		"web/star_import.py":     "from app.star import *\n\ndef use(i):\n    return score(i)\n",
		"web/inner.py":           "def use(i):\n    from app.ranker import score\n    return score(i)\n",
		"web/fallback.py":        "try:\n    from app.ranker import score\nexcept ImportError:\n    score = None\n\ndef use(i):\n    return score(i)\n",
		"app/relative.py":        "from .ranker import score\n\ndef use(i):\n    return score(i)\n",
		"tests/test_fake.py":     "from tests.fakes import score\n\ndef use(i):\n    return score(i)\n",
		"web/own.py":             score + "\ndef use(i):\n    return score(i)\n",
		"web/redeclared.py":      "from app.ranker import score\n\n" + score + "\ndef use(i):\n    return score(i)\n",
		"web/param.py":           "from app.ranker import score\n\ndef use(score, i):\n    return score(i)\n",
		"web/library.py":         "from sklearn import score\n\ndef use(i):\n    return score(i)\n",
		"web/class_of_name.py":   "from app.model import score\n\ndef use(i):\n    return score()\n",
		"web/assigned_import.py": "from app.assigned import score\n\ndef use(i):\n    return score(i)\n",
		"app/not_imported.py":    "def use(i, score):\n    return score(i)\n",
	})
	real, fake := graph.NodeID("func:app/ranker.py#score"), graph.NodeID("func:tests/fakes.py#score")
	for file, want := range map[string]graph.NodeID{
		"web/by_name.py": real, "web/alias.py": real, "web/reexport.py": real, "web/star_import.py": real,
		"web/inner.py": real, "web/fallback.py": real, "app/relative.py": real, "tests/test_fake.py": fake,
		"web/own.py": "func:web/own.py#score", "web/redeclared.py": "func:web/redeclared.py#score",
		"web/param.py": "", "web/library.py": "", "web/class_of_name.py": "", "web/assigned_import.py": "",
		"app/not_imported.py": "",
	} {
		got := edgeTargets(t, store, graph.NodeID("func:"+file+"#use"), parse.EdgeCalls)
		if want == "" {
			want = "symbol:score"
		}
		if len(got) != 1 || !got[want] {
			t.Errorf("%s: calls %v, want only %q", file, got, want)
		}
	}
	if got := affectedIDs(t, store, real, 1); !got["func:web/by_name.py#use"] || got["func:tests/test_fake.py#use"] {
		t.Errorf("affected score = %v, want web/by_name.py and not tests/test_fake.py", got)
	}
}

// A bare name is never a method, so a builtin does not link to one.
func TestPythonBareCallIsNotAMethod(t *testing.T) {
	store := indexSources(t, map[string]string{
		"app/report.py":  "class Report:\n    def print(self, x):\n        return x\n\n    def show(self):\n        print(self)\n\n    def again(self):\n        return self.print(1)\n",
		"app/views.py":   "def view():\n    print(\"x\")\n",
		"app/table.py":   "class Table:\n    def column(n):\n        return n\n\n    name = column(1)\n",
		"app/cli.py":     "def main():\n    return 1\n",
		"app/wrapper.py": "def main():\n    from app.cli import main\n    return main()\n",
	})
	method := graph.NodeID("method:app/report.py#Report.print")
	for caller, want := range map[graph.NodeID]graph.NodeID{
		"func:app/views.py#view":            "symbol:print",
		"method:app/report.py#Report.show":  "symbol:print",
		"method:app/report.py#Report.again": method,
		// Code in a class body does see the methods above it.
		"type:app/table.py#Table": "method:app/table.py#Table.column",
		// A function importing its own name calls the import, not itself.
		"func:app/wrapper.py#main": "func:app/cli.py#main",
	} {
		if got := edgeTargets(t, store, caller, parse.EdgeCalls); len(got) != 1 || !got[want] {
			t.Errorf("%s: calls %v, want only %q", caller, got, want)
		}
	}
}

// Where the import stands decides between it and the file's own function.
func TestPythonBareCallOwnNameAndImport(t *testing.T) {
	const cliMain = "from app.cli import main\n\n"
	store := indexSources(t, map[string]string{
		"app/cli.py":       "def main():\n    return 1\n",
		"app/recursive.py": cliMain + "def main():\n    return main()\n",
		"app/shadowed.py":  cliMain + "def main():\n    return 2\n\ndef use():\n    return main()\n",
		"app/wrapper.py":   "def main():\n    from app.cli import main\n    return main()\n",
		"app/other.py":     "def main():\n    return 2\n\ndef use():\n    from app.cli import main\n    return main()\n\ndef plain():\n    return main()\n",
		"app/closure.py":   "def main():\n    return 2\n\ndef outer():\n    from app.cli import main\n    def inner():\n        return main()\n    return inner\n",
	})
	cli := graph.NodeID("func:app/cli.py#main")
	for caller, want := range map[graph.NodeID]graph.NodeID{
		"func:app/recursive.py#main": "", // itself: no edge
		"func:app/shadowed.py#use":   "func:app/shadowed.py#main",
		"func:app/wrapper.py#main":   cli,
		"func:app/other.py#use":      cli,
		"func:app/other.py#plain":    "func:app/other.py#main",
		"func:app/closure.py#inner":  cli,
	} {
		got := edgeTargets(t, store, caller, parse.EdgeCalls)
		if want == "" && len(got) != 0 || want != "" && (len(got) != 1 || !got[want]) {
			t.Errorf("%s: calls %v, want only %q", caller, got, want)
		}
	}
}

// Code in class scope sees a method of the class only below its definition.
func TestPythonBareCallInClassBody(t *testing.T) {
	const column = "    def column(n):\n        return n\n\n"
	const imp = "from app.lib import column\n\n"
	store := indexSources(t, map[string]string{
		"app/lib.py":       "def column(n):\n    return n\n",
		"app/below.py":     "class T:\n" + column + "    name = column(1)\n",
		"app/above.py":     "class T:\n    name = column(1)\n\n" + column,
		"app/imported.py":  imp + "class T:\n    name = column(1)\n\n" + column,
		"app/lambda.py":    imp + "class T:\n" + column + "    name = lambda: column(1)\n",
		"app/element.py":   imp + "class T:\n" + column + "    name = [column(i) for i in [1]]\n",
		"app/iterable.py":  imp + "class T:\n" + column + "    name = [i for i in column([1])]\n",
		"app/default.py":   imp + "class T:\n" + column + "    def use(self, n=column(1)):\n        return n\n",
		"app/decorator.py": imp + "class T:\n" + column + "    @column(1)\n    def use(self):\n        return 1\n",
		"app/body.py":      imp + "class T:\n" + column + "    def use(self):\n        return column(1)\n",
	})
	lib := graph.NodeID("func:app/lib.py#column")
	for _, c := range []struct {
		file, caller string
		want         graph.NodeID
	}{
		{"below", "type:%s#T", "method:app/below.py#T.column"},
		{"above", "type:%s#T", "symbol:column"},
		{"imported", "type:%s#T", lib},
		{"lambda", "type:%s#T", lib},
		{"element", "type:%s#T", lib},
		{"iterable", "type:%s#T", "method:app/iterable.py#T.column"},
		{"default", "method:%s#T.use", "method:app/default.py#T.column"},
		{"decorator", "method:%s#T.use", "method:app/decorator.py#T.column"},
		{"body", "method:%s#T.use", lib},
	} {
		caller := graph.NodeID(fmt.Sprintf(c.caller, "app/"+c.file+".py"))
		if got := edgeTargets(t, store, caller, parse.EdgeCalls); len(got) != 1 || !got[c.want] {
			t.Errorf("%s: calls %v, want only %q", caller, got, c.want)
		}
	}
}
