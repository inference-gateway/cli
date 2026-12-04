package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"

	agentdomainmocks "github.com/inference-gateway/cli/tests/mocks/agentdomain"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

var heardTranscript = agentdomain.Transcript{
	Language: "en",
	Duration: 1.5,
	Text:     "Hello world.",
	Segments: []agentdomain.TranscriptSegment{{ID: 0, Start: 0, End: 1.4, Text: "Hello world."}},
	Words:    []agentdomain.TranscriptWord{{Word: "Hello", Start: 0, End: 0.5}, {Word: "world.", Start: 0.5, End: 1.4}},
}

// newTestTranscribeTool runs in a fresh working directory holding tmp/audio.wav.
func newTestTranscribeTool(t *testing.T, enabled bool, transcriber agentdomain.TranscriptionService) *TranscribeTool {
	t.Helper()
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll("tmp", 0o755))
	require.NoError(t, os.WriteFile(filepath.Join("tmp", "audio.wav"), []byte("RIFF"), 0o600))
	cfg := config.DefaultConfig()
	cfg.Prompts = *config.DefaultPromptsConfig()
	cfg.Transcribe.Enabled = enabled
	return NewTranscribeTool(cfg, transcriber)
}

func TestTranscribeTool_IsEnabled(t *testing.T) {
	assert.True(t, newTestTranscribeTool(t, true, &agentdomainmocks.FakeTranscriptionService{}).IsEnabled())
	assert.False(t, newTestTranscribeTool(t, false, &agentdomainmocks.FakeTranscriptionService{}).IsEnabled())
	assert.False(t, newTestTranscribeTool(t, true, nil).IsEnabled())
}

func TestTranscribeTool_Validate(t *testing.T) {
	tool := newTestTranscribeTool(t, true, &agentdomainmocks.FakeTranscriptionService{})

	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"audio in a subdirectory", map[string]any{"audio": "tmp/audio.wav"}, ""},
		{"words and a json output", map[string]any{"audio": "tmp/audio.wav", "words": true, "output_path": "tmp/words.json"}, ""},
		{"no audio", map[string]any{}, "audio is required"},
		{"a format the gateway cannot read", map[string]any{"audio": "clip.m4a"}, "must be one of"},
		{"words that are not a boolean", map[string]any{"audio": "tmp/audio.wav", "words": "yes"}, "must be a boolean"},
		{"an output that is not json", map[string]any{"audio": "tmp/audio.wav", "output_path": "tmp/words.txt"}, "must end in .json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tool.Validate(tc.args)
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestTranscribeTool_Execute(t *testing.T) {
	t.Run("transcribes and saves the timed transcript", func(t *testing.T) {
		fake := &agentdomainmocks.FakeTranscriptionService{}
		fake.TranscribeReturns(heardTranscript, nil)
		tool := newTestTranscribeTool(t, true, fake)

		result, err := tool.Execute(context.Background(), map[string]any{"audio": "tmp/audio.wav", "words": true, "output_path": "tmp/words.json"})
		require.NoError(t, err)
		require.True(t, result.Success, result.Error)

		_, audioPath, words := fake.TranscribeArgsForCall(0)
		assert.True(t, filepath.IsAbs(audioPath))
		assert.Equal(t, "audio.wav", filepath.Base(audioPath))
		assert.True(t, words)

		saved, err := os.ReadFile(filepath.Join("tmp", "words.json"))
		require.NoError(t, err)
		var transcript agentdomain.Transcript
		require.NoError(t, json.Unmarshal(saved, &transcript))
		assert.Equal(t, heardTranscript, transcript)

		llm := tool.FormatForLLM(result)
		assert.Contains(t, llm, `"Hello world."`)
		assert.Contains(t, llm, "words.json")
		assert.Equal(t, "Transcribed 1.5 s of audio", tool.FormatPreview(result))
	})

	t.Run("returns the text without saving when no output is named", func(t *testing.T) {
		fake := &agentdomainmocks.FakeTranscriptionService{}
		fake.TranscribeReturns(heardTranscript, nil)
		tool := newTestTranscribeTool(t, true, fake)

		result, err := tool.Execute(context.Background(), map[string]any{"audio": "tmp/audio.wav"})
		require.NoError(t, err)
		require.True(t, result.Success, result.Error)
		assert.NotContains(t, tool.FormatForLLM(result), "Saved with timestamps")
	})

	t.Run("fails on a missing audio file without calling the gateway", func(t *testing.T) {
		fake := &agentdomainmocks.FakeTranscriptionService{}
		tool := newTestTranscribeTool(t, true, fake)

		result, err := tool.Execute(context.Background(), map[string]any{"audio": "tmp/missing.wav"})
		require.NoError(t, err)
		assert.False(t, result.Success)
		assert.Contains(t, result.Error, "not a readable audio file")
		assert.Zero(t, fake.TranscribeCallCount())
	})

	t.Run("reports the gateway's error", func(t *testing.T) {
		fake := &agentdomainmocks.FakeTranscriptionService{}
		fake.TranscribeReturns(agentdomain.Transcript{}, assert.AnError)
		tool := newTestTranscribeTool(t, true, fake)

		result, err := tool.Execute(context.Background(), map[string]any{"audio": "tmp/audio.wav"})
		require.NoError(t, err)
		assert.False(t, result.Success)
		assert.Contains(t, tool.FormatForLLM(result), "Transcription failed")
	})
}
