package agents

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"strings"

	cobra "github.com/spf13/cobra"

	output "github.com/inference-gateway/cli/cmd/output"
	runtime "github.com/inference-gateway/cli/cmd/runtime"
	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	agentfile "github.com/inference-gateway/cli/internal/agentfile"
	container "github.com/inference-gateway/cli/internal/container"
	llm "github.com/inference-gateway/cli/internal/platform/llm"
)

// suggestedNames are the short, common first names a new Markdown agent is
// drawn from when none is given, in the style of the examples.
var suggestedNames = []string{
	"ada", "adam", "alex", "amy", "anna", "ben", "beth", "bob", "carl", "dan",
	"dave", "eli", "ella", "emma", "eva", "finn", "fred", "gus", "hugo", "ida",
	"ivan", "jack", "jane", "jeff", "jim", "joe", "john", "jon", "kate", "kim",
	"leo", "liam", "lily", "lisa", "luke", "mark", "mary", "max", "mia", "mike",
	"nina", "noah", "omar", "owen", "paul", "pete", "rosa", "ruth", "sam", "sara",
	"seth", "tess", "tim", "tom", "zoe",
}

// suggestMaxTokens bounds the description and instructions the model writes,
// with room for a reasoning model to think first.
const suggestMaxTokens = 4000

// suggestion is what the model proposed for a new Markdown agent.
type suggestion struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Instructions string `json:"instructions"`
}

func (c *command) newSuggestCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "suggest",
		Short: "Suggest a name, description and instructions for a new Markdown agent",
		Long: `Suggest what a new Markdown agent could be, without writing it. Alone it draws a free short name from
~/.infer/agents (or .infer/agents with --project) and asks no model. With --role it also asks the model for a
one-line description and markdown instructions written for that name and role, which create --suggest writes.`,
		Example: `  infer agents suggest
  infer agents suggest --role accountant --name mia --format json`,
		Args: cobra.NoArgs,
		RunE: c.suggestAgent,
	}
	cmd.Flags().String("role", "", "The job title to write the description and instructions for")
	cmd.Flags().String("instructions", "", "The agent's current instructions, which the suggestion revises instead of replacing")
	cmd.Flags().String("name", "", "The agent's name (default: a free one drawn from the list)")
	cmd.Flags().String("model", "", "The model that writes them (format: provider/model, default: agent.model)")
	output.AddFormatFlag(cmd, "text", "json")
	return cmd
}

func (c *command) suggestAgent(cmd *cobra.Command, _ []string) error {
	dir, err := runtime.ConfigPath(runtime.ProjectFlag(cmd), config.MarkdownAgentsDirName)
	if err != nil {
		return err
	}
	name, _ := cmd.Flags().GetString("name")
	role, _ := cmd.Flags().GetString("role")
	model, _ := cmd.Flags().GetString("model")
	format, _ := cmd.Flags().GetString("format")
	current, _ := cmd.Flags().GetString("instructions")
	if name = strings.TrimSpace(name); name == "" {
		if name, err = freeName(dir); err != nil {
			return err
		}
	}
	suggested := suggestion{Name: name}
	if strings.TrimSpace(role) != "" {
		if suggested, err = c.describe(cmd, suggested.Name, role, model, current); err != nil {
			return err
		}
	}
	if format == "json" {
		return output.PrintJSON(cmd.OutOrStdout(), suggested)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Name: %s\n", suggested.Name)
	if suggested.Description != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "Description: %s\n\n%s\n", suggested.Description, suggested.Instructions)
	}
	return nil
}

// freeName draws a name from suggestedNames that no agent file in dir has yet,
// so every agent is a person of its own. Once every one is taken the caller
// has to name the agent.
func freeName(dir string) (string, error) {
	entries, _ := os.ReadDir(dir)
	taken := make(map[string]bool, len(entries))
	for _, entry := range entries {
		taken[strings.TrimSuffix(entry.Name(), ".md")] = true
	}
	var free []string
	for _, name := range suggestedNames {
		if !taken[name] && agentfile.ValidName(name) {
			free = append(free, name)
		}
	}
	if len(free) == 0 {
		return "", fmt.Errorf("every name on the list is taken in %s - pass a name", dir)
	}
	return free[rand.IntN(len(free))], nil
}

