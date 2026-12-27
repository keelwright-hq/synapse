package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"

	synapsegit "github.com/keelwright-hq/synapse/internal/git"
	"github.com/keelwright-hq/synapse/internal/graph"
	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/keelwright-hq/synapse/internal/store/badger"
	"github.com/keelwright-hq/synapse/internal/uri"
	"github.com/spf13/cobra"
)

var (
	queryDepth    int
	queryMaxNodes int
	queryBudget   int
	queryRoot     string
	queryJSON     bool
	queryExplain  bool
	queryExternal bool
	querySnippets bool
	queryLimit    int

	queryImpactDepth int
	queryEntryPoints bool
	queryImpactLimit int
	queryPathHops    int

	queryPick int
)

// resolveQuerySeed resolves symbol, or, when it is ambiguous and --pick N is
// set, the Nth candidate of the list the query would print.
func resolveQuerySeed(store graph.Store, repo, symbol string) (graph.NodeID, error) {
	if queryPick < 0 {
		return "", fmt.Errorf("--pick must be 1 or more")
	}
	seed, err := rank.ResolveSeedInRepo(store, repo, symbol)
	var amb *rank.AmbiguousError
	if !errors.As(err, &amb) {
		if err == nil && queryPick > 1 {
			return "", fmt.Errorf("--pick %d: %q matches one symbol, %s; drop --pick", queryPick, symbol, seed)
		}
		return seed, err
	}
	if queryPick == 0 {
		return "", fmt.Errorf("%w\nor add --pick N to use candidate N", err)
	}
	if queryPick > len(amb.Candidates) {
		return "", fmt.Errorf("--pick %d: %q lists %d candidates; run without --pick to see them", queryPick, symbol, len(amb.Candidates))
	}
	return rank.ResolveSeedInRepo(store, repo, amb.Candidates[queryPick-1].Ref())
}

var queryCmd = &cobra.Command{
	Use:   "query",
	Short: "Query the local code graph",
	Long:  `query inspects the local code graph (neighborhood lookups, semantic Phase 3 queries, etc.).`,
}

var queryNeighborhoodCmd = &cobra.Command{
	Use:   "neighborhood <symbol>",
	Short: "Ranked neighborhood around a symbol id or name",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if workspacePath != "" {
			return runWorkspaceNeighborhood(cmd, args[0])
		}

		repo, err := resolveRepoName(queryRoot)
		if err != nil {
			return err
		}
		resolvedDataDir, err := resolveSingleRepoDataDir(cmd, queryRoot)
		if err != nil {
			return err
		}
		store, err := badger.OpenSingleOrRepo(resolvedDataDir, repo)
		if err != nil {
			return err
		}
		defer store.Close()

		seed, err := resolveQuerySeed(store, "", args[0])
		if err != nil {
			return err
		}
		res, err := rank.Neighborhood(store, seed, rank.Options{
			Depth:    queryDepth,
			MaxNodes: queryMaxNodes,
			Budget:   queryBudget,
			RootDir:  queryRoot,
			Explain:  queryExplain,

			IncludeExternal: queryExternal,
		})
		if err != nil {
			return err
		}
		return writeNeighborhood(cmd, res)
	},
}

var queryCoChangesCmd = &cobra.Command{
	Use:   "co-changes <path>",
	Short: "Top git co-change neighbors for a file path",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, cleanup, err := openMemberQueryStore(cmd)
		if err != nil {
			return err
		}
		defer cleanup()
		hits, err := rank.CoChanges(store, args[0], queryLimit)
		if err != nil {
			return err
		}
		var explain *synapsegit.Explanation
		if queryJSON || queryCoChangeExplain || len(hits) == 0 {
			if fileNode, err := rank.CoChangeFileNode(store, args[0]); err == nil {
				e := synapsegit.Explain(fileNode, len(hits))
				explain = &e
			}
		}
		if queryJSON {
			// Always the object form, so scripts see why results are missing
			// (window, support, single-file commits) without --explain.
			if hits == nil {
				hits = []rank.CoChangeHit{}
			}
			return writeJSON(cmd, map[string]any{"co_changes": hits, "explain": explain})
		}
		w := cmd.OutOrStdout()
		for _, h := range hits {
			fmt.Fprintf(w, "  [%.3f support=%d] %s %s\n", h.Weight, h.Support, h.ID, h.Path)
		}
		writeCoChangeExplain(w, len(hits), explain, queryCoChangeExplain)
		return nil
	},
}

