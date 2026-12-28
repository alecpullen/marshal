package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"marshal/internal/redact"
)

// Finding is one ordered, source-attributed hook result.
type Finding struct {
	Key
	Output   Output
	Failure  string
	Required bool
}

// Activity is one local per-turn hook execution record. It never carries raw
// hook streams, arguments or drafts.
type Activity struct {
	Key
	Event        string
	Category     string
	Reason       string
	Step         int
	Used         int
	Limit        int
	Time         time.Time
	Duration     time.Duration
	ExitCode     *int
	Intervention bool
}

// Report is one evaluation's ordered decision.
type Report struct {
	Findings     []Finding
	Feedback     string
	Decision     Decision
	Rewrite      json.RawMessage
	Continue     bool
	Blocked      bool
	Cancelled    bool
	Participants []string
	Failed       []Key
	Activity     []Activity
}

// Engine resolves catalog entries and evaluates one lifecycle event. It is
// usable without a live agent: callers supply the catalog, native handlers,
// executor and target resolver.
type Engine struct {
	Catalog  Catalog
	Native   []Native
	Executor Executor
	Targets  func(string, json.RawMessage) ([]string, error)
	// Reuse maps hooks with unchanged input to their previous successful
	// completion finding, so a retry retries only failed checks.
	Reuse map[Key]Finding
}

func appendUniqueKey(list []Key, k Key) []Key {
	for _, existing := range list {
		if existing == k {
			return list
		}
	}
	return append(list, k)
}

func appendUniqueString(list []string, s string) []string {
	for _, existing := range list {
		if existing == s {
			return list
		}
	}
	return append(list, s)
}

func callNative(ctx context.Context, n Native, in Input) (out Output, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("native hook %q panicked: %v", n.ID, r)
		}
	}()
	return n.Handle(ctx, in)
}

