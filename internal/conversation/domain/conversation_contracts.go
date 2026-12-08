// Conversation storage, session stats, chat events, and message-queue contracts.

package domain

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	sdk "github.com/inference-gateway/sdk"

	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

// ErrConversationNotFound is returned by conversation storage when a requested
// conversation ID does not exist. Callers use errors.Is to tell an expected miss
// (e.g. the first use of a caller-chosen --session-id, before anything is saved)
// apart from a real load failure such as a corrupt file or an unreachable store.
var ErrConversationNotFound = errors.New("conversation not found")

// ConversationEntry is a conversation message with its metadata: the model,
// time, visibility, images and reasoning, its tool execution and approval
// state, and its plan mode state.
type ConversationEntry struct {
	Message          sdk.Message                   `json:"message"`
	Model            string                        `json:"model,omitempty"`
	Time             time.Time                     `json:"time"`
	Hidden           bool                          `json:"hidden,omitempty"`
	Images           []agentdomain.ImageAttachment `json:"images,omitempty"`
	ReasoningContent string                        `json:"reasoning_content,omitempty"`

	ToolExecution      *agentdomain.ToolExecutionResult   `json:"tool_execution,omitempty"`
	PendingToolCall    *sdk.ChatCompletionMessageToolCall `json:"pending_tool_call,omitempty"`
	ToolApprovalStatus ToolApprovalStatus                 `json:"tool_approval_status,omitempty"`

	Rejected           bool               `json:"rejected,omitempty"`
	IsPlan             bool               `json:"is_plan,omitempty"`
	PlanApprovalStatus PlanApprovalStatus `json:"plan_approval_status,omitempty"`
}

// ToolResultOutput extracts the human-facing output of a tool result: combined
// stdout/stderr for Bash, formatForLLM otherwise, or the marshaled data when
// formatForLLM is nil.
func ToolResultOutput(result *agentdomain.ToolExecutionResult, formatForLLM func(*agentdomain.ToolExecutionResult) string) string {
	if bash, ok := result.Data.(*agentdomain.BashToolResult); ok {
		return bash.Output
	}
	if formatForLLM != nil {
		return formatForLLM(result)
	}
	data, err := json.Marshal(result.Data)
	if err != nil {
		return ""
	}
	return string(data)
}

// NewToolCallEntries builds the assistant tool_call entry and its paired tool
// result entry for a single directly-executed tool call, as persisted by the
// TUI direct-exec path and the browser extension bridge. content is what the
// LLM sees as the tool result on later turns.
func NewToolCallEntries(toolCall sdk.ChatCompletionMessageToolCall, result *agentdomain.ToolExecutionResult, content string, now time.Time) (ConversationEntry, ConversationEntry) {
	toolCalls := []sdk.ChatCompletionMessageToolCall{toolCall}
	assistantEntry := ConversationEntry{
		Message: sdk.Message{Role: sdk.Assistant, Content: sdk.NewMessageContent(""), ToolCalls: &toolCalls},
		Time:    now,
	}
	toolEntry := ConversationEntry{
		Message:       sdk.Message{Role: sdk.Tool, Content: sdk.NewMessageContent(content), ToolCallID: &toolCall.ID},
		ToolExecution: result,
		Time:          now,
	}
	return assistantEntry, toolEntry
}

// PlanApprovalStatus represents the approval status of a plan
type PlanApprovalStatus int

const (
	PlanApprovalPending PlanApprovalStatus = iota
	PlanApprovalAccepted
	PlanApprovalRejected
)

// ToolApprovalStatus represents the approval status of a tool
type ToolApprovalStatus int

const (
	ToolApprovalPending ToolApprovalStatus = iota
	ToolApprovalApproved
	ToolApprovalRejected
)

// ExportFormat defines the format for exporting conversations
type ExportFormat string

const (
	ExportMarkdown ExportFormat = "markdown"
	ExportJSON     ExportFormat = "json"
	ExportText     ExportFormat = "text"
)

// SessionTokenStats tracks accumulated token usage across a session
type SessionTokenStats struct {
	TotalInputTokens      int `json:"total_input_tokens"`
	TotalOutputTokens     int `json:"total_output_tokens"`
	TotalTokens           int `json:"total_tokens"`
	RequestCount          int `json:"request_count"`
	LastInputTokens       int `json:"last_input_tokens"`
	TotalCachedTokens     int `json:"total_cached_tokens"`
	TotalCacheWriteTokens int `json:"total_cache_write_tokens"`
}

