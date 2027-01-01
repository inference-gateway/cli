package shortcuts

import (
	"context"
	"errors"
	"testing"

	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"

	agentdomainmocks "github.com/inference-gateway/cli/tests/mocks/agentdomain"
	conversationmocks "github.com/inference-gateway/cli/tests/mocks/conversation"
)

func TestEffortShortcut_ShowCurrent(t *testing.T) {
	agent := &agentdomainmocks.FakeAgentService{}
	agent.GetReasoningEffortReturns("xhigh")
	shortcut := NewEffortShortcut(agent, &conversationmocks.FakeModelService{})

	result, err := shortcut.Execute(context.Background(), nil)

	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Contains(t, result.Output, "xhigh")
	assert.Contains(t, result.Output, "max", "available levels must be listed")
}

func TestEffortShortcut_ShowDefault(t *testing.T) {
	tests := []struct {
		name  string
		model string
		want  string
	}{
		{name: "anthropic shows the CLI default", model: "anthropic/claude-opus-4-8", want: "low (default)"},
		{name: "other providers keep their own default", model: "ollama_cloud/glm-5.3-flash", want: "provider default"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			models := &conversationmocks.FakeModelService{}
			models.GetCurrentModelReturns(tt.model)
			shortcut := NewEffortShortcut(&agentdomainmocks.FakeAgentService{}, models)

			result, err := shortcut.Execute(context.Background(), nil)

			require.NoError(t, err)
			assert.True(t, result.Success)
			assert.Contains(t, result.Output, tt.want)
		})
	}
}

func TestEffortShortcut_SetOnAnthropicModel(t *testing.T) {
	agent := &agentdomainmocks.FakeAgentService{}
	models := &conversationmocks.FakeModelService{}
	models.GetCurrentModelReturns("anthropic/claude-opus-4-8")
	shortcut := NewEffortShortcut(agent, models)

	result, err := shortcut.Execute(context.Background(), []string{"MAX"})

	require.NoError(t, err)
	assert.True(t, result.Success)
	assert.Contains(t, result.Output, "max")
	require.Equal(t, 1, agent.SetReasoningEffortCallCount())
	assert.Equal(t, "max", agent.SetReasoningEffortArgsForCall(0), "level is lowercased before setting")
}

func TestEffortShortcut_SetOnNonAnthropicModel(t *testing.T) {
	agent := &agentdomainmocks.FakeAgentService{}
	models := &conversationmocks.FakeModelService{}
	models.GetCurrentModelReturns("ollama_cloud/glm-5.3-flash")
	shortcut := NewEffortShortcut(agent, models)

	result, err := shortcut.Execute(context.Background(), []string{"low"})

	require.NoError(t, err)
	assert.True(t, result.Success)
	require.Equal(t, 1, agent.SetReasoningEffortCallCount())
	assert.Equal(t, "low", agent.SetReasoningEffortArgsForCall(0))
}

func TestEffortShortcut_InvalidLevel(t *testing.T) {
	agent := &agentdomainmocks.FakeAgentService{}
	agent.SetReasoningEffortReturns(errors.New(`invalid reasoning effort "bogus"`))
	models := &conversationmocks.FakeModelService{}
	models.GetCurrentModelReturns("anthropic/claude-opus-4-8")
	shortcut := NewEffortShortcut(agent, models)

	result, err := shortcut.Execute(context.Background(), []string{"bogus"})

	require.NoError(t, err)
	assert.False(t, result.Success)
	assert.Contains(t, result.Output, "invalid reasoning effort")
}

func TestEffortShortcut_CanExecute(t *testing.T) {
	shortcut := NewEffortShortcut(&agentdomainmocks.FakeAgentService{}, &conversationmocks.FakeModelService{})

	assert.True(t, shortcut.CanExecute(nil))
	assert.True(t, shortcut.CanExecute([]string{"high"}))
	assert.False(t, shortcut.CanExecute([]string{"high", "extra"}))
}
