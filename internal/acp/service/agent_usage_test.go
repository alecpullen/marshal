package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
)

// agentUsageTestConfig is a config with the catalog's Claude agent configured,
// and nothing else.
func agentUsageTestConfig() config.Config {
	cfg := config.Default()
	cfg.ExternalAgents = map[string]config.ExternalAgentConfig{
		"claude": {
			Command:    "claude-agent-acp",
			Program:    "claude",
			ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
		},
	}
	return cfg
}

// newAgentUsageTestHost builds a host over cfg whose agent ask is ask.
func newAgentUsageTestHost(t *testing.T, cfg config.Config, store *provider.UsageStore, ask func(ctx context.Context, name string, cfg config.ExternalAgentConfig, dir string) (*schema.UsageReading, error)) *Host {
	t.Helper()
	state := session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: "s1"})
	h, _ := New(Deps{State: state, UsageStore: store})
	if ask != nil {
		h.agentUsage.ask = ask
	}
	return h
}

func TestAgentUsageIsListedAfterProviders(t *testing.T) {
	store := provider.NewUsageStore()
	store.Record(schema.UsageReading{
		Provider:   "codex",
		Plan:       "plus",
		Windows:    []schema.UsageWindow{{Label: "5 hours", Used: 0.5}},
		ObservedAt: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
		Source:     schema.UsageSourceResponse,
	})
	cfg := config.Default()
	cfg.Providers = map[string]config.ProviderConfig{
		"codex": {Type: "openai_codex", BaseURL: "https://chatgpt.com/backend-api"},
	}
	cfg.ExternalAgents = map[string]config.ExternalAgentConfig{
		"claude": {Command: "claude-agent-acp", Program: "claude", ProgramEnv: "CLAUDE_CODE_EXECUTABLE"},
		"other":  {Command: "codex-acp"},
	}
	observed := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	var calls []string
	h := newAgentUsageTestHost(t, cfg, store, func(_ context.Context, name string, _ config.ExternalAgentConfig, _ string) (*schema.UsageReading, error) {
		calls = append(calls, name)
		return &schema.UsageReading{
			Provider:   "agent:claude",
			Plan:       "pro",
			Windows:    []schema.UsageWindow{{Label: "5 hours", Used: 0.48}},
			ObservedAt: observed,
			Source:     schema.UsageSourcePoll,
		}, nil
	})

	res, err := h.providerUsage(context.Background(), "", true)
	if err != nil {
		t.Fatalf("providerUsage: %v", err)
	}
	if len(res.Providers) != 2 {
		t.Fatalf("providers = %+v, want codex then agent:claude", res.Providers)
	}
	if res.Providers[0].Provider != "codex" {
		t.Fatalf("first entry = %+v, want the provider first", res.Providers[0])
	}
	claude := res.Providers[1]
	if claude.Provider != "agent:claude" || claude.Plan != "pro" || claude.Source != schema.UsageSourcePoll {
		t.Errorf("agent entry = %+v, want agent:claude with the pro poll reading", claude)
	}
	if got, want := claude.ObservedAt, "2026-12-25T09:00:00Z"; got != want {
		t.Errorf("agent observedAt = %q, want %q", got, want)
	}
	if len(claude.Windows) != 1 || claude.Windows[0].Label != "5 hours" || claude.Windows[0].Used != 0.48 {
		t.Errorf("agent windows = %+v, want the 5-hour window at 0.48", claude.Windows)
	}
	if len(calls) != 1 || calls[0] != "claude" {
		t.Errorf("asked %q, want only claude (an agent that reports no usage is not asked)", calls)
	}

	// A named provider answers alone and asks no agent's program.
	calls = nil
	res, err = h.providerUsage(context.Background(), "codex", true)
	if err != nil {
		t.Fatalf("providerUsage naming codex: %v", err)
	}
	if len(res.Providers) != 1 || res.Providers[0].Provider != "codex" {
		t.Fatalf("providers = %+v, want codex alone", res.Providers)
	}
	if len(calls) != 0 {
		t.Errorf("naming a provider asked %q, want no agent", calls)
	}
}