// ConversationRepository is the composed interface for all conversation storage
// and retrieval operations. New code should depend on the narrower sub-interfaces above.
type ConversationRepository interface {
	AddMessage(msg ConversationEntry) error
	GetMessages() []ConversationEntry
	Clear() error
	ClearExceptFirstUserMessage() error
	GetMessageCount() int
	UpdateLastMessage(content string) error
	UpdateLastMessageToolCalls(toolCalls *[]sdk.ChatCompletionMessageToolCall) error
	DeleteMessagesAfterIndex(index int) error
	RewindToPrompt(prompt PromptRef) error

	AddTokenUsage(model string, inputTokens, outputTokens, totalTokens, cachedTokens, cacheWriteTokens int) error
	AddCachedTokens(tokens int)
	GetSessionTokens() SessionTokenStats
	GetSessionCostStats() SessionCostStats
	SetSessionStats(tokenStats SessionTokenStats, costStats SessionCostStats)
	StartWorking()
	StopWorking()
	GetActiveDuration() time.Duration

	FormatToolResultForLLM(result *agentdomain.ToolExecutionResult) string
	FormatToolResultForUI(result *agentdomain.ToolExecutionResult, terminalWidth int) string
	FormatToolResultExpanded(result *agentdomain.ToolExecutionResult, terminalWidth int) string

	RemovePendingToolCallByID(toolCallID string)

	StartNewConversation(title string) error
	LoadConversation(ctx context.Context, conversationID string) error
	GetCurrentConversationTitle() string
	GetCurrentConversationID() string

	Export(format ExportFormat) ([]byte, error)
}

// PersistentConversationRepository is the storage-backed side of a
// conversation: list, load, save, delete and re-point at stored conversations.
// The in-memory repository does not implement it, so callers type-assert a
// ConversationRepository to find out whether persistence is available.
type PersistentConversationRepository interface {
	ListSavedConversations(ctx context.Context, limit, offset int) ([]ConversationSummary, error)
	LoadConversation(ctx context.Context, conversationID string) error
	GetCurrentConversationMetadata() ConversationMetadata
	SaveConversation(ctx context.Context) error
	StartNewConversation(title string) error
	GetCurrentConversationID() string
	SetConversationID(id string)
	SetConversationTitle(title string)
	SetAutoSave(enabled bool)
	DeleteSavedConversation(ctx context.Context, conversationID string) error
}

// ConversationOptimizer optimizes conversation history to reduce token usage
type ConversationOptimizer interface {
	OptimizeMessages(messages []sdk.Message, model string, force bool) []sdk.Message
}

// ModelService handles model selection and information
type ModelService interface {
	ListModels(ctx context.Context) ([]string, error)
	SelectModel(modelID string) error
	GetCurrentModel() string
	IsModelAvailable(modelID string) bool
	ValidateModel(modelID string) error
}

// MessageQueue is the message queue port. The in-memory adapter is the
// process-local default, the durable adapters (sqlite, postgres, redis) keep
// the queue across restarts and may share one queue with other infer
// processes.
type MessageQueue interface {
	// Enqueue appends a message to the tail of the queue, tagged with where
	// it came from.
	Enqueue(ctx context.Context, message sdk.Message, source QueuedMessageSource, requestID string) error

	// Drain atomically removes and returns every queued message, oldest
	// first. On a shared backend two processes never receive the same message.
	Drain(ctx context.Context) ([]QueuedMessage, error)

	// Dequeue removes and returns the head message, or returns nil when the
	// queue is empty.
	Dequeue(ctx context.Context) (*QueuedMessage, error)

	// Clear removes all messages from the queue.
	Clear(ctx context.Context) error

	// Size returns the number of messages in the queue. Render-path read: a
	// durable backend answers from its local snapshot without a round trip.
	Size() int

	// IsEmpty returns true when the queue holds no messages. Render-path read.
	IsEmpty() bool

	// GetAll returns a copy of the queued messages, oldest first, without
	// removing them. Render-path read.
	GetAll() []QueuedMessage

	// BackendName names the active backend ("memory", "sqlite", "postgres",
	// "redis") for the status bar indicator.
	BackendName() string

	// Unreachable reports whether the backend failed its latest operation. A
	// render-path read over the persisted failure state, never a live probe.
	Unreachable() bool
}

// LoggedProblem is one warning or error the session's process logged. Detail
// is the error behind it, empty when the message says it all.
type LoggedProblem struct {
	Time           time.Time
	Severity       string
	Message        string
	Detail         string
	ConversationID string
}

// ProblemLog reads back the warnings and errors logged from a moment on, so a
// next-step suggestion can take what went wrong into account.
type ProblemLog interface {
	ProblemsSince(moment time.Time) []LoggedProblem
}
