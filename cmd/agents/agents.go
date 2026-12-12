package agents

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"

	cobra "github.com/spf13/cobra"

	output "github.com/inference-gateway/cli/cmd/output"
	runtime "github.com/inference-gateway/cli/cmd/runtime"
	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	container "github.com/inference-gateway/cli/internal/container"
	gateway "github.com/inference-gateway/cli/internal/gateway"
	containerruntime "github.com/inference-gateway/cli/internal/platform/container"
	llm "github.com/inference-gateway/cli/internal/platform/llm"
	a2a "github.com/inference-gateway/cli/internal/protocols/a2a"
	a2ainfra "github.com/inference-gateway/cli/internal/protocols/a2a/infrastructure"
)

// command is the agents command tree. completer, when set, answers suggest
// and create --suggest in place of the gateway, so tests script the model.
type command struct {
	state     *runtime.State
	renderer  *output.Renderer
	completer llm.Completer
}

// NewCommand constructs the agents command tree.
func NewCommand(state *runtime.State, renderer *output.Renderer) *cobra.Command {
	cmd := &command{state: state, renderer: renderer}
	agentsCmd := &cobra.Command{
		Use:   "agents",
		Short: "Manage your Markdown agents and the A2A agents of agents.yaml",
		Long: `Manage the agents a chat can delegate to: the Markdown agents of ~/.infer/agents, which create writes
from a role template and suggest proposes a name, description and instructions for, and the Agent-to-Agent
(A2A) agents configured in agents.yaml, remote or run locally.`,
	}

	agentsAddCmd := cmd.newAddCommand()
	agentsUpdateCmd := cmd.newUpdateCommand()
	agentsListCmd := cmd.newListCommand()
	agentsRemoveCmd := cmd.newRemoveCommand()
	agentsShowCmd := cmd.newShowCommand()
	agentsInitCmd := cmd.newInitCommand()
	agentsStatusCmd := &cobra.Command{
		Use:   "status [name]",
		Short: "Probe configured A2A agents and report readiness",
		Long:  `Fetch each configured agent's card once (or only the named agent) and report which agents are reachable.`,
		Args:  cobra.MaximumNArgs(1),
		RunE:  cmd.agentsStatus,
	}

	agentsStartCmd := &cobra.Command{
		Use:   "start [name]",
		Short: "Start run:true agents as detached containers",
		Long:  `Start every run:true agent (or only the named one) as a detached container that outlives this command. Chat and headless sessions reuse it instead of starting their own.`,
		Args:  cobra.MaximumNArgs(1),
		RunE:  cmd.startAgents,
	}
	agentsStopCmd := &cobra.Command{
		Use:   "stop [name]",
		Short: "Stop detached agent containers",
		Args:  cobra.MaximumNArgs(1),
		RunE:  cmd.stopAgents,
	}

	agentsCmd.AddCommand(cmd.newCreateCommand(), cmd.newSuggestCommand(), cmd.newRevisionsCommand(), cmd.newRevertCommand(), agentsAddCmd, agentsUpdateCmd, agentsListCmd, agentsRemoveCmd, agentsShowCmd, agentsInitCmd, agentsStatusCmd, agentsStartCmd, agentsStopCmd)

	agentsAddCmd.Flags().String("oci", "", "OCI image reference for local execution")
	agentsAddCmd.Flags().String("tag", "", "Image tag for the agent's default image (browser-agent: chromium, firefox, webkit, lightpanda)")
	agentsAddCmd.Flags().String("artifacts-url", "", "Artifacts server URL")
	agentsAddCmd.Flags().Bool("run", false, "Run this agent locally with Docker")
	agentsAddCmd.Flags().String("model", "", "Model to use for the agent (format: provider/model)")
	agentsAddCmd.Flags().StringToString("environment", nil, "Environment variables (KEY=VALUE, comma-separated: KEY=VALUE,KEY=VALUE)")
	agentsAddCmd.MarkFlagsMutuallyExclusive("tag", "oci")

	agentsUpdateCmd.Flags().String("url", "", "Agent URL")
	agentsUpdateCmd.Flags().String("artifacts-url", "", "Artifacts server URL")
	agentsUpdateCmd.Flags().String("oci", "", "OCI image reference for local execution")
	agentsUpdateCmd.Flags().String("tag", "", "Image tag for the agent's default image (browser-agent: chromium, firefox, webkit, lightpanda)")
	agentsUpdateCmd.Flags().Bool("run", false, "Run this agent locally with Docker")
	agentsUpdateCmd.Flags().String("model", "", "Model to use for the agent (format: provider/model)")
	agentsUpdateCmd.Flags().StringToString("environment", nil, "Environment variables (KEY=VALUE, comma-separated: KEY=VALUE,KEY=VALUE)")
	agentsUpdateCmd.MarkFlagsMutuallyExclusive("tag", "oci")
	agentsUpdateCmd.MarkFlagsOneRequired("url", "artifacts-url", "oci", "tag", "run", "model", "environment")

	output.AddFormatFlag(agentsListCmd, "text", "json")
	output.AddFormatFlag(agentsShowCmd, "text", "json")
	output.AddFormatFlag(agentsStatusCmd, "text", "json")

	runtime.AddProjectFlag(agentsCmd)

	return agentsCmd
}

