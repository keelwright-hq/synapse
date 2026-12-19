package cli_test

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/rank"
)

// v0.6.0 retest issues 1 to 4: a member that calls another service and also
// holds a mock of it (mock_server.py), a generic helper calling
// /api/v1/{type}/{id}, and a call that only a mock handler serves.
func TestWorkspaceMockInCallingMember(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-mock-member")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	endpoint := func(q string) rank.EndpointResult {
		t.Helper()
		out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--json", "--endpoint", q)
		var res rank.EndpointResult
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatalf("decode: %v\n%s", err, out)
		}
		return res
	}
	callers := func(r rank.EndpointRoute) string {
		var out []string
		for _, l := range r.Consumers {
			for _, s := range l.Sites {
				out = append(out, s.Repo+":"+s.Symbol+" "+s.Match)
			}
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}

	// mock_server.py is a mock, so the f-string and constant clients reach
	// the real provider. The parameterised calls (/widgets/{id}, /{type}/{id})
	// are not taken to be /widgets/suggest.
	res := endpoint("GET /api/v1/widgets/suggest")
	if len(res.Providers) != 1 || res.Providers[0].Repo != "suggest-svc" {
		t.Fatalf("providers = %+v", res.Providers)
	}
	if got := callers(res.Providers[0]); got != "service-b:suggest_const path_suffix,service-b:suggest_fstring path_suffix" {
		t.Fatalf("callers = %s", got)
	}
	if len(res.Mocks) != 1 || res.Mocks[0].Path != "mock_server.py" || callers(res.Mocks[0]) != "" {
		t.Fatalf("mocks = %+v", res.Mocks)
	}
	if len(res.Unlinked) != 0 {
		t.Fatalf("unlinked = %+v", res.Unlinked)
	}

	// Only a mock-named handler serves the weekly report: no provider, and
	// the call site is listed as an unlinked caller.
	res = endpoint("/api/v1/reports/weekly")
	if len(res.Providers) != 0 || len(res.Mocks) != 1 || res.Mocks[0].TestReason != "handler" {
		t.Fatalf("weekly: providers %+v mocks %+v", res.Providers, res.Mocks)
	}
	if len(res.Unlinked) != 1 || res.Unlinked[0].Symbol != "fetch_weekly" || res.Unlinked[0].Path != "client.py" {
		t.Fatalf("weekly unlinked = %+v", res.Unlinked)
	}

	out := runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--json", "--calls-from", "service-b")
	var calls rank.ServiceResult
	if err := json.Unmarshal(out, &calls); err != nil {
		t.Fatalf("decode: %v\n%s", err, out)
	}
	if len(calls.Services) != 1 || calls.Services[0].Repo != "suggest-svc" || calls.Services[0].Calls != 2 {
		t.Fatalf("calls-from = %+v", calls.Services)
	}
	if calls.SameMember != 1 || calls.MockOnly != 1 {
		t.Fatalf("same-member %d, mock-only %d, want 1 and 1", calls.SameMember, calls.MockOnly)
	}
	text := string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--calls-from", "service-b"))
	for _, want := range []string{"plus 1 same-member call(s)", "1 unlinked call(s) match only a mock route"} {
		if !strings.Contains(text, want) {
			t.Fatalf("calls-from text lacks %q:\n%s", want, text)
		}
	}
	text = string(runCLI(t, "query", "services", "--workspace", ws, "--data-dir", data, "--endpoint", "/api/v1/reports/weekly"))
	if !strings.Contains(text, "unlinked callers (path matches, linked to no route): 1 site(s)\n  service-b:client.py:") {
		t.Fatalf("endpoint text:\n%s", text)
	}
}
