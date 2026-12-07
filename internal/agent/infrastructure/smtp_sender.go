package infrastructure

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"mime"
	"mime/multipart"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"time"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
)

const (
	smtpTimeout       = 30 * time.Second
	base64LineLength  = 76
	contentTypeText   = "text/plain; charset=utf-8"
	contentTypeHTML   = "text/html; charset=utf-8"
	transferEncoding8 = "8bit"
)

// SMTPSender submits mail to one relay over net/smtp with the configured TLS
// mode and optional PLAIN auth.
type SMTPSender struct {
	from string
	cfg  config.SMTPEmailConfig
}

// NewSMTPSender creates a sender for the configured relay.
func NewSMTPSender(from string, cfg config.SMTPEmailConfig) *SMTPSender {
	return &SMTPSender{from: from, cfg: cfg}
}

// SendEmail opens a connection per message, which is what a tool call needs.
func (s *SMTPSender) SendEmail(ctx context.Context, email agentdomain.Email) error {
	if s.cfg.Host == "" {
		return fmt.Errorf("tools.send_email.smtp.host is not configured")
	}
	if s.from == "" {
		return fmt.Errorf("tools.send_email.from is not configured")
	}
	client, err := s.connect(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()

	if s.cfg.Username != "" {
		auth := smtp.PlainAuth("", s.cfg.Username, s.cfg.Password, s.cfg.Host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(s.from); err != nil {
		return fmt.Errorf("smtp MAIL FROM: %w", err)
	}
	if err := client.Rcpt(email.To); err != nil {
		return fmt.Errorf("smtp RCPT TO: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA: %w", err)
	}
	if _, err := w.Write(buildMessage(s.from, email)); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp deliver: %w", err)
	}
	return client.Quit()
}

func (s *SMTPSender) connect(ctx context.Context) (*smtp.Client, error) {
	switch s.cfg.TLS {
	case config.SMTPTLSImplicit, config.SMTPTLSStartTLS, config.SMTPTLSNone:
	default:
		return nil, fmt.Errorf("tools.send_email.smtp.tls %q is not one of %s, %s, %s",
			s.cfg.TLS, config.SMTPTLSStartTLS, config.SMTPTLSImplicit, config.SMTPTLSNone)
	}
	addr := net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))
	dialCtx, cancel := context.WithTimeout(ctx, smtpTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dialCtx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("smtp dial %s: %w", addr, err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(smtpTimeout))
	}
	tlsConfig := &tls.Config{ServerName: s.cfg.Host, MinVersion: tls.VersionTLS12}
	if s.cfg.TLS == config.SMTPTLSImplicit {
		conn = tls.Client(conn, tlsConfig)
	}

	client, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("smtp handshake: %w", err)
	}
	if s.cfg.TLS == config.SMTPTLSStartTLS {
		if err := client.StartTLS(tlsConfig); err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("smtp starttls: %w", err)
		}
	}
	return client, nil
}

// buildMessage renders the RFC 5322 message: a single text part when there
// are no attachments, otherwise multipart/mixed with base64 attachment parts.
func buildMessage(from string, email agentdomain.Email) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "From: %s\r\n", from)
	fmt.Fprintf(&buf, "To: %s\r\n", email.To)
	fmt.Fprintf(&buf, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", email.Subject))
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().UTC().Format(time.RFC1123Z))
	buf.WriteString("MIME-Version: 1.0\r\n")

	bodyType := contentTypeText
	if email.HTML {
		bodyType = contentTypeHTML
	}
	if len(email.Attachments) == 0 {
		fmt.Fprintf(&buf, "Content-Type: %s\r\nContent-Transfer-Encoding: %s\r\n\r\n", bodyType, transferEncoding8)
		buf.WriteString(email.Body)
		return buf.Bytes()
	}

	mw := multipart.NewWriter(&buf)
	fmt.Fprintf(&buf, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", mw.Boundary())
	bodyHeader := textproto.MIMEHeader{}
	bodyHeader.Set("Content-Type", bodyType)
	bodyHeader.Set("Content-Transfer-Encoding", transferEncoding8)
	part, _ := mw.CreatePart(bodyHeader)
	_, _ = part.Write([]byte(email.Body))

	for _, a := range email.Attachments {
		header := textproto.MIMEHeader{}
		header.Set("Content-Type", a.ContentType)
		header.Set("Content-Transfer-Encoding", "base64")
		header.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Filename}))
		part, _ := mw.CreatePart(header)
		writeBase64Lines(part, a.Content)
	}
	_ = mw.Close()
	return buf.Bytes()
}

func writeBase64Lines(w interface{ Write([]byte) (int, error) }, content []byte) {
	encoded := base64.StdEncoding.EncodeToString(content)
	for len(encoded) > base64LineLength {
		_, _ = fmt.Fprintf(w, "%s\r\n", encoded[:base64LineLength])
		encoded = encoded[base64LineLength:]
	}
	_, _ = fmt.Fprintf(w, "%s\r\n", encoded)
}
