package infrastructure

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

const verboseTranscript = `{"language":"en","duration":1.5,"text":"Hello world.",
"segments":[{"id":0,"start":0,"end":1.4,"text":"Hello world.","tokens":[],"temperature":0}],
"words":[{"word":"Hello","start":0,"end":0.5},{"word":"world.","start":0.5,"end":1.4}]}`

// transcriptionGateway stands in for /v1/audio/transcriptions. It answers the
// first notReady calls with a 503 and Retry-After of one second, then 200
// with verboseTranscript, and records the last form it got.
func transcriptionGateway(t *testing.T, notReady int64) (*TranscriptionService, *http.Request, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	last := &http.Request{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/audio/transcriptions", r.URL.Path)
		require.NoError(t, r.ParseMultipartForm(1<<20))
		*last = *r
		if calls.Add(1) <= notReady {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"transcription assets are still downloading"}`))
			return
		}
		_, _ = w.Write([]byte(verboseTranscript))
	}))
	t.Cleanup(server.Close)
	svc := NewTranscriptionService(config.DefaultConfig(), GatewayEndpoint{Client: server.Client(), URL: server.URL + "/v1", APIKey: "gateway-key"})
	return svc, last, &calls
}

func writeAudio(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "speech.wav")
	require.NoError(t, os.WriteFile(path, []byte("RIFF"), 0o600))
	return path
}

func TestTranscriptionServiceTranscribe(t *testing.T) {
	t.Run("asks for verbose_json with word timestamps and decodes it", func(t *testing.T) {
		svc, last, _ := transcriptionGateway(t, 0)

		transcript, err := svc.Transcribe(context.Background(), writeAudio(t), true)
		require.NoError(t, err)
		assert.Equal(t, "Hello world.", transcript.Text)
		assert.Equal(t, 1.5, transcript.Duration)
		assert.Equal(t, []agentdomain.TranscriptWord{{Word: "Hello", Start: 0, End: 0.5}, {Word: "world.", Start: 0.5, End: 1.4}}, transcript.Words)
		require.Len(t, transcript.Segments, 1)

		assert.Equal(t, config.TranscribeGatewayDefaultModel, last.FormValue("model"))
		assert.Equal(t, "verbose_json", last.FormValue("response_format"))
		assert.ElementsMatch(t, []string{"segment", "word"}, last.MultipartForm.Value["timestamp_granularities[]"])
		assert.Equal(t, "Bearer gateway-key", last.Header.Get("Authorization"))
		_, header, err := last.FormFile("file")
		require.NoError(t, err)
		assert.Equal(t, "speech.wav", header.Filename)
	})

	t.Run("asks for segment timestamps only without words", func(t *testing.T) {
		svc, last, _ := transcriptionGateway(t, 0)

		_, err := svc.Transcribe(context.Background(), writeAudio(t), false)
		require.NoError(t, err)
		assert.Equal(t, []string{"segment"}, last.MultipartForm.Value["timestamp_granularities[]"])
	})

	t.Run("waits while the gateway is still downloading its engine", func(t *testing.T) {
		svc, _, calls := transcriptionGateway(t, 1)

		transcript, err := svc.Transcribe(context.Background(), writeAudio(t), false)
		require.NoError(t, err)
		assert.Equal(t, "Hello world.", transcript.Text)
		assert.Equal(t, int64(2), calls.Load(), "a 503 is retried after Retry-After")
	})

	t.Run("gives up with the gateway's message when the caller stops waiting", func(t *testing.T) {
		svc, _, _ := transcriptionGateway(t, 100)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := svc.Transcribe(ctx, writeAudio(t), false)
		require.Error(t, err)
	})
}

func TestTranscriptionServiceSurfacesGatewayErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"The Transcriptions API is not enabled. Set TRANSCRIPTIONS_ENABLED=true to enable it."}`))
	}))
	t.Cleanup(server.Close)
	svc := NewTranscriptionService(config.DefaultConfig(), GatewayEndpoint{Client: server.Client(), URL: server.URL + "/v1"})

	_, err := svc.Transcribe(context.Background(), writeAudio(t), false)
	require.ErrorContains(t, err, "TRANSCRIPTIONS_ENABLED=true")
}
