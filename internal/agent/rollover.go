package agent

import (
	"context"
	"fmt"

	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
	"marshal/internal/rollover"
)

// Rollover manages context-window archival and cross-turn generation rollover
// for the agent runner. A nil Rollover or nil Controller is a no-op for all
// methods, so existing runners without rollover support work unchanged.
type Rollover struct {
	Controller *rollover.Controller
	State      *session.State
	Cursor     int
}

// flushArchive writes only the new tail of wire (messages after Cursor) to
// the controller's archive store and advances the cursor. It is a no-op when
// Rollover or its Controller is nil, or when the cursor is already at the
// end of wire.
func (r *Rollover) flushArchive(ctx context.Context, wire []schema.ChatMessage) (int, error) {
	if r == nil {
		return 0, nil
	}
	if r.Controller == nil {
		return r.Cursor, nil
	}
	if r.Cursor >= len(wire) {
		return r.Cursor, nil
	}
	if err := r.Controller.Archive(ctx, wire[r.Cursor:]); err != nil {
		return r.Cursor, fmt.Errorf("flush archive: %w", err)
	}
	r.Cursor = len(wire)
	return r.Cursor, nil
}

// maybeRollover checks whether a generation rollover is due via
// Controller.Due. When due, it calls Controller.Rollover and updates
// session state with the new generation info. It is a no-op when Rollover
// or its Controller is nil, or when the rollover is not due.
func (r *Rollover) rollover(ctx context.Context, wire []schema.ChatMessage, reason string) (string, error) {
	if r == nil || r.Controller == nil {
		return "", nil
	}
	seedDigest, err := r.Controller.Rollover(ctx, rollover.GenerationHandle{
		SessionID: r.Controller.SessionID,
		Wire:      wire,
	})
	if err != nil {
		return "", fmt.Errorf("%s: %w", reason, err)
	}
	if r.State != nil {
		genID, genSeq, genSeed := r.Controller.Current()
		r.State.BeginGeneration(genID, genSeq, genSeed)
	}
	return seedDigest, nil
}

func (r *Rollover) maybeRollover(ctx context.Context, wire []schema.ChatMessage, contextWindow int) (string, error) {
	if r == nil || r.Controller == nil {
		return "", nil
	}
	if !r.Controller.Due(ctx, wire, contextWindow) {
		return "", nil
	}
	return r.rollover(ctx, wire, "maybe rollover")
}

// compactContext archives the current wire messages and performs a rollover.
// It is called from rolloverAndContinue after the runner has detected an
// overflow. Returns the seed digest if a rollover occurred, or "" when
// rollover is disabled (nil Controller).
//
// Compaction is entered only after the runner has detected that its live wire
// exceeds the per-turn budget. That condition must force a rollover: the
// controller's policy window may be larger than the budget used for this turn.
// The contextWindow parameter is retained for API compatibility.
func (r *Rollover) compactContext(ctx context.Context, wire []schema.ChatMessage, contextWindow int) (string, error) {
	if r == nil || r.Controller == nil {
		return "", nil
	}
	if _, err := r.flushArchive(ctx, wire); err != nil {
		return "", fmt.Errorf("compact context: %w", err)
	}
	return r.rollover(ctx, wire, "compact context")
}

// continueInstruction is the message appended after a compaction digest.
// It is shared by the rollover and summarizeAndContinue paths so the two
// compaction routes cannot drift.
//
// When transcript_read is registered the instruction names it: the digest
// is deliberately lossy, and at the moment detail has just been
// compressed away the model is at its least likely to remember that a
// retrieval tool exists. Naming it here is the difference between the
// model re-deriving lost work and looking it up.
func continueInstruction(recallAvailable bool) string {
	base := "Continue the task from that summary. Do not repeat work the summary marks as completed."
	if !recallAvailable {
		return base
	}
	return base + " The summary is lossy: if you need a specific detail from earlier — an exact command, an error message, a file path, a decision and its reasoning — call transcript_read with a \"query\" to search the archived transcript rather than guessing or redoing the work."
}

// hasTool reports whether a tool is registered for this turn.
func (r *Runner) hasTool(name string) bool {
	if r == nil || r.Registry == nil {
		return false
	}
	_, ok := r.Registry.Lookup(name)
	return ok
}

// rolloverAndContinue is the unified intra-turn compaction entry point. When
// rollover is enabled it archives, optionally rolls over, and returns a short
// fresh window matching summarizeAndContinue's shape: [systemPrompt,
// contextPack, goal, digest-as-assistant, continue-instruction]. When rollover
// is disabled it falls back to summarizeAndContinue. When rollover is enabled
// but not due (seedDigest is empty), it also falls back to
// summarizeAndContinue so the prior wire is not silently discarded.
//
// p, model and rf are THIS TURN's provider, model and response format, passed
// in by the caller rather than read off the runner: the runner's fields are the
// reloadable defaults, and a config reload that lands mid-turn would summarize
// through a provider this turn was never routed to. The fallback path must use
// exactly the model the turn was talking to.
//
// turnThreshold is the per-turn-derived compaction threshold (see
// Runner.effectiveTurnThreshold). It is passed in rather than read from the
// runner so the same threshold that triggered compaction bounds the
// archival decision — otherwise a small-window turn can roll over too
// aggressively and a big-window turn can hold past its real ceiling.
func rolloverAndContinue(ctx context.Context, r *Runner, p provider.Provider, model string, wire []schema.ChatMessage, goal string, turnThreshold int, rf *schema.ResponseFormat) ([]schema.ChatMessage, error) {
	if r == nil || r.Rollover == nil || r.Rollover.Controller == nil {
		return r.summarizeAndContinue(ctx, p, model, wire, goal, rf)
	}
	seedDigest, err := r.Rollover.compactContext(ctx, wire, turnThreshold)
	if err != nil {
		return nil, fmt.Errorf("rollover and continue: %w", err)
	}
	if seedDigest == "" {
		// Rollover is enabled but not due — fall back to summarizeAndContinue
		// so the prior wire is not silently discarded.
		return r.summarizeAndContinue(ctx, p, model, wire, goal, rf)
	}
	// Rebuild the full window matching summarizeAndContinue's shape.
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
		schema.ChatMessage{Role: schema.RoleAssistant, Content: "Progress summary (earlier transcript was compacted to fit the context budget):\n\n" + seedDigest, CompactionScaffold: true},
		schema.ChatMessage{Role: schema.RoleUser, Content: continueInstruction(r.hasTool("transcript_read")), CompactionScaffold: true},
	)
	// The slice above REPLACES the wire the cursor indexes into, so a cursor
	// carried over from the discarded window would be past the end of the new
	// one and every message this rebuilt generation produces would go
	// unarchived. Restart at the beginning: the rebuild is followed by a real
	// rollover here, so the new generation's archive legitimately begins with
	// this window.
	if r.Rollover != nil {
		r.Rollover.Cursor = 0
	}
	return fresh, nil
}

// Close ends the live generation on the controller. It is a no-op when
// Rollover or its Controller is nil.
func (r *Rollover) Close(ctx context.Context) error {
	if r == nil || r.Controller == nil {
		return nil
	}
	return r.Controller.Close(ctx)
}
