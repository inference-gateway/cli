package loop

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"

	agentdomainmocks "github.com/inference-gateway/cli/tests/mocks/agentdomain"
	convmocks "github.com/inference-gateway/cli/tests/mocks/conversation"

	sdk "github.com/inference-gateway/sdk"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	convdomain "github.com/inference-gateway/cli/internal/conversation/domain"
	convinfra "github.com/inference-gateway/cli/internal/conversation/infrastructure"
	statemanager "github.com/inference-gateway/cli/internal/presentation/tui/statemanager"
	sandboxdomain "github.com/inference-gateway/cli/internal/sandbox/domain"
	tools "github.com/inference-gateway/cli/internal/tools"
)

func TestAgentServiceImpl_GetMetrics(t *testing.T) {
	tests := []struct {
		name            string
		requestID       string
		setupMetrics    bool
		expectedMetrics *agentdomain.ChatMetrics
	}{
		{
			name:         "get_existing_metrics",
			requestID:    "metrics-123",
			setupMetrics: true,
			expectedMetrics: &agentdomain.ChatMetrics{
				Duration: 2 * time.Second,
				Usage: &sdk.CompletionUsage{
					TotalTokens: 100,
				},
			},
		},
		{
			name:            "get_nonexistent_metrics",
			requestID:       "nonexistent",
			setupMetrics:    false,
			expectedMetrics: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agentService := &Agent{
				metrics: make(map[string]*agentdomain.ChatMetrics),
			}

			if tt.setupMetrics {
				agentService.metrics[tt.requestID] = tt.expectedMetrics
			}

			result := agentService.GetMetrics(tt.requestID)

			if tt.expectedMetrics == nil {
				assert.Nil(t, result)
			} else {
				require.NotNil(t, result)
				assert.Equal(t, tt.expectedMetrics.Duration, result.Duration)
				assert.Equal(t, tt.expectedMetrics.Usage.TotalTokens, result.Usage.TotalTokens)
			}
		})
	}
}

func TestAgentServiceImpl_CancelRequest(t *testing.T) {
	tests := []struct {
		name         string
		requestID    string
		setupSession bool
	}{
		{
			name:         "cancel_existing_request",
			requestID:    "cancel-123",
			setupSession: true,
		},
		{
			name:         "cancel_nonexistent_request",
			requestID:    "nonexistent",
			setupSession: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agentService := &Agent{
				activeSessions: make(map[string]*sessionCancel),
			}

			if tt.setupSession {
				_, cancel := context.WithCancel(context.Background())
				agentService.activeSessions[tt.requestID] = &sessionCancel{
					cancelCtx:  cancel,
					cancelChan: make(chan struct{}),
				}
			}

			err := agentService.CancelRequest(tt.requestID)

			assert.NoError(t, err)
		})
	}
}

func queuedWorkQueue() *convmocks.FakeMessageQueue {
	q := &convmocks.FakeMessageQueue{}
	q.IsEmptyReturns(false)
	return q
}

func emptyMessageQueue() *convmocks.FakeMessageQueue {
	q := &convmocks.FakeMessageQueue{}
	q.IsEmptyReturns(true)
	return q
}

func TestAgentServiceImpl_ValidateRequest(t *testing.T) {
	tests := []struct {
		name         string
		request      *agentdomain.AgentRequest
		messageQueue convdomain.MessageQueue
		expectError  bool
	}{
		{
			name:        "nil_request",
			request:     nil,
			expectError: true,
		},
		{
			name: "valid_request",
			request: &agentdomain.AgentRequest{
				RequestID: "test-123",
				Model:     "openai/gpt-4",
				Messages: []sdk.Message{
					{Role: sdk.User, Content: sdk.NewMessageContent("Hello")},
				},
			},
			expectError: false,
		},
		{
			name: "missing_request_id",
			request: &agentdomain.AgentRequest{
				Model: "openai/gpt-4",
				Messages: []sdk.Message{
					{Role: sdk.User, Content: sdk.NewMessageContent("Hello")},
				},
			},
			expectError: true,
		},
		{
			name: "missing_model",
			request: &agentdomain.AgentRequest{
				RequestID: "test-123",
				Messages: []sdk.Message{
					{Role: sdk.User, Content: sdk.NewMessageContent("Hello")},
				},
			},
			expectError: true,
		},
		{
			name: "empty_messages",
			request: &agentdomain.AgentRequest{
				RequestID: "test-123",
				Model:     "openai/gpt-4",
				Messages:  []sdk.Message{},
			},
			expectError: true,
		},
		{
			name: "empty_messages_with_queued_work_in_chat",
			request: &agentdomain.AgentRequest{
				RequestID:  "test-123",
				Model:      "openai/gpt-4",
				Messages:   []sdk.Message{},
				IsChatMode: true,
			},
			messageQueue: queuedWorkQueue(),
			expectError:  false,
		},
		{
			name: "empty_messages_without_queued_work_in_chat",
			request: &agentdomain.AgentRequest{
				RequestID:  "test-123",
				Model:      "openai/gpt-4",
				Messages:   []sdk.Message{},
				IsChatMode: true,
			},
			messageQueue: emptyMessageQueue(),
			expectError:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agentService := &Agent{messageQueue: tt.messageQueue}

			err := agentService.validateRequest(tt.request)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestAgentServiceImpl_StreamingDeltaAccumulation(t *testing.T) {
	tests := []struct {
		name                     string
		streamingDeltas          []string
		expectedContent          string
		validateContentIntegrity func(t *testing.T, finalContent string, deltas []string)
	}{
		{
			name: "content_streaming_without_concatenation",
			streamingDeltas: []string{
				"Hello", "!", " I", "'m", " an", " assistant", " that", " can",
				" help", " you", " with", " Google", " Calendar", " tasks",
				".", " I", " have", " access", " to", " a", " Google",
				" Calendar", " agent", " that", " can", " perform",
				" the", " following", " functions", ":\n\n",
			},
			expectedContent: "Hello! I'm an assistant that can help you with Google Calendar tasks. I have access to a Google Calendar agent that can perform the following functions:\n\n",
			validateContentIntegrity: func(t *testing.T, finalContent string, deltas []string) {
				accumulated := ""
				for _, delta := range deltas {
					accumulated += delta
				}
				assert.Equal(t, accumulated, finalContent, "Streaming deltas should accumulate to final content without concatenation artifacts")
				assert.NotContains(t, finalContent, "give you more details:Hello!", "Should not contain concatenation artifacts")
			},
		},
		{
			name: "incremental_list_formatting",
			streamingDeltas: []string{
				"**", "📅", " Calendar", " Management", " Cap", "abilities", ":**\n\n",
				"1", ".", " **", "List", " Calendar", " Events", "**", " -",
				" View", " your", " upcoming", " events", ",", " meetings",
				",", " and", " appointments", "\n",
				"2", ".", " **", "Create", " Calendar", " Event", "**",
			},
			expectedContent: "**📅 Calendar Management Capabilities:**\n\n1. **List Calendar Events** - View your upcoming events, meetings, and appointments\n2. **Create Calendar Event**",
			validateContentIntegrity: func(t *testing.T, finalContent string, deltas []string) {
				accumulated := ""
				for _, delta := range deltas {
					accumulated += delta
				}
				assert.Equal(t, accumulated, finalContent, "List formatting should be preserved through streaming")
				assert.Contains(t, finalContent, "**📅 Calendar Management Capabilities:**", "Should preserve markdown formatting")
				assert.Contains(t, finalContent, "1. **List Calendar Events**", "Should preserve numbered list formatting")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			finalContent := ""

			for _, delta := range tt.streamingDeltas {
				finalContent += delta
			}

			assert.Equal(t, tt.expectedContent, finalContent)

			if tt.validateContentIntegrity != nil {
				tt.validateContentIntegrity(t, finalContent, tt.streamingDeltas)
			}
		})
	}
}

func TestNewAgentService(t *testing.T) {
	fakeToolService := &agentdomainmocks.FakeToolService{}
	fakeConversationRepo := &convmocks.FakeConversationRepository{}
	fakeStateManager := statemanager.NewStore(false)

	cfg := &config.Config{
		Agent: config.AgentConfig{
			MaxTokens: 4096,
			MaxTurns:  10,
		},
	}

	agentService := NewAgent(
		nil,
		fakeToolService,
		NewStandardApprovalPolicy(cfg, fakeStateManager, fakeToolService),
		cfg,
		fakeConversationRepo,
		nil,
		nil,
		nil,
		fakeStateManager,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
	)

	assert.NotNil(t, agentService)
	assert.Equal(t, fakeToolService, agentService.toolService)
	assert.Equal(t, cfg, agentService.config)
	assert.Equal(t, fakeConversationRepo, agentService.conversationRepo)
	assert.Equal(t, fakeStateManager, agentService.stateManager)
	assert.NotNil(t, agentService.activeSessions)
	assert.NotNil(t, agentService.metrics)
	assert.NotNil(t, agentService.toolCallsMap)
}

func TestAgentServiceImpl_ParseProvider(t *testing.T) {
	tests := []struct {
		name             string
		model            string
		expectedProvider string
		expectedModel    string
		expectError      bool
	}{
		{
			name:             "valid_openai_model",
			model:            "openai/gpt-4",
			expectedProvider: "openai",
			expectedModel:    "gpt-4",
			expectError:      false,
		},
		{
			name:             "valid_anthropic_model",
			model:            "anthropic/claude-4-opus",
			expectedProvider: "anthropic",
			expectedModel:    "claude-4-opus",
			expectError:      false,
		},
		{
			name:             "valid_model_with_version",
			model:            "openai/gpt-4-turbo-2024-04-09",
			expectedProvider: "openai",
			expectedModel:    "gpt-4-turbo-2024-04-09",
			expectError:      false,
		},
		{
			name:             "model_with_multiple_slashes",
			model:            "local/models/llama-3",
			expectedProvider: "local",
			expectedModel:    "models/llama-3",
			expectError:      false,
		},
		{
			name:        "invalid_model_no_slash",
			model:       "gpt-4",
			expectError: true,
		},
		{
			name:        "empty_model",
			model:       "",
			expectError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agentService := &Agent{}

			provider, model, err := agentService.parseProvider(tt.model)

			if tt.expectError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expectedProvider, provider)
				assert.Equal(t, tt.expectedModel, model)
			}
		})
	}
}

