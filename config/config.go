package config

import (
	"cmp"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	scheddomain "github.com/inference-gateway/cli/internal/scheduler/domain"
)

const (
	ConfigDirName         = ".infer"
	ArtifactsDirName      = "artifacts"
	AgentsDirName         = ".agents"
	ConfigFileName        = "config.yaml"
	GitignoreFileName     = ".gitignore"
	LogsDirName           = "logs"
	MemoryDirName         = "memory"
	MemoryIndexFileName   = "MEMORY.md"
	InsightsDirName       = "insights"
	CustomToolsDirName    = "tools"
	MarkdownAgentsDirName = "agents"

	DefaultConfigPath           = ConfigDirName + "/" + ConfigFileName
	DefaultMemoryMaxChars       = 2000
	DefaultMemoryMaxEntryChars  = 2000
	DefaultSkillsMaxChars       = 4000
	DefaultSkillsRepository     = "inference-gateway/skills"
	DefaultInstructionsMaxChars = 8000
	DefaultInstructionsMaxLines = 399
)

// Config represents the CLI configuration
type Config struct {
	ContainerRuntime ContainerRuntimeConfig `yaml:"container_runtime" mapstructure:"container_runtime"`
	Gateway          GatewayConfig          `yaml:"gateway" mapstructure:"gateway"`
	SpeechToText     SpeechToTextConfig     `yaml:"speech_to_text" mapstructure:"speech_to_text"`
	TextToSpeech     TextToSpeechConfig     `yaml:"text_to_speech" mapstructure:"text_to_speech"`
	TextToMusic      TextToMusicConfig      `yaml:"text_to_music" mapstructure:"text_to_music"`
	TextToSFX        TextToSFXConfig        `yaml:"text_to_sfx" mapstructure:"text_to_sfx"`
	Transcribe       TranscribeConfig       `yaml:"transcribe" mapstructure:"transcribe"`
	TextToVideo      TextToVideoConfig      `yaml:"text_to_video" mapstructure:"text_to_video"`
	VideoToSFX       VideoToSFXConfig       `yaml:"video_to_sfx" mapstructure:"video_to_sfx"`
	Client           ClientConfig           `yaml:"client" mapstructure:"client"`
	Logging          LoggingConfig          `yaml:"logging" mapstructure:"logging"`
	Tools            ToolsConfig            `yaml:"-" mapstructure:"tools"`
	Image            ImageConfig            `yaml:"image" mapstructure:"image"`
	Export           ExportConfig           `yaml:"export" mapstructure:"export"`
	Agent            AgentConfig            `yaml:"agent" mapstructure:"agent"`
	Storage          StorageConfig          `yaml:"storage" mapstructure:"storage"`
	Queue            QueueConfig            `yaml:"queue" mapstructure:"queue"`
	Scheduler        SchedulerConfig        `yaml:"scheduler" mapstructure:"scheduler"`
	Telemetry        TelemetryConfig        `yaml:"telemetry" mapstructure:"telemetry"`
	Conversation     ConversationConfig     `yaml:"conversation" mapstructure:"conversation"`
	Chat             ChatConfig             `yaml:"chat" mapstructure:"chat"`
	Composer         ComposerConfig         `yaml:"-" mapstructure:"composer"`
	A2A              A2AConfig              `yaml:"a2a" mapstructure:"a2a"`
	MCP              MCPConfig              `yaml:"mcp" mapstructure:"mcp"`
	Pricing          PricingConfig          `yaml:"pricing" mapstructure:"pricing"`
	ContextWindows   map[string]int         `yaml:"context_windows" mapstructure:"context_windows"`
	Compact          CompactConfig          `yaml:"compact" mapstructure:"compact"`
	Vision           VisionConfig           `yaml:"vision" mapstructure:"vision"`
	Provisioner      ProvisionerConfig      `yaml:"provisioner,omitempty" mapstructure:"provisioner"`
	ComputerUse      ComputerUseConfig      `yaml:"-" mapstructure:"computer_use"`
	BrowserUse       BrowserUseConfig       `yaml:"-" mapstructure:"browser_use"`
	Channels         ChannelsConfig         `yaml:"-" mapstructure:"channels"`
	Heartbeat        HeartbeatConfig        `yaml:"-" mapstructure:"heartbeat"`
	Daemon           DaemonConfig           `yaml:"-" mapstructure:"daemon"`
	Compute          ComputeConfig          `yaml:"-" mapstructure:"compute"`
	Prompts          PromptsConfig          `yaml:"-" mapstructure:"prompts"`
	Reminders        RemindersConfig        `yaml:"-" mapstructure:"reminders"`
	Memory           MemoryConfig           `yaml:"-" mapstructure:"memory"`
	Hooks            HooksConfig            `yaml:"-" mapstructure:"hooks"`
	Judge            JudgeConfig            `yaml:"-" mapstructure:"judge"`
	Plugins          PluginsConfig          `yaml:"-" mapstructure:"plugins"`
	Rooms            RoomsConfig            `yaml:"-" mapstructure:"rooms"`
	Subagent         SubagentConfig         `yaml:"-" mapstructure:"subagent"`
	configDir        string
}

// ContainerRuntimeConfig contains container runtime settings
type ContainerRuntimeConfig struct {
	Type string `yaml:"type" mapstructure:"type"` // "docker", "podman", or "" for auto-detect
}

// GatewayConfig contains gateway connection settings
type GatewayConfig struct {
	URL              string        `yaml:"url" mapstructure:"url"`
	APIKey           string        `yaml:"api_key" mapstructure:"api_key"`
	Timeout          int           `yaml:"timeout" mapstructure:"timeout"`
	OCI              string        `yaml:"oci,omitempty" mapstructure:"oci,omitempty"`
	Run              bool          `yaml:"run" mapstructure:"run"`
	Mock             bool          `yaml:"mock,omitempty" mapstructure:"mock,omitempty"`
	StandaloneBinary bool          `yaml:"standalone_binary" mapstructure:"standalone_binary"`
	Version          string        `yaml:"version" mapstructure:"version"`
	Debug            bool          `yaml:"debug,omitempty" mapstructure:"debug,omitempty"`
	IncludeModels    []string      `yaml:"include_models,omitempty" mapstructure:"include_models,omitempty"`
	ExcludeModels    []string      `yaml:"exclude_models,omitempty" mapstructure:"exclude_models,omitempty"`
	VisionEnabled    bool          `yaml:"vision_enabled" mapstructure:"vision_enabled"`
	TLS              PeerTLSConfig `yaml:"tls,omitempty" mapstructure:"tls"`
}

// SpeechToTextConfig is the opt-in microphone capture behind the /voice chat
// shortcut and the retention of inbound Telegram voice notes. Recordings are
// transcribed through the gateway's transcription API with transcribe.model.
type SpeechToTextConfig struct {
	Enabled             bool   `yaml:"enabled" mapstructure:"enabled"`
	MaxRecordingSeconds int    `yaml:"max_recording_seconds" mapstructure:"max_recording_seconds"`
	SilenceTimeout      int    `yaml:"silence_timeout" mapstructure:"silence_timeout"`
	InputDevice         string `yaml:"input_device" mapstructure:"input_device"`
	RetainRecordings    int    `yaml:"retain_recordings" mapstructure:"retain_recordings"`
	RecordingsDir       string `yaml:"recordings_dir" mapstructure:"recordings_dir"`
}

// TextToSpeechEngineGateway is the one way speech is synthesized: through the
// gateway's Audio API (POST /v1/audio/speech).
const TextToSpeechEngineGateway = "gateway"

// TextToSpeechGatewayDefaultModel is the speech model when
// text_to_speech.model is unset: the gateway's built-in local engine.
const TextToSpeechGatewayDefaultModel = "local/qwen3-tts"

// TextToMusicGatewayDefaultModel is the model used by the gateway's Music
// API when text_to_music.model is unset.
const TextToMusicGatewayDefaultModel = "elevenlabs/music_v2_5"

// TextToSFXGatewayDefaultModel is the model used by the gateway's SFX API
// when text_to_sfx.model is unset.
const TextToSFXGatewayDefaultModel = "elevenlabs/eleven_text_to_sound_v2"

// TextToVideoGatewayDefaultModel is the model used by the gateway's Videos API
// for prompt (and first-frame) renders when text_to_video.model is unset.
const TextToVideoGatewayDefaultModel = "elevenlabs/veo-3.1-fast-generate-001"

// TextToVideoGatewayDefaultAvatarModel is the model used by the gateway's
// Videos API for lip-synced avatar renders when text_to_video.avatar_model is
// unset.
const TextToVideoGatewayDefaultAvatarModel = "elevenlabs/creatify-aurora"

// TranscribeGatewayDefaultModel is the model the gateway transcribes with
// when transcribe.model is unset: its built-in local whisper.cpp engine.
const TranscribeGatewayDefaultModel = "local/whisper-tiny"

// TranscribeConfig contains opt-in settings for the Transcribe tool, which
// transcribes audio through the gateway's transcription API
// (POST /v1/audio/transcriptions, TRANSCRIPTIONS_ENABLED on the gateway).
type TranscribeConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Model           string `yaml:"model" mapstructure:"model"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// ResolveGatewayModel returns the model the gateway transcribes with,
// defaulting to its local whisper.cpp engine.
func (c TranscribeConfig) ResolveGatewayModel() string {
	return cmp.Or(strings.TrimSpace(c.Model), TranscribeGatewayDefaultModel)
}

// sfxMediaDir is the media shelf TextToSFX and VideoToSFX both save to.
const sfxMediaDir = "sfx"

// VideoToSFXGatewayDefaultModel is the model the gateway scores a video with
// (SFX API) and dubs it with (Videos API) when video_to_sfx.model is unset.
const VideoToSFXGatewayDefaultModel = "mirelo/sfx-2.0"

// TextToSFXConfig contains opt-in settings for sound-effect generation. The
// clip is generated behind the gateway's SFX API (POST /v1/audio/sfx), always
// as WAV. The CLI holds no provider key, the gateway does.
type TextToSFXConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Model           string `yaml:"model" mapstructure:"model"`
	OutputDir       string `yaml:"output_dir" mapstructure:"output_dir"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// ResolveGatewayModel returns the "provider/model" id used for sound-effect
// generation, defaulting to the gateway's elevenlabs/eleven_text_to_sound_v2.
func (c TextToSFXConfig) ResolveGatewayModel() string {
	return cmp.Or(strings.TrimSpace(c.Model), TextToSFXGatewayDefaultModel)
}

// ResolveOutputDir returns the directory where generated sound effects are
// stored, defaulting to MediaDir("sfx") when OutputDir is unset.
func (c TextToSFXConfig) ResolveOutputDir() (string, error) {
	if strings.TrimSpace(c.OutputDir) != "" {
		return c.OutputDir, nil
	}
	return MediaDir(sfxMediaDir)
}

