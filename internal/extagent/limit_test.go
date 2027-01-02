package extagent_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
)

// limitData builds the error data Claude's adapter reports for a limit.
func limitData(fields map[string]any) json.RawMessage {
	raw, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	return raw
}

// TestAUsedUpAccountIsALimit checks that -32003 is a used-up account, carrying
// the agent's configured name, the reset time it reported and its own sentence.
func TestAUsedUpAccountIsALimit(t *testing.T) {
	f := newFixture(t)
	reset := time.Unix(1000, 0).Add(3 * time.Hour)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "end_turn", rpc.DataError(-32003, "You've hit your limit · resets 1am", limitData(map[string]any{
			"poolId":    "plan",
			"meterId":   "five_hour",
			"resetsAt":  reset.UTC().Format(time.RFC3339),
			"errorKind": "rate_limit",
			"rateLimit": map[string]any{"requests": 1},
		}))
	}

	err := f.run("go")
	var limit *extagent.LimitError
	if !errors.As(err, &limit) {
		t.Fatalf("Run = %v, want a LimitError", err)
	}
	if errors.Is(err, extagent.ErrUncertain) {
		t.Fatalf("Run = %v, want the turn not uncertain", err)
	}
	if limit.Limit.Agent != "claude-code" {
		t.Fatalf("limit names agent %q, want %q", limit.Limit.Agent, "claude-code")
	}
	if !limit.Limit.Exhausted {
		t.Fatal("a -32003 limit is not marked exhausted")
	}
	if got := limit.Limit.ResetsAt; got != reset.UTC().Format(time.RFC3339) {
		t.Fatalf("resetsAt = %q, want %v", got, reset.UTC().Format(time.RFC3339))
	}
	if got := err.Error(); got != "Claude Code has reached its usage limit: You've hit your limit · resets 1am" {
		t.Fatalf("Error() = %q, want the agent's sentence", got)
	}
}

// TestAModelsOwnLimitNamesTheModel checks that a single model's weekly limit
// names the session's model option, and the account's own limit names none.
func TestAModelsOwnLimitNamesTheModel(t *testing.T) {
	for _, tc := range []struct {
		poolID string
		model  string
	}{
		{poolID: "seven_day_opus", model: "opus"},
		{poolID: "plan", model: ""},
	} {
		t.Run(tc.poolID, func(t *testing.T) {
			f := newFixture(t)
			f.agent.Options = modelAndEffort()
			f.setChoice("model", "opus")
			reset := time.Unix(1000, 0).Add(3 * time.Hour)
			f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
				return "end_turn", rpc.DataError(-32003, "weekly limit", limitData(map[string]any{
					"poolId":   tc.poolID,
					"resetsAt": reset.UTC().Format(time.RFC3339),
				}))
			}

			err := f.run("go")
			var limit *extagent.LimitError
			if !errors.As(err, &limit) {
				t.Fatalf("Run = %v, want a LimitError", err)
			}
			if limit.Limit.Model != tc.model {
				t.Fatalf("limit model = %q, want %q", limit.Limit.Model, tc.model)
			}
		})
	}
}

// TestAModelsLimitNamesTheSessionsChoice: a session whose answer named no agent
// options still names the remembered model option with the person's choice in
// it, so a single model's weekly limit pauses that model only, under the same
// value the route pauses the agent by.
func TestAModelsLimitNamesTheSessionsChoice(t *testing.T) {
	f := newFixture(t)
	seen := extagent.NewSeenOptions(filepath.Join(f.dir, "agent-options.json"))
	remembered := make([]acpwire.AgentOption, 0, len(modelAndEffort()))
	for _, option := range modelAndEffort() {
		values := make([]acpwire.AgentOptionValue, 0, len(option.Values))
		for _, value := range option.Values {
			values = append(values, acpwire.AgentOptionValue{Value: value.Value, Name: value.Name})
		}
		remembered = append(remembered, acpwire.AgentOption{
			ID: option.ID, Category: option.Category, Name: option.Name, Values: values,
		})
	}
	if err := seen.Set("claude-code", "claude", nil, remembered); err != nil {
		t.Fatalf("Seen.Set: %v", err)
	}
	f.setChoice("model", "opus")
	reset := time.Unix(1000, 0).Add(3 * time.Hour)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "end_turn", rpc.DataError(-32003, "weekly limit", limitData(map[string]any{
			"poolId":   "seven_day_opus",
			"resetsAt": reset.UTC().Format(time.RFC3339),
		}))
	}

	err := f.run("go")
	var limit *extagent.LimitError
	if !errors.As(err, &limit) {
		t.Fatalf("Run = %v, want a LimitError", err)
	}
	if limit.Limit.Model != "opus" {
		t.Fatalf("limit model = %q, want the session's choice %q", limit.Limit.Model, "opus")
	}
}