// Reminder interval/trigger gating now lives in config.RemindersDue and is
// covered by config/reminders_test.go. Reminder injection/emission is covered
// by agent_reminder_emission_test.go.

func TestAgentServiceImpl_BuildSandboxInfo(t *testing.T) {
	cfg := &config.Config{}
	cfg.Tools.Sandbox = *config.DefaultSandboxConfig()
	cfg.Tools.Sandbox.Filesystem.Allowed = append(cfg.Tools.Sandbox.Filesystem.Allowed, sandboxdomain.Allowed{Path: "vendor/", Access: sandboxdomain.AccessRead})

	result := (&Agent{config: cfg}).buildSandboxInfo()

	assert.Contains(t, result, "SANDBOX RESTRICTIONS:")
	assert.Contains(t, result, "- . (write)")
	assert.Contains(t, result, "- vendor/ (read)")
	assert.Contains(t, result, "denied paths")
	assert.Contains(t, result, "- .infer/")
	assert.Contains(t, result, "needs the user's approval")
}

func TestAgentServiceImpl_ShouldRequireApproval(t *testing.T) {
	tests := []struct {
		name                 string
		toolCall             *sdk.ChatCompletionMessageToolCall
		isChatMode           bool
		agentMode            agentdomain.AgentMode
		isApprovalRequired   bool
		isBashCommandAllowed bool
		expectedResult       bool
	}{
		{
			name: "auto_accept_mode_never_requires_approval",
			toolCall: &sdk.ChatCompletionMessageToolCall{
				Function: sdk.ChatCompletionMessageToolCallFunction{
					Name:      "Write",
					Arguments: `{"file_path": "/test.txt", "content": "test"}`,
				},
			},
			isChatMode:         true,
			agentMode:          agentdomain.AgentModeAutoAccept,
			isApprovalRequired: true,
			expectedResult:     false,
		},
		{
			name: "non_chat_mode_follows_same_approval_rules",
			toolCall: &sdk.ChatCompletionMessageToolCall{
				Function: sdk.ChatCompletionMessageToolCallFunction{
					Name:      "Write",
					Arguments: `{"file_path": "/test.txt", "content": "test"}`,
				},
			},
			isChatMode:         false,
			agentMode:          agentdomain.AgentModeStandard,
			isApprovalRequired: true,
			expectedResult:     true,
		},
		{
			name: "bash_allowed_command_no_approval",
			toolCall: &sdk.ChatCompletionMessageToolCall{
				Function: sdk.ChatCompletionMessageToolCallFunction{
					Name:      "Bash",
					Arguments: `{"command": "ls -la"}`,
				},
			},
			isChatMode:           true,
			agentMode:            agentdomain.AgentModeStandard,
			isBashCommandAllowed: true,
			expectedResult:       false,
		},
		{
			name: "bash_disallowed_command_requires_approval",
			toolCall: &sdk.ChatCompletionMessageToolCall{
				Function: sdk.ChatCompletionMessageToolCallFunction{
					Name:      "Bash",
					Arguments: `{"command": "rm -rf /"}`,
				},
			},
			isChatMode:           true,
			agentMode:            agentdomain.AgentModeStandard,
			isBashCommandAllowed: false,
			expectedResult:       true,
		},
		{
			name: "bash_invalid_json_requires_approval",
			toolCall: &sdk.ChatCompletionMessageToolCall{
				Function: sdk.ChatCompletionMessageToolCallFunction{
					Name:      "Bash",
					Arguments: `invalid json`,
				},
			},
			isChatMode:     true,
			agentMode:      agentdomain.AgentModeStandard,
			expectedResult: true,
		},
		{
			name: "bash_missing_command_requires_approval",
			toolCall: &sdk.ChatCompletionMessageToolCall{
				Function: sdk.ChatCompletionMessageToolCallFunction{
					Name:      "Bash",
					Arguments: `{"not_command": "value"}`,
				},
			},
			isChatMode:     true,
			agentMode:      agentdomain.AgentModeStandard,
			expectedResult: true,
		},
		{
			name: "non_bash_tool_uses_config",
			toolCall: &sdk.ChatCompletionMessageToolCall{
				Function: sdk.ChatCompletionMessageToolCallFunction{
					Name:      "Write",
					Arguments: `{"file_path": "/test.txt", "content": "test"}`,
				},
			},
			isChatMode:         true,
			agentMode:          agentdomain.AgentModeStandard,
			isApprovalRequired: true,
			expectedResult:     true,
		},
		{
			name: "non_bash_tool_no_approval_when_config_false",
			toolCall: &sdk.ChatCompletionMessageToolCall{
				Function: sdk.ChatCompletionMessageToolCallFunction{
					Name:      "Read",
					Arguments: `{"file_path": "/test.txt"}`,
				},
			},
			isChatMode:         true,
			agentMode:          agentdomain.AgentModeStandard,
			isApprovalRequired: false,
			expectedResult:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{
				Tools: config.ToolsConfig{
					Safety: config.SafetyConfig{
						RequireApproval: tt.isApprovalRequired,
					},
					Bash: config.BashToolConfig{
						Mode: config.BashModesConfig{
							All: config.BashModeAllowConfig{Allow: func() []string {
								if tt.isBashCommandAllowed {
									return []string{"ls( .*)?"}
								}
								return []string{}
							}()},
						},
					},
				},
			}

			fakeStateManager := statemanager.NewStore(false)
			fakeStateManager.SetAgentMode(tt.agentMode)

			approvalPolicy := newTestPolicy(cfg, fakeStateManager)

			result := approvalPolicy.ShouldRequireApproval(context.Background(), tt.toolCall, tt.isChatMode)

			assert.Equal(t, tt.expectedResult, result)
		})
	}
}

