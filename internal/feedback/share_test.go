package feedback

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
	"net/url"
	"strings"
	"testing"
)

func shareReport() *Report {
	return &Report{
		Header: Header{Format: Format, Version: "v0.7.0", Commit: "abc1234", OS: "darwin", Arch: "arm64", Members: 2, Names: true},
		Members: []MemberReport{
			{Name: "web", Corpus: Corpus{Files: []Count{{Name: "TS", Count: 40}, {Name: "JS", Count: 3}}}},
			{Name: "api", Corpus: Corpus{Files: []Count{{Name: "C#", Count: 40}, {Name: "JS", Count: 1}}}},
		},
		HTTP: HTTPReport{ClientCalls: 12, Linked: 9},
	}
}

func TestSummary(t *testing.T) {
	got := Summary(shareReport())
	want := "Synapse v0.7.0 (abc1234), darwin/arm64; languages: C#, TS, JS; 2 member(s); 3 of 12 client calls linked to no route"
	if got != want {
		t.Fatalf("Summary:\n got %q\nwant %q", got, want)
	}
	// A dev build stamps the commit as the version: say it once.
	r := shareReport()
	r.Header.Version = "abc1234"
	if s := Summary(r); !strings.HasPrefix(s, "Synapse abc1234, darwin") {
		t.Fatalf("dev build summary: %q", s)
	}
}

func TestSummaryHoldsNoMemberNames(t *testing.T) {
	// Names are kept in this report (--names), but the summary that goes
	// into the issue URL never carries them.
	s := Summary(shareReport())
	for _, name := range []string{"web", "api"} {
		if strings.Contains(s, name) {
			t.Fatalf("summary leaks member name %q: %s", name, s)
		}
	}
}

func TestIssueURL(t *testing.T) {
	u, err := url.Parse(IssueURL(shareReport()))
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "github.com" || u.Path != "/keelwright-hq/synapse/issues/new" {
		t.Fatalf("issue URL points at %s%s", u.Host, u.Path)
	}
	q := u.Query()
	if q.Get("template") != "feedback.yml" {
		t.Fatalf("template = %q", q.Get("template"))
	}
	if q.Get("summary") != Summary(shareReport()) {
		t.Fatalf("summary = %q", q.Get("summary"))
	}
	if q.Get("title") != "Coverage report: v0.7.0, 2 member(s)" {
		t.Fatalf("title = %q", q.Get("title"))
	}
}

// The URL fills the form's fields by id: keep the two in step.
func TestIssueFormHasPrefilledFields(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "ISSUE_TEMPLATE", IssueForm))
	if err != nil {
		t.Fatal(err)
	}
	var form struct {
		Body []struct {
			Type string `yaml:"type"`
			ID   string `yaml:"id"`
		} `yaml:"body"`
	}
	if err := yaml.Unmarshal(data, &form); err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, b := range form.Body {
		ids[b.ID] = b.Type
	}
	if ids["summary"] != "input" || ids["report"] != "upload" {
		t.Fatalf("form fields: %v", ids)
	}
}
