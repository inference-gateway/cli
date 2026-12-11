package agents

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	require "github.com/stretchr/testify/require"

	llmmocks "github.com/inference-gateway/cli/tests/mocks/llm"

	output "github.com/inference-gateway/cli/cmd/output"
	runtime "github.com/inference-gateway/cli/cmd/runtime"
	llm "github.com/inference-gateway/cli/internal/platform/llm"
)

const fakeSuggestion = "Sure:\n{\"description\": \"Tests changes.\", \"instructions\": \"You are mia, the tester.\"}"

// runSuggest runs infer agents suggest with the fake completer answering the
// model and returns what it printed.
func runSuggest(t *testing.T, fake *llmmocks.FakeCompleter, args ...string) (string, error) {
	t.Helper()
	c := &command{state: runtime.NewState(), renderer: output.NewRenderer(), completer: fake}
	cmd := c.newSuggestCommand()
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestSuggestDrawsAFreeNameAndAsksTheModelForTheRest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".infer", "agents")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "jeff.md"), []byte("---\nname: jeff\n---\n"), 0o644))

	t.Run("no role draws a free name and asks no model", func(t *testing.T) {
		fake := &llmmocks.FakeCompleter{}
		out, err := runSuggest(t, fake, "--format", "json")
		require.NoError(t, err)
		var got suggestion
		require.NoError(t, json.Unmarshal([]byte(out), &got))
		require.Contains(t, suggestedNames, got.Name)
		require.NotEqual(t, "jeff", got.Name)
		require.Empty(t, got.Description)
		require.Zero(t, fake.CompleteCallCount())
	})

	t.Run("a role asks the model for the name it was given", func(t *testing.T) {
		fake := &llmmocks.FakeCompleter{}
		fake.CompleteReturns(llm.Response{Content: fakeSuggestion}, nil)
		out, err := runSuggest(t, fake, "--role", "tester", "--name", "mia", "--model", "mock/m", "--format", "json")
		require.NoError(t, err)
		var got suggestion
		require.NoError(t, json.Unmarshal([]byte(out), &got))
		require.Equal(t, suggestion{Name: "mia", Description: "Tests changes.", Instructions: "You are mia, the tester."}, got)
		_, req := fake.CompleteArgsForCall(0)
		require.Equal(t, "mock/m", req.Model)
		require.Contains(t, req.Prompt, "Propose a Markdown agent named mia whose role is tester")
		require.Contains(t, req.Prompt, "You are mia, the team's tester.", "the template body is the shape to keep")
	})

	t.Run("current instructions are revised, not replaced", func(t *testing.T) {
		fake := &llmmocks.FakeCompleter{}
		fake.CompleteReturns(llm.Response{Content: fakeSuggestion}, nil)
		_, err := runSuggest(t, fake, "--role", "tester", "--name", "mia", "--model", "mock/m", "--instructions", "- Never ship on a Friday.", "--format", "json")
		require.NoError(t, err)
		_, req := fake.CompleteArgsForCall(0)
		require.Contains(t, req.Prompt, "Revise the Markdown agent named mia whose role is tester")
		require.Contains(t, req.Prompt, "- Never ship on a Friday.")
		require.NotContains(t, req.Prompt, "Propose a Markdown agent")
	})

	t.Run("a role without a model is refused", func(t *testing.T) {
		_, err := runSuggest(t, &llmmocks.FakeCompleter{}, "--role", "tester")
		require.ErrorContains(t, err, "no model specified")
	})

	t.Run("a dir holding every name has none left to draw", func(t *testing.T) {
		full := filepath.Join(t.TempDir(), ".infer", "agents")
		require.NoError(t, os.MkdirAll(full, 0o755))
		for _, name := range suggestedNames {
			require.NoError(t, os.WriteFile(filepath.Join(full, name+".md"), nil, 0o644))
		}
		_, err := freeName(full)
		require.ErrorContains(t, err, "every name on the list is taken")
	})
}
