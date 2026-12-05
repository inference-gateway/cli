package shortcuts

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

// AudioRecorder records microphone audio to a WAV file. EnsureAvailable returns
// an actionable error when no capture tool is installed, before recording.
type AudioRecorder interface {
	EnsureAvailable() error
	Record(ctx context.Context, maxSeconds int) (wavPath string, err error)
}

// VoiceShortcut records the microphone, transcribes the recording through the
// gateway, and places the resulting text into the chat input field.
type VoiceShortcut struct {
	cfg         config.SpeechToTextConfig
	recorder    AudioRecorder
	transcriber agentdomain.TranscriptionService
}

// NewVoiceShortcut creates a new VoiceShortcut.
func NewVoiceShortcut(cfg config.SpeechToTextConfig, recorder AudioRecorder, transcriber agentdomain.TranscriptionService) *VoiceShortcut {
	return &VoiceShortcut{
		cfg:         cfg,
		recorder:    recorder,
		transcriber: transcriber,
	}
}

func (v *VoiceShortcut) GetName() string { return "voice" }
func (v *VoiceShortcut) GetDescription() string {
	return "Record from the microphone and transcribe to the input field through the gateway"
}
func (v *VoiceShortcut) GetUsage() string { return "/voice [seconds]" }

func (v *VoiceShortcut) CanExecute(args []string) bool {
	if len(args) > 1 {
		return false
	}
	if len(args) == 1 {
		if _, err := strconv.Atoi(strings.TrimSpace(args[0])); err != nil {
			return false
		}
	}
	return true
}

func (v *VoiceShortcut) Execute(ctx context.Context, args []string) (ShortcutResult, error) {
	seconds := v.maxRecordingSeconds()
	if len(args) == 1 {
		n, err := strconv.Atoi(strings.TrimSpace(args[0]))
		if err != nil || n <= 0 {
			return ShortcutResult{Output: fmt.Sprintf("Invalid duration %q (expected a positive number of seconds)", args[0]), Success: false}, nil
		}
		seconds = n
	}

	if err := v.recorder.EnsureAvailable(); err != nil {
		return ShortcutResult{Output: fmt.Sprintf("%v", err), Success: false}, nil
	}

	wavPath, err := v.recorder.Record(ctx, seconds)
	if err != nil {
		return ShortcutResult{Output: fmt.Sprintf("Recording failed: %v", err), Success: false}, nil
	}
	defer func() { _ = os.Remove(wavPath) }()

	transcript, err := v.transcriber.Transcribe(ctx, wavPath, false)
	if err != nil {
		return ShortcutResult{Output: fmt.Sprintf("Transcription failed: %v", err), Success: false}, nil
	}

	text := transcript.Text
	if strings.TrimSpace(text) == "" {
		return ShortcutResult{Output: "No speech detected", Success: true}, nil
	}

	return ShortcutResult{
		Success:    true,
		SideEffect: SideEffectSetInput,
		Data:       text,
	}, nil
}

// maxRecordingSeconds returns the configured recording cap, defaulting to 30.
func (v *VoiceShortcut) maxRecordingSeconds() int {
	if v.cfg.MaxRecordingSeconds > 0 {
		return v.cfg.MaxRecordingSeconds
	}
	return 30
}
