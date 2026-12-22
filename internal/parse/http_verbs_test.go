package parse

import (
	"strings"
	"testing"
)

func TestVerbInName(t *testing.T) {
	for name, want := range map[string]string{
		"HttpPostAsync": "POST", "HttpPost2Async": "POST", "HTTPGet": "GET", "httpDelete": "DELETE", "send_put": "PUT",
		"POSTAsync": "POST", "SendAsync": AnyMethod, "PostponeAsync": AnyMethod, "GetOrPost": AnyMethod, "TargetAsync": AnyMethod, "": AnyMethod,
	} {
		if got := VerbInName(name); got != want {
			t.Errorf("VerbInName(%q) = %s, want %s", name, got, want)
		}
	}
}

func TestVerbArgsRoundTrip(t *testing.T) {
	v := DecodeVerbArgs(VerbArgs{2: VerbParam(1), 0: "POST"}.Encode())
	if p, ok := v.Param(2); v[0] != "POST" || !ok || p != 1 {
		t.Fatalf("got %v", v)
	}
	if _, ok := v.Param(0); ok {
		t.Fatal("a constant verb is not a parameter")
	}
}

// A request's verb that is the method's parameter is recorded by position,
// and calls record the verbs they pass.
func TestHTTPCSharpVerbArguments(t *testing.T) {
	props := strings.Join(httpProps(t, "Api.cs", `using System.Net.Http;
public class Api
{
    private readonly HttpClient _http;
    Task Core(string url, HttpMethod m) => _http.SendAsync(new HttpRequestMessage(m, url));
    Task Named(string verb, string url)
    {
        var r = new HttpRequestMessage { Method = new HttpMethod(verb), RequestUri = new Uri(url) };
        return _http.SendAsync(r);
    }
    Task Changed(string url, HttpMethod m)
    {
        m = HttpMethod.Put;
        return _http.SendAsync(new HttpRequestMessage(m, url));
    }
    Task Local() { var v = HttpMethod.Patch; return Send("/api/a/b", v); }
    Task Text() => Send("/api/a/c", "delete");
    Task PassOn(HttpMethod x) => Send("/api/a/d", x);
}
`), "\n")
	for _, want := range []string{
		"Core(string,HttpMethod) http_wrapper 0|*|TYPEDCLIENT_API|1",    // Core
		"Named(string,string) http_wrapper 1|*|TYPEDCLIENT_API|0",       // Named
		"Changed(string,HttpMethod) http_wrapper 0|*|TYPEDCLIENT_API\n", // Changed
		"|||1=PATCH",  // Local
		"|||1=DELETE", // Text
		"|||1=$0",     // PassOn
	} {
		if !strings.Contains(props, want) {
			t.Errorf("no record with %q in:\n%s", want, props)
		}
	}
}
