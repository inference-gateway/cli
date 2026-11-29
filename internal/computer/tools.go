package computer

import (
	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	computerdomain "github.com/inference-gateway/cli/internal/computer/domain"
	utils "github.com/inference-gateway/cli/internal/platform/utils"
)

// FrameSourceLookup resolves named frame sources. The tool registry satisfies it.
type FrameSourceLookup interface {
	FrameSource(name string) (agentdomain.FrameSource, bool)
	FrameSourceNames() []string
}

// rateLimiter is the slice of the shared rate limiter the computer tools use.
type rateLimiter interface {
	CheckAndRecord(toolName string) error
}

// NewTools builds the computer-use tool set. GetLatestFrame is always included
// because cameras use it too. Computer is gated on computer_use.enabled and the
// Record tools on computer_use.recording.enabled. A nil notifier publishes
// nothing, screen parks Computer's input while a person holds the screen and
// cues draw Computer's actions on the screen.
func NewTools(cfg *config.Config, frames FrameSourceLookup, annotator agentdomain.ImageAnnotator, recorder *ScreenRecorder, notifier agentdomain.UINotifier, screen computerdomain.ScreenControl, cues computerdomain.ScreenCues) map[string]agentdomain.Tool {
	tools := map[string]agentdomain.Tool{
		ToolGetLatestFrame: NewGetLatestFrameTool(cfg, frames, annotator),
	}
	if cfg.ComputerUse.Enabled {
		tools[ToolComputer] = NewComputerTool(cfg, utils.NewRateLimiter(cfg.ComputerUse.RateLimit), notifier, screen, cues)
	}
	if cfg.ComputerUse.Recording.Enabled {
		tools[ToolRecordStart] = &recordTool{config: cfg, recorder: recorder}
		tools[ToolRecordStop] = &recordTool{config: cfg, recorder: recorder, stop: true}
	}
	return tools
}
