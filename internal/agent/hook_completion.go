package agent

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"marshal/internal/app/session"
	"marshal/internal/hooks"
	"marshal/internal/llm/schema"
	"marshal/internal/redact"
)

// proposal is the private candidate completion. It is never published as an
// accepted answer until the decision branch accepts it.
type proposal struct {
	Answer  string
	Report  hooks.Report
	State   hooks.State
	Input   hooks.Input
	charged *bool
}

// ErrCompletionBlocked distinguishes a required execution failure from an
// accepted answer.
var ErrCompletionBlocked = errors.New("completion blocked")

// ErrCompletionNotRecorded marks a blocked completion whose state could not
// be checkpointed. Callers that suppress the failed-turn note use it to keep
// a record of the turn when no blocked projection was stored.
var ErrCompletionNotRecorded = errors.New("blocked completion state not recorded")

// hookStateSnapshot returns a deep copy of the turn's continuation state.
func (r *Runner) hookStateSnapshot() hooks.State {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	out := hooks.State{Used: r.hookState.Used}
	if len(r.hookState.Spent) > 0 {
		out.Spent = make(map[string]bool, len(r.hookState.Spent))
		for k, v := range r.hookState.Spent {
			out.Spent[k] = v
		}
	}
	return out
}

// assessCompletion evaluates the turn_end event for a proposed answer. It
// never spends budget or publishes the draft.
func (r *Runner) assessCompletion(ctx context.Context, answer string) (proposal, error) {
	p := proposal{
		Answer: answer,
		State:  r.hookStateSnapshot(),
	}
	if r.HooksDisabled {
		return p, nil
	}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	in := r.hookInput(hooks.EventTurnEnd)
	in.ProposedResponse = answer
	report, err := r.evaluateHooks(ctx, in)
	if err != nil {
		return p, err
	}
	p.Report = report
	p.Input = in
	charged := false
	p.charged = &charged
	return p, nil
}

// chargeContinuation marks participating native IDs once, immediately before
// a continuation is dispatched. It spends one shared unit per dispatch.
func (r *Runner) chargeContinuation(p proposal) {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	if !p.Report.Continue {
		return
	}
	if p.charged != nil {
		if *p.charged {
			return
		}
		*p.charged = true
	}
	r.hookState.Used++
	if r.hookState.Spent == nil {
		r.hookState.Spent = map[string]bool{}
	}
	for _, id := range p.Report.Participants {
		r.hookState.Spent[id] = true
	}
}

type completionOutcome int

const (
	completionAccept completionOutcome = iota
	completionContinue
	completionBlocked
)

// harnessNotice labels model-facing harness feedback and keeps it at the
// volatile tail.
func harnessNotice(feedback string) string {
	return "harness hook feedback (not a user request):\n" + strings.TrimSpace(feedback)
}

// hookFeedbackLimit bounds combined model feedback per event, matching the
// engine's own 4 KiB cap. Notes appended after evaluation (workspace changes,
// diffs, comparison warnings) are capped here so an automation that rewrites a
// large file cannot inject unbounded text into the context window.
const hookFeedbackLimit = 4096

// capHookFeedback bounds s, marker included, to hookFeedbackLimit bytes on a
// rune boundary and discloses the truncation.
func capHookFeedback(s string) string {
	const marker = "\n… (truncated)"
	if len(s) <= hookFeedbackLimit {
		return s
	}
	cut := hookFeedbackLimit - len(marker)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + marker
}

