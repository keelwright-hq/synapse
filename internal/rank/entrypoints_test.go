package rank_test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func TestEntryPoints(t *testing.T) {
	s := memory.New()
	method := func(file, name string) graph.NodeID {
		id := graph.NodeID("method:" + file + "#" + name)
		if err := s.PutNode(graph.Node{ID: id, Kind: parse.KindMethod, Name: name[strings.Index(name, ".")+1:], Path: file, Props: map[string]string{"start_line": "7"}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	edge := func(from, to graph.NodeID, typ graph.EdgeType) {
		if err := s.PutEdge(graph.Edge{From: from, To: to, Type: typ}); err != nil {
			t.Fatal(err)
		}
	}
	find := method("src/Repo.cs", "Repo.Find")
	ifind := method("src/IRepo.cs", "IRepo.Find")
	load := method("src/Service.cs", "Service.Load")
	get := method("src/Api.cs", "Api.Get")
	list := method("src/Api.cs", "Api.List")
	job := method("src/Job.cs", "Job.Run")
	loop := method("src/Loop.cs", "Loop.Again")
	test := method("tests/ServiceTests.cs", "ServiceTests.Loads")
	helper := method("src/Helper.cs", "Helper.ForTests")
	alone := method("src/Alone.cs", "Alone.Unused")
	for _, n := range []graph.Node{
		{ID: "operation:src/Api.cs#GET /items/{}", Kind: parse.KindOperation, Name: "GET /items/{}", Path: "src/Api.cs"},
		{ID: "module:src/Program.cs", Kind: parse.KindModule, Name: "Program", Path: "src/Program.cs"},
		{ID: "module:src/Other.cs", Kind: parse.KindModule, Name: "Other", Path: "src/Other.cs"},
		{ID: "func:src/Job.cs#Job.Run.inner", Kind: parse.KindFunction, Name: "inner", Path: "src/Job.cs"},
	} {
		if err := s.PutNode(n); err != nil {
			t.Fatal(err)
		}
	}
	edge(find, ifind, parse.EdgeImplements)
	edge(load, ifind, parse.EdgeCalls)
	edge(load, find, parse.EdgeCalls)
	edge(get, load, parse.EdgeCalls)
	edge(get, "operation:src/Api.cs#GET /items/{}", parse.EdgeImplements)
	edge(list, get, parse.EdgeCalls) // Get serves a route and is also called
	edge(job, "func:src/Job.cs#Job.Run.inner", parse.EdgeContains)
	edge("func:src/Job.cs#Job.Run.inner", load, parse.EdgeCalls)
	edge(loop, load, parse.EdgeCalls)
	edge(loop, loop, parse.EdgeCalls) // recursion is not a caller
	edge(test, load, parse.EdgeCalls)
	edge(helper, load, parse.EdgeCalls)
	edge(test, helper, parse.EdgeCalls) // only a test calls it
	edge("module:src/Program.cs", load, parse.EdgeCalls)
	edge("module:src/Other.cs", "module:src/Program.cs", parse.EdgeImports)

	show := func(seed graph.NodeID, depth, limit int) string {
		t.Helper()
		res, err := rank.EntryPoints(s, seed, depth, limit)
		if err != nil {
			t.Fatal(err)
		}
		l := res.Entries()
		var out []string
		for _, f := range l.Files {
			for _, e := range f.Entries {
				out = append(out, fmt.Sprintf("%s [%s] %d %s", e.Name, e.Route, e.Hops, e.Through))
			}
		}
		out = append(out, fmt.Sprintf("entries=%d tests=%d truncated=%v note=%q", l.Entries, l.Tests, l.Truncated, l.Note))
		return strings.Join(out, "\n")
	}
	want := `Api.List [] 3 Api.Get
Api.Get [GET /items/{}] 2 Service.Load
Helper.ForTests [] 2 Service.Load
Job.Run [] 2 Service.Load
Loop.Again [] 2 Service.Load
Program [] 2 Service.Load
entries=6 tests=1 truncated=false note=""`
	sortLines := func(s string) string {
		xs := strings.Split(s, "\n")
		for i := range xs {
			for j := i + 1; j < len(xs); j++ {
				if xs[j] < xs[i] {
					xs[i], xs[j] = xs[j], xs[i]
				}
			}
		}
		return strings.Join(xs, "\n")
	}
	if got := show(find, 0, 100); sortLines(got) != sortLines(want) {
		t.Errorf("Repo.Find:\n%s\nwant:\n%s", got, want)
	}
	// The interface method: what implements it is not where a chain starts.
	if got := show(ifind, 0, 100); sortLines(got) != sortLines(want) {
		t.Errorf("IRepo.Find:\n%s\nwant:\n%s", got, want)
	}
	// A route handler reaches itself.
	if got, want := show(get, 0, 100), "Api.Get [GET /items/{}] 0 \nApi.List [] 1 \nentries=2 tests=0 truncated=false note=\"\""; got != want {
		t.Errorf("Api.Get:\n%s\nwant:\n%s", got, want)
	}
	if got := show(find, 0, 1); !strings.Contains(got, "truncated=true") {
		t.Errorf("limit 1: %s", got)
	}
	// A depth that stops the walk says so and names nothing as uncalled at it.
	if got, want := show(find, 2, 100), `Api.Get [GET /items/{}] 2 Service.Load
entries=1 tests=1 truncated=false note="Followed for 2 hops only: chains that go on after that are not listed. Leave the depth out to follow them to the end."`; got != want {
		t.Errorf("depth 2:\n%s\nwant:\n%s", got, want)
	}
	if got := show(alone, 0, 100); !strings.Contains(got, "No use outside test files") {
		t.Errorf("Alone.Unused: %s", got)
	}
}

// A function that top-level code only hands over (a Django view in urls.py)
// is where a chain starts. One that another function hands over is not.
func TestEntryPointsHandedOver(t *testing.T) {
	s := memory.New()
	put := func(id, kind, name, path string) graph.NodeID {
		mustPut(t, s, graph.Node{ID: graph.NodeID(id), Kind: kind, Name: name, Path: path})
		return graph.NodeID(id)
	}
	load := put("func:app/db.py#load", parse.KindFunction, "load", "app/db.py")
	view := put("func:app/views.py#show", parse.KindFunction, "show", "app/views.py")
	flow := put("func:app/flows.py#flow", parse.KindFunction, "flow", "app/flows.py")
	create := put("func:app/api.py#create", parse.KindFunction, "create", "app/api.py")
	urls := put("module:app/urls.py", parse.KindModule, "urls", "app/urls.py")
	edge := func(from, to graph.NodeID, props map[string]string) {
		if err := s.PutEdge(graph.Edge{From: from, To: to, Type: parse.EdgeCalls, Props: props}); err != nil {
			t.Fatal(err)
		}
	}
	passed := map[string]string{parse.PropMatch: parse.MatchMethodGroup}
	edge(view, load, nil)
	edge(flow, load, nil)
	edge(urls, view, passed)
	edge(create, flow, passed)
	// A class body that hands a function over runs when the file is imported,
	// not when the class is used.
	hook := put("func:app/hooks.py#hook", parse.KindFunction, "hook", "app/hooks.py")
	admin := put("type:app/admin.py#Admin", parse.KindType, "Admin", "app/admin.py")
	site := put("func:app/site.py#site", parse.KindFunction, "site", "app/site.py")
	edge(hook, load, nil)
	edge(admin, hook, passed)
	edge(site, admin, nil)
	save := put("method:app/admin.py#Admin.save", parse.KindMethod, "save", "app/admin.py")
	mustEdge(t, s, graph.Edge{From: admin, To: save, Type: parse.EdgeContains})
	edge(put("func:app/jobs.py#job", parse.KindFunction, "job", "app/jobs.py"), save, nil)
	for seed, want := range map[graph.NodeID]string{
		load: "app/api.py:create app/hooks.py:hook app/views.py:show",
		view: "app/urls.py:urls",
		hook: "app/admin.py:Admin",
	} {
		res, err := rank.EntryPoints(s, seed, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range res.Entries().Files {
			for _, e := range f.Entries {
				got = append(got, f.Path+":"+e.Name)
			}
		}
		sort.Strings(got)
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %v, want %s", seed, got, want)
		}
	}
}
