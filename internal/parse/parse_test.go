package parse_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/parse"
)

func fixtureRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "fixtures")
}

func TestRegistryRouting(t *testing.T) {
	reg := parse.NewRegistry()
	cases := map[string]string{
		"a.go":    "go",
		"b.TS":    "typescript",
		"c.tsx":   "tsx",
		"d.jsx":   "jsx",
		"e.js":    "javascript",
		"f.mjs":   "javascript",
		"g.cjs":   "javascript",
		"h.py":    "python",
		"i.SWIFT": "swift",
		"j.java":  "java",
		"k.KT":    "kotlin",
		"l.kts":   "kotlin",
		"m.rb":    "ruby",
		"n.php":   "php",
		"o.c":     "c",
		"p.H":     "c",
		"q.cpp":   "cpp",
		"r.hpp":   "cpp",
		"r2.cc":   "cpp",
		"r3.cxx":  "cpp",
		"r4.hh":   "cpp",
		"r5.hxx":  "cpp",
		"s.cs":    "csharp",
		"u.clj":   "clojure",
		"v.cljc":  "clojure",
		"w.cljs":  "clojure",
		"x.edn":   "",
		"t.txt":   "",
		"noext":   "",
	}
	for path, want := range cases {
		lang := reg.Lookup(path)
		got := ""
		if lang != nil {
			got = lang.Name
		}
		if got != want {
			t.Errorf("Lookup(%q)=%q want %q", path, got, want)
		}
	}
}

