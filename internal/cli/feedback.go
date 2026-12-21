package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/keelwright-hq/synapse/internal/buildinfo"
	"github.com/keelwright-hq/synapse/internal/config"
	"github.com/keelwright-hq/synapse/internal/feedback"
	"github.com/keelwright-hq/synapse/internal/store/badger"
	"github.com/keelwright-hq/synapse/internal/store/federated"
	"github.com/keelwright-hq/synapse/internal/uri"
	"github.com/spf13/cobra"
)

var (
	feedbackNames    bool
	feedbackSnippets bool
	feedbackOut      string
	feedbackMaxCards int
)

var feedbackCmd = &cobra.Command{
	Use:   "feedback",
	Short: "Reports that show where Synapse falls short on your code",
}

var feedbackCoverageCmd = &cobra.Command{
	Use:   "coverage [folder...]",
	Short: "Write a redacted report of what Synapse could not link, and why",
	Long: `coverage reads an indexed graph and writes synapse-feedback.md and
synapse-feedback.json: files per language, files with no parser and files
that failed to parse, routes and client calls found, edge counts, interface
methods nothing calls, client calls linked to no route with the reason, routes
no call links to, env vars no member declares, specs and shared types, and
precision hints (links that are probably wrong). It makes no network call.

  synapse feedback coverage                          one repo, indexed in .
  synapse feedback coverage --workspace synapse.yaml an indexed workspace
  synapse feedback coverage ~/code/web ~/code/api    sibling folders: indexes
      them as one workspace under .synapse/feedback-workspace and also writes
      synapse.suggested.yaml, a draft config with the evidence for each guess

Names are replaced with stable placeholders (member#2/…/File#41.cs,
Type#3.Method#7, ENV#4) and routes keep only their shape (/api/{seg}/{param}).
--names keeps real names; --snippets adds up to 5 source lines per item. The
report header says which were used. Read the file before you share it.`,
	Args: cobra.ArbitraryArgs,
	RunE: runFeedbackCoverage,
}

func init() {
	feedbackCoverageCmd.Flags().BoolVar(&feedbackNames, "names", false, "Keep real file, symbol, member, route and env var names")
	feedbackCoverageCmd.Flags().BoolVar(&feedbackSnippets, "snippets", false, "Add up to 5 source lines to each item")
	feedbackCoverageCmd.Flags().StringVar(&feedbackOut, "out", ".", "Directory for synapse-feedback.md, .json and synapse.suggested.yaml")
	feedbackCoverageCmd.Flags().IntVar(&feedbackMaxCards, "max-items", 25, "Most items listed per section")
	feedbackCmd.AddCommand(feedbackCoverageCmd)
	rootCmd.AddCommand(feedbackCmd)
}