// TextToVideoConfig holds the opt-in settings for video generation through the
// gateway's Videos API. It is off by default because avatar renders send a
// portrait and voice to a third-party provider. Model renders prompts and
// AvatarModel renders lip-synced clips. CreateAvatar is a separate opt-in
// because the agent could then build an avatar from any face it sees.
type TextToVideoConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Model           string `yaml:"model" mapstructure:"model"`
	AvatarModel     string `yaml:"avatar_model" mapstructure:"avatar_model"`
	Size            string `yaml:"size" mapstructure:"size"`
	OutputDir       string `yaml:"output_dir" mapstructure:"output_dir"`
	Timeout         int    `yaml:"timeout" mapstructure:"timeout"`
	PollInterval    int    `yaml:"poll_interval" mapstructure:"poll_interval"`
	CreateAvatar    bool   `yaml:"create_avatar" mapstructure:"create_avatar"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// ResolveGatewayModel returns the "provider/model" id for a render: the
// avatar model (default elevenlabs/creatify-aurora) for lip-synced avatar
// renders, the prompt model (default elevenlabs/veo-3.1-fast-generate-001)
// otherwise.
func (c TextToVideoConfig) ResolveGatewayModel(avatar bool) string {
	if avatar {
		return cmp.Or(strings.TrimSpace(c.AvatarModel), TextToVideoGatewayDefaultAvatarModel)
	}
	return cmp.Or(strings.TrimSpace(c.Model), TextToVideoGatewayDefaultModel)
}

// ResolveOutputDir returns the directory where generated videos are stored,
// defaulting to MediaDir("video") when OutputDir is unset.
func (c TextToVideoConfig) ResolveOutputDir() (string, error) {
	if strings.TrimSpace(c.OutputDir) != "" {
		return c.OutputDir, nil
	}
	return MediaDir("video")
}

// validate checks both models are "provider/model" ids and that the job
// loop knobs are not negative (a negative poll_interval would poll the
// gateway in a tight loop).
func (c TextToVideoConfig) validate() error {
	for _, avatar := range []bool{false, true} {
		model := c.ResolveGatewayModel(avatar)
		if provider, name, ok := strings.Cut(model, "/"); !ok || provider == "" || name == "" {
			key := "model"
			if avatar {
				key = "avatar_model"
			}
			return fmt.Errorf("invalid text_to_video.%s %q: must be of the form 'provider/model', e.g. 'elevenlabs/creatify-aurora'", key, model)
		}
	}
	if c.Timeout < 0 || c.PollInterval < 0 {
		return fmt.Errorf("text_to_video.timeout and text_to_video.poll_interval must not be negative")
	}
	return nil
}

// VideoToSFXConfig contains opt-in settings for scoring a video for its own
// sound (the gateway's SFX API) and dubbing it (the Videos API) through a
// video-to-sfx provider. Dub opts the DubVideo tool in on top of Enabled, the
// way text_to_video.create_avatar gates CreateAvatar. The CLI holds no provider
// key, and the footage leaves the machine, so everything stays off by default.
type VideoToSFXConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Dub             bool   `yaml:"dub" mapstructure:"dub"`
	Model           string `yaml:"model" mapstructure:"model"`
	OutputDir       string `yaml:"output_dir" mapstructure:"output_dir"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// DubEnabled reports whether the DubVideo tool is opted in: the dub switch
// counts only while the video_to_sfx section itself is enabled.
func (c VideoToSFXConfig) DubEnabled() bool {
	return c.Enabled && c.Dub
}

// ResolveGatewayModel returns the "provider/model" id used to score and dub
// uploaded clips, defaulting to the gateway's mirelo/sfx-2.0.
func (c VideoToSFXConfig) ResolveGatewayModel() string {
	return cmp.Or(strings.TrimSpace(c.Model), VideoToSFXGatewayDefaultModel)
}

// ResolveOutputDir returns the directory where scored sound effects are
// stored, defaulting to MediaDir("sfx") when OutputDir is unset.
func (c VideoToSFXConfig) ResolveOutputDir() (string, error) {
	if strings.TrimSpace(c.OutputDir) != "" {
		return c.OutputDir, nil
	}
	return MediaDir(sfxMediaDir)
}

// TextToMusicConfig contains opt-in settings for music composition. The clip
// is generated behind the gateway's Music API (POST /v1/audio/music), always
// as MP3. The CLI holds no provider key, the gateway does.
type TextToMusicConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Model           string `yaml:"model" mapstructure:"model"`
	OutputDir       string `yaml:"output_dir" mapstructure:"output_dir"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// ResolveGatewayModel returns the "provider/model" id used for music
// composition, defaulting to the gateway's elevenlabs/music_v2_5.
func (c TextToMusicConfig) ResolveGatewayModel() string {
	return cmp.Or(strings.TrimSpace(c.Model), TextToMusicGatewayDefaultModel)
}

// ResolveOutputDir returns the directory where generated music clips are
// stored, defaulting to MediaDir("music") when OutputDir is unset.
func (c TextToMusicConfig) ResolveOutputDir() (string, error) {
	if strings.TrimSpace(c.OutputDir) != "" {
		return c.OutputDir, nil
	}
	return MediaDir("music")
}

// NeedsGatewayVideos reports whether the gateway must serve its Videos API
// (VIDEOS_ENABLED=true): video rendering or dubbing.
func (c *Config) NeedsGatewayVideos() bool {
	return c.TextToVideo.Enabled || c.VideoToSFX.DubEnabled()
}

// NeedsGatewayDecisions reports whether the gateway must serve its Decisions
// API (DECISIONS_ENABLED=true): the judge's decisions backend or a rooms
// router model, which asks it whom an unmentioned post is for.
func (c *Config) NeedsGatewayDecisions() bool {
	return c.Judge.UsesDecisions() || c.Rooms.Router.Model != ""
}

// NeedsGatewayTranscriptions reports whether the gateway must serve its
// Transcriptions API (TRANSCRIPTIONS_ENABLED=true): the Transcribe tool, the
// /voice shortcut or Telegram voice notes.
func (c *Config) NeedsGatewayTranscriptions() bool {
	return c.Transcribe.Enabled || c.SpeechToText.Enabled
}

// NeedsGatewayAudio reports whether the gateway must serve its Audio API
// (AUDIO_ENABLED=true): speech synthesis, music composition, sound-effect
// generation or video scoring.
func (c *Config) NeedsGatewayAudio() bool {
	return c.TextToSpeech.Enabled || c.TextToMusic.Enabled || c.TextToSFX.Enabled || c.VideoToSFX.Enabled
}

// TextToSpeechConfig contains opt-in settings for speech synthesis, which
// always goes through the gateway. Model is a "provider/model" id and
// AutoDownload lets the gateway fetch what its local engine needs. Engine is
// deprecated: it once chose a synthesizer the CLI ran itself.
type TextToSpeechConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Engine          string `yaml:"engine,omitempty" mapstructure:"engine"`
	Model           string `yaml:"model" mapstructure:"model"`
	Voice           string `yaml:"voice" mapstructure:"voice"`
	OutputDir       string `yaml:"output_dir" mapstructure:"output_dir"`
	AutoDownload    bool   `yaml:"auto_download" mapstructure:"auto_download"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// NamesRemovedEngine reports whether the config still asks for a synthesizer
// the CLI ran itself, such as qwen3-tts. Its model was a preset of that
// engine, not a gateway model.
func (c TextToSpeechConfig) NamesRemovedEngine() bool {
	engine := strings.TrimSpace(c.Engine)
	return engine != "" && engine != TextToSpeechEngineGateway
}

// ResolveGatewayModel returns the "provider/model" id speech is synthesized
// with, defaulting to the gateway's built-in local/qwen3-tts. A config that
// names a removed engine gets the default, because its model is a preset.
func (c TextToSpeechConfig) ResolveGatewayModel() string {
	if c.NamesRemovedEngine() {
		return TextToSpeechGatewayDefaultModel
	}
	return cmp.Or(strings.TrimSpace(c.Model), TextToSpeechGatewayDefaultModel)
}

// ResolveOutputDir returns the directory where generated WAV files are
// stored, defaulting to MediaDir("tts") when OutputDir is unset.
func (c TextToSpeechConfig) ResolveOutputDir() (string, error) {
	if strings.TrimSpace(c.OutputDir) != "" {
		return c.OutputDir, nil
	}
	return MediaDir("tts")
}

// ResolveRecordingsDir returns the directory where retained inbound voice/audio
// recordings are stored, defaulting to MediaDir("voice") when RecordingsDir is
// unset.
func (c SpeechToTextConfig) ResolveRecordingsDir() (string, error) {
	if strings.TrimSpace(c.RecordingsDir) != "" {
		return c.RecordingsDir, nil
	}
	return MediaDir("voice")
}

// ClientConfig contains HTTP client settings
type ClientConfig struct {
	Timeout           int         `yaml:"timeout" mapstructure:"timeout"`
	StallThresholdSec int         `yaml:"stall_threshold_sec" mapstructure:"stall_threshold_sec"`
	Retry             RetryConfig `yaml:"retry" mapstructure:"retry"`
}

// RetryConfig contains retry logic settings
type RetryConfig struct {
	Enabled              bool  `yaml:"enabled" mapstructure:"enabled"`
	MaxAttempts          int   `yaml:"max_attempts" mapstructure:"max_attempts"`
	InitialBackoffSec    int   `yaml:"initial_backoff_sec" mapstructure:"initial_backoff_sec"`
	MaxBackoffSec        int   `yaml:"max_backoff_sec" mapstructure:"max_backoff_sec"`
	BackoffMultiplier    int   `yaml:"backoff_multiplier" mapstructure:"backoff_multiplier"`
	RetryableStatusCodes []int `yaml:"retryable_status_codes" mapstructure:"retryable_status_codes"`
}

// LoggingConfig contains logging settings
type LoggingConfig struct {
	Debug            bool          `yaml:"debug" mapstructure:"debug"`
	Dir              string        `yaml:"dir" mapstructure:"dir"`
	Stdout           bool          `yaml:"stdout" mapstructure:"stdout"`
	Archive          ArchiveConfig `yaml:"archive" mapstructure:"archive"`
	InsightsMinLevel string        `yaml:"insights_min_level" mapstructure:"insights_min_level"`
}

// ArchiveConfig contains log archiving/rotation settings.
// When enabled, log files exceeding MaxSizeMB are automatically archived
// (compressed and renamed) to prevent unbounded disk usage.
type ArchiveConfig struct {
	Enabled   bool `yaml:"enabled" mapstructure:"enabled"`
	MaxSizeMB int  `yaml:"max_size_mb" mapstructure:"max_size_mb"`
}

// ImageConfig contains image service settings
type ImageConfig struct {
	MaxSize           int64                        `yaml:"max_size" mapstructure:"max_size"`
	Timeout           int                          `yaml:"timeout" mapstructure:"timeout"`
	AllowLocal        bool                         `yaml:"allow_local" mapstructure:"allow_local"`
	ClipboardOptimize ClipboardImageOptimizeConfig `yaml:"clipboard_optimize" mapstructure:"clipboard_optimize"`
}

// ClipboardImageOptimizeConfig contains clipboard image optimization settings
type ClipboardImageOptimizeConfig struct {
	Enabled     bool `yaml:"enabled" mapstructure:"enabled"`
	MaxWidth    int  `yaml:"max_width" mapstructure:"max_width"`
	MaxHeight   int  `yaml:"max_height" mapstructure:"max_height"`
	Quality     int  `yaml:"quality" mapstructure:"quality"`
	ConvertJPEG bool `yaml:"convert_jpeg" mapstructure:"convert_jpeg"`
}

