package runtime

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	require "github.com/stretchr/testify/require"

	config "github.com/inference-gateway/cli/config"
)

// TestLoadConfigFromViper_ChannelsDefaultsWhenFileAbsent confirms that
// runtime falls back to DefaultChannelsConfig when no channels.yaml exists,
// so a fresh checkout doesn't crash the daemon when it
// tries to read cfg.Channels.
func TestLoadConfigFromViper_ChannelsDefaultsWhenFileAbsent(t *testing.T) {
	withHermeticEnv(t)
	initConfig()

	defaults := config.DefaultChannelsConfig()
	require.Equal(t, defaults.Enabled, Cfg.Channels.Enabled)
	require.Equal(t, defaults.MaxWorkers, Cfg.Channels.MaxWorkers)
	require.Equal(t, defaults.RequireApproval, Cfg.Channels.RequireApproval)
	require.Equal(t, defaults.Telegram.PollTimeout, Cfg.Channels.Telegram.PollTimeout)
	require.Equal(t, defaults.WhatsApp.WebhookPort, Cfg.Channels.WhatsApp.WebhookPort)
}

// TestLoadConfigFromViper_ChannelsLoadsFromUserspace verifies the project
// → userspace fallback by writing channels.yaml only to ~/.infer/ (the
// hermetic HOME) and confirming initConfig picks it up.
func TestLoadConfigFromViper_ChannelsLoadsFromUserspace(t *testing.T) {
	withHermeticEnv(t)

	homeDir := os.Getenv("HOME")
	channelsPath := filepath.Join(homeDir, config.ConfigDirName, config.ChannelsFileName)
	require.NoError(t, config.SaveChannels(channelsPath, &config.ChannelsConfig{
		Enabled:    true,
		MaxWorkers: 12,
		Telegram: config.TelegramChannelConfig{
			Enabled:  true,
			BotToken: "from-userspace",
		},
	}))

	initConfig()

	require.True(t, Cfg.Channels.Enabled)
	require.Equal(t, 12, Cfg.Channels.MaxWorkers)
	require.True(t, Cfg.Channels.Telegram.Enabled)
	require.Equal(t, "from-userspace", Cfg.Channels.Telegram.BotToken)
}

// TestLoadConfigFromViper_ChannelsEnvOverridesFile pins the precedence
// order: env > file > in-code defaults. The docker-compose example in
// examples/telegram-channel ships INFER_CHANNELS_TELEGRAM_BOT_TOKEN as an
// env var rather than committing the secret to channels.yaml, so this
// path must keep working.
func TestLoadConfigFromViper_ChannelsEnvOverridesFile(t *testing.T) {
	withHermeticEnv(t)

	homeDir := os.Getenv("HOME")
	channelsPath := filepath.Join(homeDir, config.ConfigDirName, config.ChannelsFileName)
	require.NoError(t, config.SaveChannels(channelsPath, &config.ChannelsConfig{
		Enabled:  false,
		Telegram: config.TelegramChannelConfig{Enabled: false, BotToken: "from-file"},
	}))

	t.Setenv("INFER_CHANNELS_ENABLED", "true")
	t.Setenv("INFER_CHANNELS_TELEGRAM_ENABLED", "true")
	t.Setenv("INFER_CHANNELS_TELEGRAM_BOT_TOKEN", "from-env")
	t.Setenv("INFER_CHANNELS_TELEGRAM_ALLOWED_USERS", "111, 222")
	t.Setenv("INFER_CHANNELS_MAX_WORKERS", "9")
	t.Setenv("INFER_CHANNELS_REQUIRE_APPROVAL", "false")
	t.Setenv("INFER_CHANNELS_MAX_TOOL_RESULT_LEN", "50")

	initConfig()

	require.True(t, Cfg.Channels.Enabled, "INFER_CHANNELS_ENABLED should win")
	require.True(t, Cfg.Channels.Telegram.Enabled)
	require.Equal(t, "from-env", Cfg.Channels.Telegram.BotToken)
	require.Equal(t, []string{"111", "222"}, Cfg.Channels.Telegram.AllowedUsers)
	require.Equal(t, 9, Cfg.Channels.MaxWorkers)
	require.False(t, Cfg.Channels.RequireApproval)
	require.Equal(t, 50, Cfg.Channels.ToolResultLimit())
}