// TestABurstIsAShortRefusal checks that a rate_limit or overloaded -32603 is a
// short refusal, not a used-up account, and carries no reset time.
func TestABurstIsAShortRefusal(t *testing.T) {
	for _, kind := range []string{"rate_limit", "overloaded"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			reset := time.Unix(1000, 0).Add(3 * time.Hour)
			f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
				return "end_turn", rpc.DataError(-32603, "the service is busy", limitData(map[string]any{
					"errorKind": kind,
					"resetsAt":  reset.UTC().Format(time.RFC3339),
				}))
			}

			err := f.run("go")
			var limit *extagent.LimitError
			if !errors.As(err, &limit) {
				t.Fatalf("Run = %v, want a LimitError", err)
			}
			if limit.Limit.Exhausted {
				t.Fatalf("a %s refusal is marked exhausted", kind)
			}
			if limit.Limit.ResetsAt != "" {
				t.Fatalf("a short refusal kept a reset time: %q", limit.Limit.ResetsAt)
			}
			if !strings.Contains(err.Error(), "cannot take more work right now") {
				t.Fatalf("Error() = %q, want the short-refusal sentence", err.Error())
			}
		})
	}
}

// TestAnotherErrorIsNotALimit checks that a message saying "usage limit" is
// never read: only the code and structured data decide.
func TestAnotherErrorIsNotALimit(t *testing.T) {
	f := newFixture(t)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "end_turn", rpc.DataError(-32603, "you have reached your usage limit", nil)
	}

	err := f.run("go")
	var limit *extagent.LimitError
	if errors.As(err, &limit) {
		t.Fatalf("Run = %v, want no LimitError without structured data", err)
	}
	var coded *rpc.Error
	if !errors.As(err, &coded) {
		t.Fatalf("Run = %v, want the agent's own error", err)
	}
}

// TestAPastResetTimeIsDropped checks that a reset time already behind the
// engine's clock is not carried.
func TestAPastResetTimeIsDropped(t *testing.T) {
	f := newFixture(t)
	past := time.Unix(1000, 0).Add(-time.Minute)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "end_turn", rpc.DataError(-32003, "limit reached", limitData(map[string]any{
			"poolId":   "plan",
			"resetsAt": past.UTC().Format(time.RFC3339),
		}))
	}

	err := f.run("go")
	var limit *extagent.LimitError
	if !errors.As(err, &limit) {
		t.Fatalf("Run = %v, want a LimitError", err)
	}
	if limit.Limit.ResetsAt != "" {
		t.Fatalf("resetsAt = %q, want a past time dropped", limit.Limit.ResetsAt)
	}
}

// TestALimitKeepsTheConnection checks that a limited turn is not uncertain and
// leaves the agent's process running: the next turn does not dial again.
func TestALimitKeepsTheConnection(t *testing.T) {
	f := newFixture(t)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "end_turn", rpc.DataError(-32003, "limit reached", limitData(map[string]any{"poolId": "plan"}))
	}
	var limit *extagent.LimitError
	if err := f.run("first"); !errors.As(err, &limit) {
		t.Fatalf("first Run = %v, want a LimitError", err)
	}
	if got := f.dialCount(); got != 1 {
		t.Fatalf("%d processes started after the limited turn, want 1", got)
	}

	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if got := f.dialCount(); got != 1 {
		t.Fatalf("%d processes started in all, want the connection kept", got)
	}
	if got := len(calls(f.agent, "session/new")); got != 1 {
		t.Fatalf("%d sessions were opened, want 1", got)
	}
}

// antigravityModelOptions offers two models of Antigravity's two quota groups.
func antigravityModelOptions() []extagenttest.Option {
	return []extagenttest.Option{{
		ID: "model", Category: "model", Name: "Model", Current: "gemini-4-carbon",
		Values: []extagenttest.OptionValue{
			{Value: "gemini-4-carbon", Name: "Gemini 4 Carbon"},
			{Value: "claude-sonnet-4", Name: "Claude Sonnet 4"},
		},
	}}
}

