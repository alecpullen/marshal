package extagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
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