func TestAgentServiceImpl_CreateErrorEntry(t *testing.T) {
	toolCall := sdk.ChatCompletionMessageToolCall{
		ID: "call-123",
		Function: sdk.ChatCompletionMessageToolCallFunction{
			Name:      "Write",
			Arguments: `{"file_path": "/test.txt", "content": "test"}`,
		},
	}
	testError := errors.New("test error occurred")
	startTime := time.Now().Add(-2 * time.Second)

	agentService := &Agent{}

	entry := agentService.createErrorEntry(toolCall, testError, startTime)

	assert.Equal(t, sdk.Tool, entry.Message.Role)
	assert.NotNil(t, entry.Message.ToolCallID)
	assert.Equal(t, "call-123", *entry.Message.ToolCallID)

	content, err := entry.Message.Content.AsMessageContent0()
	assert.NoError(t, err)
	assert.Contains(t, content, "Tool execution failed")
	assert.Contains(t, content, "Write")
	assert.Contains(t, content, "test error occurred")

	assert.NotNil(t, entry.ToolExecution)
	assert.Equal(t, "Write", entry.ToolExecution.ToolName)
	assert.False(t, entry.ToolExecution.Success)
	assert.Equal(t, "test error occurred", entry.ToolExecution.Error)
	assert.True(t, entry.ToolExecution.Duration >= 2*time.Second)
}

// makeToolCallChunk creates a tool call chunk for tests
func makeToolCallChunk(index int, id, name, args string) sdk.ChatCompletionMessageToolCallChunk {
	chunk := sdk.ChatCompletionMessageToolCallChunk{
		Index:    index,
		Function: &sdk.ChatCompletionMessageToolCallFunction{Name: name, Arguments: args},
	}
	if id != "" {
		chunk.ID = &id
	}
	return chunk
}

