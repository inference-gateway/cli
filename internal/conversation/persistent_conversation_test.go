package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"

	storagemocks "github.com/inference-gateway/cli/tests/mocks/storage"

	sdk "github.com/inference-gateway/sdk"

	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	computerdomain "github.com/inference-gateway/cli/internal/computer/domain"
	convdomain "github.com/inference-gateway/cli/internal/conversation/domain"
	constants "github.com/inference-gateway/cli/internal/platform/constants"
	storage "github.com/inference-gateway/cli/internal/platform/storage"
	scheddomain "github.com/inference-gateway/cli/internal/scheduler/domain"
)

func setupTestRepository(t *testing.T) (*PersistentConversationRepository, func()) {
	config := storage.SQLiteConfig{
		Path: ":memory:",
	}

	storageBackend, err := storage.NewSQLiteStorage(config)
	require.NoError(t, err)

	repo := NewPersistentConversationRepository(nil, nil, storageBackend)

	cleanup := func() {
		_ = repo.Close()
		_ = storageBackend.Close()
	}

	return repo, cleanup
}

func TestGenerateTitleFromMessage(t *testing.T) {
	testCases := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "Empty message",
			input:    "",
			expected: "New Conversation",
		},
		{
			name:     "Short message",
			input:    "Hello world",
			expected: "Hello world",
		},
		{
			name:     "10 word message",
			input:    "This is a test message with exactly ten words here",
			expected: "This is a test message with exactly ten words here",
		},
		{
			name:     "Long message gets truncated to 10 words",
			input:    "This is a very long message that contains more than ten words so it should be truncated",
			expected: "This is a very long message that contains more than",
		},
		{
			name:     "Message with extra spaces",
			input:    "   Hello    world   with    spaces   ",
			expected: "Hello world with spaces",
		},
		{
			name:     "Very long single word",
			input:    "ThisIsAVeryLongSingleWordThatExceedsTheCharacterLimitAndShouldBeTruncatedWithEllipsis1234567890",
			expected: "ThisIsAVeryLongSingleWordThatExceedsTheCharacterLimitAndShouldBeTruncatedWith...",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			result := convdomain.CreateTitleFromMessage(tc.input)
			assert.Equal(t, tc.expected, result)
		})
	}
}

func TestPersistentConversationRepository_BasicOperations(t *testing.T) {
	repo, cleanup := setupTestRepository(t)
	defer cleanup()

	ctx := context.Background()

	t.Run("Start New Conversation", func(t *testing.T) {
		err := repo.StartNewConversation("Test Conversation")
		assert.NoError(t, err)

		conversationID := repo.GetCurrentConversationID()
		assert.NotEmpty(t, conversationID)

		metadata := repo.GetCurrentConversationMetadata()
		assert.Equal(t, "Test Conversation", metadata.Title)
		assert.Equal(t, conversationID, metadata.ID)
		assert.Equal(t, 0, metadata.MessageCount)
	})

	t.Run("Add Messages and Auto Save", func(t *testing.T) {
		repo.SetAutoSave(false)

		entry := convdomain.ConversationEntry{
			Message: sdk.Message{
				Role:    sdk.User,
				Content: sdk.NewMessageContent("Hello, test!"),
			},
			Time:  time.Now(),
			Model: "claude-4",
		}

		err := repo.AddMessage(entry)
		assert.NoError(t, err)

		assert.Equal(t, 1, repo.GetMessageCount())
	})

	t.Run("Save and Load Conversation", func(t *testing.T) {
		conversationID := repo.GetCurrentConversationID()

		entry := convdomain.ConversationEntry{
			Message: sdk.Message{
				Role:    sdk.Assistant,
				Content: sdk.NewMessageContent("Hello! How can I help you?"),
			},
			Time:  time.Now(),
			Model: "claude-4",
		}

		err := repo.AddMessage(entry)
		assert.NoError(t, err)

		err = repo.SaveConversation(ctx)
		assert.NoError(t, err)

		err = repo.Clear()
		assert.NoError(t, err)
		assert.Equal(t, 0, repo.GetMessageCount())

		err = repo.LoadConversation(ctx, conversationID)
		assert.NoError(t, err)

		assert.Equal(t, 2, repo.GetMessageCount())
		assert.Equal(t, conversationID, repo.GetCurrentConversationID())

		messages := repo.GetMessages()
		assert.Len(t, messages, 2)
		loadedContent0, _ := messages[0].Message.Content.AsMessageContent0()
		assert.Equal(t, "Hello, test!", loadedContent0)
		loadedContent1, _ := messages[1].Message.Content.AsMessageContent0()
		assert.Equal(t, "Hello! How can I help you?", loadedContent1)
	})
}

