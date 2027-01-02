package extagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/llm/schema"
	"marshal/internal/redact"
)

// LimitError is a turn the agent's account or service refused for now.
type LimitError struct {
	Limit acpwire.AgentLimit
	// Title names the agent and Message is its own sentence.
	Title, Message string
}

// Error is "<Title> has reached its usage limit: <Message>", or "<Title>
// cannot take more work right now: <Message>" for a short refusal.
func (e *LimitError) Error() string {
	if e.Limit.Exhausted {
		return fmt.Sprintf("%s has reached its usage limit: %s", e.Title, e.Message)
	}
	return fmt.Sprintf("%s cannot take more work right now: %s", e.Title, e.Message)
}

// limitOf reads a turn error as a limit, or nil when it is not one. Only the
// error's code and structured data count; the wording of its message is never
// read. now, title and model are called only once the code and data say the
// error is a limit, so an ordinary failed turn costs no lock or option copy.
// model is the session's model option value, or "" when it is not known.
func limitOf(err error, now func() time.Time, title, model func() string) *LimitError {
	var coded *rpc.Error
	if !errors.As(err, &coded) {
		return nil
	}
	var data struct {
		PoolID    string `json:"poolId"`
		ResetsAt  string `json:"resetsAt"`
		ErrorKind string `json:"errorKind"`
	}
	if len(coded.Data) > 0 {
		_ = json.Unmarshal(coded.Data, &data)
	}

	limit := acpwire.AgentLimit{Agent: ""}
	switch coded.Code {
	case -32003:
		limit.Exhausted = true
	case -32603:
		if data.ErrorKind != "rate_limit" && data.ErrorKind != "overloaded" {
			return nil
		}
	default:
		return nil
	}

	if limit.Exhausted {
		if strings.HasPrefix(data.PoolID, "seven_day_") {
			if value := model(); value != "" {
				limit.Model = value
			}
		}
		if at, err := time.Parse(time.RFC3339, data.ResetsAt); err == nil && at.After(now()) {
			limit.ResetsAt = data.ResetsAt
		}
	}

	return &LimitError{
		Limit:   limit,
		Title:   title(),
		Message: redact.Secrets(coded.Message),
	}
}

// antigravityUsageBound is how long a failed Antigravity turn waits for its
// program to report its usage before the failure is left as it was.
const antigravityUsageBound = 10 * time.Second

// antigravityLimit reads a failed Antigravity turn as a limit: when the turn
// answered a coded error that is not a sign-in, the agent's usage is read once
// and a used-up window of the model's own quota group is a LimitError. Any
// other failure stays as it was.
func (e *Engine) antigravityLimit(ctx context.Context, err error) *LimitError {
	e.mu.Lock()
	kind, cfg, name := e.kind, e.cfg, e.deps.Name
	e.mu.Unlock()
	if kind != "antigravity" {
		return nil
	}
	message, ok := codedErrorMessage(err)
	if !ok {
		return nil
	}
	readCtx, cancel := context.WithTimeout(ctx, antigravityUsageBound)
	defer cancel()
	reading, readErr := ReadUsage(readCtx, name, cfg, cfg.Dir)
	if readErr != nil || reading == nil {
		return nil
	}
	model := e.modelOptionValue()
	group := usageGroupOfModel(model)
	usedUp := false
	var latest time.Time
	for _, window := range reading.Windows {
		if usageWindowGroup(window.Label) != group || !usageWindowUsedUp(window) {
			continue
		}
		usedUp = true
		if window.ResetsAt != nil && window.ResetsAt.After(e.now()) && window.ResetsAt.After(latest) {
			latest = *window.ResetsAt
		}
	}
	if !usedUp {
		return nil
	}
	limit := acpwire.AgentLimit{Agent: name, Exhausted: true, Model: model}
	if !latest.IsZero() {
		limit.ResetsAt = latest.UTC().Format(time.RFC3339)
	}
	return &LimitError{Limit: limit, Title: e.titleNow(), Message: redact.Secrets(message)}
}

// codedErrorMessage answers the message of a coded turn error, or false for
// an error that carries no code.
func codedErrorMessage(err error) (string, bool) {
	var coded *rpc.Error
	if errors.As(err, &coded) {
		return coded.Message, true
	}
	var wired *acpwire.Error
	if errors.As(err, &wired) {
		return wired.Error(), true
	}
	return "", false
}

// usageGroupOfModel is the quota group a model belongs to: a model whose id
// starts with claude- or gpt- uses Claude and GPT's windows, and any other
// uses Gemini's.
func usageGroupOfModel(model string) string {
	lower := strings.ToLower(strings.TrimSpace(model))
	if strings.HasPrefix(lower, "claude-") || strings.HasPrefix(lower, "gpt-") {
		return "claude"
	}
	return "gemini"
}

// usageWindowGroup is the quota group a usage window's label belongs to. The
// Claude and GPT windows carry that suffix; the plain windows are Gemini's.
func usageWindowGroup(label string) string {
	lower := strings.ToLower(strings.TrimSpace(label))
	if strings.HasSuffix(lower, ", claude and gpt") {
		return "claude"
	}
	return "gemini"
}

// usageWindowUsedUp reports whether a window has no room left.
func usageWindowUsedUp(window schema.UsageWindow) bool {
	return (window.Limited != nil && *window.Limited) || window.Used >= 1
}