func TestParseSmokeGoAndTS(t *testing.T) {
	root := fixtureRoot(t)
	reg := parse.NewRegistry()

	goPath := filepath.Join(root, "go", "sample", "greet.go")
	res, err := parse.ParseFile(reg, goPath)
	if err != nil {
		t.Fatalf("parse go: %v", err)
	}
	if res.Skipped || res.Lang != "go" {
		t.Fatalf("unexpected go result: %+v", res)
	}
	assertHasKind(t, res, parse.KindFunction, "main")
	assertHasKind(t, res, parse.KindMethod, "Greet")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "fmt")

	tsPath := filepath.Join(root, "ts", "sample", "greet.ts")
	res, err = parse.ParseFile(reg, tsPath)
	if err != nil {
		t.Fatalf("parse ts: %v", err)
	}
	if res.Lang != "typescript" {
		t.Fatalf("want typescript, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindFunction, "greet")
	assertHasKind(t, res, parse.KindType, "User")
	assertHasKind(t, res, parse.KindImport, "fs")

	tsxPath := filepath.Join(root, "tsx", "sample", "app.tsx")
	res, err = parse.ParseFile(reg, tsxPath)
	if err != nil {
		t.Fatalf("parse tsx: %v", err)
	}
	if res.Lang != "tsx" {
		t.Fatalf("want tsx, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindFunction, "Badge")
	assertHasKind(t, res, parse.KindType, "Props")
}

func TestParseSmokeJSPythonSwift(t *testing.T) {
	root := fixtureRoot(t)
	reg := parse.NewRegistry()

	jsPath := filepath.Join(root, "js", "sample", "greet.js")
	res, err := parse.ParseFile(reg, jsPath)
	if err != nil {
		t.Fatalf("parse js: %v", err)
	}
	if res.Skipped || res.Lang != "javascript" {
		t.Fatalf("unexpected js result: %+v", res)
	}
	assertHasKind(t, res, parse.KindFunction, "greet")
	assertHasKind(t, res, parse.KindFunction, "format")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "fs")
	assertHasKind(t, res, parse.KindImport, "fs/promises")

	jsxPath := filepath.Join(root, "jsx", "sample", "app.jsx")
	res, err = parse.ParseFile(reg, jsxPath)
	if err != nil {
		t.Fatalf("parse jsx: %v", err)
	}
	if res.Lang != "jsx" {
		t.Fatalf("want jsx, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindFunction, "Badge")
	assertHasKind(t, res, parse.KindType, "App")
	assertHasKind(t, res, parse.KindImport, "react")

	pyPath := filepath.Join(root, "python", "sample", "greet.py")
	res, err = parse.ParseFile(reg, pyPath)
	if err != nil {
		t.Fatalf("parse python: %v", err)
	}
	if res.Lang != "python" {
		t.Fatalf("want python, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindFunction, "helper")
	assertHasKind(t, res, parse.KindMethod, "greet")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "os")
	assertHasKind(t, res, parse.KindImport, "pathlib")

	swiftPath := filepath.Join(root, "swift", "sample", "greet.swift")
	res, err = parse.ParseFile(reg, swiftPath)
	if err != nil {
		t.Fatalf("parse swift: %v", err)
	}
	if res.Lang != "swift" {
		t.Fatalf("want swift, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindFunction, "helper")
	assertHasKind(t, res, parse.KindType, "User")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindMethod, "greet")
	assertHasKind(t, res, parse.KindImport, "Foundation")

	javaPath := filepath.Join(root, "java", "sample", "Greeter.java")
	res, err = parse.ParseFile(reg, javaPath)
	if err != nil {
		t.Fatalf("parse java: %v", err)
	}
	if res.Lang != "java" {
		t.Fatalf("want java, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindMethod, "greet")
	assertHasKind(t, res, parse.KindMethod, "helper")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "java.util.List")

	kotlinPath := filepath.Join(root, "kotlin", "sample", "Greeter.kt")
	res, err = parse.ParseFile(reg, kotlinPath)
	if err != nil {
		t.Fatalf("parse kotlin: %v", err)
	}
	if res.Lang != "kotlin" {
		t.Fatalf("want kotlin, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindMethod, "greet")
	assertHasKind(t, res, parse.KindFunction, "helper")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "java.util.List")

	rubyPath := filepath.Join(root, "ruby", "sample", "greet.rb")
	res, err = parse.ParseFile(reg, rubyPath)
	if err != nil {
		t.Fatalf("parse ruby: %v", err)
	}
	if res.Lang != "ruby" {
		t.Fatalf("want ruby, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindMethod, "greet")
	assertHasKind(t, res, parse.KindFunction, "helper")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "json")

	phpPath := filepath.Join(root, "php", "sample", "greet.php")
	res, err = parse.ParseFile(reg, phpPath)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	if res.Lang != "php" {
		t.Fatalf("want php, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindMethod, "greet")
	assertHasKind(t, res, parse.KindFunction, "helper")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "Foo\\Bar")

	cPath := filepath.Join(root, "c", "sample", "greet.c")
	res, err = parse.ParseFile(reg, cPath)
	if err != nil {
		t.Fatalf("parse c: %v", err)
	}
	if res.Lang != "c" {
		t.Fatalf("want c, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindFunction, "greet")
	assertHasKind(t, res, parse.KindFunction, "helper")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "stdio.h")

	cppPath := filepath.Join(root, "cpp", "sample", "greet.cpp")
	res, err = parse.ParseFile(reg, cppPath)
	if err != nil {
		t.Fatalf("parse cpp: %v", err)
	}
	if res.Lang != "cpp" {
		t.Fatalf("want cpp, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindMethod, "greet")
	assertHasKind(t, res, parse.KindFunction, "helper")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "string")

	csPath := filepath.Join(root, "csharp", "sample", "Greeter.cs")
	res, err = parse.ParseFile(reg, csPath)
	if err != nil {
		t.Fatalf("parse csharp: %v", err)
	}
	if res.Lang != "csharp" {
		t.Fatalf("want csharp, got %q", res.Lang)
	}
	assertHasKind(t, res, parse.KindMethod, "Greet")
	assertHasKind(t, res, parse.KindMethod, "Helper")
	assertHasKind(t, res, parse.KindType, "Greeter")
	assertHasKind(t, res, parse.KindImport, "System")
}

func TestGoldenFixtures(t *testing.T) {
	root := fixtureRoot(t)
	reg := parse.NewRegistry()
	cases := []struct {
		src    string
		golden string
	}{
		{filepath.Join(root, "go", "sample", "greet.go"), filepath.Join(root, "go", "sample", "greet.golden.json")},
		{filepath.Join(root, "ts", "sample", "greet.ts"), filepath.Join(root, "ts", "sample", "greet.golden.json")},
		{filepath.Join(root, "tsx", "sample", "app.tsx"), filepath.Join(root, "tsx", "sample", "app.golden.json")},
		{filepath.Join(root, "js", "sample", "greet.js"), filepath.Join(root, "js", "sample", "greet.golden.json")},
		{filepath.Join(root, "jsx", "sample", "app.jsx"), filepath.Join(root, "jsx", "sample", "app.golden.json")},
		{filepath.Join(root, "python", "sample", "greet.py"), filepath.Join(root, "python", "sample", "greet.golden.json")},
		{filepath.Join(root, "swift", "sample", "greet.swift"), filepath.Join(root, "swift", "sample", "greet.golden.json")},
		{filepath.Join(root, "java", "sample", "Greeter.java"), filepath.Join(root, "java", "sample", "Greeter.golden.json")},
		{filepath.Join(root, "kotlin", "sample", "Greeter.kt"), filepath.Join(root, "kotlin", "sample", "Greeter.golden.json")},
		{filepath.Join(root, "java", "sample", "Overloads.java"), filepath.Join(root, "java", "sample", "Overloads.golden.json")},
		{filepath.Join(root, "kotlin", "sample", "Overloads.kt"), filepath.Join(root, "kotlin", "sample", "Overloads.golden.json")},
		{filepath.Join(root, "kotlin", "sample", "FunInterface.kt"), filepath.Join(root, "kotlin", "sample", "FunInterface.golden.json")},
		{filepath.Join(root, "ruby", "sample", "greet.rb"), filepath.Join(root, "ruby", "sample", "greet.golden.json")},
		{filepath.Join(root, "php", "sample", "greet.php"), filepath.Join(root, "php", "sample", "greet.golden.json")},
		{filepath.Join(root, "c", "sample", "greet.c"), filepath.Join(root, "c", "sample", "greet.golden.json")},
		{filepath.Join(root, "cpp", "sample", "greet.cpp"), filepath.Join(root, "cpp", "sample", "greet.golden.json")},
		{filepath.Join(root, "csharp", "sample", "Greeter.cs"), filepath.Join(root, "csharp", "sample", "Greeter.golden.json")},
		{filepath.Join(root, "clojure", "sample", "session.clj"), filepath.Join(root, "clojure", "sample", "session.golden.json")},
	}

	for _, tc := range cases {
		t.Run(filepath.Base(tc.src), func(t *testing.T) {
			res, err := parse.ParseFile(reg, tc.src)
			if err != nil {
				t.Fatal(err)
			}
			rel, err := filepath.Rel(root, tc.src)
			if err != nil {
				t.Fatal(err)
			}
			rel = filepath.ToSlash(rel)
			stabilizePaths(&res, filepath.ToSlash(tc.src), rel)

			got, err := json.MarshalIndent(res, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, '\n')

			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.WriteFile(tc.golden, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}

			want, err := os.ReadFile(tc.golden)
			if err != nil {
				t.Fatalf("read golden (run UPDATE_GOLDEN=1): %v", err)
			}
			if string(got) != string(want) {
				t.Fatalf("golden mismatch for %s\n--- got ---\n%s\n--- want ---\n%s", tc.src, got, want)
			}
		})
	}
}

func TestWalkSkipsIgnoredDirs(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "ok.go"), "package ok\n")
	mustWrite(t, filepath.Join(root, "vendor", "x.go"), "package x\n")
	mustWrite(t, filepath.Join(root, "node_modules", "y.ts"), "export const y = 1\n")
	mustWrite(t, filepath.Join(root, ".git", "z.go"), "package z\n")
	mustWrite(t, filepath.Join(root, "keep", "a.ts"), "export const a = 1\n")

	files, err := parse.ListSourceFiles(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.Contains(f, "vendor") || strings.Contains(f, "node_modules") || strings.Contains(f, string(filepath.Separator)+".git"+string(filepath.Separator)) {
			t.Fatalf("ignored path leaked: %s", f)
		}
	}
	if len(files) != 2 {
		t.Fatalf("want 2 source files, got %d: %v", len(files), files)
	}

	wr, err := parse.WalkTree(root, parse.WalkOptions{Workers: 4})
	if err != nil {
		t.Fatal(err)
	}
	if len(wr.Errors) != 0 {
		t.Fatalf("errors: %v", wr.Errors)
	}
	if len(wr.Results) != 2 {
		t.Fatalf("want 2 results, got %d", len(wr.Results))
	}
}

func TestWalkRace(t *testing.T) {
	root := fixtureRoot(t)
	wr, err := parse.WalkTree(root, parse.WalkOptions{Workers: 8})
	if err != nil {
		t.Fatal(err)
	}
	if len(wr.Errors) != 0 {
		t.Fatalf("errors: %v", wr.Errors)
	}
	if len(wr.Results) < 3 {
		t.Fatalf("want >=3 results, got %d", len(wr.Results))
	}
}

func TestTypeScriptMethodIDsIncludeClassName(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "classes.ts")
	mustWrite(t, path, `
export class Alpha {
  render() {
    console.log("alpha")
  }
}

export class Beta {
  render() {
    console.log("beta")
  }
}
`)

	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}

	var methods []graph.NodeID
	for _, n := range res.Nodes {
		if n.Kind == parse.KindMethod && n.Name == "render" {
			methods = append(methods, n.ID)
		}
	}
	if len(methods) != 2 {
		t.Fatalf("want two render methods, got %d: %v", len(methods), methods)
	}
	if methods[0] == methods[1] {
		t.Fatalf("method IDs collided: %v", methods)
	}
	for _, want := range []string{"#Alpha.render", "#Beta.render"} {
		found := false
		for _, id := range methods {
			if strings.Contains(string(id), want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing method ID containing %q in %v", want, methods)
		}
	}
}

func TestJavaKotlinOverloadIDsDistinct(t *testing.T) {
	root := fixtureRoot(t)
	reg := parse.NewRegistry()

	javaPath := filepath.Join(root, "java", "sample", "Overloads.java")
	res, err := parse.ParseFile(reg, javaPath)
	if err != nil {
		t.Fatal(err)
	}
	assertDistinctIDs(t, res, parse.KindMethod, "overloaded", 2)
	assertDistinctIDs(t, res, parse.KindMethod, "Overloads", 2)
	assertIDContains(t, res, parse.KindMethod, "overloaded(int)")
	assertIDContains(t, res, parse.KindMethod, "overloaded(String)")
	assertIDContains(t, res, parse.KindMethod, "Overloads()")
	assertIDContains(t, res, parse.KindMethod, "Overloads(String)")

	ktPath := filepath.Join(root, "kotlin", "sample", "Overloads.kt")
	res, err = parse.ParseFile(reg, ktPath)
	if err != nil {
		t.Fatal(err)
	}
	assertDistinctIDs(t, res, parse.KindMethod, "overloaded", 2)
	assertDistinctIDs(t, res, parse.KindMethod, "constructor", 2)
	assertDistinctIDs(t, res, parse.KindFunction, "overloaded", 2)
	assertIDContains(t, res, parse.KindMethod, "overloaded(Int)")
	assertIDContains(t, res, parse.KindMethod, "overloaded(String)")
	assertIDContains(t, res, parse.KindFunction, "overloaded(Int)")
	assertIDContains(t, res, parse.KindFunction, "overloaded(String)")
}

func assertDistinctIDs(t *testing.T, res parse.Result, kind, name string, want int) {
	t.Helper()
	seen := map[graph.NodeID]struct{}{}
	for _, n := range res.Nodes {
		if n.Kind == kind && n.Name == name {
			seen[n.ID] = struct{}{}
		}
	}
	if len(seen) != want {
		t.Fatalf("%s %q: want %d distinct IDs, got %d: %v", kind, name, want, len(seen), seen)
	}
}

func assertIDContains(t *testing.T, res parse.Result, kind, substr string) {
	t.Helper()
	for _, n := range res.Nodes {
		if n.Kind == kind && strings.Contains(string(n.ID), substr) {
			return
		}
	}
	t.Fatalf("missing %s ID containing %q in %+v", kind, substr, res.Nodes)
}

func TestNestedPythonFunctionNotMethod(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "nested.py")
	mustWrite(t, path, `
class Greeter:
    def greet(self):
        def helper():
            print("hi")
        helper()
`)
	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}
	assertHasKind(t, res, parse.KindMethod, "greet")
	assertHasKind(t, res, parse.KindFunction, "helper")
	for _, n := range res.Nodes {
		if n.Name == "helper" && n.Kind == parse.KindMethod {
			t.Fatalf("nested helper should be function, got method %s", n.ID)
		}
	}
}

func TestNestedSwiftFunctionNotMethod(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "nested.swift")
	mustWrite(t, path, `
class Greeter {
    func greet() {
        func helper() {
            print("hi")
        }
        helper()
    }
}
`)
	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}
	assertHasKind(t, res, parse.KindMethod, "greet")
	assertHasKind(t, res, parse.KindFunction, "helper")
	for _, n := range res.Nodes {
		if n.Name == "helper" && n.Kind == parse.KindMethod {
			t.Fatalf("nested helper should be function, got method %s", n.ID)
		}
	}
}

func TestSwiftTypeRelationshipsRecorded(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "provider.swift")
	mustWrite(t, path, `
final class NOAAProvider: WeatherProviderProtocol, Sendable {
    private let session: WeatherSession
    func fetch(lat: Double) async throws -> WeatherCondition {
        let items: [HourlyForecast] = []
        throw WeatherNetworkError.serverError
    }
}
extension Temperature: Codable {}
`)
	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}
	props := map[graph.NodeID]map[string]string{}
	for _, n := range res.Nodes {
		props[n.ID] = n.Props
	}
	typ := graph.NodeID("type:" + path + "#NOAAProvider")
	method := graph.NodeID("method:" + path + "#NOAAProvider.fetch")
	if got := props[typ][parse.PropSupertypes]; got != "WeatherProviderProtocol,Sendable" {
		t.Errorf("supertypes = %q", got)
	}
	if got := props[typ][parse.PropTypeRefs]; got != "WeatherSession" {
		t.Errorf("type refs on type = %q", got)
	}
	if got := props[method][parse.PropTypeRefs]; got != "Double,WeatherCondition,HourlyForecast,WeatherNetworkError" {
		t.Errorf("type refs on method = %q", got)
	}
	if got := props[graph.NodeID("type:"+path+"#Temperature")][parse.PropSupertypes]; got != "Codable" {
		t.Errorf("extension supertypes = %q", got)
	}
	var typeContainsMethod bool
	for _, e := range res.Edges {
		if e.From == typ && e.To == method && e.Type == parse.EdgeContains {
			typeContainsMethod = true
		}
	}
	if !typeContainsMethod {
		t.Errorf("type does not contain its method: %+v", res.Edges)
	}
}

func TestNonSwiftCallbacksTypesAndMembers(t *testing.T) {
	root := t.TempDir()
	type want struct {
		node, prop, value string
	}
	cases := []struct {
		file, src string
		calls     [][2]string // from, to
		contains  [][2]string
		props     []want
	}{
		{
			file: "routes.js",
			src: `const { Athlete } = require('./models');
class Store extends models.Base {
  save() { return Athlete.find(); }
}
router.post('/', async (req, res) => { audit(req); });
`,
			calls:    [][2]string{{"module:routes.js", "symbol:audit"}},
			contains: [][2]string{{"type:routes.js#Store", "method:routes.js#Store.save"}},
			props: []want{
				{"type:routes.js#Store", "supertypes", "Base"},
				{"method:routes.js#Store.save", "type_refs", "Athlete"},
			},
		},
		{
			file: "svc.ts",
			src: `export class Repo extends Base implements Reader, Writer {
  items: Array<Item> = [];
  get(id: string, n: number): Promise<Item> { return load(id); }
}
setup();
`,
			calls:    [][2]string{{"module:svc.ts", "symbol:setup"}, {"method:svc.ts#Repo.get", "symbol:load"}},
			contains: [][2]string{{"type:svc.ts#Repo", "method:svc.ts#Repo.get"}},
			props: []want{
				{"type:svc.ts#Repo", "supertypes", "Base,Reader,Writer"},
				{"type:svc.ts#Repo", "type_refs", "Array,Item"},
				{"method:svc.ts#Repo.get", "type_refs", "Promise,Item"},
			},
		},
		{
			file: "app.py",
			src: `class Service(base.Model, Mixin):
    @cached(ttl=60)
    def run(self, req: Request) -> Result:
        return Result()

app = create_app(Settings())
`,
			calls:    [][2]string{{"module:app.py", "symbol:create_app"}, {"method:app.py#Service.run", "symbol:Result"}, {"method:app.py#Service.run", "symbol:cached"}},
			contains: [][2]string{{"type:app.py#Service", "method:app.py#Service.run"}},
			props: []want{
				{"type:app.py#Service", "supertypes", "base.Model,Mixin"},
				{"method:app.py#Service.run", "type_refs", "Request,Result"},
				{"module:app.py", "type_refs", "Settings"},
			},
		},
	}
	for _, c := range cases {
		path := filepath.Join(root, c.file)
		mustWrite(t, path, c.src)
		res, err := parse.ParseFile(parse.NewRegistry(), path)
		if err != nil {
			t.Fatal(err)
		}
		fix := func(id string) graph.NodeID { return graph.NodeID(strings.Replace(id, c.file, path, 1)) }
		edges := map[[3]graph.NodeID]bool{}
		for _, e := range res.Edges {
			edges[[3]graph.NodeID{e.From, e.To, graph.NodeID(e.Type)}] = true
		}
		for _, cl := range c.calls {
			if !edges[[3]graph.NodeID{fix(cl[0]), graph.NodeID(cl[1]), graph.NodeID(parse.EdgeCalls)}] {
				t.Errorf("%s: missing call %s -> %s", c.file, cl[0], cl[1])
			}
		}
		for _, ct := range c.contains {
			if !edges[[3]graph.NodeID{fix(ct[0]), fix(ct[1]), graph.NodeID(parse.EdgeContains)}] {
				t.Errorf("%s: missing contains %s -> %s", c.file, ct[0], ct[1])
			}
		}
		props := map[graph.NodeID]map[string]string{}
		for _, n := range res.Nodes {
			props[n.ID] = n.Props
		}
		for _, w := range c.props {
			if got := props[fix(w.node)][w.prop]; got != w.value {
				t.Errorf("%s: %s %s = %q, want %q", c.file, w.node, w.prop, got, w.value)
			}
		}
	}
}

func TestSwiftDeferIsNotACall(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "deferred.swift")
	mustWrite(t, path, `
func work() {
    defer { cleanup() }
}
`)
	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}
	assertHasKind(t, res, parse.KindSymbol, "cleanup")
	for _, n := range res.Nodes {
		if n.ID == "symbol:defer" {
			t.Fatalf("defer statement recorded as a call: %+v", n)
		}
	}
}

func TestJSDefaultParamCallsCaptured(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "defaults.js")
	mustWrite(t, path, `
const foo = (x = bar()) => {
  return x;
};
`)
	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}
	assertHasKind(t, res, parse.KindFunction, "foo")
	assertHasKind(t, res, parse.KindSymbol, "bar")
	found := false
	for _, e := range res.Edges {
		if e.Type == parse.EdgeCalls && strings.Contains(string(e.From), "#foo") && string(e.To) == "symbol:bar" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("want foo -> symbol:bar calls edge, got %+v", res.Edges)
	}
}