func TestPersistentConversationRepository_AutoSaveTitle(t *testing.T) {
	repo, cleanup := setupTestRepository(t)
	defer cleanup()

	t.Run("Auto-save with user message creates title from content", func(t *testing.T) {
		repo.SetAutoSave(true)

		entry := convdomain.ConversationEntry{
			Message: sdk.Message{
				Role:    sdk.User,
				Content: sdk.NewMessageContent("How do I implement a binary search tree in Go?"),
			},
			Time:  time.Now(),
			Model: "claude-4",
		}
		err := repo.AddMessage(entry)
		assert.NoError(t, err)

		time.Sleep(constants.TestSleepDelay)

		metadata := repo.GetCurrentConversationMetadata()
		assert.Equal(t, "How do I implement a binary search tree in Go?", metadata.Title)
	})
}

func TestPersistentConversationRepository_TitleWithPreassignedSessionID(t *testing.T) {
	repo, cleanup := setupTestRepository(t)
	defer cleanup()

	repo.SetAutoSave(true)
	repo.SetConversationID("channel-session-1")

	err := repo.AddMessage(convdomain.ConversationEntry{
		Message: sdk.Message{
			Role:    sdk.User,
			Content: sdk.NewMessageContent("Hi can you read a file?"),
		},
		Time: time.Now(),
	})
	assert.NoError(t, err)

	metadata := repo.GetCurrentConversationMetadata()
	assert.Equal(t, "Hi can you read a file?", metadata.Title)
}

func TestPersistentConversationRepository_PreassignedSessionRecordsItsOrigin(t *testing.T) {
	tests := []struct {
		name   string
		origin convdomain.Origin
		want   convdomain.Origin
	}{
		{
			name:   "subagent",
			origin: convdomain.Origin{ParentSessionID: "parent-1", InvokedBy: scheddomain.SubagentInvokedByAgent, Label: "survey"},
			want:   convdomain.Origin{ParentSessionID: "parent-1", InvokedBy: scheddomain.SubagentInvokedByAgent, Label: "survey"},
		},
		{
			name:   "agent messaged by another agent",
			origin: convdomain.Origin{InvokedBy: scheddomain.SubagentInvokedByAgent, Agent: "tester", Label: "tester", SentBy: "sender-1"},
			want:   convdomain.Origin{InvokedBy: scheddomain.SubagentInvokedByAgent, Agent: "tester", Label: "tester", SentBy: "sender-1"},
		},
		{
			name: "human",
			want: convdomain.Origin{InvokedBy: "human"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, err := storage.NewJsonlStorage(storage.JsonlStorageConfig{Path: t.TempDir()})
			require.NoError(t, err)
			repo := NewPersistentConversationRepository(nil, nil, store)
			defer func() { _ = repo.Close() }()

			repo.SetOrigin(tt.origin)
			repo.SetAutoSave(true)
			repo.SetConversationID("session-1")
			require.NoError(t, repo.AddMessage(convdomain.ConversationEntry{
				Message: sdk.Message{Role: sdk.User, Content: sdk.NewMessageContent("Map the CLI")},
				Time:    time.Now(),
			}))

			require.NoError(t, repo.LoadConversation(t.Context(), "session-1"))
			assert.Equal(t, tt.want, repo.GetCurrentConversationMetadata().Origin)

			summaries, err := store.ListConversations(t.Context(), "", 10, 0)
			require.NoError(t, err)
			require.Len(t, summaries, 1)
			assert.Equal(t, tt.want, summaries[0].Origin, "the listing carries the whole origin")
		})
	}
}

