package provider

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"marshal/internal/llm/schema"
)

// usageObserved is the instant the conversions below observe a reading at, so
// a reset derived from a reset-after is checkable to the second.
var usageObserved = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

func TestUsageFromQuotaFullSet(t *testing.T) {
	h := http.Header{}
	for k, v := range codexQuotaHeaders() {
		h.Set(k, v)
	}
	reading := usageFromQuota("codex", quotaFromHeaders(h), usageObserved)
	if reading == nil {
		t.Fatal("usageFromQuota = nil for a full header set")
	}
	if reading.Provider != "codex" || reading.Plan != "plus" {
		t.Errorf("provider/plan = %q/%q, want codex/plus", reading.Provider, reading.Plan)
	}
	if reading.Source != schema.UsageSourceResponse {
		t.Errorf("source = %q, want %q", reading.Source, schema.UsageSourceResponse)
	}
	if !reading.ObservedAt.Equal(usageObserved) {
		t.Errorf("observedAt = %v, want %v", reading.ObservedAt, usageObserved)
	}
	if len(reading.Windows) != 2 {
		t.Fatalf("windows = %+v, want the primary and the secondary", reading.Windows)
	}

	primary := reading.Windows[0]
	if primary.Label != "5 hours" {
		t.Errorf("primary label = %q, want 5 hours", primary.Label)
	}
	if primary.Used != 0.5 {
		t.Errorf("primary used = %v, want 0.5", primary.Used)
	}
	wantPrimaryReset := usageObserved.Add(14845 * time.Second)
	if primary.ResetsAt == nil || !primary.ResetsAt.Equal(wantPrimaryReset) {
		t.Errorf("primary reset = %v, want %v", primary.ResetsAt, wantPrimaryReset)
	}

	secondary := reading.Windows[1]
	if secondary.Label != "week" {
		t.Errorf("secondary label = %q, want week", secondary.Label)
	}
	if secondary.Used != 0.08 {
		t.Errorf("secondary used = %v, want 0.08", secondary.Used)
	}
	wantSecondaryReset := usageObserved.Add(601645 * time.Second)
	if secondary.ResetsAt == nil || !secondary.ResetsAt.Equal(wantSecondaryReset) {
		t.Errorf("secondary reset = %v, want %v", secondary.ResetsAt, wantSecondaryReset)
	}
}

// TestUsageFromQuotaZeroWindowIsPresent pins the presence rule: 0% used is a
// real reading, and it must survive as a window rather than being mistaken for
// a missing header.
func TestUsageFromQuotaZeroWindowIsPresent(t *testing.T) {
	h := http.Header{}
	h.Set("X-Codex-Primary-Used-Percent", "0")
	h.Set("X-Codex-Primary-Window-Minutes", "300")

	reading := usageFromQuota("codex", quotaFromHeaders(h), usageObserved)
	if reading == nil {
		t.Fatal("usageFromQuota = nil, want a reading with a 0% window")
	}
	if len(reading.Windows) != 1 {
		t.Fatalf("windows = %+v, want only the zero-percent primary window", reading.Windows)
	}
	if got := reading.Windows[0]; got.Label != "5 hours" || got.Used != 0 {
		t.Fatalf("window = %+v, want 5 hours at 0 used", got)
	}
	if reading.Windows[0].ResetsAt != nil {
		t.Errorf("reset = %v, want none: no reset-after header arrived", reading.Windows[0].ResetsAt)
	}
}

func TestUsageFromQuotaMissingHeadersIsNoReading(t *testing.T) {
	h := http.Header{}
	h.Set("Content-Type", "text/event-stream")
	if reading := usageFromQuota("codex", quotaFromHeaders(h), usageObserved); reading != nil {
		t.Fatalf("usageFromQuota = %+v, want nil when no quota headers arrived", reading)
	}
	if reading := usageFromQuota("codex", nil, usageObserved); reading != nil {
		t.Fatalf("usageFromQuota = %+v, want nil for a nil quota", reading)
	}
}

// TestUsageWindowLabelUnusualLength pins the length-in-words rule: the two
// lengths the endpoint reports get their names, and any other length is its
// own minute count rather than a guess.
func TestUsageWindowLabelUnusualLength(t *testing.T) {
	h := http.Header{}
	h.Set("X-Codex-Primary-Used-Percent", "12")
	h.Set("X-Codex-Primary-Window-Minutes", "90")

	reading := usageFromQuota("codex", quotaFromHeaders(h), usageObserved)
	if reading == nil || len(reading.Windows) != 1 {
		t.Fatalf("reading = %+v, want one window", reading)
	}
	if got := reading.Windows[0].Label; got != "90 minutes" {
		t.Fatalf("label = %q, want 90 minutes", got)
	}
}

// TestCodexResponseRecordsAReading pins the store's write path: a Codex
// response updates the process's newest reading for its provider, without
// disturbing the QuotaInfo the event still carries.
func TestCodexResponseRecordsAReading(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range codexQuotaHeaders() {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(codexSSE))
	}))
	defer server.Close()

	engine, _ := codexTestEngine(t, codexTestToken("acct-abc"))
	p := newTestCodex(t, server.URL, engine)

	events, err := p.Chat(t.Context(), schema.ChatRequest{
		Model:    "gpt-5.6-luna",
		Messages: []schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	var done schema.ChatEvent
	for ev := range events {
		if ev.Type == schema.ChatEventDone {
			done = ev
		}
	}
	if done.Quota == nil {
		t.Fatal("done event carries no quota, so there is nothing to have recorded")
	}

	reading, ok := ResponseUsage.Latest("codex")
	if !ok {
		t.Fatal("ResponseUsage holds no reading for codex after a response carrying quota headers")
	}
	if reading.Source != schema.UsageSourceResponse || reading.Plan != "plus" {
		t.Errorf("reading = %+v, want a response reading of the plus plan", reading)
	}
	if len(reading.Windows) != 2 {
		t.Fatalf("windows = %+v, want the two the headers described", reading.Windows)
	}
	if age := time.Since(reading.ObservedAt); age < 0 || age > time.Minute {
		t.Errorf("observedAt = %v, want a time within the last minute", reading.ObservedAt)
	}
}

func TestUsageStoreKeepsTheNewestReading(t *testing.T) {
	store := NewUsageStore()
	if _, ok := store.Latest("codex"); ok {
		t.Fatal("a fresh store already holds a reading")
	}

	older := schema.UsageReading{Provider: "codex", Plan: "plus", ObservedAt: usageObserved}
	newer := schema.UsageReading{Provider: "codex", Plan: "pro", ObservedAt: usageObserved.Add(time.Minute)}
	store.Record(newer)
	store.Record(older)

	got, ok := store.Latest("codex")
	if !ok {
		t.Fatal("Latest = false after two recordings")
	}
	if got.Plan != "pro" {
		t.Fatalf("plan = %q, want the newer reading's pro: an older reading must not move usage backwards", got.Plan)
	}

	// A reading with no provider cannot be filed, and another provider's
	// reading is its own.
	store.Record(schema.UsageReading{ObservedAt: usageObserved})
	if _, ok := store.Latest(""); ok {
		t.Error("a reading with no provider was filed under the empty name")
	}
	if _, ok := store.Latest("ollama-cloud"); ok {
		t.Error("codex's reading was filed for ollama-cloud too")
	}
}
