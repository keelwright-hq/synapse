package parse

import (
	"strings"
	"testing"
)

func TestIsRelativeAPIPath(t *testing.T) {
	for s, want := range map[string]bool{
		"api/v1/users":            true,
		"api/users/{}":            true,
		"api/v1/users?page=2":     true,
		"api/v1/report.json":      true,
		"users":                   false, // one segment: a key or a page, not enough to read as a path
		"users/{}":                false,
		"./api/users":             false,
		"../api/users":            false,
		"?q=1":                    false,
		"#top":                    false,
		"mailto:a@b.example/x":    false,
		"templates/user-row.html": false,
		"assets/app.js":           false,
		"some words/with spaces":  false,
		"":                        false,
	} {
		if got := isRelativeAPIPath(s); got != want {
			t.Errorf("isRelativeAPIPath(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestFillURLTemplateConstants(t *testing.T) {
	consts := map[string]string{
		"Routes.ItemsBase":    "/api/v1/tenants",
		"Routes.TenantPrefix": "api/v1/tenants/",
		"Routes.Abs":          "https://other.example.com/api",
		"Routes.Query":        "/api?x=1",
	}
	value := func(name string) (string, bool) { v, ok := consts[name]; return v, ok }
	for tmpl, want := range map[string]string{
		"§Routes.ItemsBase§/{}/items":        "/api/v1/tenants/{}/items",
		"§Routes.TenantPrefix§{}/items":      "/api/v1/tenants/{}/items",
		"/v2§Routes.ItemsBase§/{}":           "/v2/api/v1/tenants/{}",
		"§Routes.Abs§/{}/items":              "",
		"§Routes.Query§/items":               "",
		"§Routes.Missing§/{}/items":          "",
		"§Routes.ItemsBase§":                 "/api/v1/tenants",
		"§Routes.ItemsBase§/{}§Routes.Abs§x": "",
	} {
		_, got, ok := FillURLTemplate(tmpl, false, URLScope{Const: value})
		if ok != (want != "") || got != want {
			t.Errorf("FillURLTemplate(%q) = %q, %v; want %q", tmpl, got, ok, want)
		}
	}
}

// A C# URL built from a constant this file can't evaluate keeps the call's
// usual record (base token from the name, as before) and adds the base tokens
// before the constant and a template for the index to fill in. Same-file
// constants are still inlined; camelCase names (fields) are no constants.
func TestHTTPCSharpClientConstTemplates(t *testing.T) {
	src := `
using System.Net.Http;
namespace Shop;
public class TenantsClient
{
    private readonly HttpClient _http;
    private readonly string _baseUrl;
    private const string Local = "/api/local";

    public Task<string> List(string t) => _http.GetStringAsync($"{Routes.ItemsBase}/{t}/items");
    public Task<string> Count(string t) => Fetch($"{_baseUrl}{Routes.TenantPrefix}{t}/items/count");
    public Task<string> Mid(string t) => _http.GetStringAsync($"/v2/{Api.Routes.Part}/{t}/items");
    public Task<string> Same(string t) => _http.GetStringAsync($"{Local}/{t}/items");
    public Task<string> Field(string t) => _http.GetStringAsync($"{_baseUrl}/{t}/items/all");

    private Task<string> Fetch(string url) => _http.GetStringAsync(url);
}
`
	want := []string{
		// A runtime base, then the constant: the old reading had no tail
		// (a parameter follows the base), so only the template can link it.
		"method:Shop/TenantsClient.cs#TenantsClient.Count(string) http_calls wrapper|Fetch|0|*|TENANTPREFIX;_BASEURL|||11|_BASEURL|§Routes.TenantPrefix§{}/items/count",
		"method:Shop/TenantsClient.cs#TenantsClient.Fetch(string) http_wrapper 0|GET|TYPEDCLIENT_TENANTSCLIENT",
		"method:Shop/TenantsClient.cs#TenantsClient.Field(string) http_calls direct|||GET|_BASEURL|/{}/items/all||14",
		// A leading constant: as before, its name is the base token.
		"method:Shop/TenantsClient.cs#TenantsClient.List(string) http_calls direct|||GET|ITEMSBASE|/{}/items||10||§Routes.ItemsBase§/{}/items",
		"method:Shop/TenantsClient.cs#TenantsClient.Mid(string) http_calls direct|||GET|TYPEDCLIENT_TENANTSCLIENT;TYPEDCLIENT__ROOTED|/v2/{}/{}/items||12|TYPEDCLIENT_TENANTSCLIENT;TYPEDCLIENT__ROOTED|/v2/§Api.Routes.Part§/{}/items",
		"method:Shop/TenantsClient.cs#TenantsClient.Same(string) http_calls direct|||GET|TYPEDCLIENT_TENANTSCLIENT;TYPEDCLIENT__ROOTED|/api/local/{}/items||13",
	}
	got := httpProps(t, "Shop/TenantsClient.cs", src)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// JS and Python calls with a path that has no leading '/' are recorded under
// '/' with no origin token, so binding only infers them by suffix. Assets,
// one-segment strings and './x' stay unrecorded.
func TestHTTPRelativePaths(t *testing.T) {
	js := `
const api = { get(path) { return fetch(path); } };
export function lookup(name) { return api.get(` + "`api/v1/users/${name}`" + `); }
export function create(body) { return fetch('api/v1/users', { method: 'POST', body }); }
export function viaWrapper() { return api.get('api/v1/teams'); }
export function tmpl() { return fetch('templates/row.html'); }
export function one() { return fetch('users'); }
export function dot() { return fetch('./api/users'); }
export function abs() { return fetch('/api/v1/abs'); }
`
	wantJS := []string{
		"func:web/users.js#abs http_calls direct|||GET|/|/api/v1/abs||9",
		"func:web/users.js#create http_calls direct|||POST||/api/v1/users||4",
		"func:web/users.js#lookup http_calls wrapper|api.get|0|GET||/api/v1/users/{}||3",
		"func:web/users.js#viaWrapper http_calls wrapper|api.get|0|GET||/api/v1/teams||5",
	}
	var got []string
	for _, l := range httpProps(t, "web/users.js", js) {
		if strings.Contains(l, " http_calls ") {
			got = append(got, l)
		}
	}
	if strings.Join(got, "\n") != strings.Join(wantJS, "\n") {
		t.Fatalf("js got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantJS, "\n"))
	}

	py := `
import os
import httpx

client = httpx.Client(base_url=os.environ["API_URL"])

def find_user(name):
    return client.get(f"api/v1/users/by-name/{name}")

def page():
    return client.get("index")
`
	got = nil
	for _, l := range httpProps(t, "app/api.py", py) {
		if strings.Contains(l, " http_calls ") {
			got = append(got, l)
		}
	}
	wantPy := []string{"func:app/api.py#find_user http_calls direct|||GET|API_URL|/api/v1/users/by-name/{}||8"}
	if strings.Join(got, "\n") != strings.Join(wantPy, "\n") {
		t.Fatalf("py got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantPy, "\n"))
	}
}