func TestNormalizeDeduplicatesEdges(t *testing.T) {
	res := parse.Result{
		Edges: []graph.Edge{
			{From: "b", To: "c", Type: "calls"},
			{From: "a", To: "b", Type: "contains"},
			{From: "a", To: "b", Type: "contains"},
			{From: "b", To: "c", Type: "calls"},
		},
	}
	res.Normalize()
	if len(res.Edges) != 2 {
		t.Fatalf("want 2 unique edges, got %d: %+v", len(res.Edges), res.Edges)
	}
}

func TestWalkTreeRejectsMissingRoot(t *testing.T) {
	_, err := parse.WalkTree(filepath.Join(t.TempDir(), "missing"), parse.WalkOptions{})
	if err == nil {
		t.Fatal("expected missing root error")
	}
}

func TestWalkSkipsThirdPartyAndGitignore(t *testing.T) {
	root := t.TempDir()
	// As in git, "!build/keep.go" cannot re-include a file under the excluded "build/"
	// directory, while "dist/*" excludes only the contents so "!dist/keep.go" applies.
	mustWrite(t, filepath.Join(root, ".gitignore"), "ignored_dir/\nbuild/\n!build/keep.go\ndist/*\n!dist/keep.go\n*.gen.go\n!keep.gen.go\n")
	mustWrite(t, filepath.Join(root, ".git", "info", "exclude"), ".claude/worktrees/\n")
	mustWrite(t, filepath.Join(root, ".claude", "worktrees", "wt", "dup.go"), "package dup\n")
	mustWrite(t, filepath.Join(root, "dist", "skip.go"), "package dist\n")
	mustWrite(t, filepath.Join(root, "dist", "keep.go"), "package dist\n")
	mustWrite(t, filepath.Join(root, "main.go"), "package main\n")
	mustWrite(t, filepath.Join(root, "keep.gen.go"), "package main\n")
	mustWrite(t, filepath.Join(root, "skip.gen.go"), "package main\n")
	mustWrite(t, filepath.Join(root, "third_party", "grammar.c"), "int x;\n")
	mustWrite(t, filepath.Join(root, "build", "skip.go"), "package build\n")
	mustWrite(t, filepath.Join(root, "build", "keep.go"), "package build\n")
	mustWrite(t, filepath.Join(root, "tools", "dist", "pkg.go"), "package dist\n")
	mustWrite(t, filepath.Join(root, "ignored_dir", "secret.go"), "package secret\n")
	mustWrite(t, filepath.Join(root, "sub", ".gitignore"), "local_skip.py\n")
	mustWrite(t, filepath.Join(root, "sub", "local_skip.py"), "def f(): pass\n")
	mustWrite(t, filepath.Join(root, "sub", "ok.py"), "def ok(): pass\n")

	files, err := parse.ListSourceFiles(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var rels []string
	for _, f := range files {
		rel, err := filepath.Rel(root, f)
		if err != nil {
			t.Fatal(err)
		}
		rels = append(rels, filepath.ToSlash(rel))
	}
	want := []string{"dist/keep.go", "keep.gen.go", "main.go", "sub/ok.py", "tools/dist/pkg.go"}
	if len(rels) != len(want) {
		t.Fatalf("got files %v, want %v", rels, want)
	}
	for i := range want {
		if rels[i] != want[i] {
			t.Fatalf("files[%d] = %q, want %q (all: %v)", i, rels[i], want[i], rels)
		}
	}
}

func TestInlineDocCommentsAcrossLanguages(t *testing.T) {
	reg := parse.NewRegistry()
	cases := []struct {
		file string
		src  string
		kind string
		name string
		want string
	}{
		{
			file: "a.ts",
			src:  "/** User account model. */\nexport interface User { id: string }\n",
			kind: parse.KindType,
			name: "User",
			want: "User account model.",
		},
		{
			file: "copyright.ts",
			src:  "/* Copyright 2026 Example Corp. */\nexport interface Plain { id: string }\n",
			kind: parse.KindType,
			name: "Plain",
			want: "",
		},
		{
			file: "b.js",
			src:  "/** Greets a user by name. */\nexport function greet(name) { return name; }\n",
			kind: parse.KindFunction,
			name: "greet",
			want: "Greets a user by name.",
		},
		{
			file: "c.py",
			src:  "def compute(x):\n    \"\"\"Computes the square.\"\"\"\n    return x * x\n",
			kind: parse.KindFunction,
			name: "compute",
			want: "Computes the square.",
		},
		{
			file: "d.swift",
			src:  "/// Swift doc comment.\nfunc runTask() {}\n",
			kind: parse.KindFunction,
			name: "runTask",
			want: "Swift doc comment.",
		},
		{
			file: "mark.swift",
			src:  "// MARK: - Networking\nfunc fetch() {}\n",
			kind: parse.KindFunction,
			name: "fetch",
			want: "",
		},
		{
			file: "markdoc.swift",
			src:  "// MARK: - Networking\n/// Fetches the forecast.\nfunc fetchForecast() {}\n",
			kind: parse.KindFunction,
			name: "fetchForecast",
			want: "Fetches the forecast.",
		},
		{
			file: "E.java",
			src:  "/** Java class doc. */\npublic class E {\n  /** Java method doc. */\n  public void work() {}\n}\n",
			kind: parse.KindMethod,
			name: "work",
			want: "Java method doc.",
		},
		{
			file: "NoDoc.java",
			src:  "/* License header */\npublic class NoDoc {\n  public void work() { \"not a docstring\"; }\n}\n",
			kind: parse.KindMethod,
			name: "work",
			want: "",
		},
		{
			file: "F.kt",
			src:  "/** Kotlin function doc. */\nfun runKt() {}\n",
			kind: parse.KindFunction,
			name: "runKt",
			want: "Kotlin function doc.",
		},
		{
			file: "g.rb",
			src:  "# Ruby method doc.\ndef greet_rb\nend\n",
			kind: parse.KindFunction,
			name: "greet_rb",
			want: "Ruby method doc.",
		},
		{
			file: "h.php",
			src:  "<?php\n/** PHP function doc. */\nfunction run_php() {}\n",
			kind: parse.KindFunction,
			name: "run_php",
			want: "PHP function doc.",
		},
		{
			file: "i.c",
			src:  "/** C function doc. */\nvoid run_c(void) {}\n",
			kind: parse.KindFunction,
			name: "run_c",
			want: "C function doc.",
		},
		{
			file: "J.cs",
			src:  "class J {\n  /// CSharp method doc.\n  void RunCs() {}\n}\n",
			kind: parse.KindMethod,
			name: "RunCs",
			want: "CSharp method doc.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			res, err := parse.ParseSource(reg, tc.file, []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			var got string
			var found bool
			for _, n := range res.Nodes {
				if n.Kind == tc.kind && n.Name == tc.name {
					found = true
					if n.Props != nil {
						got = n.Props[parse.PropDoc]
					}
					break
				}
			}
			if !found {
				t.Fatalf("node %s %s not found in %+v", tc.kind, tc.name, res.Nodes)
			}
			if got != tc.want {
				t.Fatalf("PropDoc=%q, want %q", got, tc.want)
			}
		})
	}
}