func TestAgentUsageAsksEveryFiveMinutes(t *testing.T) {
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	h := newAgentUsageTestHost(t, agentUsageTestConfig(), provider.NewUsageStore(),
		func(_ context.Context, _ string, _ config.ExternalAgentConfig, _ string) (*schema.UsageReading, error) {
			calls.Add(1)
			return &schema.UsageReading{Plan: "pro", ObservedAt: now, Source: schema.UsageSourcePoll,
				Windows: []schema.UsageWindow{{Label: "week", Used: 0.35}}}, nil
		})
	h.agentUsage.now = func() time.Time { return now }

	read := func() {
		t.Helper()
		if _, err := h.providerUsage(context.Background(), "", true); err != nil {
			t.Fatalf("providerUsage: %v", err)
		}
	}
	read()
	if got := calls.Load(); got != 1 {
		t.Fatalf("first read asked %d times, want 1", got)
	}
	now = now.Add(4*time.Minute + 59*time.Second)
	read()
	if got := calls.Load(); got != 1 {
		t.Fatalf("a read inside five minutes asked %d times, want 1", got)
	}
	now = now.Add(time.Second)
	read()
	if got := calls.Load(); got != 2 {
		t.Fatalf("a read after five minutes asked %d times, want 2", got)
	}
}

func TestAgentUsageKeepsItsReadingWhenAnAskFails(t *testing.T) {
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	fail := false
	observed := now
	h := newAgentUsageTestHost(t, agentUsageTestConfig(), provider.NewUsageStore(),
		func(_ context.Context, _ string, _ config.ExternalAgentConfig, _ string) (*schema.UsageReading, error) {
			if fail {
				return nil, errors.New("the program exited 1")
			}
			return &schema.UsageReading{Plan: "pro", ObservedAt: observed, Source: schema.UsageSourcePoll,
				Windows: []schema.UsageWindow{{Label: "5 hours", Used: 0.48}}}, nil
		})
	h.agentUsage.now = func() time.Time { return now }

	first, err := h.providerUsage(context.Background(), "", true)
	if err != nil {
		t.Fatalf("providerUsage: %v", err)
	}
	if len(first.Providers) != 1 || first.Providers[0].Error != "" {
		t.Fatalf("first answer = %+v, want one reading and no error", first.Providers)
	}

	fail = true
	now = now.Add(5 * time.Minute)
	second, err := h.providerUsage(context.Background(), "", true)
	if err != nil {
		t.Fatalf("providerUsage: %v", err)
	}
	if len(second.Providers) != 1 {
		t.Fatalf("second answer = %+v, want the last reading beside the error", second.Providers)
	}
	entry := second.Providers[0]
	if want := "Claude Agent did not report its plan usage"; entry.Error != want {
		t.Errorf("error = %q, want %q", entry.Error, want)
	}
	if entry.Plan != "pro" || len(entry.Windows) != 1 || entry.Windows[0].Used != 0.48 {
		t.Errorf("entry = %+v, want the last good reading beside the error", entry)
	}
	if got, want := entry.ObservedAt, "2026-12-25T09:00:00Z"; got != want {
		t.Errorf("observedAt = %q, want the last reading's %q", got, want)
	}

	// A failed first ask with no reading yet makes no entry at all.
	fresh := newAgentUsageTestHost(t, agentUsageTestConfig(), provider.NewUsageStore(),
		func(context.Context, string, config.ExternalAgentConfig, string) (*schema.UsageReading, error) {
			return nil, errors.New("the program exited 1")
		})
	fresh.agentUsage.now = func() time.Time { return now }
	answer, err := fresh.providerUsage(context.Background(), "", true)
	if err != nil {
		t.Fatalf("providerUsage: %v", err)
	}
	if len(answer.Providers) != 0 {
		t.Errorf("a failed ask with no reading answered %+v, want no entry", answer.Providers)
	}
}

