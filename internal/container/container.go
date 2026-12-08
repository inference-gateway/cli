package container

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sdk "github.com/inference-gateway/sdk"
	mockgateway "github.com/inference-gateway/tokenless/gateway"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	agentinfra "github.com/inference-gateway/cli/internal/agent/infrastructure"
	agentloop "github.com/inference-gateway/cli/internal/agent/loop"
	audio "github.com/inference-gateway/cli/internal/audio"
	browser "github.com/inference-gateway/cli/internal/browser"
	browserdomain "github.com/inference-gateway/cli/internal/browser/domain"
	browserinfra "github.com/inference-gateway/cli/internal/browser/infrastructure"
	computer "github.com/inference-gateway/cli/internal/computer"
	computerdomain "github.com/inference-gateway/cli/internal/computer/domain"
	computerinfra "github.com/inference-gateway/cli/internal/computer/infrastructure"
	accessibility "github.com/inference-gateway/cli/internal/computer/infrastructure/accessibility"
	clipboardtext "github.com/inference-gateway/cli/internal/computer/infrastructure/clipboard/text"
	cues "github.com/inference-gateway/cli/internal/computer/infrastructure/cues"
	vlm "github.com/inference-gateway/cli/internal/computer/infrastructure/vlm"
	conversation "github.com/inference-gateway/cli/internal/conversation"
	convdomain "github.com/inference-gateway/cli/internal/conversation/domain"
	convinfra "github.com/inference-gateway/cli/internal/conversation/infrastructure"
	daemon "github.com/inference-gateway/cli/internal/daemon"
	gateway "github.com/inference-gateway/cli/internal/gateway"
	githubissues "github.com/inference-gateway/cli/internal/github/issues"
	githubsetup "github.com/inference-gateway/cli/internal/github/setup"
	insights "github.com/inference-gateway/cli/internal/insights"
	adapters "github.com/inference-gateway/cli/internal/platform/adapters"
	containerruntime "github.com/inference-gateway/cli/internal/platform/container"
	llm "github.com/inference-gateway/cli/internal/platform/llm"
	logger "github.com/inference-gateway/cli/internal/platform/logger"
	memory "github.com/inference-gateway/cli/internal/platform/memory"
	storage "github.com/inference-gateway/cli/internal/platform/storage"
	telemetry "github.com/inference-gateway/cli/internal/platform/telemetry"
	plugins "github.com/inference-gateway/cli/internal/plugins"
	headless "github.com/inference-gateway/cli/internal/presentation/headless"
	shortcuts "github.com/inference-gateway/cli/internal/presentation/shortcuts"
	tui "github.com/inference-gateway/cli/internal/presentation/tui"
	approvalcoord "github.com/inference-gateway/cli/internal/presentation/tui/approvalcoord"
	chatcompletion "github.com/inference-gateway/cli/internal/presentation/tui/chatcompletion"
	daemonthread "github.com/inference-gateway/cli/internal/presentation/tui/daemonthread"
	directexec "github.com/inference-gateway/cli/internal/presentation/tui/directexec"
	loopback "github.com/inference-gateway/cli/internal/presentation/tui/loopback"
	statemanager "github.com/inference-gateway/cli/internal/presentation/tui/statemanager"
	styles "github.com/inference-gateway/cli/internal/presentation/tui/styles"
	toolcoordinator "github.com/inference-gateway/cli/internal/presentation/tui/toolcoordinator"
	toolformatter "github.com/inference-gateway/cli/internal/presentation/tui/toolformatter"
	a2a "github.com/inference-gateway/cli/internal/protocols/a2a"
	a2adomain "github.com/inference-gateway/cli/internal/protocols/a2a/domain"
	a2ainfra "github.com/inference-gateway/cli/internal/protocols/a2a/infrastructure"
	mcp "github.com/inference-gateway/cli/internal/protocols/mcp"
	mcpdomain "github.com/inference-gateway/cli/internal/protocols/mcp/domain"
	scheduler "github.com/inference-gateway/cli/internal/scheduler"
	scheddomain "github.com/inference-gateway/cli/internal/scheduler/domain"
	githubscheduler "github.com/inference-gateway/cli/internal/scheduler/githubscheduler"
	jobs "github.com/inference-gateway/cli/internal/scheduler/jobs"
	skills "github.com/inference-gateway/cli/internal/skills"
	tools "github.com/inference-gateway/cli/internal/tools"
	customtools "github.com/inference-gateway/cli/internal/tools/custom"
)

// RetryNotifier, when set, receives a short human-readable notice for each
// SDK-internal HTTP retry (e.g. "⏳ HTTP 502 - retrying in 10s (attempt 2)").
// The headless agent points it at its stdout notification stream so remote
// channels (Telegram) see progress during backoff. The chat TUI shows the
// same retries through the state manager's reconnecting indicator instead.
var RetryNotifier func(message string)

// ServiceContainer is the composition root that builds and owns every
// application dependency. backgroundTaskRegistry tracks every background job,
// the tokenizer is the token polyfill for providers without usage metrics,
// mcpStartupCancel aborts async MCP startup on Shutdown, and the chat services
// are built unconditionally with nil-safe A2A deps.
type ServiceContainer struct {
	sessionID convdomain.SessionID

	containerRuntime containerruntime.ContainerRuntime

	config        *config.Config
	loadConfig    func() (*config.Config, error)
	startupConfig *config.Config
	reloadMu      sync.Mutex

	conversationRepo       convdomain.ConversationRepository
	conversationOptimizer  convdomain.ConversationOptimizer
	sessionRolloverManager *conversation.SessionRollover
	modelService           convdomain.ModelService
	agent                  agentdomain.AgentService
	daemonOpts             *daemonthread.Options
	loopbackChat           bool
	daemonThread           *daemonthread.Thread
	roomsThread            *daemonthread.Thread
	toolService            agentdomain.ToolService
	approvalPolicy         agentdomain.ApprovalPolicy
	fileService            agentdomain.FileService
	imageService           agentdomain.ImageService
	emailSender            agentdomain.EmailSender
	speechService          agentdomain.SpeechService
	musicService           agentdomain.MusicService
	sfxService             agentdomain.SoundEffectService
	videoService           agentdomain.VideoService
	videoSfxService        agentdomain.VideoSoundEffectService
	transcriptionService   agentdomain.TranscriptionService
	imageAnnotator         agentdomain.ImageAnnotator
	pricingService         convdomain.PricingService
	telemetryRecorder      *telemetry.Recorder
	a2aAgentService        a2adomain.AgentCardService
	skillsService          agentdomain.SkillsService
	githubIssueService     agentdomain.GitHubIssueService
	messageQueue           convdomain.MessageQueue
	backgroundTaskRegistry scheddomain.BackgroundTaskRegistry
	jobSupervisor          *jobs.Supervisor
	a2aTaskTracker         *a2a.TaskTracker
	taskRetentionService   a2adomain.TaskRetentionService
	backgroundTaskService  a2adomain.BackgroundTaskService
	gatewayManager         *gateway.Supervisor
	gatewayTransport       http.RoundTripper
	mockGateway            *http.Server
	agentSupervisor        a2adomain.AgentSupervisor

	stateManager *statemanager.Store

	titleGenerator         *conversation.ConversationTitleGenerator
	suggestionRunner       *conversation.ChatSuggestionGenerator
	backgroundJobManager   *scheduler.TitleBackfill
	backgroundShellService *scheduler.BackgroundShellService
	memoryBackend          memory.MemoryBackend
	storage                storage.ConversationStorage
	stores                 *storage.Stores

	tokenizer *conversation.TokenizerService

	themeService tui.ThemeService

	shortcutRegistry *shortcuts.Registry
	insights         *insights.Generator

	toolRegistry     *tools.Registry
	mcpSupervisor    mcpdomain.Supervisor
	mcpStartupCancel context.CancelFunc

	approvalCoordinator      tui.ApprovalCoordinator
	chatCompletionRunner     *chatcompletion.Runner
	directExecutionService   tui.DirectExecutionService
	toolExecutionCoordinator tui.ToolExecutionCoordinator
	uiNotifier               *uiNotifierHolder
	browserDriver            browserdomain.BrowserDriver
	screenRecorder           *computer.ScreenRecorder
	screenControl            computerdomain.ScreenControl
	screenCues               computerdomain.ScreenCues
}