// ToolsConfig contains tool execution settings: the per-tool enabled flags,
// the approval overrides and the per-mode bash allow-list. It lives in the
// userspace tools.yaml alone, with no project copy, so a checked-out
// repository cannot lower the approval bar of whoever opens it.
type ToolsConfig struct {
	Enabled         bool                      `yaml:"enabled" mapstructure:"enabled"`
	Sandbox         SandboxConfig             `yaml:"-" mapstructure:"sandbox"`
	Bash            BashToolConfig            `yaml:"bash" mapstructure:"bash"`
	Read            ReadToolConfig            `yaml:"read" mapstructure:"read"`
	Write           WriteToolConfig           `yaml:"write" mapstructure:"write"`
	Edit            EditToolConfig            `yaml:"edit" mapstructure:"edit"`
	MultiEdit       MultiEditToolConfig       `yaml:"multi_edit" mapstructure:"multi_edit"`
	Delete          DeleteToolConfig          `yaml:"delete" mapstructure:"delete"`
	Grep            GrepToolConfig            `yaml:"grep" mapstructure:"grep"`
	Tree            TreeToolConfig            `yaml:"tree" mapstructure:"tree"`
	WebFetch        WebFetchToolConfig        `yaml:"web_fetch" mapstructure:"web_fetch"`
	WebSearch       WebSearchToolConfig       `yaml:"web_search" mapstructure:"web_search"`
	TodoWrite       TodoWriteToolConfig       `yaml:"todo_write" mapstructure:"todo_write"`
	Schedule        ScheduleToolConfig        `yaml:"schedule" mapstructure:"schedule"`
	SendEmail       SendEmailToolConfig       `yaml:"send_email" mapstructure:"send_email"`
	Agent           AgentToolConfig           `yaml:"agent" mapstructure:"agent"`
	AskUserQuestion AskUserQuestionToolConfig `yaml:"ask_user_question" mapstructure:"ask_user_question"`
	Wait            WaitToolConfig            `yaml:"wait" mapstructure:"wait"`
	ImageGeneration ImageGenerationToolConfig `yaml:"image_generation" mapstructure:"image_generation"`
	ImageEdit       ImageEditToolConfig       `yaml:"image_edit" mapstructure:"image_edit"`
	ImageVariation  ImageVariationToolConfig  `yaml:"image_variation" mapstructure:"image_variation"`
	CustomDir       string                    `yaml:"custom_dir" mapstructure:"custom_dir"`

	// MaxResultBytes caps the size of a single tool result fed back to the LLM.
	// Oversized results are middle-truncated (head + tail kept) so one
	// pathological output (a huge Read/WebFetch/bash dump) can't dominate the
	// context window in a single turn. 0 disables the cap.
	MaxResultBytes int `yaml:"max_result_bytes" mapstructure:"max_result_bytes"`

	Safety SafetyConfig `yaml:"safety" mapstructure:"safety"`
}

// BashToolConfig contains bash-specific tool settings
type BashToolConfig struct {
	Enabled          bool                   `yaml:"enabled" mapstructure:"enabled"`
	Timeout          int                    `yaml:"timeout" mapstructure:"timeout"`
	Mode             BashModesConfig        `yaml:"mode" mapstructure:"mode"`
	RequireApproval  *bool                  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
	BackgroundShells BackgroundShellsConfig `yaml:"background_shells" mapstructure:"background_shells"`
}

// BackgroundShellsConfig contains background shell execution settings
type BackgroundShellsConfig struct {
	Enabled            bool `yaml:"enabled" mapstructure:"enabled"`
	MaxConcurrent      int  `yaml:"max_concurrent" mapstructure:"max_concurrent"`
	RetentionMinutes   int  `yaml:"retention_minutes" mapstructure:"retention_minutes"`
	CompletedRetention int  `yaml:"completed_retention" mapstructure:"completed_retention"`
}

