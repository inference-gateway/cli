package infrastructure

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

const (
	httpEmailTimeout      = 30 * time.Second
	httpEmailErrorExcerpt = 512
)

// httpEmailEnvelope is the JSON body the http provider posts. Its field names
// follow AgentMail's send endpoint so that service works by config alone.
type httpEmailEnvelope struct {
	To          string                `json:"to"`
	Subject     string                `json:"subject"`
	Text        string                `json:"text,omitempty"`
	HTML        string                `json:"html,omitempty"`
	Attachments []httpEmailAttachment `json:"attachments,omitempty"`
}

type httpEmailAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Content     string `json:"content"`
}

// HTTPEmailSender posts the envelope to a JSON mail API with the configured
// headers. From is not part of the envelope: the API's inbox decides it.
type HTTPEmailSender struct {
	cfg    config.HTTPEmailConfig
	client *http.Client
}

// NewHTTPEmailSender creates a sender for the configured endpoint.
func NewHTTPEmailSender(_ string, cfg config.HTTPEmailConfig) *HTTPEmailSender {
	return &HTTPEmailSender{cfg: cfg, client: &http.Client{Timeout: httpEmailTimeout}}
}

// SendEmail posts one message and treats any non-2xx status as a failure.
// Credentials stay in headers, so an error never carries them.
func (s *HTTPEmailSender) SendEmail(ctx context.Context, email agentdomain.Email) error {
	if s.cfg.URL == "" {
		return fmt.Errorf("tools.send_email.http.url is not configured")
	}
	body, err := json.Marshal(envelopeFor(email))
	if err != nil {
		return fmt.Errorf("encoding email: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("building email request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if s.cfg.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.cfg.BearerToken)
	}
	for name, value := range s.cfg.Headers {
		req.Header.Set(name, value)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("posting email: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		excerpt, _ := io.ReadAll(io.LimitReader(resp.Body, httpEmailErrorExcerpt))
		return fmt.Errorf("email http provider: %s: %s", resp.Status, bytes.TrimSpace(excerpt))
	}
	return nil
}

func envelopeFor(email agentdomain.Email) httpEmailEnvelope {
	env := httpEmailEnvelope{To: email.To, Subject: email.Subject}
	if email.HTML {
		env.HTML = email.Body
	} else {
		env.Text = email.Body
	}
	for _, a := range email.Attachments {
		env.Attachments = append(env.Attachments, httpEmailAttachment{
			Filename:    a.Filename,
			ContentType: a.ContentType,
			Content:     base64.StdEncoding.EncodeToString(a.Content),
		})
	}
	return env
}