// Evaluate runs the matching active entries in catalog order, applies the v1
// budgets and response rules, and returns one ordered report. It never
// mutates state: the caller charges a continuation unit when it dispatches.
func (e *Engine) Evaluate(ctx context.Context, in Input, state State) Report {
	limit := e.Catalog.Limit
	if limit <= 0 {
		if in.Continuation != nil && in.Continuation.Limit > 0 {
			limit = in.Continuation.Limit
		} else {
			limit = 1
		}
	}

	nativeByID := map[string]Native{}
	for _, n := range e.Native {
		if _, ok := nativeByID[n.ID]; !ok {
			nativeByID[n.ID] = n
		}
	}

	cur := in
	var (
		findings  []Finding
		activity  []Activity
		failed    []Key
		rewrite   json.RawMessage
		cancelled bool
	)

	record := func(entry Entry, category, reason string, dur time.Duration, exitCode *int, intervention bool) {
		activity = append(activity, Activity{
			Key:          entry.Key,
			Event:        cur.Event,
			Category:     category,
			Reason:       formatHookReason(reason),
			Step:         cur.Step,
			Used:         state.Used,
			Limit:        limit,
			Time:         time.Now(),
			Duration:     dur,
			ExitCode:     exitCode,
			Intervention: intervention,
		})
	}

	for _, entry := range e.Catalog.Entries {
		if !entry.Active {
			continue
		}
		if ctx.Err() != nil {
			cancelled = true
			break
		}
		matched, _ := Match(entry, cur)
		if !matched {
			continue
		}

		isNative := entry.Source == "builtin"
		var (
			out      Output
			execErr  error
			exitCode *int
			duration time.Duration
			reused   bool
			timedOut bool
		)

		// Completion retry reuses successful findings supplied by the caller;
		// failed checks are absent from Reuse and run again.
		if cur.Event == EventTurnEnd && e.Reuse != nil {
			if f, ok := e.Reuse[entry.Key]; ok && f.Failure == "" {
				out = f.Output
				reused = true
				duration = 0
			}
		}

		if !reused {
			timeoutMS := effectiveTimeoutMS(entry)
			entryCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutMS)*time.Millisecond)
			start := time.Now()
			if isNative {
				n, ok := nativeByID[entry.ID]
				if !ok || n.Handle == nil {
					execErr = fmt.Errorf("native handler for %q unavailable", entry.ID)
				} else {
					out, execErr = callNative(entryCtx, n, cur)
				}
			} else {
				raw, err := payload(entry, cur)
				if err != nil {
					execErr = fmt.Errorf("encode payload: %v", err)
				} else if e.Executor == nil {
					execErr = errors.New("hook executor unavailable")
				} else {
					var ex Execution
					ex, execErr = e.Executor.Run(entryCtx, entry, raw)
					exitCode = ex.ExitCode
					if execErr == nil {
						if ex.StdoutOverflow {
							execErr = fmt.Errorf("hook stdout exceeded %d bytes", maxHookOutputBytes)
						} else {
							out, execErr = decode(entry, ex.Stdout)
						}
					}
				}
			}
			if ctx.Err() == nil && errors.Is(entryCtx.Err(), context.DeadlineExceeded) && !errors.Is(execErr, ErrInactive) {
				timedOut = true
			}
			cancel()
			duration = time.Since(start)
			if ctx.Err() == nil && timedOut {
				execErr = fmt.Errorf("hook timed out after %dms", timeoutMS)
			}
		}

		// Parent cancellation wins before/after each call.
		if ctx.Err() != nil {
			cancelled = true
			break
		}
		if exitCode != nil && reused {
			exitCode = nil
		}

		if errors.Is(execErr, ErrInactive) {
			record(entry, "inactive", ErrInactive.Error(), duration, exitCode, false)
			continue
		}

		if execErr == nil && !reused {
			if err := validateOutput(entry, entryEvent(entry), out); err != nil {
				execErr = err
			}
		}

		if execErr != nil {
			policy := effectiveOnError(entry)
			// Native internal errors are warnings; block is invalid on post.
			if isNative || cur.Event == EventPostToolUse || cur.Event == EventPostToolUseFailure {
				policy = "warn"
			}
			msg := formatHookReason(execErr.Error())
			f := Finding{Key: entry.Key, Failure: msg, Required: policy == "block"}
			findings = append(findings, f)
			failed = appendUniqueKey(failed, entry.Key)
			category := "error"
			if timedOut {
				category = "timeout"
			} else if strings.Contains(msg, "unavailable") {
				category = "unavailable"
			}
			record(entry, category, msg, duration, exitCode, policy == "block")
			if policy == "block" && cur.Event == EventPreToolUse {
				break
			}
			continue
		}

		// Successful execution.
		if out.Decision == DecisionBlock || out.Decision == DecisionHalt {
			findings = append(findings, Finding{Key: entry.Key, Output: out})
			record(entry, string(out.Decision), out.Reason, duration, exitCode, true)
			break
		}

		if len(out.Rewrite) > 0 {
			rw := append(json.RawMessage(nil), out.Rewrite...)
			var paths []string
			if e.Targets != nil {
				p, err := e.Targets(cur.ToolName, rw)
				if err != nil {
					policy := effectiveOnError(entry)
					if isNative {
						policy = "warn"
					}
					msg := "refresh rewritten targets: " + formatHookReason(err.Error())
					findings = append(findings, Finding{Key: entry.Key, Failure: msg, Required: policy == "block"})
					failed = appendUniqueKey(failed, entry.Key)
					record(entry, "error", msg, duration, exitCode, policy == "block")
					if policy == "block" {
						break
					}
					continue
				}
				paths = p
			}
			cur.Args = rw
			if e.Targets != nil {
				cur.Paths = paths
			} else {
				cur.Paths = nil
			}
			rewrite = append(json.RawMessage(nil), rw...)
			findings = append(findings, Finding{Key: entry.Key, Output: out})
			record(entry, "rewrite", out.Message, duration, exitCode, true)
			continue
		}

		silent := out.Decision != DecisionBlock && out.Decision != DecisionHalt && !out.Continue && out.Message == ""
		if !silent {
			findings = append(findings, Finding{Key: entry.Key, Output: out})
		}
		switch {
		case out.Continue:
			record(entry, "continue", out.Message, duration, exitCode, true)
		case out.Message != "":
			record(entry, "feedback", out.Message, duration, exitCode, false)
		default:
			record(entry, "pass", out.Reason, duration, exitCode, false)
		}
	}

	report := aggregate(cur, state, limit, findings)
	report.Activity = activity
	report.Failed = failed
	report.Rewrite = rewrite
	if cancelled {
		report.Cancelled = true
		report.Continue = false
		report.Blocked = false
		report.Participants = nil
		report.Failed = nil
		report.Decision = DecisionAllow
		report.Feedback = ""
	}
	return report
}