func (c *command) newAddCommand() *cobra.Command { //nolint:gocognit
	return &cobra.Command{
		Use:   "add <name> [url]",
		Short: "Add a new A2A agent configuration",
		Long: `Add a new Agent-to-Agent (A2A) agent to the agents.yaml configuration.

For known agents (browser-agent, mock-agent, google-calendar-agent, documentation-agent, n8n-agent),
you can simply provide the name and sensible defaults will be used. You can override any default
with flags.

Any other agent published in the agents catalog (inference-gateway/agents) also resolves by name:
the URL and OCI image are derived from its catalog entry. Built-in defaults win; the catalog is
consulted only for names without them.

Examples:
  # Add a known agent with defaults
  infer agents add browser-agent

  # Add a known agent and override the model
  infer agents add browser-agent --model anthropic/claude-4-5-sonnet

  # Pin the image tag of a known agent (browser-agent ships one tag per browser engine)
  infer agents add browser-agent --tag lightpanda

  # Add a remote agent
  infer agents add code-reviewer https://agent.example.com

  # Add a local agent with OCI image
  infer agents add test-runner https://localhost:8081 --oci ghcr.io/org/test-runner:latest --run

  # Add agent with specific model
  infer agents add code-reviewer https://agent.example.com --run --model deepseek/deepseek-v4-pro

  # Add agent with custom environment variables
  infer agents add analyzer https://agent.example.com --run --environment CUSTOM_ENV=value,A2A_DEBUG=true,A2A_PORT=8443`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			var url string
			if len(args) > 1 {
				url = args[1]
			}

			defaults := config.GetAgentDefaults(name)

			if url == "" && defaults == nil {
				defaults = resolveCatalogAgent(cmd.Context(), name)
			}
			if url == "" && defaults == nil {
				return fmt.Errorf("URL is required for unknown agent '%s'. Known agents: %v", name, config.ListKnownAgents())
			}

			oci, _ := cmd.Flags().GetString("oci")
			artifactsURL, _ := cmd.Flags().GetString("artifacts-url")
			run, _ := cmd.Flags().GetBool("run")
			model, _ := cmd.Flags().GetString("model")
			envVars, _ := cmd.Flags().GetStringToString("environment")

			taggedOCI, err := resolveTagFlag(cmd, name)
			if err != nil {
				return err
			}
			if taggedOCI != "" {
				oci = taggedOCI
			}

			var environment map[string]string
			if len(envVars) > 0 {
				environment = envVars
			}

			//nolint:nestif // Agent metadata defaults and explicit flag overrides form one precedence block.
			if defaults != nil {
				if url == "" {
					url = defaults.URL
				}
				if !cmd.Flags().Changed("artifacts-url") && defaults.ArtifactsURL != "" {
					artifactsURL = defaults.ArtifactsURL
				}
				if oci == "" && defaults.OCI != "" {
					oci = defaults.OCI
				}
				if !cmd.Flags().Changed("run") {
					run = defaults.Run
				}
				if !cmd.Flags().Changed("environment") && defaults.Environment != nil {
					environment = defaults.Environment
				} else if cmd.Flags().Changed("environment") && defaults.Environment != nil {
					merged := maps.Clone(defaults.Environment)
					maps.Copy(merged, environment)
					environment = merged
				}
			}

			return c.addAgent(cmd, name, url, artifactsURL, oci, run, model, environment)
		},
	}
}

