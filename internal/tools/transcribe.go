package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	sdk "github.com/inference-gateway/sdk"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	sandbox "github.com/inference-gateway/cli/internal/sandbox"
)

// Argument names of the Transcribe manifest, and the result fields it reports
// besides the saved path.
const (
	transcribeArgAudio      = "audio"
	transcribeArgWords      = "words"
	transcribeArgOutputPath = "output_path"
	transcribeKeyText       = "text"
	transcribeKeyLanguage   = "language"
	transcribeKeyDuration   = "duration"
)

// transcriptFileMode lets the user's other programs open the saved transcript.
const transcriptFileMode os.FileMode = 0o644

// transcriptOutputExtension is the extension a saved transcript must carry.
const transcriptOutputExtension = ".json"

// transcribableExtensions are the audio formats the gateway transcribes.
var transcribableExtensions = []string{".flac", ".mp3", ".ogg", ".wav"}

// TranscribeTool transcribes an audio file through the gateway and optionally
// saves the timed transcript as JSON.
type TranscribeTool struct {
	config      *config.Config
	transcriber agentdomain.TranscriptionService
}

// NewTranscribeTool creates a new Transcribe tool.
func NewTranscribeTool(cfg *config.Config, transcriber agentdomain.TranscriptionService) *TranscribeTool {
	return &TranscribeTool{
		config:      cfg,
		transcriber: transcriber,
	}
}

// Manifest returns the tool's manifest with its configured require_approval.
func (t *TranscribeTool) Manifest() agentdomain.ToolManifest {
	return toolManifests.MustGet(ToolTranscribe).WithRequireApproval(t.config.Transcribe.RequireApproval)
}

// Definition returns the tool definition for Transcribe
func (t *TranscribeTool) Definition() sdk.ChatCompletionTool {
	return t.Manifest().Definition()
}

// Validate validates Transcribe arguments
func (t *TranscribeTool) Validate(args map[string]any) error {
	audio, ok := args[transcribeArgAudio].(string)
	if !ok || strings.TrimSpace(audio) == "" {
		return fmt.Errorf("%s is required and must be a file path", transcribeArgAudio)
	}
	if ext := strings.ToLower(filepath.Ext(strings.TrimSpace(audio))); !slices.Contains(transcribableExtensions, ext) {
		return fmt.Errorf("%s %q must be one of %s", transcribeArgAudio, audio, strings.Join(transcribableExtensions, ", "))
	}
	if raw, present := args[transcribeArgWords]; present && raw != nil {
		if _, ok := raw.(bool); !ok {
			return fmt.Errorf("%s must be a boolean", transcribeArgWords)
		}
	}
	if raw, present := args[transcribeArgOutputPath]; present && raw != nil {
		out, ok := raw.(string)
		if !ok {
			return fmt.Errorf("%s must be a string", transcribeArgOutputPath)
		}
		if out != "" && strings.ToLower(filepath.Ext(out)) != transcriptOutputExtension {
			return fmt.Errorf("%s %q must end in %s", transcribeArgOutputPath, out, transcriptOutputExtension)
		}
	}
	return nil
}

// Execute executes the Transcribe tool
func (t *TranscribeTool) Execute(ctx context.Context, args map[string]any) (*agentdomain.ToolExecutionResult, error) {
	if err := t.Validate(args); err != nil {
		return nil, err
	}
	audio, _ := args[transcribeArgAudio].(string)
	words, _ := args[transcribeArgWords].(bool)
	rawOut, _ := args[transcribeArgOutputPath].(string)
	start := time.Now()

	audioPath, err := t.resolveAudioPath(audio)
	if err != nil {
		return t.failure(start, args, err), nil
	}
	outPath, err := t.resolveOutputPath(ctx, rawOut)
	if err != nil {
		return t.failure(start, args, err), nil
	}

	transcript, err := t.transcriber.Transcribe(ctx, audioPath, words)
	if err != nil {
		return t.failure(start, args, err), nil
	}
	if outPath != "" {
		if err := saveTranscript(outPath, transcript); err != nil {
			return t.failure(start, args, err), nil
		}
	}

	return &agentdomain.ToolExecutionResult{
		ToolName:  ToolTranscribe,
		Arguments: args,
		Success:   true,
		Duration:  time.Since(start),
		Data: map[string]any{
			transcribeKeyText:     transcript.Text,
			transcribeKeyLanguage: transcript.Language,
			transcribeKeyDuration: transcript.Duration,
			savedPathKey:          outPath,
		},
	}, nil
}

