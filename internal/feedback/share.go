package feedback

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// IssueRepo is the GitHub repo that receives shared coverage reports.
const IssueRepo = "keelwright-hq/synapse"

// IssueForm is the issue form under .github/ISSUE_TEMPLATE that shared
// reports open. Its "summary" field is filled from the report.
const IssueForm = "feedback.yml"

// Languages lists the languages of indexed files across members, most files
// first, then by name.
func Languages(rep *Report) []string {
	n := map[string]int{}
	for _, m := range rep.Members {
		for _, c := range m.Corpus.Files {
			n[c.Name] += c.Count
		}
	}
	out := make([]string, 0, len(n))
	for l := range n {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		if n[out[i]] != n[out[j]] {
			return n[out[i]] > n[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}

// Summary is the one line a shared report carries in the issue: version,
// languages, member count and how many client calls linked to no route. It
// holds no names, whatever the report's redaction.
func Summary(rep *Report) string {
	h := rep.Header
	v := h.Version
	if h.Commit != "" && h.Commit != "unknown" && h.Commit != h.Version {
		v += " (" + h.Commit + ")"
	}
	langs := Languages(rep)
	l := "none"
	if len(langs) > 0 {
		l = strings.Join(langs, ", ")
	}
	return fmt.Sprintf("Synapse %s, %s/%s; languages: %s; %d member(s); %d of %d client calls linked to no route",
		v, h.OS, h.Arch, l, h.Members, rep.HTTP.ClientCalls-rep.HTTP.Linked, rep.HTTP.ClientCalls)
}

// IssueURL is the new-issue page for a shared report, with the form, a title
// and the summary filled in. Opening it sends nothing until the user submits
// the form.
func IssueURL(rep *Report) string {
	q := url.Values{}
	q.Set("template", IssueForm)
	q.Set("title", fmt.Sprintf("Coverage report: %s, %d member(s)", rep.Header.Version, rep.Header.Members))
	q.Set("summary", Summary(rep))
	return "https://github.com/" + IssueRepo + "/issues/new?" + q.Encode()
}