var queryHotPathsCmd = &cobra.Command{
	Use:   "hot-paths <symbol>",
	Short: "Runtime observed_calls hot paths for a symbol",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, cleanup, err := openMemberQueryStore(cmd)
		if err != nil {
			return err
		}
		defer cleanup()
		hits, err := rank.HotPaths(store, args[0], queryLimit)
		if err != nil {
			return err
		}
		if queryJSON {
			return writeJSON(cmd, hits)
		}
		for _, h := range hits {
			fmt.Fprintf(cmd.OutOrStdout(), "  [count=%d %s] %s %s\n", h.Count, h.Dir, h.ID, h.Name)
		}
		return nil
	},
}

var queryDocsCmd = &cobra.Command{
	Use:   "docs <symbol|path|value>",
	Short: "Documentation tied to a symbol, a route path, or a constant's string value",
	Long: `Documentation tied to a symbol, a route path, or a constant's string value.

The argument may be a symbol name, node id or repo:// URI; a route path
("/api/v1/orders/{id}", "GET /api/v1/orders", or a full URL); or a string
value such as "orders.created". For a constant, Markdown that quotes its
value counts as well as Markdown that names it. Sources: prop (doc comment),
edge (linked at index time), text (Markdown that contains the value).`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, repoRoots, cleanup, err := openMemberQueryStoreWithRoots(cmd)
		if err != nil {
			return err
		}
		defer cleanup()
		hits, err := rank.DocsForSymbolWithRoots(store, args[0], queryRoot, repoRoots, queryLimit)
		if err != nil {
			return err
		}
		if queryJSON {
			return writeJSON(cmd, hits)
		}
		for _, h := range hits {
			where := string(h.ID)
			if h.Line > 0 && h.Path != "" {
				where = fmt.Sprintf("%s:%d", h.Path, h.Line)
				if workspacePath != "" && h.RepoURI != "" {
					if u, err := uri.Parse(h.RepoURI); err == nil && u.Repo != "" {
						where = u.Repo + "/" + where
					}
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "  [%s] %s %s\n", h.Source, where, truncateOneLine(h.Snippet, 100))
		}
		return nil
	},
}

func openMemberQueryStore(cmd *cobra.Command) (graph.Store, func(), error) {
	store, _, cleanup, err := openMemberQueryStoreWithRoots(cmd)
	return store, cleanup, err
}

func openMemberQueryStoreWithRoots(cmd *cobra.Command) (graph.Store, map[string]string, func(), error) {
	if workspacePath != "" {
		opened, err := openWorkspaceStore(workspacePath, dataDir, repoName)
		if err != nil {
			return nil, nil, nil, err
		}
		return opened.Store, opened.Workspace.RepoRoots(), func() { _ = opened.Closer.Close() }, nil
	}
	repo, err := resolveRepoName(queryRoot)
	if err != nil {
		return nil, nil, nil, err
	}
	if repoName != "" {
		repo = repoName
	}
	resolvedDataDir, err := resolveSingleRepoDataDir(cmd, queryRoot)
	if err != nil {
		return nil, nil, nil, err
	}
	store, err := badger.OpenSingleOrRepo(resolvedDataDir, repo)
	if err != nil {
		return nil, nil, nil, err
	}
	return store, nil, func() { _ = store.Close() }, nil
}

var queryCoChangeExplain bool

// writeCoChangeExplain prints why a co-change result is empty (always) or the
// counts behind it (with --explain).
func writeCoChangeExplain(w io.Writer, found int, e *synapsegit.Explanation, verbose bool) {
	if e == nil {
		if found == 0 {
			fmt.Fprintln(w, "no co-change neighbors")
		}
		return
	}
	if found == 0 {
		fmt.Fprintln(w, "no co-change neighbors:")
	} else if verbose && len(e.Reasons) > 0 {
		fmt.Fprintln(w, "left out:")
	} else if !verbose {
		return
	}
	for _, r := range e.Reasons {
		fmt.Fprintf(w, "  - %s\n", r)
	}
	if verbose && e.Recorded {
		fmt.Fprintf(w, "history=%s window=%s scanned=%d touching=%d single_file=%d bulk=%d below_support=%d not_indexed=%d min_support=%d max_files=%d\n",
			e.History, e.Window, e.Scanned, e.Commits, e.Solo, e.Bulk, e.LowSupport, e.Unindexed, e.MinSupport, e.MaxFiles)
	}
}