func TestPersistentConversationRepository_HiddenMessagesDoNotSeedTitles(t *testing.T) {
	hiddenReminder := func() convdomain.ConversationEntry {
		return convdomain.ConversationEntry{
			Message: sdk.Message{
				Role:    sdk.User,
				Content: sdk.NewMessageContent("<system-reminder>\nThe persistent memory index (MEMORY.md) is already injected into your context.\n</system-reminder>"),
			},
			Time:   time.Now(),
			Hidden: true,
		}
	}

	newRepo := func(t *testing.T) *PersistentConversationRepository {
		t.Helper()
		repo, cleanup := setupTestRepository(t)
		t.Cleanup(cleanup)
		repo.SetAutoSave(true)
		return repo
	}

	t.Run("hidden first message keeps the default title", func(t *testing.T) {
		repo := newRepo(t)

		require.NoError(t, repo.AddMessage(hiddenReminder()))

		assert.Equal(t, "New Conversation", repo.GetCurrentConversationTitle())
	})

	t.Run("hidden message keeps the title of a pre-assigned session", func(t *testing.T) {
		repo := newRepo(t)
		repo.SetConversationID("channel-session-1")

		require.NoError(t, repo.AddMessage(hiddenReminder()))

		assert.Equal(t, "New Conversation", repo.GetCurrentConversationTitle())
	})

	t.Run("first visible user message titles the conversation", func(t *testing.T) {
		repo := newRepo(t)

		require.NoError(t, repo.AddMessage(hiddenReminder()))
		require.NoError(t, repo.AddMessage(convdomain.ConversationEntry{
			Message: sdk.Message{Role: sdk.User, Content: sdk.NewMessageContent("Hi can you read a file?")},
			Time:    time.Now(),
		}))

		assert.Equal(t, "Hi can you read a file?", repo.GetCurrentConversationTitle())
	})
}

func TestPersistentConversationRepository_ConversationManagement(t *testing.T) {
	mockStorage := &storagemocks.FakeConversationStorage{}
	var formatterService ToolFormatter
	repo := NewPersistentConversationRepository(formatterService, nil, mockStorage)

	ctx := context.Background()

	t.Run("List Saved Conversations", func(t *testing.T) {
		expectedConversations := []convdomain.ConversationSummary{
			{ID: "conv1", Title: "Test Conversation", MessageCount: 1},
			{ID: "conv2", Title: "Another Test", MessageCount: 1},
		}
		mockStorage.ListConversationsReturns(expectedConversations, nil)

		conversations, err := repo.ListSavedConversations(ctx, 10, 0)
		assert.NoError(t, err)
		assert.GreaterOrEqual(t, len(conversations), 2)

		titles := make([]string, len(conversations))
		for i, conv := range conversations {
			titles[i] = conv.Title
		}
		assert.Contains(t, titles, "Test Conversation")
		assert.Contains(t, titles, "Another Test")

		assert.Equal(t, 1, mockStorage.ListConversationsCallCount())
		ctxArg, _, limitArg, offsetArg := mockStorage.ListConversationsArgsForCall(0)
		assert.Equal(t, ctx, ctxArg)
		assert.Equal(t, 10, limitArg)
		assert.Equal(t, 0, offsetArg)
	})

	t.Run("Update Conversation Title and Tags", func(t *testing.T) {
		conversationID := "test-conv-id"

		err := repo.StartNewConversation("Original Title")
		require.NoError(t, err)
		repo.conversationID = conversationID

		mockStorage.SaveConversationReturns(nil)

		repo.SetConversationTitle("Updated Title")
		repo.SetConversationTags([]string{"test", "updated"})

		metadata := repo.GetCurrentConversationMetadata()
		assert.Equal(t, "Updated Title", metadata.Title)
		assert.Equal(t, []string{"test", "updated"}, metadata.Tags)

		err = repo.SaveConversation(ctx)
		assert.NoError(t, err)

		assert.Equal(t, 1, mockStorage.SaveConversationCallCount())
		_, idArg, _, metadataArg := mockStorage.SaveConversationArgsForCall(0)
		assert.Equal(t, conversationID, idArg)
		assert.Equal(t, "Updated Title", metadataArg.Title)
		assert.Equal(t, []string{"test", "updated"}, metadataArg.Tags)
	})

	t.Run("Delete Saved Conversation", func(t *testing.T) {
		conversationID := "test-conv-id"

		mockStorage.DeleteConversationReturns(nil)
		mockStorage.LoadConversationReturns(nil, convdomain.ConversationMetadata{}, fmt.Errorf("conversation not found"))

		err := repo.DeleteSavedConversation(ctx, conversationID)
		assert.NoError(t, err)

		assert.Equal(t, 1, mockStorage.DeleteConversationCallCount())
		ctxArg, idArg := mockStorage.DeleteConversationArgsForCall(0)
		assert.Equal(t, ctx, ctxArg)
		assert.Equal(t, conversationID, idArg)

		err = repo.LoadConversation(ctx, conversationID)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "conversation not found")
	})
}

