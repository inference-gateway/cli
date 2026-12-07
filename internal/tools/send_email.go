package tools

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	sdk "github.com/inference-gateway/sdk"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

const defaultAttachmentContentType = "application/octet-stream"

// SendEmailToolResult is what the LLM and the UI see after a send. It never
// carries provider credentials.
type SendEmailToolResult struct {
	To          string `json:"to"`
	Subject     string `json:"subject"`
	Attachments int    `json:"attachments"`
	Provider    string `json:"provider"`
}

// SendEmailTool mails a report to an allow-listed recipient through the
// configured provider. Attachments are confined to the session artifacts dir.
type SendEmailTool struct {
	config    *config.Config
	enabled   bool
	formatter BaseFormatter
	sender    agentdomain.EmailSender
}

// NewSendEmailTool creates the SendEmail tool. A nil sender makes Execute fail
// with a clear error instead of panicking.
func NewSendEmailTool(cfg *config.Config, sender agentdomain.EmailSender) *SendEmailTool {
	return &SendEmailTool{
		config:    cfg,
		enabled:   cfg.Tools.Enabled && cfg.Tools.SendEmail.Enabled,
		formatter: NewBaseFormatter(ToolSendEmail),
		sender:    sender,
	}
}

// Manifest returns the tool's manifest with its configured require_approval.
func (t *SendEmailTool) Manifest() agentdomain.ToolManifest {
	return toolManifests.MustGet(ToolSendEmail).WithRequireApproval(t.config.Tools.SendEmail.RequireApproval)
}

// Definition returns the tool definition for the LLM.
func (t *SendEmailTool) Definition() sdk.ChatCompletionTool {
	return t.Manifest().Definition()
}

// IsEnabled returns whether the tool is enabled.
func (t *SendEmailTool) IsEnabled() bool {
	return t.enabled
}

// Validate checks the argument shapes and the recipient allow-list before
// the approval prompt, so an unlisted address fails without asking.
func (t *SendEmailTool) Validate(args map[string]any) error {
	if !t.enabled {
		return fmt.Errorf("send email tool is not enabled")
	}
	if _, err := agentdomain.RequireStringArg(args, "subject"); err != nil {
		return err
	}
	if _, err := agentdomain.RequireStringArg(args, "body"); err != nil {
		return err
	}
	if _, err := t.recipient(args); err != nil {
		return err
	}
	if _, err := attachmentPaths(args); err != nil {
		return err
	}
	return nil
}

// Execute sends the email and reports the delivery without any credential.
func (t *SendEmailTool) Execute(ctx context.Context, args map[string]any) (*agentdomain.ToolExecutionResult, error) {
	start := time.Now()
	if !t.enabled {
		return nil, fmt.Errorf("send email tool is not enabled")
	}
	if t.sender == nil {
		return t.fail(args, start, errors.New("email provider is not configured"))
	}
	if err := t.Validate(args); err != nil {
		return t.fail(args, start, err)
	}

	to, _ := t.recipient(args)
	paths, _ := attachmentPaths(args)
	attachments, err := t.loadAttachments(ctx, paths)
	if err != nil {
		return t.fail(args, start, err)
	}

	subject, _ := args["subject"].(string)
	body, _ := args["body"].(string)
	html, _ := args["html"].(bool)
	email := agentdomain.Email{To: to, Subject: subject, Body: body, HTML: html, Attachments: attachments}
	if err := t.sender.SendEmail(ctx, email); err != nil {
		return t.fail(args, start, fmt.Errorf("sending email: %w", err))
	}

	return &agentdomain.ToolExecutionResult{
		ToolName:  ToolSendEmail,
		Arguments: args,
		Success:   true,
		Duration:  time.Since(start),
		Data: &SendEmailToolResult{
			To:          to,
			Subject:     subject,
			Attachments: len(attachments),
			Provider:    t.config.Tools.SendEmail.Provider,
		},
	}, nil
}

// recipient resolves the to argument, falling back to default_recipient, and
// enforces the allow-list. The default recipient is always allowed.
func (t *SendEmailTool) recipient(args map[string]any) (string, error) {
	cfg := t.config.Tools.SendEmail
	to, _ := args["to"].(string)
	to = strings.TrimSpace(to)
	if to == "" {
		to = strings.TrimSpace(cfg.DefaultRecipient)
	}
	if to == "" {
		return "", errors.New("to is required: no default_recipient is configured")
	}
	if !recipientAllowed(to, cfg.DefaultRecipient, cfg.AllowedRecipients) {
		return "", fmt.Errorf("recipient %q is not allowed (tools.send_email.allowed_recipients: %s)",
			to, strings.Join(cfg.AllowedRecipients, ", "))
	}
	return to, nil
}

