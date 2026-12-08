package conversation

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	uuid "github.com/google/uuid"

	sdk "github.com/inference-gateway/sdk"

	convdomain "github.com/inference-gateway/cli/internal/conversation/domain"
	logger "github.com/inference-gateway/cli/internal/platform/logger"
	storage "github.com/inference-gateway/cli/internal/platform/storage"
	projects "github.com/inference-gateway/cli/internal/projects"
	a2adomain "github.com/inference-gateway/cli/internal/protocols/a2a/domain"
)

// PersistentConversationRepository wraps the InMemoryConversationRepository
// and adds persistence capabilities using a storage backend. Every session it
// starts records the origin set through SetOrigin.
type PersistentConversationRepository struct {
	*InMemoryConversationRepository
	storage        storage.ConversationStorage
	conversationID string
	metadata       convdomain.ConversationMetadata
	metadataMutex  sync.RWMutex
	autoSave       bool
	titleGenerator *ConversationTitleGenerator
	autoSaveMutex  sync.Mutex
	taskTracker    a2adomain.Clearer
	origin         convdomain.Origin
}

// NewPersistentConversationRepository creates a new persistent conversation repository
func NewPersistentConversationRepository(formatterService ToolFormatter, pricingService convdomain.PricingService, storageBackend storage.ConversationStorage) *PersistentConversationRepository {
	inMemory := NewInMemoryConversationRepository(formatterService, pricingService)

	return &PersistentConversationRepository{
		InMemoryConversationRepository: inMemory,
		storage:                        storageBackend,
		conversationID:                 "",
		autoSave:                       true,
		metadata: convdomain.ConversationMetadata{
			Title:            "New Conversation",
			CreatedAt:        time.Now(),
			UpdatedAt:        time.Now(),
			MessageCount:     0,
			TokenStats:       convdomain.SessionTokenStats{},
			Tags:             []string{},
			TitleGenerated:   false,
			TitleInvalidated: false,
		},
	}
}

// SetTitleGenerator sets the title generator for automatic title invalidation
func (r *PersistentConversationRepository) SetTitleGenerator(titleGenerator *ConversationTitleGenerator) {
	r.titleGenerator = titleGenerator
}

// SetA2ATaskTracker sets the task tracker for context ID persistence
func (r *PersistentConversationRepository) SetA2ATaskTracker(taskTracker a2adomain.Clearer) {
	r.taskTracker = taskTracker
}

// SetOrigin sets how this process's sessions started: the session that spawned
// it as a subagent, the starter it names, the agent it runs as, its label and
// the session whose message started it. A zero origin means a human's chat.
func (r *PersistentConversationRepository) SetOrigin(origin convdomain.Origin) {
	r.metadataMutex.Lock()
	defer r.metadataMutex.Unlock()
	r.origin = origin
}

// ContinueConversation is StartNewConversation titled after the current
// conversation, keeping the session's token and cost totals.
func (r *PersistentConversationRepository) ContinueConversation() error {
	tokens, cost := r.GetSessionTokens(), r.GetSessionCostStats()
	if err := r.StartNewConversation(continuedTitle(r.GetCurrentConversationTitle())); err != nil {
		return err
	}
	r.carrySessionStats(tokens, cost)
	return nil
}

// StartNewConversation saves the current conversation (if any), then begins a new conversation with a unique ID
func (r *PersistentConversationRepository) StartNewConversation(title string) error {
	r.metadataMutex.RLock()
	hasExistingConversation := r.conversationID != ""
	existingConversationID := r.conversationID
	r.metadataMutex.RUnlock()

	if hasExistingConversation && r.GetMessageCount() > 0 {
		ctx := context.Background()
		if err := r.SaveConversation(ctx); err != nil {
			return fmt.Errorf("failed to save conversation %s before starting a new one: %w", existingConversationID, err)
		}
	}

	if err := r.InMemoryConversationRepository.Clear(); err != nil {
		return fmt.Errorf("failed to clear in-memory conversation: %w", err)
	}

	conversationID := uuid.New().String()
	now := time.Now()

	r.metadataMutex.Lock()
	r.conversationID = conversationID
	r.metadata = r.stampOrigin(convdomain.ConversationMetadata{
		ID:               conversationID,
		Title:            title,
		CreatedAt:        now,
		UpdatedAt:        now,
		MessageCount:     0,
		TokenStats:       convdomain.SessionTokenStats{},
		Tags:             []string{},
		TitleGenerated:   false,
		TitleInvalidated: false,
	})
	r.metadataMutex.Unlock()

	if r.taskTracker != nil {
		r.taskTracker.ClearAllAgents()
	}

	return nil
}

