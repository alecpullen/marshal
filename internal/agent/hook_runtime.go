package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"marshal/internal/hooks"
)

// HookEngine builds a fresh authority-bound engine for one evaluation. It
// never falls back to a legacy runner after a failure.
type HookEngine func(context.Context) (*hooks.Engine, error)

// builtinHookMetadata returns the metadata for the two compiled native
// reliability checks. The handlers read only the event's recorded facts.
func builtinHookMetadata() []hooks.Metadata {
	return []hooks.Metadata{
		{
			ID:                "verification-reminder",
			Name:              "Verification reminder",
			Description:       "Ask for a relevant check or an explanation when known changes have no later completed check.",
			Category:          "verification",
			Event:             hooks.EventTurnEnd,
			Behaviour:         "corrective",
			OnError:           "warn",
			Activation:        "known changes without a subsequent completed check",
			Silence:           "no known changes, or a completed check after the last change",
			Default:           true,
			Commands:          false,
			Writes:            false,
			Settings:          []string{"enabled"},
			InterventionLimit: 1,
		},
		{
			ID:                "unresolved-verification-failures",
			Name:              "Unresolved verification failures",
			Description:       "Identify outstanding failed checks and ask the agent to address or report them.",
			Category:          "verification",
			Event:             hooks.EventTurnEnd,
			Behaviour:         "corrective",
			OnError:           "warn",
			Activation:        "at least one outstanding failed check",
			Silence:           "no outstanding failed check",
			Default:           true,
			Commands:          false,
			Writes:            false,
			Settings:          []string{"enabled"},
			InterventionLimit: 1,
		},
	}
}

// BuiltinHooks returns fresh descriptors and deterministic handlers with no
// side effects.
func BuiltinHooks() []hooks.Native {
	meta := builtinHookMetadata()
	return []hooks.Native{
		{
			Metadata: meta[0],
			Handle:   builtinVerificationReminder,
		},
		{
			Metadata: meta[1],
			Handle:   builtinUnresolvedFailures,
		},
	}
}

// builtinVerificationReminder fires when the turn recorded a known change and
// no completed check followed the latest change. It reads only the event's
// change and verification facts.
func builtinVerificationReminder(ctx context.Context, in hooks.Input) (hooks.Output, error) {
	if err := ctx.Err(); err != nil {
		return hooks.Output{}, err
	}
	if in.Changes == nil {
		return hooks.Output{}, nil
	}
	hasChange := len(in.Changes.ModifiedFiles) > 0 || in.Changes.LastStep != nil
	if !hasChange {
		return hooks.Output{}, nil
	}
	lastChangeStep := -1
	if in.Changes.LastStep != nil {
		lastChangeStep = *in.Changes.LastStep
	}
	fresh := false
	if in.Verification != nil {
		if in.Verification.AfterLastEdit != nil && *in.Verification.AfterLastEdit {
			fresh = true
		}
		for _, c := range in.Verification.Checks {
			if c.Superseded {
				continue
			}
			if c.Outcome != outcomePassed && c.Outcome != outcomeFailed {
				continue
			}
			if lastChangeStep >= 0 && c.Step > lastChangeStep {
				fresh = true
			}
		}
	}
	if fresh {
		return hooks.Output{}, nil
	}
	what := "the changed files"
	if len(in.Changes.ModifiedFiles) > 0 {
		what = strings.Join(in.Changes.ModifiedFiles, ", ")
	}
	msg := fmt.Sprintf("You changed %s this turn but have not completed a relevant check after the last change. Run a relevant check (for example test.run or a test/build command) or explain in your final answer why it cannot run.", what)
	return hooks.Output{Continue: true, Message: msg}, nil
}