func runFeedbackCoverage(cmd *cobra.Command, args []string) error {
	var (
		store   feedback.Store
		members []feedback.Member
		mode    string
		closeFn func()
	)
	switch {
	case workspacePath != "" && len(args) > 0:
		return fmt.Errorf("feedback coverage: pass --workspace or folders, not both")
	case workspacePath != "" || len(args) > 1:
		var ws *config.Workspace
		dir := dataDir
		if workspacePath != "" {
			var err error
			if ws, err = config.Load(workspacePath); err != nil {
				return err
			}
			mode = "workspace"
		} else {
			var err error
			if ws, err = folderWorkspace(args); err != nil {
				return err
			}
			if !cmd.Flags().Changed("data-dir") {
				dir = filepath.Join(".synapse", "feedback-workspace")
			}
			if err := indexWorkspace(cmd, ws, dir); err != nil {
				return err
			}
			mode = "folders"
		}
		fed, mem, cl, err := openFeedbackWorkspace(ws, dir)
		if err != nil {
			return err
		}
		store, members, closeFn = fed, mem, cl
	default:
		root := "."
		if len(args) == 1 {
			root = args[0]
		}
		fed, mem, cl, err := openFeedbackRepo(cmd, root)
		if err != nil {
			return err
		}
		store, members, closeFn, mode = fed, mem, cl, "repo"
	}
	defer closeFn()

	rep, err := feedback.Build(feedback.Options{
		Store: store, Members: members, Mode: mode,
		Names: feedbackNames, Snippets: feedbackSnippets, MaxCards: feedbackMaxCards,
		Version: buildinfo.Version, Commit: buildinfo.Commit, OS: runtime.GOOS, Arch: runtime.GOARCH,
		Date: time.Now().UTC().Format("2006-01-02"),
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(feedbackOut, 0o755); err != nil {
		return err
	}
	mdPath := filepath.Join(feedbackOut, "synapse-feedback.md")
	jsonPath := filepath.Join(feedbackOut, "synapse-feedback.json")
	var md strings.Builder
	if err := feedback.WriteMarkdown(&md, rep); err != nil {
		return err
	}
	if err := os.WriteFile(mdPath, []byte(md.String()), 0o644); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(jsonPath, append(data, '\n'), 0o644); err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	unlinked := rep.HTTP.ClientCalls - rep.HTTP.Linked
	fmt.Fprintf(out, "coverage: %d member(s), %d client call(s), %d linked to no route, %d precision hint(s)\n",
		len(members), rep.HTTP.ClientCalls, unlinked, len(rep.Hints))
	fmt.Fprintf(out, "wrote %s\nwrote %s\n", mdPath, jsonPath)
	if mode == "folders" && rep.Suggested != nil {
		yamlPath := filepath.Join(feedbackOut, "synapse.suggested.yaml")
		if err := os.WriteFile(yamlPath, []byte(rep.Suggested.File), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(out, "wrote %s (a draft; check each guess before you use it)\n", yamlPath)
	}
	if rep.HTTP.IndexedBefore {
		fmt.Fprintln(out, "note: some calls have no recorded reason; index again with this version for full results")
	}
	switch {
	case feedbackNames || feedbackSnippets:
		fmt.Fprintln(out, "the report includes real names or code; read it before you share it")
	default:
		fmt.Fprintln(out, "names are redacted; read the report before you share it")
	}
	fmt.Fprintln(out, "to send it to the Synapse maintainers: synapse feedback share "+jsonPath)
	return nil
}

// folderWorkspace makes a workspace from sibling folders, one member each,
// named after the folder.
func folderWorkspace(paths []string) (*config.Workspace, error) {
	ws := &config.Workspace{Version: config.CurrentVersion}
	seen := map[string]int{}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		fi, err := os.Stat(abs)
		if err != nil {
			return nil, fmt.Errorf("feedback coverage: %w", err)
		}
		if !fi.IsDir() {
			return nil, fmt.Errorf("feedback coverage: %s is not a folder", p)
		}
		name, err := uri.NormalizeRepo(filepath.Base(abs))
		if err != nil {
			return nil, fmt.Errorf("feedback coverage: folder name %q: %w", filepath.Base(abs), err)
		}
		seen[name]++
		if seen[name] > 1 {
			name = fmt.Sprintf("%s-%d", name, seen[name])
		}
		ws.Repos = append(ws.Repos, config.Repo{Name: name, Path: abs})
	}
	return ws, nil
}

func openFeedbackWorkspace(ws *config.Workspace, dir string) (feedback.Store, []feedback.Member, func(), error) {
	var (
		fm      []federated.Member
		members []feedback.Member
		closers multiCloser
	)
	for _, r := range ws.Repos {
		if !badger.ShardExists(dir, r.Name) {
			_ = closers.Close()
			return nil, nil, nil, fmt.Errorf("feedback coverage: member %q is not indexed under %s; run synapse index --workspace first", r.Name, dir)
		}
		s, err := badger.OpenRepo(dir, r.Name)
		if err != nil {
			_ = closers.Close()
			return nil, nil, nil, err
		}
		closers = append(closers, s)
		fm = append(fm, federated.Member{Name: r.Name, Store: s})
		m := feedback.Member{Name: r.Name, Root: r.Path}
		if r.HTTP != nil {
			m.BaseEnv, m.GatewayPrefix = r.HTTP.BaseEnv, r.HTTP.GatewayPrefix
		}
		if saved, ok := loadIndexStats(badger.RepoDir(dir, r.Name)); ok {
			st := saved.Stats
			m.Stats = &st
		}
		members = append(members, m)
	}
	opts := federated.Options{MaxShards: len(fm) + 1}
	if badger.OverlayExists(dir) {
		ov, err := badger.OpenOverlay(dir)
		if err != nil {
			_ = closers.Close()
			return nil, nil, nil, err
		}
		closers = append(closers, ov)
		opts.Overlay = ov
	}
	fed, err := federated.NewWithOptions(fm, opts)
	if err != nil {
		_ = closers.Close()
		return nil, nil, nil, err
	}
	closers = append(multiCloser{fed}, closers...)
	return fed, members, func() { _ = closers.Close() }, nil
}

func openFeedbackRepo(cmd *cobra.Command, root string) (feedback.Store, []feedback.Member, func(), error) {
	dir, err := resolveSingleRepoDataDir(cmd, root)
	if err != nil {
		return nil, nil, nil, err
	}
	saved, hasStats := loadIndexStats(dir)
	repo := repoName
	if repo == "" && hasStats {
		repo = saved.Repo
	}
	if repo == "" {
		if repo, err = resolveRepoName(root); err != nil {
			return nil, nil, nil, err
		}
	}
	if !badger.SingleRepoExists(dir) && !badger.ShardExists(dir, repo) {
		return nil, nil, nil, fmt.Errorf("feedback coverage: no index under %s; run synapse index first", dir)
	}
	s, err := badger.OpenSingleOrRepo(dir, repo)
	if err != nil {
		return nil, nil, nil, err
	}
	fed, err := federated.NewWithOptions([]federated.Member{{Name: repo, Store: s}}, federated.Options{})
	if err != nil {
		_ = s.Close()
		return nil, nil, nil, err
	}
	m := feedback.Member{Name: repo}
	if abs, err := filepath.Abs(root); err == nil {
		m.Root = abs
	}
	if hasStats {
		st := saved.Stats
		m.Stats = &st
		if saved.Root != "" {
			m.Root = saved.Root
		}
	}
	return fed, []feedback.Member{m}, func() { _ = fed.Close(); _ = s.Close() }, nil
}