// uiNotifierHolder is a swap-once, read-many agentdomain.UINotifier. Producers
// capture it at construction and SetUINotifier stores the real notifier once
// before program.Run. atomic.Pointer keeps reads lock-free, and the seeded
// NoopUINotifier makes Notify always safe.
type uiNotifierHolder struct {
	inner atomic.Pointer[agentdomain.UINotifier]
}

func newUINotifierHolder() *uiNotifierHolder {
	h := &uiNotifierHolder{}
	var noop agentdomain.UINotifier = agentdomain.NoopUINotifier{}
	h.inner.Store(&noop)
	return h
}

func (h *uiNotifierHolder) Notify(event any) {
	(*h.inner.Load()).Notify(event)
}

func (h *uiNotifierHolder) set(n agentdomain.UINotifier) {
	if n == nil {
		n = agentdomain.NoopUINotifier{}
	}
	h.inner.Store(&n)
}

// NewServiceContainer creates a new service container with all dependencies
func NewServiceContainer(cfg *config.Config) *ServiceContainer {
	return newServiceContainer(cfg, nil, false)
}

// NewLoopbackChatContainer builds the container of an infer chat session whose
// in-process agent runs are rendered through AG-UI: the chat reads each run
// back from the frames the serve worker would write, the path a daemon chat takes.
func NewLoopbackChatContainer(cfg *config.Config) *ServiceContainer {
	return newServiceContainer(cfg, nil, true)
}

// NewDaemonChatContainer builds the container of an infer chat --daemon
// session: its agent, models and conversations live on a thread of the local
// daemon in opts' project, so the chat starts no agent, gateway, MCP server or
// A2A agent of its own.
func NewDaemonChatContainer(cfg *config.Config, opts daemonthread.Options) *ServiceContainer {
	return newServiceContainer(cfg, &opts, false)
}

func newServiceContainer(cfg *config.Config, daemonOpts *daemonthread.Options, loopbackChat bool) *ServiceContainer {
	sessionID := convdomain.GenerateSessionID()

	containerRuntime, err := containerruntime.NewContainerRuntime(
		string(sessionID),
		containerruntime.RuntimeType(cfg.ContainerRuntime.Type),
	)
	if err != nil {
		logger.Warn("failed to initialize container runtime, continuing without container support", "error", err)
	}

	container := &ServiceContainer{
		sessionID:        sessionID,
		config:           cfg,
		containerRuntime: containerRuntime,
		uiNotifier:       newUINotifierHolder(),
		daemonOpts:       daemonOpts,
		loopbackChat:     loopbackChat,
	}

	cfg.SetConfigDir(config.ResolveConfigDir())
	useMainAgentPrompt(cfg)

	container.gatewayTransport = gateway.Transport(cfg.Gateway.TLS)
	a2ainfra.UseGatewayCredential(cfg.Gateway.URL, cfg.Gateway.APIKey, container.gatewayTransport)

	if cfg.Gateway.Mock && daemonOpts == nil {
		container.startMockGateway()
	}

	container.initializeGatewayManager()
	container.initializeStateManager()
	container.initializeDomainServices()
	container.initializeAgentSupervisor()
	container.initializeServices()
	container.initializeUIComponents()
	container.initializeExtensibility()

	return container
}

// SetUINotifier swaps in the real (program-backed) UI notifier. cmd/chat.go calls
// it once, after tea.NewProgram and before program.Run, so every background
// producer that captured the holder at construction begins pushing into the live
// Bubble Tea loop. Safe to call from any goroutine. Before it runs, producers
// push to the no-op default.
func (c *ServiceContainer) SetUINotifier(n agentdomain.UINotifier) {
	c.uiNotifier.set(n)
}

// initializeBrowserTools constructs the browser-use driver (a thin extension
// adapter, or a lazily-launched Playwright session) and registers the browser
// tools against it. The extension adapter reaches the opentask extension
// through the infer daemon, which hosts the binding and is started on demand.
func (c *ServiceContainer) initializeBrowserTools() {
	buCfg := &c.config.BrowserUse
	if !buCfg.Enabled {
		return
	}

	if buCfg.Backend == config.BrowserBackendExtension {
		c.browserDriver = browserinfra.NewExtensionDriver(buCfg, browserinfra.NewExtensionClient(buCfg.Extension, c.uiNotifier, daemon.EnsureRunning).Request)
	} else {
		c.browserDriver = browserinfra.NewSession(buCfg)
	}

	c.toolRegistry.RegisterTools(browser.NewTools(c.config, c.browserDriver))
}

// RouteBrowserRequests rebuilds the extension browser tools over request instead
// of the extension client's socket, so a headless serve worker relays browser frames
// through its host and binds no port. Call it before the first run. No-op unless
// the extension backend is selected.
func (c *ServiceContainer) RouteBrowserRequests(request func(ctx context.Context, id string, frame json.RawMessage) (json.RawMessage, error)) {
	if c.browserDriver == nil || c.config.BrowserUse.Backend != config.BrowserBackendExtension {
		return
	}
	c.browserDriver = browserinfra.NewExtensionDriver(&c.config.BrowserUse, request)
	c.toolRegistry.RegisterTools(browser.NewTools(c.config, c.browserDriver))
}

// NewPanel builds the panel a headless serve worker answers its panel frames
// with, over the worker's own conversation, skills, tools, models and modes.
func (c *ServiceContainer) NewPanel(out io.Writer) *headless.Panel {
	return headless.NewPanel(headless.PanelDeps{
		Conversations: c.conversationRepo,
		Skills:        c.skillsService,
		Shortcuts:     c.shortcutRegistry,
		Jobs:          c.backgroundTaskRegistry,
		A2ATasks:      c.backgroundTaskService,
		Issues:        c.GetGitHubIssueService(),
		Files:         c.fileService,
		Tools:         c.toolService,
		Approval:      c.approvalPolicy,
		Models:        c.modelService,
		Modes:         c.stateManager,
		History:       c.GetShellHistoryStorage(),
		Storage:       c.storage,
		Completer:     llm.New(c.createRawSDKClient()),
		DefaultModel:  c.config.Agent.Model,
		ArtifactsDir:  c.config.SessionArtifactsDir,
		MediaDir:      mediaRoot,
		TransfersDir:  config.UserArtifactsDir,
		MaxArtifact:   c.config.Daemon.MaxArtifactBytes(),
		MaxDownload:   c.config.Daemon.MaxDownloadBytes(),
		Frames:        c.toolRegistry.FrameSource,
		Screen:        c.screenControl,
		Queue:         c.messageQueue,
		MainAgents:    c.agent,
	}, out)
}

// initializeGatewayManager creates the gateway manager (but does not start it)
// Commands that need the gateway should call gatewayManager.EnsureStarted() explicitly
func (c *ServiceContainer) initializeGatewayManager() {
	c.gatewayManager = gateway.NewSupervisor(c.sessionID, c.config, c.containerRuntime)
}

// startMockGateway serves the mock gateway, rewriting Gateway.URL to it and
// forcing Gateway.Run off.
func (c *ServiceContainer) startMockGateway() {
	server, url, err := serveMockGateway()
	if err != nil {
		panic(fmt.Sprintf("mock gateway mode: %v", err))
	}
	c.mockGateway = server
	c.config.Gateway.URL = url
	c.config.Gateway.Run = false
	logger.Info("mock gateway mode enabled", "url", c.config.Gateway.URL)
}