func writeJSON(cmd *cobra.Command, v any) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func runWorkspaceNeighborhood(cmd *cobra.Command, symbol string) error {
	opened, err := openWorkspaceStore(workspacePath, dataDir, repoName)
	if err != nil {
		return err
	}
	defer opened.Closer.Close()

	logger := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{
		Level: slog.LevelWarn,
	}))

	seed, err := resolveQuerySeed(opened.Store, "", symbol)
	if err != nil {
		return err
	}
	opts := rank.Options{
		Depth:     queryDepth,
		MaxNodes:  queryMaxNodes,
		Budget:    queryBudget,
		RepoRoots: opened.Workspace.RepoRoots(),
		Explain:   queryExplain,

		IncludeExternal: queryExternal,
	}
	if repoName != "" {
		member, err := opened.Workspace.Lookup(repoName)
		if err != nil {
			return err
		}
		opts.RootDir = member.Path
	}
	res, err := rank.Neighborhood(opened.Store, seed, opts)
	if err != nil {
		return err
	}
	res.Warnings = append(res.Warnings, opened.Warnings...)
	if opened.Fed != nil {
		res.Warnings = append(res.Warnings, opened.Fed.TakeWarnings()...)
	}
	logWarnings(logger, res.Warnings)
	return writeNeighborhood(cmd, res)
}

var queryAffectedCmd = &cobra.Command{
	Use:   "affected <symbol>",
	Short: "Code that calls, references or inherits from a symbol, grouped by file",
	Long: `affected walks calls, triggers, references, inherits and implements edges
backwards from a symbol. Every type on the walk includes its members, also those declared
in Swift extensions in other files, so callers of its methods count. A file:
seed covers everything the file declares. A use inside a nested function also
counts as a use by the function that defines it.

Every symbol is listed, one line per file, as "Name L10 at L14": declared on
line 10, and the first line that names the seed (or the symbol it was reached
through) is 14. See docs/impact-queries.md.

--depth follows dependents of dependents. A file reached through an import at
depth 2 or more counts only its imports and top-level code, not everything it
declares, so deep queries on import-heavy code stay bounded.

--entry-points lists only where the chains start: the handlers of routes and
other API operations, and the functions nothing in the index calls (jobs,
commands, handlers a framework runs, unused code). It follows every chain to
its end unless --depth is given, and leaves test files out.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if queryEntryPoints {
			return runImpactQuery(cmd, args[0], func(store graph.Store, seed graph.NodeID, depth, limit int) (rank.ImpactResult, error) {
				if !cmd.Flags().Changed("depth") {
					depth = 0
				}
				return rank.EntryPoints(store, seed, depth, limit)
			}, true)
		}
		return runImpactQuery(cmd, args[0], rank.Affected, false)
	},
}

var queryDependenciesCmd = &cobra.Command{
	Use:   "dependencies <symbol>",
	Short: "Code a symbol calls, references or inherits from, grouped by file",
	Long: `dependencies walks calls, triggers, references, inherits and implements edges
forwards from a symbol (and a type's members). A function includes the functions and
closures defined inside it, so what they call is listed too.

Swift calls through a value with a declared type (a parameter, local or stored
property) resolve to that type's method; a protocol type gives the protocol's
requirement. Every symbol is listed, one line per file. See
docs/impact-queries.md.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return runImpactQuery(cmd, args[0], rank.Dependencies, false)
	},
}

