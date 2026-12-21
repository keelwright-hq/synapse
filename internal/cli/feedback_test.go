package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/keelwright-hq/synapse/internal/cli"
	"github.com/keelwright-hq/synapse/internal/feedback"
	"github.com/keelwright-hq/synapse/internal/usage"
)

// runCoverage runs feedback coverage with its flags reset to their defaults
// (cobra keeps flag values between Execute calls in one process).
func runCoverage(t *testing.T, args ...string) (*feedback.Report, string, []byte) {
	t.Helper()
	c, _, err := cli.RootCommand().Find([]string{"feedback", "coverage"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"names", "snippets", "out", "max-items", "no-usage"} {
		if fl := c.Flags().Lookup(f); fl != nil {
			_ = fl.Value.Set(fl.DefValue)
			fl.Changed = false
		}
	}
	out := t.TempDir()
	stdout := runCLI(t, append([]string{"feedback", "coverage", "--out", out}, args...)...)
	data, err := os.ReadFile(filepath.Join(out, "synapse-feedback.json"))
	if err != nil {
		t.Fatal(err)
	}
	var rep feedback.Report
	if err := json.Unmarshal(data, &rep); err != nil {
		t.Fatal(err)
	}
	md, err := os.ReadFile(filepath.Join(out, "synapse-feedback.md"))
	if err != nil {
		t.Fatal(err)
	}
	return &rep, string(md), stdout
}

func TestFeedbackCoverageWorkspace(t *testing.T) {
	ws := httpWorkspaceFixtureDir(t)
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)

	rep, md, _ := runCoverage(t, "--workspace", ws, "--data-dir", data)
	if rep.Header.Mode != "workspace" || rep.Header.Members != 4 || rep.Header.Names {
		t.Fatalf("header: %+v", rep.Header)
	}
	// Redacted by default: no member, env or route literal leaks.
	for _, leak := range []string{"scores", "worker", "API_URL", "api-svc", "player", "users"} {
		if strings.Contains(md, leak) {
			t.Fatalf("report leaks %q:\n%s", leak, md)
		}
	}
	if rep.HTTP.ClientCalls != 4 || rep.HTTP.Linked != 4 || len(rep.HTTP.Unlinked) != 0 {
		t.Fatalf("http: %+v", rep.HTTP)
	}
	var links []string
	for _, l := range rep.ServiceMap {
		links = append(links, l.From+">"+l.To)
	}
	if strings.Join(links, ",") != "member#3>member#1,member#3>member#2,member#4>member#1" {
		t.Fatalf("service map: %v", links)
	}
	if !rep.Members[0].Corpus.StatsSaved || rep.Members[0].Corpus.Files[0].Name != "JS" {
		t.Fatalf("corpus: %+v", rep.Members[0].Corpus)
	}

	rep, md, _ = runCoverage(t, "--workspace", ws, "--data-dir", data, "--names")
	if !rep.Header.Names || !strings.Contains(md, "Names are included") {
		t.Fatalf("--names not recorded in the header")
	}
	// web reads window.location.origin: names, not env vars, so no base_env
	// guess and no undeclared env.
	if len(rep.HTTP.Envs) != 0 || len(rep.Suggested.Guesses) != 0 {
		t.Fatalf("envs %+v guesses %+v", rep.HTTP.Envs, rep.Suggested.Guesses)
	}
	if !strings.Contains(rep.Suggested.YAML, "base_env: [API_URL]") || !strings.Contains(rep.Suggested.YAML, "gateway_prefix: /api-svc") {
		t.Fatalf("declared settings dropped from the draft:\n%s", rep.Suggested.YAML)
	}
}