// resolveAudioPath confines the audio to a readable file the sandbox lets the
// agent read.
func (t *TranscribeTool) resolveAudioPath(raw string) (string, error) {
	path, err := filepath.Abs(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("resolving %s path %q: %w", transcribeArgAudio, raw, err)
	}
	if err := sandbox.ValidateRead(t.config, path); err != nil {
		return "", err
	}
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		return "", fmt.Errorf("%s %q is not a readable audio file", transcribeArgAudio, raw)
	}
	return path, nil
}

// resolveOutputPath confines the transcript to a path the sandbox lets the
// agent write, or returns "" when none is asked for.
func (t *TranscribeTool) resolveOutputPath(ctx context.Context, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	path, err := filepath.Abs(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("resolving %s %q: %w", transcribeArgOutputPath, raw, err)
	}
	if err := sandbox.ValidateWrite(ctx, t.config, path); err != nil {
		return "", err
	}
	return path, nil
}

// saveTranscript writes the transcript as indented JSON, creating its directory.
func saveTranscript(path string, transcript agentdomain.Transcript) error {
	body, err := json.MarshalIndent(transcript, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the transcript: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating the transcript directory: %w", err)
	}
	if err := os.WriteFile(path, body, transcriptFileMode); err != nil {
		return fmt.Errorf("saving the transcript: %w", err)
	}
	return nil
}

// failure builds the failed ToolExecutionResult for Execute.
func (t *TranscribeTool) failure(start time.Time, args map[string]any, err error) *agentdomain.ToolExecutionResult {
	return &agentdomain.ToolExecutionResult{
		ToolName:  ToolTranscribe,
		Arguments: args,
		Success:   false,
		Duration:  time.Since(start),
		Error:     err.Error(),
	}
}

// IsEnabled reports whether the feature is enabled.
func (t *TranscribeTool) IsEnabled() bool {
	return t.config.Transcribe.Enabled && t.transcriber != nil
}

// FormatPreview formats the result for display preview
func (t *TranscribeTool) FormatPreview(result *agentdomain.ToolExecutionResult) string {
	return t.FormatResult(result, agentdomain.FormatterShort)
}

// FormatForLLM formats the result for LLM consumption
func (t *TranscribeTool) FormatForLLM(result *agentdomain.ToolExecutionResult) string {
	return t.FormatResult(result, agentdomain.FormatterLLM)
}

// FormatResult formats the result: the preview names the spoken length, every
// other view carries the text and where the transcript was saved.
func (t *TranscribeTool) FormatResult(result *agentdomain.ToolExecutionResult, formatType agentdomain.FormatterType) string {
	if result == nil {
		return "Error: no result"
	}
	if !result.Success {
		return "Transcription failed: " + result.Error
	}
	data, _ := result.Data.(map[string]any)
	text, _ := data[transcribeKeyText].(string)
	duration, _ := data[transcribeKeyDuration].(float64)
	if formatType == agentdomain.FormatterShort {
		return fmt.Sprintf("Transcribed %.1f s of audio", duration)
	}
	summary := fmt.Sprintf("Transcript: %q", text)
	if path, _ := data[savedPathKey].(string); path != "" {
		summary += "\nSaved with timestamps to " + path
	}
	return NewBaseFormatter(ToolTranscribe).FormatExpanded(result, summary)
}