var queryPathCmd = &cobra.Command{
	Use:   "path <from> <to>",
	Short: "Shortest call/reference path between two symbols",
	Long: `path finds the fewest-hop chain from one symbol to another along calls,
triggers, references, inherits and implements edges in their own direction. A type target
is reached when the chain reaches any of its members.

Hops count every edge on the chain, including a "contains" step from a type
into one of its methods or from a function into a function nested in it, so
"3 hops" is not always three calls; the edge type of each step is printed.`,
	Args: cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		store, cleanup, err := openMemberQueryStore(cmd)
		if err != nil {
			return err
		}
		defer cleanup()
		from, err := rank.ResolveSeed(store, args[0])
		if err != nil {
			return fmt.Errorf("<from>: %w", err)
		}
		to, err := rank.ResolveSeed(store, args[1])
		if err != nil {
			return fmt.Errorf("<to>: %w", err)
		}
		res, err := rank.ShortestPath(store, from, to, queryPathHops)
		if errors.Is(err, graph.ErrNotFound) {
			return fmt.Errorf("%w%s", err, noPathHint(store, from, to, args))
		}
		if err != nil {
			return err
		}
		if queryJSON {
			return writeJSON(cmd, res)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "path %s -> %s (%d hops, edge type per step)\n", from, to, len(res.Steps)-1)
		for _, st := range res.Steps {
			edge := "start"
			if st.Edge != "" {
				edge = st.Edge
			}
			fmt.Fprintf(cmd.OutOrStdout(), "  %-10s %s %s:%d\n", edge, st.Name, st.Path, st.Line)
		}
		return nil
	},
}

// noPathHint says what to try after path found nothing: the arguments the
// other way round when that has a path, else the callers of the target.
func noPathHint(store graph.Store, from, to graph.NodeID, args []string) string {
	if back, err := rank.ShortestPath(store, to, from, queryPathHops); err == nil {
		return fmt.Sprintf("\nthe other direction has a path (%d hops): synapse query path '%s' '%s'", len(back.Steps)-1, args[1], args[0])
	}
	return fmt.Sprintf("\nno path in the other direction either; synapse query affected '%s' lists what uses it", args[1])
}

func runImpactQuery(cmd *cobra.Command, symbol string, query func(graph.Store, graph.NodeID, int, int) (rank.ImpactResult, error), entries bool) error {
	var (
		store   graph.Store
		cleanup func()
		err     error
		paths   rank.PathMapper
		roots   map[string]string
	)
	if workspacePath != "" {
		// The whole workspace, so the walk can cross API contracts into other
		// members; --repo only says which member the seed is in.
		opened, oerr := openWorkspaceStore(workspacePath, dataDir, "")
		if oerr != nil {
			return oerr
		}
		store, cleanup = opened.Store, func() { _ = opened.Closer.Close() }
		if opened.Workspace != nil {
			// Text output prints paths from the current directory, which an
			// agent can open; --json keeps member-relative paths with repo.
			roots = opened.Workspace.RepoRoots()
			paths = rank.WorkspacePaths(".", roots)
		}
	} else if store, cleanup, err = openMemberQueryStore(cmd); err != nil {
		return err
	}
	defer cleanup()
	seed, err := resolveQuerySeed(store, repoName, symbol)
	if err != nil {
		return err
	}
	res, err := query(store, seed, queryImpactDepth, queryImpactLimit)
	if err != nil {
		return err
	}
	if note := rank.SeedNote(store, symbol, res); note != "" {
		res.Note = note
	}
	if entries {
		return writeEntryPoints(cmd, res.Entries(), paths)
	}
	res.AddSites(rank.AbsolutePaths(queryRoot, roots))
	if queryJSON {
		return writeJSON(cmd, res)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "seed=%s files=%d symbols=%d%s\n", res.Seed, len(res.Files), res.Symbols, truncatedMark(res.Truncated))
	if res.Note != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "note: %s\n", res.Note)
	}
	// One line per file keeps the answer small. Every symbol is listed: a
	// "+N more" tail would hide part of the answer. Symbols are grouped by
	// edge, in first-seen order, so the edge is written once per group.
	lastRepo := ""
	for _, g := range res.Files {
		var (
			edges  []string
			byEdge = map[string][]string{}
		)
		for _, sym := range g.Symbols {
			if _, ok := byEdge[sym.Edge]; !ok {
				edges = append(edges, sym.Edge)
			}
			name := sym.Name
			if sym.Line > 0 {
				name = fmt.Sprintf("%s L%d", sym.Name, sym.Line)
			} // else module-level code
			// The line of the use, when it is not the declaration's own. For
			// dependencies that line is in the caller, not in this file.
			if res.Direction == "in" && sym.At > 0 && sym.At != sym.Line {
				name += fmt.Sprintf(" at L%d", sym.At)
			}
			if sym.Event != "" {
				name += " (" + sym.Event + ")"
			}
			byEdge[sym.Edge] = append(byEdge[sym.Edge], name)
		}
		groups := make([]string, 0, len(edges))
		for _, e := range edges {
			groups = append(groups, "["+e+"] "+strings.Join(shareOwner(byEdge[e]), ", "))
		}
		// In a workspace, a member line heads its files instead of prefixing
		// every path with the member name.
		if g.Repo != "" && g.Repo != lastRepo {
			fmt.Fprintf(cmd.OutOrStdout(), "%s:\n", g.Repo)
			lastRepo = g.Repo
		}
		fmt.Fprintf(cmd.OutOrStdout(), "  %s: %s\n", paths.Map(g.Repo, g.Path), strings.Join(groups, "; "))
	}
	return nil
}

