package components

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	agentdomainmocks "github.com/inference-gateway/cli/tests/mocks/agentdomain"
	convmocks "github.com/inference-gateway/cli/tests/mocks/conversation"
	tuimocks "github.com/inference-gateway/cli/tests/mocks/tui"

	lipgloss "charm.land/lipgloss/v2"
	ansi "github.com/charmbracelet/x/ansi"

	sdk "github.com/inference-gateway/sdk"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	convdomain "github.com/inference-gateway/cli/internal/conversation/domain"
	models "github.com/inference-gateway/cli/internal/platform/models"
	tui "github.com/inference-gateway/cli/internal/presentation/tui"
	styles "github.com/inference-gateway/cli/internal/presentation/tui/styles"
	icons "github.com/inference-gateway/cli/internal/presentation/tui/styles/icons"
	a2adomain "github.com/inference-gateway/cli/internal/protocols/a2a/domain"
	mcpdomain "github.com/inference-gateway/cli/internal/protocols/mcp/domain"
)

type stubTokenEstimator struct {
	estimate   int
	toolTokens int
	toolCount  int
}

func (s *stubTokenEstimator) GetToolStats(agentdomain.ToolService, agentdomain.AgentMode) (int, int) {
	return s.toolTokens, s.toolCount
}

func (s *stubTokenEstimator) EstimateMessagesTokens([]sdk.Message) int {
	return s.estimate
}

func (s *stubTokenEstimator) EffectiveContextTokens(lastInputTokens int, _ []sdk.Message) int {
	if s.estimate > lastInputTokens {
		return s.estimate
	}
	return lastInputTokens
}

// readinessStateManager returns a real ApplicationState whose readiness matches
// the given TotalAgents/ReadyAgents (nil r leaves readiness uninitialized).
func readinessStateManager(r *tui.AgentReadinessState) *tui.ApplicationState {
	st := tui.NewApplicationState()
	if r != nil {
		st.InitializeAgentReadiness(r.TotalAgents)
		for i := 0; i < r.ReadyAgents; i++ {
			st.UpdateAgentStatus(fmt.Sprintf("agent-%d", i), a2adomain.AgentStateReady, "", "", "")
		}
	}
	return st
}

func TestInputStatusBar_MasterToggle(t *testing.T) {
	tests := []struct {
		name         string
		enabled      bool
		expectOutput bool
	}{
		{
			name:         "enabled shows output",
			enabled:      true,
			expectOutput: true,
		},
		{
			name:         "disabled hides output",
			enabled:      false,
			expectOutput: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modelService := &convmocks.FakeModelService{}
			modelService.GetCurrentModelReturns("test-model")

			themeService := &tuimocks.FakeThemeService{}
			themeService.GetCurrentThemeNameReturns("tokyo-night")

			stateManager := tui.NewApplicationState()
			stateManager.SetAgentMode(agentdomain.AgentModeStandard)

			cfg := config.DefaultConfig()
			cfg.Composer.StatusBar.Enabled = tt.enabled

			statusBar := &InputStatusBar{
				width:         100,
				styleProvider: nil,
				modelService:  modelService,
				themeService:  themeService,
				stateManager:  stateManager,
				config:        cfg,
			}

			output := statusBar.Render()

			if tt.expectOutput && output == "" {
				t.Error("Expected output but got empty string")
			}
			if !tt.expectOutput && output != "" {
				t.Errorf("Expected empty output but got: %s", output)
			}
		})
	}
}

func TestInputStatusBar_ShouldShowIndicator(t *testing.T) {
	tests := []struct {
		name          string
		indicator     string
		configEnabled bool
		expected      bool
	}{
		{
			name:          "model enabled returns true",
			indicator:     "model",
			configEnabled: true,
			expected:      true,
		},
		{
			name:          "model disabled returns false",
			indicator:     "model",
			configEnabled: false,
			expected:      false,
		},
		{
			name:          "theme enabled returns true",
			indicator:     "theme",
			configEnabled: true,
			expected:      true,
		},
		{
			name:          "theme disabled returns false",
			indicator:     "theme",
			configEnabled: false,
			expected:      false,
		},
		{
			name:          "unknown indicator returns true",
			indicator:     "unknown",
			configEnabled: false,
			expected:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.DefaultConfig()

			switch tt.indicator {
			case "model":
				cfg.Composer.StatusBar.Indicators.Model = tt.configEnabled
			case "theme":
				cfg.Composer.StatusBar.Indicators.Theme = tt.configEnabled
			case "max_output":
				cfg.Composer.StatusBar.Indicators.MaxOutput = tt.configEnabled
			case "a2a_agents":
				cfg.Composer.StatusBar.Indicators.A2AAgents = tt.configEnabled
			case "tools":
				cfg.Composer.StatusBar.Indicators.Tools = tt.configEnabled
			case "mcp":
				cfg.Composer.StatusBar.Indicators.MCP = tt.configEnabled
			case "context_usage":
				cfg.Composer.StatusBar.Indicators.ContextUsage = tt.configEnabled
			}

			statusBar := &InputStatusBar{
				config: cfg,
			}

			result := statusBar.shouldShowIndicator(tt.indicator)

			if result != tt.expected {
				t.Errorf("Expected %v but got %v", tt.expected, result)
			}
		})
	}
}

func TestInputStatusBar_ShouldShowIndicator_NilConfig(t *testing.T) {
	statusBar := &InputStatusBar{
		config: nil,
	}

	result := statusBar.shouldShowIndicator("model")
	if !result {
		t.Error("Expected true when config is nil, but got false")
	}
}

func TestInputStatusBar_BuildThemeIndicator(t *testing.T) {
	themeService := &tuimocks.FakeThemeService{}
	themeService.GetCurrentThemeNameReturns("tokyo-night")

	statusBar := &InputStatusBar{
		themeService: themeService,
	}

	result := statusBar.buildThemeIndicator()
	expectedText := "tokyo-night"

	if result != expectedText {
		t.Errorf("Expected '%s' but got '%s'", expectedText, result)
	}
}