// LoadConversation loads a conversation from persistent storage
func (r *PersistentConversationRepository) LoadConversation(ctx context.Context, conversationID string) error {
	entries, metadata, err := r.storage.LoadConversation(ctx, conversationID)
	if err != nil {
		return fmt.Errorf("failed to load conversation %s: %w", conversationID, err)
	}

	if err := r.InMemoryConversationRepository.Clear(); err != nil {
		return fmt.Errorf("failed to clear current conversation: %w", err)
	}

	for _, entry := range entries {
		if err := r.InMemoryConversationRepository.AddMessage(entry); err != nil {
			return fmt.Errorf("failed to add message to in-memory storage: %w", err)
		}
	}

	r.metadataMutex.Lock()
	r.conversationID = conversationID
	r.metadata = metadata
	r.metadataMutex.Unlock()

	r.SetSessionStats(metadata.TokenStats, metadata.CostStats)
	r.setActiveDuration(metadata.ActiveDuration)

	if r.taskTracker != nil {
		r.taskTracker.ClearAllAgents()
	}

	return nil
}

// withoutToolImageData is the entry as it is stored: a tool execution keeps
// its record of the images it captured, and their bytes stay in the image
// message the model read them from.
func withoutToolImageData(entry convdomain.ConversationEntry) convdomain.ConversationEntry {
	if entry.ToolExecution != nil {
		entry.ToolExecution = entry.ToolExecution.WithoutImageData()
	}
	return entry
}

// SaveConversation saves the current conversation to persistent storage
func (r *PersistentConversationRepository) SaveConversation(ctx context.Context) error {
	r.metadataMutex.RLock()
	conversationID := r.conversationID
	r.metadataMutex.RUnlock()

	if conversationID == "" {
		return fmt.Errorf("no active conversation to save")
	}

	allEntries := r.GetMessages()
	tokenStats := r.GetSessionTokens()
	costStats := r.GetSessionCostStats()
	activeDuration := r.GetActiveDuration()

	entries := make([]convdomain.ConversationEntry, 0, len(allEntries))
	for _, entry := range allEntries {
		if entry.PendingToolCall == nil {
			entries = append(entries, withoutToolImageData(entry))
		}
	}

	r.metadataMutex.Lock()
	r.metadata.UpdatedAt = time.Now()
	r.metadata.MessageCount = len(entries)
	r.metadata.TokenStats = tokenStats
	r.metadata.CostStats = costStats
	r.metadata.ActiveDuration = activeDuration
	metadata := r.metadata
	r.metadataMutex.Unlock()

	metadata.Project = projects.Path()
	return r.storage.SaveConversation(ctx, conversationID, entries, metadata)
}

// ListSavedConversations returns a list of saved conversations
func (r *PersistentConversationRepository) ListSavedConversations(ctx context.Context, limit, offset int) ([]convdomain.ConversationSummary, error) {
	return r.storage.ListConversations(ctx, projects.Path(), limit, offset)
}

// DeleteSavedConversation deletes a saved conversation
func (r *PersistentConversationRepository) DeleteSavedConversation(ctx context.Context, conversationID string) error {
	return r.storage.DeleteConversation(ctx, conversationID)
}

// SetConversationTitle sets the title for the current conversation
func (r *PersistentConversationRepository) SetConversationTitle(title string) {
	r.metadataMutex.Lock()
	defer r.metadataMutex.Unlock()
	r.metadata.Title = title
	r.metadata.UpdatedAt = time.Now()
}

// SetConversationTags sets tags for the current conversation
func (r *PersistentConversationRepository) SetConversationTags(tags []string) {
	r.metadataMutex.Lock()
	defer r.metadataMutex.Unlock()
	r.metadata.Tags = tags
	r.metadata.UpdatedAt = time.Now()
}