func assertHasKind(t *testing.T, res parse.Result, kind, name string) {
	t.Helper()
	for _, n := range res.Nodes {
		if n.Kind == kind && n.Name == name {
			return
		}
	}
	t.Fatalf("missing node kind=%s name=%s in %+v", kind, name, res.Nodes)
}

func stabilizePaths(res *parse.Result, abs, rel string) {
	res.Path = rel
	replace := func(s string) string {
		s = strings.ReplaceAll(s, abs, rel)
		return s
	}
	for i := range res.Nodes {
		n := &res.Nodes[i]
		n.ID = graph.NodeID(replace(string(n.ID)))
		n.Path = replace(n.Path)
		if n.Kind == parse.KindFile {
			n.Name = rel
		}
	}
	for i := range res.Edges {
		e := &res.Edges[i]
		e.From = graph.NodeID(replace(string(e.From)))
		e.To = graph.NodeID(replace(string(e.To)))
	}
	res.Normalize()
}

func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestJSTSWrappedFunctionLiteralsIndexed(t *testing.T) {
	cases := map[string]string{
		"fns.ts": `
import { inngest } from "./client";

export const publishPostFn = inngest.createFunction(
  { id: "publish-post", triggers: [{ event: "post/publish" }] },
  async ({ event, step }) => {
    await step.run("load", () => loadPost(event.data.postId));
  }
);

export const POST = withAuth(withRateLimit(async (req: Request) => {
  return handle(req);
}));

export const config = defineConfig({ retries: 2 });

export const castFn = inngest.createFunction({ id: "cast" }, async () => {
  await castWork();
}) as unknown as AnyFunction;

export const Card = (memo((props: Props) => render(props)));

export const ids = rows.map((row) => row.id);
export const body = fetch(url).then((res) => res.json());

export function outer() {
  const doubled = items.map((x) => x * 2);
  return doubled;
}
`,
		"fns.js": `
export const publishPostFn = inngest.createFunction(
  { id: "publish-post" },
  async ({ event, step }) => {
    await loadPost(event.data.postId);
  }
);

const config = defineConfig({ retries: 2 });

export const ids = rows.map((row) => row.id);
export const body = fetch(url).then((res) => res.json());

function outer() {
  const doubled = items.map(function (x) { return x * 2; });
  return doubled;
}
`,
	}
	for file, src := range cases {
		t.Run(file, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), file)
			mustWrite(t, path, src)
			res, err := parse.ParseFile(parse.NewRegistry(), path)
			if err != nil {
				t.Fatal(err)
			}
			assertHasKind(t, res, parse.KindFunction, "publishPostFn")
			wantCalls := map[string][]string{
				"#publishPostFn": {"symbol:inngest.createFunction", "symbol:loadPost"},
			}
			if strings.HasSuffix(file, ".ts") {
				assertHasKind(t, res, parse.KindFunction, "POST")
				wantCalls["#POST"] = []string{"symbol:withAuth", "symbol:withRateLimit", "symbol:handle"}
				// `as`, `satisfies`, `!` and parentheses don't hide the wrapper.
				assertHasKind(t, res, parse.KindFunction, "castFn")
				wantCalls["#castFn"] = []string{"symbol:inngest.createFunction", "symbol:castWork"}
				assertHasKind(t, res, parse.KindFunction, "Card")
			}
			for from, tos := range wantCalls {
				for _, to := range tos {
					found := false
					for _, e := range res.Edges {
						if e.Type == parse.EdgeCalls && strings.HasSuffix(string(e.From), from) && string(e.To) == to {
							found = true
							break
						}
					}
					if !found {
						t.Errorf("want %s -> %s calls edge", from, to)
					}
				}
			}
			// A plain config call, module-level collection/promise results and a
			// local inside a function stay values.
			for _, n := range res.Nodes {
				switch n.Name {
				case "config", "ids", "body", "doubled":
				default:
					continue
				}
				if n.Kind == parse.KindFunction {
					t.Errorf("%q indexed as a function, want a value", n.Name)
				}
			}
		})
	}
}