func TestInputStatusBar_BuildEffortIndicator(t *testing.T) {
	agent := &agentdomainmocks.FakeAgentService{}
	agent.GetReasoningEffortReturns("xhigh")
	anthropicModels := &convmocks.FakeModelService{}
	anthropicModels.GetCurrentModelReturns("anthropic/claude-opus-4-8")

	statusBar := &InputStatusBar{effortSource: agent, modelService: anthropicModels}
	if got := statusBar.buildEffortIndicator(); got != "Effort: xhigh" {
		t.Errorf("Expected 'Effort: xhigh' but got '%s'", got)
	}

	openaiModels := &convmocks.FakeModelService{}
	openaiModels.GetCurrentModelReturns("openai/gpt-5")
	statusBar.modelService = openaiModels
	if got := statusBar.buildEffortIndicator(); got != "Effort: xhigh" {
		t.Errorf("Expected 'Effort: xhigh' on non-Anthropic model, got '%s'", got)
	}

	agent.GetReasoningEffortReturns("")
	if got := statusBar.buildEffortIndicator(); got != "" {
		t.Errorf("Expected empty indicator on non-Anthropic model with no effort set, got '%s'", got)
	}

	statusBar.modelService = anthropicModels
	if got := statusBar.buildEffortIndicator(); got != "Effort: low" {
		t.Errorf("Expected the hardcoded low default when no effort is set, got '%s'", got)
	}

	unwired := &InputStatusBar{}
	if got := unwired.buildEffortIndicator(); got != "" {
		t.Errorf("Expected empty indicator without an effort source, got '%s'", got)
	}
}

func TestInputStatusBar_BuildMaxOutputIndicator(t *testing.T) {
	tests := []struct {
		name         string
		maxTokens    int
		expectedText string
		expectEmpty  bool
	}{
		{
			name:         "returns max output when set",
			maxTokens:    8000,
			expectedText: "Max Output: 8000",
			expectEmpty:  false,
		},
		{
			name:         "returns empty when max tokens is zero",
			maxTokens:    0,
			expectedText: "",
			expectEmpty:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.Agent.MaxTokens = tt.maxTokens

			statusBar := &InputStatusBar{
				config: cfg,
			}

			result := statusBar.buildMaxOutputIndicator()

			if tt.expectEmpty && result != "" {
				t.Errorf("Expected empty string but got: %s", result)
			}
			if !tt.expectEmpty && result != tt.expectedText {
				t.Errorf("Expected '%s' but got '%s'", tt.expectedText, result)
			}
		})
	}
}

func TestInputStatusBar_BuildA2AAgentsIndicator(t *testing.T) {
	tests := []struct {
		name         string
		readiness    *tui.AgentReadinessState
		expectedText string
		expectEmpty  bool
	}{
		{
			name: "returns agent readiness",
			readiness: &tui.AgentReadinessState{
				TotalAgents: 5,
				ReadyAgents: 3,
			},
			expectedText: "A2A: 3/5",
			expectEmpty:  false,
		},
		{
			name:         "returns empty when readiness is nil",
			readiness:    nil,
			expectedText: "",
			expectEmpty:  true,
		},
		{
			name: "returns empty when total agents is zero",
			readiness: &tui.AgentReadinessState{
				TotalAgents: 0,
				ReadyAgents: 0,
			},
			expectedText: "",
			expectEmpty:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stateManager := readinessStateManager(tt.readiness)

			statusBar := &InputStatusBar{
				stateManager: stateManager,
			}

			result := statusBar.buildA2AAgentsIndicator()

			if tt.expectEmpty && result != "" {
				t.Errorf("Expected empty string but got: %s", result)
			}
			if !tt.expectEmpty && result != tt.expectedText {
				t.Errorf("Expected '%s' but got '%s'", tt.expectedText, result)
			}
		})
	}
}

func TestInputStatusBar_BuildMCPIndicator(t *testing.T) {
	tests := []struct {
		name         string
		mcpStatus    *mcpdomain.ServerStatus
		serverCount  int
		expectedText string
		expectEmpty  bool
	}{
		{
			name: "returns MCP status with tools",
			mcpStatus: &mcpdomain.ServerStatus{
				TotalServers:     4,
				ConnectedServers: 3,
				TotalTools:       2500,
			},
			serverCount:  4,
			expectedText: "MCP 3/4 (2500)",
			expectEmpty:  false,
		},
		{
			name: "returns MCP status without tools",
			mcpStatus: &mcpdomain.ServerStatus{
				TotalServers:     4,
				ConnectedServers: 3,
				TotalTools:       0,
			},
			serverCount:  4,
			expectedText: "MCP 3/4",
			expectEmpty:  false,
		},
		{
			name:         "returns empty when MCP status is nil",
			mcpStatus:    nil,
			serverCount:  0,
			expectedText: "",
			expectEmpty:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			if tt.serverCount > 0 {
				cfg.MCP.Servers = make([]config.MCPServerEntry, tt.serverCount)
			}

			statusBar := &InputStatusBar{
				mcpStatus: tt.mcpStatus,
				config:    cfg,
			}

			result := statusBar.buildMCPIndicator()

			if tt.expectEmpty && result != "" {
				t.Errorf("Expected empty string but got: %s", result)
			}
			if !tt.expectEmpty && result != tt.expectedText {
				t.Errorf("Expected '%s' but got '%s'", tt.expectedText, result)
			}
		})
	}
}

func TestInputStatusBar_BuildSessionTokensIndicator(t *testing.T) {
	tests := []struct {
		name         string
		stats        convdomain.SessionTokenStats
		expectedText string
		expectEmpty  bool
		nilRepo      bool
	}{
		{
			name: "renders the next-request size and the cumulative total",
			stats: convdomain.SessionTokenStats{
				TotalInputTokens:  20_000,
				TotalOutputTokens: 314,
				TotalTokens:       20_314,
				RequestCount:      3,
				LastInputTokens:   7_250,
			},
			expectedText: "7.2k T.20k",
			expectEmpty:  false,
			nilRepo:      false,
		},
		{
			name: "returns empty when total input tokens is zero",
			stats: convdomain.SessionTokenStats{
				TotalTokens: 800,
			},
			expectedText: "",
			expectEmpty:  true,
			nilRepo:      false,
		},
		{
			name:         "returns empty when repo is nil",
			expectedText: "",
			expectEmpty:  true,
			nilRepo:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var conversationRepo convdomain.ConversationRepository
			if !tt.nilRepo {
				mockRepo := &convmocks.FakeConversationRepository{}
				mockRepo.GetSessionTokensReturns(tt.stats)
				conversationRepo = mockRepo
			}

			statusBar := &InputStatusBar{
				conversationRepo: conversationRepo,
			}

			result := statusBar.buildSessionTokensIndicator()

			if tt.expectEmpty && result != "" {
				t.Errorf("Expected empty string but got: %s", result)
			}
			if !tt.expectEmpty && result != tt.expectedText {
				t.Errorf("Expected '%s' but got '%s'", tt.expectedText, result)
			}
		})
	}
}