func TestFeedbackCoverageFolders(t *testing.T) {
	fixture := filepath.Join(filepath.Dir(filepath.Dir(workspaceFixtureDir(t))), "..", "bench", "harness", "fixture-mesh-retest")
	data := t.TempDir()
	out := t.TempDir()
	c, _, _ := cli.RootCommand().Find([]string{"feedback", "coverage"})
	for _, f := range []string{"names", "snippets", "max-items"} {
		fl := c.Flags().Lookup(f)
		_ = fl.Value.Set(fl.DefValue)
	}
	runCLI(t, "feedback", "coverage", "--data-dir", data, "--out", out,
		filepath.Join(fixture, "suggest-svc"), filepath.Join(fixture, "service-b"), filepath.Join(fixture, "identity"))
	yaml, err := os.ReadFile(filepath.Join(out, "synapse.suggested.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// service-b's three calls read SUGGEST_SERVICE_URL and all land on
	// suggest-svc's routes; the local draft keeps real names.
	if !strings.Contains(string(yaml), "- name: suggest-svc") || !strings.Contains(string(yaml), "base_env: [SUGGEST_SERVICE_URL]") ||
		!strings.Contains(string(yaml), "3 of 3 call(s) that read SUGGEST_SERVICE_URL match routes of suggest-svc") {
		t.Fatalf("suggested yaml:\n%s", yaml)
	}
	var rep feedback.Report
	data2, _ := os.ReadFile(filepath.Join(out, "synapse-feedback.json"))
	if err := json.Unmarshal(data2, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Header.Mode != "folders" || strings.Contains(string(data2), "SUGGEST_SERVICE_URL") {
		t.Fatalf("mode %s; report must be redacted", rep.Header.Mode)
	}
	// The two root-relative calls in service-b have too few literal segments;
	// one of them would match suggest-svc's /api/v1/widgets/{} route.
	reasons := map[string]int{}
	for _, c := range rep.HTTP.Unlinked {
		reasons[c.Name] = c.Count
	}
	if reasons["dynamic_path"] != 2 || len(reasons) != 1 {
		t.Fatalf("unlinked: %v", rep.HTTP.Unlinked)
	}
	named := 0
	for _, c := range rep.HTTP.UnlinkedCards {
		if c.Reason == "dynamic_path (member#1)" && strings.Contains(c.Shape, "Python: GET /api/v1/{seg}/{param}") && strings.Contains(c.Shape, "root-relative URL") {
			named++
		}
	}
	if named != 1 {
		t.Fatalf("cards: %+v", rep.HTTP.UnlinkedCards)
	}
}

func TestFeedbackCoverageSingleRepo(t *testing.T) {
	root := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-mocks", "web")
	data := t.TempDir()
	runCLI(t, "--repo", "web", "--data-dir", data, "index", root)
	rep, md, stdout := runCoverage(t, "--data-dir", data, "--snippets", root)
	if rep.Header.Mode != "repo" || !rep.Header.Snippets || !strings.Contains(md, "code snippets are included") {
		t.Fatalf("header %+v", rep.Header)
	}
	if !strings.Contains(string(stdout), "read it before you share it") {
		t.Fatalf("stdout: %s", stdout)
	}
	if rep.Members[0].MockRoutes == 0 {
		t.Fatalf("mock routes not counted: %+v", rep.Members[0])
	}
	for _, c := range rep.HTTP.UnlinkedCards {
		if len(c.Snippet) == 0 || len(c.Snippet) > 5 {
			t.Fatalf("snippet: %+v", c)
		}
	}
	if !strings.Contains(md, "calls to services outside it show as `no_route`") && len(rep.HTTP.Unlinked) > 0 {
		t.Fatalf("single-repo note missing")
	}
}

// Message links (MediatR, event bus) are counted apart from HTTP call sites
// in the service map, never as a match kind.
func TestFeedbackCoverageServiceMapMessages(t *testing.T) {
	ws := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-csharp-messages")
	data := t.TempDir()
	runCLI(t, "index", "--workspace", ws, "--data-dir", data)
	rep, md, _ := runCoverage(t, "--workspace", ws, "--data-dir", data, "--names")
	var got []string
	for _, l := range rep.ServiceMap {
		if len(l.Match) != 0 {
			t.Fatalf("message link reported with HTTP match kinds: %+v", l)
		}
		got = append(got, l.From+">"+l.To+":"+strings.Repeat("m", l.Messages))
	}
	if strings.Join(got, ",") != "ordering>catalog:mm,ordering>webapp:m" {
		t.Fatalf("service map: %v", got)
	}
	section := md[strings.Index(md, "## Service map"):strings.Index(md, "## HTTP client calls")]
	if strings.Contains(section, "triggers") || !strings.Contains(section, "| ordering | catalog | 0 | none | 2 |") {
		t.Fatalf("service map section:\n%s", section)
	}
}

// The MCP server's call counts (usage.json in the data dir) are part of the
// report, and feedback usage shows and resets them.
func TestFeedbackCoverageUsage(t *testing.T) {
	root := filepath.Join(filepath.Dir(workspaceFixtureDir(t)), "workspace-mocks", "web")
	data := t.TempDir()
	runCLI(t, "--repo", "web", "--data-dir", data, "index", root)

	rep, md, _ := runCoverage(t, "--data-dir", data, root)
	if rep.Usage != nil || !strings.Contains(md, "No counts: no MCP server has written `usage.json`") {
		t.Fatalf("usage with no file: %+v", rep.Usage)
	}

	rec := usage.NewRecorder(data)
	rec.Record("affected", usage.ErrNotFound, 80)
	rec.Record("search_graph", usage.OK, 300)
	rec.Record("affected", usage.Picked, 5000)
	rec.Record("affected", usage.Empty, 40)

	rep, md, stdout := runCoverage(t, "--data-dir", data, root)
	u := rep.Usage
	if u == nil || u.Files != 1 || u.Sessions != 1 || len(u.Tools) != 2 || u.Tools[0].Tool != "affected" {
		t.Fatalf("usage: %+v", u)
	}
	a := u.Tools[0]
	if a.Calls != 3 || a.Errors != 1 || a.Picked != 1 || a.Empty != 1 || a.RetryOther != 1 || a.NoFollowUp != 0 {
		t.Fatalf("affected: %+v", a)
	}
	if !strings.Contains(md, "## Agent tool calls (local counters)") || !strings.Contains(md, "| affected | 3 | 0 | 1 | 1 | 1 | 0 (0) | 1 | 0 |") {
		t.Fatalf("usage section:\n%s", md)
	}
	if !strings.Contains(string(stdout), "agent usage: 4 MCP tool call(s), 1 error(s), from 1 usage.json file(s)") {
		t.Fatalf("stdout: %s", stdout)
	}

	// Left out on purpose must not read as "no MCP server wrote usage.json".
	rep, md, _ = runCoverage(t, "--data-dir", data, "--no-usage", root)
	if rep.Usage != nil || !rep.UsageOmitted || strings.Contains(md, "No counts: no MCP server") ||
		!strings.Contains(md, "Left out of this report (`--no-usage`)") {
		t.Fatalf("--no-usage: usage=%+v omitted=%v\n%s", rep.Usage, rep.UsageOmitted, md)
	}

	c, _, err := cli.RootCommand().Find([]string{"feedback", "usage"})
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Flags().Set("reset", "false")
	out := string(runCLI(t, "feedback", "usage", "--data-dir", data, root))
	if !strings.Contains(out, "| search_graph | 1 | 1 |") {
		t.Fatalf("feedback usage: %s", out)
	}
	out = string(runCLI(t, "feedback", "usage", "--data-dir", data, "--reset", root))
	_ = c.Flags().Set("reset", "false")
	if _, err := os.Stat(filepath.Join(data, usage.FileName)); !os.IsNotExist(err) || !strings.Contains(out, "deleted") {
		t.Fatalf("reset: %v %s", err, out)
	}
}