// recipientAllowed matches an address against the default recipient and the
// allow-list, whose entries are full addresses or bare domains.
func recipientAllowed(to, defaultRecipient string, allowed []string) bool {
	addr := strings.ToLower(to)
	if addr == strings.ToLower(strings.TrimSpace(defaultRecipient)) {
		return true
	}
	at := strings.LastIndex(addr, "@")
	if at <= 0 || at == len(addr)-1 {
		return false
	}
	domain := addr[at+1:]
	for _, entry := range allowed {
		e := strings.ToLower(strings.TrimSpace(entry))
		if e == "" {
			continue
		}
		if e == addr || e == domain || strings.HasSuffix(domain, "."+e) {
			return true
		}
	}
	return false
}

func attachmentPaths(args map[string]any) ([]string, error) {
	raw, present := args["attachments"]
	if !present || raw == nil {
		return nil, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, errors.New("attachments must be an array of file paths")
	}
	paths := make([]string, 0, len(items))
	for _, item := range items {
		path, ok := item.(string)
		if !ok || strings.TrimSpace(path) == "" {
			return nil, errors.New("attachments must be an array of non-empty file paths")
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// loadAttachments reads each path after confirming it resolves, symlinks
// included, to a file inside the session artifacts directory.
func (t *SendEmailTool) loadAttachments(ctx context.Context, paths []string) ([]agentdomain.EmailAttachment, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	root, err := realPath(t.config.SessionArtifactsDir(agentdomain.GetSessionID(ctx)))
	if err != nil {
		return nil, fmt.Errorf("session artifacts directory: %w", err)
	}
	attachments := make([]agentdomain.EmailAttachment, 0, len(paths))
	for _, path := range paths {
		resolved, err := realPath(path)
		if err != nil {
			return nil, fmt.Errorf("attachment %s: %w", path, err)
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("attachment %s is outside the session artifacts directory %s", path, root)
		}
		content, err := os.ReadFile(resolved)
		if err != nil {
			return nil, fmt.Errorf("attachment %s: %w", path, err)
		}
		attachments = append(attachments, agentdomain.EmailAttachment{
			Filename:    filepath.Base(resolved),
			ContentType: contentTypeFor(resolved),
			Content:     content,
		})
	}
	return attachments, nil
}

func realPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func contentTypeFor(path string) string {
	if ct := mime.TypeByExtension(filepath.Ext(path)); ct != "" {
		return ct
	}
	return defaultAttachmentContentType
}

func (t *SendEmailTool) fail(args map[string]any, start time.Time, err error) (*agentdomain.ToolExecutionResult, error) {
	return &agentdomain.ToolExecutionResult{
		ToolName:  ToolSendEmail,
		Arguments: args,
		Success:   false,
		Duration:  time.Since(start),
		Error:     err.Error(),
	}, nil
}

// FormatResult formats tool execution results for different contexts.
func (t *SendEmailTool) FormatResult(result *agentdomain.ToolExecutionResult, formatType agentdomain.FormatterType) string {
	return formatResult(result, formatType, t.FormatForUI, t.FormatForLLM, t.FormatPreview)
}

// FormatPreview returns a compact one-line preview.
func (t *SendEmailTool) FormatPreview(result *agentdomain.ToolExecutionResult) string {
	if result == nil {
		return "Send email result unavailable"
	}
	data, ok := result.Data.(*SendEmailToolResult)
	if !ok {
		if result.Success {
			return "Email sent"
		}
		return "Email not sent"
	}
	return fmt.Sprintf("Sent %q to %s (%d attachments)", data.Subject, data.To, data.Attachments)
}

// FormatForUI formats the result for UI display.
func (t *SendEmailTool) FormatForUI(result *agentdomain.ToolExecutionResult) string {
	if result == nil {
		return "Send email result unavailable"
	}
	return t.formatter.FormatCollapsed(result, t.FormatPreview(result))
}

// FormatForLLM renders the delivery summary for the assistant.
func (t *SendEmailTool) FormatForLLM(result *agentdomain.ToolExecutionResult) string {
	if result == nil {
		return "Send email result unavailable"
	}
	var dataContent string
	if result.Data != nil {
		dataContent = t.formatter.FormatAsJSON(result.Data)
	}
	return t.formatter.FormatExpanded(result, dataContent)
}