// serveMockGateway serves a scenario library (github.com/inference-gateway/tokenless)
// on an ephemeral localhost port and returns the server and its URL.
// INFER_GATEWAY_MOCK_SCENARIOS overrides the embedded library with an
// app-owned scenarios YAML file, so non-Go apps that spawn infer can ship
// their own test scenarios.
func serveMockGateway() (*http.Server, string, error) {
	defs := mockgateway.Default()
	if path := os.Getenv("INFER_GATEWAY_MOCK_SCENARIOS"); path != "" {
		loaded, err := mockgateway.LoadFile(path)
		if err != nil {
			return nil, "", fmt.Errorf("INFER_GATEWAY_MOCK_SCENARIOS: %w", err)
		}
		defs = loaded
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", fmt.Errorf("failed to listen: %w", err)
	}
	server := &http.Server{Handler: mockgateway.New(defs)}
	go func() { _ = server.Serve(ln) }()
	return server, "http://" + ln.Addr().String(), nil
}

// initializeAgentSupervisor creates the A2A agent supervisor if A2A is enabled
func (c *ServiceContainer) initializeAgentSupervisor() {
	if !c.config.IsA2AToolsEnabled() || c.daemonOpts != nil {
		return
	}

	agentsPath := config.ResolveAgentsPath()
	agentsConfig, err := config.LoadAgents(agentsPath)
	if err != nil {
		logger.Warn("failed to load agents configuration", "error", err)
		return
	}

	if agentCount := len(a2a.SupervisedAgents(c.config, agentsConfig)); agentCount > 0 {
		c.stateManager.InitializeAgentReadiness(agentCount)
	}

	c.agentSupervisor = a2a.NewAgentSupervisor(c.sessionID, c.config, agentsConfig, c.containerRuntime, c.a2aAgentService)

	c.agentSupervisor.SetStatusCallback(func(agentName string, state a2adomain.AgentState, message string, url string, image string) {
		c.stateManager.UpdateAgentStatus(agentName, state, message, url, image)
		c.uiNotifier.Notify(tui.AgentStatusUpdateEvent{
			AgentName: agentName,
			State:     state,
			Message:   message,
			URL:       url,
			Image:     image,
		})
	})

	c.agentSupervisor.SetPullProgressCallback(func(name string, done, total int) {
		c.stateManager.UpdateAgentPullProgress(name, done, total)
		c.uiNotifier.Notify(tui.AgentStatusUpdateEvent{AgentName: name, State: a2adomain.AgentStatePullingImage})
	})

}

// initializeA2A builds the A2A context's session services and registers its
// tools. The agent card service and the task tracker exist even with A2A off:
// the system prompt lists the configured agents, and conversation clear and
// switch always reset the tracker.
func (c *ServiceContainer) initializeA2A() {
	c.a2aAgentService = a2ainfra.NewAgentCardClient(c.config)
	c.a2aTaskTracker = a2a.NewTaskTracker(c.jobSupervisor)
	if c.config.IsA2AToolsEnabled() {
		c.taskRetentionService = a2a.NewTaskRetentionService(c.config.A2A.Task.CompletedTaskRetention)
		c.backgroundTaskService = a2a.NewBackgroundTaskService(c.a2aTaskTracker, c.jobSupervisor)
	}
	c.toolRegistry.RegisterTools(a2a.NewTools(c.config, c.a2aTaskTracker, c.backgroundTaskRegistry, c.taskRetentionService))
}

// useMainAgentPrompt starts a chat as the main agent: an empty
// prompts.agent.system_prompt takes the body of the main agent the project
// resolves, while a set one (prompts.yaml, a worker's env) overrides it.
func useMainAgentPrompt(cfg *config.Config) {
	if cfg.Prompts.Agent.SystemPrompt == "" {
		cfg.Prompts.Agent.SystemPrompt = tools.MainAgentPrompt("")
	}
}

// registerCustomTools registers the user's custom tools from tools.custom_dir.
// They register before the Markdown subagents load, so a subagent may list
// them, and never take a built-in tool's name, even one config switches off.
func (c *ServiceContainer) registerCustomTools() {
	builtins := slices.Concat(tools.ToolNames(), a2a.ToolNames(), browser.ToolNames(), computer.ToolNames())
	c.toolRegistry.RegisterTools(customtools.NewTools(c.config, builtins))
}

// initializeMCPSupervisor creates the MCP supervisor and starts its servers if enabled
func (c *ServiceContainer) initializeMCPSupervisor() {
	if !c.config.MCP.Enabled || c.daemonOpts != nil {
		return
	}
	if names, listed := os.LookupEnv(scheddomain.EnvMCPServers); listed {
		c.config.MCP.Servers = mcp.SelectServers(c.config.MCP.Servers, strings.FieldsFunc(names, func(r rune) bool { return r == ',' }))
	}

	c.mcpSupervisor = mcp.NewSupervisor(c.sessionID, &c.config.MCP, c.containerRuntime, c.uiNotifier)

	hasServersToStart := c.hasAutoStartMCPServers()
	if !hasServersToStart {
		return
	}

	logger.Info("starting MCP servers in background...")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	c.mcpStartupCancel = cancel
	go func() {
		defer cancel()

		if err := c.mcpSupervisor.StartServers(ctx); err != nil {
			logger.Warn("some MCP servers failed to start", "error", err)
		}
	}()
}

// hasAutoStartMCPServers checks if any MCP servers are configured for auto-start
func (c *ServiceContainer) hasAutoStartMCPServers() bool {
	for _, server := range c.config.MCP.Servers {
		if server.Run && server.Enabled {
			return true
		}
	}
	return false
}

// openDaemonThread opens the daemon chat's thread, whose session leases tell
// it where the session runs. An in-process chat has none.
func (c *ServiceContainer) openDaemonThread(stores *storage.Stores) {
	if c.daemonOpts == nil {
		return
	}
	var leases agentdomain.LeaseStore
	if stores != nil {
		leases = stores.Leases
	}
	c.daemonThread = daemonthread.New(c.config, *c.daemonOpts, leases)
	c.daemonThread.SetNotifier(c.uiNotifier)
}