// SetConversationID pre-sets the conversation ID so that subsequent AddMessage
// calls use this ID instead of generating a random one. This is used when
// resuming a session by ID that doesn't exist yet in storage, so the session
// records its parent and starter the way a freshly started one does.
func (r *PersistentConversationRepository) SetConversationID(id string) {
	r.metadataMutex.Lock()
	defer r.metadataMutex.Unlock()
	r.conversationID = id
	r.metadata.ID = id
	r.metadata = r.stampOrigin(r.metadata)
	if r.metadata.CreatedAt.IsZero() {
		now := time.Now()
		r.metadata.CreatedAt = now
		r.metadata.UpdatedAt = now
	}
}

// GetCurrentConversationID returns the current conversation ID
func (r *PersistentConversationRepository) GetCurrentConversationID() string {
	r.metadataMutex.RLock()
	defer r.metadataMutex.RUnlock()
	return r.conversationID
}

// GetCurrentConversationMetadata returns the current conversation metadata
func (r *PersistentConversationRepository) GetCurrentConversationMetadata() convdomain.ConversationMetadata {
	messageCount := r.GetMessageCount()
	tokenStats := r.GetSessionTokens()

	r.metadataMutex.Lock()
	defer r.metadataMutex.Unlock()
	r.metadata.MessageCount = messageCount
	r.metadata.TokenStats = tokenStats
	return r.metadata
}

// SetAutoSave enables or disables automatic saving after each operation
func (r *PersistentConversationRepository) SetAutoSave(enabled bool) {
	r.metadataMutex.Lock()
	defer r.metadataMutex.Unlock()
	r.autoSave = enabled
}

// Override AddMessage to trigger auto-save
func (r *PersistentConversationRepository) AddMessage(msg convdomain.ConversationEntry) error {
	r.metadataMutex.RLock()
	wasExistingConversation := r.conversationID != ""
	needsInit := r.autoSave && r.conversationID == ""
	r.metadataMutex.RUnlock()

	if needsInit {
		conversationID := uuid.New().String()
		now := time.Now()

		title := "New Conversation"
		if msg.Message.Role == sdk.User && !msg.Hidden {
			contentStr, _ := msg.Message.Content.AsMessageContent0()
			title = convdomain.CreateTitleFromMessage(contentStr)
		}

		r.metadataMutex.Lock()
		r.conversationID = conversationID
		r.metadata = r.stampOrigin(convdomain.ConversationMetadata{
			ID:           conversationID,
			Title:        title,
			CreatedAt:    now,
			UpdatedAt:    now,
			MessageCount: 0,
			TokenStats:   convdomain.SessionTokenStats{},
			CostStats: convdomain.SessionCostStats{
				PerModelStats: make(map[string]*convdomain.ModelCostStats),
				Currency:      "USD",
			},
			Tags:             []string{},
			TitleGenerated:   false,
			TitleInvalidated: false,
		})
		r.metadataMutex.Unlock()
	}

	if msg.Message.Role == sdk.User && !msg.Hidden {
		if contentStr, _ := msg.Message.Content.AsMessageContent0(); strings.TrimSpace(contentStr) != "" {
			r.metadataMutex.Lock()
			if !r.metadata.TitleGenerated && (r.metadata.Title == "" || r.metadata.Title == "New Conversation") {
				r.metadata.Title = convdomain.CreateTitleFromMessage(contentStr)
			}
			r.metadataMutex.Unlock()
		}
	}

	if err := r.InMemoryConversationRepository.AddMessage(msg); err != nil {
		return err
	}

	r.metadataMutex.RLock()
	titleGenerated := r.metadata.TitleGenerated
	conversationIDForInvalidation := r.conversationID
	r.metadataMutex.RUnlock()

	if wasExistingConversation && titleGenerated && r.titleGenerator != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if err := r.titleGenerator.InvalidateTitle(ctx, conversationIDForInvalidation); err != nil {
				logger.Warn("failed to invalidate conversation title", "error", err, "conversationID", conversationIDForInvalidation)
			}
		}()
	}

	r.metadataMutex.RLock()
	shouldAutoSave := r.autoSave && r.conversationID != ""
	r.metadataMutex.RUnlock()

	if shouldAutoSave {
		r.autoSaveMutex.Lock()
		defer r.autoSaveMutex.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		if err := r.SaveConversation(ctx); err != nil {
			logger.Warn("failed to auto-save conversation", "error", err)
			return err
		}
	}

	return nil
}