func (c *command) newUpdateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "update <name>",
		Short: "Update an existing A2A agent configuration",
		Long: `Update an existing Agent-to-Agent (A2A) agent in the agents.yaml configuration.
At least one flag must be provided to update the agent.

Examples:
  # Update agent URL
  infer agents update code-reviewer --run=false --url https://new-agent.example.com

  # Update agent model
  infer agents update code-reviewer --model openai/gpt-4

  # Update multiple properties
  infer agents update test-runner --oci ghcr.io/org/test-runner:v2 --model anthropic/claude-4-5-sonnet

  # Switch to another image tag (browser-agent ships one tag per browser engine)
  infer agents update browser-agent --tag lightpanda

  # Add environment variables (replaces existing ones)
  infer agents update analyzer --environment CUSTOM_ENV=value,DEBUG=true`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			url, _ := cmd.Flags().GetString("url")
			artifactsURL, _ := cmd.Flags().GetString("artifacts-url")
			oci, _ := cmd.Flags().GetString("oci")
			run, _ := cmd.Flags().GetBool("run")
			model, _ := cmd.Flags().GetString("model")
			var environment map[string]string
			if cmd.Flags().Changed("environment") {
				environment, _ = cmd.Flags().GetStringToString("environment")
			}

			taggedOCI, err := resolveTagFlag(cmd, name)
			if err != nil {
				return err
			}
			if taggedOCI != "" {
				oci = taggedOCI
			}

			return c.updateAgent(cmd, name, url, artifactsURL, oci, run, model, environment)
		},
	}
}

func (c *command) newListCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all configured agents (Markdown presets and A2A)",
		Long:  `List every agent the CLI can delegate to: the Markdown-defined subagent presets (.infer/agents/*.md) and the Agent-to-Agent (A2A) agents configured in agents.yaml.`,
		RunE:  c.listAgents,
	}
}

func (c *command) newRemoveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove an A2A agent configuration",
		Long:  `Remove an Agent-to-Agent (A2A) agent from the agents.yaml configuration.`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.removeAgent(cmd, args[0])
		},
	}
}

func (c *command) newShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <name>",
		Short: "Show details of a specific A2A agent",
		Long:  `Show detailed configuration of a specific Agent-to-Agent (A2A) agent.`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.showAgent(cmd, args[0])
		},
	}
}

func (c *command) newInitCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Initialize the agents.yaml configuration file",
		Long:  `Initialize a new agents.yaml configuration file with default settings.`,
		RunE:  c.initAgents,
	}
}

// agentsConfigPath returns the agents.yaml path for the current command. Writes
// target the userspace baseline (~/.infer/) by default. --project targets the
// project .infer/agents.yaml instead.
func agentsConfigPath(cmd *cobra.Command) (string, error) {
	return runtime.ConfigPath(runtime.ProjectFlag(cmd), config.AgentsFileName)
}

// ExternalAgent represents an agent configured via INFER_A2A_AGENTS
type ExternalAgent struct {
	Name string
	URL  string
}

// extractExternalAgents extracts agent names and URLs from INFER_A2A_AGENTS
func extractExternalAgents(cfg *config.Config) []ExternalAgent {
	if len(cfg.A2A.Agents) == 0 {
		return nil
	}

	externalAgents := make([]ExternalAgent, 0, len(cfg.A2A.Agents))
	for _, agentURL := range cfg.A2A.Agents {
		name := a2a.AgentNameFromURL(agentURL)
		externalAgents = append(externalAgents, ExternalAgent{
			Name: name,
			URL:  agentURL,
		})
	}

	return externalAgents
}

// resolveTagFlag turns --tag into a full OCI reference against the agent's
// default image, or returns an empty string when the flag was not used. Cobra
// rejects a --tag combined with --oci through the declared flag group.
func resolveTagFlag(cmd *cobra.Command, name string) (string, error) {
	if !cmd.Flags().Changed("tag") {
		return "", nil
	}
	tag, _ := cmd.Flags().GetString("tag")
	return config.ResolveOCITag(name, tag)
}