func TestPersistentConversationRepository_TokenTracking(t *testing.T) {
	repo, cleanup := setupTestRepository(t)
	defer cleanup()

	err := repo.StartNewConversation("Token Test")
	require.NoError(t, err)

	t.Run("Token Usage Tracking", func(t *testing.T) {
		err := repo.AddTokenUsage("test-model", 50, 75, 125, 0, 0)
		assert.NoError(t, err)

		stats := repo.GetSessionTokens()
		assert.Equal(t, 50, stats.TotalInputTokens)
		assert.Equal(t, 75, stats.TotalOutputTokens)
		assert.Equal(t, 125, stats.TotalTokens)
		assert.Equal(t, 1, stats.RequestCount)

		err = repo.AddTokenUsage("test-model", 30, 45, 75, 0, 0)
		assert.NoError(t, err)

		stats = repo.GetSessionTokens()
		assert.Equal(t, 80, stats.TotalInputTokens)
		assert.Equal(t, 120, stats.TotalOutputTokens)
		assert.Equal(t, 200, stats.TotalTokens)
		assert.Equal(t, 2, stats.RequestCount)

		assert.NoError(t, repo.AddTokenUsage("test-model", 0, 0, 0, 60, 0))

		stats = repo.GetSessionTokens()
		assert.Equal(t, 60, stats.TotalCachedTokens)

		metadata := repo.GetCurrentConversationMetadata()
		assert.Equal(t, stats, metadata.TokenStats)
	})
}

func TestPersistentConversationRepository_AutoSave(t *testing.T) {
	repo, cleanup := setupTestRepository(t)
	defer cleanup()

	ctx := context.Background()

	t.Run("Auto Save Functionality", func(t *testing.T) {
		repo.SetAutoSave(true)
		err := repo.StartNewConversation("Auto Save Test")
		assert.NoError(t, err)

		conversationID := repo.GetCurrentConversationID()

		entry := convdomain.ConversationEntry{
			Message: sdk.Message{
				Role:    sdk.User,
				Content: sdk.NewMessageContent("Auto save message"),
			},
			Time:  time.Now(),
			Model: "claude-4",
		}

		err = repo.AddMessage(entry)
		assert.NoError(t, err)

		time.Sleep(constants.TestSleepDelay)

		err = repo.Clear()
		assert.NoError(t, err)

		err = repo.LoadConversation(ctx, conversationID)
		assert.NoError(t, err)

		messages := repo.GetMessages()
		assert.Len(t, messages, 1)
		loadedContent, _ := messages[0].Message.Content.AsMessageContent0()
		assert.Equal(t, "Auto save message", loadedContent)
	})

	t.Run("Auto Start New Conversation", func(t *testing.T) {
		newRepo, cleanup := setupTestRepository(t)
		defer cleanup()

		newRepo.SetAutoSave(true)

		assert.Empty(t, newRepo.GetCurrentConversationID())

		entry := convdomain.ConversationEntry{
			Message: sdk.Message{
				Role:    sdk.User,
				Content: sdk.NewMessageContent("First message that should auto-start conversation"),
			},
			Time:  time.Now(),
			Model: "claude-4",
		}

		err := newRepo.AddMessage(entry)
		assert.NoError(t, err)

		conversationID := newRepo.GetCurrentConversationID()
		assert.NotEmpty(t, conversationID)

		metadata := newRepo.GetCurrentConversationMetadata()
		assert.Equal(t, "First message that should auto-start conversation", metadata.Title)

		messageCount := newRepo.GetMessageCount()
		assert.Equal(t, 1, messageCount, "Message should be added to in-memory store")

		time.Sleep(constants.TestSleepDelay)

		err = newRepo.Clear()
		assert.NoError(t, err)

		err = newRepo.LoadConversation(ctx, conversationID)
		assert.NoError(t, err)

		messages := newRepo.GetMessages()
		assert.Len(t, messages, 1)
		loadedContent, _ := messages[0].Message.Content.AsMessageContent0()
		assert.Equal(t, "First message that should auto-start conversation", loadedContent)
	})
}

