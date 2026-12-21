package cli

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/config"
	"github.com/keelwright-hq/synapse/internal/contract/bind"
	"github.com/keelwright-hq/synapse/internal/docs"
	synapsegit "github.com/keelwright-hq/synapse/internal/git"
	"github.com/keelwright-hq/synapse/internal/index"
	"github.com/keelwright-hq/synapse/internal/parse"
	"github.com/keelwright-hq/synapse/internal/report"
	"github.com/keelwright-hq/synapse/internal/store/badger"
	"github.com/spf13/cobra"
)

var (
	indexReport            bool
	indexReportDir         string
	indexIncludeTestRoutes bool
	indexCoChangeCommits   int
	indexVerbose           bool
)

// indexLogger logs an index run to stderr: one line per step, or, with
// --verbose, one line per file as well.
func indexLogger(cmd *cobra.Command) *slog.Logger {
	level := slog.LevelInfo
	if indexVerbose {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{Level: level}))
}

var indexCmd = &cobra.Command{
	Use:   "index [path...]",
	Short: "Index a repository into the local code graph",
	Long: `Index walks source files, parses ASTs via tree-sitter, and persists
nodes and edges into the embedded graph store. Unchanged files are skipped
via content-hash fingerprints stored under --data-dir.

For a single-repo index (no --workspace), when --data-dir is omitted the
default is <target-repo>/.synapse (the embedded Badger graph database under
the repository being indexed—not a human-readable report folder).

Pass --report to also write readable dry-run artifacts under
<target-repo>/.synapse-out/ (override with --report-dir): manifest.json,
graph.json, GRAPH_REPORT.md, and graph.html. See docs/report.md.

OpenAPI 3.x YAML/JSON specs are content-sniffed and mapped to operation/schema
nodes. After indexing, a heuristic binder links handlers/clients to operations
(implements/consumes).

With --workspace, indexes every member listed in synapse.yaml into
<data-dir>/repos/<name>/graph, then binds cross-repo contract edges into
<data-dir>/overlay. Do not pass a positional path in workspace mode.
Workspace mode keeps the --data-dir / CWD default unchanged.
--report is not supported with --workspace yet.

Several paths (synapse index services/api services/worker) build ONE graph,
so calls, imports, HTTP routes and events resolve between them. The graph
root is the nearest folder above all paths that holds .git, or else their
deepest common folder. File paths are stored relative to that root, and
--data-dir defaults to <root>/.synapse. Use this for folders of one repo; use
--workspace for separate repos. One path keeps its own folder as the root.

Git co-change aggregates the newest 500 multi-file commits by default. Set
--cochange-commits N, or cochange.max_commits in synapse.yaml (workspace-wide
or per member), to widen or narrow that window.`,
	Args: cobra.ArbitraryArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if indexCoChangeCommits < 0 {
			return fmt.Errorf("--cochange-commits must be 0 or more (0 uses the default, %d)", synapsegit.DefaultMaxCommits)
		}
		if workspacePath != "" {
			if indexReport {
				return fmt.Errorf("index: --report is not supported with --workspace yet")
			}
			if len(args) > 0 {
				return fmt.Errorf("index: do not pass a path with --workspace (members come from synapse.yaml)")
			}
			return runWorkspaceIndex(cmd)
		}

		path := "."
		var include []string
		if len(args) == 1 {
			path = args[0]
		} else if len(args) > 1 {
			root, err := resolveMultiPathRoot(args)
			if err != nil {
				return err
			}
			path, include = root, args
		}
		repo, err := resolveRepoName(path)
		if err != nil {
			return err
		}
		resolvedDataDir, err := resolveSingleRepoDataDir(cmd, path)
		if err != nil {
			return err
		}
		store, err := badger.OpenWithRepo(resolvedDataDir, repo)
		if err != nil {
			return err
		}
		defer store.Close()

		logger := indexLogger(cmd)
		idx := index.New(store)
		if len(include) > 0 {
			logger.Info("index several paths into one graph", "root", path, "paths", strings.Join(include, ","))
		}
		stats, err := idx.Run(path, index.Options{Logger: logger, Repo: repo, Include: include})
		if err != nil {
			// Every file failed: list them before giving up.
			printFileErrors(cmd.OutOrStdout(), stats.FileErrors)
			if len(stats.FileErrors) > 0 {
				return fmt.Errorf("index finished with %d error(s); no file indexed", stats.Errors)
			}
			return err
		}
		saveIndexStats(resolvedDataDir, repo, path, stats)
		var httpStats bind.HTTPStats
		if err := bind.Bind(bind.Options{
			Members:           []bind.Member{{Name: repo, Root: path, Store: store}},
			HTTPStats:         &httpStats,
			IncludeTestRoutes: indexIncludeTestRoutes,
		}); err != nil {
			return fmt.Errorf("index bind: %w", err)
		}
		logHTTPStats(logger, httpStats)
		// Phase 3 post-index pipeline (member shard only — never overlay):
		// index.Run → bind.Bind → docs.Link → git.Analyze
		var degraded []string
		if _, err := docs.Link(docs.LinkOptions{Root: path, Store: store, Repo: repo, Include: absPaths(include)}); err != nil {
			logger.Warn("docs link", "err", err)
			degraded = append(degraded, fmt.Sprintf("doc links failed (%v)", err))
		}
		gitRep := synapsegit.AnalyzeReport(store, path, synapsegit.Options{MaxCommits: indexCoChangeCommits})
		logGitReport(logger, "", gitRep)
		if d := gitRep.Degraded(); d != "" {
			degraded = append(degraded, d)
		}
		fmt.Fprintf(cmd.OutOrStdout(),
			"index complete: processed=%d skipped=%d deleted=%d errors=%d (data-dir=%s repo=%s)\n",
			stats.Processed, stats.Skipped, stats.Deleted, stats.Errors, resolvedDataDir, repo)
		if len(include) > 0 {
			fmt.Fprintf(cmd.OutOrStdout(), "graph root: %s (%d paths; file paths are relative to this root)\n", path, len(include))
		}
		printHTTPSummary(cmd.OutOrStdout(), httpStats)
		printSkipped(cmd.OutOrStdout(), stats.Unsupported, stats.NotCode)
		for _, d := range degraded {
			fmt.Fprintf(cmd.OutOrStdout(), "degraded: %s\n", d)
		}
		printFileErrors(cmd.OutOrStdout(), stats.FileErrors)
		if stats.Errors > 0 {
			return fmt.Errorf("index finished with %d error(s)", stats.Errors)
		}
		if indexReport {
			if err := writeIndexReport(cmd.OutOrStdout(), path, repo, stats, store); err != nil {
				return err
			}
		}
		return nil
	},
}