// TestUsageIsReadForEachAccount: every account of an agent that reports plan
// usage is asked too, and reported as agent:<agent>@<account>.
func TestUsageIsReadForEachAccount(t *testing.T) {
	cfg := config.Default()
	cfg.ExternalAgents = map[string]config.ExternalAgentConfig{
		"claude": {
			Command: "claude-agent-acp", Program: "claude", ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
			Accounts: map[string]config.ExternalAgentAccount{
				"sam": {Label: "Sam", Dir: t.TempDir()},
			},
		},
	}
	observed := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	calls := map[string]int{}
	h := newAgentUsageTestHost(t, cfg, provider.NewUsageStore(),
		func(_ context.Context, name string, _ config.ExternalAgentConfig, _ string) (*schema.UsageReading, error) {
			mu.Lock()
			calls[name]++
			mu.Unlock()
			return &schema.UsageReading{
				Plan: "pro", ObservedAt: observed, Source: schema.UsageSourcePoll,
				Windows: []schema.UsageWindow{{Label: "5 hours", Used: 0.4}},
			}, nil
		})

	res, err := h.providerUsage(context.Background(), "", true)
	if err != nil {
		t.Fatalf("providerUsage: %v", err)
	}
	byProvider := map[string]int{}
	for _, entry := range res.Providers {
		byProvider[entry.Provider]++
	}
	if byProvider["agent:claude"] != 1 || byProvider["agent:claude@sam"] != 1 {
		t.Fatalf("providers = %+v, want agent:claude and agent:claude@sam", res.Providers)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls["claude"] != 1 || calls["claude@sam"] != 1 {
		t.Fatalf("asked %v, want claude and claude@sam once each", calls)
	}
}

func TestAgentUsageIsNotPolledByAChild(t *testing.T) {
	store := provider.NewUsageStore()
	store.Record(schema.UsageReading{
		Provider:   "codex",
		Windows:    []schema.UsageWindow{{Label: "5 hours", Used: 0.5}},
		ObservedAt: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
		Source:     schema.UsageSourceResponse,
	})
	cfg := agentUsageTestConfig()
	cfg.Providers = map[string]config.ProviderConfig{
		"codex": {Type: "openai_codex", BaseURL: "https://chatgpt.com/backend-api"},
	}
	var calls atomic.Int32
	h := newAgentUsageTestHost(t, cfg, store,
		func(context.Context, string, config.ExternalAgentConfig, string) (*schema.UsageReading, error) {
			calls.Add(1)
			return &schema.UsageReading{Plan: "pro", ObservedAt: time.Now(), Source: schema.UsageSourcePoll,
				Windows: []schema.UsageWindow{{Label: "week", Used: 0.35}}}, nil
		})

	res, err := h.providerUsage(context.Background(), "", false)
	if err != nil {
		t.Fatalf("providerUsage: %v", err)
	}
	if len(res.Providers) != 1 || res.Providers[0].Provider != "codex" {
		t.Fatalf("answer = %+v, want the codex response reading alone", res.Providers)
	}
	if got := calls.Load(); got != 0 {
		t.Errorf("a child's answer asked the agent %d times, want none", got)
	}
}

func TestAgentUsageCallerCancelDoesNotRecordAFailure(t *testing.T) {
	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	h := newAgentUsageTestHost(t, agentUsageTestConfig(), provider.NewUsageStore(),
		func(ctx context.Context, _ string, _ config.ExternalAgentConfig, _ string) (*schema.UsageReading, error) {
			calls.Add(1)
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return &schema.UsageReading{Plan: "pro", ObservedAt: now, Source: schema.UsageSourcePoll,
				Windows: []schema.UsageWindow{{Label: "week", Used: 0.35}}}, nil
		})
	h.agentUsage.now = func() time.Time { return now }

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = h.providerUsage(ctx, "", true)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the ask never started")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the cancelled caller did not return")
	}
	close(release)

	// The ask finishes in the background and its reading is there for the
	// next reader, with no failure sentence.
	deadline := time.After(5 * time.Second)
	for {
		res, err := h.providerUsage(context.Background(), "", true)
		if err != nil {
			t.Fatalf("providerUsage: %v", err)
		}
		if len(res.Providers) == 1 {
			if res.Providers[0].Error != "" {
				t.Fatalf("entry = %+v, want the reading with no error", res.Providers[0])
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("the detached ask never recorded its reading")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("asked %d times, want the one detached ask", got)
	}
}

func TestAgentUsageAsksOnceForTwoCallers(t *testing.T) {
	cfg := agentUsageTestConfig()
	store := provider.NewUsageStore()
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	var calls atomic.Int32
	h := newAgentUsageTestHost(t, cfg, store,
		func(_ context.Context, _ string, _ config.ExternalAgentConfig, _ string) (*schema.UsageReading, error) {
			calls.Add(1)
			once.Do(func() { close(started) })
			<-release
			return &schema.UsageReading{Plan: "pro", ObservedAt: time.Now(), Source: schema.UsageSourcePoll,
				Windows: []schema.UsageWindow{{Label: "week", Used: 0.35}}}, nil
		})

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	counts := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := h.providerUsage(context.Background(), "", true)
			errs <- err
			counts <- len(res.Providers)
		}()
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the ask never started")
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	close(errs)
	close(counts)
	for err := range errs {
		if err != nil {
			t.Fatalf("providerUsage: %v", err)
		}
	}
	for count := range counts {
		if count != 1 {
			t.Errorf("a caller answered %d entries, want the one agent entry", count)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("two callers asked %d times, want one program", got)
	}
}
