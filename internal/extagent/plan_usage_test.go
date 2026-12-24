package extagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
)

// usageTestConfig is a configured Claude agent whose program is this test's
// own binary, running the named usage mode.
func usageTestConfig(t *testing.T, mode string) config.ExternalAgentConfig {
	t.Helper()
	return config.ExternalAgentConfig{
		Command: "claude-agent-acp",
		Program: testBinary(t),
		Env: map[string]string{
			programEnv:            "usage",
			"EXTAGENT_USAGE_MODE": mode,
		},
	}
}

func TestReadUsageAsksWithoutATurn(t *testing.T) {
	log := filepath.Join(t.TempDir(), "lines")
	cfg := usageTestConfig(t, "normal")
	cfg.Env["EXTAGENT_USAGE_LOG"] = log

	reading, err := ReadUsage(context.Background(), "claude", cfg, t.TempDir())
	if err != nil {
		t.Fatalf("ReadUsage: %v", err)
	}
	if reading == nil {
		t.Fatal("ReadUsage answered no reading")
	}
	if reading.Provider != "agent:claude" || reading.Plan != "pro" || reading.Source != schema.UsageSourcePoll {
		t.Errorf("reading = %+v, want agent:claude, plan pro, source poll", reading)
	}
	if len(reading.Windows) != 2 {
		t.Fatalf("windows = %+v, want the two reported windows", reading.Windows)
	}
	if reading.Windows[0].Label != "5 hours" || reading.Windows[0].Used != 0.48 {
		t.Errorf("first window = %+v, want 5 hours at 0.48", reading.Windows[0])
	}
	if reading.Windows[1].Label != "week" || reading.Windows[1].Used < 0.34 || reading.Windows[1].Used > 0.342 {
		t.Errorf("second window = %+v, want week at 0.341", reading.Windows[1])
	}
	if got, want := reading.Windows[0].ResetsAt, time.Date(2026, 12, 24, 16, 20, 0, 0, time.UTC); got == nil || !got.Equal(want) {
		t.Errorf("first reset = %v, want %v", got, want)
	}

	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("read the sent lines: %v", err)
	}
	var sent []struct {
		Type      string `json:"type"`
		RequestID string `json:"request_id"`
		Request   struct {
			Subtype       string `json:"subtype"`
			SkipBehaviors bool   `json:"skip_behaviors"`
		} `json:"request"`
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var message struct {
			Type      string `json:"type"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype       string `json:"subtype"`
				SkipBehaviors bool   `json:"skip_behaviors"`
			} `json:"request"`
		}
		if err := json.Unmarshal([]byte(line), &message); err != nil {
			t.Fatalf("sent line %q: %v", line, err)
		}
		sent = append(sent, message)
	}
	if len(sent) != 2 {
		t.Fatalf("sent %d lines, want initialize and get_usage: %q", len(sent), data)
	}
	if sent[0].Type != "control_request" || sent[0].Request.Subtype != "initialize" {
		t.Errorf("first request = %+v, want initialize", sent[0])
	}
	if sent[1].Request.Subtype != "get_usage" || !sent[1].Request.SkipBehaviors {
		t.Errorf("second request = %+v, want get_usage with skip_behaviors", sent[1])
	}
	if sent[0].RequestID == sent[1].RequestID || sent[1].RequestID == "" {
		t.Errorf("request ids = %q and %q, want two distinct ids", sent[0].RequestID, sent[1].RequestID)
	}
}

func TestReadUsageEndsTheProgram(t *testing.T) {
	pidLog := filepath.Join(t.TempDir(), "pid")
	cfg := usageTestConfig(t, "linger")
	cfg.Env["EXTAGENT_USAGE_PID_LOG"] = pidLog

	reading, err := ReadUsage(context.Background(), "claude", cfg, t.TempDir())
	if err != nil {
		t.Fatalf("ReadUsage: %v", err)
	}
	if reading == nil {
		t.Fatal("ReadUsage answered no reading")
	}
	data, err := os.ReadFile(pidLog)
	if err != nil {
		t.Fatalf("read the program's pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatalf("pid %q: %v", data, err)
	}
	if alive(pid) {
		t.Fatalf("program %d is still running after ReadUsage returned", pid)
	}
}

func TestReadUsageStopsAtItsDeadline(t *testing.T) {
	cfg := usageTestConfig(t, "hang")
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	reading, err := ReadUsage(ctx, "claude", cfg, t.TempDir())
	if err == nil {
		t.Fatal("ReadUsage succeeded for a program that never answered")
	}
	if !errors.Is(err, ErrUsage) {
		t.Errorf("error = %v, want ErrUsage", err)
	}
	if reading != nil {
		t.Errorf("reading = %+v, want none", reading)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("ReadUsage returned after %v, long after its deadline", elapsed)
	}
}

func TestReadUsageLeavesOutClaudeCodesOwnVariables(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "parent")
	t.Setenv("CLAUDE_CODE_KEEP", "inherited")
	envLog := filepath.Join(t.TempDir(), "env")
	cfg := usageTestConfig(t, "normal")
	cfg.EnvPass = []string{"CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_KEEP"}
	cfg.Env["CLAUDE_CODE_KEEP"] = "from-entry"
	cfg.Env["EXTAGENT_USAGE_ENV_LOG"] = envLog

	if _, err := ReadUsage(context.Background(), "claude", cfg, t.TempDir()); err != nil {
		t.Fatalf("ReadUsage: %v", err)
	}
	data, err := os.ReadFile(envLog)
	if err != nil {
		t.Fatalf("read the program's environment: %v", err)
	}
	env := string(data)
	for _, entry := range strings.Split(strings.TrimSpace(env), "\n") {
		if strings.HasPrefix(entry, "CLAUDE_CODE_ENTRYPOINT=") {
			t.Errorf("the program was given %q, which its own program sets", entry)
		}
	}
	if !strings.Contains(env, "CLAUDE_CODE_KEEP=from-entry") {
		t.Errorf("the entry's own CLAUDE_CODE_KEEP did not reach the program:\n%s", env)
	}
	if !strings.Contains(env, "PATH=") {
		t.Errorf("the program was given no PATH:\n%s", env)
	}
}

func TestClaudeUsageReadsItsWindows(t *testing.T) {
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	payload := json.RawMessage(`{"subscription_type":"pro","rate_limits_available":true,"rate_limits":{
		"five_hour":{"utilization":48,"utilization_precise":47.5,"resets_at":"2026-12-24T16:20:00+00:00"},
		"seven_day":{"utilization":35,"utilization_precise":null,"resets_at":"2026-12-27T13:00:00+00:00"},
		"seven_day_opus":null,
		"seven_day_sonnet":{"utilization":100,"utilization_precise":99.9}}}`)

	reading, err := claudeUsage(payload, now)
	if err != nil {
		t.Fatalf("claudeUsage: %v", err)
	}
	if reading == nil {
		t.Fatal("claudeUsage answered no reading")
	}
	if reading.Plan != "pro" || reading.Source != schema.UsageSourcePoll || !reading.ObservedAt.Equal(now) {
		t.Errorf("reading = %+v, want plan pro, poll source and the given time", reading)
	}
	if len(reading.Windows) != 3 {
		t.Fatalf("windows = %+v, want 5 hours, week and week Opus/Sonnet as reported", reading.Windows)
	}
	if w := reading.Windows[0]; w.Label != "5 hours" || w.Used != 0.475 || w.Limited != nil {
		t.Errorf("five-hour window = %+v, want 5 hours at the precise 0.475 and not limited", w)
	} else if w.ResetsAt == nil || !w.ResetsAt.Equal(time.Date(2026, 12, 24, 16, 20, 0, 0, time.UTC)) {
		t.Errorf("five-hour reset = %v, want 2026-12-24T16:20:00Z", w.ResetsAt)
	}
	if w := reading.Windows[1]; w.Label != "week" || w.Used != 0.35 {
		t.Errorf("week window = %+v, want week at the fallback 0.35", w)
	}
	if w := reading.Windows[2]; w.Label != "week, Sonnet" || w.Used < 0.998 || w.Used > 0.9999 || w.Limited == nil || !*w.Limited {
		t.Errorf("sonnet window = %+v, want week, Sonnet at 0.999 and limited", w)
	}
}

func TestClaudeUsageWithoutPlanLimitsIsNoReading(t *testing.T) {
	reading, err := claudeUsage(json.RawMessage(`{"subscription_type":"pro","rate_limits_available":false,"rate_limits":null}`), time.Now())
	if err != nil {
		t.Fatalf("claudeUsage: %v", err)
	}
	if reading != nil {
		t.Fatalf("claudeUsage answered %+v, want no reading", reading)
	}
}

func TestClaudeUsageOfAnUnknownShapeIsAnError(t *testing.T) {
	for _, payload := range []string{
		`{"something_else":true}`,
		`{"rate_limits_available":true,"rate_limits":null}`,
		`{"rate_limits_available":true,"rate_limits":{}}`,
		`{"rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":"many"}}}`,
		`not json`,
	} {
		t.Run(payload, func(t *testing.T) {
			reading, err := claudeUsage(json.RawMessage(payload), time.Now())
			if err == nil {
				t.Fatalf("claudeUsage(%s) answered %+v, want ErrUsage", payload, reading)
			}
			if !errors.Is(err, ErrUsage) {
				t.Errorf("error = %v, want ErrUsage", err)
			}
		})
	}
}