// runCompletion applies one completion decision for either protocol path.
// Both the native and envelope answer sites call it before persisting a final
// answer.
func (r *Runner) runCompletion(ctx context.Context, messages []schema.ChatMessage, task *Task, answer, assistantText string, reasoning *schema.Reasoning) ([]schema.ChatMessage, completionOutcome, error) {
	// Parent cancellation always wins and never becomes a block or a reminder.
	if err := ctx.Err(); err != nil {
		// A cancelled turn is not retryable: record the terminal phase without
		// keeping a private recovery payload or capturing a fresh snapshot.
		_ = r.checkpoint(context.Background(), nil, "cancelled")
		return messages, completionAccept, err
	}
	beforeWrites := r.hookWriteCount()
	p, err := r.assessCompletion(ctx, answer)
	if err != nil {
		notes := r.drainHookNotes()
		if ctx.Err() != nil {
			return messages, completionAccept, err
		}
		// A setup failure under the default warn policy keeps its diagnostic
		// and lets the completion be accepted instead of failing the turn.
		warning := "warning: hook setup failed: " + redact.Secrets(err.Error())
		if len(notes) > 0 {
			warning = capHookFeedback(strings.Join(append([]string{warning}, notes...), "\n"))
		}
		task.Warnings = append(task.Warnings, warning)
		if r.State != nil {
			r.State.AddMessage(session.RoleSystem, "harness hook feedback (not a user request):\n"+warning, session.ContentTypePlain)
		}
		return messages, completionAccept, nil
	}
	// Notes queued while completion hooks ran (workspace changes, comparison
	// warnings, the diff) belong to this completion decision, not a later
	// tool event.
	if notes := r.drainHookNotes(); len(notes) > 0 {
		noteText := strings.Join(notes, "\n")
		if strings.TrimSpace(p.Report.Feedback) == "" {
			p.Report.Feedback = noteText
		} else {
			p.Report.Feedback += "\n" + noteText
		}
		p.Report.Feedback = capHookFeedback(p.Report.Feedback)
	}
	changedDuringAssessment := r.hookWriteCount() != beforeWrites
	if p.Report.Blocked {
		r.hookMu.Lock()
		r.pendingProposal = &p
		r.hookMu.Unlock()
		blockedErr := ErrCompletionBlocked
		if err := r.checkpoint(ctx, &p, "blocked"); err != nil {
			// Stay blocked and surface the storage failure instead of losing
			// the draft or pretending the turn settled.
			task.Warnings = append(task.Warnings, "warning: hook checkpoint could not be stored: "+redact.Secrets(err.Error()))
			blockedErr = errors.Join(ErrCompletionBlocked, ErrCompletionNotRecorded)
		}
		task.Status = TaskStatusBlocked
		task.Summary = ""
		return messages, completionBlocked, blockedErr
	}
	if changedDuringAssessment && !p.Report.Continue {
		// A completion automation changed the workspace while this proposal
		// was being assessed. The draft is now stale: require a fresh
		// proposal, or stop blocked when no continuation budget remains.
		fresh := "harness note: a completion hook changed the workspace while this answer was being checked; propose a fresh answer after reviewing the new changes."
		if strings.TrimSpace(p.Report.Feedback) == "" {
			p.Report.Feedback = fresh
		} else {
			p.Report.Feedback += "\n" + fresh
		}
		p.Report.Feedback = capHookFeedback(p.Report.Feedback)
		r.hookMu.Lock()
		limit := r.hookLimit
		r.hookMu.Unlock()
		if limit <= 0 {
			limit = 1
		}
		if r.hookStateSnapshot().Used >= limit {
			r.hookMu.Lock()
			r.pendingProposal = &p
			r.hookMu.Unlock()
			blockedErr := ErrCompletionBlocked
			if err := r.checkpoint(ctx, &p, "blocked"); err != nil {
				task.Warnings = append(task.Warnings, "warning: hook checkpoint could not be stored: "+redact.Secrets(err.Error()))
				blockedErr = errors.Join(ErrCompletionBlocked, ErrCompletionNotRecorded)
			}
			task.Status = TaskStatusBlocked
			task.Summary = ""
			return messages, completionBlocked, blockedErr
		}
		p.Report.Continue = true
	}
	if p.Report.Continue {
		if err := ctx.Err(); err != nil {
			return messages, completionAccept, err
		}
		r.chargeContinuation(p)
		// Snapshot the ledger and retained budget at continuation; the
		// checkpoint stays private while the turn is in flight.
		if err := r.checkpoint(ctx, &p, "continuing"); err != nil {
			task.Warnings = append(task.Warnings, "warning: hook checkpoint could not be stored: "+redact.Secrets(err.Error()))
		}
		// Native mode has not placed the assistant's own text on the wire yet;
		// the continuation must follow it, with its reasoning preserved.
		if strings.TrimSpace(assistantText) != "" {

			messages = append(messages, schema.ChatMessage{
				Role:      schema.RoleAssistant,
				Content:   finalizeAssistantContent(assistantText),
				Reasoning: reasoning,
			})
		}
		notice := harnessNotice(p.Report.Feedback)
		messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: notice, Volatile: true})
		if r.State != nil {
			r.State.AddMessage(session.RoleSystem, notice, session.ContentTypePlain)
		}
		task.Status = TaskStatusExecuting
		task.Summary = ""
		return messages, completionContinue, nil
	}
	// Accepted. Unmet requests and warnings stay visible without spending a
	// model call.
	r.hookMu.Lock()
	r.pendingProposal = nil
	r.hookMu.Unlock()
	if err := r.checkpoint(ctx, nil, "accepted"); err != nil {
		task.Warnings = append(task.Warnings, "warning: hook checkpoint could not be stored: "+redact.Secrets(err.Error()))
	}
	if feedback := strings.TrimSpace(p.Report.Feedback); feedback != "" {
		task.Warnings = append(task.Warnings, feedback)
		if r.State != nil {
			r.State.AddMessage(session.RoleSystem, "harness hook feedback (not a user request):\n"+feedback, session.ContentTypePlain)
		}
	}
	return messages, completionAccept, nil
}
