package agents

import (
	"errors"
	"fmt"
	"time"

	cobra "github.com/spf13/cobra"

	output "github.com/inference-gateway/cli/cmd/output"
	runtime "github.com/inference-gateway/cli/cmd/runtime"
	config "github.com/inference-gateway/cli/config"
	agentfile "github.com/inference-gateway/cli/internal/agentfile"
)

func (c *command) newRevisionsCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "revisions <name>",
		Short: "List the kept versions of a Markdown agent's file, newest first",
		Long: `Every write that replaces a Markdown agent's file keeps the version it replaced under
<agents dir>/.revisions/<name>/. List them to see what a suggestion or an edit wrote over, and revert to one with
infer agents revert.`,
		Args: cobra.ExactArgs(1),
		RunE: c.listRevisions,
	}
	output.AddFormatFlag(cmd, "text", "json")
	return cmd
}

func (c *command) newRevertCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "revert <name> [revision]",
		Short: "Restore a Markdown agent's file from a kept revision, the newest by default",
		Long: `Write the revision back as the agent's file. The file it replaces is kept as a revision of its own,
so a revert can itself be reverted.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: c.revertAgent,
	}
}

func (c *command) listRevisions(cmd *cobra.Command, args []string) error {
	dir, err := runtime.ConfigPath(runtime.ProjectFlag(cmd), config.MarkdownAgentsDirName)
	if err != nil {
		return err
	}
	if !agentfile.ValidName(args[0]) {
		return fmt.Errorf("invalid agent name %q", args[0])
	}
	revisions, err := agentfile.ListRevisions(dir, args[0])
	if err != nil {
		return err
	}
	if format, _ := cmd.Flags().GetString("format"); format == "json" {
		if revisions == nil {
			revisions = []agentfile.Revision{}
		}
		return output.PrintJSON(cmd.OutOrStdout(), revisions)
	}
	if len(revisions) == 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "No revision kept for %s yet - one is kept each time its file is written over.\n", args[0])
		return nil
	}
	for _, r := range revisions {
		fmt.Fprintf(cmd.OutOrStdout(), "%s  %s  %d bytes\n", r.Name, r.Time.Format(time.DateTime), r.Size)
	}
	return nil
}

func (c *command) revertAgent(cmd *cobra.Command, args []string) error {
	dir, err := runtime.ConfigPath(runtime.ProjectFlag(cmd), config.MarkdownAgentsDirName)
	if err != nil {
		return err
	}
	if !agentfile.ValidName(args[0]) {
		return fmt.Errorf("invalid agent name %q", args[0])
	}
	revision := ""
	if len(args) == 2 {
		revision = args[1]
	}
	reverted, err := agentfile.Revert(dir, args[0], revision)
	if errors.Is(err, agentfile.ErrNoRevision) {
		return fmt.Errorf("%w - infer agents revisions %s lists what there is", err, args[0])
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Reverted %s to its revision of %s\n", args[0], reverted.Time.Format(time.DateTime))
	return nil
}