func init() {
	indexCmd.Flags().BoolVarP(&indexVerbose, "verbose", "v", false, "Also log one line per file")
	indexCmd.Flags().BoolVar(&indexReport, "report", false, "Write readable artifacts under --report-dir (single-repo only)")
	indexCmd.Flags().BoolVar(&indexIncludeTestRoutes, "include-test-routes", false, "Let routes in test, mock and fixture code (MSW handlers, test servers) serve client calls")
	indexCmd.Flags().IntVar(&indexCoChangeCommits, "cochange-commits", 0, "Co-change window: aggregate the newest N multi-file commits (default 500; with --workspace overrides cochange.max_commits in synapse.yaml)")
	indexCmd.Flags().StringVar(&indexReportDir, "report-dir", ".synapse-out", "Readable artifact directory relative to the target repo (or absolute)")
}

// resolveMultiPathRoot picks the graph root for several index paths: the
// nearest folder at or above their deepest common folder that holds .git
// (a directory, or a file for worktrees and submodules), else that common
// folder. It refuses when the paths share only the filesystem root.
func resolveMultiPathRoot(paths []string) (string, error) {
	abs := absPaths(paths)
	for i, p := range abs {
		fi, err := os.Stat(p)
		if err != nil {
			return "", fmt.Errorf("index: path %s: %w", paths[i], err)
		}
		if !fi.IsDir() {
			abs[i] = filepath.Dir(p)
		}
	}
	common := abs[0]
	for _, p := range abs[1:] {
		for !within(p, common) {
			parent := filepath.Dir(common)
			if parent == common {
				break
			}
			common = parent
		}
	}
	if filepath.Dir(common) == common {
		return "", fmt.Errorf("index: paths %s share no folder below %s; index separate repos with --workspace", strings.Join(paths, ", "), common)
	}
	for dir := common; ; {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return common, nil
}

// within reports whether path is dir or lies under it.
func within(path, dir string) bool {
	if path == dir {
		return true
	}
	return strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// absPaths returns cleaned absolute forms of paths (unresolvable ones kept as given).
func absPaths(paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, len(paths))
	for i, p := range paths {
		a, err := filepath.Abs(p)
		if err != nil {
			a = p
		}
		out[i] = filepath.Clean(a)
	}
	return out
}

// resolveSingleRepoDataDir returns the Badger root for a single-repo index.
// When --data-dir was not explicitly set, it defaults to <abs(root)>/.synapse.
// Explicit --data-dir values are preserved (absolutized only for clear logging).
func resolveSingleRepoDataDir(cmd *cobra.Command, root string) (string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("index: resolve path: %w", err)
	}
	dir := dataDir
	if !cmd.Flags().Changed("data-dir") {
		dir = filepath.Join(absRoot, ".synapse")
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("index: resolve data-dir: %w", err)
	}
	return absDir, nil
}

