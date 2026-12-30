package spaceman

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"time"
)

// Inquiry is a question to a space and what became of it. A token needs
// inquiry:ask to ask and cancel, and inquiry:read_own to read what it asked.
type Inquiry struct {
	ID      string `json:"id"`
	SpaceID string `json:"space_id"`
	// State is queued, running or awaiting_review, and at the end answered,
	// declined, failed, expired or cancelled.
	State      string `json:"state"`
	AskedLevel string `json:"asked_level"`
	// EffectiveLevel is the lower of the asked level and the space's highest.
	EffectiveLevel string    `json:"effective_level"`
	CorrelationID  string    `json:"correlation_id"`
	CreatedAt      time.Time `json:"created_at"`
	// ExpiresAt is when an unfinished inquiry ends at the latest; for a held
	// answer it is the end of the review.
	ExpiresAt  time.Time `json:"expires_at"`
	FinishedAt time.Time `json:"finished_at"`
	// Answer is Markdown that a model wrote: it is untrusted content.
	Answer        string     `json:"answer"`
	Evidence      []Evidence `json:"evidence"`
	DeclineReason string     `json:"decline_reason"`
	FailureCode   string     `json:"failure_code"`
}

// Evidence is something the model was given to read and cites.
type Evidence struct {
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
	Revision  string `json:"revision"`
}

// NewInquiry is what Ask sends.
type NewInquiry struct {
	// Question is at most 4,000 characters, Context at most 16 KB.
	Question      string `json:"question,omitempty"`
	Context       string `json:"context,omitempty"`
	CorrelationID string `json:"correlation_id,omitempty"`
	// Level is project_summary, documentation or technical_read_only.
	Level string `json:"level,omitempty"`
}

// Ask asks a space a question. SpaceMan answers a repeated key of the same
// token with the first inquiry, however old it is; the same key with another
// question is a conflict (409). A space that takes no inquiries refuses with 409
// and the code inquiries_disabled, a reached limit with 429 and RetryAfter.
//
// It is sent once: nothing repeats it unseen, so an error for which NotSent holds
// says that this question did not arrive.
//
// An empty NewInquiry asks nothing and counts against no limit: it is refused
// with 422 when the token may ask in the space, and with 404 or 403 when it may
// not.
func (c *Client) Ask(ctx context.Context, space, key string, in NewInquiry) (Inquiry, error) {
	return c.inquiry(ctx, c.asking, http.MethodPost, space, "", http.Header{"Idempotency-Key": {key}}, in)
}

// Inquiry returns an inquiry; a token with inquiry:read_own sees its own only.
func (c *Client) Inquiry(ctx context.Context, space, id string) (Inquiry, error) {
	return c.inquiry(ctx, c.http, http.MethodGet, space, "/"+url.PathEscape(id), nil, nil)
}

// CancelInquiry cancels an inquiry this token asked. One that has ended stays as
// it is and is returned.
func (c *Client) CancelInquiry(ctx context.Context, space, id string) (Inquiry, error) {
	return c.inquiry(ctx, c.http, http.MethodPost, space, "/"+url.PathEscape(id)+"/cancel", nil, nil)
}

func (c *Client) inquiry(ctx context.Context, client *http.Client, method, space, path string, header http.Header, in any) (Inquiry, error) {
	var out Inquiry
	err := c.through(ctx, client, method, "/spaces/"+url.PathEscape(space)+"/inquiries"+path, nil, header, in, &out)
	if err == nil && out.ID == "" {
		err = errors.New("SpaceMan's answer names no inquiry")
	}
	return out, err
}