// writeEntryPoints prints an affected --entry-points answer, one entry per
// line under its file.
func writeEntryPoints(cmd *cobra.Command, res rank.EntryList, paths rank.PathMapper) error {
	if queryJSON {
		return writeJSON(cmd, res)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "seed=%s entry points=%d files=%d%s (walked %d symbols, left out %d in tests)\n", res.Seed, res.Entries, len(res.Files), truncatedMark(res.Truncated), res.Walked, res.Tests)
	if res.Note != "" {
		fmt.Fprintf(out, "note: %s\n", res.Note)
	}
	for _, f := range res.Files {
		fmt.Fprintf(out, "  %s\n", paths.Map(f.Repo, f.Path))
		for _, e := range f.Entries {
			route := e.Route
			if route == "" {
				route = "nothing in the index calls it"
			}
			through := ""
			if e.Through != "" {
				through = ", through " + e.Through
			}
			fmt.Fprintf(out, "    %s L%d: %s (%d hops%s)\n", e.Name, e.Line, route, e.Hops, through)
		}
	}
	return nil
}

// shareOwner shortens a member that follows one of the same owner:
// "Repo.Find L9, Repo.All L10" becomes "Repo.Find L9, .All L10". The first
// name of each owner stays whole, so every entry still reads unambiguously.
func shareOwner(names []string) []string {
	out := make([]string, len(names))
	prev := ""
	for i, n := range names {
		owner := ""
		if j := strings.LastIndexByte(ownerPart(n), '.'); j > 0 {
			owner = n[:j]
		}
		if owner != "" && owner == prev {
			out[i] = n[len(owner):]
		} else {
			out[i] = n
		}
		if owner != "" {
			prev = owner
		} else {
			// A bare type name ("Repo L8") is the owner of the members after it.
			prev = strings.SplitN(n, " ", 2)[0]
		}
	}
	return out
}

// ownerPart is the qualified name before any parameter list or line suffix.
func ownerPart(n string) string {
	if i := strings.IndexAny(n, "( "); i >= 0 {
		return n[:i]
	}
	return n
}

// truncatedMark is " truncated=true" when a cap cut the result, else empty.
func truncatedMark(truncated bool) string {
	if truncated {
		return " truncated=true"
	}
	return ""
}

