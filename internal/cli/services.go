package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/spf13/cobra"
)

var (
	servicesConsumersOf string
	servicesCallsFrom   string
	servicesDepth       int
	servicesSites       int
	servicesEndpoint    string
)

var queryServicesCmd = &cobra.Command{
	Use:   "services (--consumers-of <member> | --calls-from <member> | --endpoint '<METHOD> <path>')",
	Short: "Which workspace members call a member over HTTP, gRPC or messages, or which it calls",
	Long: `services lists dependencies between workspace members: client calls
linked to the routes they reach, reads of a member's declared base-URL
variables (synapse.yaml http.base_env), and messages sent to handlers in
another member (MediatR Send/Publish and event-bus events, C#).

--consumers-of lists the members that call one member; --depth 2 also lists
members that reach it through those callers. --calls-from lists the members a
member calls. --endpoint 'GET /api/orders/{id}' lists the code that serves
one endpoint and the call sites linked to it, in every member, plus the code
in other members that calls it through a client method in the endpoint's own
member ("via ItemsClient.List [client_method]"); a path without
a method matches every method, and routes in test or mock code are listed as
mocks, not providers. Call sites whose path matches but that are linked to no
route (no provider indexed, only a mock serves it, or ambiguous) are listed
as unlinked callers. --consumers-of and --calls-from leave out calls within
one member and say how many HTTP ones there are. client_type_sites=N counts
files that use the member's client types, where the route is not known. --sites prints up to that many call
sites per member.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if workspacePath == "" {
			return fmt.Errorf("query services needs --workspace")
		}
		set := 0
		for _, f := range []string{servicesConsumersOf, servicesCallsFrom, servicesEndpoint} {
			if f != "" {
				set++
			}
		}
		if set != 1 {
			return fmt.Errorf("pass exactly one of --consumers-of, --calls-from or --endpoint")
		}
		opened, err := openWorkspaceStore(workspacePath, dataDir, "")
		if err != nil {
			return err
		}
		defer opened.Closer.Close()
		if servicesEndpoint != "" {
			res, err := rank.EndpointServices(opened.Store, servicesEndpoint)
			if err != nil {
				return err
			}
			if queryJSON {
				return writeJSON(cmd, res)
			}
			writeEndpoint(cmd.OutOrStdout(), res, servicesSites)
			return nil
		}
		var res rank.ServiceResult
		if servicesConsumersOf != "" {
			member, err := opened.Workspace.Lookup(servicesConsumersOf)
			if err != nil {
				return err
			}
			res, err = rank.ServiceConsumers(opened.Store, member.Name, servicesDepth)
			if err != nil {
				return err
			}
		} else {
			member, err := opened.Workspace.Lookup(servicesCallsFrom)
			if err != nil {
				return err
			}
			res, err = rank.ServiceCalls(opened.Store, member.Name)
			if err != nil {
				return err
			}
		}
		if queryJSON {
			return writeJSON(cmd, res)
		}
		out := cmd.OutOrStdout()
		verb := "called by"
		if res.Direction == "calls" {
			verb = "calls"
		}
		fmt.Fprintf(out, "%s %s %d member(s)\n", res.Member, verb, len(res.Services))
		for _, l := range res.Services {
			writeServiceLink(out, res.Member, l, servicesSites)
		}
		writeServiceNotes(out, res)
		return nil
	},
}

// writeServiceNotes prints what a member summary leaves out, so it is not
// read as the whole answer: calls within the member, and calls that only a
// mock serves.
func writeServiceNotes(out io.Writer, res rank.ServiceResult) {
	if res.SameMember > 0 {
		fmt.Fprintf(out, "plus %d same-member call(s), not listed (query services --endpoint lists them)\n", res.SameMember)
	}
	if res.MockOnly > 0 {
		fmt.Fprintf(out, "%d unlinked call(s) match only a mock route\n", res.MockOnly)
	}
}

// writeServiceLink prints one linked member and its call sites. A site's
// caller path drops its member prefix when the section is that member, and the
// target drops its member name when the header or the section already names it.
func writeServiceLink(out io.Writer, member string, l rank.ServiceLink, sites int) {
	var parts []string
	clientSites := 0
	for _, s := range l.Sites {
		if s.Client != "" {
			clientSites++
		}
	}
	// A member linked only by messages or by files that use a client type
	// does not print calls=0: it reads as "does not call".
	if l.Calls > 0 || l.Messages == 0 && clientSites == 0 {
		parts = append(parts, fmt.Sprintf("calls=%d", l.Calls))
	}
	if l.Messages > 0 {
		parts = append(parts, fmt.Sprintf("messages=%d", l.Messages))
		parts = append(parts, "events="+strings.Join(l.Events, ","))
	}
	if len(l.EnvReads) > 0 {
		parts = append(parts, "env="+strings.Join(l.EnvReads, ","))
	}
	if len(l.Clients) > 0 {
		parts = append(parts, fmt.Sprintf("client_type_sites=%d", clientSites), "clients="+strings.Join(l.Clients, ","))
	}
	if l.Via != "" {
		parts = append(parts, "via="+l.Via)
	}
	// When every route site in the section is declared in one file, that file
	// goes on the section line once instead of after every site.
	sharedFile := sharedRouteFile(l.Sites, sites)
	if sharedFile != "" {
		parts = append(parts, "routes in "+sharedFile)
	}
	// Depth 1 is the default and the common case; only deeper links say so.
	if l.Depth > 1 {
		parts = append([]string{fmt.Sprintf("depth=%d", l.Depth)}, parts...)
	}
	fmt.Fprintf(out, "  %s %s\n", l.Repo, strings.Join(parts, " "))
	for i, s := range l.Sites {
		if sites == 0 {
			break
		}
		if i == sites {
			fmt.Fprintf(out, "    +%d more\n", len(l.Sites)-sites)
			break
		}
		target := ""
		if s.Target != member && s.Target != l.Repo {
			target = s.Target + " "
		}
		if s.Handler != "" {
			target += fmt.Sprintf("%s (%s)", s.Handler, s.HandlerFile)
			if s.Event != "" {
				target += " event " + s.Event
			}
		} else if s.Route != "" && (sharedFile != "" || s.RouteFile == "") {
			target += s.Route
		} else if s.Route != "" {
			target += fmt.Sprintf("%s (%s)", s.Route, s.RouteFile)
		} else if s.Env != "" {
			target += "via " + s.Env
		} else if s.Client != "" {
			target += "via " + s.Client
		}
		target = strings.TrimSpace(target)
		if target == "" {
			target = s.Target // no route or env to show: keep the member name
		}
		where := s.Path
		if s.Repo != l.Repo && s.Repo != member {
			where = s.Repo + ":" + s.Path
		}
		if s.Line > 0 {
			where += fmt.Sprintf(":%d", s.Line)
		}
		fmt.Fprintf(out, "    %s %s -> %s [%s]\n", where, s.Symbol, target, s.Match)
	}
}

// sharedRouteFile is the one file that declares the routes of every printed
// route site, when there are at least two such sites; otherwise "".
func sharedRouteFile(sites []rank.ServiceSite, limit int) string {
	file, n := "", 0
	for i, s := range sites {
		if i == limit {
			break
		}
		if s.Route == "" {
			continue
		}
		if s.RouteFile == "" || (file != "" && s.RouteFile != file) {
			return ""
		}
		file = s.RouteFile
		n++
	}
	if n < 2 {
		return ""
	}
	return file
}

// writeEndpoint prints who serves an endpoint and who calls it. Call sites
// are always printed (up to sites, default 10): they are the answer.
func writeEndpoint(out io.Writer, res rank.EndpointResult, sites int) {
	if sites <= 0 {
		sites = 10
	}
	fmt.Fprintf(out, "%s: %d provider route(s), %d mock route(s)\n", res.Endpoint, len(res.Providers), len(res.Mocks))
	for _, r := range res.Providers {
		writeEndpointRoute(out, r, sites)
	}
	writeOtherMethods(out, res.OtherMethods)
	if len(res.Mocks) > 0 {
		fmt.Fprintln(out, "mocks (test or mock code, not providers):")
		for _, r := range res.Mocks {
			where := r.Path
			if r.Line > 0 {
				where = fmt.Sprintf("%s:%d", r.Path, r.Line)
			}
			fmt.Fprintf(out, "  %s %s (%s)\n", r.Repo, r.Route, where)
		}
	}
	if len(res.Unlinked) > 0 {
		fmt.Fprintf(out, "unlinked callers (path matches, linked to no route): %d site(s)\n", len(res.Unlinked))
		for i, s := range res.Unlinked {
			if i == sites {
				fmt.Fprintf(out, "  +%d more\n", len(res.Unlinked)-sites)
				break
			}
			sw := fmt.Sprintf("%s:%s", s.Repo, s.Path)
			if s.Line > 0 {
				sw += fmt.Sprintf(":%d", s.Line)
			}
			fmt.Fprintf(out, "  %s %s\n", sw, s.Symbol)
		}
	}
}

// writeOtherMethods says which routes exist at the path under another method,
// so 0 providers is not read as "nothing serves this path".
func writeOtherMethods(out io.Writer, others []rank.OtherMethodRoute) {
	if len(others) == 0 {
		return
	}
	noun := "routes"
	if len(others) == 1 {
		noun = "route"
	}
	fmt.Fprintf(out, "%d %s at this path with another method:\n", len(others), noun)
	for _, o := range others {
		where := o.Path
		if o.Line > 0 {
			where = fmt.Sprintf("%s:%d", o.Path, o.Line)
		}
		fmt.Fprintf(out, "  %s %s (%s)\n", o.Repo, o.Route, where)
	}
}

func writeEndpointRoute(out io.Writer, r rank.EndpointRoute, sites int) {
	where := r.Path
	if r.Line > 0 {
		where = fmt.Sprintf("%s:%d", r.Path, r.Line)
	}
	fmt.Fprintf(out, "  %s %s (%s)\n", r.Repo, r.Route, where)
	for _, h := range r.Handlers {
		hw := h.Path
		if h.Line > 0 {
			hw = fmt.Sprintf("%s:%d", h.Path, h.Line)
		}
		fmt.Fprintf(out, "    handled by %s (%s)\n", h.Symbol, hw)
	}
	if len(r.Handlers) == 0 {
		fmt.Fprintln(out, "    handler: not linked (inline or unresolved)")
	}
	calls := 0
	for _, l := range r.Consumers {
		calls += len(l.Sites)
	}
	fmt.Fprintf(out, "    called from %d site(s) in %d member(s)\n", calls, len(r.Consumers))
	for _, l := range r.Consumers {
		for i, s := range l.Sites {
			if i == sites {
				fmt.Fprintf(out, "      +%d more in %s\n", len(l.Sites)-sites, l.Repo)
				break
			}
			sw := fmt.Sprintf("%s:%s", s.Repo, s.Path)
			if s.Line > 0 {
				sw += fmt.Sprintf(":%d", s.Line)
			}
			via := ""
			if s.Via != "" {
				via = " via " + s.Via
			}
			fmt.Fprintf(out, "      %s %s%s [%s]\n", sw, s.Symbol, via, s.Match)
		}
	}
}

func init() {
	queryServicesCmd.Flags().StringVar(&servicesConsumersOf, "consumers-of", "", "Member whose callers to list")
	queryServicesCmd.Flags().StringVar(&servicesCallsFrom, "calls-from", "", "Member whose calls to list")
	queryServicesCmd.Flags().IntVar(&servicesDepth, "depth", 1, "With --consumers-of, follow callers of callers")
	queryServicesCmd.Flags().StringVar(&servicesEndpoint, "endpoint", "", "Endpoint whose providers and callers to list: 'METHOD /path', '/path' or a URL")
	queryServicesCmd.Flags().IntVar(&servicesSites, "sites", 0, "Call sites to print per member")
	queryServicesCmd.Flags().BoolVar(&queryJSON, "json", false, "Emit JSON")
	queryCmd.AddCommand(queryServicesCmd)
}