// initializeDomainServices creates and wires domain service implementations
func (c *ServiceContainer) initializeDomainServices() { // nolint:funlen
	c.fileService = agentinfra.NewFileService()
	c.imageService = agentinfra.NewImageService(c.config, c.createRawSDKClient())
	c.emailSender = agentinfra.NewEmailSender(c.config)
	c.speechService = agentinfra.NewSpeechService(c.config, c.createRawSDKClient())
	c.musicService = agentinfra.NewMusicService(c.config, c.createRawSDKClient())
	c.sfxService = agentinfra.NewSFXService(c.config, c.createRawSDKClient())
	c.videoService = agentinfra.NewVideoService(c.config, c.createRawSDKClient())
	c.videoSfxService = agentinfra.NewVideoSFXService(c.config, c.gatewayEndpoint())
	c.transcriptionService = agentinfra.NewTranscriptionService(c.config, c.gatewayEndpoint())

	c.initializeMCPSupervisor()

	c.initializeMessageQueue()

	c.ensureBackgroundTaskRegistry()
	c.memoryBackend = memory.NewMemoryBackend(c.config)

	storageConfig := storage.NewStorageFromConfig(c.config)
	stores, err := storage.NewStorage(storageConfig)
	if stores != nil && c.config.Scheduler.Backend == config.SchedulerBackendGitHub {
		stores.ScheduledJobs = githubscheduler.NewStore(stores.ScheduledJobs, &githubsetup.RealRunner{}, c.config.Scheduler.GitHub, c.config.Agent.Model)
	}
	c.stores = stores
	c.openDaemonThread(stores)

	if c.daemonThread != nil {
		c.modelService = daemonthread.NewModels(c.daemonThread)
	} else {
		c.modelService = conversation.NewHTTPModelService(c.createRawSDKClient())
	}

	c.imageAnnotator = c.createImageAnnotator()
	c.toolRegistry = tools.NewRegistry(c.config, tools.RegistryDeps{
		Image:             c.imageService,
		Speech:            c.speechService,
		Music:             c.musicService,
		SoundEffects:      c.sfxService,
		Video:             c.videoService,
		VideoSoundEffects: c.videoSfxService,
		Transcription:     c.transcriptionService,
		Email:             c.emailSender,
		BackgroundShells:  c.BackgroundShellService(),
		ImageAnnotator:    c.imageAnnotator,
		BackgroundTasks:   c.backgroundTaskRegistry,
		Stores:            stores,
		Models:            c.modelService,
	})
	c.initializeA2A()
	c.registerCustomTools()
	c.toolRegistry.LoadMarkdownAgents()
	c.screenRecorder = computer.NewScreenRecorder(c.config, c.uiNotifier, c.backgroundTaskRegistry)
	if c.config.ComputerUse.Enabled {
		c.screenCues = cues.NewShell()
		c.screenControl = computer.NewScreenControl(c.config, c.uiNotifier, c.screenCues)
	}
	c.toolRegistry.RegisterTools(computer.NewTools(c.config, c.toolRegistry, c.imageAnnotator, c.screenRecorder, c.uiNotifier, c.screenControl, c.screenCues))
	c.toolRegistry.SetMemoryBackend(c.memoryBackend)

	for name, srcCfg := range c.config.Vision.Sources {
		c.toolRegistry.RegisterFrameSource(name, agentinfra.NewDirectoryFrameSource(name, srcCfg, c.imageService))
	}

	styleProvider := styles.NewProvider(c.themeService)
	toolFormatterService := toolformatter.NewToolFormatterService(c.toolRegistry, styleProvider)
	toolFormatterService.SetMaxResultBytes(c.config.Tools.MaxResultBytes)

	groupStore := c.initializeConversationRepository(stores, storageConfig, toolFormatterService, err)

	if c.jobSupervisor != nil {
		c.jobSupervisor.SetConversationRepo(c.conversationRepo)
	}

	skillsSvc := skills.New(c.config)
	if err := skillsSvc.Load(context.Background()); err != nil {
		logger.Warn("failed to load skills", "error", err)
	}
	c.skillsService = skillsSvc
	c.toolRegistry.SetSkillsService(skillsSvc)

	c.telemetryRecorder = telemetry.New(telemetry.Options{
		Enabled:           c.config.Telemetry.Enabled,
		Dir:               config.TelemetryDir(),
		SessionID:         string(c.sessionID),
		OTLPEndpoint:      c.config.Telemetry.OTLP.Endpoint,
		OTLPHeaders:       c.config.Telemetry.OTLP.Headers,
		OTLPInterval:      time.Duration(c.config.Telemetry.OTLP.Interval) * time.Second,
		ReceiverAddress:   c.config.Telemetry.ReceiverAddress,
		Cost:              c.GetPricingService().CalculateCost,
		AttrSessionIDKey:  c.config.Telemetry.AttrSessionIDKey,
		AttrToolCallIDKey: c.config.Telemetry.AttrToolCallIDKey,
	})

	if c.config.Tools.Enabled || c.config.IsA2AToolsEnabled() {
		llmToolService := tools.NewService(c.config, c.toolRegistry)
		c.toolService = llmToolService
	} else {
		c.toolService = tools.NewNoOpService()
	}
	if c.telemetryRecorder != nil {
		c.toolService = telemetry.NewToolService(c.toolService, c.telemetryRecorder)
	}
	c.approvalPolicy = agentloop.NewStandardApprovalPolicy(c.config, c.stateManager, c.toolService)

	if c.tokenizer == nil {
		c.tokenizer = conversation.NewTokenizerService(conversation.DefaultTokenizerConfig())
	}

	summaryClient := c.createRawSDKClient()
	c.conversationOptimizer = conversation.NewConversationOptimizer(conversation.OptimizerConfig{
		Enabled:           c.config.Compact.Enabled,
		AutoAt:            c.config.Compact.AutoAt,
		BufferSize:        2,
		KeepFirstMessages: c.config.Compact.KeepFirstMessages,
		Strategy:          c.config.Compact.Strategy,
		Client:            summaryClient,
		Config:            c.config,
		Tokenizer:         c.tokenizer,
		Repo:              c.conversationRepo,
		RestoreContext:    agentloop.SkillRestorer(c.skillsService),
	})

	if c.config.Compact.Enabled && c.daemonThread == nil {
		if persistentRepo, ok := c.conversationRepo.(*conversation.PersistentConversationRepository); ok {
			c.sessionRolloverManager = conversation.NewSessionRollover(
				c.config,
				c.conversationOptimizer,
				persistentRepo,
				c.tokenizer,
				groupStore,
			)
		}
	}

	c.githubIssueService = githubissues.New()

	if c.daemonThread != nil {
		c.agent = daemonthread.NewAgent(c.daemonThread, c.conversationRepo, c.messageQueue, c.stateManager, c.modelService)
		c.initializeBrowserTools()
		return
	}

	agentClient := adapters.NewAnthropicMessages(c.createAgentSDKClient())
	agentImpl := agentloop.NewAgent(
		agentClient,
		c.toolService,
		c.approvalPolicy,
		c.config,
		c.conversationRepo,
		func() string { return a2a.AgentsPromptSection(c.a2aAgentService) },
		c.skillsService,
		c.messageQueue,
		c.stateManager,
		c.conversationOptimizer,
		c.backgroundTaskRegistry,
		c.GetSessionRollover(),
		c.tokenizer,
		c.hookCommandProvider(),
		func() string { return plugins.InstructionsBlock(c.config) },
	)
	agentImpl.SetMemoryBackend(c.memoryBackend)
	agentImpl.SetTelemetryRecorder(c.telemetryRecorder)
	agentImpl.SetCurrentModelFn(c.modelService.GetCurrentModel)
	agentImpl.SetSelectModelFn(c.modelService.SelectModel)
	agentImpl.SetMainAgentResolver(os.Getenv(scheddomain.EnvMainAgent), func(name string) (agentdomain.MainAgent, error) {
		return tools.ResolveMainAgent("", name)
	})
	c.agent = agentImpl
	if c.loopbackChat {
		c.agent = loopback.New(agentImpl, c.conversationRepo, c.backgroundTaskRegistry.Snapshot)
	}

	c.initializeBrowserTools()
}

// initializeConversationRepository wires the conversation repository: over
// the daemon thread's storage in a daemon chat, else over the configured
// storage backend. It returns the SessionGroupStorage rollover uses.
func (c *ServiceContainer) initializeConversationRepository(
	stores *storage.Stores,
	storageConfig storage.StorageConfig,
	toolFormatterService *toolformatter.ToolFormatterService,
	err error,
) storage.SessionGroupStorage {
	if c.daemonThread == nil {
		return c.initializeStorageBackend(stores, storageConfig, toolFormatterService, err)
	}
	daemonStorage := daemonthread.NewStorage(c.daemonThread)
	c.storage = daemonStorage
	persistentRepo := conversation.NewPersistentConversationRepository(toolFormatterService, c.PricingService(), daemonStorage)
	persistentRepo.SetOrigin(sessionOrigin(c.config.Subagent))
	c.conversationRepo = persistentRepo
	return storage.NewMemorySessionGroupStorage()
}