func TestInputStatusBar_BuildCachedTokensIndicator(t *testing.T) {
	tests := []struct {
		name         string
		stats        convdomain.SessionTokenStats
		expectedText string
		nilRepo      bool
	}{
		{
			name:         "renders cumulative cached tokens when present",
			stats:        convdomain.SessionTokenStats{TotalInputTokens: 20_000, TotalCachedTokens: 17_500},
			expectedText: "C.17.5k",
		},
		{
			name:  "hidden while zero",
			stats: convdomain.SessionTokenStats{TotalInputTokens: 20_000},
		},
		{
			name:    "hidden when repo is nil",
			nilRepo: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var conversationRepo convdomain.ConversationRepository
			if !tt.nilRepo {
				mockRepo := &convmocks.FakeConversationRepository{}
				mockRepo.GetSessionTokensReturns(tt.stats)
				conversationRepo = mockRepo
			}

			statusBar := &InputStatusBar{
				conversationRepo: conversationRepo,
			}

			if result := statusBar.buildCachedTokensIndicator(); result != tt.expectedText {
				t.Errorf("Expected '%s' but got '%s'", tt.expectedText, result)
			}
		})
	}
}

func TestInputStatusBar_GetContextUsageIndicator(t *testing.T) {
	models.SetGatewayContextWindows(map[string]int{"deepseek/deepseek-v4-flash": 1_000_000})
	defer models.SetGatewayContextWindows(nil)

	tests := []struct {
		name         string
		stats        convdomain.SessionTokenStats
		model        string
		expectedText string
		expectEmpty  bool
		nilRepo      bool
	}{
		{
			name: "renders percentage at low usage from LastInputTokens",
			stats: convdomain.SessionTokenStats{
				LastInputTokens: 20_000,
			},
			model:        "deepseek/deepseek-v4-flash",
			expectedText: "Context: 2.0%",
			expectEmpty:  false,
		},
		{
			name: "renders HIGH label between 75 and 90 percent",
			stats: convdomain.SessionTokenStats{
				LastInputTokens: 800_000,
			},
			model:        "deepseek/deepseek-v4-flash",
			expectedText: "Context: 80% HIGH",
			expectEmpty:  false,
		},
		{
			name: "renders FULL label at or above 90 percent",
			stats: convdomain.SessionTokenStats{
				LastInputTokens: 950_000,
			},
			model:        "deepseek/deepseek-v4-flash",
			expectedText: "Context: 95% FULL",
			expectEmpty:  false,
		},
		{
			name: "uses last request size, ignores cumulative total",
			stats: convdomain.SessionTokenStats{
				TotalInputTokens: 3_163_117,
				LastInputTokens:  50_000,
			},
			model:        "deepseek/deepseek-v4-flash",
			expectedText: "Context: 5.0%",
			expectEmpty:  false,
		},
		{
			name: "returns empty when no usage and no estimator",
			stats: convdomain.SessionTokenStats{
				LastInputTokens: 0,
			},
			model:        "deepseek/deepseek-v4-flash",
			expectedText: "",
			expectEmpty:  true,
		},
		{
			name:         "returns empty when repo is nil",
			model:        "deepseek/deepseek-v4-flash",
			expectedText: "",
			expectEmpty:  true,
			nilRepo:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var conversationRepo convdomain.ConversationRepository
			if !tt.nilRepo {
				mockRepo := &convmocks.FakeConversationRepository{}
				mockRepo.GetSessionTokensReturns(tt.stats)
				conversationRepo = mockRepo
			}

			statusBar := &InputStatusBar{
				conversationRepo: conversationRepo,
			}

			result := statusBar.getContextUsageIndicator(tt.model)

			if tt.expectEmpty && result != "" {
				t.Errorf("Expected empty string but got: %s", result)
			}
			if !tt.expectEmpty && result != tt.expectedText {
				t.Errorf("Expected '%s' but got '%s'", tt.expectedText, result)
			}
		})
	}
}

func TestInputStatusBar_FallsBackToEstimator(t *testing.T) {
	models.SetGatewayContextWindows(map[string]int{"deepseek/deepseek-v4-flash": 1_000_000})
	defer models.SetGatewayContextWindows(nil)

	tests := []struct {
		name string
		call func(*InputStatusBar) string
		want string
	}{
		{
			name: "session tokens indicator uses estimate",
			call: func(sb *InputStatusBar) string { return sb.buildSessionTokensIndicator() },
			want: "6.6k T.6.6k",
		},
		{
			name: "context usage indicator uses estimate",
			call: func(sb *InputStatusBar) string { return sb.getContextUsageIndicator("deepseek/deepseek-v4-flash") },
			want: "Context: 0.7%",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockRepo := &convmocks.FakeConversationRepository{}
			mockRepo.GetSessionTokensReturns(convdomain.SessionTokenStats{TotalInputTokens: 0})
			mockRepo.GetMessagesReturns([]convdomain.ConversationEntry{
				{Message: sdk.Message{Role: sdk.User}},
			})

			statusBar := &InputStatusBar{
				conversationRepo: mockRepo,
				tokenEstimator:   &stubTokenEstimator{estimate: 6643},
			}

			if got := tt.call(statusBar); got != tt.want {
				t.Errorf("expected fallback estimate %s, got: %s", tt.want, got)
			}
		})
	}
}

func TestInputStatusBar_ShouldShowIndicator_SessionTokens(t *testing.T) {
	tests := []struct {
		name          string
		configEnabled bool
		expected      bool
	}{
		{
			name:          "session_tokens enabled returns true",
			configEnabled: true,
			expected:      true,
		},
		{
			name:          "session_tokens disabled returns false",
			configEnabled: false,
			expected:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.Composer.StatusBar.Indicators.SessionTokens = tt.configEnabled

			statusBar := &InputStatusBar{
				config: cfg,
			}

			result := statusBar.shouldShowIndicator("session_tokens")

			if result != tt.expected {
				t.Errorf("Expected %v but got %v", tt.expected, result)
			}
		})
	}
}