func aggregate(in Input, state State, limit int, findings []Finding) Report {
	report := Report{
		Findings: append([]Finding(nil), findings...),
		Decision: DecisionAllow,
	}
	if limit <= 0 {
		if in.Continuation != nil && in.Continuation.Limit > 0 {
			limit = in.Continuation.Limit
		} else {
			limit = 1
		}
	}

	var blockDecision Decision
	blocked := false
	for _, f := range findings {
		if f.Output.Decision == DecisionBlock || f.Output.Decision == DecisionHalt {
			if blockDecision == "" {
				blockDecision = f.Output.Decision
			}
			blocked = true
		}
		if f.Failure != "" && f.Required {
			blocked = true
			if blockDecision == "" {
				blockDecision = DecisionBlock
			}
		}
	}
	if blocked {
		report.Blocked = true
		report.Decision = blockDecision
		if report.Decision == "" {
			report.Decision = DecisionBlock
		}
	}

	// Continuation only at completion, never when blocked or cancelled, and
	// only while the shared budget has room.
	if in.Event == EventTurnEnd && !blocked && state.Used < limit {
		hasRequest := false
		var participants []string
		for _, f := range findings {
			if !f.Output.Continue || f.Failure != "" || f.Output.Message == "" {
				continue
			}
			if f.Key.Source == "builtin" && state.Spent[f.Key.ID] {
				// A spent built-in cannot intervene again, but its finding is
				// retained in Findings/Feedback.
				continue
			}
			hasRequest = true
			if f.Key.Source == "builtin" {
				participants = appendUniqueString(participants, f.Key.ID)
			}
		}
		if hasRequest {
			report.Continue = true
			report.Participants = participants
		}
	}

	report.Feedback = buildFeedback(findings, state)
	return report
}

func buildFeedback(findings []Finding, state State) string {
	var blocking, corrective, advisory, warnings []string
	seenLine := map[string]bool{}
	addLine := func(list *[]string, line string) {
		line = redact.Secrets(line)
		if line == "" || seenLine[line] {
			return
		}
		seenLine[line] = true
		*list = append(*list, line)
	}
	seenMessage := map[string]bool{}
	addMessage := func(list *[]string, id, msg string) {
		msg = redact.Secrets(strings.TrimSpace(msg))
		if msg == "" || seenMessage[msg] {
			return
		}
		seenMessage[msg] = true
		*list = append(*list, fmt.Sprintf("hook %s: %s", id, msg))
	}
	for _, f := range findings {
		id := f.Key.Source + ":" + f.Key.ID
		if f.Failure != "" {
			if f.Required {
				addLine(&blocking, fmt.Sprintf("hook %s failed: %s", id, redact.Secrets(f.Failure)))
			} else {
				addLine(&warnings, fmt.Sprintf("warning: hook %s failed: %s", id, redact.Secrets(f.Failure)))
			}
			continue
		}
		out := f.Output
		if out.Decision == DecisionBlock || out.Decision == DecisionHalt {
			addLine(&blocking, fmt.Sprintf("hook %s blocked: %s", id, redact.Secrets(out.Reason)))
			continue
		}
		if out.Continue {
			if f.Key.Source == "builtin" && state.Spent[f.Key.ID] {
				// Retained in Findings, but a spent built-in cannot intervene
				// again so its request is not sent to the model.
				continue
			}
			addMessage(&corrective, id, out.Message)
			continue
		}
		if out.Message != "" {
			addMessage(&advisory, id, out.Message)
		}
	}
	lines := make([]string, 0, len(blocking)+len(corrective)+len(advisory)+len(warnings))
	lines = append(lines, blocking...)
	lines = append(lines, corrective...)
	lines = append(lines, advisory...)
	lines = append(lines, warnings...)
	if len(lines) == 0 {
		return ""
	}
	return truncateUTF8(strings.Join(lines, "\n"), 4096, "\n… (truncated)")
}
