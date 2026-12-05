package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

// The gateway's transcription route under the endpoint URL and the fields of
// its multipart form.
const (
	transcriptionsRoute          = "/audio/transcriptions"
	transcriptionFormModel       = "model"
	transcriptionFormFile        = "file"
	transcriptionFormFormat      = "response_format"
	transcriptionFormGranularity = "timestamp_granularities[]"
	transcriptionVerboseJSON     = "verbose_json"
	transcriptionWordTimestamps  = "word"
	transcriptionSegmentTimes    = "segment"
)

// engineWaitBudget caps how long a transcription waits for the gateway to
// finish downloading its local engine. The transcription itself runs on the
// caller's context. defaultRetryAfter is the wait when a 503 names none.
const (
	engineWaitBudget  = 3 * time.Minute
	defaultRetryAfter = 10 * time.Second
	headerRetryAfter  = "Retry-After"
)

// TranscriptionService transcribes audio through the gateway's transcription
// API (POST /v1/audio/transcriptions, multipart/form-data), so requests show
// up in gateway logs and traces. It implements agentdomain.TranscriptionService.
type TranscriptionService struct {
	config   *config.Config
	endpoint GatewayEndpoint
}

// NewTranscriptionService creates a new gateway-backed transcription service.
func NewTranscriptionService(cfg *config.Config, endpoint GatewayEndpoint) *TranscriptionService {
	return &TranscriptionService{
		config:   cfg,
		endpoint: endpoint,
	}
}

// Transcribe uploads the audio and returns the gateway's verbose_json
// transcript. While the gateway answers 503 - its local engine is still
// downloading - it waits as Retry-After says and asks again, within
// engineWaitBudget.
func (s *TranscriptionService) Transcribe(ctx context.Context, audioPath string, words bool) (agentdomain.Transcript, error) {
	model := s.config.Transcribe.ResolveGatewayModel()
	audio, err := os.ReadFile(audioPath) // nolint:gosec
	if err != nil {
		return agentdomain.Transcript{}, fmt.Errorf("reading audio %q: %w", audioPath, err)
	}
	form, formType, err := transcriptionForm(model, filepath.Base(audioPath), audio, words)
	if err != nil {
		return agentdomain.Transcript{}, fmt.Errorf("building the transcription form: %w", err)
	}

	waitCtx, cancel := context.WithTimeout(ctx, engineWaitBudget)
	defer cancel()
	for {
		resp, err := s.post(ctx, form, formType)
		if err != nil {
			return agentdomain.Transcript{}, fmt.Errorf("transcription with %s failed: %w", model, err)
		}
		if resp.StatusCode != http.StatusServiceUnavailable {
			transcript, err := readTranscript(resp, model)
			_ = resp.Body.Close()
			return transcript, err
		}
		notReady := gatewayErrorMessage(resp.Body)
		_ = resp.Body.Close()
		select {
		case <-waitCtx.Done():
			return agentdomain.Transcript{}, fmt.Errorf("the gateway was not ready to transcribe with %s in time: %w", model, notReady)
		case <-time.After(retryAfter(resp.Header)):
		}
	}
}

// post sends the form once to the transcription route.
func (s *TranscriptionService) post(ctx context.Context, form []byte, formType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint.URL+transcriptionsRoute, bytes.NewReader(form))
	if err != nil {
		return nil, err
	}
	req.Header.Set(headerContentType, formType)
	if s.endpoint.APIKey != "" {
		req.Header.Set(headerAuthorization, bearerScheme+s.endpoint.APIKey)
	}
	return s.endpoint.Client.Do(req)
}

// transcriptionForm encodes the request for a verbose_json transcript with
// segment timestamps, and word timestamps too when words is set.
func transcriptionForm(model, fileName string, audio []byte, words bool) ([]byte, string, error) {
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	fields := [][2]string{
		{transcriptionFormModel, model},
		{transcriptionFormFormat, transcriptionVerboseJSON},
		{transcriptionFormGranularity, transcriptionSegmentTimes},
	}
	if words {
		fields = append(fields, [2]string{transcriptionFormGranularity, transcriptionWordTimestamps})
	}
	for _, field := range fields {
		if err := writer.WriteField(field[0], field[1]); err != nil {
			return nil, "", err
		}
	}
	part, err := writer.CreateFormFile(transcriptionFormFile, fileName)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(audio); err != nil {
		return nil, "", err
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return form.Bytes(), writer.FormDataContentType(), nil
}

// readTranscript decodes the gateway's answer, or returns an error carrying
// its own message. A 413 names the request-body limit to raise.
func readTranscript(resp *http.Response, model string) (agentdomain.Transcript, error) {
	if resp.StatusCode >= http.StatusMultipleChoices {
		err := gatewayErrorMessage(resp.Body)
		if resp.StatusCode == http.StatusRequestEntityTooLarge {
			return agentdomain.Transcript{}, fmt.Errorf("transcription with %s: the audio exceeds the gateway's SERVER_MAX_REQUEST_BODY_SIZE; send a shorter clip or raise the gateway's limit: %w", model, err)
		}
		return agentdomain.Transcript{}, fmt.Errorf("transcription with %s failed: %w", model, err)
	}
	var transcript agentdomain.Transcript
	if err := json.NewDecoder(resp.Body).Decode(&transcript); err != nil {
		return agentdomain.Transcript{}, fmt.Errorf("reading the transcript from the gateway: %w", err)
	}
	return transcript, nil
}

// retryAfter is how long a 503 asks to wait, in whole seconds.
func retryAfter(header http.Header) time.Duration {
	seconds, err := strconv.Atoi(header.Get(headerRetryAfter))
	if err != nil || seconds <= 0 {
		return defaultRetryAfter
	}
	return time.Duration(seconds) * time.Second
}
