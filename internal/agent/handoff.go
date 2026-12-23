package agent

import (
	"context"
	"errors"
	"strings"

	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
	"marshal/internal/rollover"
)

var errEmptyHandoffSummary = errors.New("agent: handoff summarization returned empty text")

// summarizeAndContinue is the crush-style alternative to destructive
// compaction: request a handoff summary of the oversized transcript, then
// rebuild the working message list from scratch around it so the loop can
// keep working with full instructions intact.
func (r *Runner) summarizeAndContinue(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, goal string, responseFormat *schema.ResponseFormat) ([]schema.ChatMessage, error) {
	req := append(append([]schema.ChatMessage{}, messages...),
		schema.ChatMessage{Role: schema.RoleSystem, Content: rollover.SummaryDirective})
	res, err := r.chatWithRetryNoNativeTools(ctx, p, model, req, responseFormat)
	if err != nil {
		return nil, err
	}
	summary := strings.TrimSpace(res.Text)
	if summary == "" {
		return nil, errEmptyHandoffSummary
	}

	r.resetContextPackWire()
	r.emittedSkills = nil
	r.State.ResetAllSkillBodyAges()
	r.pinPromptAccess()
	fresh := []schema.ChatMessage{r.systemPromptMessage()}
	fresh = r.setContextPackMessage(fresh, r.State.ContextPack())
	// The rebuilt window replaces the prefix the provider had cached, so it is
	// frozen — including its absence of a pack message — from this point on.
	r.freezeContextPackMessage()
	fresh = r.appendSkillBodies(fresh)
	markCacheAnchor(fresh)
	fresh = append(fresh,
		schema.ChatMessage{Role: schema.RoleUser, Content: goal, CompactionScaffold: true},
		schema.ChatMessage{Role: schema.RoleAssistant, Content: "Progress summary (earlier transcript was compacted to fit the context budget):\n\n" + summary, CompactionScaffold: true},
		schema.ChatMessage{Role: schema.RoleUser, Content: continueInstruction(r.hasTool("transcript_read")), CompactionScaffold: true},
	)
	// The rebuilt slice REPLACES the wire the archival cursor indexes into, so
	// a cursor left over from the discarded window sits past the end of the new
	// one and the rest of the turn goes unarchived. Restart at the beginning of
	// the window that is now live.
	if r.Rollover != nil {
		r.Rollover.Cursor = 0
	}

	r.State.AddMessage(session.RoleSystem, "Context compacted mid-turn; continuing from a progress summary.", session.ContentTypePlain)
	return fresh, nil
}
