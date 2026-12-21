package parse

import (
	"strings"
	"testing"
)

func TestFillURLTemplateHelpers(t *testing.T) {
	var scope URLScope
	helpers := map[string][]string{
		"Base":   {"/api/v1/tenants/⟦0⟧"},
		"Items":  {"⟦Base¦⟦0⟧⟧/items"},
		"Named":  {"⟦Items¦⟦0⟧⟧/⟦1⟧"},
		"Paged":  {"⟦Items¦⟦0⟧⟧?"},
		"Const":  {"§Routes.Api§/items/⟦0⟧"},
		"Opts":   {"§Options.Base§/shop/items"},
		"Root":   {"{SHOP__URL}"},
		"Join":   {"⟦0⟧⟦1⟧"},
		"Agree":  {"/shop/items", "/shop/items"},
		"Differ": {"/shop/items", "/shop/orders"},
		"Loop":   {"⟦Loop⟧/shop/items"},
		"Fan":    {"⟦Fan2⟧⟦Fan2⟧⟦Fan2⟧⟦Fan2⟧⟦Fan2⟧"},
		"Fan2":   {"⟦Fan3⟧⟦Fan3⟧⟦Fan3⟧⟦Fan3⟧⟦Fan3⟧"},
		"Fan3":   {"⟦Fan4⟧⟦Fan4⟧⟦Fan4⟧⟦Fan4⟧⟦Fan4⟧"},
		"Fan4":   {"/a"},
		"Abs":    {"https://shop.example.com/api/items"},
	}
	scope = URLScope{
		Const: func(ref string) (string, bool) { return "/api", ref == "Routes.Api" },
		Helpers: func(name string, args int) []URLHelper {
			var out []URLHelper
			for _, tmpl := range helpers[name] {
				out = append(out, URLHelper{Template: tmpl, Scope: scope})
			}
			return out
		},
	}
	for _, c := range []struct {
		tmpl string
		base bool
		want string // tokens and tail, or "" when the call keeps its own record
	}{
		{"⟦Items¦{T}⟧", false, " /api/v1/tenants/{}/items"},
		{"⟦Items¦{T}⟧/archived", true, " /api/v1/tenants/{}/items/archived"},
		{"⟦Named¦{T}¦archived⟧", false, " /api/v1/tenants/{}/items/archived"},
		{"⟦Named¦{T}¦a/b⟧", false, " /api/v1/tenants/{}/items/a/b"},
		{"⟦Paged¦{T}⟧&x=/y", false, " /api/v1/tenants/{}/items"},
		{"⟦Const¦⟦Unknown⟧⟧", false, " /api/items/{}"},
		{"⟦Opts⟧", false, "BASE;OPTS /shop/items"}, // Options.Base is no constant: a runtime base
		{"⟦Root⟧/shop/items", false, ""},           // nothing but a base: the call's own record says as much
		{"⟦Root⟧⟦Agree⟧", false, "ROOT;SHOP__URL /shop/items"},
		{"⟦Join¦{BASEURL}¦/shop/items⟧", false, "BASEURL;JOIN /shop/items"},
		{"⟦Join¦{A}¦{B}⟧/shop/items", false, ""}, // where does the path start?
		{"⟦Named¦{T}⟧", false, ""},               // an argument left out
		{"⟦Agree⟧", false, " /shop/items"},
		{"⟦Differ⟧", false, ""},
		{"⟦Loop⟧", false, ""},
		{"⟦Fan⟧", false, ""},
		{"⟦Abs⟧", false, ""},
		{"⟦Unknown⟧/shop/items", false, ""},
		{"/v2/⟦Unknown⟧/§Routes.Api§", false, " /v2/{}/api"},
		{"⟦Unknown⟧{}§Routes.Api§/items", false, ""},
		{"⟦Items¦{T}", false, ""}, // malformed
	} {
		tokens, tail, ok := FillURLTemplate(c.tmpl, c.base, scope)
		got := ""
		if ok {
			got = strings.Join(tokens, ";") + " " + tail
		}
		if got != c.want {
			t.Errorf("FillURLTemplate(%q) = %q, want %q", c.tmpl, got, c.want)
		}
	}
}

func TestCSharpURLHelperRecords(t *testing.T) {
	src := `
namespace Shop;
public abstract class Paths
{
    private const string Prefix = "/api/v1";
    private readonly string _root;
    public string Tenant(string t) => $"{Prefix}/tenants/{t}";
    public string Items(string t, int page = 1) => $"{Tenant(t)}/{Routes.Items}?page={page}&sort=name asc";
    public string Root() { return _root + Routes.Api(); }
    public System.Uri AsUri(string t) => new Uri(Paths.Tenant(t), UriKind.Relative);
    public abstract string For(string t);
    public string Named(string t) => Tenant(t: t);
    public string Escaped(string t) => "/x/" + Uri.EscapeDataString(t);
    public string Two(bool b) { if (b) return "/a"; return "/b"; }
    public string Built(string t) { var u = "/a"; u += t; return u; }
    public string Message(string t) => $"not found: {t}";
    public string Join(params string[] parts) => "/x/" + parts;
    public static string Ext(this Item i, string t) => "/x/" + t;
    public string Echo(string t) => t;
    public int Count(string t) => 1;
}
`
	res, err := ParseSource(nil, "Paths.cs", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, n := range res.Nodes {
		if v := n.Props[PropURLHelper]; v != "" {
			got[n.Name] = v
		}
	}
	want := map[string]string{
		"Tenant":  "1|1|/api/v1/tenants/⟦0⟧",
		"Items":   "1|2|⟦Tenant¦⟦0⟧⟧/§Routes.Items§?",
		"Root":    "0|0|{_ROOT}⟦Routes.Api⟧",
		"AsUri":   "1|1|⟦Paths.Tenant¦⟦0⟧⟧",
		"For":     "-",
		"Escaped": "1|1|/x/{ESCAPEDATASTRING}",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
		delete(got, k)
	}
	if len(got) > 0 {
		t.Errorf("unexpected records: %v", got)
	}
}