// ReadToolConfig contains read-specific tool settings
type ReadToolConfig struct {
	Enabled         bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// WriteToolConfig contains write-specific tool settings
type WriteToolConfig struct {
	Enabled         bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// EditToolConfig contains edit-specific tool settings
type EditToolConfig struct {
	Enabled          bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval  *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
	StrictWhitespace bool  `yaml:"strict_whitespace" mapstructure:"strict_whitespace"`
}

// MultiEditToolConfig contains multi-edit-specific tool settings
type MultiEditToolConfig struct {
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// DeleteToolConfig contains delete-specific tool settings
type DeleteToolConfig struct {
	Enabled         bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// GrepToolConfig contains grep-specific tool settings
type GrepToolConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Backend         string `yaml:"backend" mapstructure:"backend"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// TreeToolConfig contains tree-specific tool settings
type TreeToolConfig struct {
	Enabled         bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// WebFetchToolConfig contains fetch-specific tool settings
type WebFetchToolConfig struct {
	Enabled         bool              `yaml:"enabled" mapstructure:"enabled"`
	AllowedDomains  []string          `yaml:"allowed_domains" mapstructure:"allowed_domains"`
	Safety          FetchSafetyConfig `yaml:"safety" mapstructure:"safety"`
	Cache           FetchCacheConfig  `yaml:"cache" mapstructure:"cache"`
	RequireApproval *bool             `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// WebSearchToolConfig contains web search-specific tool settings
type WebSearchToolConfig struct {
	Enabled         bool     `yaml:"enabled" mapstructure:"enabled"`
	DefaultEngine   string   `yaml:"default_engine" mapstructure:"default_engine"`
	MaxResults      int      `yaml:"max_results" mapstructure:"max_results"`
	Engines         []string `yaml:"engines" mapstructure:"engines"`
	Timeout         int      `yaml:"timeout" mapstructure:"timeout"`
	RequireApproval *bool    `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// TodoWriteToolConfig contains TodoWrite-specific tool settings
type TodoWriteToolConfig struct {
	Enabled         bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// AskUserQuestionToolConfig contains AskUserQuestion-specific tool settings.
// The tool is read-only, so it carries no approval flag.
type AskUserQuestionToolConfig struct {
	Enabled bool `yaml:"enabled" mapstructure:"enabled"`
}

// ScheduleToolConfig contains schedule-specific tool settings.
// When enabled, the tool lets the LLM create recurring jobs that fire on a
// cron schedule and deliver their output through a configured channel
// (e.g. Telegram). Jobs are persisted through the configured storage backend
// and hot-reloaded by the daemon.
type ScheduleToolConfig struct {
	Enabled         bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
	MaxJobs         int   `yaml:"max_jobs,omitempty" mapstructure:"max_jobs,omitempty"`
}

// Email providers and SMTP TLS modes the SendEmail tool accepts.
const (
	EmailProviderSMTP = "smtp"
	EmailProviderHTTP = "http"

	SMTPTLSStartTLS = "starttls"
	SMTPTLSImplicit = "tls"
	SMTPTLSNone     = "none"
)

// SendEmailToolConfig configures the SendEmail tool: the delivery provider,
// the sender address, the recipients the agent may mail (default_recipient
// is always allowed, every other address must match allowed_recipients by
// exact address or domain) and the provider settings. Secrets belong in env
// vars or ${VAR} references, never as literals.
type SendEmailToolConfig struct {
	Enabled           bool            `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval   *bool           `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
	Provider          string          `yaml:"provider" mapstructure:"provider"`
	From              string          `yaml:"from" mapstructure:"from"`
	DefaultRecipient  string          `yaml:"default_recipient" mapstructure:"default_recipient"`
	AllowedRecipients []string        `yaml:"allowed_recipients" mapstructure:"allowed_recipients"`
	SMTP              SMTPEmailConfig `yaml:"smtp" mapstructure:"smtp"`
	HTTP              HTTPEmailConfig `yaml:"http" mapstructure:"http"`
}

// SMTPEmailConfig is the SMTP relay the SendEmail tool submits through.
// TLS is starttls, tls (implicit on connect) or none. Auth is PLAIN and only
// used when Username is set.
type SMTPEmailConfig struct {
	Host     string `yaml:"host" mapstructure:"host"`
	Port     int    `yaml:"port" mapstructure:"port"`
	TLS      string `yaml:"tls" mapstructure:"tls"`
	Username string `yaml:"username" mapstructure:"username"`
	Password string `yaml:"password" mapstructure:"password"`
}

// HTTPEmailConfig is a JSON mail API the SendEmail tool posts to. The body is
// {to, subject, text, html, attachments: [{filename, content_type, content}]}
// with base64 content, which matches AgentMail's send endpoint. BearerToken
// becomes an Authorization: Bearer header, so one env var carries the
// credential. Headers carry any other credential and win over it.
type HTTPEmailConfig struct {
	URL         string            `yaml:"url" mapstructure:"url"`
	BearerToken string            `yaml:"bearer_token" mapstructure:"bearer_token"`
	Headers     map[string]string `yaml:"headers" mapstructure:"headers"`
}

// ImageGenerationToolConfig contains settings for the ImageGeneration tool,
// which sends a plain one-off request to /v1/images/generations using the
// configured image model and saves the result locally. It is independent of
// the model selected for the chat session.
type ImageGenerationToolConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Model           string `yaml:"model" mapstructure:"model"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// ImageEditToolConfig contains settings for the ImageEdit tool, which sends a
// plain one-off request to /v1/images/edits using the configured image model
// and saves the result locally. It is independent of the model selected for
// the chat session.
type ImageEditToolConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Model           string `yaml:"model" mapstructure:"model"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// ImageVariationToolConfig contains settings for the ImageVariation tool,
// which sends a plain one-off request to /v1/images/edits using the
// configured image model and saves the result locally. It is independent of
// the model selected for the chat session.
type ImageVariationToolConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Model           string `yaml:"model" mapstructure:"model"`
	RequireApproval *bool  `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// WaitToolConfig contains settings for the Wait tool, which blocks inside a
// single tool execution until a condition is met (shells exit, file event,
// or check command succeeds), then returns once with the outcome.
type WaitToolConfig struct {
	Enabled               bool `yaml:"enabled" mapstructure:"enabled"`
	MaxTimeoutSeconds     int  `yaml:"max_timeout_seconds" mapstructure:"max_timeout_seconds"`
	CommandPollIntervalMs int  `yaml:"command_poll_interval_ms" mapstructure:"command_poll_interval_ms"`
}

// AgentToolConfig contains settings for the Agent tool, which spawns local
// subagents (each an `infer headless` subprocess) in parallel and folds their
// results back into the main context. Unlike the A2A tools it needs no agent
// server. Subagents run either headless (background) or interactive (in a tmux
// pane the user can watch).
type AgentToolConfig struct {
	Enabled            bool                     `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval    *bool                    `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
	Mode               scheddomain.SubagentMode `yaml:"mode" mapstructure:"mode"`
	Wait               bool                     `yaml:"wait" mapstructure:"wait"`
	MaxParallel        int                      `yaml:"max_parallel" mapstructure:"max_parallel"`
	MaxDepth           int                      `yaml:"max_depth" mapstructure:"max_depth"`
	Model              string                   `yaml:"model,omitempty" mapstructure:"model,omitempty"`
	InheritMock        bool                     `yaml:"inherit_mock" mapstructure:"inherit_mock"`
	IdleTimeout        int                      `yaml:"idle_timeout" mapstructure:"idle_timeout"`
	WrapUpMessage      string                   `yaml:"wrap_up_message" mapstructure:"wrap_up_message"`
	CompletedRetention int                      `yaml:"completed_retention" mapstructure:"completed_retention"`
}

// SubagentConfig is how a session worker started, as the Agent tool or the
// daemon hands it over: the session that spawned it, who started it, the agent
// it runs as, its label and the session whose message started it. All arrive
// through the scheduler's Env* variables, never through a file.
type SubagentConfig struct {
	ParentSessionID string `yaml:"-" mapstructure:"parent_session_id"`
	InvokedBy       string `yaml:"-" mapstructure:"invoked_by"`
	Agent           string `yaml:"-" mapstructure:"agent"`
	Label           string `yaml:"-" mapstructure:"label"`
	SentBy          string `yaml:"-" mapstructure:"sent_by"`
}

// QueryAgentToolConfig contains Query-specific tool settings
type QueryAgentToolConfig struct {
	Enabled         bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// SubmitTaskToolConfig contains SubmitTask-specific tool settings
type SubmitTaskToolConfig struct {
	Enabled         bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// QueryTaskToolConfig contains QueryTask-specific tool settings
type QueryTaskToolConfig struct {
	Enabled         bool  `yaml:"enabled" mapstructure:"enabled"`
	RequireApproval *bool `yaml:"require_approval,omitempty" mapstructure:"require_approval,omitempty"`
}

// BashModeAllowConfig is the per-mode bash allow-list. Each entry is a Go regex
// anchored to the whole command, so "gh" never matches "gh issue list". The
// sentinel ".*" (or "^.*$", ".+") allows any single command and skips the
// clean-command guard, which is full autonomy for mode.auto.
type BashModeAllowConfig struct {
	Allow []string `yaml:"allow" mapstructure:"allow"`
}

// BashModesConfig holds the bash allow-list for each agent mode. A mode's
// effective list is mode.all.allow unioned with its own. Anything it does not
// match is denied: it asks for approval in chat and is rejected with a reason
// in headless mode. There is no separate deny list.
type BashModesConfig struct {
	All      BashModeAllowConfig `yaml:"all" mapstructure:"all"`
	Plan     BashModeAllowConfig `yaml:"plan" mapstructure:"plan"`
	Standard BashModeAllowConfig `yaml:"standard" mapstructure:"standard"`
	Auto     BashModeAllowConfig `yaml:"auto" mapstructure:"auto"`
}

// Approval-behaviour values for SafetyConfig.ApprovalBehaviour - they select HOW a
// tool that needs approval is delivered (see SafetyConfig for full semantics).
const (
	ApprovalBehaviourPrompt = "prompt"
	ApprovalBehaviourIPC    = "ipc"
	ApprovalBehaviourBlock  = "block"
	ApprovalBehaviourJudge  = "judge"
)

// DefaultApprovalTimeout is how long a tool approval waits for its decision
// unless tools.safety.approval_timeout says otherwise.
const DefaultApprovalTimeout = 5 * time.Minute

// SafetyConfig contains safety approval settings. ApprovalTimeout bounds the
// wait for an approval's decision, and zero waits until it is decided.
type SafetyConfig struct {
	RequireApproval bool `yaml:"require_approval" mapstructure:"require_approval"`
	// ApprovalBehaviour selects HOW a tool that needs approval is handled:
	//   "prompt" (default): ask an interactive approver via whatever channel is
	//       attached - a TUI prompt in chat, IPC under the channel-manager. If none
	//       is reachable (CI/heartbeat) the action is blocked with a reason.
	//   "ipc":   force stdin/stdout IPC approval. Blocked if no IPC broker.
	//   "block": reject immediately with a reason, never ask.
	//   "judge": one LLM call decides (see judge.yaml). Always reachable, so
	//       headless/CI get an approver instead of blocking. Never downgraded
	//       to block for lack of a broker.
	// It governs delivery only - whether a tool needs approval at all is decided by
	// RequireApproval / the per-tool require_approval override / the per-mode bash
	// allow-list. Resolve via ApprovalBehaviourFor. Validated by Config.Validate.
	ApprovalBehaviour string        `yaml:"approval_behaviour" mapstructure:"approval_behaviour"`
	ApprovalTimeout   time.Duration `yaml:"approval_timeout" mapstructure:"approval_timeout"`
}

// ExportConfig contains settings for export command
type ExportConfig struct {
	OutputDir string `yaml:"output_dir" mapstructure:"output_dir"`
}

// CompactStrategy selects how a replaced conversation tail is carried into the
// next session: summary writes an LLM checkpoint, pointer seeds a message
// pointing back at the previous session instead.
type CompactStrategy string

const (
	CompactStrategySummary CompactStrategy = "summary"
	CompactStrategyPointer CompactStrategy = "pointer"
)

// CompactConfig contains conversation compaction settings
type CompactConfig struct {
	Enabled               bool            `yaml:"enabled" mapstructure:"enabled"`
	AutoAt                int             `yaml:"auto_at" mapstructure:"auto_at"`
	KeepFirstMessages     int             `yaml:"keep_first_messages" mapstructure:"keep_first_messages"`
	RolloverOnIdleMinutes int             `yaml:"rollover_on_idle_minutes" mapstructure:"rollover_on_idle_minutes"`
	SummaryMaxTokens      int             `yaml:"summary_max_tokens" mapstructure:"summary_max_tokens"`
	Strategy              CompactStrategy `yaml:"strategy" mapstructure:"strategy"`
}

// ProvisionerConfig contains on-demand GPU provisioning settings.
// The provider API key is management-plane only (provision/list/destroy). The
// running pod is reached exclusively through the llamacpp provider env vars.
type ProvisionerConfig struct {
	Provider  string                  `yaml:"provider,omitempty" mapstructure:"provider"`
	RunPod    ProvisionerRunPodConfig `yaml:"runpod,omitempty" mapstructure:"runpod"`
	GPUType   string                  `yaml:"gpu_type,omitempty" mapstructure:"gpu_type"`
	Model     string                  `yaml:"model,omitempty" mapstructure:"model"`
	Image     string                  `yaml:"image,omitempty" mapstructure:"image"`
	CloudType string                  `yaml:"cloud_type,omitempty" mapstructure:"cloud_type"`
	DiskGB    int                     `yaml:"disk_gb,omitempty" mapstructure:"disk_gb"`
	MaxHourly float64                 `yaml:"max_hourly,omitempty" mapstructure:"max_hourly"`
}

// ProvisionerRunPodConfig holds RunPod-specific settings under
// provisioner.runpod.* (env: INFER_PROVISIONER_RUNPOD_API_KEY).
type ProvisionerRunPodConfig struct {
	APIKey string `yaml:"api_key,omitempty" mapstructure:"api_key"`
}

// AgentContextConfig contains settings for agent context enrichment
type AgentContextConfig struct {
	GitContextEnabled      bool `yaml:"git_context_enabled" mapstructure:"git_context_enabled"`
	WorkingDirEnabled      bool `yaml:"working_dir_enabled" mapstructure:"working_dir_enabled"`
	GitContextRefreshTurns int  `yaml:"git_context_refresh_turns" mapstructure:"git_context_refresh_turns"`
	TreeEnabled            bool `yaml:"tree_enabled" mapstructure:"tree_enabled"`
}

// AgentSkillsConfig controls Agent Skills loading. Skills follow the
// SKILL.md / YAML-frontmatter contract shared by the official spec, so existing skill folders drop
// into .infer/skills/ unchanged. Enabled by default - disable via
// agent.skills.enabled=false in config. When off, no scan runs and
// nothing is injected into the system prompt.
type AgentSkillsConfig struct {
	Enabled        bool                  `yaml:"enabled" mapstructure:"enabled"`
	DisabledSkills []string              `yaml:"disabled_skills,omitempty" mapstructure:"disabled_skills"`
	MaxChars       int                   `yaml:"max_chars" mapstructure:"max_chars"`
	Repository     string                `yaml:"repository,omitempty" mapstructure:"repository"`
	Discovery      SkillsDiscoveryConfig `yaml:"discovery" mapstructure:"discovery"`
}

// SkillsRepository returns the configured skills repository, falling back to
// DefaultSkillsRepository when unset.
func (c AgentSkillsConfig) SkillsRepository() string {
	if repo := strings.TrimSpace(c.Repository); repo != "" {
		return repo
	}
	return DefaultSkillsRepository
}

// SkillsDiscoveryConfig controls progressive skill discovery from the
// centralized catalog. When enabled, the agent looks up skills not found
// locally in the catalog, downloads them on demand, and cleans them up
// after the session. Local skills always take precedence.
type SkillsDiscoveryConfig struct {
	// Enabled toggles progressive discovery. When false (default), no
	// catalog lookup or download is performed and the volatile section
	// does not mention registry-based skill fetching.
	Enabled bool `yaml:"enabled" mapstructure:"enabled"`
	// Cleanup controls whether dynamically downloaded skills are removed
	// after the session ends. Defaults to true.
	Cleanup *bool `yaml:"cleanup,omitempty" mapstructure:"cleanup"`
}

// AgentsMDConfig controls native injection of the project-root AGENTS.md
// into the system prompt.
type AgentsMDConfig struct {
	Enabled  bool `yaml:"enabled" mapstructure:"enabled"`
	MaxChars int  `yaml:"max_chars" mapstructure:"max_chars"`
	MaxLines int  `yaml:"max_lines" mapstructure:"max_lines"`
}

// AgentConfig contains agent command-specific settings.
// All system prompts, custom instructions, and system reminder settings
// live in prompts.yaml and are read from cfg.Prompts.Agent.* at runtime.
type AgentConfig struct {
	Model                    string             `yaml:"model" mapstructure:"model"`
	SystemPromptWithDefaults bool               `yaml:"system_prompt_with_defaults" mapstructure:"system_prompt_with_defaults"`
	Context                  AgentContextConfig `yaml:"context" mapstructure:"context"`
	Skills                   AgentSkillsConfig  `yaml:"skills" mapstructure:"skills"`
	AgentsMD                 AgentsMDConfig     `yaml:"agents_md" mapstructure:"agents_md"`
	MaxTurns                 int                `yaml:"max_turns" mapstructure:"max_turns"`
	MaxDurationMinutes       int                `yaml:"max_duration_minutes,omitempty" mapstructure:"max_duration_minutes"`
	MaxTokens                int                `yaml:"max_tokens" mapstructure:"max_tokens"`
	ReasoningEffort          string             `yaml:"reasoning_effort,omitempty" mapstructure:"reasoning_effort"`
	MaxConcurrentTools       int                `yaml:"max_concurrent_tools" mapstructure:"max_concurrent_tools"`
}

// ReasoningEffortLevels enumerates the accepted agent.reasoning_effort values,
// lowest to highest. none switches reasoning off. none and minimal exist only
// on the OpenAI-compatible path (the Anthropic adapter maps both to low). Xhigh
// and max exist only on the Anthropic /v1/messages path (other providers clamp
// them to high).
var ReasoningEffortLevels = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// DefaultAnthropicEffort is the effort level applied to Anthropic models when
// agent.reasoning_effort and /effort leave it unset. Deliberately below the
// API default (high) - fast, cheap turns until the user raises it.
const DefaultAnthropicEffort = "low"

// A2AConfig contains A2A agent configuration
type A2AConfig struct {
	Enabled               bool            `yaml:"enabled" mapstructure:"enabled"`
	Agents                []string        `yaml:"agents,omitempty" mapstructure:"agents"`
	LivenessProbeEnabled  bool            `yaml:"liveness_probe_enabled,omitempty" mapstructure:"liveness_probe_enabled,omitempty"`
	LivenessProbeInterval int             `yaml:"liveness_probe_interval,omitempty" mapstructure:"liveness_probe_interval,omitempty"`
	AgentsReadyTimeoutSec int             `yaml:"agents_ready_timeout_sec" mapstructure:"agents_ready_timeout_sec"`
	Server                A2AServerConfig `yaml:"server" mapstructure:"server"`
	Cache                 A2ACacheConfig  `yaml:"cache" mapstructure:"cache"`
	Task                  A2ATaskConfig   `yaml:"task" mapstructure:"task"`
	Tools                 A2AToolsConfig  `yaml:"tools" mapstructure:"tools"`
}

// A2AToolsConfig contains A2A-specific tool configurations
type A2AToolsConfig struct {
	QueryAgent QueryAgentToolConfig `yaml:"query_agent" mapstructure:"query_agent"`
	QueryTask  QueryTaskToolConfig  `yaml:"query_task" mapstructure:"query_task"`
	SubmitTask SubmitTaskToolConfig `yaml:"submit_task" mapstructure:"submit_task"`
}

// A2AServerConfig configures the A2A server the `infer daemon` hosts: another
// agent sends it a task, and the daemon runs it as one `infer headless`
// subprocess. It is off by default and the daemon refuses to enable it
// without a bearer token.
type A2AServerConfig struct {
	Enabled bool   `yaml:"enabled" mapstructure:"enabled"`
	Host    string `yaml:"host" mapstructure:"host"`
	Port    int    `yaml:"port" mapstructure:"port"`
	Token   string `yaml:"token,omitempty" mapstructure:"token,omitempty"`
	Mode    string `yaml:"mode" mapstructure:"mode"`
}

// DefaultA2AServerConfig returns the server defaults: off, loopback-only on
// port 8090 (the local gateway uses 8080 and agents.yaml's local agents use
// 8081 to 8086), serving tasks in standard mode. A token is still required
// before the daemon starts it.
func DefaultA2AServerConfig() A2AServerConfig {
	return A2AServerConfig{
		Enabled: false,
		Host:    "127.0.0.1",
		Port:    8090,
		Mode:    "standard",
	}
}

// ConversationConfig contains conversation-specific settings
type ConversationConfig struct {
	TitleGeneration ConversationTitleConfig `yaml:"title_generation" mapstructure:"title_generation"`
}

// ConversationTitleConfig contains settings for AI-generated conversation
// titles. The system prompt lives in prompts.yaml under
// conversation.title_generation.system_prompt.
type ConversationTitleConfig struct {
	Enabled   bool   `yaml:"enabled" mapstructure:"enabled"`
	Model     string `yaml:"model" mapstructure:"model"`
	BatchSize int    `yaml:"batch_size" mapstructure:"batch_size"`
	Interval  int    `yaml:"interval" mapstructure:"interval"`
}

// ChatConfig contains chat interface settings
type ChatConfig struct {
	Theme         string                `yaml:"theme" mapstructure:"theme"`
	Keybindings   KeybindingsConfig     `yaml:"-" mapstructure:"keybindings"`
	InputMaxLines int                   `yaml:"input_max_lines" mapstructure:"input_max_lines"`
	Suggestions   ChatSuggestionsConfig `yaml:"suggestions" mapstructure:"suggestions"`
	// Daemon runs every turn through the local daemon's thread instead of an
	// in-process agent, the way infer chat --daemon does.
	Daemon bool `yaml:"daemon" mapstructure:"daemon"`
	// AGUILoopback renders a local chat's runs through AG-UI, the path a daemon
	// chat takes. Off falls back to the handlers reading the agent directly.
	AGUILoopback bool `yaml:"agui_loopback" mapstructure:"agui_loopback"`
}

// ChatSuggestionsConfig contains settings for the one-line next-step suggestion
// shown as ghost text in the empty chat input after an assistant turn
// completes. The system prompt lives in prompts.yaml under
// chat.suggestions.system_prompt.
type ChatSuggestionsConfig struct {
	Enabled         bool   `yaml:"enabled" mapstructure:"enabled"`
	Model           string `yaml:"model" mapstructure:"model"`
	ContextMessages int    `yaml:"context_messages" mapstructure:"context_messages"`
	MaxTokens       int    `yaml:"max_tokens" mapstructure:"max_tokens"`
	Timeout         int    `yaml:"timeout" mapstructure:"timeout"`

	Logs ChatSuggestionsLogsConfig `yaml:"logs" mapstructure:"logs"`
}

// ChatSuggestionsLogsConfig bounds what the suggestion reads of the session's
// logs: a digest of its recent warnings and errors, never the logs themselves.
type ChatSuggestionsLogsConfig struct {
	Enabled  bool `yaml:"enabled" mapstructure:"enabled"`
	MaxLines int  `yaml:"max_lines" mapstructure:"max_lines"`
	MaxChars int  `yaml:"max_chars" mapstructure:"max_chars"`
}

// EffectiveSuggestions returns chat.suggestions with defaults applied: an
// empty model falls back to agent.model and the remaining knobs fall back to
// their built-in values when unset or misconfigured.
func (c *Config) EffectiveSuggestions() ChatSuggestionsConfig {
	s := c.Chat.Suggestions
	if s.Model == "" {
		s.Model = c.Agent.Model
	}
	if s.ContextMessages <= 0 {
		s.ContextMessages = 4
	}
	if s.MaxTokens <= 0 {
		s.MaxTokens = 512
	}
	if s.Timeout <= 0 {
		s.Timeout = 10
	}
	if s.Logs.MaxLines <= 0 {
		s.Logs.MaxLines = 5
	}
	if s.Logs.MaxChars <= 0 {
		s.Logs.MaxChars = 600
	}
	return s
}

// StatusBarConfig contains settings for the chat status bar
// The status bar displays model information and system status indicators
type StatusBarConfig struct {
	Enabled               bool                `yaml:"enabled" mapstructure:"enabled"`
	SubagentLingerSeconds int                 `yaml:"subagent_linger_seconds" mapstructure:"subagent_linger_seconds"`
	Indicators            StatusBarIndicators `yaml:"indicators" mapstructure:"indicators"`
}

// StatusBarIndicators contains individual enable/disable toggles for each indicator
// All indicators are enabled by default to maintain current behavior
type StatusBarIndicators struct {
	Agent         bool `yaml:"agent" mapstructure:"agent"`
	Model         bool `yaml:"model" mapstructure:"model"`
	Effort        bool `yaml:"effort" mapstructure:"effort"`
	Theme         bool `yaml:"theme" mapstructure:"theme"`
	MaxOutput     bool `yaml:"max_output" mapstructure:"max_output"`
	A2AAgents     bool `yaml:"a2a_agents" mapstructure:"a2a_agents"`
	Tools         bool `yaml:"tools" mapstructure:"tools"`
	Queue         bool `yaml:"queue" mapstructure:"queue"`
	MCP           bool `yaml:"mcp" mapstructure:"mcp"`
	ContextUsage  bool `yaml:"context_usage" mapstructure:"context_usage"`
	SessionTokens bool `yaml:"session_tokens" mapstructure:"session_tokens"`
	Cost          bool `yaml:"cost" mapstructure:"cost"`
	Duration      bool `yaml:"duration" mapstructure:"duration"`
	GitBranch     bool `yaml:"git_branch" mapstructure:"git_branch"`
	GitPR         bool `yaml:"git_pr" mapstructure:"git_pr"`
	Subagents     bool `yaml:"subagents" mapstructure:"subagents"`
	Workspace     bool `yaml:"workspace" mapstructure:"workspace"`
	Artifacts     bool `yaml:"artifacts" mapstructure:"artifacts"`
	Room          bool `yaml:"room" mapstructure:"room"`
}

// FetchSafetyConfig contains safety settings for fetch operations
type FetchSafetyConfig struct {
	MaxSize int64 `yaml:"max_size" mapstructure:"max_size"`
	Timeout int   `yaml:"timeout" mapstructure:"timeout"`
}

// FetchCacheConfig contains cache settings for fetch operations
type FetchCacheConfig struct {
	Enabled bool  `yaml:"enabled" mapstructure:"enabled"`
	TTL     int   `yaml:"ttl" mapstructure:"ttl"`
	MaxSize int64 `yaml:"max_size" mapstructure:"max_size"`
}

// StorageType represents the type of storage backend
type StorageType string

const (
	StorageTypeMemory   StorageType = "memory"
	StorageTypeSQLite   StorageType = "sqlite"
	StorageTypePostgres StorageType = "postgres"
	StorageTypeRedis    StorageType = "redis"
	StorageTypeJsonl    StorageType = "jsonl"
	StorageTypeD1       StorageType = "d1"
)

// SchedulerBackend selects who executes scheduled jobs.
const (
	SchedulerBackendLocal  = "local"  // `infer daemon` cron on this machine (default)
	SchedulerBackendGitHub = "github" // GitHub Actions scheduled workflows in a repo
)

// SchedulerConfig selects the scheduling backend. With the default "local"
// backend jobs fire inside `infer daemon`. With "github" every job is
// materialized as a GitHub Actions scheduled workflow in the configured repo;
// each save opens a PR and merging deploys the schedule.
type SchedulerConfig struct {
	Backend string                `yaml:"backend" mapstructure:"backend"`
	GitHub  SchedulerGitHubConfig `yaml:"github" mapstructure:"github"`
}

// Default Actions secret names the generated workflow reads the GitHub App
// credentials from, used when scheduler.github does not override them.
const (
	DefaultAppClientIDSecret   = "APP_CLIENT_ID"
	DefaultAppPrivateKeySecret = "APP_PRIVATE_KEY"
)

// Default git identity for the deploy commits the CLI pushes to the routines
// repository, used when scheduler.github does not override it.
const (
	DefaultBotName  = "infer"
	DefaultBotEmail = "infer@users.noreply.github.com"
)

// SchedulerGitHubConfig configures the github scheduling backend.
type SchedulerGitHubConfig struct {
	// Repository is "<owner>/<name>". Empty means "<authenticated user>/.routines".
	Repository string `yaml:"repository" mapstructure:"repository"`
	// AppClientIDSecret / AppPrivateKeySecret name the Actions secrets the
	// generated workflow passes to actions/create-github-app-token. Override
	// them to reference org-level secrets with their own naming convention.
	// Empty means DefaultAppClientIDSecret / DefaultAppPrivateKeySecret.
	AppClientIDSecret   string `yaml:"app_client_id_secret" mapstructure:"app_client_id_secret"`
	AppPrivateKeySecret string `yaml:"app_private_key_secret" mapstructure:"app_private_key_secret"`
	// BotName / BotEmail form the git author/committer identity of the deploy
	// commits pushed to the routines repository. To attribute them to a GitHub
	// App bot use "<app-slug>[bot]" and
	// "<user-id>+<app-slug>[bot]@users.noreply.github.com". Empty means
	// DefaultBotName / DefaultBotEmail.
	BotName  string `yaml:"bot_name" mapstructure:"bot_name"`
	BotEmail string `yaml:"bot_email" mapstructure:"bot_email"`
	// PullRequests, when true, routes every save through a pull request instead
	// of pushing workflow changes directly to the default branch.
	PullRequests bool                     `yaml:"pull_requests" mapstructure:"pull_requests"`
	Artifacts    SchedulerArtifactsConfig `yaml:"artifacts" mapstructure:"artifacts"`
}

// SchedulerArtifactsConfig controls the daemon-hosted poller that downloads
// conversation artifacts uploaded by GitHub-backed job runs into local
// conversation storage.
type SchedulerArtifactsConfig struct {
	Enabled          bool   `yaml:"enabled" mapstructure:"enabled"`
	PollInterval     string `yaml:"poll_interval" mapstructure:"poll_interval"`
	InitialDelay     string `yaml:"initial_delay" mapstructure:"initial_delay"`
	MaxAttempts      int    `yaml:"max_attempts" mapstructure:"max_attempts"`             // per artifact, then skipped permanently
	RateLimitBackoff string `yaml:"rate_limit_backoff" mapstructure:"rate_limit_backoff"` // pause after a rate-limited API call
}

// TelemetryConfig controls the OpenTelemetry metrics the CLI records: tool
// outcomes, token usage and sessions. They are always written privately as
// OTLP JSON under <config-dir>/telemetry, with no prompt content, and exported
// to a collector only when otlp.endpoint or OTEL_EXPORTER_OTLP_ENDPOINT is set.
type TelemetryConfig struct {
	Enabled bool `yaml:"enabled" mapstructure:"enabled"`
	// RetentionDays is how long a session's telemetry file stays active before
	// `infer stats` archives it. 0 disables archiving.
	RetentionDays   int        `yaml:"retention_days" mapstructure:"retention_days"`
	OTLP            OTLPConfig `yaml:"otlp" mapstructure:"otlp"`
	ReceiverAddress string     `yaml:"receiver_address" mapstructure:"receiver_address"`
	// AttrSessionIDKey / AttrToolCallIDKey are the baggage member names injected
	// into subprocess env (BAGGAGE) and outgoing HTTP requests. The defaults are
	// the OTel semconv attributes and must match what the consumer (e.g. the ADK)
	// reads. The byte-for-byte cross-repo contract is these member names, not the
	// config/env names.
	AttrSessionIDKey  string `yaml:"attr_session_id_key" mapstructure:"attr_session_id_key"`
	AttrToolCallIDKey string `yaml:"attr_tool_call_id_key" mapstructure:"attr_tool_call_id_key"`
}

// OTLPConfig configures the optional OTLP export. When Endpoint is empty (and
// OTEL_EXPORTER_OTLP_ENDPOINT is unset) no exporter is initialized and nothing
// leaves the machine.
type OTLPConfig struct {
	// Endpoint is the OTLP/HTTP collector base URL (e.g. http://localhost:4318).
	// Empty disables export. Falls back to OTEL_EXPORTER_OTLP_ENDPOINT.
	Endpoint string `yaml:"endpoint" mapstructure:"endpoint"`
	// Headers are sent on every export request (e.g. auth tokens).
	Headers map[string]string `yaml:"headers,omitempty" mapstructure:"headers,omitempty"`
	// Interval is the periodic export interval in seconds (default 60).
	Interval int `yaml:"interval" mapstructure:"interval"`
}

// StorageConfig contains storage backend configuration
type StorageConfig struct {
	Enabled  bool                  `yaml:"enabled" mapstructure:"enabled"`
	Type     StorageType           `yaml:"type" mapstructure:"type"`
	SQLite   SQLiteStorageConfig   `yaml:"sqlite,omitempty" mapstructure:"sqlite,omitempty"`
	Postgres PostgresStorageConfig `yaml:"postgres,omitempty" mapstructure:"postgres,omitempty"`
	Redis    RedisStorageConfig    `yaml:"redis,omitempty" mapstructure:"redis,omitempty"`
	Jsonl    JsonlStorageConfig    `yaml:"jsonl,omitempty" mapstructure:"jsonl,omitempty"`
	D1       D1StorageConfig       `yaml:"d1,omitempty" mapstructure:"d1,omitempty"`
}

// SQLiteStorageConfig contains SQLite-specific configuration
type SQLiteStorageConfig struct {
	Path string `yaml:"path" mapstructure:"path"`
}

// PostgresStorageConfig contains Postgres-specific configuration
type PostgresStorageConfig struct {
	Host     string `yaml:"host" mapstructure:"host"`
	Port     int    `yaml:"port" mapstructure:"port"`
	Database string `yaml:"database" mapstructure:"database"`
	Username string `yaml:"username" mapstructure:"username"`
	Password string `yaml:"password" mapstructure:"password"`
	SSLMode  string `yaml:"ssl_mode" mapstructure:"ssl_mode"`
}

// RedisStorageConfig contains Redis-specific configuration
type RedisStorageConfig struct {
	Host     string `yaml:"host" mapstructure:"host"`
	Port     int    `yaml:"port" mapstructure:"port"`
	Password string `yaml:"password" mapstructure:"password"`
	DB       int    `yaml:"db" mapstructure:"db"`
}

// JsonlStorageConfig contains JSONL-specific configuration
type JsonlStorageConfig struct {
	Path string `yaml:"path" mapstructure:"path"`
}

// D1StorageConfig contains Cloudflare D1-specific configuration. D1 is SQLite
// over an HTTP query API. The api_token is a secret and is normally injected
// via INFER_STORAGE_D1_API_TOKEN rather than written to the config file.
type D1StorageConfig struct {
	AccountID  string `yaml:"account_id" mapstructure:"account_id"`
	DatabaseID string `yaml:"database_id" mapstructure:"database_id"`
	APIToken   string `yaml:"api_token" mapstructure:"api_token"`
	BaseURL    string `yaml:"base_url,omitempty" mapstructure:"base_url,omitempty"`
}

// QueueType selects the message queue backend
type QueueType string

// Queue backends. The memory queue is the process-local default, the others
// keep queued work across restarts and can share one queue across processes.
const (
	QueueTypeMemory   QueueType = "memory"
	QueueTypeSQLite   QueueType = "sqlite"
	QueueTypePostgres QueueType = "postgres"
	QueueTypeRedis    QueueType = "redis"
)

// DefaultQueuePollInterval is the cross-process wake-up cadence for non-memory backends
const DefaultQueuePollInterval = "2s"

var defaultQueuePollInterval = mustParseDuration(DefaultQueuePollInterval)

func mustParseDuration(value string) time.Duration {
	d, err := time.ParseDuration(value)
	if err != nil {
		panic(err)
	}
	return d
}

// QueueConfig configures the message queue. Type is deliberately separate from
// storage.type: the storage default jsonl is not a queue backend and following
// storage would silently make the default queue durable. The sqlite, postgres
// and redis backends dial with the matching storage.<type> connection settings.
type QueueConfig struct {
	// Type selects the backend. Empty means the process-local memory queue
	Type QueueType `yaml:"type,omitempty" mapstructure:"type,omitempty"`

	// Name scopes the queue on a durable backend. Empty means this process's
	// session ID, resolved once at startup, so two local sessions never take
	// each other's typed messages. A set name is stable across restarts and
	// shares one queue across workers and external producers
	Name string `yaml:"name,omitempty" mapstructure:"name,omitempty"`

	// PollInterval is how often a durable backend looks for entries pushed by
	// other processes, e.g. "2s". Memory ignores it
	PollInterval string `yaml:"poll_interval,omitempty" mapstructure:"poll_interval,omitempty"`
}

// ResolvePollInterval parses poll_interval, defaulting to DefaultQueuePollInterval
func (q QueueConfig) ResolvePollInterval() time.Duration {
	if d, err := time.ParseDuration(q.PollInterval); err == nil && d > 0 {
		return d
	}
	return defaultQueuePollInterval
}

// A2ATaskConfig contains configuration for A2A task processing
type A2ATaskConfig struct {
	StatusPollSeconds       int     `yaml:"status_poll_seconds" mapstructure:"status_poll_seconds"`
	PollingStrategy         string  `yaml:"polling_strategy" mapstructure:"polling_strategy"`
	InitialPollIntervalSec  int     `yaml:"initial_poll_interval_sec" mapstructure:"initial_poll_interval_sec"`
	MaxPollIntervalSec      int     `yaml:"max_poll_interval_sec" mapstructure:"max_poll_interval_sec"`
	BackoffMultiplier       float64 `yaml:"backoff_multiplier" mapstructure:"backoff_multiplier"`
	CompletedTaskRetention  int     `yaml:"completed_task_retention" mapstructure:"completed_task_retention"`
	AgentModeMaxWaitSeconds int     `yaml:"agent_mode_max_wait_seconds" mapstructure:"agent_mode_max_wait_seconds"`
	ArtifactsAutoDownload   bool    `yaml:"artifacts_auto_download" mapstructure:"artifacts_auto_download"`
}

// A2ACacheConfig contains settings for A2A agent card caching
type A2ACacheConfig struct {
	Enabled bool `yaml:"enabled" mapstructure:"enabled"`
	TTL     int  `yaml:"ttl" mapstructure:"ttl"`
}

// GetDefaultStatusBarConfig returns the default status bar configuration
// All indicators are enabled by default except MaxOutput to maintain current behavior
func GetDefaultStatusBarConfig() StatusBarConfig {
	return StatusBarConfig{
		Enabled:               true,
		SubagentLingerSeconds: 5,
		Indicators: StatusBarIndicators{
			Agent:         true,
			Model:         true,
			Effort:        true,
			Theme:         true,
			MaxOutput:     false,
			A2AAgents:     true,
			Tools:         true,
			Queue:         true,
			MCP:           true,
			ContextUsage:  true,
			SessionTokens: true,
			Cost:          true,
			Duration:      true,
			GitBranch:     true,
			GitPR:         true,
			Subagents:     true,
			Workspace:     true,
			Artifacts:     true,
			Room:          true,
		},
	}
}

// DefaultConfig returns a default configuration
func DefaultConfig() *Config { //nolint:funlen
	return &Config{
		ContainerRuntime: ContainerRuntimeConfig{
			Type: "docker",
		},
		Gateway: GatewayConfig{
			URL:              "http://localhost:8080",
			APIKey:           "",
			Timeout:          200,
			OCI:              "ghcr.io/inference-gateway/inference-gateway:latest",
			Run:              true,
			StandaloneBinary: true,
			Version:          GatewayVersionLatest,
			IncludeModels:    []string{},
			ExcludeModels:    []string{},
			VisionEnabled:    true,
		},
		SpeechToText: SpeechToTextConfig{
			Enabled:             false,
			MaxRecordingSeconds: 30,
			SilenceTimeout:      2,
			InputDevice:         "",
			RetainRecordings:    0,
			RecordingsDir:       "",
		},
		TextToSpeech: TextToSpeechConfig{
			Enabled:      false,
			Model:        TextToSpeechGatewayDefaultModel,
			Voice:        "",
			OutputDir:    "",
			AutoDownload: true,
		},
		Vision: VisionConfig{
			Annotator: VisionAnnotatorConfig{
				Enabled:   false,
				Model:     "anthropic/claude-haiku-4-5-20251001",
				MaxTokens: 4096,
				Timeout:   120,
			},
			Sources: map[string]VisionSourceConfig{},
		},
		Client: ClientConfig{
			Timeout:           200,
			StallThresholdSec: 30,
			Retry: RetryConfig{
				Enabled:              true,
				MaxAttempts:          5,
				InitialBackoffSec:    5,
				MaxBackoffSec:        60,
				BackoffMultiplier:    2,
				RetryableStatusCodes: []int{408, 429, 500, 502, 503, 504},
			},
		},
		Logging: LoggingConfig{
			Debug:  false,
			Dir:    "",
			Stdout: false,
			Archive: ArchiveConfig{
				Enabled:   true,
				MaxSizeMB: 1024,
			},
			InsightsMinLevel: "warn",
		},
		Tools: *DefaultToolsConfig(),
		Image: ImageConfig{
			MaxSize: 5242880,
			Timeout: 30,
			ClipboardOptimize: ClipboardImageOptimizeConfig{
				Enabled:     true,
				MaxWidth:    1920,
				MaxHeight:   1080,
				Quality:     75,
				ConvertJPEG: true,
			},
		},
		Export: ExportConfig{},
		Agent: AgentConfig{
			Model: "",
			Context: AgentContextConfig{
				GitContextEnabled:      true,
				WorkingDirEnabled:      true,
				GitContextRefreshTurns: 10,
				TreeEnabled:            true,
			},
			Skills: AgentSkillsConfig{
				Enabled:        true,
				DisabledSkills: nil,
				MaxChars:       DefaultSkillsMaxChars,
				Repository:     DefaultSkillsRepository,
			},
			AgentsMD: AgentsMDConfig{
				Enabled:  true,
				MaxChars: DefaultInstructionsMaxChars,
				MaxLines: DefaultInstructionsMaxLines,
			},
			SystemPromptWithDefaults: true,
			MaxTurns:                 50,
			MaxTokens:                8192,
			MaxConcurrentTools:       5,
		},
		Storage: StorageConfig{
			Enabled: true,
			Type:    "jsonl",
			Jsonl:   JsonlStorageConfig{},
			SQLite:  SQLiteStorageConfig{},
			Postgres: PostgresStorageConfig{
				Host:     "localhost",
				Port:     5432,
				Database: "infer_conversations",
				Username: "",
				Password: "",
				SSLMode:  "prefer",
			},
			Redis: RedisStorageConfig{
				Host:     "localhost",
				Port:     6379,
				Password: "",
				DB:       0,
			},
			D1: D1StorageConfig{
				AccountID:  "",
				DatabaseID: "",
				APIToken:   "",
				BaseURL:    "https://api.cloudflare.com/client/v4",
			},
		},
		Queue: QueueConfig{
			Type:         QueueTypeMemory,
			PollInterval: DefaultQueuePollInterval,
		},
		Scheduler: SchedulerConfig{
			Backend: SchedulerBackendLocal,
			GitHub: SchedulerGitHubConfig{
				Repository:   "",
				PullRequests: false,
				Artifacts: SchedulerArtifactsConfig{
					Enabled:          true,
					PollInterval:     "10m",
					InitialDelay:     "1m",
					MaxAttempts:      3,
					RateLimitBackoff: "1h",
				},
			},
		},
		Telemetry: TelemetryConfig{
			Enabled:       true,
			RetentionDays: 7,
			OTLP: OTLPConfig{
				Endpoint: "",
				Interval: 60,
			},
			AttrSessionIDKey:  "session.id",
			AttrToolCallIDKey: "gen_ai.tool.call.id",
		},
		Conversation: ConversationConfig{
			TitleGeneration: ConversationTitleConfig{
				Enabled:   true,
				Model:     "",
				BatchSize: 10,
			},
		},
		Chat: ChatConfig{
			Theme: "",
			Keybindings: KeybindingsConfig{
				Enabled:  true,
				Bindings: GetDefaultKeybindings(),
			},
			InputMaxLines: 20,
			AGUILoopback:  true,
			Suggestions: ChatSuggestionsConfig{
				Enabled:         true,
				Model:           "",
				ContextMessages: 4,
				MaxTokens:       512,
				Timeout:         10,
				Logs: ChatSuggestionsLogsConfig{
					Enabled:  true,
					MaxLines: 5,
					MaxChars: 600,
				},
			},
			Daemon: false,
		},
		Composer: *DefaultComposerConfig(),
		A2A: A2AConfig{
			Enabled:               true,
			LivenessProbeEnabled:  true,
			LivenessProbeInterval: 30,
			AgentsReadyTimeoutSec: 600,
			Server:                DefaultA2AServerConfig(),
			Cache: A2ACacheConfig{
				Enabled: true,
				TTL:     300,
			},
			Task: A2ATaskConfig{
				StatusPollSeconds:       5,
				PollingStrategy:         "exponential",
				InitialPollIntervalSec:  2,
				MaxPollIntervalSec:      60,
				BackoffMultiplier:       2.0,
				CompletedTaskRetention:  5,
				AgentModeMaxWaitSeconds: 300,
				ArtifactsAutoDownload:   false,
			},
			Tools: A2AToolsConfig{
				QueryAgent: QueryAgentToolConfig{
					Enabled:         true,
					RequireApproval: &[]bool{false}[0],
				},
				QueryTask: QueryTaskToolConfig{
					Enabled:         true,
					RequireApproval: &[]bool{false}[0],
				},
				SubmitTask: SubmitTaskToolConfig{
					Enabled:         true,
					RequireApproval: &[]bool{true}[0],
				},
			},
		},
		MCP:         *DefaultMCPConfig(),
		Pricing:     GetDefaultPricingConfig(),
		ComputerUse: *DefaultComputerUseConfig(),
		BrowserUse:  *DefaultBrowserUseConfig(),
		Channels:    *DefaultChannelsConfig(),
		Heartbeat:   *DefaultHeartbeatConfig(),
		Daemon:      *DefaultDaemonConfig(),
		Prompts:     *DefaultPromptsConfig(),
		Reminders:   *DefaultRemindersConfig(),
		Memory:      *DefaultMemoryConfig(),
		Hooks:       *DefaultHooksConfig(),
		Judge:       *DefaultJudgeConfig(),
		Plugins:     *DefaultPluginsConfig(),
		Rooms:       *DefaultRoomsConfig(),
		Compact: CompactConfig{
			Enabled:               true,
			AutoAt:                80,
			KeepFirstMessages:     2,
			RolloverOnIdleMinutes: 30,
			SummaryMaxTokens:      1024,
			Strategy:              CompactStrategyPointer,
		},
	}
}

// ApprovalBehaviourFor returns how an approval-requiring action for toolName is
// delivered, read from tools.safety.approval_behaviour. Empty or unknown values
// resolve to prompt. toolName is reserved for a per-tool override. The manifest
// and require_approval decide whether a tool needs approval at all.
func (c *Config) ApprovalBehaviourFor(toolName string) string {
	switch c.Tools.Safety.ApprovalBehaviour {
	case ApprovalBehaviourBlock, ApprovalBehaviourIPC, ApprovalBehaviourJudge, ApprovalBehaviourPrompt:
		return c.Tools.Safety.ApprovalBehaviour
	default:
		return ApprovalBehaviourPrompt
	}
}

// JudgeRequired reports whether tools.safety.approval_behaviour selects the
// LLM judge. The auto-with-judge agent mode is a runtime choice (headless
// --mode / INFER_AGENT_MODE / Shift+Tab), whose judge falls back to the model
// the session runs on.
func (c *Config) JudgeRequired() bool {
	return c.Tools.Safety.ApprovalBehaviour == ApprovalBehaviourJudge
}

// Validate checks cross-cutting config invariants after load so a typo fails fast
// instead of silently falling back. It currently validates
// tools.safety.approval_behaviour. Extend it as new validated settings are added.
func (c *Config) Validate() error { // nolint:gocyclo,cyclop
	switch c.Tools.Safety.ApprovalBehaviour {
	case "", ApprovalBehaviourPrompt, ApprovalBehaviourIPC, ApprovalBehaviourBlock, ApprovalBehaviourJudge:
	default:
		return fmt.Errorf(
			"invalid tools.safety.approval_behaviour %q: must be one of %q, %q, %q, or %q",
			c.Tools.Safety.ApprovalBehaviour,
			ApprovalBehaviourPrompt, ApprovalBehaviourIPC, ApprovalBehaviourBlock, ApprovalBehaviourJudge,
		)
	}

	if err := c.Gateway.ValidateVersion(); err != nil {
		return err
	}

	if err := c.Judge.Validate(); err != nil {
		return fmt.Errorf("invalid judge: %w", err)
	}

	if err := c.Tools.Sandbox.Validate(); err != nil {
		return fmt.Errorf("invalid sandbox policy: %w", err)
	}

	if err := c.Compute.Validate(); err != nil {
		return fmt.Errorf("invalid compute config: %w", err)
	}

	if err := c.Daemon.Validate(); err != nil {
		return fmt.Errorf("invalid daemon config: %w", err)
	}

	if c.JudgeRequired() && c.Judge.ResolveModel(c.Agent.Model) == "" {
		return fmt.Errorf(
			"tools.safety.approval_behaviour=judge but no judge model is resolvable: set judge.model in %s or agent.model",
			DefaultJudgePath,
		)
	}

	switch c.ComputerUse.Approval {
	case "", ComputerUseApprovalNever, ComputerUseApprovalDestructive, ComputerUseApprovalAlways:
	default:
		return fmt.Errorf(
			"invalid computer_use.approval %q: must be one of %q, %q, or %q",
			c.ComputerUse.Approval,
			ComputerUseApprovalNever, ComputerUseApprovalDestructive, ComputerUseApprovalAlways,
		)
	}

	if r := c.ComputerUse.Recording; r.Enabled && (r.MaxDuration <= 0 || r.Framerate <= 0) {
		return fmt.Errorf(
			"invalid computer_use.recording: max_duration (%d) and framerate (%d) must be positive",
			r.MaxDuration, r.Framerate,
		)
	}

	if c.Agent.ReasoningEffort != "" && !slices.Contains(ReasoningEffortLevels, c.Agent.ReasoningEffort) {
		return fmt.Errorf(
			"invalid agent.reasoning_effort %q: must be one of %s",
			c.Agent.ReasoningEffort,
			strings.Join(ReasoningEffortLevels, ", "),
		)
	}

	if c.SpeechToText.RetainRecordings < 0 {
		return fmt.Errorf(
			"invalid speech_to_text.retain_recordings %d: must be >= 0",
			c.SpeechToText.RetainRecordings,
		)
	}

	if err := c.Composer.Validate(); err != nil {
		return err
	}

	if c.TextToSpeech.Enabled {
		model := c.TextToSpeech.ResolveGatewayModel()
		if provider, name, ok := strings.Cut(model, "/"); !ok || provider == "" || name == "" {
			return fmt.Errorf(
				"invalid text_to_speech.model %q: must be of the form 'provider/model', e.g. 'local/qwen3-tts' or 'openai/gpt-4o-mini-tts'",
				model,
			)
		}
	}

	if c.TextToMusic.Enabled {
		model := c.TextToMusic.ResolveGatewayModel()
		if provider, name, ok := strings.Cut(model, "/"); !ok || provider == "" || name == "" {
			return fmt.Errorf(
				"invalid text_to_music.model %q: must be of the form 'provider/model', e.g. 'elevenlabs/music_v2_5'",
				model,
			)
		}
	}

	if c.TextToSFX.Enabled {
		model := c.TextToSFX.ResolveGatewayModel()
		if provider, name, ok := strings.Cut(model, "/"); !ok || provider == "" || name == "" {
			return fmt.Errorf(
				"invalid text_to_sfx.model %q: must be of the form 'provider/model', e.g. 'elevenlabs/eleven_text_to_sound_v2'",
				model,
			)
		}
	}

	if c.TextToVideo.Enabled {
		if err := c.TextToVideo.validate(); err != nil {
			return err
		}
	}

	if c.VideoToSFX.Enabled {
		model := c.VideoToSFX.ResolveGatewayModel()
		if provider, name := ParseModel(model); provider == "" || name == "" {
			return fmt.Errorf(
				"invalid video_to_sfx.model %q: must be of the form 'provider/model', e.g. '%s'",
				model, VideoToSFXGatewayDefaultModel,
			)
		}
	}

	if repo := strings.TrimSpace(c.Agent.Skills.Repository); repo != "" {
		parts := strings.Split(repo, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return fmt.Errorf(
				"invalid agent.skills.repository %q: must be of the form <owner>/<repo>, e.g. %q",
				repo, DefaultSkillsRepository,
			)
		}
	}

	if err := c.Memory.Validate(); err != nil {
		return err
	}

	if err := c.Vision.Validate(); err != nil {
		return err
	}

	if err := c.Reminders.Validate(); err != nil {
		return fmt.Errorf("invalid reminders: %w", err)
	}
	if err := c.Hooks.Validate(); err != nil {
		return fmt.Errorf("invalid hooks: %w", err)
	}

	if err := c.Rooms.Validate(); err != nil {
		return fmt.Errorf("invalid rooms: %w", err)
	}

	return c.Queue.validate()
}

// validate checks the queue block: the backend must be one of the supported
// queue types and the poll interval, when set, must be a positive duration
func (q QueueConfig) validate() error {
	switch q.Type {
	case "", QueueTypeMemory, QueueTypeSQLite, QueueTypePostgres, QueueTypeRedis:
	default:
		return fmt.Errorf(
			"invalid queue.type %q: supported types are %q, %q, %q and %q",
			q.Type,
			QueueTypeMemory, QueueTypeSQLite, QueueTypePostgres, QueueTypeRedis,
		)
	}

	if q.PollInterval != "" {
		if d, err := time.ParseDuration(q.PollInterval); err != nil || d <= 0 {
			return fmt.Errorf(
				"invalid queue.poll_interval %q: must be a positive duration, e.g. %q",
				q.PollInterval,
				DefaultQueuePollInterval,
			)
		}
	}
	return nil
}

// IsA2AToolsEnabled checks if A2A tools should be enabled
// A2A tools are enabled when a2a.enabled is true, regardless of tools.enabled
func (c *Config) IsA2AToolsEnabled() bool {
	return c.A2A.Enabled
}

// IsAgentToolEnabled reports whether the Agent tool (local subagents) is on.
func (c *Config) IsAgentToolEnabled() bool {
	return c.Tools.Enabled && c.Tools.Agent.Enabled
}

// IsSpeechToTextEnabled reports whether the /voice chat shortcut and Telegram
// voice-message transcription are on.
func (c *Config) IsSpeechToTextEnabled() bool {
	return c.SpeechToText.Enabled
}

func (c *Config) GetAgentConfig() *AgentConfig {
	return &c.Agent
}

// ResolveMemoryDir resolves the directory that holds the memory index
// (MEMORY.md) and the fact-files. It honors an explicit Memory.Dir override
// and otherwise defaults to the global userspace ~/.infer/memory. The store is
// shared across all projects: global facts live at the root and project facts
// under a per-project subdirectory (<project-slug>/<slug>.md).
func (c *Config) ResolveMemoryDir() (string, error) {
	if strings.TrimSpace(c.Memory.Dir) != "" {
		return c.Memory.Dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ConfigDirName, MemoryDirName), nil
}

func (c *Config) GetTheme() string {
	return c.Chat.Theme
}

// SetConfigDir sets the configuration directory path
func (c *Config) SetConfigDir(dir string) {
	c.configDir = dir
}

// GetConfigDir returns the configuration directory path
func (c *Config) GetConfigDir() string {
	if c.configDir == "" {
		return ConfigDirName
	}
	return c.configDir
}

// ArtifactsDir returns the directory for intended agent deliverables
// (generated images, downloads, A2A artifacts) — separate from the tmp
// scratch dir so artifact collection never picks up transient files. It
// resolves under the per-project runtime root, not the config dir.
func (c *Config) ArtifactsDir() string {
	return filepath.Join(ProjectRuntimeDir(), ArtifactsDirName)
}

// SessionArtifactsDir returns the per-session subdirectory of ArtifactsDir so
// deliverables stay grouped by the conversation that produced them. An empty
// session ID falls back to the base artifacts dir. Separators are sanitized so
// a session ID can never escape the artifacts root.
func (c *Config) SessionArtifactsDir(sessionID string) string {
	if sessionID == "" {
		return c.ArtifactsDir()
	}
	safe := strings.NewReplacer("/", "-", "\\", "-", "..", "-").Replace(sessionID)
	return filepath.Join(c.ArtifactsDir(), safe)
}

// ResolveConfigDir searches the standard project then userspace locations
// for an existing config.yaml and returns its directory. Falls back to the
// default project directory name when nothing is found on disk.
func ResolveConfigDir() string {
	candidates := []string{DefaultConfigPath}
	if homeDir, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates, filepath.Join(homeDir, ConfigDirName, ConfigFileName))
	}
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			return filepath.Dir(path)
		}
	}
	return ConfigDirName
}

// DefaultLogsDir is the userspace log store (~/.infer/logs). Logs (CLI and
// gateway) are machine-scoped runtime state, not project state, and an
// explicit logging.dir config value still wins over this default.
func DefaultLogsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ConfigDirName, LogsDirName)
}

// TelemetryDir is the userspace telemetry store (~/.infer/telemetry). Telemetry
// is user-global: recorded and read here regardless of the working directory or
// any project-local .infer, so `infer stats` sees every session in one place.
// Falls back to a relative path only when $HOME is unknown.
func TelemetryDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(ConfigDirName, "telemetry")
	}
	return filepath.Join(home, ConfigDirName, "telemetry")
}

