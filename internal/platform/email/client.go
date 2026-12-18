// Package email is Nodora's adapter onto Resend (ADR-0012), the
// transactional email provider for welcome, invitation, and purchase
// receipt email. Every module that sends mail defines its own narrow
// EmailSender port (ADR-0016) with the exact same shape as Client's Send
// method, so this one concrete Client satisfies all of them directly —
// the same pattern rbac.Service already uses to satisfy several
// modules' PlatformAdminChecker ports without a wrapper adapter per
// module.
package email

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/resend/resend-go/v2"
)

// Client sends transactional email through Resend, or logs instead of
// sending when no API key is configured — the same "off until
// configured" shape internal/platform/config documents for Sentry, so
// local dev needs no real Resend account to run the API.
type Client struct {
	resend *resend.Client
	from   string
}

// New builds a Client. An empty apiKey yields one that only logs — see
// Client's own doc.
func New(apiKey, fromAddress string) *Client {
	if apiKey == "" {
		return &Client{from: fromAddress}
	}
	return &Client{resend: resend.NewClient(apiKey), from: fromAddress}
}

// Send delivers one email, or logs and no-ops if this Client has no
// Resend API key configured. textBody may be empty — Resend accepts an
// HTML-only send.
func (c *Client) Send(ctx context.Context, to, subject, htmlBody, textBody string) error {
	if c.resend == nil {
		slog.InfoContext(ctx, "email_skipped_no_provider", "to", to, "subject", subject)
		return nil
	}
	// A bare address as the From header is one of the things that makes
	// a legitimate transactional email read as spam/phishing at a
	// glance — a display name is the minimum signal that someone set
	// this up deliberately.
	_, err := c.resend.Emails.SendWithContext(ctx, &resend.SendEmailRequest{
		From:    "Nodora <" + c.from + ">",
		To:      []string{to},
		Subject: subject,
		Html:    htmlBody,
		Text:    textBody,
	})
	if err != nil {
		return fmt.Errorf("sending email via resend: %w", err)
	}
	return nil
}