func (c *command) addAgent(cmd *cobra.Command, name, url, artifactsURL, oci string, run bool, model string, environment map[string]string) error {
	path, err := agentsConfigPath(cmd)
	if err != nil {
		return err
	}

	agent := config.AgentEntry{
		Name:         name,
		URL:          url,
		ArtifactsURL: artifactsURL,
		OCI:          oci,
		Run:          run,
		Model:        model,
		Environment:  environment,
	}

	cfg, err := config.LoadAgentsForEdit(path)
	if err != nil {
		return err
	}
	if err := cfg.CreateEntry(agent); err != nil {
		return err
	}

	w := cmd.OutOrStdout()
	fmt.Fprintf(w, "%s Agent '%s' added successfully\n", c.renderer.StatusIcon(true), name)
	fmt.Fprintf(w, "  URL: %s\n", url)
	if artifactsURL != "" {
		fmt.Fprintf(w, "  Artifacts URL: %s\n", artifactsURL)
	}
	if oci != "" {
		fmt.Fprintf(w, "  OCI: %s\n", oci)
	}
	if run {
		fmt.Fprintf(w, "  Run locally: enabled\n")
	}
	if model != "" {
		fmt.Fprintf(w, "  Model: %s\n", model)
	}
	if len(environment) > 0 {
		fmt.Fprintf(w, "  Environment variables: %d configured\n", len(environment))
	}

	return nil
}

func (c *command) updateAgent(cmd *cobra.Command, name, url, artifactsURL, oci string, run bool, model string, environment map[string]string) error {
	path, err := agentsConfigPath(cmd)
	if err != nil {
		return err
	}

	cfg, err := config.LoadAgentsForEdit(path)
	if err != nil {
		return err
	}
	existing, err := cfg.ReadEntry(name)
	if err != nil {
		return err
	}

	agent := *existing
	if cmd.Flags().Changed("url") {
		agent.URL = url
	}
	if cmd.Flags().Changed("artifacts-url") {
		agent.ArtifactsURL = artifactsURL
	}
	if cmd.Flags().Changed("oci") || cmd.Flags().Changed("tag") {
		agent.OCI = oci
	}
	if cmd.Flags().Changed("run") {
		agent.Run = run
	}
	if cmd.Flags().Changed("model") {
		agent.Model = model
	}
	if cmd.Flags().Changed("environment") {
		agent.Environment = environment
	}

	if err := cfg.UpdateEntry(agent); err != nil {
		return err
	}

	w := cmd.OutOrStdout()
	fmt.Fprintf(w, "%s Agent '%s' updated successfully\n", c.renderer.StatusIcon(true), name)
	fmt.Fprintf(w, "  URL: %s\n", agent.URL)
	if agent.ArtifactsURL != "" {
		fmt.Fprintf(w, "  Artifacts URL: %s\n", agent.ArtifactsURL)
	}
	if agent.OCI != "" {
		fmt.Fprintf(w, "  OCI: %s\n", agent.OCI)
	}
	if agent.Run {
		fmt.Fprintf(w, "  Run locally: enabled\n")
	}
	if agent.Model != "" {
		fmt.Fprintf(w, "  Model: %s\n", agent.Model)
	}
	if len(agent.Environment) > 0 {
		fmt.Fprintf(w, "  Environment variables: %d configured\n", len(agent.Environment))
	}

	return nil
}

func (c *command) removeAgent(cmd *cobra.Command, name string) error {
	path, err := agentsConfigPath(cmd)
	if err != nil {
		return err
	}

	cfg, err := config.LoadAgentsForEdit(path)
	if err != nil {
		return err
	}
	if err := cfg.DeleteEntry(name); err != nil {
		return err
	}

	fmt.Fprintf(cmd.OutOrStdout(), "%s Agent '%s' removed successfully\n", c.renderer.StatusIcon(true), name)
	return nil
}

