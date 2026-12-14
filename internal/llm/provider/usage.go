package provider

import (
	"fmt"
	"sync"
	"time"

	"marshal/internal/llm/schema"
)

// Usage labels Codex's two windows report in minutes, so a reading carries the
// window's own length in words rather than a Marshal-invented name. The two
// lengths the ChatGPT-subscription endpoint reports are the only ones that get
// a name; any other length is its minute count.
const (
	codexPrimaryWindowMinutes   = 300
	codexSecondaryWindowMinutes = 10080
)

// usageFromQuota converts one response's quota headers into the
// provider-neutral reading (subscription usage design U2, plan 1 decision 2).
//
// It converts and does not change: schema.QuotaInfo stays the shape the status
// and turn_metrics carry, and a nil quota is no reading. Primary and secondary
// become windows labelled from their lengths, and a window's reset is an
// absolute time derived from the observed time and the reset-after the header
// carried.
//
// A window is present only when its length is known. QuotaInfo cannot tell an
// absent header from a zeroed one, and a window with no length has no label —
// so a half-reported window is left out rather than reported as 0% of nothing.
// A 0% used window whose length did arrive is a real reading and stays.
func usageFromQuota(name string, q *schema.QuotaInfo, observedAt time.Time) *schema.UsageReading {
	if q == nil {
		return nil
	}
	reading := &schema.UsageReading{
		Provider:   name,
		Plan:       q.PlanType,
		ObservedAt: observedAt,
		Source:     schema.UsageSourceResponse,
	}
	windows := []struct {
		usedPercent    int
		resetAfterSecs int
		windowMinutes  int
	}{
		{q.PrimaryUsedPercent, q.PrimaryResetAfterSecs, q.PrimaryWindowMinutes},
		{q.SecondaryUsedPercent, q.SecondaryResetAfterSecs, q.SecondaryWindowMinutes},
	}
	for _, w := range windows {
		if w.windowMinutes <= 0 {
			continue
		}
		window := schema.UsageWindow{
			Label: usageWindowLabel(w.windowMinutes),
			Used:  clampUsed(float64(w.usedPercent) / 100),
		}
		if w.resetAfterSecs > 0 {
			reset := observedAt.Add(time.Duration(w.resetAfterSecs) * time.Second)
			window.ResetsAt = &reset
		}
		reading.Windows = append(reading.Windows, window)
	}
	if len(reading.Windows) == 0 && reading.Plan == "" {
		return nil
	}
	return reading
}

// usageWindowLabel names a window from its length in minutes.
func usageWindowLabel(minutes int) string {
	switch minutes {
	case codexPrimaryWindowMinutes:
		return "5 hours"
	case codexSecondaryWindowMinutes:
		return "week"
	}
	return fmt.Sprintf("%d minutes", minutes)
}

// clampUsed keeps a used fraction inside 0..1, so a provider's arithmetic
// mistake (a negative balance, a percent over 100) cannot become a meter that
// reads past full.
func clampUsed(v float64) float64 {
	switch {
	case v < 0:
		return 0
	case v > 1:
		return 1
	}
	return v
}

// UsageStore keeps the newest usage reading per provider for the process's
// lifetime (design U3). It holds readings a provider reported on its own
// responses: they cost nothing to collect, so they are kept as they arrive and
// never expire.
//
// The zero value is an empty store, so a caller can just declare one. A
// reading with no provider name is ignored: it cannot be filed.
type UsageStore struct {
	mu       sync.Mutex
	readings map[string]schema.UsageReading
}

// NewUsageStore returns an empty store.
func NewUsageStore() *UsageStore { return &UsageStore{} }

// Record files r as the provider's reading. A reading older than the one the
// store holds is dropped, so two responses that finish out of order cannot
// move a provider's usage backwards.
func (s *UsageStore) Record(r schema.UsageReading) {
	if r.Provider == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readings == nil {
		s.readings = make(map[string]schema.UsageReading)
	}
	if held, ok := s.readings[r.Provider]; ok && held.ObservedAt.After(r.ObservedAt) {
		return
	}
	s.readings[r.Provider] = r
}

// Latest returns the newest reading the store holds for provider.
func (s *UsageStore) Latest(provider string) (schema.UsageReading, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.readings[provider]
	return r, ok
}

// ResponseUsage is the process's store of the readings providers reported on
// their responses. Providers write it as they answer (an OAuth-backed Codex
// response, today); the agent side reads it. It is in memory for the process's
// lifetime, which is what a reading is worth: an age, not a history.
var ResponseUsage = NewUsageStore()

// recordResponseUsage files a response's quota reading, when there is one.
func recordResponseUsage(name string, q *schema.QuotaInfo) {
	if reading := usageFromQuota(name, q, time.Now()); reading != nil {
		ResponseUsage.Record(*reading)
	}
}