func TestInputStatusBar_ShouldShowIndicator_GitBranch(t *testing.T) {
	tests := []struct {
		name          string
		configEnabled bool
		expected      bool
	}{
		{
			name:          "git_branch enabled returns true",
			configEnabled: true,
			expected:      true,
		},
		{
			name:          "git_branch disabled returns false",
			configEnabled: false,
			expected:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			cfg.Composer.StatusBar.Indicators.GitBranch = tt.configEnabled

			statusBar := &InputStatusBar{
				config: cfg,
			}

			result := statusBar.shouldShowIndicator("git_branch")

			if result != tt.expected {
				t.Errorf("Expected %v but got %v", tt.expected, result)
			}
		})
	}
}

func TestInputStatusBar_BuildModelDisplayText(t *testing.T) {
	tests := []struct {
		name         string
		setup        func(t *testing.T) *InputStatusBar
		wantEmpty    bool
		wantContains string
	}{
		{
			name: "all indicators disabled yields empty",
			setup: func(t *testing.T) *InputStatusBar {
				cfg := config.DefaultConfig()
				cfg.Composer.StatusBar.Indicators.Model = false
				cfg.Composer.StatusBar.Indicators.Theme = false
				cfg.Composer.StatusBar.Indicators.MaxOutput = false
				cfg.Composer.StatusBar.Indicators.A2AAgents = false
				cfg.Composer.StatusBar.Indicators.Tools = false
				cfg.Composer.StatusBar.Indicators.MCP = false
				cfg.Composer.StatusBar.Indicators.ContextUsage = false
				cfg.Composer.StatusBar.Indicators.SessionTokens = false
				cfg.Composer.StatusBar.Indicators.GitBranch = false

				return &InputStatusBar{config: cfg}
			},
			wantEmpty: true,
		},
		{
			name: "all enabled contains model information",
			setup: func(t *testing.T) *InputStatusBar {
				cfg := config.DefaultConfig()
				cfg.Agent.MaxTokens = 8000

				themeService := &tuimocks.FakeThemeService{}
				themeService.GetCurrentThemeNameReturns("tokyo-night")

				return &InputStatusBar{config: cfg, themeService: themeService}
			},
			wantContains: "test-model",
		},
		{
			name: "session tokens indicator included when enabled",
			setup: func(t *testing.T) *InputStatusBar {
				cfg := config.DefaultConfig()
				cfg.Agent.MaxTokens = 8000
				cfg.Composer.StatusBar.Indicators.SessionTokens = true

				mockRepo := &convmocks.FakeConversationRepository{}
				mockRepo.GetSessionTokensReturns(convdomain.SessionTokenStats{
					TotalInputTokens: 1234,
				})

				themeService := &tuimocks.FakeThemeService{}
				themeService.GetCurrentThemeNameReturns("tokyo-night")

				return &InputStatusBar{config: cfg, themeService: themeService, conversationRepo: mockRepo}
			},
			wantContains: "T.1.2k",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statusBar := tt.setup(t)

			result := statusBar.buildModelDisplayText("test-model")

			if tt.wantEmpty {
				if result != "" {
					t.Errorf("Expected empty string when all indicators disabled, got: %s", result)
				}
				return
			}
			if result == "" {
				t.Error("Expected non-empty output when indicators are enabled")
			}
			if !strings.Contains(result, tt.wantContains) {
				t.Errorf("Expected output to contain '%s', got: %s", tt.wantContains, result)
			}
		})
	}
}

func TestInputStatusBar_NilStyleProviderFallback(t *testing.T) {
	modelService := &convmocks.FakeModelService{}
	modelService.GetCurrentModelReturns("test-model")

	statusBar := &InputStatusBar{
		width:         100,
		styleProvider: nil,
		modelService:  modelService,
		config:        config.DefaultConfig(),
	}

	lines := statusBar.buildStatusLines()

	if len(lines) != 1 {
		t.Fatalf("expected a single fallback row with a nil provider, got %d: %#v", len(lines), lines)
	}
}

// newSelectableStatusBar builds a status bar with visible model and theme
// indicators and, optionally, a background-jobs indicator (two running jobs
// per kind).
func newSelectableStatusBar() *InputStatusBar {
	modelService := &convmocks.FakeModelService{}
	modelService.GetCurrentModelReturns("test-model")

	themeService := &tuimocks.FakeThemeService{}
	themeService.GetCurrentThemeNameReturns("tokyo-night")

	statusBar := &InputStatusBar{
		width:        100,
		modelService: modelService,
		themeService: themeService,
		config:       config.DefaultConfig(),
	}

	return statusBar
}

func TestInputStatusBar_FocusRequiresActionableIndicator(t *testing.T) {
	statusBar := &InputStatusBar{width: 100, config: config.DefaultConfig()}
	if statusBar.Focus() {
		t.Error("Focus should fail without a model service (no indicators at all)")
	}

	statusBar = newSelectableStatusBar()
	statusBar.config.Composer.StatusBar.Indicators.Model = false
	statusBar.config.Composer.StatusBar.Indicators.Theme = false
	statusBar.config.Composer.StatusBar.Indicators.Artifacts = false
	if statusBar.Focus() {
		t.Error("Focus should fail when no visible indicator opens a view")
	}
	if statusBar.IsFocused() {
		t.Error("a failed Focus must not leave the bar focused")
	}

	statusBar = newSelectableStatusBar()
	if !statusBar.Focus() {
		t.Fatal("Focus should succeed with the model indicator visible")
	}
	if !statusBar.IsFocused() {
		t.Error("a successful Focus must report focused")
	}
	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionModelSelection {
		t.Errorf("initial selection = %v, want model selection", got)
	}

	statusBar.Blur()
	if statusBar.IsFocused() {
		t.Error("Blur must clear focus")
	}
}

