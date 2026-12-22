package feedback

import (
	"fmt"
	"io"
	"strings"

	"github.com/keelwright-hq/synapse/internal/parse"
)

// reasonText explains each unlinked-call reason in one line.
var reasonText = map[string]string{
	"no_route":           "no route in the indexed set serves the path (a service outside the set, or routes Synapse does not extract)",
	"dynamic_path":       "too few specific literal segments to pick a target (two by suffix; an absolute URL with one needs a member serving that exact path)",
	"tie_members":        "two or more other members serve the path",
	"tie_routes":         "one member serves the path with routes that tie",
	"own_member":         "only the caller's own member serves the path, and the call is in test code, is made by that route's own handler, ties between routes, or has one specific literal",
	"own_and_other":      "the caller's own member and another member both serve the path",
	"same_origin_suffix": "root-relative call; its own member serves a longer path that ends with it (same-origin needs the exact path)",
	"mock_only":          "only a route in test or mock code serves the path",
	"base_prefix":        "a route ends with the path, but the part before it is not a prefix the member's routes share",
	"same_origin_tie":    "root-relative call that its own member serves with routes that tie",
	"declared_no_route":  "the base URL reads a member's base_env, but no route of that member matches",
	"host_no_route":      "the base URL's host names a member, but no route of that member matches",
	"several_envs":       "the base URL reads the base_env of more than one member",
	"any_method_param":   "the call's HTTP method is unknown, and the route found takes a parameter where the call has a literal, so it may be another method's route",
	reasonUnknown:        "no reason recorded: the graph was built by an older Synapse; index again",
}

// wrapperText explains each reason a wrapper call became no client call.
var wrapperText = map[string]string{
	parse.WrapperNotDeclared:    "no function in this member has the called name: a library, or another member",
	parse.WrapperCallUnresolved: "a function of that name exists in this member, but the call did not link to it",
	parse.WrapperNoRequest:      "the called function was found, but no HTTP request in it; it may send none",
	parse.WrapperOtherArgument:  "the called function sends a request, but takes its path from another parameter",
	parse.WrapperURLUnresolved:  "the URL is built from a constant or helper method that could not be read",
	reasonUnknown:               reasonText[reasonUnknown],
}

