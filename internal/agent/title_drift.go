package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
)

// newTaskPrefix is the deterministic re-titling trigger: a user message that
// begins with it (case-insensitive, followed by whitespace, ":", or "-")
// asks for a fresh session title.
const newTaskPrefix = "new task"

// TitleOutcome is what one titling attempt did. It never changes the turn's
// result; it exists so the off-path sample can tell a title that was applied
// from one that was kept, cancelled, or never answered.
type TitleOutcome string

const (
	TitleApplied   TitleOutcome = "applied"
	TitleKept      TitleOutcome = "kept"
	TitleTimeout   TitleOutcome = "timeout"
	TitleError     TitleOutcome = "error"
	TitleCancelled TitleOutcome = "cancelled"
)

// TitleManager runs at most one small LLM call per user turn: turn 1 generates
// the initial title; later turns re-title only when the user explicitly starts
// a new task (see newTaskPrefix). Ordinary turns make no call at all, so
// titling never adds turn-start latency.
//
// The call is armed at turn start, issued once the turn's main request is
// provably in flight, and bounded by the turn at the join — not by a deadline
// of its own, which would expire while the request queued behind a
// single-backend main request. It never fails the turn: errors and timeouts
// keep the current title.
type TitleManager interface {
	// OnUserTurn runs one turn's titling. The caller bounds it: an off-path
	// title carries no deadline of its own, because a single-backend provider
	// queues it behind the running main request.
	OnUserTurn(ctx context.Context, goal string) TitleOutcome
	// TitleTimeout is the time the turn gives this call after its answer
	// completes, before cancelling it.
	TitleTimeout() time.Duration
}

type titleManager struct {
	state   *session.State
	gen     *titleGenerator
	timeout time.Duration
}

// TitleTimeout reports the join grace the turn gives the title call.
func (m *titleManager) TitleTimeout() time.Duration { return m.timeout }

// NewTitleManager wires the turn-start titler. timeout caps the title call;
// values <= 0 fall back to the title-call default. The value is carried by the
// manager (TitleTimeout) because the turn enforces it at the join.
func NewTitleManager(p provider.Provider, model string, state *session.State, timeout time.Duration) TitleManager {
	if timeout <= 0 {
		timeout = titleCallTimeout
	}
	return &titleManager{
		state:   state,
		gen:     &titleGenerator{provider: p, model: model, state: state},
		timeout: timeout,
	}
}

// OnUserTurn runs the turn-start titling. Untitled sessions get the initial
// title (titleGenerator.generate already derives it from the user message
// alone); titled sessions keep their title unless the message explicitly
// starts a new task.
func (m *titleManager) OnUserTurn(ctx context.Context, goal string) TitleOutcome {
	if m.state.Title() == "" && !m.state.TitleManuallySet() {
		return m.gen.generate(ctx, goal)
	}
	if _, isNew := parseNewTaskMessage(goal); !isNew {
		return TitleKept
	}
	return m.regenerate(ctx, goal)
}

// parseNewTaskMessage reports whether the user message explicitly starts a
// new task and returns the candidate title text following the prefix. The
// prefix must start the message (case-insensitive) and be followed by
// whitespace, ":", or "-", so ordinary mentions of "a new task" and
// words like "new taskforce" never trigger.
func parseNewTaskMessage(goal string) (candidate string, isNew bool) {
	s := strings.ToLower(strings.TrimSpace(goal))
	rest, ok := strings.CutPrefix(s, newTaskPrefix)
	if !ok || rest == "" {
		return "", false
	}
	if c := rest[0]; c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != ':' && c != '-' {
		return "", false
	}
	rest = strings.TrimSpace(strings.TrimLeft(rest, " \t\n\r:-"))
	if rest == "" {
		return "", false
	}
	return rest, true
}

// regenerate asks the title model for a fresh title from the new-task
// message and applies it. Failures keep the current title silently.
func (m *titleManager) regenerate(ctx context.Context, goal string) TitleOutcome {
	title, outcome := m.gen.request(ctx, goal)
	if outcome != TitleApplied {
		return outcome
	}
	return m.applyDrift(title)
}

// applyDrift applies a new title: auto-named sessions update silently;
// manually named sessions get a proposal note instead of an overwrite.
//
// Since async-title item 1 this runs on the turn's off-path title goroutine
// rather than at turn start, so the proposal note is appended wherever the call
// lands — after the turn's reply, or between a tool call and its results on a
// single-backend model — instead of always before the reply. The content is
// unchanged and AddMessage is lock-guarded; only the note's position in the
// transcript moved.
func (m *titleManager) applyDrift(candidate string) TitleOutcome {
	if m.state.TitleManuallySet() {
		m.state.AddMessage(session.RoleSystem,
			fmt.Sprintf("Suggested title: %q — run /rename %q to apply, or /rename with no args to re-enable auto-titling.", candidate, candidate),
			session.ContentTypePlain)
		return TitleKept
	}
	// SetTitleIfNotManual atomically re-checks the manual guard under the
	// state lock, closing the TOCTOU window with a concurrent /rename.
	if !m.state.SetTitleIfNotManual(candidate) {
		return TitleKept
	}
	if db := m.state.DB(); db != nil {
		_ = db.UpdateSessionTitle(m.state.SessionID(), candidate, false)
	}
	return TitleApplied
}