func TestInputStatusBar_SelectionCyclesActionableIndicators(t *testing.T) {
	statusBar := newSelectableStatusBar()
	statusBar.toolService = &agentdomainmocks.FakeToolService{}
	statusBar.tokenEstimator = &stubTokenEstimator{toolTokens: 8017, toolCount: 25}
	statusBar.stateManager = readinessStateManager(&tui.AgentReadinessState{TotalAgents: 1, ReadyAgents: 1})
	if !statusBar.Focus() {
		t.Fatal("Focus should succeed")
	}

	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionModelSelection {
		t.Fatalf("initial selection = %v, want model selection", got)
	}

	statusBar.SelectNext()
	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionThemeSelection {
		t.Errorf("after SelectNext: %v, want theme selection", got)
	}

	statusBar.SelectNext()
	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionA2AAgents {
		t.Errorf("after second SelectNext: %v, want A2A agents", got)
	}

	statusBar.SelectNext()
	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionToolsList {
		t.Errorf("after third SelectNext: %v, want tools list", got)
	}

	statusBar.SelectNext()
	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionArtifacts {
		t.Errorf("after fourth SelectNext: %v, want artifacts", got)
	}

	statusBar.SelectNext()
	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionModelSelection {
		t.Errorf("SelectNext should wrap back to model selection, got %v", got)
	}

	statusBar.SelectPrev()
	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionArtifacts {
		t.Errorf("SelectPrev should wrap to the artifacts, got %v", got)
	}
}

func TestInputStatusBar_SelectionClampsWhenIndicatorsDisappear(t *testing.T) {
	statusBar := newSelectableStatusBar()
	if !statusBar.Focus() {
		t.Fatal("Focus should succeed")
	}
	statusBar.SelectNext()
	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionThemeSelection {
		t.Fatalf("precondition failed: expected theme selection selected, got %v", got)
	}

	statusBar.themeService = nil
	statusBar.config.Composer.StatusBar.Indicators.Artifacts = false

	if got := statusBar.SelectedAction(); got != tui.StatusIndicatorActionModelSelection {
		t.Errorf("selection should clamp to the last remaining indicator, got %v", got)
	}
}

func TestInputStatusBar_MarkSelectedFlagsSelectedIndicator(t *testing.T) {
	statusBar := newSelectableStatusBar()
	if !statusBar.Focus() {
		t.Fatal("Focus should succeed")
	}
	statusBar.SelectNext()

	marked := statusBar.markSelected(statusBar.getAllIndicatorParts())

	var flagged []string
	for _, part := range marked {
		if part.selected {
			flagged = append(flagged, part.text)
		}
	}
	if len(flagged) != 1 {
		t.Fatalf("exactly one part must be flagged, got %d: %v", len(flagged), flagged)
	}
	if flagged[0] != "tokyo-night" {
		t.Errorf("flagged part = %q, want the theme indicator", flagged[0])
	}
}

func TestInputStatusBar_FocusedRenderHighlightsSelection(t *testing.T) {
	fakeTheme := &tuimocks.FakeTheme{}
	fakeTheme.GetDimColorReturns("#888888")
	fakeTheme.GetAccentColorReturns("#ff9e64")
	fakeTheme.GetBorderColorReturns("#3b4261")
	fakeTheme.GetWarningColorReturns("#e0af68")
	fakeTheme.GetSuccessColorReturns("#9ece6a")
	themeService := &tuimocks.FakeThemeService{}
	themeService.GetCurrentThemeReturns(fakeTheme)

	statusBar := newSelectableStatusBar()
	statusBar.styleProvider = styles.NewProvider(themeService)

	unfocused := statusBar.Render()
	if !strings.Contains(unfocused, "test-model") {
		t.Fatalf("render should contain the model indicator, got %q", unfocused)
	}
	if strings.Contains(unfocused, "●") {
		t.Fatalf("bridge dot should be hidden unless the extension backend is configured, got %q", unfocused)
	}
	statusBar.config = config.DefaultConfig()
	statusBar.config.BrowserUse.Enabled = true
	statusBar.config.BrowserUse.Backend = config.BrowserBackendExtension
	statusBar.SetWidth(80)
	waiting := strings.Split(statusBar.Render(), "\n")[0]
	if !strings.HasSuffix(ansi.Strip(waiting), "● Browser") || lipgloss.Width(waiting) != 75 {
		t.Fatalf("bridge marker should be right-aligned with its label on a wide row, got %q (width %d)", waiting, lipgloss.Width(waiting))
	}
	statusBar.SetWidth(40)
	if narrow := ansi.Strip(strings.Split(statusBar.Render(), "\n")[0]); !strings.HasSuffix(narrow, "●") || strings.Contains(narrow, "Browser") {
		t.Fatalf("narrow row should fall back to the bare dot, got %q", narrow)
	}
	statusBar.SetWidth(80)
	statusBar.SetBrowserConnected(true)
	if connected := strings.Split(statusBar.Render(), "\n")[0]; connected == waiting || !strings.HasSuffix(ansi.Strip(connected), "● Browser") {
		t.Fatalf("connected dot should be styled differently, got %q", connected)
	}
	statusBar.SetBrowserConnected(false)
	statusBar.config = nil

	if !statusBar.Focus() {
		t.Fatal("Focus should succeed")
	}
	focused := statusBar.Render()
	if !strings.Contains(focused, "test-model") {
		t.Fatalf("focused render should still contain the model indicator, got %q", focused)
	}
	if focused == unfocused {
		t.Error("focused render should apply the selection highlight and differ from the unfocused render")
	}
	ansi := regexp.MustCompile("\x1b\\[[0-9;]*m")
	focusedWidth := len(ansi.ReplaceAllString(focused, ""))
	unfocusedWidth := len(ansi.ReplaceAllString(unfocused, ""))
	if focusedWidth != unfocusedWidth+2 {
		t.Errorf("the selected pill should add one column of padding per side: focused width %d, unfocused %d", focusedWidth, unfocusedWidth)
	}

	statusBar.Blur()
	if got := statusBar.Render(); got != unfocused {
		t.Errorf("blurred render should match the original unfocused render")
	}
}

func TestInputStatusBar_SelectedPillWidthForcesWrap(t *testing.T) {
	statusBar := &InputStatusBar{}
	parts := []indicatorPart{{text: "aaaa"}, {text: "bbbb"}}

	groups := statusBar.splitPartsIntoLines(parts, 11, 2, 3)
	if len(groups) != 1 {
		t.Fatalf("unselected parts should fit on one line, got %d", len(groups))
	}

	parts[1].selected = true
	groups = statusBar.splitPartsIntoLines(parts, 11, 2, 3)
	if len(groups) != 2 {
		t.Fatalf("the selected pill's padding must count toward the line width, got %d line(s)", len(groups))
	}
}

