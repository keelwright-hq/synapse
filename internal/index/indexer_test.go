package index_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/badger"
	"github.com/keelwright-hq/synapse/internal/store/memory"
)

func TestIndexerSkipUnchangedAndDelete(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a.go")
	b := filepath.Join(root, "b.go")
	writeGo(t, a, "package sample\n\nfunc Alpha() {}\n")
	writeGo(t, b, "package sample\n\nfunc Beta() {}\n")

	store := memory.New()
	idx := index.New(store)

	stats, err := idx.Run(root, index.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Processed != 2 || stats.Skipped != 0 || stats.Deleted != 0 {
		t.Fatalf("first run stats=%+v", stats)
	}
	if _, err := store.GetNode("func:a.go#Alpha"); err != nil {
		t.Fatalf("Alpha missing: %v", err)
	}

	stats, err = idx.Run(root, index.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Processed != 0 || stats.Skipped != 2 {
		t.Fatalf("second run should skip, got %+v", stats)
	}

	writeGo(t, a, "package sample\n\nfunc Alpha() {}\n\nfunc Alpha2() {}\n")
	stats, err = idx.Run(root, index.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Processed != 1 || stats.Skipped != 1 {
		t.Fatalf("edit run stats=%+v", stats)
	}
	if _, err := store.GetNode("func:a.go#Alpha2"); err != nil {
		t.Fatalf("Alpha2 missing: %v", err)
	}

	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	stats, err = idx.Run(root, index.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Deleted != 1 {
		t.Fatalf("delete run stats=%+v", stats)
	}
	if _, err := store.GetNode("func:b.go#Beta"); err != graph.ErrNotFound {
		t.Fatalf("Beta should be gone, err=%v", err)
	}
	if _, err := store.GetNode("file:b.go"); err != graph.ErrNotFound {
		t.Fatalf("file:b.go should be gone, err=%v", err)
	}
}

func TestIndexerBadgerEditDeleteRace(t *testing.T) {
	root := t.TempDir()
	writeGo(t, filepath.Join(root, "one.go"), "package p\n\nfunc One() {}\n")
	writeGo(t, filepath.Join(root, "two.go"), "package p\n\nfunc Two() {}\n")

	store, err := badger.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	idx := index.New(store)
	if _, err := idx.Run(root, index.Options{Workers: 4}); err != nil {
		t.Fatal(err)
	}
	writeGo(t, filepath.Join(root, "one.go"), "package p\n\nfunc One() {}\n\nfunc OneB() {}\n")
	if err := os.Remove(filepath.Join(root, "two.go")); err != nil {
		t.Fatal(err)
	}
	stats, err := idx.Run(root, index.Options{Workers: 4})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Processed < 1 || stats.Deleted != 1 {
		t.Fatalf("stats=%+v", stats)
	}
	if _, err := store.GetNode("func:one.go#OneB"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetNode("func:two.go#Two"); err != graph.ErrNotFound {
		t.Fatalf("two.go nodes linger: %v", err)
	}
}

func writeGo(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestIndexerProcessesJavaScript(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.js"), []byte(`function hello() { console.log("hi") }`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := memory.New()
	stats, err := index.New(store).Run(root, index.Options{Workers: 1, Repo: "jsdemo"})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Processed < 1 {
		t.Fatalf("want processed>=1, got %+v", stats)
	}
	if _, err := store.GetNode("func:app.js#hello"); err != nil {
		t.Fatalf("hello missing: %v", err)
	}
}

func TestIndexerResolvesCallsAndIncrementalUpdates(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a.go")
	b := filepath.Join(root, "b.go")
	writeGo(t, a, "package sample\n\nfunc Caller() {\n\tHelper()\n\tExternalFn()\n}\n")
	writeGo(t, b, "package sample\n\nfunc Helper() {}\n")

	store := memory.New()
	idx := index.New(store)
	if _, err := idx.Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}

	inEdges, err := store.InEdges("func:b.go#Helper", "calls")
	if err != nil {
		t.Fatal(err)
	}
	if len(inEdges) != 1 || inEdges[0].From != "func:a.go#Caller" {
		t.Fatalf("expected Caller -> func:b.go#Helper calls edge, got %+v", inEdges)
	}
	if _, err := store.GetNode("symbol:Helper"); err != graph.ErrNotFound {
		t.Fatalf("expected resolved symbol:Helper placeholder to be pruned, got err=%v", err)
	}
	if _, err := store.GetNode("symbol:ExternalFn"); err != nil {
		t.Fatalf("expected unresolved symbol:ExternalFn to remain, got err=%v", err)
	}

	// Delete b.go and re-run incrementally (a.go is skipped); symbol:Helper should be restored.
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	stats, err := idx.Run(root, index.Options{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Skipped != 1 || stats.Deleted != 1 {
		t.Fatalf("unexpected incremental stats=%+v", stats)
	}
	symEdges, err := store.InEdges("symbol:Helper", "calls")
	if err != nil {
		t.Fatal(err)
	}
	if len(symEdges) != 1 || symEdges[0].From != "func:a.go#Caller" {
		t.Fatalf("expected Caller -> symbol:Helper to be restored after deleting b.go, got %+v", symEdges)
	}
}

func TestIndexerQualifiedCallDoesNotBindLocalDefinition(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "util"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeGo(t, filepath.Join(root, "a.go"), `package main

import (
	"fmt"
	"example.com/demo/util"
)

func Println(s string) {}

func main() {
	fmt.Println("hi")
	fmt.Printf("hi")
	fmt.Sprintln("hi")
	util.Helper()
}
`)
	writeGo(t, filepath.Join(root, "b.go"), "package main\n\nfunc Printf(s string) {}\n")
	writeGo(t, filepath.Join(root, "sub", "c.go"), "package sub\n\nfunc Sprintln(s string) {}\n")
	writeGo(t, filepath.Join(root, "util", "helper.go"), "package util\n\nfunc Helper() {}\n")

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}

	for _, localDef := range []graph.NodeID{
		"func:a.go#Println",
		"func:b.go#Printf",
		"func:sub/c.go#Sprintln",
	} {
		inEdges, err := store.InEdges(localDef, "calls")
		if err != nil {
			t.Fatal(err)
		}
		if len(inEdges) != 0 {
			t.Fatalf("expected no calls to %s from fmt.*, got %+v", localDef, inEdges)
		}
	}

	for _, unresolvedSym := range []graph.NodeID{
		"symbol:fmt.Println",
		"symbol:fmt.Printf",
		"symbol:fmt.Sprintln",
	} {
		inEdges, err := store.InEdges(unresolvedSym, "calls")
		if err != nil {
			t.Fatal(err)
		}
		if len(inEdges) != 1 || inEdges[0].From != "func:a.go#main" {
			t.Fatalf("expected main -> %s to remain unresolved, got %+v", unresolvedSym, inEdges)
		}
	}

	utilEdges, err := store.InEdges("func:util/helper.go#Helper", "calls")
	if err != nil {
		t.Fatal(err)
	}
	if len(utilEdges) != 1 || utilEdges[0].From != "func:a.go#main" {
		t.Fatalf("expected main -> func:util/helper.go#Helper via imported package, got %+v", utilEdges)
	}
}

func TestIndexerImportDoesNotMatchRepoFilename(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "util"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "other"), 0o755); err != nil {
		t.Fatal(err)
	}

	writeGo(t, filepath.Join(root, "main.go"), `package main

import "fmt"

func main() {
	Sprintf("hi")
	fmt.Sprintf("hi")
}
`)
	writeGo(t, filepath.Join(root, "util", "fmt.go"), "package util\n\nfunc Sprintf(s string) {}\n")
	writeGo(t, filepath.Join(root, "other", "str.go"), "package other\n\nfunc Sprintf(s string) {}\n")

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}

	inEdges, err := store.InEdges("func:util/fmt.go#Sprintf", "calls")
	if err != nil {
		t.Fatal(err)
	}
	if len(inEdges) != 0 {
		t.Fatalf("expected import \"fmt\" not to select util/fmt.go, got incoming calls %+v", inEdges)
	}

	for _, sym := range []graph.NodeID{"symbol:Sprintf", "symbol:fmt.Sprintf"} {
		symEdges, err := store.InEdges(sym, "calls")
		if err != nil {
			t.Fatal(err)
		}
		if len(symEdges) != 1 || symEdges[0].From != "func:main.go#main" {
			t.Fatalf("expected %s to remain unresolved, got %+v", sym, symEdges)
		}
	}
}

func TestIndexerFileNodeNameIsRelativeBasenameAndRespectsGitignore(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "third_party"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "ignored"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeGo(t, filepath.Join(root, ".gitignore"), "ignored/\n")
	writeGo(t, filepath.Join(root, "sub", "hello.go"), "package sub\n\nfunc Hello() { println(\"hi\") }\n")
	writeGo(t, filepath.Join(root, "third_party", "vendored.go"), "package tp\n\nfunc Vendored() {}\n")
	writeGo(t, filepath.Join(root, "ignored", "skip.go"), "package ig\n\nfunc Skip() {}\n")

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}

	fn, err := store.GetNode("file:sub/hello.go")
	if err != nil {
		t.Fatalf("missing file:sub/hello.go: %v", err)
	}
	if fn.Name != "hello.go" {
		t.Fatalf("file node Name=%q, want %q", fn.Name, "hello.go")
	}
	if strings.Contains(fn.Name, root) || strings.Contains(fn.Path, root) {
		t.Fatalf("file node leaked absolute root path: %+v", fn)
	}
	sym, err := store.GetNode("symbol:println")
	if err != nil {
		t.Fatalf("missing symbol:println: %v", err)
	}
	if sym.Path != "" {
		t.Fatalf("expected shared symbol node to have empty Path, got %q", sym.Path)
	}
	if _, err := store.GetNode("file:third_party/vendored.go"); err != graph.ErrNotFound {
		t.Fatalf("expected third_party file to be ignored, got err=%v", err)
	}
	if _, err := store.GetNode("file:ignored/skip.go"); err != graph.ErrNotFound {
		t.Fatalf("expected gitignored file to be ignored, got err=%v", err)
	}
}

func TestIndexerResolvesSwiftCallsAcrossFiles(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"App", "Services", "Models", "Extensions"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeGo(t, filepath.Join(root, "Models", "Temperature.swift"), `struct Temperature {
    let value: Double
    func summary() -> String {
        _ = self.rounded()
        return label()
    }
}
`)
	writeGo(t, filepath.Join(root, "Models", "Wind.swift"), `struct Wind {
    func label() -> String { "" }
}
`)
	writeGo(t, filepath.Join(root, "Services", "NotificationService.swift"), `final class NotificationService {
    static let shared = NotificationService()
    func reconcile() {}
}
`)
	writeGo(t, filepath.Join(root, "Services", "Store.swift"), `final class Store {
    func refreshAll() {}
}
`)
	writeGo(t, filepath.Join(root, "App", "ViewModel.swift"), `final class ViewModel {
    let store = Store()
    func refreshAll() {
        self.store.refreshAll()
    }
    func load() {
        let t = Temperature(value: 1)
        NotificationService.shared.reconcile()
        self.store.refreshAll()
        JSONDecoder().decodeThing()
        self.decodeThing()
        Temperature.decodeThing()
        "literal".decodeThing()
        Date()
        _ = Double(2)
    }
}
`)
	writeGo(t, filepath.Join(root, "App", "Other.swift"), `final class Other {
    func decodeThing() {}
}
`)
	// Extensions are not definitions: Temperature keeps one constructible type,
	// and an extension of an external type does not capture Double(...) calls.
	// Putting Temperature+Format in Extensions/ also verifies that Temperature.summary's
	// bare label() call resolves to Temperature.label across directories rather than
	// same-directory Wind.label in Models/.
	writeGo(t, filepath.Join(root, "Extensions", "Temperature+Format.swift"), `extension Temperature {
    func label() -> String { "" }
    func rounded() -> Temperature { self }
}
extension Double {
    func roundedHalf() -> Double { self }
}
`)

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	caller := graph.NodeID("method:App/ViewModel.swift#ViewModel.load")
	out, err := store.OutEdges(caller, "calls")
	if err != nil {
		t.Fatal(err)
	}
	got := map[graph.NodeID]bool{}
	for _, e := range out {
		got[e.To] = true
	}
	for _, want := range []graph.NodeID{
		"type:Models/Temperature.swift#Temperature",
		"method:Services/NotificationService.swift#NotificationService.reconcile",
		"method:Services/Store.swift#Store.refreshAll",
		"symbol:JSONDecoder.decodeThing",
		"symbol:self.decodeThing",
		"symbol:Temperature.decodeThing",
		"symbol:_.decodeThing",
		"symbol:Date",
		"symbol:Double",
	} {
		if !got[want] {
			t.Errorf("missing calls edge %s -> %s (got %v)", caller, want, got)
		}
	}
	if got["method:App/Other.swift#Other.decodeThing"] {
		t.Errorf("call on external/unrelated receiver bound to Other.decodeThing")
	}
	if got["method:App/ViewModel.swift#ViewModel.refreshAll"] {
		t.Errorf("self.store.refreshAll() falsely bound to ViewModel.refreshAll instead of Store.refreshAll")
	}

	wrapperCaller := graph.NodeID("method:App/ViewModel.swift#ViewModel.refreshAll")
	wrapperOut, err := store.OutEdges(wrapperCaller, "calls")
	if err != nil {
		t.Fatal(err)
	}
	if len(wrapperOut) != 1 || wrapperOut[0].To != "method:Services/Store.swift#Store.refreshAll" {
		t.Errorf("expected ViewModel.refreshAll -> Store.refreshAll, got %+v", wrapperOut)
	}

	tempSummary := graph.NodeID("method:Models/Temperature.swift#Temperature.summary")
	tempOut, err := store.OutEdges(tempSummary, "calls")
	if err != nil {
		t.Fatal(err)
	}
	tempGot := map[graph.NodeID]bool{}
	for _, e := range tempOut {
		tempGot[e.To] = true
	}
	for _, want := range []graph.NodeID{
		"method:Extensions/Temperature+Format.swift#Temperature.label",
		"method:Extensions/Temperature+Format.swift#Temperature.rounded",
	} {
		if !tempGot[want] {
			t.Errorf("expected Temperature.summary -> %s in extension, got %+v", want, tempOut)
		}
	}
}

func TestIndexerBareCallInMethodPrefersFunctionWithoutImplicitSelf(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "srv"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Python and Go never resolve a bare call inside a method to self.method.
	writeGo(t, filepath.Join(root, "app.py"), `def validate():
    pass

class Server:
    def validate(self):
        pass

    def start(self):
        validate()
`)
	writeGo(t, filepath.Join(root, "srv", "server.go"), "package srv\n\ntype Server struct{}\n\nfunc (s *Server) Start() { validate() }\n")
	writeGo(t, filepath.Join(root, "srv", "server_validate.go"), "package srv\n\nfunc (s *Server) validate() {}\n")
	writeGo(t, filepath.Join(root, "srv", "util.go"), "package srv\n\nfunc validate() {}\n")

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	for caller, want := range map[graph.NodeID]graph.NodeID{
		"method:app.py#Server.start":        "func:app.py#validate",
		"method:srv/server.go#Server.Start": "func:srv/util.go#validate",
	} {
		out, err := store.OutEdges(caller, "calls")
		if err != nil {
			t.Fatal(err)
		}
		if len(out) != 1 || out[0].To != want {
			t.Errorf("%s: want calls -> %s, got %+v", caller, want, out)
		}
	}
}

func TestIndexerSwiftConformerDoesNotBindToSiblingImplementation(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	// center.add is UNUserNotificationCenter's API; the only other repo `add`
	// is a test fake conforming to the same protocol and must not be chosen.
	writeGo(t, filepath.Join(root, "NotificationService.swift"), `protocol NotificationClient {
    func add(_ request: Int) async throws
}
struct SystemNotificationClient: NotificationClient {
    let center = UNUserNotificationCenter.current()
    func add(_ request: Int) async throws { try await center.add(request) }
}
`)
	writeGo(t, filepath.Join(root, "Tests", "FakeClient.swift"), `final class FakeNotificationClient: NotificationClient {
    func add(_ request: Int) async throws {}
}
`)
	// A property named after its type's suffix still resolves among same-named methods.
	writeGo(t, filepath.Join(root, "WeatherRepository.swift"), `final class WeatherRepository {
    func setProvider(_ p: Int) {}
}
`)
	writeGo(t, filepath.Join(root, "WeatherViewModel.swift"), `final class WeatherViewModel {
    let repository = WeatherRepository()
    func setProvider(_ p: Int) { repository.setProvider(p) }
}
`)

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	out, err := store.OutEdges("method:NotificationService.swift#SystemNotificationClient.add", "calls")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range out {
		if e.To == "method:Tests/FakeClient.swift#FakeNotificationClient.add" {
			t.Fatalf("production add bound to test fake: %+v", out)
		}
	}

	vm, err := store.OutEdges("method:WeatherViewModel.swift#WeatherViewModel.setProvider", "calls")
	if err != nil {
		t.Fatal(err)
	}
	if len(vm) != 1 || vm[0].To != "method:WeatherRepository.swift#WeatherRepository.setProvider" {
		t.Fatalf("repository.setProvider: want WeatherRepository.setProvider, got %+v", vm)
	}
}

func TestIndexerSwiftTypeEdgesAndImpactQueries(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"Models", "Weather", "App"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeGo(t, filepath.Join(root, "Weather", "Protocol.swift"), "protocol WeatherProviding {\n    func fetch() async throws -> Forecast\n}\n")
	writeGo(t, filepath.Join(root, "Models", "Forecast.swift"), "struct Forecast {\n    let high: Double\n}\n")
	writeGo(t, filepath.Join(root, "Weather", "Errors.swift"), "enum WeatherError: Error {\n    case offline\n}\n")
	writeGo(t, filepath.Join(root, "Weather", "Provider.swift"), `final class Provider: WeatherProviding {
    func fetch() async throws -> Forecast {
        throw WeatherError.offline
    }
}
`)
	writeGo(t, filepath.Join(root, "Weather", "Repository.swift"), `final class Repository {
    let provider: WeatherProviding
    init(provider: WeatherProviding) { self.provider = provider }
    func current() async throws -> Forecast { try await provider.fetch() }
}
`)
	writeGo(t, filepath.Join(root, "App", "ViewModel.swift"), `final class ViewModel {
    let repository: Repository
    init(repository: Repository) { self.repository = repository }
    func refresh() async { _ = try? await repository.current() }
}
`)
	writeGo(t, filepath.Join(root, "App", "Screen.swift"), `struct Screen {
    let model: ViewModel
    func onAppear() async { await model.refresh() }
}
`)

	// An extension in another file: its method belongs to Provider for queries.
	writeGo(t, filepath.Join(root, "Weather", "Provider+Cache.swift"), `extension Provider {
    func cached() -> WeatherError? { nil }
}
`)

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}

	// The bare name resolves to the declaration despite the module named after
	// Provider.swift and the extension in Provider+Cache.swift.
	seed, err := rank.ResolveSeed(store, "Provider")
	if err != nil || seed != "type:Weather/Provider.swift#Provider" {
		t.Fatalf("ResolveSeed(Provider) = %s, %v", seed, err)
	}

	// inherits: conformance resolves to the protocol; Error stays unresolved.
	in, err := store.InEdges("type:Weather/Protocol.swift#WeatherProviding", parse.EdgeInherits)
	if err != nil {
		t.Fatal(err)
	}
	if len(in) != 1 || in[0].From != "type:Weather/Provider.swift#Provider" {
		t.Fatalf("inherits edges into WeatherProviding = %+v", in)
	}
	if _, err := store.GetNode("symbol:Error"); err != graph.ErrNotFound {
		t.Fatalf("unresolved supertype became a node: %v", err)
	}

	// affected: everything that uses Forecast, by signature or by type.
	aff, err := rank.Affected(store, "type:Models/Forecast.swift#Forecast", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	var affPaths []string
	for _, f := range aff.Files {
		affPaths = append(affPaths, f.Path)
	}
	if strings.Join(affPaths, ",") != "Weather/Protocol.swift,Weather/Provider.swift,Weather/Repository.swift" {
		t.Fatalf("affected by Forecast = %v", affPaths)
	}

	// dependencies: what Provider's type and members use, grouped by file.
	deps, err := rank.Dependencies(store, "type:Weather/Provider.swift#Provider", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	var depPaths []string
	for _, f := range deps.Files {
		depPaths = append(depPaths, f.Path)
	}
	if strings.Join(depPaths, ",") != "Models/Forecast.swift,Weather/Errors.swift,Weather/Protocol.swift" {
		t.Fatalf("Provider dependencies = %v", depPaths)
	}
	// The extension's cached() uses WeatherError, so its file is affected.
	errAff, err := rank.Affected(store, "type:Weather/Errors.swift#WeatherError", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	var errAffPaths []string
	for _, f := range errAff.Files {
		errAffPaths = append(errAffPaths, f.Path)
	}
	if strings.Join(errAffPaths, ",") != "Weather/Provider+Cache.swift,Weather/Provider.swift" {
		t.Fatalf("affected by WeatherError = %v", errAffPaths)
	}
	cachedDeps, err := rank.Dependencies(store, "method:Weather/Provider+Cache.swift#Provider.cached", 1, 0)
	if err != nil || len(cachedDeps.Files) != 1 || cachedDeps.Files[0].Path != "Weather/Errors.swift" {
		t.Fatalf("extension method dependencies = %+v, %v", cachedDeps.Files, err)
	}

	// path: Screen.onAppear -> ViewModel.refresh -> Repository.current (a member of the target).
	p, err := rank.ShortestPath(store, "method:App/Screen.swift#Screen.onAppear", "type:Weather/Repository.swift#Repository", 0)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, st := range p.Steps {
		steps = append(steps, st.Name)
	}
	if strings.Join(steps, " -> ") != "Screen.onAppear -> ViewModel.refresh -> Repository.current" {
		t.Fatalf("path = %v", steps)
	}

	// Re-indexing after removing the protocol prunes the stale inherits edge.
	if err := os.Remove(filepath.Join(root, "Weather", "Protocol.swift")); err != nil {
		t.Fatal(err)
	}
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	out, err := store.OutEdges("type:Weather/Provider.swift#Provider", parse.EdgeInherits)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 0 {
		t.Fatalf("stale inherits edge after deleting the protocol: %+v", out)
	}
}

func TestIndexerNonSwiftTypeEdgesAndImports(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"web/lib", "web/models", "svc/src/app/models"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// TypeScript (ESM .js specifiers, an index file) and JavaScript in one family.
	writeGo(t, filepath.Join(root, "web/models/base.ts"), "export class Base {}\n")
	writeGo(t, filepath.Join(root, "web/models/index.ts"), "export { Base } from './base.js';\n")
	writeGo(t, filepath.Join(root, "web/lib/repo.ts"), `import { Base } from '../models/index.js';
export class Repo extends Base {
  load(): Base { return new Base(); }
}
`)
	writeGo(t, filepath.Join(root, "web/app.js"), `const { Repo } = require('./lib/repo');
router.get('/', (req, res) => { Repo.prototype.load(); });
`)
	// Python with a src/ layout and a relative import.
	writeGo(t, filepath.Join(root, "svc/src/app/models/base.py"), "class Model:\n    pass\n")
	writeGo(t, filepath.Join(root, "svc/src/app/models/user.py"), "from .base import Model\n\nclass User(Model):\n    pass\n")
	writeGo(t, filepath.Join(root, "svc/src/app/service.py"), "from app.models.user import User\n\ndef find() -> User:\n    return User()\n")

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	has := func(from, to graph.NodeID, typ graph.EdgeType) bool {
		out, err := store.OutEdges(from, typ)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range out {
			if e.To == to {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		from, to graph.NodeID
		typ      graph.EdgeType
	}{
		{"type:web/lib/repo.ts#Repo", "type:web/models/base.ts#Base", parse.EdgeInherits},
		{"method:web/lib/repo.ts#Repo.load", "type:web/models/base.ts#Base", parse.EdgeReferences},
		{"module:web/app.js", "type:web/lib/repo.ts#Repo", parse.EdgeReferences},
		{"module:web/lib/repo.ts", "module:web/models/index.ts", parse.EdgeImports},
		{"module:web/models/index.ts", "module:web/models/base.ts", parse.EdgeImports},
		// A barrel re-export is both an import and a use of the type.
		{"module:web/models/index.ts", "type:web/models/base.ts#Base", parse.EdgeReferences},
		{"module:web/app.js", "module:web/lib/repo.ts", parse.EdgeImports},
		{"type:svc/src/app/models/user.py#User", "type:svc/src/app/models/base.py#Model", parse.EdgeInherits},
		{"func:svc/src/app/service.py#find", "type:svc/src/app/models/user.py#User", parse.EdgeReferences},
		{"module:svc/src/app/models/user.py", "module:svc/src/app/models/base.py", parse.EdgeImports},
		{"module:svc/src/app/service.py", "module:svc/src/app/models/user.py", parse.EdgeImports},
	} {
		if !has(c.from, c.to, c.typ) {
			t.Errorf("missing %s edge %s -> %s", c.typ, c.from, c.to)
		}
	}
	// Type names don't cross language families: Python's User never binds to TS.
	if has("module:web/app.js", "type:svc/src/app/models/user.py#User", parse.EdgeReferences) {
		t.Error("JS module resolved a Python type")
	}

	deps, err := rank.Dependencies(store, "file:web/lib/repo.ts", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	var depPaths []string
	for _, f := range deps.Files {
		depPaths = append(depPaths, f.Path)
	}
	if strings.Join(depPaths, ",") != "web/models/base.ts,web/models/index.ts" {
		t.Fatalf("dependencies of repo.ts = %v", depPaths)
	}
	aff, err := rank.Affected(store, "file:web/lib/repo.ts", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(aff.Files) != 1 || aff.Files[0].Path != "web/app.js" {
		t.Fatalf("affected by repo.ts = %+v", aff.Files)
	}

	// Deleting an imported file prunes the resolved import on re-index.
	if err := os.Remove(filepath.Join(root, "svc/src/app/models/base.py")); err != nil {
		t.Fatal(err)
	}
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	if has("module:svc/src/app/models/user.py", "module:svc/src/app/models/base.py", parse.EdgeImports) {
		t.Fatal("stale import edge after deleting the imported file")
	}
}

func impactNames(res rank.ImpactResult) string {
	var names []string
	for _, f := range res.Files {
		for _, s := range f.Symbols {
			names = append(names, s.Name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

func TestIndexerSwiftCallsThroughTypedReceivers(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "Tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeGo(t, filepath.Join(root, "Store.swift"), `protocol StoreProtocol {
    func save(_ x: Int)
    func load() -> Int
}
final class DiskStore: StoreProtocol {
    func save(_ x: Int) {}
    func load() -> Int { 0 }
}
`)
	// A test fake makes every requirement's name ambiguous among implementations.
	writeGo(t, filepath.Join(root, "Tests", "FakeStore.swift"), `final class FakeStore: StoreProtocol {
    func save(_ x: Int) {}
    func load() -> Int { 1 }
}
`)
	writeGo(t, filepath.Join(root, "Service.swift"), `final class Cache { func warm() {} }
final class Other { func warm() {} }
enum Service {
    static func run(store: (any StoreProtocol)? = nil) {
        let store = store ?? DiskStore()
        store.save(1)
        let cache = Cache()
        cache.warm()
    }
}
final class Holder {
    private let store: any StoreProtocol
    init(store: any StoreProtocol) { self.store = store }
    func go() {
        _ = store.load()
        self.store.save(2)
    }
}
`)

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	req, err := store.GetNode("method:Store.swift#StoreProtocol.save")
	if err != nil || req.Props[parse.PropRequirement] == "" {
		t.Fatalf("protocol requirement node: %+v, %v", req, err)
	}
	calls := func(id graph.NodeID) string {
		t.Helper()
		out, err := store.OutEdges(id, "calls")
		if err != nil {
			t.Fatal(err)
		}
		var to []string
		for _, e := range out {
			to = append(to, string(e.To))
		}
		sort.Strings(to)
		return strings.Join(to, ",")
	}
	// A parameter typed as the protocol goes to the requirement, never to one
	// of the two implementations; a local built with Cache() picks Cache.warm.
	if got, want := calls("method:Service.swift#Service.run"),
		"method:Service.swift#Cache.warm,method:Store.swift#StoreProtocol.save,type:Service.swift#Cache,type:Store.swift#DiskStore"; got != want {
		t.Fatalf("Service.run calls:\n got %s\nwant %s", got, want)
	}
	// A stored property's type resolves both `store.x()` and `self.store.x()`.
	if got, want := calls("method:Service.swift#Holder.go"),
		"method:Store.swift#StoreProtocol.load,method:Store.swift#StoreProtocol.save"; got != want {
		t.Fatalf("Holder.go calls:\n got %s\nwant %s", got, want)
	}
	deps, err := rank.Dependencies(store, "method:Service.swift#Service.run", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := impactNames(deps); !strings.Contains(got, "StoreProtocol.save") {
		t.Fatalf("dependencies of Service.run = %s", got)
	}
}

func TestIndexerNestedFunctionsBelongToTheirEnclosingFunction(t *testing.T) {
	root := t.TempDir()
	writeGo(t, filepath.Join(root, "graph.py"), `def leaf():
    pass


def run():
    leaf()


def make_node():
    def node():
        return run()

    return node


def build():
    return make_node()
`)
	writeGo(t, filepath.Join(root, "rank.js"), `function score(x) { return x; }
function rankAll(items) {
  const best = (a) => score(a);
  return items.map(best);
}
module.exports = { rankAll };
`)

	store := memory.New()
	if _, err := index.New(store).Run(root, index.Options{Workers: 2}); err != nil {
		t.Fatal(err)
	}
	// A factory's returned closure is part of the factory: build reaches leaf.
	p, err := rank.ShortestPath(store, "func:graph.py#build", "func:graph.py#leaf", 0)
	if err != nil {
		t.Fatal(err)
	}
	var steps []string
	for _, st := range p.Steps {
		steps = append(steps, st.Name)
	}
	if strings.Join(steps, " -> ") != "build -> make_node -> node -> run -> leaf" {
		t.Fatalf("path = %v", steps)
	}
	deps, err := rank.Dependencies(store, "func:graph.py#make_node", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := impactNames(deps); got != "run" {
		t.Fatalf("dependencies of make_node = %q, want run", got)
	}
	aff, err := rank.Affected(store, "func:graph.py#run", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := impactNames(aff); got != "make_node,node" {
		t.Fatalf("affected by run = %q, want make_node,node", got)
	}
	// A local helper is still listed, and so is what it calls.
	js, err := rank.Dependencies(store, "func:rank.js#rankAll", 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := impactNames(js); got != "score" {
		t.Fatalf("dependencies of rankAll = %q, want score", got)
	}
}

func TestRunListsFileErrorsAsRepoPath(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"a", "b"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeGo(t, filepath.Join(root, "ok.go"), "package demo\n\nfunc OK() {}\n")
	writeGo(t, filepath.Join(root, "b", "schema.graphql"), "type Query {\n  w: W\n\ntype W {\n")
	writeGo(t, filepath.Join(root, "a", "schema.graphql"), "type Query {\n")
	stats, err := index.New(memory.New()).Run(root, index.Options{Repo: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	if stats.Errors != 2 || len(stats.FileErrors) != 2 {
		t.Fatalf("errors=%d file_errors=%+v", stats.Errors, stats.FileErrors)
	}
	got := []string{stats.FileErrors[0].Ref(), stats.FileErrors[1].Ref()}
	if strings.Join(got, ",") != "svc:a/schema.graphql,svc:b/schema.graphql" {
		t.Fatalf("refs not sorted repo:path: %v", got)
	}
	if fe := stats.FileErrors[0]; fe.Op != "parse" || !strings.HasPrefix(fe.String(), "svc:a/schema.graphql: parse: ") {
		t.Fatalf("file error: %+v / %s", fe, fe)
	}
}

// A file that parsed in an earlier run and fails in this one loses its
// previous nodes, so nothing answers from the old schema; fixing the file
// brings them back. A file that never parsed has nothing to drop.
func TestRunDropsPreviousNodesWhenFileFailsToParse(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store func(t *testing.T) index.Store
	}{
		{"memory", func(t *testing.T) index.Store { return memory.New() }},
		{"badger", func(t *testing.T) index.Store {
			s, err := badger.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close() })
			return s
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			spec := filepath.Join(root, "schema.graphql")
			const good = "type Query {\n  users: [User!]!\n}\n\ntype User {\n  id: ID!\n}\n"
			const broken = "type Query {\n  users: [User!]!\n\ntype User {\n"
			writeGo(t, spec, good)
			writeGo(t, filepath.Join(root, "ok.go"), "package demo\n\nfunc OK() {}\n")
			writeGo(t, filepath.Join(root, "never.graphql"), broken)
			store := tc.store(t)
			const userURI = "repo://svc/schema.graphql#type:User"

			stats, err := index.New(store).Run(root, index.Options{Repo: "svc", Workers: 2})
			if err != nil {
				t.Fatal(err)
			}
			if stats.Dropped != 0 || len(stats.FileErrors) != 1 || stats.FileErrors[0].Dropped {
				t.Fatalf("first run: a file never indexed has nothing to drop: %+v", stats)
			}
			if _, err := store.GetNodeByURI(userURI); err != nil {
				t.Fatalf("first run should index User: %v", err)
			}

			writeGo(t, spec, broken)
			stats, err = index.New(store).Run(root, index.Options{Repo: "svc", Workers: 2})
			if err != nil {
				t.Fatal(err)
			}
			if stats.Dropped != 1 || stats.Errors != 2 {
				t.Fatalf("broken run: dropped=%d errors=%d, want 1 and 2", stats.Dropped, stats.Errors)
			}
			var fe index.FileError
			for _, e := range stats.FileErrors {
				if e.Path == "schema.graphql" {
					fe = e
				}
			}
			if !fe.Dropped || fe.Op != "parse" || !strings.HasSuffix(fe.String(), "(previous index of this file removed)") {
				t.Fatalf("file error should say the previous index was removed: %+v / %s", fe, fe)
			}
			if _, err := store.GetNodeByURI(userURI); err == nil {
				t.Fatal("User from the earlier parse is still in the graph")
			}
			fps, err := store.ListFingerprints()
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := fps["schema.graphql"]; ok {
				t.Fatal("fingerprint kept for a dropped file")
			}
			if _, ok := fps["ok.go"]; !ok {
				t.Fatal("ok.go should still be indexed")
			}

			// Unchanged and still broken: nothing left to drop.
			stats, err = index.New(store).Run(root, index.Options{Repo: "svc", Workers: 2})
			if err != nil {
				t.Fatal(err)
			}
			if stats.Dropped != 0 {
				t.Fatalf("second broken run dropped again: %+v", stats)
			}

			writeGo(t, spec, good)
			stats, err = index.New(store).Run(root, index.Options{Repo: "svc", Workers: 2})
			if err != nil {
				t.Fatal(err)
			}
			if stats.Processed != 1 {
				t.Fatalf("fixed file should be indexed again: %+v", stats)
			}
			if _, err := store.GetNodeByURI(userURI); err != nil {
				t.Fatalf("User should be back after the fix: %v", err)
			}
		})
	}
}