// initializeStorageBackend wires the conversation repository for the configured
// storage backend and returns the matching SessionGroupStorage. When the
// backend fails to initialize, falls back to in-memory conversation storage
// (or panics on an explicit, non-default backend so the user gets a clear
// signal that the configuration is broken).
func (c *ServiceContainer) initializeStorageBackend(
	stores *storage.Stores,
	storageConfig storage.StorageConfig,
	toolFormatterService *toolformatter.ToolFormatterService,
	err error,
) storage.SessionGroupStorage {
	if err != nil {
		c.handleStorageInitFailure(storageConfig, toolFormatterService, err)
		return storage.NewMemorySessionGroupStorage()
	}

	c.storage = stores.Conversations
	persistentRepo := conversation.NewPersistentConversationRepository(toolFormatterService, c.PricingService(), stores.Conversations)
	persistentRepo.SetOrigin(sessionOrigin(c.config.Subagent))
	c.conversationRepo = persistentRepo
	logger.Info("initialized conversation storage", "type", storageConfig.Type)

	titleClient := c.createRawSDKClient()
	c.titleGenerator = conversation.NewConversationTitleGenerator(titleClient, stores.Conversations, c.config)
	c.backgroundJobManager = scheduler.NewTitleBackfill(c.titleGenerator, c.config)

	persistentRepo.SetTitleGenerator(c.titleGenerator)
	persistentRepo.SetA2ATaskTracker(c.a2aTaskTracker)

	if gs, ok := stores.Conversations.(storage.SessionGroupStorage); ok {
		return gs
	}

	logger.Warn("storage backend does not implement SessionGroupStorage, falling back to in-memory group store",
		"type", storageConfig.Type)
	return storage.NewMemorySessionGroupStorage()
}

// handleStorageInitFailure panics on explicit-backend failure (so the user
// sees a clear configuration error) and falls back to in-memory conversation
// storage on the implicit default path.
func (c *ServiceContainer) handleStorageInitFailure(
	storageConfig storage.StorageConfig,
	toolFormatterService *toolformatter.ToolFormatterService,
	err error,
) {
	if c.config.Storage.Enabled && storageConfig.Type != config.StorageTypeMemory {
		logger.Error("storage backend initialization failed",
			"error", err,
			"type", storageConfig.Type,
			"enabled", c.config.Storage.Enabled)
		logger.Error("storage backend is not available; "+
			"either fix the configuration or disable storage by setting 'storage.enabled: false'",
			"type", storageConfig.Type)
		panic(fmt.Sprintf("Failed to initialize storage backend '%s': %v\n\n"+
			"To use in-memory storage instead, set:\n"+
			"  storage.enabled: false\n\n"+
			"Or use an alternative storage backend:\n"+
			"  storage.type: postgres  # or redis", storageConfig.Type, err))
	}

	logger.Warn("using in-memory conversation storage (conversations will not be persisted)")
	c.conversationRepo = conversation.NewInMemoryConversationRepository(toolFormatterService, c.PricingService())
}

// initializeMessageQueue picks the message queue backend for queue.type. Memory
// is the process-local default. sqlite, postgres and redis use their storage
// settings so queued work survives restarts and can be shared. A backend that
// fails to open aborts startup instead of falling back to memory.
func (c *ServiceContainer) initializeMessageQueue() {
	backend := c.config.Queue.Type
	if backend == "" {
		backend = config.QueueTypeMemory
	}

	if backend == config.QueueTypeMemory {
		c.messageQueue = convinfra.NewMessageQueueService()
		return
	}

	queue, err := c.newDurableQueue(backend)
	if err != nil {
		logger.Error("message queue backend is not available", "error", err, "type", string(backend))
		panic(fmt.Sprintf("failed to initialize message queue backend %q: %v\n\nTo use the default in-memory queue instead, set:\n  queue.type: memory", backend, err))
	}
	c.messageQueue = queue
}

// newDurableQueue builds the sqlite, postgres or redis adapter, reusing the
// matching storage.<type> connection settings so the queue never grows a
// second host/port/password block. The scope is resolved once: the explicit
// queue.name, else this process's session ID, so it never drifts mid-run.
func (c *ServiceContainer) newDurableQueue(backend config.QueueType) (convdomain.MessageQueue, error) {
	name := cmp.Or(c.config.Queue.Name, string(c.sessionID))
	interval := c.config.Queue.ResolvePollInterval()
	wake := func() { c.uiNotifier.Notify(agentdomain.DrainQueueEvent{}) }

	switch backend {
	case config.QueueTypeSQLite:
		path := c.config.Storage.SQLite.Path
		if path == "" {
			path = storage.DefaultSQLitePath()
		}
		return convinfra.NewSQLiteMessageQueue(storage.SQLiteConfig{Path: path}, name, interval, wake)
	case config.QueueTypePostgres:
		pg := c.config.Storage.Postgres
		return convinfra.NewPostgresMessageQueue(storage.PostgresConfig{
			Host:     pg.Host,
			Port:     pg.Port,
			Database: pg.Database,
			Username: pg.Username,
			Password: pg.Password,
			SSLMode:  pg.SSLMode,
		}, name, interval, wake)
	case config.QueueTypeRedis:
		conn := c.config.Storage.Redis
		return convinfra.NewRedisMessageQueue(storage.RedisConfig{
			Host:     conn.Host,
			Port:     conn.Port,
			Password: conn.Password,
			Database: conn.DB,
		}, name, interval, wake)
	default:
		return nil, fmt.Errorf("unsupported queue backend: %s", backend)
	}
}

// initializeStateManager creates the state manager before domain services need it
func (c *ServiceContainer) initializeStateManager() {
	debugMode := c.config.Logging.Debug
	stateManager := statemanager.NewStore(debugMode)
	stateManager.SetStallThreshold(time.Duration(c.config.Client.StallThresholdSec) * time.Second)
	c.stateManager = stateManager
}

// initializeServices creates the new improved services
func (c *ServiceContainer) initializeServices() {
	c.initializeChatOrchestrationServices()
}

// initializeChatOrchestrationServices wires the services extracted from the
// monolithic ChatHandler. All deps from earlier init phases must
// be in place by the time this runs.
func (c *ServiceContainer) initializeChatOrchestrationServices() {
	c.approvalCoordinator = approvalcoord.NewService(approvalcoord.Options{
		AgentService:     c.agent,
		ConversationRepo: c.conversationRepo,
		StateStore:       c.stateManager,
	})

	c.chatCompletionRunner = chatcompletion.NewRunner(chatcompletion.Options{
		AgentService:     c.agent,
		ConversationRepo: c.conversationRepo,
		ModelService:     c.modelService,
		StateStore:       c.stateManager,
	})

	c.directExecutionService = directexec.NewService(directexec.Options{
		ConversationRepo:       c.conversationRepo,
		ToolService:            c.toolService,
		StateStore:             c.stateManager,
		BackgroundShellService: c.BackgroundShellService(),
	})

	c.toolExecutionCoordinator = toolcoordinator.NewCoordinator(toolcoordinator.Options{
		ConversationRepo: c.conversationRepo,
		StateStore:       c.stateManager,
		DirectExec:       c.directExecutionService,
	})
}

// initializeUIComponents creates UI components and theme
func (c *ServiceContainer) initializeUIComponents() {
	themeProvider := styles.NewThemeProvider()

	if configuredTheme := c.config.GetTheme(); configuredTheme != "" {
		if err := themeProvider.SetTheme(configuredTheme); err != nil {
			logger.Warn("failed to set configured theme, using default", "theme", configuredTheme, "error", err)
		}
	}

	c.themeService = themeProvider
}

// initializeExtensibility sets up extensible systems
func (c *ServiceContainer) initializeExtensibility() {
	c.shortcutRegistry = shortcuts.NewRegistry()
	c.registerDefaultCommands()
}

