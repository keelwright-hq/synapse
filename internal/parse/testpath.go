package parse

import (
	"path"
	"strings"
)

// testDirs are directory names whose files are tests, mocks or fixtures.
var testDirs = map[string]bool{
	"test": true, "tests": true, "__tests__": true, "spec": true, "specs": true,
	"mock": true, "mocks": true, "__mocks__": true, "fixture": true, "fixtures": true,
	"__fixtures__": true, "testdata": true, "e2e": true, "cypress": true,
}

// testFileMarkers are dot-separated name parts that mark a test, mock or
// fixture file: orders.test.ts, handlers.mock.ts, api.spec.js.
var testFileMarkers = map[string]bool{
	"test": true, "tests": true, "spec": true, "mock": true, "mocks": true,
	"fixture": true, "fixtures": true, "stories": true, "e2e": true,
}

// mockWords are name parts that mark a mock or fake when the name is split
// on '.', '_' and '-' (mock_server.py, fake-api.ts, orders.stub.js). Broader
// words like "test", "spec" or "fixtures" stay dot-only above: api-spec.ts
// and load_fixtures.py are not tests.
var mockWords = map[string]bool{
	"mock": true, "mocks": true, "fake": true, "fakes": true, "stub": true, "stubs": true,
}

// IsMockName reports a file base name or function name that names a mock,
// fake or stub: a mock word as one of its '.', '_' or '-' separated parts
// (mock_server, fake_api, orders-mock, mock_suggest), or a camelCase or
// PascalCase name that starts with one (mockServer, FakeOrdersApi).
func IsMockName(name string) bool {
	for _, part := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == '.' || r == '_' || r == '-'
	}) {
		if mockWords[part] {
			return true
		}
	}
	for _, w := range []string{"mock", "fake", "stub"} {
		if len(name) > len(w) && strings.EqualFold(name[:len(w)], w) && name[len(w)] >= 'A' && name[len(w)] <= 'Z' {
			return true
		}
	}
	return false
}

// IsTestPath reports a repo-relative path that holds tests, mocks or
// fixtures rather than the code a service runs: a test, mock or fixture
// directory (test/, __mocks__/, testdata/), a .NET test project
// (Orders.Api.Tests/), or a test-named file (x.test.ts, x_test.go,
// test_x.py, OrdersControllerTests.cs, x.mock.ts), or a mock-named file
// (mock_server.py, fake_api.py, mockServer.ts; see IsMockName).
func IsTestPath(p string) bool {
	p = strings.ReplaceAll(p, "\\", "/")
	dir, file := path.Split(p)
	for _, seg := range strings.Split(strings.Trim(dir, "/"), "/") {
		if testDirs[strings.ToLower(seg)] {
			return true
		}
		// .NET test projects: Orders.Tests, Orders.IntegrationTests,
		// Orders.IntegrationTest, Orders.Specs (a PascalCase ...Tests or
		// ...Test part, not foo.contests).
		if i := strings.LastIndex(seg, "."); i > 0 {
			last := seg[i+1:]
			switch strings.ToLower(last) {
			case "tests", "test", "specs":
				return true
			}
			if strings.HasSuffix(last, "Tests") || pascalTest(last) {
				return true
			}
		}
	}
	base := file
	if i := strings.LastIndex(base, "."); i > 0 {
		base = base[:i]
	}
	if IsMockName(base) {
		return true
	}
	lb := strings.ToLower(base)
	parts := strings.Split(lb, ".")
	for _, part := range parts[1:] {
		if testFileMarkers[part] {
			return true
		}
	}
	switch {
	case strings.HasSuffix(lb, "_test"), strings.HasPrefix(lb, "test_"), strings.HasSuffix(lb, "_spec"):
		return true
	case strings.HasSuffix(base, "Tests"), pascalTest(base):
		// OrdersControllerTests.cs, OrderServiceTest.java (PascalCase only:
		// "latest" or "contest" are not tests, nor an acronym like ABTest).
		return true
	}
	return false
}

// pascalTest reports a PascalCase name that ends in the word Test.
func pascalTest(name string) bool {
	return strings.HasSuffix(name, "Test") && len(name) > 4 && isLowerASCII(name[len(name)-5])
}

func isLowerASCII(c byte) bool { return c >= 'a' && c <= 'z' }
