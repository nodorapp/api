// Package stripeclient is billing's adapter onto the Stripe API
// (ADR-0016): it implements billing.WebhookVerifier and
// billing.CheckoutSessionCreator using the official stripe-go SDK, and
// is the only place in this codebase that imports it — the service
// layer never sees a Stripe SDK type, only the plain ids/strings/bytes
// billing.Service's own ports describe.
package stripeclient

import (
	"context"
	"fmt"

	"github.com/stripe/stripe-go/v81"
	"github.com/stripe/stripe-go/v81/client"
	"github.com/stripe/stripe-go/v81/webhook"

	"github.com/nodorapp/api/internal/billing"
)

type Client struct {
	api           *client.API
	webhookSecret string
}

func New(secretKey, webhookSecret string) *Client {
	return &Client{api: client.New(secretKey, nil), webhookSecret: webhookSecret}
}

// VerifyAndParse implements billing.WebhookVerifier.
func (c *Client) VerifyAndParse(payload []byte, signatureHeader string) (eventID, eventType string, dataJSON []byte, err error) {
	event, err := webhook.ConstructEvent(payload, signatureHeader, c.webhookSecret)
	if err != nil {
		return "", "", nil, fmt.Errorf("verifying webhook signature: %w", err)
	}
	return event.ID, string(event.Type), event.Data.Raw, nil
}

// CreateCheckoutSession implements billing.CheckoutSessionCreator.
func (c *Client) CreateCheckoutSession(ctx context.Context, params billing.CheckoutSessionParams) (string, error) {
	session, err := c.api.CheckoutSessions.New(&stripe.CheckoutSessionParams{
		Params: stripe.Params{Context: ctx},
		Mode:   stripe.String(params.Mode),
		LineItems: []*stripe.CheckoutSessionLineItemParams{{
			Price:    stripe.String(params.StripePriceID),
			Quantity: stripe.Int64(params.Quantity),
		}},
		SuccessURL: stripe.String(params.SuccessURL),
		CancelURL:  stripe.String(params.CancelURL),
		Metadata:   params.Metadata,
	})
	if err != nil {
		return "", fmt.Errorf("creating Stripe checkout session: %w", err)
	}
	return session.URL, nil
}