// registerDefaultCommands registers the built-in commands
func (c *ServiceContainer) registerDefaultCommands() {
	c.shortcutRegistry.Register(shortcuts.NewClearShortcut(c.conversationRepo, c.a2aTaskTracker))
	c.shortcutRegistry.Register(shortcuts.NewCompactShortcut(c.conversationRepo))
	c.shortcutRegistry.Register(shortcuts.NewCopyShortcut(c.conversationRepo, clipboardtext.NewWriter()))
	c.shortcutRegistry.Register(shortcuts.NewContextShortcut(c.conversationRepo, c.modelService, c.tokenizer))
	c.shortcutRegistry.Register(shortcuts.NewCostShortcut(c.conversationRepo))
	c.shortcutRegistry.Register(shortcuts.NewExitShortcut())
	c.shortcutRegistry.Register(shortcuts.NewReloadShortcut(c.ReloadConfig))
	c.shortcutRegistry.Register(shortcuts.NewEffortShortcut(c.agent, c.modelService))
	c.shortcutRegistry.Register(shortcuts.NewSwitchShortcut(c.modelService))
	c.shortcutRegistry.Register(shortcuts.NewThemeShortcut(c.themeService))
	c.shortcutRegistry.Register(shortcuts.NewToolsShortcut())
	c.shortcutRegistry.Register(shortcuts.NewHelpShortcut(c.shortcutRegistry))
	c.shortcutRegistry.Register(shortcuts.NewDiffShortcut())
	c.shortcutRegistry.Register(shortcuts.NewExplorerShortcut())
	c.shortcutRegistry.Register(shortcuts.NewWorkspacesShortcut())
	c.shortcutRegistry.Register(shortcuts.NewArtifactsShortcut())
	c.shortcutRegistry.Register(shortcuts.NewTeleportShortcut(c.config.Daemon.Workspaces))
	c.shortcutRegistry.Register(shortcuts.NewReleaseNotesShortcut())
	c.shortcutRegistry.Register(shortcuts.NewStatsShortcut())
	c.shortcutRegistry.Register(shortcuts.NewTracesShortcut())

	if c.stores != nil {
		c.insights = insights.New(llm.New(c.newSDKClient(&sdk.RetryConfig{}, 0)), c.config, c.stores.Conversations, c.modelService)
	}

	if persistentRepo, ok := c.conversationRepo.(*conversation.PersistentConversationRepository); ok {
		c.shortcutRegistry.Register(shortcuts.NewConversationSelectShortcut())
		c.shortcutRegistry.Register(shortcuts.NewNewShortcut(persistentRepo, c.a2aTaskTracker))
	}

	c.shortcutRegistry.Register(shortcuts.NewInitShortcut(c.config))

	c.shortcutRegistry.Register(shortcuts.NewA2ATaskManagementShortcut())

	if c.config.IsAgentToolEnabled() {
		c.shortcutRegistry.Register(shortcuts.NewAgentsShortcut())
	}

	if c.config.IsSpeechToTextEnabled() {
		c.shortcutRegistry.Register(shortcuts.NewVoiceShortcut(
			c.config.SpeechToText,
			audio.NewRecorder(c.config.SpeechToText),
			c.transcriptionService,
		))
	}

	var completer llm.Completer
	if c.daemonThread != nil {
		completer = daemonthread.NewCompleter(c.daemonThread)
	} else {
		completer = llm.New(c.createRawSDKClient())
	}
	configDirs := config.ConfigLookupDirs()
	if err := c.shortcutRegistry.LoadCustomShortcuts(configDirs, completer, c.modelService, c.imageService, c.toolService); err != nil {
		logger.Error("failed to load custom shortcuts", "error", err, "config_dirs", configDirs)
	}
}

func (c *ServiceContainer) GetConversationRepository() convdomain.ConversationRepository {
	return c.conversationRepo
}

func (c *ServiceContainer) GetConversationOptimizer() convdomain.ConversationOptimizer {
	return c.conversationOptimizer
}

// GetSessionRollover returns nil (not a typed nil) when rollover is
// off, so callers can nil-check the interface.
func (c *ServiceContainer) GetSessionRollover() convdomain.SessionRollover {
	if c.sessionRolloverManager == nil {
		return nil
	}
	return c.sessionRolloverManager
}

// GetTokenEstimator returns the shared tokenizer.
func (c *ServiceContainer) GetTokenEstimator() convdomain.TokenEstimator {
	return c.tokenizer
}

// hookCommandProvider merges enabled plugin hooks into the user's hooks, or
// returns the user's hooks alone when plugins are off.
func (c *ServiceContainer) hookCommandProvider() agentdomain.HookCommandProvider {
	if pluginProvider := plugins.NewPluginHookCommandProvider(c.config); pluginProvider != nil {
		return pluginProvider
	}
	return c.config.Hooks
}

func (c *ServiceContainer) GetModelService() convdomain.ModelService {
	return c.modelService
}

func (c *ServiceContainer) GetToolService() agentdomain.ToolService {
	return c.toolService
}

// GetTelemetryRecorder returns the telemetry recorder, or nil when telemetry is
// disabled. The returned *Recorder is nil-safe, so the chat/headless
// session-lifecycle taps can call its methods directly without a nil check.
func (c *ServiceContainer) GetTelemetryRecorder() *telemetry.Recorder {
	return c.telemetryRecorder
}

func (c *ServiceContainer) GetToolRegistry() *tools.Registry {
	return c.toolRegistry
}

// GetMemoryBackend returns the shared memory sync backend (local no-op or git).
func (c *ServiceContainer) GetMemoryBackend() memory.MemoryBackend {
	return c.memoryBackend
}

// GetApprovalPolicy returns the approval policy the agent and the headless
// panel share.
func (c *ServiceContainer) GetApprovalPolicy() agentdomain.ApprovalPolicy {
	return c.approvalPolicy
}

func (c *ServiceContainer) GetFileService() agentdomain.FileService {
	return c.fileService
}

func (c *ServiceContainer) GetImageService() agentdomain.ImageService {
	return c.imageService
}

// createImageAnnotator builds the configured annotation engine: the local
// llama.cpp subprocess by default, or a gateway side-call (title-generator
// style).
func (c *ServiceContainer) createImageAnnotator() agentdomain.ImageAnnotator {
	if !c.config.Vision.AnnotatorReady() {
		return nil
	}
	return vlm.NewGatewayAnnotator(c.createRawSDKClient(), c.config)
}

func (c *ServiceContainer) GetSkillsService() agentdomain.SkillsService {
	return c.skillsService
}

func (c *ServiceContainer) GetGitHubIssueService() agentdomain.GitHubIssueService {
	return c.githubIssueService
}

func (c *ServiceContainer) GetPricingService() convdomain.PricingService {
	return c.PricingService()
}

func (c *ServiceContainer) PricingService() convdomain.PricingService {
	if c.pricingService == nil {
		c.pricingService = conversation.NewPricingService(&c.config.Pricing)
	}
	return c.pricingService
}

func (c *ServiceContainer) GetThemeService() tui.ThemeService {
	return c.themeService
}

func (c *ServiceContainer) GetShortcutRegistry() *shortcuts.Registry {
	return c.shortcutRegistry
}

// GetInsightsGenerator returns the session analyzer behind `infer insights`. It
// reports itself unavailable when conversation storage is disabled.
func (c *ServiceContainer) GetInsightsGenerator() *insights.Generator {
	return c.insights
}

func (c *ServiceContainer) GetStateStore() *statemanager.Store {
	return c.stateManager
}

func (c *ServiceContainer) GetAgentSupervisor() a2adomain.AgentSupervisor {
	return c.agentSupervisor
}

func (c *ServiceContainer) GetAgentService() agentdomain.AgentService {
	return c.agent
}

func (c *ServiceContainer) GetMessageQueue() convdomain.MessageQueue {
	return c.messageQueue
}

// GetBackgroundTaskRegistry returns the unified background task registry
// (the single tracker that owns every background job). Callers that need only
// the narrower shell view can use the returned value as a scheddomain.ShellTracker.
func (c *ServiceContainer) GetBackgroundTaskRegistry() scheddomain.BackgroundTaskRegistry {
	return c.backgroundTaskRegistry
}