func writeIndexReport(w io.Writer, root, repo string, stats index.Stats, store *badger.Store) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("index report: resolve root: %w", err)
	}
	reportRoot := indexReportDir
	if reportRoot == "" {
		reportRoot = ".synapse-out"
	}
	if !filepath.IsAbs(reportRoot) {
		reportRoot = filepath.Join(absRoot, reportRoot)
	}
	runID := report.NewRunID()
	runDir := filepath.Join(reportRoot, runID)
	latestDir := filepath.Join(reportRoot, "latest")

	res, err := report.Write(report.Options{
		Repo:   repo,
		Root:   absRoot,
		OutDir: runDir,
		Stats:  stats,
		Store:  store,
	})
	if err != nil {
		return fmt.Errorf("index report: %w", err)
	}
	if err := report.CopyArtifacts(runDir, latestDir); err != nil {
		return fmt.Errorf("index report: refresh latest: %w", err)
	}
	fmt.Fprintf(w, "report written: %s\n", res.ReportPath)
	fmt.Fprintf(w, "report latest:  %s\n", filepath.Join(latestDir, "GRAPH_REPORT.md"))
	return nil
}

func runWorkspaceIndex(cmd *cobra.Command) error {
	ws, err := config.Load(workspacePath)
	if err != nil {
		return err
	}
	return indexWorkspace(cmd, ws, dataDir)
}

