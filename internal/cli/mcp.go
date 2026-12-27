package cli

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/keelwright-hq/synapse/internal/graph"
	mcpserver "github.com/keelwright-hq/synapse/internal/mcp"
	"github.com/keelwright-hq/synapse/internal/store/badger"
	"github.com/keelwright-hq/synapse/internal/usage"
)

var (
	mcpRoot    string
	mcpNoUsage bool
	mcpAll     bool
)

// mcpUsage returns the recorder for usage.json under dir, or nil when the
// counters are off.
func mcpUsage(cmd *cobra.Command, dir string) *usage.Recorder {
	if mcpNoUsage {
		return nil
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	rec := usage.NewRecorder(dir)
	if rec != nil {
		rec.Warn = func(err error) {
			fmt.Fprintf(cmd.ErrOrStderr(), "synapse mcp: usage counters not saved: %v\n", err)
		}
	}
	return rec
}

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Serve Synapse context over MCP stdio",
	Long: `mcp starts a Model Context Protocol server on stdin/stdout.

Configure Cursor/Claude to launch:
  synapse mcp --data-dir .synapse --root .
  synapse mcp --workspace . --data-dir .synapse

Requires a prior synapse index (single-repo or --workspace).

The server lists the tools agents use: affected, dependencies, search_graph,
resolve_api and, with a workspace, services. --all-tools also lists
get_symbol, get_neighborhood, shortest_path, co_changes, hot_paths and
docs_for_symbol. Listed or not, all of them answer when called.

The server counts its tool calls in <data-dir>/usage.json: per tool, how
many answered, came back empty, answered one of several matching names, or
failed. It records no query text, names or paths and sends nothing; synapse
feedback coverage includes the counts. Turn it off with --no-usage or
SYNAPSE_USAGE=off.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		root := mcpRoot
		if root == "" {
			root = "."
		}

		if workspacePath != "" {
			wsPath := workspacePath
			dir := dataDir
			scope := repoName

			opened, err := openWorkspaceStore(wsPath, dir, scope)
			if err != nil {
				return err
			}
			var repoRoots map[string]string
			if opened.Workspace != nil {
				repoRoots = opened.Workspace.RepoRoots()
			}
			_ = opened.Closer.Close()

			opts := mcpserver.Options{
				RootDir:   root,
				RepoRoots: repoRoots,
				AllTools:  mcpAll,
				Usage:     mcpUsage(cmd, dir),
				OpenSession: func() (graph.Store, []string, func(), error) {
					cur, err := openWorkspaceStore(wsPath, dir, scope)
					if err != nil {
						return nil, nil, nil, err
					}
					store := cur.Store
					if cur.Fed != nil {
						store = cur.Fed.Session()
					}
					return store, cur.Warnings, func() { _ = cur.Closer.Close() }, nil
				},
			}
			s := mcpserver.New(opts)
			return mcpserver.ServeStdio(s)
		}

		repo, err := resolveRepoName(root)
		if err != nil {
			return err
		}
		resolvedDataDir, err := resolveSingleRepoDataDir(cmd, root)
		if err != nil {
			return err
		}
		store, err := badger.OpenSingleOrRepo(resolvedDataDir, repo)
		if err != nil {
			return err
		}
		_ = store.Close()

		s := mcpserver.New(mcpserver.Options{
			RootDir:  root,
			AllTools: mcpAll,
			Usage:    mcpUsage(cmd, resolvedDataDir),
			OpenSession: func() (graph.Store, []string, func(), error) {
				cur, err := badger.OpenSingleOrRepo(resolvedDataDir, repo)
				if err != nil {
					return nil, nil, nil, err
				}
				return cur, nil, func() { _ = cur.Close() }, nil
			},
		})
		return mcpserver.ServeStdio(s)
	},
}

func init() {
	mcpCmd.Flags().StringVar(&mcpRoot, "root", ".", "Repository root for snippet extraction (single-repo mode)")
	mcpCmd.Flags().BoolVar(&mcpNoUsage, "no-usage", false, "Do not count tool calls in <data-dir>/usage.json")
	mcpCmd.Flags().BoolVar(&mcpAll, "all-tools", false, "List every tool, also the ones agents rarely call")
}