// GetTaskRetentionService returns the task retention service (may be nil if A2A is not enabled)
func (c *ServiceContainer) GetTaskRetentionService() a2adomain.TaskRetentionService {
	return c.taskRetentionService
}

// GetBackgroundTaskService returns the background task service (may be nil if A2A is not enabled)
func (c *ServiceContainer) GetBackgroundTaskService() a2adomain.BackgroundTaskService {
	return c.backgroundTaskService
}

// StartScreenshotServer starts the computer-use screenshot streaming server for
// sessionID and registers it as the "screen" frame source, so GetLatestFrame
// works in chat and headless alike. Returns nil when streaming is disabled or
// the server fails to start.
func (c *ServiceContainer) StartScreenshotServer(sessionID string) *computerinfra.ScreenshotServer {
	if !c.config.ComputerUse.Enabled || !c.config.ComputerUse.Screenshot.StreamingEnabled {
		return nil
	}
	server := computerinfra.NewScreenshotServer(c.config, c.imageService, sessionID)
	if err := server.Start(); err != nil {
		logger.Warn("failed to start screenshot server", "error", err)
		return nil
	}
	c.toolRegistry.RegisterFrameSource("screen", server)
	if c.screenControl != nil {
		c.screenControl.Follow(server)
	}
	return server
}

// GetMCPSupervisor returns the MCP supervisor (may be nil if MCP is not enabled)
func (c *ServiceContainer) GetMCPSupervisor() mcpdomain.Supervisor {
	return c.mcpSupervisor
}

// GetApprovalCoordinator returns the plan-approval / computer-use pause-resume
// coordinator.
func (c *ServiceContainer) GetApprovalCoordinator() tui.ApprovalCoordinator {
	return c.approvalCoordinator
}

// GetChatCompletionRunner returns the LLM streaming lifecycle runner.
func (c *ServiceContainer) GetChatCompletionRunner() tui.ChatCompletionRunner {
	return c.chatCompletionRunner
}

// GetDirectExecutionService returns the user-typed !command / !!Tool(...)
// execution service. Also satisfies BashDetachChannelHolder.
func (c *ServiceContainer) GetDirectExecutionService() tui.DirectExecutionService {
	return c.directExecutionService
}

// GetToolExecutionCoordinator returns the tool round-trip coordinator (tool
// approval, streaming-status, execution progress, active-tool tracking).
func (c *ServiceContainer) GetToolExecutionCoordinator() tui.ToolExecutionCoordinator {
	return c.toolExecutionCoordinator
}

// GetNextStepSuggestionRunner returns the one-line next-step suggestion
// generator, built lazily here so the chat TUI's ghost text and the serve
// worker's AG-UI state share it. nil on a daemon thread.
func (c *ServiceContainer) GetNextStepSuggestionRunner() *conversation.ChatSuggestionGenerator {
	if c.daemonThread != nil {
		return nil
	}
	if c.suggestionRunner == nil {
		var recorder conversation.SuggestionTelemetryRecorder
		if c.telemetryRecorder != nil {
			recorder = c.telemetryRecorder
		}
		c.suggestionRunner = conversation.NewChatSuggestionGenerator(c.createRawSDKClient(), c.conversationRepo, c.config, c.modelService.GetCurrentModel, recorder).
			ReadingLogs(conversation.ProcessLog(), insights.Redact)
	}
	return c.suggestionRunner
}

// createRetryConfig creates a retry config with logging callback
func (c *ServiceContainer) createRetryConfig() *sdk.RetryConfig {
	retryConfig := &sdk.RetryConfig{
		Enabled:              c.config.Client.Retry.Enabled,
		MaxAttempts:          c.config.Client.Retry.MaxAttempts,
		InitialBackoffSec:    c.config.Client.Retry.InitialBackoffSec,
		MaxBackoffSec:        c.config.Client.Retry.MaxBackoffSec,
		BackoffMultiplier:    c.config.Client.Retry.BackoffMultiplier,
		RetryableStatusCodes: c.config.Client.Retry.RetryableStatusCodes,
	}

	if retryConfig.Enabled {
		originalOnRetry := retryConfig.OnRetry
		retryConfig.OnRetry = func(attempt int, err error, delay time.Duration) {
			logger.Error("retrying HTTP request",
				"attempt", attempt,
				"error", err.Error(),
				"delay", delay.String())
			if notify := RetryNotifier; notify != nil {
				notify(fmt.Sprintf("⏳ %s - retrying in %s (attempt %d)", err.Error(), delay, attempt))
			}
			if c.stateManager != nil {
				c.stateManager.SetRetryStatus(&agentdomain.RetryStatus{Attempt: attempt, MaxAttempts: retryConfig.MaxAttempts - 1})
			}
			if originalOnRetry != nil {
				originalOnRetry(attempt, err, delay)
			}
		}
	}

	return retryConfig
}

// createRawSDKClient creates the raw SDK client for services that need it
func (c *ServiceContainer) createRawSDKClient() sdk.Client {
	return c.newSDKClient(c.createRetryConfig(), c.clientTimeout())
}

// gatewayBaseURL resolves the absolute URL every gateway HTTP client uses.
func (c *ServiceContainer) gatewayBaseURL() string {
	return gatewayBaseURL(c.config, c.gatewayManager)
}

// gatewayBaseURL resolves the configured gateway URL, the running gateway's
// actual URL when supervisor started it, or localhost - always with a "/v1"
// suffix.
func gatewayBaseURL(cfg *config.Config, supervisor *gateway.Supervisor) string {
	baseURL := cfg.Gateway.URL
	if supervisor != nil && cfg.Gateway.Run {
		actualURL := supervisor.GetGatewayURL()
		if actualURL != "" {
			baseURL = actualURL
		}
	}
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	if !strings.HasSuffix(baseURL, "/v1") {
		baseURL = strings.TrimSuffix(baseURL, "/") + "/v1"
	}
	return baseURL
}

// gatewayEndpoint returns where raw gateway HTTP requests go and how they are
// authenticated, for the endpoints the SDK client cannot express.
func (c *ServiceContainer) gatewayEndpoint() agentinfra.GatewayEndpoint {
	return agentinfra.GatewayEndpoint{
		Client: &http.Client{Transport: telemetry.PropagationTransport(c.gatewayTransport)},
		URL:    c.gatewayBaseURL(),
		APIKey: c.config.Gateway.APIKey,
	}
}

// createAgentSDKClient leaves out the HTTP timeout. The agent bounds every
// request itself, and an http.Client timeout would cut a healthy stream off
// mid-response.
func (c *ServiceContainer) createAgentSDKClient() sdk.Client {
	return c.newSDKClient(c.createRetryConfig(), 0)
}

// clientTimeout returns client.timeout, 200 seconds when unset.
func (c *ServiceContainer) clientTimeout() time.Duration {
	if c.config.Client.Timeout == 0 {
		return 200 * time.Second
	}
	return time.Duration(c.config.Client.Timeout) * time.Second
}

// newSDKClient creates an SDK client with the given HTTP timeout and retry
// policy. A zero timeout means none.
func (c *ServiceContainer) newSDKClient(retry *sdk.RetryConfig, timeout time.Duration) sdk.Client {
	if c.config == nil {
		panic("ServiceContainer: config is nil when creating SDK client")
	}

	return sdk.NewClient(&sdk.ClientOptions{
		BaseURL:     c.gatewayBaseURL(),
		APIKey:      c.config.Gateway.APIKey,
		Timeout:     timeout,
		RetryConfig: retry,
		Transport:   telemetry.PropagationTransport(c.gatewayTransport),
	})
}

// GetTitleBackfill returns the background job manager
func (c *ServiceContainer) GetTitleBackfill() *scheduler.TitleBackfill {
	return c.backgroundJobManager
}

