package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/keelwright-hq/synapse/internal/rank"
	"github.com/spf13/cobra"
)

// dataDir is the root directory for Synapse local state (default .synapse/).
var dataDir string

// rootCmd is the base command for the synapse CLI.
var rootCmd = &cobra.Command{
	Use:   "synapse",
	Short: "Go-native code context engine for AI IDEs",
	Long: `Synapse is an open-source code context engine written in Go.

It indexes repositories via tree-sitter, persists a code graph locally,
and serves context to AI IDEs over the Model Context Protocol (MCP).`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute runs the root command.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		if printAmbiguous(os.Stdout, err) {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// printAmbiguous writes an ambiguous-symbol error as an answer: the ranked
// candidates on stdout (JSON with --json), so an agent or a person can pick
// one and rerun. It reports whether err was one.
func printAmbiguous(out *os.File, err error) bool {
	var amb *rank.AmbiguousError
	if !errors.As(err, &amb) {
		return false
	}
	if queryJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		_ = enc.Encode(struct {
			Ambiguous bool `json:"ambiguous"`
			*rank.AmbiguousError
		}{true, amb})
		return true
	}
	// err, not amb: it says which argument was ambiguous and how to pick.
	fmt.Fprintln(out, err)
	return true
}

// RootCommand returns the root Cobra command (useful for tests).
func RootCommand() *cobra.Command {
	return rootCmd
}

func init() {
	rootCmd.PersistentFlags().StringVar(&dataDir, "data-dir", ".synapse", "Directory for local graph index data (single-repo index defaults to <repo>/.synapse when omitted)")
	rootCmd.PersistentFlags().StringVar(&repoName, "repo", "", "Canonical repo:// name (default: basename of index/query root); with --workspace names the member a query starts in (affected and dependencies still search every member)")
	rootCmd.PersistentFlags().StringVar(&workspacePath, "workspace", "", "Path to synapse.yaml (or its directory) for multi-repo mode")
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(indexCmd)
	rootCmd.AddCommand(mcpCmd)
	rootCmd.AddCommand(queryCmd)
}
