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

// IsTestPath reports a repo-relative path that holds tests, mocks or
// fixtures rather than the code a service runs: a test, mock or fixture
// directory (test/, __mocks__/, testdata/), a .NET test project
// (Orders.Api.Tests/), or a test-named file (x.test.ts, x_test.go,
// test_x.py, OrdersControllerTests.cs, x.mock.ts).
func IsTestPath(p string) bool {
	p = strings.ReplaceAll(p, "\\", "/")
	dir, file := path.Split(p)
	for _, seg := range strings.Split(strings.Trim(dir, "/"), "/") {
		if testDirs[strings.ToLower(seg)] {
			return true
		}
		// .NET test projects: Orders.Tests, Orders.IntegrationTests,
		// Orders.Specs (a PascalCase ...Tests part, not foo.contests).
		if i := strings.LastIndex(seg, "."); i > 0 {
			last := seg[i+1:]
			switch strings.ToLower(last) {
			case "tests", "test", "specs":
				return true
			}
			if strings.HasSuffix(last, "Tests") {
				return true
			}
		}
	}
	base := file
	if i := strings.LastIndex(base, "."); i > 0 {
		base = base[:i]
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
	case strings.HasSuffix(base, "Tests"), strings.HasSuffix(base, "Test") && len(base) > 4 && isLowerASCII(base[len(base)-5]):
		// OrdersControllerTests.cs, OrderServiceTest.java (PascalCase only:
		// "latest" or "contest" are not tests, nor an acronym like ABTest).
		return true
	}
	return false
}

func isLowerASCII(c byte) bool { return c >= 'a' && c <= 'z' }