func (c *command) listAgents(cmd *cobra.Command, _ []string) error {
	path, err := agentsConfigPath(cmd)
	if err != nil {
		return err
	}

	cfg, err := config.LoadAgents(path)
	if err != nil {
		return err
	}
	localAgents := cfg.ListEntries()

	externalAgents := extractExternalAgents(c.state.Config())
	markdownAgents := c.markdownSubagents()

	totalAgents := len(localAgents) + len(externalAgents) + len(markdownAgents)

	format, _ := cmd.Flags().GetString("format")

	if format == "json" {
		combinedOutput := map[string]any{
			"markdown": markdownAgents,
			"local":    localAgents,
			"external": externalAgents,
			"total":    totalAgents,
		}
		return output.PrintJSON(cmd.OutOrStdout(), combinedOutput)
	}

	w := cmd.OutOrStdout()

	if totalAgents == 0 {
		fmt.Fprintln(w, "No agents configured.")
		fmt.Fprintln(w, "Use 'infer agents add <name> <url>' to add an agent or set INFER_A2A_AGENTS environment variable.")
		return nil
	}

	a2aCount := len(localAgents) + len(externalAgents)
	if a2aCount > 0 {
		c.printA2AAgents(w, a2aCount, localAgents, externalAgents)
	}
	if len(markdownAgents) > 0 {
		if a2aCount > 0 {
			fmt.Fprintln(w)
		}
		c.printMarkdownAgents(w, markdownAgents)
	}

	fmt.Fprintln(w)
	return nil
}

// printA2AAgents renders the A2A table (agents.yaml entries plus INFER_A2A_AGENTS),
// the agent name left-aligned and the metadata columns right-aligned.
func (c *command) printA2AAgents(w io.Writer, count int, localAgents []config.AgentEntry, externalAgents []ExternalAgent) {
	fmt.Fprintln(w, c.renderer.Title(fmt.Sprintf("A2A Agents (%d)", count)))

	agentsTable := c.renderer.NewAgentsListTable("Name", "Source", "URL", "OCI Image", "Local", "Model", "Env")
	for _, agent := range localAgents {
		oci := "-"
		if agent.OCI != "" {
			ociParts := strings.Split(agent.OCI, "/")
			oci = ociParts[len(ociParts)-1]
		}

		runLocally := "-"
		if agent.Run {
			runLocally = c.renderer.StatusIcon(true)
		}

		envStr := "-"
		if len(agent.Environment) > 0 {
			envStr = fmt.Sprintf("%d", len(agent.Environment))
		}

		agentsTable.Row(agent.Name, "yaml", agent.URL, oci, runLocally, cmp.Or(agent.Model, "-"), envStr)
	}

	for _, agent := range externalAgents {
		agentsTable.Row(agent.Name, "env", agent.URL, "-", "-", "-", "-")
	}
	fmt.Fprintln(w, agentsTable.Render())
}

// printMarkdownAgents renders the Markdown-defined subagent presets table,
// the agent name left-aligned and the metadata columns right-aligned.
func (c *command) printMarkdownAgents(w io.Writer, markdownAgents []agentdomain.SubagentInfo) {
	fmt.Fprintln(w, c.renderer.Title(fmt.Sprintf("Markdown Agents (%d)", len(markdownAgents))))

	mdTable := c.renderer.NewAgentsListTable("Name", "Description", "Tools", "Model", "Mode", "Source")
	for _, info := range markdownAgents {
		mdTable.Row(info.Label(), info.Description, markdownAgentTools(info), cmp.Or(info.Model, "inherit"), markdownAgentMode(info), info.Source)
	}
	fmt.Fprintln(w, mdTable.Render())
}

// markdownAgentMode renders the capability mode derived from the allowlist.
func markdownAgentMode(info agentdomain.SubagentInfo) string {
	if info.ReadOnly {
		return "read-only"
	}
	return "read-write"
}

// markdownAgentTools renders the preset's tool allowlist, or the inherited parent set.
func markdownAgentTools(info agentdomain.SubagentInfo) string {
	if len(info.Tools) == 0 {
		return "all tools (inherited)"
	}
	return strings.Join(info.Tools, ", ")
}