// WriteMarkdown renders the report as synapse-feedback.md.
func WriteMarkdown(w io.Writer, rep *Report) error {
	p := &mdWriter{w: w}
	h := rep.Header
	p.f("# Synapse coverage report\n\n")
	p.f("Synapse %s (commit %s), %s/%s, %s. Mode: %s, %d member(s).\n\n", h.Version, h.Commit, h.OS, h.Arch, h.Date, h.Mode, h.Members)
	switch {
	case h.Names && h.Snippets:
		p.f("**Names and code snippets are included** (`--names --snippets`). Read the file before you share it.\n\n")
	case h.Names:
		p.f("**Names are included** (`--names`). Read the file before you share it.\n\n")
	case h.Snippets:
		p.f("Names are replaced with placeholders, but **code snippets are included** (`--snippets`). Read the file before you share it.\n\n")
	default:
		p.f("Names are replaced with placeholders (`member#2/…/File#41.cs`, `Type#3.Method#7`, `ENV#4`). Routes keep only their shape (`/api/{seg}/{param}`). Language and library names are kept. Read the file before you share it.\n\n")
	}
	p.f("This report lists what Synapse could not link and why. It does not find links that Synapse made wrongly; the precision hints at the end flag a few likely ones.\n\n")

	for _, m := range rep.Members {
		p.f("## Member %s\n\n", m.Name)
		p.f("**Files by language:** %s\n\n", counts(m.Corpus.Files))
		if !m.Corpus.StatsSaved {
			p.f("Files with no parser and files that failed to parse are unknown: the last index run did not save its stats. Index again with this version.\n\n")
		} else {
			if len(m.Corpus.NoParser) > 0 {
				p.f("**Not indexed (no parser):** %s\n\n", counts(m.Corpus.NoParser))
			}
			if len(m.Corpus.NotCode) > 0 {
				p.f("**Not read (not source code):** %s\n\n", counts(m.Corpus.NotCode))
			}
			if len(m.Corpus.ParseErrors) > 0 {
				p.f("**Files that failed (%d):**\n\n", len(m.Corpus.ParseErrors))
				p.cards(m.Corpus.ParseErrors)
			}
		}
		p.f("**Routes by language:** %s. Routes in test or mock code: %d.\n\n", counts(m.Routes), m.MockRoutes)
		p.f("**Client call sites:** %s. (Library and framework names are not recorded yet.)\n\n", counts(m.ClientCalls))
		p.wrapperCalls(m.WrapperCalls)
		p.f("**Edges by kind:** %s\n\n", counts(m.Edges))
		a := m.Abstract
		p.f("**Interface and abstract methods** (checked in %s): %d, of which %d have no callers and %d also sit on a type nothing implements.\n\n",
			strings.Join(a.Checked, ", "), a.Total, a.NoCallers, a.NoCallersNoImpl)
		p.cards(a.Cards)
	}

	if len(rep.ServiceMap) > 0 {
		p.f("## Service map\n\n| From | To | Call sites | How they matched | Message sites |\n|---|---|---|---|---|\n")
		for _, l := range rep.ServiceMap {
			p.f("| %s | %s | %d | %s | %d |\n", l.From, l.To, l.Sites, counts(l.Match), l.Messages)
		}
		p.f("\nCall sites are HTTP and gRPC calls, base-URL env reads and client types. Message sites send a MediatR or event-bus message that the other member handles.\n\n")
	}

	hr := rep.HTTP
	p.f("## HTTP client calls\n\n")
	p.f("%d client call(s), %d linked to a route.\n\n", hr.ClientCalls, hr.Linked)
	if hr.WrapperUnresolved > 0 {
		p.f("Not counted here: %d call(s) that read like a request through a wrapper and became no client call (`wrapper_unresolved`, listed per member above).\n\n", hr.WrapperUnresolved)
	}
	p.f("### Calls that linked to no route\n\n")
	if len(hr.Unlinked) == 0 {
		p.f("None.\n\n")
	} else {
		p.f("| Reason | Calls | Meaning |\n|---|---|---|\n")
		for _, c := range hr.Unlinked {
			p.f("| `%s` | %d | %s |\n", c.Name, c.Count, reasonText[c.Name])
		}
		p.f("\n")
		if rep.Header.Mode == "repo" {
			p.f("With one repo, calls to services outside it show as `no_route`. That is expected.\n\n")
		}
		p.cards(hr.UnlinkedCards)
	}
	p.f("### Routes no call in the set links to\n\nMany are called from outside the set (a browser, a mobile app, another team). These are \"could not link\", not bugs.\n\n")
	for _, u := range hr.Uncalled {
		p.f("- %s: %d of %d route(s)\n", u.Member, u.Uncalled, u.Routes)
	}
	p.f("\n")
	for _, u := range hr.Uncalled {
		p.cards(u.Cards)
	}
	p.f("### Env vars and hosts\n\n")
	if len(hr.Envs) == 0 {
		p.f("No client call reads an env var that no member declares.\n\n")
	} else {
		p.f("Env vars that client calls read for their base URL and no member declares in `http.base_env`:\n\n| Env var | Calls | Read by |\n|---|---|---|\n")
		for _, e := range hr.Envs {
			p.f("| %s | %d | %s |\n", e.Env, e.Calls, strings.Join(e.Members, ", "))
		}
		p.f("\n")
	}
	p.f("Calls with an absolute URL literal: %d.", hr.AbsoluteCalls)
	if len(hr.UnknownHosts) > 0 {
		p.f(" Base hosts that name no member: %s.", counts(hr.UnknownHosts))
	}
	p.f("\n\n")

	c := rep.Contracts
	p.f("## Contracts and shared types\n\n")
	if len(c.Specs) == 0 {
		p.f("No OpenAPI, Protobuf or GraphQL spec indexed.\n\n")
	} else {
		p.f("| Member | Kind | Files | Operations | Bound | Bound from another member |\n|---|---|---|---|---|---|\n")
		for _, s := range c.Specs {
			p.f("| %s | %s | %d | %d | %d | %d |\n", s.Member, s.Kind, s.Files, s.Operations, s.Bound, s.CrossBound)
		}
		p.f("\n")
	}
	p.f("Type references and inherits between members: %d.", c.CrossTypeEdges)
	if len(c.ExternalTypes) > 0 {
		p.f(" Type stubs for types no indexed file declares: %s.", counts(c.ExternalTypes))
	}
	p.f("\n\n")

	p.f("## Precision hints\n\nLinks that are probably wrong. They are for triage, not verdicts.\n\n")
	if len(rep.Hints) == 0 {
		p.f("None.\n\n")
	} else {
		p.f("Count by kind: %s. Each kind lists at most `--max-items`.\n\n", counts(rep.HintCounts))
		p.cards(rep.Hints)
	}

	if rep.UsageOmitted {
		p.f("## Agent tool calls (local counters)\n\nLeft out of this report (`--no-usage`). This says nothing about whether an agent called Synapse.\n\n")
	} else {
		p.usage(rep.Usage)
	}

	if s := rep.Suggested; s != nil {
		p.f("## Suggested synapse.yaml\n\n")
		for _, g := range s.Guesses {
			p.f("- %s `%s: %s`: %s\n", g.Member, g.Key, g.Value, g.Evidence)
		}
		for _, n := range s.Notes {
			p.f("- %s\n", n)
		}
		p.f("\n```yaml\n%s```\n", s.YAML)
	}
	return p.err
}

