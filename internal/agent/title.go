package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
	"marshal/internal/strutil"
)

const (
	titleMaxChars = 50
	// titleCallTimeout is the default join grace the turn gives a title call
	// after its answer completes. It is not a call deadline: the title runs
	// off the main path and may queue behind a single-backend main request, so
	// the turn enforces this bound at the join rather than on the call.
	titleCallTimeout   = 5 * time.Second
	titleDirectiveText = `Generate a concise title for this conversation, at most 50 characters. No quotes, no markdown, no trailing punctuation. Respond with the title text only.`
)

// titleGenerator is the default implementation. request() is the shared core;
// generate() guards it for the initial title. The call carries no deadline of
// its own: the turn bounds it at the join (offPathGroup.closeAndWait), because
// a call-time deadline would expire while the request is queued behind a
// single-backend main request.
type titleGenerator struct {
	provider provider.Provider
	model    string
	state    *session.State
}

// generate stores the initial title for a still-untitled session, derived
// from the first user message. Manual titles and existing titles are left
// untouched.
func (t *titleGenerator) generate(ctx context.Context, firstUserMessage string) TitleOutcome {
	if t.state.TitleManuallySet() || t.state.Title() != "" {
		return TitleKept
	}
	title, outcome := t.request(ctx, firstUserMessage)
	if outcome != TitleApplied {
		return outcome
	}
	// SetTitleIfNotManual atomically checks the manual-title guard and
	// persists the title under one lock, closing the TOCTOU window where
	// a /rename between the check and the set could be overwritten.
	if !t.state.SetTitleIfNotManual(title) {
		return TitleKept
	}
	if db := t.state.DB(); db != nil {
		_ = db.UpdateSessionTitle(t.state.SessionID(), title, false)
	}
	return TitleApplied
}

// request asks the title model for a title for the given message and
// returns it cleaned (whitespace collapse, quote/punctuation trim, 50-char
// cap). The outcome distinguishes a reply that was applied from a provider
// failure, an expired deadline and a cancelled turn. The caller's context
// carries whatever bound applies; there is no deadline here.
func (t *titleGenerator) request(ctx context.Context, message string) (title string, outcome TitleOutcome) {
	req := []schema.ChatMessage{
		{Role: schema.RoleSystem, Content: titleDirectiveText},
		{Role: schema.RoleUser, Content: message},
	}
	res, err := provider.ChatText(ctx, t.provider, schema.ChatRequest{Model: t.model, Messages: req})
	if err != nil {
		// A cancelled or expired turn is not a provider failure: the vocabulary
		// keeps them apart so an interrupted turn is not read as a broken one.
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return "", TitleTimeout
		case errors.Is(err, context.Canceled):
			return "", TitleCancelled
		default:
			return "", TitleError
		}
	}
	if strings.TrimSpace(res) == "" {
		return "", TitleError
	}
	title = strings.TrimSpace(res)
	title = strings.Join(strings.Fields(title), " ")
	title = strings.Trim(title, "\"'`.,;:!?")
	title = strutil.Truncate(title, titleMaxChars, false)
	// A reply that sanitises to nothing is a failed parse, not a title.
	if title == "" {
		return "", TitleError
	}
	return title, TitleApplied
}