func writeNeighborhood(cmd *cobra.Command, res rank.Result) error {
	if queryJSON {
		enc := json.NewEncoder(cmd.OutOrStdout())
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}
	w := cmd.OutOrStdout()
	// The seed is the first hit; its line number and snippet go on the header
	// line instead of repeating its id.
	hits := res.Hits
	header := fmt.Sprintf("seed=%s", res.Seed)
	var seedSnip string
	if len(hits) > 0 && hits[0].Depth == 0 && hits[0].ID == res.Seed {
		if hits[0].StartLine > 0 && !isContainerHit(hits[0].Kind) {
			header += fmt.Sprintf(" L%d", hits[0].StartLine)
		}
		if showSnippet(hits[0], querySnippets) {
			seedSnip = snippetHeadline(hits[0])
		}
		hits = hits[1:]
	}
	fmt.Fprintf(w, "%s hits=%d%s\n", header, len(res.Hits), truncatedMark(res.Truncated))
	if seedSnip != "" {
		fmt.Fprintf(w, "    %s\n", truncateOneLine(seedSnip, 120))
	}
	for _, h := range hits {
		// The id already carries the kind (func:, method:, type:, operation:)
		// and, for code in a file, the path; print the path only when it does not.
		// Hits are printed best first, so the score adds nothing to the order;
		// --explain (and --json) show it.
		line := fmt.Sprintf("  d%d %s", h.Depth, h.ID)
		if queryExplain {
			line = fmt.Sprintf("  [%.3f d=%d] %s", h.Score, h.Depth, h.ID)
		}
		if !strings.HasPrefix(string(h.ID), h.Kind) && !strings.HasPrefix(h.Kind, idPrefix(h.ID)) {
			line += " " + h.Kind
		}
		if h.Path != "" && !strings.Contains(string(h.ID), h.Path) {
			line += " " + h.Path
		}
		if h.StartLine > 0 && !isContainerHit(h.Kind) {
			line += fmt.Sprintf(" L%d", h.StartLine)
		}
		fmt.Fprintf(w, "%s (%s)\n", line, h.EdgeReason)
		if queryExplain && len(h.Explain) > 0 {
			for _, p := range h.Explain {
				fmt.Fprintf(w, "      explain %s %s w=%.3f (%s)\n", p.Family, p.Type, p.Weight, p.Dir)
			}
		}
		if !showSnippet(h, querySnippets) {
			continue
		}
		if snip := snippetHeadline(h); snip != "" && !snippetRedundant(snip, h.ID) {
			fmt.Fprintf(w, "    %s\n", truncateOneLine(snip, 120))
		}
	}
	if len(res.External) > 0 {
		fmt.Fprintf(w, "external: %s\n", strings.Join(res.External, ", "))
	}
	return nil
}

// showSnippet reports whether a hit's snippet line is printed. With all set
// (--snippets) every hit shows one. Otherwise only direct neighbors (d<=1)
// do, and not when the id already says what the snippet would: a route
// operation's id is METHOD /path, and a method id with a parameter list
// (C#, Java, Kotlin) already holds the parameter types.
func showSnippet(h rank.Hit, all bool) bool {
	if all {
		return true
	}
	if h.Kind == "operation" || strings.ContainsRune(string(h.ID), '(') {
		return false
	}
	return h.Depth <= 1
}

// declWords are declaration keywords a snippet can hold without adding
// anything the id does not already say.
var declWords = map[string]bool{
	"public": true, "private": true, "protected": true, "internal": true, "static": true,
	"abstract": true, "sealed": true, "partial": true, "readonly": true, "virtual": true,
	"override": true, "export": true, "default": true, "async": true, "function": true,
	"class": true, "interface": true, "record": true, "struct": true, "enum": true,
	"type": true, "def": true, "func": true, "fn": true, "pub": true, "const": true,
	"let": true, "var": true, "final": true, "open": true, "data": true, "object": true,
	"module": true, "namespace": true, "package": true, "trait": true, "impl": true,
}

var wordRE = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// snippetRedundant reports a snippet whose every word is a declaration
// keyword or already in the id ("public class Order…" under type:…#Order).
func snippetRedundant(snip string, id graph.NodeID) bool {
	have := map[string]bool{}
	for _, w := range wordRE.FindAllString(string(id), -1) {
		have[strings.ToLower(w)] = true
	}
	for _, w := range wordRE.FindAllString(snip, -1) {
		lw := strings.ToLower(w)
		if !have[lw] && !declWords[lw] {
			return false
		}
	}
	return true
}

func idPrefix(id graph.NodeID) string {
	s := string(id)
	if i := strings.IndexByte(s, ':'); i > 0 {
		return s[:i]
	}
	return s
}

func isContainerHit(kind string) bool {
	return kind == "file" || kind == "module" || kind == "package"
}

