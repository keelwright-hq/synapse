package cli

import (
	"fmt"
	"io"
	"log/slog"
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
)

var indexCmd = &cobra.Command{
	Use:   "index [path]",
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
--report is not supported with --workspace yet.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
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
		if len(args) > 0 {
			path = args[0]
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

		logger := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{
			Level: slog.LevelInfo,
		}))
		idx := index.New(store)
		stats, err := idx.Run(path, index.Options{Logger: logger, Repo: repo})
		if err != nil {
			return err
		}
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
		if _, err := docs.Link(docs.LinkOptions{Root: path, Store: store, Repo: repo}); err != nil {
			logger.Warn("docs link", "err", err)
			degraded = append(degraded, fmt.Sprintf("doc links failed (%v)", err))
		}
		gitRep := synapsegit.AnalyzeReport(store, path, synapsegit.Options{})
		logGitReport(logger, "", gitRep)
		if d := gitRep.Degraded(); d != "" {
			degraded = append(degraded, d)
		}
		fmt.Fprintf(cmd.OutOrStdout(),
			"index complete: processed=%d skipped=%d deleted=%d errors=%d (data-dir=%s repo=%s)\n",
			stats.Processed, stats.Skipped, stats.Deleted, stats.Errors, resolvedDataDir, repo)
		if len(stats.Unsupported) > 0 {
			fmt.Fprintf(cmd.OutOrStdout(), "not indexed (no parser): %s\n", parse.FormatSkippedLanguages(stats.Unsupported))
		}
		for _, d := range degraded {
			fmt.Fprintf(cmd.OutOrStdout(), "degraded: %s\n", d)
		}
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
	indexCmd.Flags().BoolVar(&indexReport, "report", false, "Write readable artifacts under --report-dir (single-repo only)")
	indexCmd.Flags().BoolVar(&indexIncludeTestRoutes, "include-test-routes", false, "Let routes in test, mock and fixture code (MSW handlers, test servers) serve client calls")
	indexCmd.Flags().StringVar(&indexReportDir, "report-dir", ".synapse-out", "Readable artifact directory relative to the target repo (or absolute)")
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
	logger := slog.New(slog.NewTextHandler(cmd.ErrOrStderr(), &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	var (
		total  index.Stats
		failed int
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
		if err != nil {
			return fmt.Errorf("index workspace member %q: %w", member.Name, err)
		}
		fmt.Fprintf(cmd.OutOrStdout(),
			"indexed %s: processed=%d skipped=%d deleted=%d errors=%d\n",
			member.Name, stats.Processed, stats.Skipped, stats.Deleted, stats.Errors)
		if len(stats.Unsupported) > 0 {
			fmt.Fprintf(cmd.OutOrStdout(), "not indexed in %s (no parser): %s\n", member.Name, parse.FormatSkippedLanguages(stats.Unsupported))
		}
		total.Processed += stats.Processed
		total.Skipped += stats.Skipped
		total.Deleted += stats.Deleted
		total.Errors += stats.Errors
		if stats.Errors > 0 {
			failed++
		}
		bm := bind.Member{
			Name:  member.Name,
			Root:  member.Path,
			Store: store,
		}
		if member.HTTP != nil {
			bm.HTTP = &bind.HTTPConfig{BaseEnv: member.HTTP.BaseEnv, GatewayPrefix: member.HTTP.GatewayPrefix}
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

	var degraded []string
	for _, m := range members {
		if _, err := docs.Link(docs.LinkOptions{Root: m.Root, Store: m.Store, Repo: m.Name}); err != nil {
			logger.Warn("docs link", "repo", m.Name, "err", err)
			degraded = append(degraded, fmt.Sprintf("%s: doc links failed (%v)", m.Name, err))
		}
		gitRep := synapsegit.AnalyzeReport(m.Store, m.Root, synapsegit.Options{})
		logGitReport(logger, m.Name, gitRep)
		if d := gitRep.Degraded(); d != "" {
			degraded = append(degraded, m.Name+": "+d)
		}
	}

	fmt.Fprintf(cmd.OutOrStdout(),
		"workspace index complete: repos=%d processed=%d skipped=%d deleted=%d errors=%d (data-dir=%s workspace=%s)\n",
		len(ws.Repos), total.Processed, total.Skipped, total.Deleted, total.Errors, dataDir, ws.ConfigPath)
	for _, d := range degraded {
		fmt.Fprintf(cmd.OutOrStdout(), "degraded: %s\n", d)
	}
	if total.Errors > 0 {
		return fmt.Errorf("workspace index finished with %d error(s) across %d repo(s)", total.Errors, failed)
	}
	return nil
}

func logHTTPStats(logger *slog.Logger, st bind.HTTPStats) {
	if st.Routes == 0 && st.Clients == 0 {
		return
	}
	logger.Info("http bind",
		"routes", st.Routes, "client_calls", st.Clients,
		"declared", st.Declared, "inferred", st.Inferred, "same_origin", st.SameOrigin,
		"ambiguous", st.Ambiguous, "unmatched", st.Unmatched,
		"service_edges", st.ServiceEdges, "test_routes_skipped", st.TestRoutes)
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