func TestPersistentConversationRepository_ErrorCases(t *testing.T) {
	repo, cleanup := setupTestRepository(t)
	defer cleanup()

	ctx := context.Background()

	t.Run("Load Non-existent Conversation", func(t *testing.T) {
		err := repo.LoadConversation(ctx, "non-existent-id")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "failed to load conversation")
	})

	t.Run("Save Without Active Conversation", func(t *testing.T) {
		err := repo.Clear()
		assert.NoError(t, err)

		err = repo.SaveConversation(ctx)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "no active conversation to save")
	})
}

func TestPersistentConversationRepository_StoresToolImagesWithoutTheirBytes(t *testing.T) {
	repo, cleanup := setupTestRepository(t)
	defer cleanup()
	ctx := t.Context()

	require.NoError(t, repo.StartNewConversation("Screenshots"))
	repo.SetAutoSave(false)
	screenshot := &agentdomain.ToolExecutionResult{
		ToolName: "Computer",
		Success:  true,
		Data:     &computerdomain.Observation{Message: "captured", Image: &computerdomain.Image{Data: "AAAA", MimeType: "image/jpeg", Path: "/shots/1.jpg"}},
		Images:   []agentdomain.ImageAttachment{{Data: "AAAA", MimeType: "image/jpeg", DisplayName: "computer-screenshot"}},
	}
	require.NoError(t, repo.AddMessage(convdomain.ConversationEntry{
		Message:       sdk.Message{Role: sdk.Tool, Content: sdk.NewMessageContent("captured")},
		Time:          time.Now(),
		ToolExecution: screenshot,
	}))
	require.NoError(t, repo.SaveConversation(ctx))

	assert.Equal(t, "AAAA", screenshot.Images[0].Data, "the running turn still reads the bytes")

	conversationID := repo.GetCurrentConversationID()
	require.NoError(t, repo.LoadConversation(ctx, conversationID))
	stored := repo.GetMessages()
	require.Len(t, stored, 1)
	record, err := json.Marshal(stored[0].ToolExecution)
	require.NoError(t, err)
	assert.NotContains(t, string(record), "AAAA")
	assert.Contains(t, string(record), "/shots/1.jpg")
	assert.Contains(t, string(record), `"mime_type":"image/jpeg"`)
}

func TestPersistentConversationRepository_StartNewConversationKeepsMessagesWhenTheSaveFails(t *testing.T) {
	mockStorage := &storagemocks.FakeConversationStorage{}
	repo := NewPersistentConversationRepository(nil, nil, mockStorage)
	repo.SetConversationID("conv-1")
	require.NoError(t, repo.AddMessage(convdomain.ConversationEntry{
		Message: sdk.Message{Role: sdk.User, Content: sdk.NewMessageContent("keep me")},
		Time:    time.Now(),
	}))
	mockStorage.SaveConversationReturns(fmt.Errorf("disk full"))

	err := repo.StartNewConversation("New Conversation")

	require.ErrorContains(t, err, "disk full")
	assert.Equal(t, 1, repo.GetMessageCount())
	assert.Equal(t, "conv-1", repo.GetCurrentConversationID())
}
