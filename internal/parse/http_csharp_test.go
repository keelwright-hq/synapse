package parse

import (
	"sort"
	"strings"
	"testing"
)

func routeRecords(t *testing.T, path, src string) []string {
	t.Helper()
	res, err := ParseSource(nil, path, []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range res.Nodes {
		for _, rec := range DecodeRecords(n.Props[PropHTTPRoutes]) {
			r := rec[0] + " " + NormalizeHTTPPath(rec[1]) + " " + rec[3]
			if len(rec) > 5 {
				r += " [" + rec[5] + "]"
			}
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return out
}

func TestHTTPRoutesASPNetCore(t *testing.T) {
	src := `
[ApiController]
[Route("api/[controller]")]
[Route("api/v2/[controller]")]
public class OrdersController : ControllerBase {
    [HttpGet] public IActionResult List() => Ok();
    [HttpGet("{id:int}", Name = "GetOrder")] public IActionResult Get(int id) => Ok();
    [Microsoft.AspNetCore.Mvc.HttpPostAttribute] public IActionResult Create() => Ok();
    [HttpDelete("~/admin/orders/{id}")] public IActionResult Purge(int id) => Ok();
    [Route("[action]")] public IActionResult ExportAsync() => Ok();
    [NonAction][HttpGet("x")] public IActionResult Hidden() => Ok();
    public IActionResult Conventional() => Ok();
}

[Area("Billing")]
[Route("[area]/invoices")]
public class InvoicesController : Controller {
    [HttpGet(@"{id}/pdf")] public IActionResult Pdf(string id) => Ok();
}

var g = app.MapGroup("/api/shipping").WithTags("s");
var inner = g.MapGroup("labels");
g.MapGet("/rates", ShippingHandlers.Rates);
inner.MapPost("/{orderId}", CreateLabel);
app.MapGroup("/api").MapGet("/health/deep", () => Results.Ok());
app.MapMethods("/api/ping", new[] { "GET", "HEAD" }, () => Results.Ok());
app.MapGet($"/api/{prefix}/x", () => 1);

static class Endpoints {
    static void A(WebApplication app) { var h = app.MapGroup("/a"); h.MapGet("/one", One); }
    static void B(WebApplication app) { h.MapGet("/two", Two); }
}
`
	want := []string{
		"* /api/orders/export ExportAsync",
		"* /api/v2/orders/export ExportAsync",
		"DELETE /admin/orders/{} Purge", // one route under both prefixes
		"GET /a/one One",
		"GET /api/health/deep ",
		"GET /api/orders List",
		"GET /api/orders/{} Get",
		"GET /api/ping ",
		"GET /api/shipping/rates Rates",
		"GET /api/v2/orders List",
		"GET /api/v2/orders/{} Get",
		"GET /billing/invoices/{}/pdf Pdf",
		"GET /two Two", // A's local h does not leak into B
		"HEAD /api/ping ",
		"POST /api/orders Create",
		"POST /api/shipping/labels/{} CreateLabel",
		"POST /api/v2/orders Create",
	}
	got := routeRecords(t, "Api/Program.cs", src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("routes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestHTTPRoutesMSWTagged(t *testing.T) {
	src := `
import { http, HttpResponse } from 'msw';
import { rest } from 'msw';
import * as msw from 'msw';
import express from 'express';
const app = express();
export const handlers = [
  http.get('/api/orders', () => HttpResponse.json([])),
  rest.post('/api/orders', (req, res, ctx) => res(ctx.json({}))),
  msw.http.put('/api/orders', () => HttpResponse.json({})),
];
app.get('/api/real', listReal);
`
	want := []string{
		"GET /api/orders  [msw]",
		"GET /api/real listReal",
		"POST /api/orders  [msw]",
		"PUT /api/orders  [msw]",
	}
	got := routeRecords(t, "src/handlers.ts", src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("routes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestIsMockName(t *testing.T) {
	for name, want := range map[string]bool{
		"mock_suggest": true, "fake_orders": true, "mockSuggest": true, "MockSuggest": true,
		"suggest_mock": true, "get_stub": true,
		"suggest": false, "mocking": false, "Mockingbird": false, "unmock": false, "fakeout": false,
	} {
		if got := IsMockName(name); got != want {
			t.Errorf("IsMockName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestIsTestPath(t *testing.T) {
	for p, want := range map[string]bool{
		"src/mocks/handlers.ts":              true,
		"src/__mocks__/api.ts":               true,
		"test/server.js":                     true,
		"tests/conftest.py":                  true,
		"src/orders.test.ts":                 true,
		"src/orders.spec.js":                 true,
		"src/handlers.mock.ts":               true,
		"pkg/server_test.go":                 true,
		"app/test_routes.py":                 true,
		"Orders.Api.Tests/FakeController.cs": true,
		"Orders.IntegrationTests/Api.cs":     true,
		"Orders.IntegrationTest/Factory.cs":  true,
		"Orders.Contest/Entry.cs":            false,
		"Orders.ABTest/Entry.cs":             false,
		"src/OrdersControllerTests.cs":       true,
		"testdata/fixtures/x/app.js":         true,
		"src/orders.ts":                      false,
		"Controllers/OrdersController.cs":    false,
		"src/latest.ts":                      false,
		"src/contest/routes.ts":              false,
		"src/testing-utils/server.ts":        false,
		"Orders.Api/Program.cs":              false,
		"src/api/attestations.ts":            false,
		"src/foo.contests/routes.ts":         false,
		"src/ABTest.ts":                      false,
		"Orders.Api.UnitTests/Api.cs":        true,
		// Mock, fake and stub names split on '_' and '-' too.
		"svc/mock_server.py":    true,
		"svc/fake_api.py":       true,
		"web/orders-mock.ts":    true,
		"web/api.stub.js":       true,
		"web/mockServer.ts":     true,
		"Api/FakeOrdersApi.cs":  true,
		"svc/api-spec.ts":       false,
		"svc/load_fixtures.py":  false,
		"svc/mockingbird.py":    false,
		"svc/Mockingbird.cs":    false,
		"svc/stubborn_retry.py": false,
		"svc/server.py":         false,
	} {
		if got := IsTestPath(p); got != want {
			t.Errorf("IsTestPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestHTTPCSharpConventionalRecords(t *testing.T) {
	src := `
app.MapControllerRoute(name: "default", pattern: "{controller=Home}/{action=Index}/{id?}");
app.MapControllerRoute("blog", "blog/{*slug}", defaults: new { controller = "Blog", action = "Article" });
app.MapAreaControllerRoute("billing", "Billing", "billing/{controller}/{action=Index}");
app.MapDefaultControllerRoute();
routes.MapRoute("legacy", template: "old/{action}", defaults: new { controller = "Legacy" });

public class HomeController : Controller {
    public IActionResult Index() => View();
    [HttpPost] public IActionResult Save() => Ok();
    [HttpGet][HttpHead] public IActionResult Peek() => Ok();
    [ActionName("Feed")] public Task<IActionResult> RssAsync() => null;
    [HttpGet("about")] public IActionResult About() => View(); // attribute route
    [NonAction] public void Helper() {}
    private IActionResult Hidden() => View();
    public static IActionResult Make() => null;
}
[Area("Billing")] public class InvoicesController : Controller { public IActionResult List() => View(); }
[ApiController] public class ApiOnlyController : ControllerBase { [HttpGet] public IActionResult Get() => Ok(); }
public abstract class BaseController : Controller { public IActionResult Shared() => View(); }
public class Widget { public void Index() {} }
`
	res, err := ParseSource(nil, "Program.cs", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var pats, acts []string
	for _, n := range res.Nodes {
		for _, r := range DecodeRecords(n.Props[PropHTTPCSPatterns]) {
			pats = append(pats, strings.Join(r, "|"))
		}
		for _, r := range DecodeRecords(n.Props[PropHTTPCSActions]) {
			acts = append(acts, strings.Join(r[:5], "|"))
		}
	}
	sort.Strings(acts)
	wantPats := []string{
		"{controller=Home}/{action=Index}/{id?}|||",
		"blog/{*slug}||Blog|Article",
		"billing/{controller}/{action=Index}|Billing||",
		// MapDefaultControllerRoute's record is the first line's: kept once.
		"old/{action}||Legacy|",
	}
	wantActs := []string{
		"Home|Feed|*||RssAsync",
		"Home|Index|*||Index",
		"Home|Peek|GET||Peek",
		"Home|Peek|HEAD||Peek",
		"Home|Save|POST||Save",
		"Invoices|List|*|billing|List",
	}
	if strings.Join(pats, "\n") != strings.Join(wantPats, "\n") {
		t.Errorf("patterns:\n%s\nwant:\n%s", strings.Join(pats, "\n"), strings.Join(wantPats, "\n"))
	}
	if strings.Join(acts, "\n") != strings.Join(wantActs, "\n") {
		t.Errorf("actions:\n%s\nwant:\n%s", strings.Join(acts, "\n"), strings.Join(wantActs, "\n"))
	}
	// [HttpGet("about")] on a conventional controller is an attribute route;
	// [ApiController] with no [Route] keeps its old reading at /.
	if got := routeRecords(t, "Program.cs", src); strings.Join(got, "\n") != "GET / Get\nGET /about About" {
		t.Errorf("routes: %q", got)
	}
}