func agentStartupProvider() *styles.Provider {
	fakeTheme := &tuimocks.FakeTheme{}
	fakeTheme.GetDimColorReturns("#888888")
	fakeTheme.GetSuccessColorReturns("#9ece6a")
	fakeTheme.GetErrorColorReturns("#f7768e")
	fakeTheme.GetAccentColorReturns("#ff9e64")
	themeService := &tuimocks.FakeThemeService{}
	themeService.GetCurrentThemeReturns(fakeTheme)
	return styles.NewProvider(themeService)
}

func TestInputStatusBar_A2AIndicatorColor(t *testing.T) {
	provider := agentStartupProvider()

	tests := []struct {
		name  string
		setup func() *tui.ApplicationState
		want  string
	}{
		{
			name:  "no readiness state has no color",
			setup: tui.NewApplicationState,
			want:  "",
		},
		{
			name: "startup in progress has no color",
			setup: func() *tui.ApplicationState {
				st := tui.NewApplicationState()
				st.InitializeAgentReadiness(1)
				st.UpdateAgentStatus("agent-a", a2adomain.AgentStatePullingImage, "", "", "")
				return st
			},
			want: "",
		},
		{
			name: "all ready is green",
			setup: func() *tui.ApplicationState {
				st := tui.NewApplicationState()
				st.InitializeAgentReadiness(1)
				st.UpdateAgentStatus("agent-a", a2adomain.AgentStateReady, "", "", "")
				return st
			},
			want: "#9ece6a",
		},
		{
			name: "any failed is red",
			setup: func() *tui.ApplicationState {
				st := tui.NewApplicationState()
				st.InitializeAgentReadiness(2)
				st.UpdateAgentStatus("agent-a", a2adomain.AgentStateReady, "", "", "")
				st.UpdateAgentStatus("agent-b", a2adomain.AgentStateFailed, "", "", "")
				return st
			},
			want: "#f7768e",
		},
		{
			name: "agent going down turns red",
			setup: func() *tui.ApplicationState {
				st := tui.NewApplicationState()
				st.InitializeAgentReadiness(1)
				st.UpdateAgentStatus("agent-a", a2adomain.AgentStateReady, "", "", "")
				st.UpdateAgentStatus("agent-a", a2adomain.AgentStateFailed, "", "", "")
				return st
			},
			want: "#f7768e",
		},
		{
			name: "recovered agent is green again",
			setup: func() *tui.ApplicationState {
				st := tui.NewApplicationState()
				st.InitializeAgentReadiness(1)
				st.UpdateAgentStatus("agent-a", a2adomain.AgentStateReady, "", "", "")
				st.UpdateAgentStatus("agent-a", a2adomain.AgentStateFailed, "", "", "")
				st.UpdateAgentStatus("agent-a", a2adomain.AgentStateReady, "", "", "")
				return st
			},
			want: "#9ece6a",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statusBar := &InputStatusBar{stateManager: tt.setup(), styleProvider: provider}
			if got := statusBar.a2aIndicatorColor(); got != tt.want {
				t.Errorf("a2aIndicatorColor() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestInputStatusBar_A2AIndicatorCountsDown pins the ready count to the live
// per-agent states: a flapping agent must count down on failure and never
// exceed the total on recovery (regression for the "A2A: 2/1" drift).
func TestInputStatusBar_A2AIndicatorCountsDown(t *testing.T) {
	st := tui.NewApplicationState()
	st.InitializeAgentReadiness(1)
	statusBar := &InputStatusBar{stateManager: st}

	st.UpdateAgentStatus("agent-a", a2adomain.AgentStateReady, "", "", "")
	if got := statusBar.buildA2AAgentsIndicator(); got != "A2A: 1/1" {
		t.Fatalf("after ready: got %q, want %q", got, "A2A: 1/1")
	}

	st.UpdateAgentStatus("agent-a", a2adomain.AgentStateFailed, "", "", "")
	if got := statusBar.buildA2AAgentsIndicator(); got != "A2A: 0/1" {
		t.Fatalf("after failure: got %q, want %q", got, "A2A: 0/1")
	}

	st.UpdateAgentStatus("agent-a", a2adomain.AgentStateReady, "", "", "")
	if got := statusBar.buildA2AAgentsIndicator(); got != "A2A: 1/1" {
		t.Fatalf("after recovery: got %q, want %q", got, "A2A: 1/1")
	}
}

func TestInputStatusBar_RenderRightSegmentDropOrder(t *testing.T) {
	statusBar := NewInputStatusBar(agentStartupProvider())
	statusBar.config = config.DefaultConfig()
	statusBar.config.BrowserUse.Enabled = true
	statusBar.config.BrowserUse.Backend = config.BrowserBackendExtension
	statusBar.SetVersionInfo(tui.VersionInfo{Version: "0.186.0", GatewayVersion: "0.50.0"})

	tests := []struct {
		name      string
		width     int
		lineWidth int
		want      string
	}{
		{"wide fits everything", 80, 20, "cli v0.186.0 • gw v0.50.0 • ● Browser"},
		{"medium drops gateway version", 80, 45, "cli v0.186.0 • ● Browser"},
		{"tight drops cli version", 80, 58, "● Browser"},
		{"narrow keeps bare dot", 80, 70, "●"},
		{"no space at all", 80, 76, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := strings.TrimLeft(ansi.Strip(statusBar.renderRightSegment(tt.lineWidth)), " ")
			if got != tt.want {
				t.Fatalf("renderRightSegment(%d) = %q, want %q", tt.lineWidth, got, tt.want)
			}
		})
	}

	statusBar.SetScreenRecording(true)
	for _, tc := range []struct {
		lineWidth int
		want      string
	}{
		{20, "● REC • cli v0.186.0 • gw v0.50.0 • ● Browser"},
		{50, "● REC • ● Browser"},
		{62, "● REC • ●"},
		{66, "● REC"},
	} {
		if got := strings.TrimLeft(ansi.Strip(statusBar.renderRightSegment(tc.lineWidth)), " "); got != tc.want {
			t.Fatalf("recording renderRightSegment(%d) = %q, want %q", tc.lineWidth, got, tc.want)
		}
	}
	statusBar.SetScreenRecording(false)

	statusBar.config.BrowserUse.Enabled = false
	got := strings.TrimLeft(ansi.Strip(statusBar.renderRightSegment(20)), " ")
	if got != "cli v0.186.0 • gw v0.50.0" {
		t.Fatalf("without browser indicator got %q", got)
	}

	statusBar.SetVersionInfo(tui.VersionInfo{Version: "dev"})
	if got := strings.TrimLeft(ansi.Strip(statusBar.renderRightSegment(20)), " "); got != "cli dev" {
		t.Fatalf("dev build got %q", got)
	}
}

func TestInputStatusBar_QueueIndicator(t *testing.T) {
	tests := []struct {
		name          string
		backend       string
		isEmpty       bool
		size          int
		queueDisabled bool
		want          string
	}{
		{name: "empty queue has no indicator", isEmpty: true, size: 0, want: ""},
		{name: "one queued message", size: 1, want: icons.QueueIcon + " 1 queued"},
		{name: "several queued messages", size: 3, want: icons.QueueIcon + " 3 queued"},
		{name: "memory keeps the icon and count", backend: "memory", size: 2, want: icons.QueueIcon + " 2 queued"},
		{name: "empty durable queue still names the backend", backend: "redis", isEmpty: true, size: 0, want: "redis"},
		{name: "durable backend names the backend and count", backend: "redis", size: 3, want: "redis 3 queued"},
		{name: "sqlite backend names the backend", backend: "sqlite", size: 1, want: "sqlite 1 queued"},
		{name: "postgres backend names the backend", backend: "postgres", size: 4, want: "postgres 4 queued"},
		{name: "toggle off hides the indicator", size: 3, queueDisabled: true, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statusBar := newSelectableStatusBar()
			statusBar.styleProvider = agentStartupProvider()
			if tt.queueDisabled {
				statusBar.config.Composer.StatusBar.Indicators.Queue = false
			}
			queue := &convmocks.FakeMessageQueue{}
			queue.BackendNameReturns(tt.backend)
			queue.IsEmptyReturns(tt.isEmpty)
			queue.SizeReturns(tt.size)
			statusBar.SetMessageQueue(queue)

			got := ""
			for _, part := range statusBar.buildIndicatorParts("test-model") {
				if part.text == "" {
					continue
				}
				if strings.Contains(part.text, "queued") || part.text == tt.backend {
					got = part.text
					break
				}
			}
			if got != tt.want {
				t.Errorf("queue indicator = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestInputStatusBar_QueueIndicatorAccentColor(t *testing.T) {
	statusBar := newSelectableStatusBar()
	statusBar.styleProvider = agentStartupProvider()
	queue := &convmocks.FakeMessageQueue{}
	queue.IsEmptyReturns(false)
	queue.SizeReturns(2)
	statusBar.SetMessageQueue(queue)

	for _, part := range statusBar.buildIndicatorParts("test-model") {
		if !strings.Contains(part.text, "queued") {
			continue
		}
		if part.color != "#ff9e64" {
			t.Errorf("queue indicator color = %q, want the theme accent #ff9e64", part.color)
		}
		return
	}
	t.Fatal("queue indicator missing from indicator parts")
}

func TestInputStatusBar_QueueIndicatorUnreachableErrorColor(t *testing.T) {
	statusBar := newSelectableStatusBar()
	statusBar.styleProvider = agentStartupProvider()
	wantError := statusBar.styleProvider.GetThemeColor("error")
	queue := &convmocks.FakeMessageQueue{}
	queue.BackendNameReturns("redis")
	queue.IsEmptyReturns(false)
	queue.SizeReturns(2)
	queue.UnreachableReturns(true)
	statusBar.SetMessageQueue(queue)

	for _, part := range statusBar.buildIndicatorParts("test-model") {
		if !strings.Contains(part.text, "redis") {
			continue
		}
		if part.color != wantError {
			t.Errorf("unreachable queue indicator color = %q, want %q", part.color, wantError)
		}
		return
	}
	t.Fatal("queue indicator missing from indicator parts")
}

// TestInputStatusBar_QueueIndicatorRenderLifecycle pins the read-live-queue
// behavior: the segment appears as soon as an entry lands and is gone once the
// queue drains, without any extra event plumbing.
func TestInputStatusBar_QueueIndicatorRenderLifecycle(t *testing.T) {
	statusBar := newSelectableStatusBar()
	statusBar.styleProvider = agentStartupProvider()
	queue := &convmocks.FakeMessageQueue{}
	queue.IsEmptyReturns(false)
	queue.SizeReturns(2)
	statusBar.SetMessageQueue(queue)

	if bar := ansi.Strip(statusBar.Render()); !strings.Contains(bar, icons.QueueIcon+" 2 queued") {
		t.Errorf("rendered bar missing the queue indicator: %q", bar)
	}

	queue.IsEmptyReturns(true)
	queue.SizeReturns(0)
	if bar := ansi.Strip(statusBar.Render()); strings.Contains(bar, "queued") {
		t.Errorf("drained queue must drop the indicator, got %q", bar)
	}
}

func TestInputStatusBar_DurationShowsTheSessionWorkingTime(t *testing.T) {
	repo := &convmocks.FakeConversationRepository{}
	isb := NewInputStatusBar(nil)
	isb.conversationRepo = repo

	if got := isb.buildDurationIndicator(); got != "" {
		t.Fatalf("before the first run got %q, want nothing", got)
	}

	repo.GetActiveDurationReturns(65 * time.Second)
	if got := isb.buildDurationIndicator(); got != "1m5s" {
		t.Errorf("got %q, want 1m5s", got)
	}
}

func TestInputStatusBar_ShouldShowIndicator_Duration(t *testing.T) {
	cfg := config.DefaultConfig()
	isb := NewInputStatusBar(nil)
	isb.config = cfg

	if !isb.shouldShowIndicator("duration") {
		t.Error("the duration indicator must be enabled by default")
	}
	cfg.Composer.StatusBar.Indicators.Duration = false
	if isb.shouldShowIndicator("duration") {
		t.Error("composer.status_bar.indicators.duration=false must hide the indicator")
	}
}

func TestInputStatusBar_BuildWorkspaceIndicator(t *testing.T) {
	theme := &tuimocks.FakeTheme{}
	theme.GetDimColorReturns("dim")
	theme.GetAccentColorReturns("accent")
	theme.GetWarningColorReturns("warning")
	theme.GetErrorColorReturns("error")
	themeService := &tuimocks.FakeThemeService{}
	themeService.GetCurrentThemeReturns(theme)

	tests := []struct {
		name      string
		placement tui.SessionPlacement
		text      string
		color     string
	}{
		{name: "in process", placement: tui.SessionPlacement{}},
		{name: "on the local daemon", placement: tui.SessionPlacement{Daemon: true, Local: "laptop"}, text: icons.LocalSession + " laptop", color: "dim"},
		{name: "on another workspace", placement: tui.SessionPlacement{Daemon: true, Local: "laptop", Workspace: "k8s-dev"}, text: icons.RemoteSession + " k8s-dev", color: "accent"},
		{name: "on another workspace over a2a", placement: tui.SessionPlacement{Daemon: true, Local: "laptop", Workspace: "k8s-dev", Protocol: "a2a"}, text: icons.RemoteSession + " k8s-dev (a2a)", color: "accent"},
		{name: "teleporting", placement: tui.SessionPlacement{Daemon: true, Local: "laptop", Teleporting: "k8s-dev"}, text: icons.TeleportingSession + " k8s-dev", color: "warning"},
		{name: "teleporting over a2a", placement: tui.SessionPlacement{Daemon: true, Local: "laptop", Teleporting: "k8s-dev", TeleportProtocol: "a2a"}, text: icons.TeleportingSession + " k8s-dev (a2a)", color: "warning"},
		{name: "offline", placement: tui.SessionPlacement{Daemon: true, Local: "laptop", Offline: true}, text: icons.LocalSession + " laptop · offline", color: "error"},
		{name: "offline over a2a", placement: tui.SessionPlacement{Daemon: true, Local: "laptop", Workspace: "k8s-dev", Protocol: "a2a", Offline: true}, text: icons.RemoteSession + " k8s-dev (a2a) · offline", color: "error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := tui.NewApplicationState()
			state.SetSessionPlacement(tt.placement)
			statusBar := &InputStatusBar{stateManager: state, styleProvider: styles.NewProvider(themeService)}

			text, color := statusBar.buildWorkspaceIndicator()

			if text != tt.text || color != tt.color {
				t.Errorf("indicator = %q in %q, want %q in %q", text, color, tt.text, tt.color)
			}
		})
	}
}

func TestInputStatusBar_ArtifactsIndicatorFollowsTools(t *testing.T) {
	themeService := &tuimocks.FakeThemeService{}
	themeService.GetCurrentThemeReturns(&tuimocks.FakeTheme{})
	statusBar := &InputStatusBar{stateManager: tui.NewApplicationState(), styleProvider: styles.NewProvider(themeService), config: config.DefaultConfig()}

	parts := statusBar.buildIndicatorParts("mock/openai/gpt-4o")

	last := parts[len(parts)-1]
	if last.text != icons.SessionArtifacts+" artifacts" || last.action != tui.StatusIndicatorActionArtifacts {
		t.Fatalf("last indicator = %+v, want the artifacts entry", last)
	}
	statusBar.config.Composer.StatusBar.Indicators.Artifacts = false
	for _, part := range statusBar.buildIndicatorParts("mock/openai/gpt-4o") {
		if part.action == tui.StatusIndicatorActionArtifacts {
			t.Fatal("the artifacts indicator ignored its switch")
		}
	}
}

func TestInputStatusBar_RoomIndicator(t *testing.T) {
	statusBar := newSelectableStatusBar()
	roomPart := func() (indicatorPart, bool) {
		for _, part := range statusBar.buildIndicatorParts("test-model") {
			if part.action == tui.StatusIndicatorActionRoomSelection {
				return part, true
			}
		}
		return indicatorPart{}, false
	}
	if _, shown := roomPart(); shown {
		t.Fatal("a chat that cannot reach rooms shows no room indicator")
	}

	statusBar.EnableRooms()
	if part, _ := roomPart(); part.text != "Room: -" {
		t.Errorf("outside a room the indicator reads %q, want Room: -", part.text)
	}
	statusBar.SetRoom("release")
	if part, _ := roomPart(); part.text != "Room: #release" {
		t.Errorf("inside a room the indicator reads %q, want Room: #release", part.text)
	}
	statusBar.config.Composer.StatusBar.Indicators.Room = false
	if _, shown := roomPart(); shown {
		t.Fatal("the room indicator ignored its switch")
	}
}

// TestInputStatusBar_ActionAtFindsTheClickedIndicator pins the hit test on both
// rows of a wrapped bar and past a focused row's wider pill: a click on an
// indicator's text is its action, a click on the padding or below is none.
func TestInputStatusBar_ActionAtFindsTheClickedIndicator(t *testing.T) {
	for _, layout := range []struct {
		width   int
		focused bool
	}{{100, false}, {34, false}, {100, true}} {
		width := layout.width
		statusBar := newSelectableStatusBar()
		statusBar.width = width
		statusBar.styleProvider = styles.NewProvider(styles.NewThemeProvider())
		statusBar.EnableRooms()
		if layout.focused && !statusBar.Focus() {
			t.Fatal("the bar has actionable indicators to focus")
		}
		lines := strings.Split(ansi.Strip(statusBar.Render()), "\n")

		for text, want := range map[string]tui.StatusIndicatorAction{
			"Room: -":    tui.StatusIndicatorActionRoomSelection,
			"test-model": tui.StatusIndicatorActionModelSelection,
		} {
			row := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, text) })
			if row < 0 {
				t.Fatalf("width %d: %q is not rendered in %q", width, text, lines)
			}
			x := ansi.StringWidth(lines[row][:strings.Index(lines[row], text)])
			for _, column := range []int{x, x + len(text) - 1} {
				if got, ok := statusBar.ActionAt(column, row); !ok || got != want {
					t.Errorf("width %d: a click at column %d of row %d hit %v, want %v", width, column, row, got, want)
				}
			}
		}
		if _, ok := statusBar.ActionAt(0, 0); ok {
			t.Errorf("width %d: the left padding is no indicator", width)
		}
		if _, ok := statusBar.ActionAt(1, len(lines)); ok {
			t.Errorf("width %d: a row below the bar is no indicator", width)
		}
	}
}