type mdWriter struct {
	w   io.Writer
	err error
}

func (p *mdWriter) f(format string, args ...any) {
	if p.err != nil {
		return
	}
	_, p.err = fmt.Fprintf(p.w, format, args...)
}

func (p *mdWriter) wrapperCalls(w WrapperReport) {
	if w.Sites == 0 {
		return
	}
	p.f("**Wrapper call sites:** %d, of which %d became a client call, %d pass on the caller's own path parameter, %d declare a route, %d call a name that does not read like a request (any call given a path-like string is recorded) and %d are `wrapper_unresolved`.\n\n",
		w.Sites, w.Resolved, w.PassedOn, w.Routes, w.OtherNames, w.Unresolved)
	if w.Unresolved == 0 {
		return
	}
	p.f("`wrapper_unresolved`: the called name reads like a request (get, post, send, fetch), but the call became no client call. Some may still send none.\n\n")
	p.f("| Reason | Calls | Meaning |\n|---|---|---|\n")
	for _, c := range w.Reasons {
		p.f("| `%s` | %d | %s |\n", c.Name, c.Count, wrapperText[c.Name])
	}
	p.f("\n")
	p.cards(w.Cards)
}

func (p *mdWriter) cards(cs []Card) {
	if len(cs) == 0 {
		return
	}
	for _, c := range cs {
		line := "- `" + c.Shape + "`"
		if c.Where != "" {
			line += " at " + c.Where
		}
		if c.Reason != "" {
			line += ". Reason: " + c.Reason
		}
		p.f("%s\n", line)
		if len(c.Snippet) > 0 {
			p.f("  ```\n")
			for _, l := range c.Snippet {
				p.f("  %s\n", l)
			}
			p.f("  ```\n")
		}
	}
	p.f("\n")
}

func counts(cs []Count) string {
	if len(cs) == 0 {
		return "none"
	}
	return joinCounts(cs)
}