func TestAgentServiceImpl_AccumulateToolCalls(t *testing.T) {
	tests := []struct {
		name           string
		deltas         []sdk.ChatCompletionMessageToolCallChunk
		expectedCalls  int
		validateResult func(t *testing.T, result map[int]*sdk.ChatCompletionMessageToolCall)
	}{
		{
			name: "accumulate_single_tool_call",
			deltas: []sdk.ChatCompletionMessageToolCallChunk{
				makeToolCallChunk(0, "call-1", "Read", `{"file_path":`),
				makeToolCallChunk(0, "", "", `"/test.txt"}`),
			},
			expectedCalls: 1,
			validateResult: func(t *testing.T, result map[int]*sdk.ChatCompletionMessageToolCall) {
				assert.Contains(t, result, 0)
				assert.Equal(t, "call-1", result[0].ID)
				assert.Equal(t, "Read", result[0].Function.Name)
				assert.Equal(t, `{"file_path":"/test.txt"}`, result[0].Function.Arguments)
			},
		},
		{
			name: "accumulate_multiple_tool_calls",
			deltas: []sdk.ChatCompletionMessageToolCallChunk{
				makeToolCallChunk(0, "call-1", "Read", `{"file_path": "/a.txt"}`),
				makeToolCallChunk(1, "call-2", "Read", `{"file_path": "/b.txt"}`),
			},
			expectedCalls: 2,
			validateResult: func(t *testing.T, result map[int]*sdk.ChatCompletionMessageToolCall) {
				assert.Contains(t, result, 0)
				assert.Contains(t, result, 1)
				assert.Equal(t, "call-1", result[0].ID)
				assert.Equal(t, "call-2", result[1].ID)
			},
		},
		{
			name:           "empty_deltas",
			deltas:         []sdk.ChatCompletionMessageToolCallChunk{},
			expectedCalls:  0,
			validateResult: func(t *testing.T, result map[int]*sdk.ChatCompletionMessageToolCall) {},
		},
		{
			name: "skip_complete_json_arguments",
			deltas: []sdk.ChatCompletionMessageToolCallChunk{
				makeToolCallChunk(0, "call-1", "Read", `{"file_path": "/test.txt"}`),
				makeToolCallChunk(0, "", "", `extra data`),
			},
			expectedCalls: 1,
			validateResult: func(t *testing.T, result map[int]*sdk.ChatCompletionMessageToolCall) {
				assert.Equal(t, `{"file_path": "/test.txt"}`, result[0].Function.Arguments)
			},
		},
		{
			name: "preserves_google_thought_signature_across_chunks",
			deltas: func() []sdk.ChatCompletionMessageToolCallChunk {
				sig := "sig-abc-123"
				first := makeToolCallChunk(0, "call-1", "A2A_QueryAgent", `{"agent_url":`)
				second := makeToolCallChunk(0, "", "", `"http://localhost:8081"}`)
				second.ExtraContent = &sdk.ToolCallExtraContent{
					Google: &sdk.ToolCallExtraContent_Google{ThoughtSignature: &sig},
				}
				return []sdk.ChatCompletionMessageToolCallChunk{first, second}
			}(),
			expectedCalls: 1,
			validateResult: func(t *testing.T, result map[int]*sdk.ChatCompletionMessageToolCall) {
				tc := result[0]
				assert.Equal(t, "call-1", tc.ID)
				assert.Equal(t, `{"agent_url":"http://localhost:8081"}`, tc.Function.Arguments)
				if assert.NotNil(t, tc.ExtraContent) && assert.NotNil(t, tc.ExtraContent.Google) {
					assert.NotNil(t, tc.ExtraContent.Google.ThoughtSignature)
					assert.Equal(t, "sig-abc-123", *tc.ExtraContent.Google.ThoughtSignature)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agentService := &Agent{
				toolCallsMap: make(map[int]*sdk.ChatCompletionMessageToolCall),
			}

			agentService.accumulateToolCalls(tt.deltas)

			assert.Len(t, agentService.toolCallsMap, tt.expectedCalls)
			if tt.validateResult != nil {
				tt.validateResult(t, agentService.toolCallsMap)
			}
		})
	}
}

func TestAgentServiceImpl_GetAccumulatedToolCalls(t *testing.T) {
	agentService := &Agent{
		toolCallsMap: map[int]*sdk.ChatCompletionMessageToolCall{
			0: {ID: "call-1", Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Read"}},
			1: {ID: "call-2", Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Write"}},
		},
	}

	result := agentService.getAccumulatedToolCalls()

	assert.Len(t, result, 2)
	assert.Equal(t, "call-1", result[0].ID)
	assert.Equal(t, "Read", result[0].Function.Name)
	assert.Equal(t, "call-2", result[1].ID)
	assert.Equal(t, "Write", result[1].Function.Name)

	assert.Empty(t, agentService.toolCallsMap)
}

func TestAgentServiceImpl_ClearToolCallsMap(t *testing.T) {
	agentService := &Agent{
		toolCallsMap: map[int]*sdk.ChatCompletionMessageToolCall{
			0: {ID: "call-1"},
			1: {ID: "call-2"},
		},
	}

	agentService.clearToolCallsMap()

	assert.Empty(t, agentService.toolCallsMap)
	assert.NotNil(t, agentService.toolCallsMap)
}

func TestAgentServiceImpl_StoreIterationMetrics(t *testing.T) {
	tests := []struct {
		name       string
		usage      *sdk.CompletionUsage
		expectSave bool
	}{
		{
			name: "stores_metrics_with_usage",
			usage: &sdk.CompletionUsage{
				PromptTokens:     100,
				CompletionTokens: 50,
				TotalTokens:      150,
			},
			expectSave: true,
		},
		{
			name:       "nil_usage_does_not_store",
			usage:      nil,
			expectSave: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeRepo := &convmocks.FakeConversationRepository{}

			agentService := &Agent{
				conversationRepo: fakeRepo,
				metrics:          make(map[string]*agentdomain.ChatMetrics),
			}

			startTime := time.Now().Add(-1 * time.Second)
			requestID := "test-request-123"

			agentService.storeIterationMetrics(context.Background(), requestID, "test-model", startTime, tt.usage, nil)

			if tt.expectSave {
				assert.NotNil(t, agentService.metrics[requestID])
				assert.Equal(t, tt.usage, agentService.metrics[requestID].Usage)
				assert.True(t, agentService.metrics[requestID].Duration >= 1*time.Second)
				assert.Equal(t, 1, fakeRepo.AddTokenUsageCallCount())
			} else {
				assert.Nil(t, agentService.metrics[requestID])
				assert.Equal(t, 0, fakeRepo.AddTokenUsageCallCount())
			}
		})
	}
}

func TestGetTruncationRecoveryGuidance(t *testing.T) {
	tests := []struct {
		name           string
		toolName       string
		expectedSubstr []string
	}{
		{
			name:     "write_tool_guidance",
			toolName: "Write",
			expectedSubstr: []string{
				"EMPTY or MINIMAL file",
				"Edit tool",
				"small chunks",
			},
		},
		{
			name:     "edit_tool_guidance",
			toolName: "Edit",
			expectedSubstr: []string{
				"SMALLER chunks",
				"10-20 lines",
				"multiple smaller Edit calls",
			},
		},
		{
			name:     "bash_tool_guidance",
			toolName: "Bash",
			expectedSubstr: []string{
				"command output",
				"smaller parts",
			},
		},
		{
			name:     "unknown_tool_guidance",
			toolName: "UnknownTool",
			expectedSubstr: []string{
				"tool arguments were too large",
				"smaller, incremental operations",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := getTruncationRecoveryGuidance(tt.toolName)

			for _, substr := range tt.expectedSubstr {
				assert.Contains(t, result, substr)
			}
		})
	}
}

func TestEventPublisher_PublishChatStart(t *testing.T) {
	chatEvents := make(chan agentdomain.ChatEvent, 1)
	publisher := newEventPublisher("request-123", chatEvents, nil)

	publisher.publishChatStart()

	select {
	case event := <-chatEvents:
		startEvent, ok := event.(agentdomain.ChatStartEvent)
		assert.True(t, ok)
		assert.Equal(t, "request-123", startEvent.RequestID)
		assert.False(t, startEvent.Timestamp.IsZero())
	default:
		t.Fatal("expected event to be published")
	}
}

func TestEventPublisher_PublishChatComplete(t *testing.T) {
	chatEvents := make(chan agentdomain.ChatEvent, 1)
	publisher := newEventPublisher("request-123", chatEvents, nil)

	toolCalls := []sdk.ChatCompletionMessageToolCall{
		{ID: "call-1", Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Read"}},
	}
	metrics := &agentdomain.ChatMetrics{
		Duration: 2 * time.Second,
		Usage:    &sdk.CompletionUsage{TotalTokens: 100},
	}

	publisher.publishChatComplete("", toolCalls, metrics)

	select {
	case event := <-chatEvents:
		completeEvent, ok := event.(agentdomain.ChatCompleteEvent)
		assert.True(t, ok)
		assert.Equal(t, "request-123", completeEvent.RequestID)
		assert.Len(t, completeEvent.ToolCalls, 1)
		assert.Equal(t, metrics, completeEvent.Metrics)
	default:
		t.Fatal("expected event to be published")
	}
}

func TestEventPublisher_PublishChatChunk(t *testing.T) {
	chatEvents := make(chan agentdomain.ChatEvent, 1)
	publisher := newEventPublisher("request-123", chatEvents, nil)

	callID := "call-1"
	toolCalls := []sdk.ChatCompletionMessageToolCallChunk{
		{Index: 0, ID: &callID},
	}

	publisher.publishChatChunk("Hello", "thinking...", toolCalls)

	select {
	case event := <-chatEvents:
		chunkEvent, ok := event.(agentdomain.ChatChunkEvent)
		assert.True(t, ok)
		assert.Equal(t, "request-123", chunkEvent.RequestID)
		assert.Equal(t, "Hello", chunkEvent.Content)
		assert.Equal(t, "thinking...", chunkEvent.ReasoningContent)
		assert.True(t, chunkEvent.Delta)
		assert.Len(t, chunkEvent.ToolCalls, 1)
	default:
		t.Fatal("expected event to be published")
	}
}

func TestEventPublisher_PublishOptimizationStatus(t *testing.T) {
	chatEvents := make(chan agentdomain.ChatEvent, 1)
	publisher := newEventPublisher("request-123", chatEvents, nil)

	publisher.publishOptimizationStatus("Optimizing...", true, 10, 5)

	select {
	case event := <-chatEvents:
		optimizationEvent, ok := event.(agentdomain.OptimizationStatusEvent)
		assert.True(t, ok)
		assert.Equal(t, "request-123", optimizationEvent.RequestID)
		assert.Equal(t, "Optimizing...", optimizationEvent.Message)
		assert.True(t, optimizationEvent.IsActive)
		assert.Equal(t, 10, optimizationEvent.OriginalCount)
		assert.Equal(t, 5, optimizationEvent.OptimizedCount)
	default:
		t.Fatal("expected event to be published")
	}
}

func TestEventPublisher_PublishToolsQueued(t *testing.T) {
	chatEvents := make(chan agentdomain.ChatEvent, 10)
	publisher := newEventPublisher("request-123", chatEvents, nil)

	toolCalls := []sdk.ChatCompletionMessageToolCall{
		{ID: "call-1", Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Read", Arguments: "{}"}},
		{ID: "call-2", Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Write", Arguments: "{}"}},
	}

	publisher.publishToolsQueued(toolCalls)

	for i, tc := range toolCalls {
		select {
		case event := <-chatEvents:
			progressEvent, ok := event.(agentdomain.ToolExecutionProgressEvent)
			assert.True(t, ok, "expected ToolExecutionProgressEvent for tool %d", i)
			assert.Equal(t, "request-123", progressEvent.RequestID)
			assert.Equal(t, tc.ID, progressEvent.ToolCallID)
			assert.Equal(t, tc.Function.Name, progressEvent.ToolName)
			assert.Equal(t, "queued", progressEvent.Status)
		default:
			t.Fatalf("expected event to be published for tool %d", i)
		}
	}
}

func TestEventPublisher_PublishToolStatusChange(t *testing.T) {
	chatEvents := make(chan agentdomain.ChatEvent, 1)
	publisher := newEventPublisher("request-123", chatEvents, nil)

	publisher.publishToolStatusChange("call-1", "TestTool", "running", "Executing...", nil)

	select {
	case event := <-chatEvents:
		progressEvent, ok := event.(agentdomain.ToolExecutionProgressEvent)
		assert.True(t, ok)
		assert.Equal(t, "request-123", progressEvent.RequestID)
		assert.Equal(t, "call-1", progressEvent.ToolCallID)
		assert.Equal(t, "running", progressEvent.Status)
		assert.Equal(t, "Executing...", progressEvent.Message)
	default:
		t.Fatal("expected event to be published")
	}
}

// TestExecuteToolInternal_PublishesTerminalStatus guards the asymmetry that caused the
// per-tool ticker to keep counting on the approval path: executeToolInternal must publish a
// terminal "completed"/"failed" status itself (so the UI freezes the elapsed-time ticker),
// rather than relying on executeToolCallsParallel to publish it externally - the approval path
// calls executeToolInternal directly and bypasses that.
func TestExecuteToolInternal_PublishesTerminalStatus(t *testing.T) {
	tests := []struct {
		name           string
		success        bool
		expectedStatus string
	}{
		{name: "success publishes completed", success: true, expectedStatus: "completed"},
		{name: "failure publishes failed", success: false, expectedStatus: "failed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeToolService := &agentdomainmocks.FakeToolService{}
			fakeToolService.ExecuteToolReturns(&agentdomain.ToolExecutionResult{
				ToolName: "Read",
				Success:  tt.success,
			}, nil)

			fakeRepo := &convmocks.FakeConversationRepository{}
			fakeRepo.FormatToolResultForLLMReturns("formatted result")

			s := &Agent{
				toolService:      fakeToolService,
				conversationRepo: fakeRepo,
			}

			chatEvents := make(chan agentdomain.ChatEvent, 32)
			publisher := newEventPublisher("request-123", chatEvents, nil)

			tc := sdk.ChatCompletionMessageToolCall{
				ID:       "call-1",
				Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Read", Arguments: "{}"},
			}

			entry := s.executeToolInternal(context.Background(), tc, publisher, true, time.Now())
			require.NotNil(t, entry.ToolExecution)
			assert.Equal(t, tt.success, entry.ToolExecution.Success)

			var lastStatus string
		drain:
			for {
				select {
				case event := <-chatEvents:
					if progress, ok := event.(agentdomain.ToolExecutionProgressEvent); ok {
						lastStatus = progress.Status
					}
				default:
					break drain
				}
			}
			assert.Equal(t, tt.expectedStatus, lastStatus, "final tool status event should be terminal so the UI freezes the ticker")
		})
	}
}

// TestExecuteToolCallsParallel_NeverRequestsApproval pins that the no-approval
// route does not consult the approval policy or prompt. Approval
// is decided once, by states.EvaluatingToolsState, which never hands a batch
// that needs approval to this route.
func TestExecuteToolCallsParallel_NeverRequestsApproval(t *testing.T) {
	fakePolicy := &agentdomainmocks.FakeApprovalPolicy{}
	fakePolicy.ShouldRequireApprovalReturns(true)

	fakeToolService := &agentdomainmocks.FakeToolService{}
	fakeToolService.ExecuteToolReturns(&agentdomain.ToolExecutionResult{ToolName: "Write", Success: true}, nil)

	fakeRepo := &convmocks.FakeConversationRepository{}
	fakeRepo.FormatToolResultForLLMReturns("formatted result")

	s := &Agent{
		config:           &config.Config{Agent: config.AgentConfig{MaxConcurrentTools: 2}},
		toolService:      fakeToolService,
		conversationRepo: fakeRepo,
		approvalPolicy:   fakePolicy,
	}

	chatEvents := make(chan agentdomain.ChatEvent, 64)
	publisher := newEventPublisher("request-123", chatEvents, nil)

	tc := &sdk.ChatCompletionMessageToolCall{
		ID:       "call-1",
		Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Write", Arguments: "{}"},
	}

	results := s.executeToolCallsParallel(context.Background(), []*sdk.ChatCompletionMessageToolCall{tc}, publisher)

	require.Len(t, results, 1)
	require.NotNil(t, results[0].ToolExecution)
	assert.True(t, results[0].ToolExecution.Success)
	assert.False(t, results[0].ToolExecution.Rejected)
	assert.Equal(t, 0, fakePolicy.ShouldRequireApprovalCallCount(), "approval policy is EvaluatingToolsState's job")
	assert.Equal(t, 1, fakeToolService.ExecuteToolCallCount())

	for {
		select {
		case event := <-chatEvents:
			_, isApproval := event.(agentdomain.ToolApprovalRequestedEvent)
			assert.False(t, isApproval, "no approval prompt on the no-approval route")
		default:
			return
		}
	}
}

func TestAgentServiceImpl_CancelRequest_WithCancelChannel(t *testing.T) {
	agentService := &Agent{
		activeSessions: make(map[string]*sessionCancel),
	}

	_, cancel := context.WithCancel(context.Background())
	cancelChan := make(chan struct{})
	agentService.activeSessions["request-123"] = &sessionCancel{
		cancelCtx:  cancel,
		cancelChan: cancelChan,
	}

	err := agentService.CancelRequest("request-123")

	assert.NoError(t, err)

	select {
	case <-cancelChan:
	default:
		t.Fatal("expected cancel signal to be sent")
	}
}

func TestAgentServiceImpl_CancelRequest_WithBothContextAndChannel(t *testing.T) {
	agentService := &Agent{
		activeSessions: make(map[string]*sessionCancel),
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancelChan := make(chan struct{})
	agentService.activeSessions["request-123"] = &sessionCancel{
		cancelCtx:  cancel,
		cancelChan: cancelChan,
	}

	err := agentService.CancelRequest("request-123")

	assert.NoError(t, err)

	assert.Error(t, ctx.Err())

	select {
	case <-cancelChan:
	default:
		t.Fatal("expected cancel signal")
	}
}

// TestAgentServiceImpl_CancelRequest_IsIdempotent verifies that multiple
// Esc presses (or any repeated CancelRequest calls) are safe - no panic on
// double-close of the cancel channel, and every call returns nil.
func TestAgentServiceImpl_CancelRequest_IsIdempotent(t *testing.T) {
	agentService := &Agent{
		activeSessions: make(map[string]*sessionCancel),
	}

	_, cancel := context.WithCancel(context.Background())
	cancelChan := make(chan struct{})
	agentService.activeSessions["request-123"] = &sessionCancel{
		cancelCtx:  cancel,
		cancelChan: cancelChan,
	}

	for range 5 {
		assert.NoError(t, agentService.CancelRequest("request-123"))
	}

	select {
	case <-cancelChan:
	default:
		t.Fatal("expected cancel signal after repeated CancelRequest calls")
	}
}

// TestAgentServiceImpl_CancelRequest_CancelsSessionContext verifies that
// cancellation propagates through the session-level context so downstream
// tool execution and approval waits observe ctx.Done().
func TestAgentServiceImpl_CancelRequest_CancelsSessionContext(t *testing.T) {
	agentService := &Agent{
		activeSessions: make(map[string]*sessionCancel),
	}

	sessionCtx, cancel := context.WithCancel(context.Background())
	agentService.activeSessions["request-123"] = &sessionCancel{
		cancelCtx:  cancel,
		cancelChan: make(chan struct{}),
	}

	require.NoError(t, agentService.CancelRequest("request-123"))

	assert.Equal(t, context.Canceled, sessionCtx.Err())
}

// TestSessionCancel_OnlyClosesOnce verifies the sync.Once contract: the
// cancel channel is closed at most once, and the cancelCtx func is called
// at most once, even when Cancel is invoked many times concurrently.
func TestSessionCancel_OnlyClosesOnce(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancelCallCount := 0
	wrappedCancel := func() {
		cancelCallCount++
		cancel()
	}

	sc := &sessionCancel{
		cancelCtx:  wrappedCancel,
		cancelChan: make(chan struct{}),
	}

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sc.Cancel()
		}()
	}
	wg.Wait()

	assert.Equal(t, 1, cancelCallCount, "cancelCtx should be invoked exactly once")
	assert.Equal(t, context.Canceled, ctx.Err())

	select {
	case _, ok := <-sc.cancelChan:
		assert.False(t, ok, "cancelChan should be closed")
	default:
		t.Fatal("expected cancelChan to be closed")
	}
}

// TestAgentServiceImpl_BuildSystemPromptByteStableAcrossModeSwitch pins the
// KV-cache contract: message[0] must be byte-identical no matter which agent
// mode is live mid-session, even when per-mode adjustment instructions are
// configured. Mode-specific instructions ride the on_mode_change system
// reminder instead - see agent_mode_change_reminder_test.go.
func TestAgentServiceImpl_BuildSystemPromptByteStableAcrossModeSwitch(t *testing.T) {
	cfg := &config.Config{
		Prompts: config.PromptsConfig{
			Agent: config.PromptsAgentConfig{
				SystemPrompt:       "Default prompt",
				ModeAdjustmentPlan: "Plan adjustments",
				ModeAdjustmentAuto: "Auto adjustments",
			},
		},
	}

	fakeStateManager := statemanager.NewStore(false)
	fakeStateManager.SetAgentMode(agentdomain.AgentModeStandard)
	agentService := &Agent{config: cfg, stateManager: fakeStateManager}

	userMsg := []sdk.Message{{Role: sdk.User, Content: sdk.NewMessageContent("hi")}}
	before := agentService.addSystemPrompt(userMsg)
	require.Len(t, before, 2)

	for _, mode := range []agentdomain.AgentMode{agentdomain.AgentModePlan, agentdomain.AgentModeAutoAccept, agentdomain.AgentModeStandard} {
		fakeStateManager.SetAgentMode(mode)
		after := agentService.addSystemPrompt(userMsg)
		require.Len(t, after, 2)

		beforeContent, err := before[0].Content.AsMessageContent0()
		require.NoError(t, err)
		afterContent, err := after[0].Content.AsMessageContent0()
		require.NoError(t, err)
		require.Equal(t, beforeContent, afterContent, "message[0] must be byte-identical across a mode switch, even with mode adjustments configured")
	}
}

func TestAgentServiceImpl_AddSystemPrompt(t *testing.T) {
	cfg := &config.Config{
		Agent: config.AgentConfig{
			SystemPromptWithDefaults: true,
		},
		Prompts: config.PromptsConfig{
			Agent: config.PromptsAgentConfig{
				SystemPrompt: "You are a helpful assistant.",
			},
		},
		Tools: config.ToolsConfig{
			Sandbox: config.SandboxConfig{Filesystem: config.FilesystemPolicy{
				Allowed: sandboxdomain.Allow("/home/user"),
				Denied:  sandboxdomain.Deny("/etc"),
			}},
		},
	}

	agentService := &Agent{
		config: cfg,
	}

	inputMessages := []sdk.Message{
		{Role: sdk.User, Content: sdk.NewMessageContent("Hello")},
	}

	result := agentService.addSystemPrompt(inputMessages)

	assert.Len(t, result, 2)
	assert.Equal(t, sdk.System, result[0].Role)

	content, err := result[0].Content.AsMessageContent0()
	assert.NoError(t, err)
	assert.Contains(t, content, "You are a helpful assistant.")
	assert.Contains(t, content, "SANDBOX RESTRICTIONS:")
	assert.Contains(t, content, "/home/user")
	assert.Contains(t, content, "/etc")

	assert.Equal(t, sdk.User, result[1].Role)
}

func TestAgentServiceImpl_BuildSystemPrompt(t *testing.T) {
	cfg := &config.Config{
		Agent: config.AgentConfig{
			SystemPromptWithDefaults: true,
		},
		Prompts: config.PromptsConfig{
			Agent: config.PromptsAgentConfig{
				SystemPrompt: "You are a helpful assistant.",
			},
		},
		Tools: config.ToolsConfig{
			Sandbox: config.SandboxConfig{Filesystem: config.FilesystemPolicy{
				Allowed: sandboxdomain.Allow("/home/user"),
				Denied:  sandboxdomain.Deny("/etc"),
			}},
		},
	}

	agentService := &Agent{
		config: cfg,
	}

	prompt := agentService.BuildSystemPrompt()

	assert.Contains(t, prompt, "You are a helpful assistant.")
	assert.Contains(t, prompt, "SANDBOX RESTRICTIONS:")
	assert.NotContains(t, prompt, "Current date:", "the wire system message stays byte-stable")

	systemMsg := agentService.addSystemPrompt(nil)[0]
	content, err := systemMsg.Content.AsMessageContent0()
	assert.NoError(t, err)
	assert.Equal(t, prompt, content, "debug view and wire message[0] come from the same builder")

	tail, ok := agentService.VolatileTailText()
	assert.True(t, ok)
	assert.Contains(t, tail, "<system-reminder>")
	assert.Contains(t, tail, "Current date:")
}

func TestAgentServiceImpl_BuildSystemPrompt_EmptyPrompt(t *testing.T) {
	agentService := &Agent{
		config: &config.Config{
			Prompts: config.PromptsConfig{
				Agent: config.PromptsAgentConfig{SystemPrompt: ""},
			},
		},
	}

	assert.Equal(t, "", agentService.BuildSystemPrompt())
}

func TestAgentServiceImpl_AddSystemPrompt_EmptyPrompt(t *testing.T) {
	cfg := &config.Config{
		Prompts: config.PromptsConfig{
			Agent: config.PromptsAgentConfig{
				SystemPrompt: "",
			},
		},
	}

	agentService := &Agent{
		config: cfg,
	}

	inputMessages := []sdk.Message{
		{Role: sdk.User, Content: sdk.NewMessageContent("Hello")},
	}

	result := agentService.addSystemPrompt(inputMessages)

	assert.Len(t, result, 1)
	assert.Equal(t, sdk.User, result[0].Role)
}

func TestAgentServiceImpl_ConcurrentMetricsAccess(t *testing.T) {
	agentService := &Agent{
		metrics: make(map[string]*agentdomain.ChatMetrics),
	}

	var wg sync.WaitGroup
	numGoroutines := 100

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			agentService.metricsMux.Lock()
			agentService.metrics[string(rune('a'+id%26))] = &agentdomain.ChatMetrics{
				Duration: time.Duration(id) * time.Second,
			}
			agentService.metricsMux.Unlock()
		}(i)
	}

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = agentService.GetMetrics("a")
		}()
	}

	wg.Wait()
}