// indexWorkspace indexes every member of ws into dataDir and binds them.
func indexWorkspace(cmd *cobra.Command, ws *config.Workspace, dataDir string) error {
	logger := indexLogger(cmd)

	var (
		total    index.Stats
		failed   []string
		fileErrs []index.FileError
	)
	members := make([]bind.Member, 0, len(ws.Repos))
	stores := make([]*badger.Store, 0, len(ws.Repos))
	defer func() {
		for _, s := range stores {
			_ = s.Close()
		}
	}()

	for _, member := range ws.Repos {
		store, err := badger.OpenRepo(dataDir, member.Name)
		if err != nil {
			return fmt.Errorf("index workspace member %q: %w", member.Name, err)
		}
		stores = append(stores, store)
		stats, err := index.New(store).Run(member.Path, index.Options{Logger: logger, Repo: member.Name})
		// A member whose every file failed is one failed member, not the end
		// of the run: its files are listed after the summary and the other
		// members are still indexed.
		if err != nil && len(stats.FileErrors) == 0 {
			return fmt.Errorf("index workspace member %q: %w", member.Name, err)
		}
		fmt.Fprintf(cmd.OutOrStdout(),
			"indexed %s: processed=%d skipped=%d deleted=%d errors=%d\n",
			member.Name, stats.Processed, stats.Skipped, stats.Deleted, stats.Errors)
		if len(stats.Unsupported) > 0 {
			fmt.Fprintf(cmd.OutOrStdout(), "not indexed in %s (no parser): %s\n", member.Name, parse.FormatSkippedLanguages(stats.Unsupported))
		}
		total.Unsupported = parse.MergeSkipped(total.Unsupported, stats.Unsupported)
		total.NotCode = parse.MergeSkipped(total.NotCode, stats.NotCode)
		total.Processed += stats.Processed
		total.Skipped += stats.Skipped
		total.Deleted += stats.Deleted
		total.Errors += stats.Errors
		fileErrs = append(fileErrs, stats.FileErrors...)
		saveIndexStats(badger.RepoDir(dataDir, member.Name), member.Name, member.Path, stats)
		if stats.Errors > 0 {
			failed = append(failed, member.Name)
		}
		bm := bind.Member{
			Name:  member.Name,
			Root:  member.Path,
			Store: store,
		}
		if member.HTTP != nil {
			bm.HTTP = &bind.HTTPConfig{BaseEnv: member.HTTP.BaseEnv, GatewayPrefix: member.HTTP.GatewayPrefix, Clients: member.HTTP.Clients}
		}
		members = append(members, bm)
	}

	overlay, err := badger.OpenOverlay(dataDir)
	if err != nil {
		return fmt.Errorf("index workspace overlay: %w", err)
	}
	defer overlay.Close()

	var httpStats bind.HTTPStats
	if err := bind.Bind(bind.Options{Members: members, Overlay: overlay, HTTPStats: &httpStats, IncludeTestRoutes: indexIncludeTestRoutes}); err != nil {
		return fmt.Errorf("index workspace bind: %w", err)
	}
	logHTTPStats(logger, httpStats)

	wsMembers := make([]index.WorkspaceMember, 0, len(members))
	for _, m := range members {
		wsMembers = append(wsMembers, index.WorkspaceMember{Name: m.Name, Store: m.Store})
	}
	typeStats, err := index.LinkWorkspaceTypes(wsMembers, overlay)
	if err != nil {
		return fmt.Errorf("index workspace types: %w", err)
	}
	logger.Info("workspace types linked", "type_edges", typeStats.TypeEdges, "call_edges", typeStats.CallEdges, "shared_external", typeStats.SharedExternal, "typed_client_edges", typeStats.ClientEdges)
	msgEdges, err := index.LinkWorkspaceMessages(wsMembers, overlay)
	if err != nil {
		return fmt.Errorf("index workspace messages: %w", err)
	}
	logger.Info("workspace messages linked", "triggers_edges", msgEdges)
	grpcEdges, err := index.LinkWorkspaceGRPC(wsMembers, overlay)
	if err != nil {
		return fmt.Errorf("index workspace grpc: %w", err)
	}
	logger.Info("workspace grpc linked", "call_edges", grpcEdges)

	var degraded []string
	for _, m := range members {
		if _, err := docs.Link(docs.LinkOptions{Root: m.Root, Store: m.Store, Repo: m.Name}); err != nil {
			logger.Warn("docs link", "repo", m.Name, "err", err)
			degraded = append(degraded, fmt.Sprintf("%s: doc links failed (%v)", m.Name, err))
		}
		maxCommits := ws.CoChangeMaxCommits(m.Name)
		if cmd.Flags().Changed("cochange-commits") {
			maxCommits = indexCoChangeCommits
		}
		gitRep := synapsegit.AnalyzeReport(m.Store, m.Root, synapsegit.Options{MaxCommits: maxCommits})
		logGitReport(logger, m.Name, gitRep)
		if d := gitRep.Degraded(); d != "" {
			degraded = append(degraded, m.Name+": "+d)
		}
	}

	fmt.Fprintf(cmd.OutOrStdout(),
		"workspace index complete: repos=%d processed=%d skipped=%d deleted=%d errors=%d (data-dir=%s workspace=%s)\n",
		len(ws.Repos), total.Processed, total.Skipped, total.Deleted, total.Errors, dataDir, ws.ConfigPath)
	printHTTPSummary(cmd.OutOrStdout(), httpStats)
	printSkipped(cmd.OutOrStdout(), total.Unsupported, total.NotCode)
	for _, d := range degraded {
		fmt.Fprintf(cmd.OutOrStdout(), "degraded: %s\n", d)
	}
	printFileErrors(cmd.OutOrStdout(), fileErrs)
	if total.Errors > 0 {
		return fmt.Errorf("workspace index finished with %d error(s) across %d repo(s): %s",
			total.Errors, len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// printHTTPSummary says how many client calls were linked to a route. The
// others may target a service that is not indexed; the coverage report gives
// the reason for each.
func printHTTPSummary(w io.Writer, st bind.HTTPStats) {
	if st.Clients == 0 {
		return
	}
	missed := st.Unmatched + st.Ambiguous
	fmt.Fprintf(w, "http client calls: %d, linked to a route: %d, not linked: %d", st.Clients, st.Declared+st.Inferred+st.SameOrigin, missed)
	if missed > 0 {
		fmt.Fprint(w, " (synapse feedback coverage lists why)")
	}
	fmt.Fprintln(w)
}

// printSkipped lists the files the run left out, by language or kind.
func printSkipped(w io.Writer, unsupported, notCode []parse.SkippedLanguage) {
	if len(unsupported) > 0 {
		fmt.Fprintf(w, "not indexed (no parser): %s\n", parse.FormatSkippedLanguages(unsupported))
	}
	if len(notCode) > 0 {
		fmt.Fprintf(w, "not indexed (not source code): %s\n", parse.FormatSkippedLanguages(notCode))
	}
}

// printFileErrors lists each failed file after the summary, one line each, as
// "error: <repo>:<path>: <op>: <err>" so CI can grep for a member or a file.
func printFileErrors(w io.Writer, errs []index.FileError) {
	for _, e := range errs {
		fmt.Fprintf(w, "error: %s\n", e)
	}
}

func logHTTPStats(logger *slog.Logger, st bind.HTTPStats) {
	if st.Routes == 0 && st.Clients == 0 && st.ClientEdges == 0 {
		return
	}
	logger.Info("http bind",
		"routes", st.Routes, "client_calls", st.Clients,
		"declared", st.Declared, "inferred", st.Inferred, "same_origin", st.SameOrigin, "own_member", st.OwnMember,
		"ambiguous", st.Ambiguous, "unmatched", st.Unmatched,
		"service_edges", st.ServiceEdges, "route_client_edges", st.ClientEdges, "test_routes_skipped", st.TestRoutes)
	if len(st.EnvClashes) > 0 {
		logger.Warn("http bind: base_env declared by more than one member; calls reading it are matched by path only",
			"count", len(st.EnvClashes), "names", strings.Join(st.EnvClashes, ","))
	}
}

// logGitReport keeps the co-change details in the log; the summary lines
// printed after "index complete" carry the user-facing part.
func logGitReport(logger *slog.Logger, repo string, r synapsegit.Report) {
	attrs := []any{"status", r.Status, "edges", r.Edges, "scanned", r.Scanned,
		"multi_file", r.MultiFile, "single_file", r.Solo, "bulk", r.Bulk,
		"merges", r.Merges, "shallow_boundary", r.Boundary, "unreadable", r.Unreadable, "truncated", r.Truncated}
	if r.Subdir != "" {
		attrs = append(attrs, "git_root", r.GitRoot, "subdir", r.Subdir, "outside_root", r.Outside)
	}
	if repo != "" {
		attrs = append([]any{"repo", repo}, attrs...)
	}
	if r.Status == synapsegit.StatusError {
		logger.Warn("git co-change analyze", append(attrs, "err", r.Err)...)
		return
	}
	logger.Info("git co-change", attrs...)
}
