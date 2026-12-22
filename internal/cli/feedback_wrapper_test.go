package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/feedback"
)

const wrapperHelperCS = `using System.Net.Http;
using System.Threading.Tasks;
namespace Acme.Bff;
public class HttpHelper
{
    private readonly HttpClient _http;
    public HttpHelper(HttpClient http) { _http = http; }
    public async Task<T> Get<T>(string url) { await _http.GetAsync(url); return default; }
    public async Task<T> Post<T>(string url, object body) { await _http.PostAsJsonAsync(url, body); return default; }
    public void SendAudit(string label, string note) { }
    public async Task PutNamed(string name, string url) { await _http.PutAsJsonAsync(url, name); }
}
`

// wrapperServiceCS has three calls through the helper, whose field is
// declared with the type HELPER.
const wrapperServiceCS = `using System.Threading.Tasks;
namespace Acme.Bff;
public class UserService
{
    private readonly HELPER _helper;
    public Task<object> Find(string name) => _helper.Get<object>($"/api/v1/users/by-name/{name}");
    public Task<object> Create(object body) => _helper.Post<object>("/api/v1/users", body);
    public Task<object> Ping() => _helper.Get<object>("/api/v1/users/ping");
}
`

func wrapperCoverage(t *testing.T, files map[string]string, args ...string) (feedback.WrapperReport, *feedback.Report, string) {
	t.Helper()
	root, data := t.TempDir(), t.TempDir()
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runCLI(t, "--repo", "bff", "--data-dir", data, "index", root)
	rep, md, _ := runCoverage(t, append([]string{"--data-dir", data, root}, args...)...)
	w := rep.Members[0].WrapperCalls
	if w.Sites != w.Resolved+w.PassedOn+w.Routes+w.OtherNames+w.Unresolved {
		t.Fatalf("counts do not add up to the sites: %+v", w)
	}
	if rep.HTTP.WrapperUnresolved != w.Unresolved {
		t.Fatalf("total %d, member %d", rep.HTTP.WrapperUnresolved, w.Unresolved)
	}
	return w, rep, md
}

func reasonCounts(cs []feedback.Count) map[string]int {
	out := map[string]int{}
	for _, c := range cs {
		out[c.Name] = c.Count
	}
	return out
}

// The same three calls are wrapper_unresolved when their receiver has no
// known type, and client calls when it has.
func TestFeedbackCoverageWrapperUnresolved(t *testing.T) {
	src := func(typ string) map[string]string {
		return map[string]string{"HttpHelper.cs": wrapperHelperCS, "UserService.cs": strings.Replace(wrapperServiceCS, "HELPER", typ, 1)}
	}
	w, rep, md := wrapperCoverage(t, src("dynamic"))
	if w.Unresolved != 3 || w.Resolved != 0 || reasonCounts(w.Reasons)["call_unresolved"] != 3 || len(w.Cards) != 3 {
		t.Fatalf("unresolved: %+v", w)
	}
	if rep.HTTP.ClientCalls != 0 {
		t.Fatalf("unresolved wrapper calls counted as client calls: %+v", rep.HTTP)
	}
	if !strings.Contains(md, "| `call_unresolved` | 3 |") || !strings.Contains(md, "C#: GET /api/v1/{seg}/{seg}/{param} passed as argument 1 from a method") {
		t.Fatalf("markdown:\n%s", md)
	}
	for _, leak := range []string{"HttpHelper", "UserService", "_helper", "by-name", "ping", "bff"} {
		if strings.Contains(md, leak) {
			t.Fatalf("report leaks %q:\n%s", leak, md)
		}
	}

	w, rep, _ = wrapperCoverage(t, src("HttpHelper"))
	if w.Unresolved != 0 || w.Resolved != 3 || rep.HTTP.ClientCalls != 3 {
		t.Fatalf("resolved: %+v, client calls %d", w, rep.HTTP.ClientCalls)
	}
}

// One site per reason, and the recorded calls that are not requests: a
// route declaration and a name that does not read like a request.
func TestFeedbackCoverageWrapperReasons(t *testing.T) {
	w, _, _ := wrapperCoverage(t, map[string]string{
		"HttpHelper.cs": wrapperHelperCS,
		"Calls.cs": `using System.Threading.Tasks;
namespace Acme.Bff;
public class Calls
{
    private readonly HttpHelper _helper;
    public void NotDeclared(Acme.Lib.Sdk sdk) { sdk.FetchPage("/api/v1/pages"); }
    public void NoRequest() { _helper.SendAudit("/api/v1/audit", "x"); }
    public void OtherArgument() { _helper.PutNamed("/api/v1/names", "x"); }
    public void UrlUnresolved() { _helper.Get<object>($"{Paths.Users}/{1}"); }
    public void OtherName(Acme.Lib.Browser page) { page.Goto("/admin/users"); }
}
`,
		"Program.cs": `var app = WebApplication.Create();
app.MapGet("/api/v1/items", () => "ok");
app.Run();
`,
	}, "--max-items", "2")
	got := reasonCounts(w.Reasons)
	for _, r := range []string{"not_declared", "no_request_found", "other_argument", "url_unresolved"} {
		if got[r] != 1 {
			t.Errorf("%s = %d, want 1 (%v)", r, got[r], got)
		}
	}
	if w.Routes != 1 || w.OtherNames != 1 {
		t.Errorf("routes %d other names %d, want 1 and 1", w.Routes, w.OtherNames)
	}
	if len(w.Cards) != 2 {
		t.Errorf("--max-items 2 listed %d", len(w.Cards))
	}
}

// Calls the index settled as HttpClient calls (a base class's field, a local
// a method returns) are direct client calls, not wrapper sites. The same
// method on an inherited field of another type stays a wrapper site.
func TestCoverageInheritedClientIsNotAWrapper(t *testing.T) {
	w, rep, _ := wrapperCoverage(t, map[string]string{
		"Base.cs": `namespace Acme.Bff;
public abstract class ClientBase
{
    protected readonly HttpClient _http;
    protected readonly IStore _store;
    protected HttpClient CreateHttpClient() => new HttpClient();
}
`,
		"Items.cs": `namespace Acme.Bff;
public class Items : ClientBase
{
    public Task List() => _http.GetAsync("/api/v1/items/all");
    public async Task Made() { var c = CreateHttpClient(); await c.GetAsync("/api/v1/items/made"); }
    public Task Stored() => _store.GetAsync("/api/v1/items/stored");
}
`,
	})
	if w.Sites != 1 || w.Unresolved != 1 {
		t.Errorf("wrapper sites = %+v, want only _store.GetAsync", w)
	}
	got := map[string]int{}
	for _, c := range rep.Members[0].ClientCalls {
		got[c.Name] = c.Count
	}
	if got["direct"] != 2 || got["wrapper"] != 1 || rep.HTTP.ClientCalls != 2 {
		t.Errorf("client calls = %v, total %d", got, rep.HTTP.ClientCalls)
	}
}