func TestAgentServiceImpl_ConcurrentToolCallsAccess(t *testing.T) {
	agentService := &Agent{
		toolCallsMap: make(map[int]*sdk.ChatCompletionMessageToolCall),
	}

	var wg sync.WaitGroup
	numGoroutines := 50

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			agentService.accumulateToolCalls([]sdk.ChatCompletionMessageToolCallChunk{
				makeToolCallChunk(id, "call-"+string(rune('a'+id%26)), "Read", `{}`),
			})
		}(i)
	}

	for i := 0; i < numGoroutines/10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			agentService.clearToolCallsMap()
		}()
	}

	wg.Wait()
}

// TestAgentServiceImpl_BatchDrainQueue_ClosesOrphanToolCalls guards against a
// message queued during tool execution plus Esc landing right after orphan
// tool_calls, which the gateway rejects with HTTP 400.
func TestAgentServiceImpl_BatchDrainQueue_ClosesOrphanToolCalls(t *testing.T) {
	toolCalls := []sdk.ChatCompletionMessageToolCall{
		{ID: "tc-a", Type: sdk.Function, Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Read"}},
		{ID: "tc-b", Type: sdk.Function, Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Read"}},
		{ID: "tc-c", Type: sdk.Function, Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Tree"}},
	}
	conversation := []sdk.Message{
		{Role: sdk.User, Content: sdk.NewMessageContent("read 3 files")},
		{Role: sdk.Assistant, Content: sdk.NewMessageContent("reading"), ToolCalls: &toolCalls},
	}

	queue := convinfra.NewMessageQueueService()
	_ = queue.Enqueue(context.Background(), sdk.Message{Role: sdk.User, Content: sdk.NewMessageContent("Hi")}, convdomain.QueueSourceComposer, "req-1")

	repo := &convmocks.FakeConversationRepository{}

	svc := &Agent{
		messageQueue:     queue,
		conversationRepo: repo,
	}

	eventCh := make(chan agentdomain.ChatEvent, 16)
	publisher := newEventPublisher("req-1", eventCh, nil)

	drained := svc.batchDrainQueue(context.Background(), &conversation, publisher)

	assert.Equal(t, 1, drained, "exactly one queued message should be drained")
	require.Len(t, conversation, 6, "conversation must be user, assistant, tool×3, user")

	assert.Equal(t, sdk.User, conversation[0].Role)
	assert.Equal(t, sdk.Assistant, conversation[1].Role)
	assert.Equal(t, sdk.Tool, conversation[2].Role)
	assert.Equal(t, sdk.Tool, conversation[3].Role)
	assert.Equal(t, sdk.Tool, conversation[4].Role)
	assert.Equal(t, sdk.User, conversation[5].Role, "queued user message must land AFTER synthetic tool responses")

	require.NotNil(t, conversation[2].ToolCallID)
	require.NotNil(t, conversation[3].ToolCallID)
	require.NotNil(t, conversation[4].ToolCallID)
	assert.Equal(t, "tc-a", *conversation[2].ToolCallID, "synthetics must preserve original tool_calls order")
	assert.Equal(t, "tc-b", *conversation[3].ToolCallID)
	assert.Equal(t, "tc-c", *conversation[4].ToolCallID)

	body, err := conversation[2].Content.AsMessageContent0()
	require.NoError(t, err)
	assert.Equal(t, convdomain.CancelledToolResponseContent, body)

	close(eventCh)
	var cancelled []agentdomain.ToolCancelledEvent
	var queued []agentdomain.MessageQueuedEvent
	for ev := range eventCh {
		switch e := ev.(type) {
		case agentdomain.ToolCancelledEvent:
			cancelled = append(cancelled, e)
		case agentdomain.MessageQueuedEvent:
			queued = append(queued, e)
		}
	}
	require.Len(t, cancelled, 3, "expected 3 ToolCancelledEvents")
	assert.Equal(t, "tc-a", cancelled[0].ToolCallID)
	assert.Equal(t, "Read", cancelled[0].ToolName)
	assert.Equal(t, "tc-c", cancelled[2].ToolCallID)
	assert.Equal(t, "Tree", cancelled[2].ToolName)
	assert.Len(t, queued, 1, "expected 1 MessageQueuedEvent for the drained user message")

	require.Equal(t, 4, repo.AddMessageCallCount(), "repo must record 3 synthetics + 1 queued message")
	assert.Equal(t, sdk.Tool, repo.AddMessageArgsForCall(0).Message.Role, "synthetics must be persisted before the queued user message so JSONL append order matches logical order")
	assert.Equal(t, sdk.Tool, repo.AddMessageArgsForCall(1).Message.Role)
	assert.Equal(t, sdk.Tool, repo.AddMessageArgsForCall(2).Message.Role)
	assert.Equal(t, sdk.User, repo.AddMessageArgsForCall(3).Message.Role)
}

func TestAgentServiceImpl_BatchDrainQueue_IdempotentOnRepairedConversation(t *testing.T) {
	idA := "tc-x"
	toolCalls := []sdk.ChatCompletionMessageToolCall{
		{ID: idA, Type: sdk.Function, Function: sdk.ChatCompletionMessageToolCallFunction{Name: "Read"}},
	}
	conversation := []sdk.Message{
		{Role: sdk.User, Content: sdk.NewMessageContent("u1")},
		{Role: sdk.Assistant, Content: sdk.NewMessageContent(""), ToolCalls: &toolCalls},
		{Role: sdk.Tool, Content: sdk.NewMessageContent(convdomain.CancelledToolResponseContent), ToolCallID: &idA},
	}

	queue := convinfra.NewMessageQueueService()
	_ = queue.Enqueue(context.Background(), sdk.Message{Role: sdk.User, Content: sdk.NewMessageContent("u2")}, convdomain.QueueSourceComposer, "req-x")

	repo := &convmocks.FakeConversationRepository{}
	svc := &Agent{
		messageQueue:     queue,
		conversationRepo: repo,
	}

	eventCh := make(chan agentdomain.ChatEvent, 8)
	publisher := newEventPublisher("req-x", eventCh, nil)

	drained := svc.batchDrainQueue(context.Background(), &conversation, publisher)
	assert.Equal(t, 1, drained)
	require.Len(t, conversation, 4, "no new synthetics should be inserted")

	close(eventCh)
	var cancelled int
	for ev := range eventCh {
		if _, ok := ev.(agentdomain.ToolCancelledEvent); ok {
			cancelled++
		}
	}
	assert.Equal(t, 0, cancelled, "validator must be a no-op on already-repaired conversation")
}

func TestExecuteToolInternal_EscalationGateFollowsApprover(t *testing.T) {
	tests := []struct {
		name     string
		ctx      context.Context
		wantGate bool
	}{
		{name: "serve worker relaying approvals", ctx: agentdomain.WithSandboxApprovalAvailable(context.Background(), true), wantGate: true},
		{name: "plain headless run", ctx: context.Background(), wantGate: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeToolService := &agentdomainmocks.FakeToolService{}
			fakeToolService.ExecuteToolReturns(&agentdomain.ToolExecutionResult{ToolName: tools.ToolRequestApproval, Success: true}, nil)
			fakeRepo := &convmocks.FakeConversationRepository{}
			fakeRepo.FormatToolResultForLLMReturns("formatted result")
			s := &Agent{toolService: fakeToolService, conversationRepo: fakeRepo}
			publisher := newEventPublisher("request-123", make(chan agentdomain.ChatEvent, 32), nil)
			tc := sdk.ChatCompletionMessageToolCall{
				ID:       "call-1",
				Function: sdk.ChatCompletionMessageToolCallFunction{Name: tools.ToolRequestApproval, Arguments: "{}"},
			}

			s.executeToolInternal(tt.ctx, tc, publisher, true, time.Now())

			require.Equal(t, 1, fakeToolService.ExecuteToolCallCount())
			execCtx, _ := fakeToolService.ExecuteToolArgsForCall(0)
			assert.Equal(t, tt.wantGate, agentdomain.GetApprovalEscalation(execCtx) != nil)
		})
	}
}

func TestRecordTodosStampsAgainstTheSessionsList(t *testing.T) {
	store := statemanager.NewStore(false)
	agentService := &Agent{stateManager: store}

	started := agentService.recordTodos([]agentdomain.TodoItem{{ID: "1", Content: "stabilise", Status: "in_progress"}})
	require.NotNil(t, started[0].StartedAt)
	assert.Equal(t, started, store.GetTodos())

	forged := time.Now().Add(-time.Hour)
	done := agentService.recordTodos([]agentdomain.TodoItem{{ID: "1", Content: "stabilise", Status: "completed", StartedAt: &forged, ElapsedMs: 3_600_000}})
	assert.Nil(t, done[0].StartedAt)
	require.NotNil(t, done[0].CompletedAt)
	assert.Less(t, done[0].ElapsedMs, int64(60_000), "the time comes from the session, not from the call")
	assert.Equal(t, done, store.GetTodos())
}

func TestPauseAndResumeTodosKeepTheSessionsList(t *testing.T) {
	store := statemanager.NewStore(false)
	agentService := &Agent{stateManager: store}
	agentService.recordTodos([]agentdomain.TodoItem{{ID: "1", Content: "stabilise", Status: "in_progress"}})

	paused, changed := agentService.pauseTodos(time.Now())
	require.True(t, changed)
	assert.Nil(t, paused[0].StartedAt)
	assert.Equal(t, paused, store.GetTodos())

	resumed, changed := agentService.resumeTodos(time.Now())
	require.True(t, changed)
	require.NotNil(t, resumed[0].StartedAt)
	assert.Equal(t, resumed, store.GetTodos())

	_, changed = (&Agent{}).pauseTodos(time.Now())
	assert.False(t, changed, "no store, nothing to pause")
	_, changed = (*Agent)(nil).pauseTodos(time.Now())
	assert.False(t, changed, "a run without a service, as the tests build it, has nothing to pause")
}

func TestRecordTodosWithoutAStoreStillStamps(t *testing.T) {
	stamped := (&Agent{}).recordTodos([]agentdomain.TodoItem{{ID: "1", Content: "grade", Status: "in_progress"}})
	require.NotNil(t, stamped[0].StartedAt)
}