// markdownSubagents loads the Markdown subagent presets through the same tool
// registry a chat session builds, so the listing matches the session: tool
// allowlists resolve against the session's real tool set.
func (c *command) markdownSubagents() []agentdomain.SubagentInfo {
	services := container.NewServiceContainer(c.state.Config())
	return services.GetToolRegistry().MarkdownSubagents()
}

func (c *command) agentsStatus(cmd *cobra.Command, args []string) error {
	path, err := agentsConfigPath(cmd)
	if err != nil {
		return err
	}
	cfg, err := config.LoadAgents(path)
	if err != nil {
		return err
	}

	local := cfg.ListEntries()
	external := []string{}
	for _, agent := range extractExternalAgents(c.state.Config()) {
		external = append(external, agent.URL)
	}

	if len(args) == 1 {
		name := args[0]
		local = filterAgents(local, name)
		external = nil
		for _, agent := range extractExternalAgents(c.state.Config()) {
			if agent.Name == name {
				external = append(external, agent.URL)
			}
		}
		if len(local)+len(external) == 0 {
			return fmt.Errorf("agent %q not found", name)
		}
	}

	gatewayConfig := c.state.Config().Gateway
	a2ainfra.UseGatewayCredential(gatewayConfig.URL, gatewayConfig.APIKey, gateway.Transport(gatewayConfig.TLS))
	report := a2a.ProbeAgents(context.Background(), local, external)

	format, _ := cmd.Flags().GetString("format")
	if format == "json" {
		return output.PrintJSON(cmd.OutOrStdout(), report)
	}

	w := cmd.OutOrStdout()
	fmt.Fprintln(w, c.renderer.Title(fmt.Sprintf("A2A: %d/%d", report.ReadyAgents, report.TotalAgents)))
	if len(report.Agents) == 0 {
		fmt.Fprintln(w, "No agents configured.")
		return nil
	}
	fmt.Fprintln(w)
	statusTable := c.renderer.NewListTable("Ready", "Name", "URL", "Error")
	for _, agent := range report.Agents {
		errText := agent.Error
		if errText == "" {
			errText = "-"
		}
		statusTable.Row(c.renderer.StatusIcon(agent.State == "Ready"), agent.Name, agent.URL, errText)
	}
	fmt.Fprintln(w, statusTable.Render())
	return nil
}

func (c *command) startAgents(cmd *cobra.Command, args []string) error {
	cfg, agents, err := c.runnableAgents(cmd, args)
	if err != nil {
		return err
	}
	rt, err := containerruntime.NewSharedRuntime(containerruntime.RuntimeType(c.state.Config().ContainerRuntime.Type))
	if err != nil {
		return err
	}
	w := cmd.OutOrStdout()
	ctx := context.Background()
	if err := rt.EnsureNetwork(ctx); err != nil {
		return fmt.Errorf("failed to create container network: %w", err)
	}
	supervisor := a2a.NewAgentSupervisor(containerruntime.SharedSessionID, c.state.Config(), cfg, rt, nil)
	var failed error
	for _, agent := range agents {
		if err := supervisor.StartAgent(ctx, agent); err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", agent.Name, err))
			fmt.Fprintf(w, "%s %s\n", c.renderer.StatusIcon(false), agent.Name)
			continue
		}
		fmt.Fprintf(w, "%s %s %s\n", c.renderer.StatusIcon(true), agent.Name, agent.URL)
	}
	return failed
}