func TestJSTSInngestEventRecords(t *testing.T) {
	src := `
import { inngest } from "./client";

const REQUEUE = "post/publish";

export const publishPostFn = inngest.createFunction(
  { id: "publish-post", triggers: [{ event: "post/publish" }, { cron: "* * * * *" }] },
  async ({ event, step }) => {
    await step.sendEvent("requeue", { name: REQUEUE, data: { name: "not/an-event" } });
  }
);

export const legacyFn = inngest.createFunction({ id: "legacy" }, { event: "legacy/run" }, async () => {});

export const singleFn = inngest.createFunction({ id: "single", trigger: { event: "single/run" } }, async () => {});

export const cronFn = inngest.createFunction({ id: "cron", triggers: [{ cron: "0 9 * * 1" }] }, async () => {});

export const fanoutFn = inngest.createFunction({ id: "fanout", triggers: [{ event: "fanout/all" }] }, async ({ step }) => {
  await step.sendEvent("enqueue", ids.map((id) => ({ name: "tenant/run" as const, data: { id } })));
  await step.sendEvent("enqueue-block", ids.map((id) => {
    const label = { name: "ui/label" };
    const build = () => ({ name: "ui/nested" });
    return { name: "tenant/block", data: { id, label, build } };
  }));
});

const PUBLISH = "campaign/publish-post" as const;

export async function sendConst() {
  await inngest.send({ name: PUBLISH });
}

export async function sendLocal() {
  const name = "local/run";
  await inngest.send({ name });
}

export async function sendOutboxShorthand(tx: Tx) {
  const eventName = "outbox/short";
  await insertOutboxEvent({ eventName, payload: {}, tx });
}

export async function sendLet() {
  let name = "let/run";
  await inngest.send({ name });
}

export async function POST(req: Request) {
  await inngest.send({ name: "post/publish", data: {} });
  await inngest.send([{ name: "legacy/run" }, { name: ` + "`dyn/${kind}`" + ` }]);
  res.send({ name: "not/inngest" });
}

export async function approve(tx: Tx) {
  await db.transaction(async (tx) => {
    await insertOutboxEvent({ aggregateId: "x", eventName: "single/run", payload: { name: "nope" }, tx });
  });
}
`
	path := filepath.Join(t.TempDir(), "events.ts")
	mustWrite(t, path, src)
	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}
	records := func(name, prop string) string {
		for _, n := range res.Nodes {
			if n.Name == name && n.Kind == parse.KindFunction {
				var out []string
				for _, rec := range parse.DecodeRecords(n.Props[prop]) {
					out = append(out, rec[0]+"/"+rec[1])
				}
				sort.Strings(out)
				return strings.Join(out, " ")
			}
		}
		t.Fatalf("no function %q", name)
		return ""
	}
	// Trigger records are event|line; keep only the event.
	triggers := func(name string) string {
		var out []string
		for _, f := range strings.Fields(records(name, parse.PropEventTriggers)) {
			out = append(out, f[:strings.LastIndex(f, "/")])
		}
		return strings.Join(out, " ")
	}
	for name, want := range map[string]string{
		"publishPostFn": "post/publish",
		"legacyFn":      "legacy/run",
		"singleFn":      "single/run",
		"cronFn":        "",
		"fanoutFn":      "fanout/all",
	} {
		if got := triggers(name); got != want {
			t.Errorf("%s triggers = %q, want %q", name, got, want)
		}
	}
	for name, want := range map[string]string{
		"publishPostFn": "post/publish/step",
		"fanoutFn":      "tenant/block/step tenant/run/step",
		// A top-level `as const` binding, a local const read by shorthand and
		// a shorthand outbox key resolve; a let is not followed.
		"sendConst":           "campaign/publish-post/send",
		"sendLocal":           "local/run/send",
		"sendOutboxShorthand": "outbox/short/outbox",
		"sendLet":             "",
		"POST":                "legacy/run/send post/publish/send",
		"approve":             "single/run/outbox",
	} {
		if got := records(name, parse.PropEventSends); got != want {
			t.Errorf("%s sends = %q, want %q", name, got, want)
		}
	}
}