// Override Clear to handle conversation state
func (r *PersistentConversationRepository) Clear() error {
	if err := r.InMemoryConversationRepository.Clear(); err != nil {
		return err
	}

	now := time.Now()

	r.metadataMutex.Lock()
	r.conversationID = ""
	r.metadata = convdomain.ConversationMetadata{
		Title:            "New Conversation",
		CreatedAt:        now,
		UpdatedAt:        now,
		MessageCount:     0,
		TokenStats:       convdomain.SessionTokenStats{},
		Tags:             []string{},
		TitleGenerated:   false,
		TitleInvalidated: false,
	}
	r.metadataMutex.Unlock()

	return nil
}

// DeleteMessagesAfterIndex wraps the in-memory implementation with auto-save
func (r *PersistentConversationRepository) DeleteMessagesAfterIndex(index int) error {
	if err := r.InMemoryConversationRepository.DeleteMessagesAfterIndex(index); err != nil {
		return err
	}
	return r.autoSaveShortened()
}

// AddTokenUsage wraps the in-memory implementation with persistence and auto-save
func (r *PersistentConversationRepository) AddTokenUsage(model string, inputTokens, outputTokens, totalTokens, cachedTokens, cacheWriteTokens int) error {
	r.metadataMutex.RLock()
	needsInit := r.autoSave && r.conversationID == ""
	r.metadataMutex.RUnlock()

	if needsInit {
		conversationID := uuid.New().String()
		now := time.Now()

		title := "New Conversation"
		messages := r.GetMessages()
		for _, entry := range messages {
			if entry.Message.Role == sdk.User && !entry.Hidden {
				contentStr, _ := entry.Message.Content.AsMessageContent0()
				title = convdomain.CreateTitleFromMessage(contentStr)
				break
			}
		}

		r.metadataMutex.Lock()
		r.conversationID = conversationID
		r.metadata = r.stampOrigin(convdomain.ConversationMetadata{
			ID:           conversationID,
			Title:        title,
			CreatedAt:    now,
			UpdatedAt:    now,
			MessageCount: 0,
			TokenStats:   convdomain.SessionTokenStats{},
			CostStats: convdomain.SessionCostStats{
				PerModelStats: make(map[string]*convdomain.ModelCostStats),
				Currency:      "USD",
			},
			Tags:             []string{},
			TitleGenerated:   false,
			TitleInvalidated: false,
		})
		r.metadataMutex.Unlock()
	}

	if err := r.InMemoryConversationRepository.AddTokenUsage(model, inputTokens, outputTokens, totalTokens, cachedTokens, cacheWriteTokens); err != nil {
		return err
	}

	r.metadataMutex.RLock()
	shouldAutoSave := r.autoSave && r.conversationID != ""
	r.metadataMutex.RUnlock()

	if shouldAutoSave {
		r.autoSaveMutex.Lock()
		defer r.autoSaveMutex.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		if err := r.SaveConversation(ctx); err != nil {
			logger.Warn("failed to auto-save conversation after token usage", "error", err)
			return err
		}
	}

	return nil
}

// Close closes the storage connection
func (r *PersistentConversationRepository) Close() error {
	if r.storage != nil {
		return r.storage.Close()
	}
	return nil
}

// GetCurrentConversationTitle returns the current conversation title
func (r *PersistentConversationRepository) GetCurrentConversationTitle() string {
	r.metadataMutex.RLock()
	defer r.metadataMutex.RUnlock()
	return r.metadata.Title
}

// stampOrigin applies the origin set through SetOrigin to a session's metadata,
// so a subagent's session names the session that spawned it. Callers hold
// metadataMutex.
func (r *PersistentConversationRepository) stampOrigin(m convdomain.ConversationMetadata) convdomain.ConversationMetadata {
	m.ParentSessionID = cmp.Or(r.origin.ParentSessionID, m.ParentSessionID)
	m.InvokedBy = cmp.Or(r.origin.InvokedBy, m.InvokedBy, "human")
	m.Agent = cmp.Or(r.origin.Agent, m.Agent)
	m.Label = cmp.Or(r.origin.Label, m.Label)
	m.SentBy = cmp.Or(r.origin.SentBy, m.SentBy)
	return m
}
