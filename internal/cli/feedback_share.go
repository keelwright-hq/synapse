package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/keelwright-hq/synapse/internal/feedback"
	"github.com/spf13/cobra"
)

var feedbackShareNoOpen bool

var feedbackShareCmd = &cobra.Command{
	Use:   "share [synapse-feedback.json]",
	Short: "Open a GitHub issue form to send a coverage report to the maintainers",
	Long: `share prints the path of the coverage report written by feedback coverage,
then opens the new-issue page of keelwright-hq/synapse in your browser with the
feedback form and a one-line summary filled in: Synapse version, languages,
member count and how many client calls linked to no route.

Attach synapse-feedback.md to the issue, or email it if you prefer. Synapse
uploads nothing itself, and nothing is sent until you submit the form. Read
the report first.

  synapse feedback share                       reads ./synapse-feedback.json
  synapse feedback share out/synapse-feedback.json
  synapse feedback share --no-open             print the link only`,
	Args: cobra.MaximumNArgs(1),
	RunE: runFeedbackShare,
}

func init() {
	feedbackShareCmd.Flags().BoolVar(&feedbackShareNoOpen, "no-open", false, "Print the issue link instead of opening a browser")
	feedbackCmd.AddCommand(feedbackShareCmd)
}

// openBrowser opens a URL with the platform's default handler.
var openBrowser = func(u string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = exec.Command("open", u)
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		c = exec.Command("xdg-open", u)
	}
	return c.Start()
}

func runFeedbackShare(cmd *cobra.Command, args []string) error {
	jsonPath := filepath.Join(".", "synapse-feedback.json")
	if len(args) == 1 {
		jsonPath = args[0]
		if fi, err := os.Stat(jsonPath); err == nil && fi.IsDir() {
			jsonPath = filepath.Join(jsonPath, "synapse-feedback.json")
		}
	}
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("feedback share: no report at %s; run synapse feedback coverage first, or pass the report's path", jsonPath)
		}
		return err
	}
	var rep feedback.Report
	if err := json.Unmarshal(data, &rep); err != nil {
		return fmt.Errorf("feedback share: %s is not a coverage report: %w", jsonPath, err)
	}
	if !strings.HasPrefix(rep.Header.Format, "synapse.feedback.coverage/") {
		return fmt.Errorf("feedback share: %s is not a coverage report (format %q)", jsonPath, rep.Header.Format)
	}

	out := cmd.OutOrStdout()
	mdPath := strings.TrimSuffix(jsonPath, filepath.Ext(jsonPath)) + ".md"
	attach := jsonPath
	if _, err := os.Stat(mdPath); err == nil {
		attach = mdPath
	}
	if abs, err := filepath.Abs(attach); err == nil {
		attach = abs
	}
	fmt.Fprintf(out, "report: %s\n", attach)
	fmt.Fprintf(out, "summary: %s\n", feedback.Summary(&rep))
	switch {
	case rep.Header.Names && rep.Header.Snippets:
		fmt.Fprintln(out, "warning: this report has real names and source lines (--names, --snippets); the issue will be public")
	case rep.Header.Names:
		fmt.Fprintln(out, "warning: this report has real names (--names); the issue will be public")
	case rep.Header.Snippets:
		fmt.Fprintln(out, "warning: this report has source lines (--snippets); the issue will be public")
	}
	u := feedback.IssueURL(&rep)
	fmt.Fprintln(out, "attach the report to the issue, or email it if you prefer; nothing is sent until you submit")
	if !feedbackShareNoOpen {
		if err := openBrowser(u); err == nil {
			fmt.Fprintf(out, "opened %s\n", u)
			return nil
		}
		fmt.Fprintln(out, "could not open a browser; open this link:")
	}
	fmt.Fprintln(out, u)
	return nil
}