func TestCSharpTypeRelationshipsRecorded(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Svc.cs")
	mustWrite(t, path, `
namespace Shop;
public class OrderService : BaseService, IOrderService, IRepo<Order> {
    private readonly Dictionary<string, List<Line>> _lines = new();
    public Customer? Owner { get; set; }
    public IConfiguration Configuration { get; }
    private readonly ILogger Logger;
    public OrderService(ILogger<OrderService> log) : base(log) { }
    public Shop.Models.Receipt Pay(Order order, (Money, Currency) amount) {
        var r = new Receipt();
        var m = new Mock<IGateway>();
        var t = typeof(Invoice);
        var x = (Refund)order;
        if (order is Draft d) { }
        try { } catch (PaymentException e) { }
        Status.Paid.ToString();
        services.AddScoped<IAudit, Audit>();
        _lines.Clear();
        Configuration.GetSection("x");
        Logger.Log("x");
        return r;
    }
}
public record Admin(string Name, Role Role) : User(Name);
`)
	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}
	props := map[graph.NodeID]map[string]string{}
	for _, n := range res.Nodes {
		props[n.ID] = n.Props
	}
	typ := graph.NodeID("type:" + path + "#OrderService")
	if got := props[typ][parse.PropSupertypes]; got != "BaseService,IOrderService,IRepo" {
		t.Errorf("supertypes = %q", got)
	}
	// Generic arguments of a base type are uses; field and property types belong to the type.
	if got := props[typ][parse.PropTypeRefs]; got != "Order,Dictionary,List,Line,Customer,IConfiguration,ILogger" {
		t.Errorf("type refs on type = %q", got)
	}
	ctor := graph.NodeID("method:" + path + "#OrderService.OrderService(ILogger<OrderService>)")
	if got := props[ctor][parse.PropTypeRefs]; got != "ILogger,OrderService" {
		t.Errorf("type refs on ctor = %q", got)
	}
	pay := graph.NodeID("method:" + path + "#OrderService.Pay(Order,(Money,Currency))")
	if props[pay] == nil {
		var ids []string
		for id := range props {
			ids = append(ids, string(id))
		}
		t.Fatalf("Pay method not found; nodes: %v", ids)
	}
	want := "Receipt,Order,Money,Currency,Mock,IGateway,Invoice,Refund,Draft,PaymentException,Status,IAudit,Audit"
	if got := props[pay][parse.PropTypeRefs]; got != want {
		t.Errorf("type refs on Pay = %q\n want %q", got, want)
	}
	admin := graph.NodeID("type:" + path + "#Admin")
	if got := props[admin][parse.PropSupertypes]; got != "User" {
		t.Errorf("record supertypes = %q", got)
	}
	if got := props[admin][parse.PropTypeRefs]; got != "Role" {
		t.Errorf("record type refs = %q", got)
	}
}