// TestLoadConfigFromViper_ChannelsBlockInConfigYAMLIsIgnored asserts the
// hard contract: a stale `channels:` block in config.yaml must be ignored
// at runtime. Only channels.yaml feeds cfg.Channels. `infer init` provides
// the migration path. The loader does not.
func TestLoadConfigFromViper_ChannelsBlockInConfigYAMLIsIgnored(t *testing.T) {
	withHermeticEnv(t)

	homeDir := os.Getenv("HOME")
	configDir := filepath.Join(homeDir, config.ConfigDirName)
	require.NoError(t, os.MkdirAll(configDir, 0755))

	configYAML := `---
channels:
  enabled: true
  telegram:
    enabled: true
    bot_token: legacy-token
`
	require.NoError(t, os.WriteFile(filepath.Join(configDir, config.ConfigFileName), []byte(configYAML), 0644))

	initConfig()

	require.False(t, Cfg.Channels.Enabled, "legacy channels: block in config.yaml must not enable channels")
	require.False(t, Cfg.Channels.Telegram.Enabled)
	require.Empty(t, Cfg.Channels.Telegram.BotToken)
}

// TestLoadConfigFromViper_DaemonAwayExitDefaultsAndEnv pins away_exit's minute
// default without a daemon.yaml and the INFER_DAEMON_AWAY_EXIT override.
func TestLoadConfigFromViper_DaemonAwayExitDefaultsAndEnv(t *testing.T) {
	withHermeticEnv(t)
	initConfig()
	require.Equal(t, time.Minute, Cfg.Daemon.AwayExit)

	t.Setenv("INFER_DAEMON_AWAY_EXIT", "5m")
	initConfig()
	require.Equal(t, 5*time.Minute, Cfg.Daemon.AwayExit)
}

// TestLoadConfigFromViper_DaemonMaxArtifactDefaultsAndEnv pins the 1 GiB
// artifact cap without a daemon.yaml and the INFER_DAEMON_MAX_ARTIFACT_MB override.
func TestLoadConfigFromViper_DaemonMaxArtifactDefaultsAndEnv(t *testing.T) {
	withHermeticEnv(t)
	initConfig()
	require.Equal(t, int64(1<<30), Cfg.Daemon.MaxArtifactBytes())

	t.Setenv("INFER_DAEMON_MAX_ARTIFACT_MB", "2048")
	initConfig()
	require.Equal(t, int64(2<<30), Cfg.Daemon.MaxArtifactBytes())
}

// TestLoadConfigFromViper_DaemonMaxDownloadDefaultsAndEnv pins the 10 MB
// download cap without a daemon.yaml and the INFER_DAEMON_MAX_DOWNLOAD_MB override.
func TestLoadConfigFromViper_DaemonMaxDownloadDefaultsAndEnv(t *testing.T) {
	withHermeticEnv(t)
	initConfig()
	require.Equal(t, int64(10<<20), Cfg.Daemon.MaxDownloadBytes())

	t.Setenv("INFER_DAEMON_MAX_DOWNLOAD_MB", "25")
	initConfig()
	require.Equal(t, int64(25<<20), Cfg.Daemon.MaxDownloadBytes())
}

// TestLoadConfigFromViper_ChatAGUILoopbackFromEnv pins the default and the name
// that turns it off, which the e2e suite sets to run the direct path.
func TestLoadConfigFromViper_ChatAGUILoopbackFromEnv(t *testing.T) {
	withHermeticEnv(t)
	initConfig()
	require.True(t, Cfg.Chat.AGUILoopback)

	t.Setenv("INFER_CHAT_AGUI_LOOPBACK", "false")
	initConfig()
	require.False(t, Cfg.Chat.AGUILoopback)
}