// suggestPrompt asks for a JSON object only, with instructions in the shape
// of the role's template, so a generated agent reads like a written one. Its
// opening words are what a scripted mock gateway matches, so they stay stable.
func suggestPrompt(name, role, shape string) string {
	return fmt.Sprintf(`Propose a Markdown agent named %s whose role is %s. Answer with only a JSON object
{"description": ..., "instructions": ...}: description is one line saying what the agent does and when
another agent should hand work to it, instructions are its system prompt in markdown, in the second person,
under 250 words, keeping exactly the shape of this template - its opening line, then the sections
"## Rules", "## How you work" and "## How you report" - with every line rewritten for a %s:

%s`, name, strings.TrimSpace(role), strings.TrimSpace(role), shape)
}

// revisePrompt asks for the same JSON object as suggestPrompt, written over the
// agent's current instructions: every rule the user wrote stays, in their words.
func revisePrompt(name, role, current string) string {
	return fmt.Sprintf(`Revise the Markdown agent named %s whose role is %s. Answer with only a JSON object
{"description": ..., "instructions": ...}: description is one line saying what the agent does and when
another agent should hand work to it, instructions are its system prompt in markdown, in the second person,
under 300 words. Start from the current instructions below and keep every rule and fact the user wrote in
their own words - tighten wording, fix the structure (the opening line, then "## Rules", "## How you work"
and "## How you report") and fill what is missing, but drop nothing the user asked for:

%s`, name, strings.TrimSpace(role), strings.TrimSpace(current))
}

// describe asks the model for a description and instructions for the agent
// name with the role, through the injected completer or the gateway. With
// current instructions it asks for a revision of them instead.
func (c *command) describe(cmd *cobra.Command, name, role, modelFlag, current string) (suggestion, error) {
	if strings.TrimSpace(role) == "" {
		return suggestion{}, fmt.Errorf("a role is needed to write a description and instructions, such as tester")
	}
	completer, model, err := c.completerAndModel(cmd.Context(), modelFlag)
	if err != nil {
		return suggestion{}, err
	}
	shape, err := agentfile.TemplateBody(name, role)
	if err != nil {
		return suggestion{}, err
	}
	prompt := suggestPrompt(name, role, shape)
	if strings.TrimSpace(current) != "" {
		prompt = revisePrompt(name, role, current)
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Asking %s to describe %s the %s...\n", model, name, strings.TrimSpace(role))
	resp, err := completer.Complete(cmd.Context(), llm.Request{Model: model, Prompt: prompt, MaxTokens: suggestMaxTokens})
	if err != nil {
		return suggestion{}, err
	}
	payload, err := agentdomain.OutermostJSON(resp.Answer())
	if err != nil {
		return suggestion{}, err
	}
	suggested := suggestion{Name: name}
	if err := json.Unmarshal([]byte(payload), &suggested); err != nil {
		return suggestion{}, fmt.Errorf("parsing the model's suggestion: %w", err)
	}
	suggested.Name = name
	if strings.TrimSpace(suggested.Description) == "" || strings.TrimSpace(suggested.Instructions) == "" {
		return suggestion{}, fmt.Errorf("the model answered without a description or instructions: %.200s", resp.Answer())
	}
	return suggested, nil
}

// completerAndModel is the injected completer, or one over the gateway once it
// runs, with the model of --model, agent.model or else the first the gateway
// serves, so a fresh setup with no model picked still gets an answer.
func (c *command) completerAndModel(ctx context.Context, modelFlag string) (llm.Completer, string, error) {
	model := modelFlag
	if cfg := c.state.Config(); cfg != nil {
		model = cmp.Or(modelFlag, cfg.Agent.Model)
	}
	if c.completer != nil {
		if model == "" {
			return nil, "", fmt.Errorf("no model specified; use --model or set agent.model in config")
		}
		return c.completer, model, nil
	}
	services := container.NewServiceContainer(c.state.Config())
	if err := services.GetGatewaySupervisor().EnsureStarted(); err != nil {
		return nil, "", fmt.Errorf("failed to start inference gateway: %w", err)
	}
	if model == "" {
		served, err := services.GetModelService().ListModels(ctx)
		if err != nil {
			return nil, "", fmt.Errorf("inference gateway not available: %w", err)
		}
		if len(served) == 0 {
			return nil, "", fmt.Errorf("no model specified and the gateway serves none; use --model or set agent.model in config")
		}
		model = served[0]
	}
	return services.GetCompleter(), model, nil
}