// GetDaemonThread is the daemon chat's thread, nil for an in-process chat.
func (c *ServiceContainer) GetDaemonThread() *daemonthread.Thread {
	return c.daemonThread
}

// GetSessionTeleporter moves a daemon chat's session between workspaces, and is
// nil for an in-process chat.
func (c *ServiceContainer) GetSessionTeleporter() tui.SessionTeleporter {
	if c.daemonThread == nil {
		return nil
	}
	return c.daemonThread
}

// GetNoteKeeper keeps a daemon chat's shortcut output on its worker, and is nil
// for an in-process chat, whose agent owns no such process.
func (c *ServiceContainer) GetNoteKeeper() tui.NoteKeeper {
	keeper, _ := c.agent.(tui.NoteKeeper)
	return keeper
}

// GetWorkerJobs lists and stops the jobs a daemon chat's worker runs, and is nil
// for an in-process chat, whose own supervisor holds them.
func (c *ServiceContainer) GetWorkerJobs() tui.WorkerJobs {
	if c.daemonThread == nil {
		return nil
	}
	return daemonthread.NewTasks(c.daemonThread)
}

// GetRooms reaches the daemon's rooms: over a daemon chat's thread, or over a
// sessionless connection an in-process chat dials once it first needs one.
func (c *ServiceContainer) GetRooms() tui.Rooms {
	if c.daemonThread != nil {
		return daemonthread.NewRooms(c.daemonThread)
	}
	if c.roomsThread == nil {
		c.roomsThread = daemonthread.NewSessionless(c.config)
		c.roomsThread.SetNotifier(c.uiNotifier)
	}
	return daemonthread.NewRooms(c.roomsThread)
}

// GetArtifactBrowser browses the session's artifacts: a daemon chat's from
// the workspace its session runs on, an in-process chat's from this machine.
func (c *ServiceContainer) GetArtifactBrowser() tui.ArtifactBrowser {
	if c.daemonThread != nil {
		return daemonthread.NewArtifacts(c.daemonThread, c.config)
	}
	return tui.LocalArtifactBrowser{Dir: func() string {
		sessionID := ""
		if repo, ok := c.conversationRepo.(convdomain.PersistentConversationRepository); ok {
			sessionID = repo.GetCurrentConversationID()
		}
		return c.config.SessionArtifactsDir(sessionID)
	}}
}

// GetStorage returns the conversation storage
func (c *ServiceContainer) GetStorage() storage.ConversationStorage {
	return c.storage
}

// GetShellHistoryStorage returns the shell-history store, or nil when storage
// failed to initialize (callers fall back to the file-based history).
func (c *ServiceContainer) GetShellHistoryStorage() storage.ShellHistoryStorage {
	if c.stores == nil {
		return nil
	}
	return c.stores.ShellHistory
}

// GetLeaseStore returns the session lease store, or nil when storage failed
// to initialize.
func (c *ServiceContainer) GetLeaseStore() agentdomain.LeaseStore {
	if c.stores == nil {
		return nil
	}
	return c.stores.Leases
}

// GetGatewaySupervisor returns the gateway manager
func (c *ServiceContainer) GetGatewaySupervisor() *gateway.Supervisor {
	return c.gatewayManager
}

// GetCompleter answers one-shot side calls through the gateway, for a command
// that has no chat session.
func (c *ServiceContainer) GetCompleter() llm.Completer {
	return llm.New(c.createRawSDKClient())
}

// BackgroundShellService returns the background shell service
func (c *ServiceContainer) BackgroundShellService() *scheduler.BackgroundShellService {
	if c.backgroundShellService == nil {
		c.ensureBackgroundTaskRegistry()
		c.backgroundShellService = scheduler.NewBackgroundShellService(
			c.backgroundTaskRegistry,
			c.jobSupervisor,
			c.config,
			nil,
			c.windowApps(),
		)
	}
	return c.backgroundShellService
}

// windowApps is how a background shell is told from a window app, which only a
// session with a computer of its own has.
func (c *ServiceContainer) windowApps() scheddomain.WindowApps {
	if !c.config.ComputerUse.Enabled {
		return nil
	}
	return accessibility.WindowApps{}
}

// ensureBackgroundTaskRegistry lazily constructs the unified registry. Called
// from BackgroundShellService() and from initializeDomainServices() so every
// consumer shares the same underlying instance regardless of construction order.
func (c *ServiceContainer) ensureBackgroundTaskRegistry() {
	if c.backgroundTaskRegistry != nil {
		return
	}
	c.jobSupervisor = jobs.NewSupervisor(c.messageQueue, c.conversationRepo, c.uiNotifier)
	c.jobSupervisor.SetRetentionCount(scheddomain.JobKindShell, c.config.Tools.Bash.BackgroundShells.CompletedRetention)
	c.jobSupervisor.SetRetentionCount(scheddomain.JobKindSubagent, c.config.Tools.Agent.CompletedRetention)
	c.jobSupervisor.SetRetentionCount(scheddomain.JobKindA2A, c.config.A2A.Task.CompletedTaskRetention)
	retention := time.Duration(c.config.Tools.Bash.BackgroundShells.RetentionMinutes) * time.Minute
	c.jobSupervisor.Start(10*time.Minute, retention)
	maxConcurrent := c.config.Tools.Bash.BackgroundShells.MaxConcurrent
	c.backgroundTaskRegistry = scheduler.NewBackgroundTaskRegistry(maxConcurrent, c.jobSupervisor)
}

// Shutdown gracefully shuts down the service container and its resources
func (c *ServiceContainer) Shutdown(ctx context.Context) error {
	if c.screenRecorder != nil {
		c.screenRecorder.Close()
	}
	if c.daemonThread != nil {
		c.daemonThread.Close()
	}
	if c.roomsThread != nil {
		c.roomsThread.Close()
	}

	c.telemetryRecorder.Shutdown(ctx)

	if c.browserDriver != nil {
		c.browserDriver.Close()
	}

	if c.skillsService != nil {
		if err := c.skillsService.CleanupDynamic(ctx); err != nil {
			logger.Warn("failed to clean up dynamic skills", "error", err)
		}
	}

	if c.backgroundShellService != nil {
		logger.Info("stopping background shell service...")
		c.backgroundShellService.Stop()
	}

	if c.jobSupervisor != nil {
		logger.Info("stopping job supervisor...")
		c.jobSupervisor.Stop()
	}

	if c.agentSupervisor != nil && c.agentSupervisor.IsRunning() {
		logger.Info("shutting down agent containers...")
		if err := c.agentSupervisor.StopAgents(ctx); err != nil {
			logger.Error("failed to stop agent containers", "error", err)
		}
	}

	if c.gatewayManager != nil && c.gatewayManager.IsRunning() {
		if err := c.gatewayManager.Stop(ctx); err != nil {
			logger.Error("failed to stop gateway container", "error", err)
			return err
		}
	}

	if c.mockGateway != nil {
		_ = c.mockGateway.Close()
	}

	if c.mcpStartupCancel != nil {
		c.mcpStartupCancel()
	}

	if c.mcpSupervisor != nil {
		if err := c.mcpSupervisor.Close(); err != nil {
			logger.Error("failed to close MCP supervisor", "error", err)
		}
	}

	return nil
}

// mediaRoot is the open project's tmp media dir, blank without a home directory.
func mediaRoot() string {
	dir, err := config.MediaDir("")
	if err != nil {
		return ""
	}
	return dir
}

// sessionOrigin is how this process's sessions started, as the Agent tool or
// the daemon handed it over in the subagent config.
func sessionOrigin(sub config.SubagentConfig) convdomain.Origin {
	return convdomain.Origin{
		ParentSessionID: sub.ParentSessionID,
		InvokedBy:       sub.InvokedBy,
		Agent:           sub.Agent,
		Label:           sub.Label,
		SentBy:          sub.SentBy,
	}
}