// InsightsDir is the userspace insights store (~/.infer/insights). It sits
// outside every list /reset wipes: a report generated before a reset is only
// useful if it outlives the sessions it was distilled from.
func InsightsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(ConfigDirName, InsightsDirName)
	}
	return filepath.Join(home, ConfigDirName, InsightsDirName)
}

// CustomToolsDir is the directory the user's custom tools load from:
// tools.custom_dir, else ~/.infer/tools.
func (c *Config) CustomToolsDir() string {
	return cmp.Or(c.Tools.CustomDir, filepath.Join(UserSpaceConfigDir(), CustomToolsDirName))
}

// ProjectToolsDirs are the working directory's custom tool directories, the
// first taking precedence: .infer/tools, then .agents/tools.
func ProjectToolsDirs() []string {
	return []string{filepath.Join(ConfigDirName, CustomToolsDirName), filepath.Join(AgentsDirName, CustomToolsDirName)}
}

// RealPath resolves the symlinks in the longest existing prefix of absPath,
// so a path that does not exist yet still resolves through its parents.
func RealPath(absPath string) string {
	existing, rest := absPath, ""
	for {
		if resolved, err := filepath.EvalSymlinks(existing); err == nil {
			return filepath.Join(resolved, rest)
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return absPath
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
}

// CanonicalPath is the spelling a path is identified under: symlinks resolved
// in the longest existing prefix and case folded. Compare two paths through it
// when they must be recognized under any alias.
func CanonicalPath(absPath string) string {
	return strings.ToLower(RealPath(absPath))
}

// RuntimeArtifactDirNames are the subdirectories of the per-project runtime
// root that hold process output rather than configuration. Exported so
// consumers that wipe runtime state (the /reset shortcut) reuse this list
// instead of a second hardcoded copy.
var RuntimeArtifactDirNames = []string{"history", "backups", "tmp", ArtifactsDirName, "exports"}

// UserspaceRuntimeDirNames are runtime dirs pinned under ~/.infer wherever
// config resolves: the artifact download dir, the plan store and the scratch
// dir. A project ./.infer/config.yaml turns GetConfigDir() into the relative
// ".infer", so anchoring them to the userspace dir keeps them reachable.
var UserspaceRuntimeDirNames = []string{ArtifactsDirName, "plans", "tmp"}

// KeyNamespace represents the namespace for key binding actions
type KeyNamespace string

// Namespace constants for organizing key binding actions
const (
	NamespaceGlobal       KeyNamespace = "global"
	NamespaceChat         KeyNamespace = "chat"
	NamespaceClipboard    KeyNamespace = "clipboard"
	NamespaceDisplay      KeyNamespace = "display"
	NamespaceHelp         KeyNamespace = "help"
	NamespaceMode         KeyNamespace = "mode"
	NamespaceNavigation   KeyNamespace = "navigation"
	NamespacePlanApproval KeyNamespace = "plan_approval"
	NamespaceTextEditing  KeyNamespace = "text_editing"
	NamespaceTools        KeyNamespace = "tools"
	NamespaceDiffViewer   KeyNamespace = "diff_viewer"
	NamespaceExplorer     KeyNamespace = "explorer"
)

// ActionID constructs a namespaced action ID from namespace and action name
// Format: "namespace_action" (e.g., "global_quit", "chat_enter_key_handler")
func ActionID(namespace KeyNamespace, action string) string {
	return string(namespace) + "_" + action
}

// Global port registry to prevent race conditions when allocating ports
var (
	allocatedPorts = make(map[int]bool)
	portMutex      sync.Mutex
)

// FindAvailablePort finds the next available port starting from basePort
// It checks up to 100 ports after the base port
// Binds to all interfaces (0.0.0.0) to match Docker's behavior
// Thread-safe: uses global port registry to prevent race conditions
func FindAvailablePort(basePort int) int {
	portMutex.Lock()
	defer portMutex.Unlock()

	for port := basePort; port < basePort+100; port++ {
		if allocatedPorts[port] {
			continue
		}

		address := fmt.Sprintf(":%d", port)
		listener, err := net.Listen("tcp", address)
		if err != nil {
			continue
		}
		_ = listener.Close()

		allocatedPorts[port] = true
		return port
	}
	return basePort
}

// ReleasePort hands a port from FindAvailablePort back, so an agent restarted
// in the same process can take its own port again.
func ReleasePort(port int) {
	portMutex.Lock()
	defer portMutex.Unlock()
	delete(allocatedPorts, port)
}
