package index_test

import (
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

// A function passed as an argument links to the code that hands it over, as a
// method group. A value of the same name links to nothing.
func TestPythonPassedFunctions(t *testing.T) {
	const imp = "from app import mail\nfrom app.mail import send\n\n"
	store := indexSources(t, map[string]string{
		"app/__init__.py": "",
		"app/mail.py":     "def send(i):\n    return i\n",
		"app/other.py":    "def send(i):\n    return i\n",

		"app/bare.py":    imp + "def use(tasks, i):\n    tasks.add_task(send, i)\n",
		"app/dotted.py":  imp + "def use(tasks, i):\n    tasks.add_task(mail.send, i)\n",
		"app/keyword.py": imp + "def use(i):\n    Thread(target=send, args=(i,)).start()\n",
		"app/inner.py":   "def use(tasks, i):\n    from app.mail import send\n    tasks.add_task(send, i)\n",
		"app/default.py": imp + "def use(m=Depends(send)):\n    return 1\n",
		"app/nested.py":  imp + "def use(tasks):\n    def run():\n        tasks.add_task(send)\n    return run\n",
		"app/param.py":   imp + "def use(tasks, send):\n    tasks.add_task(send)\n",
		"app/local.py":   imp + "def use(tasks, i):\n    send = make(i)\n    tasks.add_task(send)\n",
		"app/lambda.py":  imp + "def use(xs):\n    return map(lambda send: run(send), xs)\n",
		// A lambda or comprehension beside the call binds the name only inside
		// itself; the PR #147 review found these dropped.
		"app/beside_lambda.py":  imp + "def use(tasks, xs):\n    tasks.add_task(send)\n    return map(lambda send: send, xs)\n",
		"app/beside_loop.py":    imp + "def use(tasks, xs):\n    tasks.add_task(send)\n    return [send for send in xs]\n",
		"app/loop_source.py":    imp + "def use(xs):\n    return [send for send in map(send, xs)]\n",
		"app/in_lambda.py":      imp + "def use(tasks):\n    return lambda x: tasks.add_task(send, x)\n",
		"app/lambda_default.py": imp + "def use():\n    return lambda send=wrap(send): 1\n",
		"app/lambda_param.py":   imp + "def use(tasks):\n    return lambda send: tasks.add_task(send)\n",
		"app/loop_target.py":    imp + "def use(tasks, xs):\n    return [tasks.add_task(send) for send in xs]\n",
		"app/loop_inner.py":     imp + "def use(tasks, xs):\n    return [[tasks.add_task(send) for x in y] for y, send in xs]\n",
		"app/walrus.py":         imp + "def use(tasks, xs):\n    ys = [y for x in xs if (send := x)]\n    tasks.add_task(send)\n    return ys\n",
		"app/walrus_lambda.py":  imp + "def use(tasks):\n    f = lambda x: (send := x)\n    tasks.add_task(send)\n    return f\n",
		"app/paren.py":          imp + "def use(tasks):\n    tasks.add_task((send))\n",
		"app/paren_dotted.py":   imp + "def use():\n    Thread(target=(mail.send))\n",
		"app/loop.py":           imp + "def use(xs):\n    return [run(send) for send in xs]\n",
		"app/outer.py":          imp + "def outer(send):\n    def use(tasks):\n        tasks.add_task(send)\n    return use\n",
		"app/field.py":          imp + "def use(tasks, box):\n    tasks.add_task(box.send)\n",
		"app/library.py":        "from smtp import send\n\ndef use(tasks):\n    tasks.add_task(send)\n",
		"app/unknown.py":        "def use(tasks):\n    tasks.add_task(send)\n",
		"app/own_param.py":      "def send(i):\n    return i\n\ndef use(tasks, send):\n    tasks.add_task(send)\n",
		"app/called.py":         imp + "def use(tasks, i):\n    tasks.add_task(send, i)\n    send(i)\n",
		"app/klass.py":          "class Job:\n    def run(self):\n        return 1\n\n    def use(self, tasks):\n        tasks.add_task(self.run)\n        tasks.add_task(self.name)\n        tasks.add_task(self.title)\n        tasks.add_task(self.size)\n        tasks.add_task(self.marked)\n\n    @property\n    def title(self):\n        return 1\n\n    @functools.cached_property\n    def size(self):\n        return 1\n\n    @mark(\"property\")\n    def marked(self):\n        return 1\n",
		"app/top.py":            imp + "register(send)\n",
	})
	send := graph.NodeID("func:app/mail.py#send")
	for file, want := range map[string]bool{
		"bare": true, "dotted": true, "keyword": true, "inner": true, "default": true,
		"beside_lambda": true, "beside_loop": true, "loop_source": true, "in_lambda": true,
		"lambda_default": true, "walrus_lambda": true, "paren": true, "paren_dotted": true,
		"lambda_param": false, "loop_target": false, "loop_inner": false, "walrus": false,
		"param": false, "local": false, "lambda": false, "loop": false, "outer": false,
		"field": false, "library": false, "unknown": false, "own_param": false,
	} {
		got := edgeTargets(t, store, graph.NodeID("func:app/"+file+".py#use"), parse.EdgeCalls)
		if got[send] != want || got["func:app/other.py#send"] || got["func:app/own_param.py#send"] {
			t.Errorf("%s: calls %v, want app/mail.py's send: %v", file, got, want)
		}
	}
	for from, to := range map[graph.NodeID]graph.NodeID{
		"func:app/nested.py#run":      send,
		"module:app/top.py":           send,
		"method:app/klass.py#Job.use": "method:app/klass.py#Job.run",
	} {
		if got := edgeTargets(t, store, from, parse.EdgeCalls); !got[to] {
			t.Errorf("%s: calls %v, want %s", from, got, to)
		}
	}
	if got := edgeTargets(t, store, "method:app/klass.py#Job.use", parse.EdgeCalls); got["method:app/klass.py#Job.title"] || got["method:app/klass.py#Job.size"] || !got["method:app/klass.py#Job.marked"] {
		t.Errorf("a property passed as a value, or a marked method: calls %v", got)
	}
	match := func(from graph.NodeID) string {
		edges, err := store.OutEdges(from, parse.EdgeCalls)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range edges {
			if e.To == send {
				return e.Props[parse.PropMatch]
			}
		}
		return "no edge"
	}
	if got := match("func:app/bare.py#use"); got != parse.MatchMethodGroup {
		t.Errorf("passed function: match = %q", got)
	}
	if got := match("func:app/called.py#use"); got != "" {
		t.Errorf("function passed and called: match = %q, want a plain call", got)
	}
}