func (c *command) stopAgents(cmd *cobra.Command, args []string) error {
	cfg, agents, err := c.runnableAgents(cmd, args)
	if err != nil {
		return err
	}
	rt, err := containerruntime.NewSharedRuntime(containerruntime.RuntimeType(c.state.Config().ContainerRuntime.Type))
	if err != nil {
		return err
	}
	supervisor := a2a.NewAgentSupervisor(containerruntime.SharedSessionID, c.state.Config(), cfg, rt, nil)
	for _, agent := range agents {
		if err := supervisor.StopAgentByName(context.Background(), agent.Name); err != nil {
			return fmt.Errorf("%s: %w", agent.Name, err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s %s stopped\n", c.renderer.StatusIcon(true), agent.Name)
	}
	return nil
}

// runnableAgents returns the run:true agents, narrowed to args[0] when given.
func (c *command) runnableAgents(cmd *cobra.Command, args []string) (*config.AgentsConfig, []config.AgentEntry, error) {
	path, err := agentsConfigPath(cmd)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := config.LoadAgents(path)
	if err != nil {
		return nil, nil, err
	}
	var agents []config.AgentEntry
	for _, agent := range cfg.ListEntries() {
		if len(args) == 1 && agent.Name != args[0] {
			continue
		}
		if !agent.Run {
			if len(args) == 1 {
				return nil, nil, fmt.Errorf("agent %q is not a run: true agent", args[0])
			}
			continue
		}
		agents = append(agents, agent)
	}
	if len(args) == 1 && len(agents) == 0 {
		return nil, nil, fmt.Errorf("agent %q not found", args[0])
	}
	return cfg, agents, nil
}

func filterAgents(agents []config.AgentEntry, name string) []config.AgentEntry {
	for _, agent := range agents {
		if agent.Name == name {
			return []config.AgentEntry{agent}
		}
	}
	return nil
}

func (c *command) showAgent(cmd *cobra.Command, name string) error {
	path, err := agentsConfigPath(cmd)
	if err != nil {
		return err
	}

	cfg, err := config.LoadAgents(path)
	if err != nil {
		return err
	}
	agent, err := cfg.ReadEntry(name)
	if err != nil {
		return err
	}

	format, _ := cmd.Flags().GetString("format")

	if format == "json" {
		return output.PrintJSON(cmd.OutOrStdout(), agent)
	}

	w := cmd.OutOrStdout()
	fmt.Fprintln(w, c.renderer.Title(fmt.Sprintf("Agent: %s", agent.Name)))
	fmt.Fprintln(w)

	fmt.Fprintln(w, c.renderer.Field("URL", agent.URL))

	if agent.ArtifactsURL != "" {
		fmt.Fprintln(w, c.renderer.Field("Artifacts URL", agent.ArtifactsURL))
	}

	if agent.OCI != "" {
		fmt.Fprintln(w, c.renderer.Field("OCI", agent.OCI))
	}

	runLocally := c.renderer.StatusIcon(false)
	if agent.Run {
		runLocally = c.renderer.StatusIcon(true)
	}
	fmt.Fprintln(w, c.renderer.Field("Run Locally", runLocally))

	if agent.Model != "" {
		fmt.Fprintln(w, c.renderer.Field("Model", agent.Model))
	}

	if agent.Auth != nil {
		fmt.Fprintln(w, c.renderer.Field("Auth", describeAuth(*agent.Auth)))
	}

	if len(agent.Environment) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, c.renderer.Title("Environment Variables"))
		fmt.Fprintln(w)
		envTable := c.renderer.NewListTable("Variable", "Value")
		for key, value := range agent.Environment {
			envTable.Row(key, value)
		}
		fmt.Fprintln(w, envTable.Render())
	}

	return nil
}

// describeAuth names an agent's authentication mode and where its token comes
// from. No secret is loaded, and a command's arguments stay out since one may
// carry a secret.
func describeAuth(auth config.AgentAuth) string {
	switch {
	case auth.OIDC != nil:
		return fmt.Sprintf("OIDC client %s (secret from %s)", auth.OIDC.ClientID, auth.OIDC.ClientSecretEnv)
	case auth.TokenFile != "":
		return fmt.Sprintf("bearer token from file %s", auth.TokenFile)
	case len(auth.TokenCommand) > 0:
		return fmt.Sprintf("bearer token from command %s", auth.TokenCommand[0])
	default:
		return fmt.Sprintf("bearer token from %s", auth.TokenEnv)
	}
}

func (c *command) initAgents(cmd *cobra.Command, _ []string) error {
	path, err := agentsConfigPath(cmd)
	if err != nil {
		return err
	}

	if err := config.SaveAgents(path, config.DefaultAgentsConfig()); err != nil {
		return err
	}

	scopeDesc := "userspace "
	if runtime.ProjectFlag(cmd) {
		scopeDesc = "project "
	}

	fmt.Fprintf(cmd.OutOrStdout(), "%s %sagents.yaml initialized successfully\n", c.renderer.StatusIcon(true), scopeDesc)
	return nil
}