func TestCSharpAttributeConstraintNameofRefs(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "Repo.cs")
	mustWrite(t, path, `
namespace Shop;
[Audited, Shop.Meta.Tagged("x"), Validator<Order>]
public class Repo<T, TKey> where T : class, IEntity, new() where TKey : IKey<Line> {
    [JsonPropertyName("n")] public string Name { get; set; }
    [HttpGet("{id}")]
    [return: Checked]
    public T Get<U>([FromRoute] TKey id, [Bound(typeof(Binder))] U u) where U : IThing {
        var a = nameof(Order);
        var b = nameof(Invoice.Total);
        var c = nameof(Shop.Models.Receipt.Id);
        var d = nameof(id);
        var e = nameof(Get);
        var f = nameof(Name);
        var g = nameof(request.Command.Id);
        var h = nameof(List<Order>);
        var Local = 1;
        var i = nameof(Local);
        return default;
    }
}
[assembly: InternalsVisibleTo("Shop.Tests")]
`)
	res, err := parse.ParseFile(parse.NewRegistry(), path)
	if err != nil {
		t.Fatal(err)
	}
	props := map[graph.NodeID]map[string]string{}
	for _, n := range res.Nodes {
		props[n.ID] = n.Props
	}
	for _, e := range res.Edges {
		if e.Type == parse.EdgeCalls && e.To == "symbol:nameof" {
			t.Errorf("nameof recorded as a call from %s", e.From)
		}
	}
	typ := graph.NodeID("type:" + path + "#Repo")
	get := graph.NodeID("method:" + path + "#Repo.Get(TKey,U)")
	mod := graph.NodeID("module:" + path)
	for _, c := range []struct {
		id         graph.NodeID
		prop, want string
	}{
		// Class and property attributes belong to the type; the attribute's
		// own type arguments are ordinary uses.
		{typ, parse.PropAttrRefs, "Audited,Tagged,Validator,JsonPropertyName"},
		{typ, parse.PropTypeRefs, "Order,IEntity,IKey,Line"},
		// `where T :` names no constant.
		{typ, parse.PropConstRefs, ""},
		// Method, return and parameter attributes belong to the method.
		{get, parse.PropAttrRefs, "HttpGet,Checked,FromRoute,Bound"},
		{get, parse.PropNameofRefs, "Order,Invoice,Receipt,List"},
		{get, parse.PropTypeRefs, "TKey,Binder,IThing,Invoice,Shop,Order"},
		{mod, parse.PropAttrRefs, "InternalsVisibleTo"},
	} {
		if got := props[c.id][c.prop]; got != c.want {
			t.Errorf("%s %s = %q, want %q", c.id, c.prop, got, c.want)
		}
	}
}
