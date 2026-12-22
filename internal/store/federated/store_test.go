package federated_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/federated"
	"github.com/keelwright-hq/synapse/internal/store/memory"
	"github.com/keelwright-hq/synapse/internal/uri"
)

func writeGo(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func indexTwinRepos(t *testing.T) (api, worker *memory.Store, root string) {
	t.Helper()
	root = t.TempDir()
	writeGo(t, filepath.Join(root, "svc", "handler.go"), "package svc\n\nfunc Handle() {}\n")

	api = memory.New()
	worker = memory.New()
	if _, err := index.New(api).Run(root, index.Options{Repo: "api", Workers: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := index.New(worker).Run(root, index.Options{Repo: "worker", Workers: 1}); err != nil {
		t.Fatal(err)
	}
	return api, worker, root
}

func TestFederatedURIScopedVsAll(t *testing.T) {
	api, worker, _ := indexTwinRepos(t)
	fed, err := federated.New([]federated.Member{
		{Name: "api", Store: api},
		{Name: "worker", Store: worker},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer fed.Close()

	uAPI := "repo://api/svc/handler.go#func:Handle"
	uWorker := "repo://worker/svc/handler.go#func:Handle"

	// Ambiguous Phase-1 id across members (before any URI pin).
	id := graph.NodeID("func:svc/handler.go#Handle")
	if _, err := fed.GetNode(id); !errors.Is(err, graph.ErrConflict) {
		t.Fatalf("want conflict for shared Phase-1 id, got %v", err)
	}

	if _, err := fed.GetNodeByURI(uAPI); err != nil {
		t.Fatal(err)
	}
	if _, err := fed.GetNodeByURI(uWorker); err != nil {
		t.Fatal(err)
	}

	seed, err := rank.ResolveSeed(fed, uAPI)
	if err != nil {
		t.Fatal(err)
	}
	res, err := rank.Neighborhood(fed, seed, rank.Options{Depth: 1, MaxNodes: 16})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) == 0 {
		t.Fatal("expected neighborhood hits after URI pin")
	}
}

func TestFederatedAmbiguousName(t *testing.T) {
	api, worker, _ := indexTwinRepos(t)
	fed, err := federated.New([]federated.Member{
		{Name: "api", Store: api},
		{Name: "worker", Store: worker},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer fed.Close()

	_, err = rank.ResolveSeed(fed, "Handle")
	if err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("want ambiguous name error, got %v", err)
	}
}

// A name lookup scoped to one member must read that member's edges: every
// member has its own node for an external type, under one ID.
func TestFederatedScopedSeedPrefersStub(t *testing.T) {
	member := func(repo string) *memory.Store {
		root := t.TempDir()
		writeGo(t, filepath.Join(root, "src", "IFoo.cs"), "// public interface IFoo { }\n")
		writeGo(t, filepath.Join(root, "src", "User.cs"), "namespace App { public class User { private readonly IFoo _foo; } }\n")
		s := memory.New()
		if _, err := index.New(s).Run(root, index.Options{Repo: repo, Workers: 1}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	fed, err := federated.New([]federated.Member{
		{Name: "api", Store: member("api")},
		{Name: "worker", Store: member("worker")},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer fed.Close()

	seed, err := rank.ResolveSeedInRepo(fed, "worker", "IFoo")
	if err != nil || seed != index.ExternalTypeID("IFoo") {
		t.Fatalf("scoped seed = %s, %v", seed, err)
	}
	if got := fed.PinnedRepo(seed); got != "worker" {
		t.Fatalf("pinned to %q", got)
	}
	seed, err = rank.ResolveSeedInRepo(fed, "worker", "src/User.cs")
	if err != nil || seed != "module:src/User.cs" || fed.PinnedRepo(seed) != "worker" {
		t.Fatalf("scoped path seed = %s in %q, %v", seed, fed.PinnedRepo(seed), err)
	}
	// Without a scope both members' stubs match: a list, not a guess.
	var amb *rank.AmbiguousError
	if _, err := rank.ResolveSeed(fed, "IFoo"); !errors.As(err, &amb) || amb.Total != 2 {
		t.Fatalf("unscoped: %v", err)
	}
}

func TestFederatedForEachMerges(t *testing.T) {
	api, worker, _ := indexTwinRepos(t)
	fed, err := federated.New([]federated.Member{
		{Name: "api", Store: api},
		{Name: "worker", Store: worker},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer fed.Close()

	uris := map[string]bool{}
	err = fed.ForEachNode(func(n graph.Node) bool {
		if u := n.Props[uri.PropKey]; u != "" {
			uris[u] = true
		}
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	if !uris["repo://api/svc/handler.go#func:Handle"] || !uris["repo://worker/svc/handler.go#func:Handle"] {
		t.Fatalf("uris=%v", uris)
	}
}

func TestFederatedWritesRejected(t *testing.T) {
	s := memory.New()
	fed, err := federated.New([]federated.Member{{Name: "api", Store: s}})
	if err != nil {
		t.Fatal(err)
	}
	if err := fed.PutNode(graph.Node{ID: "x"}); err == nil {
		t.Fatal("expected write error")
	}
}

func TestSessionIsolatesPins(t *testing.T) {
	api, worker, _ := indexTwinRepos(t)
	base, err := federated.New([]federated.Member{
		{Name: "api", Store: api},
		{Name: "worker", Store: worker},
	})
	if err != nil {
		t.Fatal(err)
	}

	uAPI := "repo://api/svc/handler.go#func:Handle"
	uWorker := "repo://worker/svc/handler.go#func:Handle"
	id := graph.NodeID("func:svc/handler.go#Handle")

	s1 := base.Session()
	if _, err := s1.GetNodeByURI(uAPI); err != nil {
		t.Fatal(err)
	}
	// s1 pinned Handle → api; same Phase-1 id still works on s1.
	if n, err := s1.GetNode(id); err != nil || n.Props[uri.PropKey] != uAPI {
		t.Fatalf("s1 GetNode: %+v %v", n, err)
	}

	// Fresh session has no pins — ambiguous id still conflicts.
	s2 := base.Session()
	if _, err := s2.GetNode(id); !errors.Is(err, graph.ErrConflict) {
		t.Fatalf("s2 want conflict, got %v", err)
	}
	if _, err := s2.GetNodeByURI(uWorker); err != nil {
		t.Fatal(err)
	}
	if n, err := s2.GetNode(id); err != nil || n.Props[uri.PropKey] != uWorker {
		t.Fatalf("s2 GetNode: %+v %v", n, err)
	}

	// Concurrent sessions against long-lived members must not interfere.
	const n = 32
	errCh := make(chan error, n*2)
	for i := 0; i < n; i++ {
		go func() {
			s := base.Session()
			seed, err := rank.ResolveSeed(s, uAPI)
			if err != nil {
				errCh <- err
				return
			}
			_, err = rank.Neighborhood(s, seed, rank.Options{Depth: 1, MaxNodes: 16})
			errCh <- err
		}()
		go func() {
			s := base.Session()
			seed, err := rank.ResolveSeed(s, uWorker)
			if err != nil {
				errCh <- err
				return
			}
			_, err = rank.Neighborhood(s, seed, rank.Options{Depth: 1, MaxNodes: 16})
			errCh <- err
		}()
	}
	for i := 0; i < n*2; i++ {
		if err := <-errCh; err != nil {
			t.Fatal(err)
		}
	}
}

func TestMaxShardsWarnsAndTruncates(t *testing.T) {
	members := make([]federated.Member, 0, 3)
	for _, name := range []string{"a", "b", "c"} {
		s := memory.New()
		_ = s.PutNode(graph.Node{ID: graph.NodeID("file:" + name), Kind: "file", Name: name,
			Props: map[string]string{uri.PropKey: "repo://" + name + "/" + name + "#file"}})
		members = append(members, federated.Member{Name: name, Store: s})
	}
	fed, err := federated.NewWithOptions(members, federated.Options{MaxShards: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer fed.Close()
	if got := fed.MemberNames(); len(got) != 2 {
		t.Fatalf("members=%v", got)
	}
	warns := fed.TakeWarnings()
	if len(warns) == 0 || !strings.Contains(warns[0], "max shards") {
		t.Fatalf("warnings=%v", warns)
	}
}

type slowStore struct {
	graph.Store
	delay time.Duration
}

func (s slowStore) GetNodeByURI(repoURI string) (graph.Node, error) {
	time.Sleep(s.delay)
	return s.Store.GetNodeByURI(repoURI)
}

func (s slowStore) GetNode(id graph.NodeID) (graph.Node, error) {
	time.Sleep(s.delay)
	return s.Store.GetNode(id)
}

func TestLookupTimeout(t *testing.T) {
	inner := memory.New()
	_ = inner.PutNode(graph.Node{ID: "file:x", Kind: "file", Name: "x",
		Props: map[string]string{uri.PropKey: "repo://slow/x#file"}})
	fed, err := federated.NewWithOptions([]federated.Member{
		{Name: "slow", Store: slowStore{Store: inner, delay: 50 * time.Millisecond}},
		{Name: "other", Store: slowStore{Store: memory.New(), delay: 50 * time.Millisecond}},
	}, federated.Options{LookupTimeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer fed.Close()
	_, err = fed.GetNodeByURI("repo://missing/x#file")
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("want timeout, got %v", err)
	}
}

func TestFederatedCollidingNodeIDsAcrossReposInNeighborhoodAndResolveAPI(t *testing.T) {
	apiRoot := t.TempDir()
	workerRoot := t.TempDir()

	writeGo(t, filepath.Join(apiRoot, "openapi.yaml"), `openapi: 3.0.3
info:
  title: Users API
  version: "1.0"
paths:
  /users:
    get:
      operationId: Users
      responses:
        "200":
          description: ok
`)
	writeGo(t, filepath.Join(apiRoot, "svc", "handler.go"), "package svc\n\nfunc Users() string { return \"from-api\" }\n")
	writeGo(t, filepath.Join(workerRoot, "svc", "handler.go"), "package svc\n\nfunc Users() string { return \"/users\" }\n")

	apiStore := memory.New()
	workerStore := memory.New()
	overlayStore := memory.New()

	if _, err := index.New(apiStore).Run(apiRoot, index.Options{Repo: "api", Workers: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := index.New(workerStore).Run(workerRoot, index.Options{Repo: "worker", Workers: 1}); err != nil {
		t.Fatal(err)
	}
	// Simulate cross-repo contract edge in overlay (worker Users -> api GET /users)
	// and same-repo implements edge in apiStore (api Users -> api GET /users)
	opNode, err := apiStore.GetNodeByURI("repo://api/openapi.yaml#operation:GET /users")
	if err != nil {
		t.Fatal(err)
	}
	workerFn, err := workerStore.GetNodeByURI("repo://worker/svc/handler.go#func:Users")
	if err != nil {
		t.Fatal(err)
	}
	_ = apiStore.PutEdge(graph.Edge{
		From: "func:svc/handler.go#Users",
		To:   opNode.ID,
		Type: "implements",
		Props: map[string]string{
			"match":      "operation_id",
			"provenance": "INFERRED",
		},
	})
	_ = overlayStore.PutNode(graph.Node{ID: graph.NodeID(workerFn.Props[uri.PropKey]), Kind: "symbol", Name: workerFn.Props[uri.PropKey]})
	_ = overlayStore.PutNode(graph.Node{ID: graph.NodeID(opNode.Props[uri.PropKey]), Kind: "symbol", Name: opNode.Props[uri.PropKey]})
	_ = overlayStore.PutEdge(graph.Edge{
		From: graph.NodeID(workerFn.Props[uri.PropKey]),
		To:   graph.NodeID(opNode.Props[uri.PropKey]),
		Type: "consumes",
		Props: map[string]string{
			"match":      "operation_id",
			"provenance": "INFERRED",
		},
	})

	fed, err := federated.NewWithOptions([]federated.Member{
		{Name: "api", Store: apiStore},
		{Name: "worker", Store: workerStore},
	}, federated.Options{Overlay: overlayStore})
	if err != nil {
		t.Fatal(err)
	}
	defer fed.Close()

	apiRes, err := rank.ResolveAPI(fed, "GET /users")
	if err != nil {
		t.Fatal(err)
	}
	if len(apiRes.Providers) != 1 || apiRes.Providers[0].RepoURI != "repo://api/svc/handler.go#func:Users" {
		t.Fatalf("providers=%+v", apiRes.Providers)
	}
	if len(apiRes.Consumers) != 1 || apiRes.Consumers[0].RepoURI != "repo://worker/svc/handler.go#func:Users" {
		t.Fatalf("consumers=%+v", apiRes.Consumers)
	}

	s := fed.Session()
	seed, err := rank.ResolveSeed(s, "repo://api/openapi.yaml#operation:GET /users")
	if err != nil {
		t.Fatal(err)
	}
	nb, err := rank.Neighborhood(s, seed, rank.Options{
		Depth:    2,
		MaxNodes: 32,
		RepoRoots: map[string]string{
			"api":    apiRoot,
			"worker": workerRoot,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	hitByURI := map[string]rank.Hit{}
	for _, h := range nb.Hits {
		if h.RepoURI != "" {
			hitByURI[h.RepoURI] = h
		}
	}
	for _, wantURI := range []string{
		"repo://api/svc/handler.go#func:Users",
		"repo://worker/svc/handler.go#func:Users",
	} {
		if _, ok := hitByURI[wantURI]; !ok {
			t.Fatalf("missing %s in neighborhood hits: %+v", wantURI, nb.Hits)
		}
	}
	// Each repo's package container repeats a file its own func hit already
	// names, so it is left out per repo, not merged across the colliding IDs.
	for _, dropped := range []string{
		"repo://api/svc/handler.go#package:svc",
		"repo://worker/svc/handler.go#package:svc",
	} {
		if _, ok := hitByURI[dropped]; ok {
			t.Fatalf("covered container %s should be left out: %+v", dropped, nb.Hits)
		}
	}
	if !strings.Contains(hitByURI["repo://api/svc/handler.go#func:Users"].Snippet, "from-api") {
		t.Fatalf("api snippet mismatch: %q", hitByURI["repo://api/svc/handler.go#func:Users"].Snippet)
	}
	if !strings.Contains(hitByURI["repo://worker/svc/handler.go#func:Users"].Snippet, "/users") {
		t.Fatalf("worker snippet mismatch: %q", hitByURI["repo://worker/svc/handler.go#func:Users"].Snippet)
	}
}


// The overlay-only lookups return exactly the cross-member part of
// InEdgesInRepo and OutEdgesInRepo.
func TestOverlayEdgesAreCrossMemberPart(t *testing.T) {
	put := func(s graph.Store, id, repo string) graph.Node {
		t.Helper()
		n := graph.Node{ID: graph.NodeID(id), Kind: "function", Name: id}
		if repo != "" {
			n.Props = map[string]string{uri.PropKey: "repo://" + repo + "/a.go#func:" + id}
		}
		if err := s.PutNode(n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	link := func(s graph.Store, from, to string) {
		t.Helper()
		if err := s.PutEdge(graph.Edge{From: graph.NodeID(from), To: graph.NodeID(to), Type: "triggers"}); err != nil {
			t.Fatal(err)
		}
	}
	api, web, overlay := memory.New(), memory.New(), memory.New()
	handle := put(api, "Handle", "api")
	put(api, "Local", "api")
	send := put(web, "Send", "web")
	link(api, "Local", "Handle")
	put(overlay, "repo://api/a.go#func:Handle", "")
	put(overlay, "repo://web/a.go#func:Send", "")
	link(overlay, "repo://web/a.go#func:Send", "repo://api/a.go#func:Handle")

	fed, err := federated.NewWithOverlay([]federated.Member{{Name: "api", Store: api}, {Name: "web", Store: web}}, overlay)
	if err != nil {
		t.Fatal(err)
	}
	all, err := fed.InEdgesInRepo("api", "Handle", "triggers")
	if err != nil || len(all) != 2 {
		t.Fatalf("InEdgesInRepo = %v, %v; want the local and the overlay edge", all, err)
	}
	in, err := fed.OverlayInEdgesInRepo("api", handle, "triggers")
	if err != nil || !reflect.DeepEqual(in, all[1:]) {
		t.Errorf("OverlayInEdgesInRepo = %v, %v; want %v", in, err, all[1:])
	}
	all, err = fed.OutEdgesInRepo("web", "Send", "triggers")
	if err != nil || len(all) != 1 {
		t.Fatalf("OutEdgesInRepo = %v, %v; want the overlay edge", all, err)
	}
	out, err := fed.OverlayOutEdgesInRepo("web", send, "triggers")
	if err != nil || !reflect.DeepEqual(out, all) {
		t.Errorf("OverlayOutEdgesInRepo = %v, %v; want %v", out, err, all)
	}
	if _, err := fed.OverlayInEdgesInRepo("nope", handle, "triggers"); !errors.Is(err, graph.ErrNotFound) {
		t.Errorf("unknown member: %v, want ErrNotFound", err)
	}
}
