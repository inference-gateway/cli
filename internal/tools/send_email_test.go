package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentdomainmocks "github.com/inference-gateway/cli/tests/mocks/agentdomain"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

const (
	testSMTPPassword = "s3cret-smtp-password"
	testSessionID    = "session-email"
)

func newSendEmailCfg(t *testing.T) *config.Config {
	t.Helper()
	cfg := &config.Config{
		Tools: config.ToolsConfig{
			Enabled: true,
			SendEmail: config.SendEmailToolConfig{
				Enabled:           true,
				Provider:          config.EmailProviderSMTP,
				From:              "agent@example.com",
				DefaultRecipient:  "me@example.com",
				AllowedRecipients: []string{"team@example.com", "partner.org"},
				SMTP:              config.SMTPEmailConfig{Host: "localhost", Password: testSMTPPassword},
			},
		},
		Prompts: *config.DefaultPromptsConfig(),
	}
	t.Setenv("HOME", t.TempDir())
	t.Chdir(t.TempDir())
	return cfg
}

func sessionCtx() context.Context {
	return agentdomain.WithSessionID(context.Background(), testSessionID)
}

func writeArtifact(t *testing.T, cfg *config.Config, name, content string) string {
	t.Helper()
	dir := cfg.SessionArtifactsDir(testSessionID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSendEmailTool_Recipients(t *testing.T) {
	tests := []struct {
		name    string
		to      any
		wantTo  string
		wantErr string
	}{
		{name: "default recipient when to is omitted", wantTo: "me@example.com"},
		{name: "default recipient is case-insensitive", to: "ME@example.com", wantTo: "ME@example.com"},
		{name: "listed address", to: "team@example.com", wantTo: "team@example.com"},
		{name: "listed domain", to: "anyone@partner.org", wantTo: "anyone@partner.org"},
		{name: "listed domain subdomain", to: "anyone@mail.partner.org", wantTo: "anyone@mail.partner.org"},
		{name: "unlisted address", to: "stranger@example.com", wantErr: "not allowed"},
		{name: "domain as substring is rejected", to: "x@notpartner.org", wantErr: "not allowed"},
		{name: "malformed address", to: "partner.org", wantErr: "not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sender := &agentdomainmocks.FakeEmailSender{}
			tool := NewSendEmailTool(newSendEmailCfg(t), sender)
			args := map[string]any{"subject": "Report", "body": "hello"}
			if tt.to != nil {
				args["to"] = tt.to
			}
			result, err := tool.Execute(sessionCtx(), args)
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if tt.wantErr != "" {
				if result.Success || !strings.Contains(result.Error, tt.wantErr) {
					t.Fatalf("want failure containing %q, got success=%v error=%q", tt.wantErr, result.Success, result.Error)
				}
				if sender.SendEmailCallCount() != 0 {
					t.Fatal("sender must not be called for a rejected recipient")
				}
				return
			}
			if !result.Success {
				t.Fatalf("unexpected failure: %s", result.Error)
			}
			_, sent := sender.SendEmailArgsForCall(0)
			if sent.To != tt.wantTo {
				t.Fatalf("sent to %q, want %q", sent.To, tt.wantTo)
			}
		})
	}
}

func TestSendEmailTool_EmptyAllowListWithoutDefaultRejectsAll(t *testing.T) {
	cfg := newSendEmailCfg(t)
	cfg.Tools.SendEmail.DefaultRecipient = ""
	cfg.Tools.SendEmail.AllowedRecipients = nil
	tool := NewSendEmailTool(cfg, &agentdomainmocks.FakeEmailSender{})

	if err := tool.Validate(map[string]any{"subject": "s", "body": "b"}); err == nil {
		t.Fatal("expected error without to and default_recipient")
	}
	if err := tool.Validate(map[string]any{"to": "me@example.com", "subject": "s", "body": "b"}); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("expected allow-list rejection, got %v", err)
	}
}

func TestSendEmailTool_Attachments(t *testing.T) {
	cfg := newSendEmailCfg(t)
	inside := writeArtifact(t, cfg, "report.html", "<h1>report</h1>")
	outside := filepath.Join(cfg.ArtifactsDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(cfg.SessionArtifactsDir(testSessionID), "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name        string
		attachments any
		wantErr     string
	}{
		{name: "inside artifacts dir", attachments: []any{inside}},
		{name: "relative escape", attachments: []any{filepath.Join(cfg.SessionArtifactsDir(testSessionID), "..", "secret.txt")}, wantErr: "outside"},
		{name: "absolute path elsewhere", attachments: []any{outside}, wantErr: "outside"},
		{name: "symlink pointing out", attachments: []any{link}, wantErr: "outside"},
		{name: "not an array", attachments: inside, wantErr: "array"},
		{name: "missing file", attachments: []any{filepath.Join(cfg.SessionArtifactsDir(testSessionID), "missing.txt")}, wantErr: "missing.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sender := &agentdomainmocks.FakeEmailSender{}
			tool := NewSendEmailTool(cfg, sender)
			result, err := tool.Execute(sessionCtx(), map[string]any{"subject": "Report", "body": "<p>hi</p>", "html": true, "attachments": tt.attachments})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if tt.wantErr != "" {
				if result.Success || !strings.Contains(result.Error, tt.wantErr) {
					t.Fatalf("want failure containing %q, got success=%v error=%q", tt.wantErr, result.Success, result.Error)
				}
				return
			}
			if !result.Success {
				t.Fatalf("unexpected failure: %s", result.Error)
			}
			_, sent := sender.SendEmailArgsForCall(0)
			if !sent.HTML || len(sent.Attachments) != 1 {
				t.Fatalf("sent = %+v, want html with one attachment", sent)
			}
			a := sent.Attachments[0]
			if a.Filename != "report.html" || a.ContentType != "text/html; charset=utf-8" || string(a.Content) != "<h1>report</h1>" {
				t.Fatalf("attachment = %+v", a)
			}
			data := result.Data.(*SendEmailToolResult)
			if data.Attachments != 1 || data.To != "me@example.com" {
				t.Fatalf("result data = %+v", data)
			}
		})
	}
}

func TestSendEmailTool_SenderErrorAndRedaction(t *testing.T) {
	cfg := newSendEmailCfg(t)
	sender := &agentdomainmocks.FakeEmailSender{}
	sender.SendEmailReturns(errors.New("smtp auth: 535 bad credentials"))
	tool := NewSendEmailTool(cfg, sender)

	result, err := tool.Execute(sessionCtx(), map[string]any{"subject": "Report", "body": "hello"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Success || !strings.Contains(result.Error, "535") {
		t.Fatalf("want sender failure, got success=%v error=%q", result.Success, result.Error)
	}
	for _, out := range []string{result.Error, tool.FormatForLLM(result), tool.FormatForUI(result), tool.FormatPreview(result)} {
		if strings.Contains(out, testSMTPPassword) {
			t.Fatalf("output leaks the password: %q", out)
		}
	}
}

func TestSendEmailTool_NilSender(t *testing.T) {
	tool := NewSendEmailTool(newSendEmailCfg(t), nil)
	result, err := tool.Execute(sessionCtx(), map[string]any{"subject": "s", "body": "b"})
	if err != nil || result.Success || !strings.Contains(result.Error, "not configured") {
		t.Fatalf("got result=%+v err=%v", result, err)
	}
}
