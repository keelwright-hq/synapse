package index_test

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

const pyClient = "class DbClient:\n    def connect(self):\n        return 1\n"

// A second class of the same name (a test fake) does not hide the uses of
// the first: each use goes to the class its file imports.
func TestPythonSameNamedClassesResolveThroughImports(t *testing.T) {
	store := indexSources(t, map[string]string{
		"src/libs/db/client.py":   pyClient,
		"src/libs/db/__init__.py": "from .client import DbClient\n",
		"src/libs/__init__.py":    "from .db import client as client_mod\n",
		"tests/fakes/fake_db.py":  pyClient,

		"src/app/direct.py":   "from libs.db.client import DbClient\n\ndef use(cfg):\n    return DbClient(host=cfg.host)\n",
		"src/app/reexport.py": "from libs.db import DbClient\n\ndef use():\n    return DbClient()\n",
		"src/app/alias.py":    "from libs.db.client import DbClient as Db\n\ndef use():\n    return Db()\n",
		"src/app/relative.py": "from ..libs.db.client import (\n    DbClient,\n)\n\ndef use(c: DbClient):\n    return c\n",
		"src/app/star.py":     "from libs.db import *\n\ndef use():\n    return DbClient()\n",
		"src/app/dotted.py":   "import libs.db.client\n\ndef use():\n    return libs.db.client.DbClient()\n",
		"src/app/modalias.py": "import libs.db.client as c\n\ndef use():\n    return c.DbClient()\n",
		"src/app/viainit.py":  "from libs import client_mod\n\ndef use():\n    return client_mod.DbClient()\n",
		"src/app/local.py":    "def use():\n    from libs.db.client import DbClient\n    return DbClient()\n",
		"src/app/fallback.py": "try:\n    from fastdb import DbClient\nexcept ImportError:\n    from libs.db.client import DbClient\n\ndef use():\n    return DbClient()\n",
		"src/app/sub.py":      "from libs.db import client\n\nclass use(client.DbClient):\n    pass\n",

		"tests/test_client.py": "from libs.db import client as client_mod\n\ndef use(mocker):\n    mocker.patch.object(client_mod.DbClient, \"connect\")\n",
		"tests/test_fake.py":   "from tests.fakes.fake_db import DbClient\n\ndef use():\n    return DbClient()\n",

		// Not settled by an import in this repository: no edge.
		"src/app/external.py":  "from clickhouse import DbClient\n\ndef use():\n    return DbClient()\n",
		"src/app/extmod.py":    "import clickhouse\n\ndef use():\n    return clickhouse.DbClient()\n",
		"src/app/attribute.py": "def use(ctx):\n    return ctx.DbClient()\n",
	})
	real, fake := graph.NodeID("type:src/libs/db/client.py#DbClient"), graph.NodeID("type:tests/fakes/fake_db.py#DbClient")
	for file, want := range map[string]graph.NodeID{
		"src/app/direct.py": real, "src/app/reexport.py": real, "src/app/alias.py": real,
		"src/app/relative.py": real, "src/app/star.py": real, "src/app/dotted.py": real,
		"src/app/modalias.py": real, "src/app/viainit.py": real, "src/app/local.py": real,
		"src/app/fallback.py": real, "tests/test_client.py": real, "tests/test_fake.py": fake,
		"src/app/external.py": "", "src/app/extmod.py": "", "src/app/attribute.py": "",
	} {
		got := edgeTargets(t, store, graph.NodeID("func:"+file+"#use"), parse.EdgeReferences)
		if got[real] != (want == real) || got[fake] != (want == fake) {
			t.Errorf("%s: references %v, want %q", file, got, want)
		}
	}
	if got := edgeTargets(t, store, "type:src/app/sub.py#use", parse.EdgeInherits); !got[real] || got[fake] {
		t.Errorf("client.DbClient base: inherits %v", got)
	}
}

// Same module path in two services: the importer's own service wins, also
// from a tests folder beside the source root.
func TestPythonSameModulePathInTwoServices(t *testing.T) {
	store := indexSources(t, map[string]string{
		"svc-a/src/app/models.py": "class Order:\n    pass\n",
		"svc-b/src/app/models.py": "class Order:\n    pass\n",
		"svc-a/tests/test_a.py":   "from app.models import Order\n\ndef use():\n    return Order()\n",
		"svc-b/src/app/svc.py":    "from app.models import Order\n\ndef use():\n    return Order()\n",
		"tools/run.py":            "from app.models import Order\n\ndef use():\n    return Order()\n",
	})
	a, b := graph.NodeID("type:svc-a/src/app/models.py#Order"), graph.NodeID("type:svc-b/src/app/models.py#Order")
	if got := edgeTargets(t, store, "func:svc-a/tests/test_a.py#use", parse.EdgeReferences); !got[a] || got[b] {
		t.Errorf("svc-a test references %v", got)
	}
	if got := edgeTargets(t, store, "func:svc-b/src/app/svc.py#use", parse.EdgeReferences); got[a] || !got[b] {
		t.Errorf("svc-b references %v", got)
	}
	if got := edgeTargets(t, store, "func:tools/run.py#use", parse.EdgeReferences); got[a] || got[b] {
		t.Errorf("a tie must not link: %v", got)
	}
}

// One class of the name: a use the imports do not settle still links, a use
// of a library's class of that name does not.
func TestPythonUniqueClassFallback(t *testing.T) {
	store := indexSources(t, map[string]string{
		"app/redis_store.py": "class Redis:\n    class Options:\n        pass\n",
		"app/a.py":           "def use(ctx):\n    return ctx.Redis()\n",
		"app/b.py":           "from redis import Redis\n\ndef use():\n    return Redis()\n",
		"app/c.py":           "from app.redis_store import Redis\n\ndef use():\n    return Redis.Options()\n",
		"other/opts.py":      "class Options:\n    pass\n",
	})
	redis := graph.NodeID("type:app/redis_store.py#Redis")
	if got := edgeTargets(t, store, "func:app/a.py#use", parse.EdgeReferences); !got[redis] {
		t.Errorf("ctx.Redis references %v", got)
	}
	if got := edgeTargets(t, store, "func:app/b.py#use", parse.EdgeReferences); got[redis] {
		t.Error("a class imported from a library links to the repo class of that name")
	}
	if got := edgeTargets(t, store, "func:app/c.py#use", parse.EdgeReferences); !got["type:app/redis_store.py#Options"] || got["type:other/opts.py#Options"] {
		t.Errorf("Redis.Options references %v", got)
	}
}
