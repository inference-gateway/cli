package infrastructure

import (
	"context"
	"fmt"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

// NewEmailSender picks the SendEmail provider from config. An unknown provider
// yields a sender that reports the misconfiguration on every send, so wiring
// never panics and the agent sees the reason.
func NewEmailSender(cfg *config.Config) agentdomain.EmailSender {
	email := cfg.Tools.SendEmail
	switch email.Provider {
	case config.EmailProviderSMTP:
		return NewSMTPSender(email.From, email.SMTP)
	case config.EmailProviderHTTP:
		return NewHTTPEmailSender(email.From, email.HTTP)
	default:
		return misconfiguredEmailSender{err: fmt.Errorf("tools.send_email.provider %q is not one of %s, %s",
			email.Provider, config.EmailProviderSMTP, config.EmailProviderHTTP)}
	}
}

type misconfiguredEmailSender struct{ err error }

func (s misconfiguredEmailSender) SendEmail(context.Context, agentdomain.Email) error { return s.err }