// builtinUnresolvedFailures fires while any check row is outstanding. It names
// the failing checks without asserting what caused them.
func builtinUnresolvedFailures(ctx context.Context, in hooks.Input) (hooks.Output, error) {
	if err := ctx.Err(); err != nil {
		return hooks.Output{}, err
	}
	if in.Verification == nil {
		return hooks.Output{}, nil
	}
	var names []string
	for _, c := range in.Verification.Checks {
		if !c.Outstanding || c.Superseded {
			continue
		}
		name := strings.TrimSpace(c.Command)
		if name == "" {
			name = strings.TrimSpace(c.Tool)
		}
		if name == "" {
			name = "check"
		}
		if c.ExitCode != nil {
			name = fmt.Sprintf("%s (exit %d)", name, *c.ExitCode)
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return hooks.Output{}, nil
	}
	msg := fmt.Sprintf("These checks are recorded as failing and have not been resolved: %s. Address the failures or report them in your final answer.", strings.Join(names, "; "))
	return hooks.Output{Continue: true, Message: msg}, nil
}

// trackedExecutor wraps only real command invocations so partial writes are
// observed even when the command fails. It never dispatches hooks recursively.
type trackedExecutor struct {
	runner *Runner
	next   hooks.Executor
}

func (x trackedExecutor) Run(ctx context.Context, e hooks.Entry, input []byte) (hooks.Execution, error) {
	if x.next == nil {
		return hooks.Execution{}, errors.New("hook executor unavailable")
	}
	return x.next.Run(ctx, e, input)
}

// resetHookTurn clears the per-turn hook continuation state and activity. It
// runs once at the start of each user turn; compaction and retries never reset
// it.
func (r *Runner) resetHookTurn() {
	r.hookMu.Lock()
	r.hookState = hooks.State{}
	r.hookActivity = nil
	r.hookLimit = 1
	r.hookMu.Unlock()
}

// hookInput converts the turn's ledger into an immutable v1 input. Draft prose
// is never read.
func (r *Runner) hookInput(event string) hooks.Input {
	in := hooks.Input{Version: 1, Event: event}
	if r.State != nil {
		in.SessionID = r.State.SessionID()
		turnIndex := r.State.TurnIndex()
		in.TurnIndex = &turnIndex
		in.WorkDir = r.State.WorkingDir
	}
	if event != hooks.EventTurnEnd {
		return in
	}
	ev := r.evidenceSnapshot()
	changes := hooks.Changes{ModifiedFiles: []string{}}
	seen := map[string]bool{}
	var lastStep *int
	for _, c := range ev.Changes {
		for _, p := range c.Paths {
			if !seen[p] {
				seen[p] = true
				changes.ModifiedFiles = append(changes.ModifiedFiles, p)
			}
		}
		step := c.Step
		if lastStep == nil || step > *lastStep {
			lastStep = &step
		}
	}
	if len(ev.Changes) > 0 && lastStep != nil {
		changes.LastStep = lastStep
	}
	verification := hooks.Verification{Status: ev.Status}
	if ev.AfterLastEdit != nil {
		v := *ev.AfterLastEdit
		verification.AfterLastEdit = &v
	}
	for _, c := range ev.Checks {
		verification.Checks = append(verification.Checks, hooks.Check{
			Tool:        c.Tool,
			Command:     c.Command,
			Directory:   c.Dir,
			Outcome:     c.Outcome,
			Step:        c.Step,
			DurationMS:  durationMillis(c.Duration),
			ExitCode:    copyInt(c.Exit),
			Outstanding: c.Outstanding,
			Superseded:  c.Superseded,
		})
	}
	r.hookMu.Lock()
	used := r.hookState.Used
	limit := r.hookLimit
	r.hookMu.Unlock()
	if limit <= 0 {
		limit = 1
	}
	in.Changes = &changes
	in.Verification = &verification
	in.Continuation = &hooks.Continuation{Used: used, Limit: limit}
	return in
}

func durationMillis(d *time.Duration) *int64 {
	if d == nil {
		return nil
	}
	v := d.Milliseconds()
	return &v
}

// evaluateHooks builds a fresh engine and returns one decision. A setup or
// cancellation error is returned before any dispatch applies it.
func (r *Runner) evaluateHooks(ctx context.Context, in hooks.Input) (hooks.Report, error) {
	if r.HookEngine == nil {
		return hooks.Report{}, nil
	}
	if err := ctx.Err(); err != nil {
		return hooks.Report{}, err
	}
	engine, err := r.HookEngine(ctx)
	if err != nil {
		return hooks.Report{}, err
	}
	if engine == nil {
		return hooks.Report{}, errors.New("hook engine unavailable")
	}
	limit := engine.Catalog.Limit
	if limit <= 0 {
		limit = 1
	}
	r.hookMu.Lock()
	used := r.hookState.Used
	r.hookLimit = limit
	r.hookMu.Unlock()
	in.Version = 1
	if in.Continuation == nil {
		in.Continuation = &hooks.Continuation{Used: used, Limit: limit}
	} else {
		in.Continuation.Used = used
		in.Continuation.Limit = limit
	}
	report := engine.Evaluate(ctx, in, r.hookState)
	r.hookMu.Lock()
	r.hookActivity = append(r.hookActivity, report.Activity...)
	r.hookMu.Unlock()
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if report.Cancelled {
		return report, context.Canceled
	}
	return report, nil
}

// hookActivitySnapshot returns a copy of the turn's recorded hook activity.
func (r *Runner) hookActivitySnapshot() []hooks.Activity {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	return append([]hooks.Activity(nil), r.hookActivity...)
}