// snippetHeadline is the snippet a text line shows: for a declaration, the
// first line after any C# [Attribute] or @decorator lines, so the signature
// shows instead of [HttpPost]. A route operation keeps its attribute line,
// which is where the route is. Indentation is trimmed.
func snippetHeadline(h rank.Hit) string {
	s := h.Snippet
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	start := 0
	if h.Kind != "operation" {
		for start < len(lines)-1 {
			t := strings.TrimSpace(lines[start])
			if t == "" || strings.HasPrefix(t, "@") || (strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]")) {
				start++
				continue
			}
			break
		}
	}
	head := strings.TrimSpace(lines[start])
	if start < len(lines)-1 {
		head += "…"
	}
	return head
}

func truncateOneLine(s string, n int) string {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			s = s[:i] + "…"
			break
		}
	}
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func init() {
	queryNeighborhoodCmd.Flags().IntVar(&queryDepth, "depth", 2, "Neighborhood depth")
	queryNeighborhoodCmd.Flags().IntVar(&queryMaxNodes, "max-nodes", 32, "Maximum nodes to return")
	queryNeighborhoodCmd.Flags().IntVar(&queryBudget, "budget", 0, "Character budget (0 = unlimited)")
	queryNeighborhoodCmd.Flags().StringVar(&queryRoot, "root", ".", "Repo root for snippet extraction")
	queryNeighborhoodCmd.Flags().BoolVar(&queryJSON, "json", false, "Emit JSON")
	queryNeighborhoodCmd.Flags().BoolVar(&queryExplain, "explain", false, "Show per-family score breakdown")
	queryNeighborhoodCmd.Flags().BoolVar(&querySnippets, "snippets", false, "Print a snippet line for every hit, not only the seed and its direct neighbors")
	queryNeighborhoodCmd.Flags().BoolVar(&queryExternal, "external", false, "List unresolved calls (builtins, library calls) as hits instead of one external: line")

	queryCoChangesCmd.Flags().BoolVar(&queryCoChangeExplain, "explain", false, "Show the commit counts behind the result (printed anyway when the result is empty; always in --json output)")
	for _, c := range []*cobra.Command{queryCoChangesCmd, queryHotPathsCmd, queryDocsCmd} {
		c.Flags().StringVar(&queryRoot, "root", ".", "Repo root")
		c.Flags().BoolVar(&queryJSON, "json", false, "Emit JSON")
		c.Flags().IntVar(&queryLimit, "limit", 20, "Max results")
	}

	for _, c := range []*cobra.Command{queryAffectedCmd, queryDependenciesCmd, queryPathCmd} {
		c.Flags().StringVar(&queryRoot, "root", ".", "Repo root")
		c.Flags().BoolVar(&queryJSON, "json", false, "Emit JSON")
	}
	queryAffectedCmd.Flags().IntVar(&queryImpactDepth, "depth", 1, "Hops to follow (1 = direct dependents)")
	queryAffectedCmd.Flags().BoolVar(&queryEntryPoints, "entry-points", false, "List only the route handlers and uncalled functions that reach the symbol, over all hops, without tests")
	queryDependenciesCmd.Flags().IntVar(&queryImpactDepth, "depth", 1, "Hops to follow (1 = direct dependencies)")
	for _, c := range []*cobra.Command{queryNeighborhoodCmd, queryAffectedCmd, queryDependenciesCmd} {
		c.Flags().IntVar(&queryPick, "pick", 0, "When the symbol is ambiguous, use candidate N of the printed list")
	}
	queryPathCmd.Flags().IntVar(&queryPathHops, "max-hops", 8, "Longest path to search")
	for _, c := range []*cobra.Command{queryAffectedCmd, queryDependenciesCmd} {
		c.Flags().IntVar(&queryImpactLimit, "limit", 100, "Max files")
	}

	queryCmd.AddCommand(queryNeighborhoodCmd, queryCoChangesCmd, queryHotPathsCmd, queryDocsCmd,
		queryAffectedCmd, queryDependenciesCmd, queryPathCmd)

	// Keep a helpful default when `synapse query` is invoked alone.
	queryCmd.RunE = func(cmd *cobra.Command, args []string) error {
		return cmd.Help()
	}
}
