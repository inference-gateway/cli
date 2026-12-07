package domain

import "context"

// EmailAttachment is one file carried by an outgoing email.
type EmailAttachment struct {
	Filename    string
	ContentType string
	Content     []byte
}

// Email is an outgoing message. HTML marks Body as text/html instead of text/plain.
type Email struct {
	To          string
	Subject     string
	Body        string
	HTML        bool
	Attachments []EmailAttachment
}

// EmailSender delivers one email through a configured provider.
type EmailSender interface {
	SendEmail(ctx context.Context, email Email) error
}