// setAntigravity configures the fixture as an Antigravity agent whose usage
// program is the test binary linked as agy and prints the mode's payload.
func setAntigravity(t *testing.T, f *fixture, mode string) {
	t.Helper()
	bin, err := os.Executable()
	if err != nil {
		t.Fatalf("executable: %v", err)
	}
	linkDir := t.TempDir()
	agy := filepath.Join(linkDir, "agy")
	if err := os.Symlink(bin, agy); err != nil {
		t.Skipf("cannot link the test binary as agy: %v", err)
	}
	f.setCfg(func(cfg *config.ExternalAgentConfig) {
		cfg.Label = "Antigravity"
		cfg.Command = agy
		cfg.Dir = filepath.Join(t.TempDir(), "account")
		cfg.Env = map[string]string{
			"EXTAGENT_TEST_PROGRAM": "antigravityusage",
			"EXTAGENT_USAGE_MODE":   mode,
		}
	})
}

func TestAFailedTurnAtTheLimitIsALimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mode    string
		model   string
		resetAt string
	}{
		{name: "claude model, claude group used up", mode: "claude-limit", model: "claude-sonnet-4", resetAt: "2026-12-30T00:00:00Z"},
		{name: "gemini model, gemini group used up", mode: "gemini-limit", model: "gemini-4-carbon", resetAt: "2026-12-29T03:08:43Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			setAntigravity(t, f, tc.mode)
			f.agent.Options = antigravityModelOptions()
			f.setChoice("model", tc.model)
			f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
				return "end_turn", rpc.DataError(-32603, "you have reached your limit", nil)
			}

			err := f.run("go")
			var limit *extagent.LimitError
			if !errors.As(err, &limit) {
				t.Fatalf("Run = %v, want a LimitError", err)
			}
			if !limit.Limit.Exhausted {
				t.Error("the limit is not marked exhausted")
			}
			if limit.Limit.Model != tc.model {
				t.Errorf("limit model = %q, want %q", limit.Limit.Model, tc.model)
			}
			if limit.Limit.ResetsAt != tc.resetAt {
				t.Errorf("resetsAt = %q, want %q", limit.Limit.ResetsAt, tc.resetAt)
			}
			if limit.Limit.Agent != "claude-code" {
				t.Errorf("limit agent = %q, want the configured name", limit.Limit.Agent)
			}
		})
	}
}

func TestAFailedTurnWithRoomLeftStaysAFailure(t *testing.T) {
	f := newFixture(t)
	setAntigravity(t, f, "normal")
	f.agent.Options = antigravityModelOptions()
	f.setChoice("model", "claude-sonnet-4")
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "end_turn", rpc.DataError(-32603, "a transient failure", nil)
	}

	err := f.run("go")
	var limit *extagent.LimitError
	if errors.As(err, &limit) {
		t.Fatalf("Run = %v, want the failure to stay as it was", err)
	}
	var coded *rpc.Error
	if !errors.As(err, &coded) {
		t.Fatalf("Run = %v, want the agent's coded error", err)
	}
}

func TestUsageThatCannotBeReadLeavesTheFailure(t *testing.T) {
	for _, mode := range []string{"notjson", "empty"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t)
			setAntigravity(t, f, mode)
			f.agent.Options = antigravityModelOptions()
			f.setChoice("model", "gemini-4-carbon")
			f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
				return "end_turn", rpc.DataError(-32603, "a failure", nil)
			}

			err := f.run("go")
			var limit *extagent.LimitError
			if errors.As(err, &limit) {
				t.Fatalf("Run = %v, want no LimitError when usage cannot be read", err)
			}
			var coded *rpc.Error
			if !errors.As(err, &coded) {
				t.Fatalf("Run = %v, want the agent's coded error", err)
			}
		})
	}
}

func TestClaudeInsideAntigravityDoesNotHoldGemini(t *testing.T) {
	f := newFixture(t)
	setAntigravity(t, f, "claude-limit")
	f.agent.Options = antigravityModelOptions()
	f.setChoice("model", "gemini-4-carbon")
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "end_turn", rpc.DataError(-32603, "some failure", nil)
	}

	err := f.run("go")
	var limit *extagent.LimitError
	if errors.As(err, &limit) {
		t.Fatalf("Run = %v, want the Gemini turn not held by Claude's used-up window", err)
	}
}

func TestGeminiInsideAntigravityDoesNotHoldClaude(t *testing.T) {
	f := newFixture(t)
	setAntigravity(t, f, "gemini-limit")
	f.agent.Options = antigravityModelOptions()
	f.setChoice("model", "claude-sonnet-4")
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "end_turn", rpc.DataError(-32603, "some failure", nil)
	}

	err := f.run("go")
	var limit *extagent.LimitError
	if errors.As(err, &limit) {
		t.Fatalf("Run = %v, want the Claude turn not held by Gemini's used-up window", err)
	}
}
