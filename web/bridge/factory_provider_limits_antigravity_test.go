package bridge

import (
	"errors"
	"math"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// antigravityReading is an Antigravity usage reading with its two quota groups
// reported separately.
func antigravityReading(now time.Time, geminiUsed, claudeUsed float64, resetsIn time.Duration) contract.ProviderUsage {
	reset := now.Add(resetsIn).UTC().Format(time.RFC3339)
	return contract.ProviderUsage{
		Provider: "agent:antigravity",
		Windows: []contract.UsageWindow{
			{Label: "5 hours", Used: geminiUsed, ResetAt: reset},
			{Label: "week", Used: geminiUsed, ResetAt: reset},
			{Label: "5 hours, Claude and GPT", Used: claudeUsed, ResetAt: reset},
			{Label: "week, Claude and GPT", Used: claudeUsed, ResetAt: reset},
		},
		ObservedAt: now.UTC().Format(time.RFC3339),
	}
}

func TestAntigravityLimitCheckCountsOnlyTheModelsGroup(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	stub := newPlanUsageStub(antigravityReading(now, 0.1, 0.99, 2*time.Hour))
	c := NewFactoryController(nil, nil, func() time.Time { return now })
	c.SetPlanUsage(stub.seam())
	settings := FactoryHostSettings{}
	if hold, held := c.providerStop(settings, "agent:antigravity", "gemini-4-carbon", nil, now); held {
		t.Fatalf("Gemini model held by Claude and GPT's window: %+v", hold)
	}
	if hold, held := c.providerStop(settings, "agent:antigravity", "claude-sonnet-4", nil, now); !held {
		t.Fatalf("Claude model not held by its used-up window (hold = %+v)", hold)
	}
	// Claude Agent's plain reading is judged as before: a full week holds it.
	claude := reading("agent:claude", "week", 0.99, 2*time.Hour, now)
	stub.set(claude)
	if hold, held := c.providerStop(settings, "agent:claude", "haiku", nil, now); !held {
		t.Fatalf("Claude Agent reading no longer holds its model: %+v", hold)
	}
}

// TestAntigravityRoomCountsOnlyItsModelsGroupsRunningTurns: a running Claude
// turn on Antigravity docks Claude's room and leaves Gemini's alone.
func TestAntigravityRoomCountsOnlyItsModelsGroupsRunningTurns(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	stub := newPlanUsageStub(antigravityReading(now, 0.1, 0.1, 2*time.Hour))
	c := NewFactoryController(nil, nil, func() time.Time { return now })
	c.SetPlanUsage(stub.seam())
	settings := FactoryHostSettings{}
	idle := c.factoryProviderRoom(settings, nil, now)
	geminiIdle := idle("agent:antigravity", "gemini-4-carbon")
	claudeIdle := idle("agent:antigravity", "claude-sonnet-4")
	if !geminiIdle.Known || !claudeIdle.Known {
		t.Fatalf("rooms unknown: gemini=%+v claude=%+v", geminiIdle, claudeIdle)
	}
	claudeRoute := FactoryProviderPoolRoute{Model: "agent:antigravity/claude-sonnet-4"}
	items := []FactoryItem{{ID: "a1", Effects: []FactoryEffect{{
		ID: "a1-1", Kind: "implement", Status: "dispatched", PoolRoute: &claudeRoute,
	}}}}
	busy := c.factoryProviderRoom(settings, items, now)
	geminiBusy := busy("agent:antigravity", "gemini-4-carbon")
	claudeBusy := busy("agent:antigravity", "claude-sonnet-4")
	if math.Abs(geminiBusy.Left-geminiIdle.Left) > 1e-9 {
		t.Errorf("running Claude turn docked Gemini's room: idle %+v, busy %+v", geminiIdle, geminiBusy)
	}
	if !(claudeBusy.Left < claudeIdle.Left) {
		t.Errorf("running Claude turn did not dock Claude's room: idle %+v, busy %+v", claudeIdle, claudeBusy)
	}
}

func TestAntigravityDailyShareKeepsGroupsApart(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	d := &planDays{loc: time.UTC, recs: map[string]planDayProvider{}}
	d.observe(antigravityReading(now, 0.1, 0.8, 48*time.Hour), now)

	gemini, ok := d.day("agent:antigravity", "gemini-4-carbon", now)
	if !ok {
		t.Fatal("no day for the Gemini model")
	}
	if gemini.Window != "week" || gemini.Room < 0.29 || gemini.Room > 0.31 {
		t.Errorf("gemini day = %+v, want its own week window with 0.3 room", gemini)
	}
	claude, ok := d.day("agent:antigravity", "claude-sonnet-4", now)
	if !ok {
		t.Fatal("no day for the Claude model")
	}
	if claude.Window != "week, Claude and GPT" || claude.Room < 0.065 || claude.Room > 0.068 {
		t.Errorf("claude day = %+v, want its own week window with 0.067 room", claude)
	}
	all, ok := d.day("agent:antigravity", "", now)
	if !ok {
		t.Fatal("no day for the whole provider")
	}
	if all.Window != "week, Claude and GPT" {
		t.Errorf("whole-provider day = %+v, want the tighter (Claude) window", all)
	}
}

func TestAntigravityPoolOrderUsesTheModelsGroup(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	stub := newPlanUsageStub(antigravityReading(now, 0.1, 0.6, 2*time.Hour))
	c := NewFactoryController(nil, nil, func() time.Time { return now })
	c.SetPlanUsage(stub.seam())
	settings := FactoryHostSettings{}
	spill := c.factoryMaySpill(settings, now)
	if !spill("agent:antigravity", "gemini-4-carbon") {
		t.Error("the Gemini model may not spill, though its windows are under the spill percentage")
	}
	if spill("agent:antigravity", "claude-sonnet-4") {
		t.Error("the Claude model may spill, though its window is over the spill percentage")
	}
}

// TestAntigravitySpillTreatsAMissingGroupAsUnknown: a reading with only one
// group's windows says nothing about the other group, so an ordinary turn is
// not spilled onto it (D3).
func TestAntigravitySpillTreatsAMissingGroupAsUnknown(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	reset := now.Add(2 * time.Hour).UTC().Format(time.RFC3339)
	claudeOnly := contract.ProviderUsage{
		Provider: "agent:antigravity",
		Windows: []contract.UsageWindow{
			{Label: "5 hours, Claude and GPT", Used: 0.1, ResetAt: reset},
			{Label: "week, Claude and GPT", Used: 0.1, ResetAt: reset},
		},
		ObservedAt: now.UTC().Format(time.RFC3339),
	}
	stub := newPlanUsageStub(claudeOnly)
	c := NewFactoryController(nil, nil, func() time.Time { return now })
	c.SetPlanUsage(stub.seam())
	spill := c.factoryMaySpill(FactoryHostSettings{}, now)
	if spill("agent:antigravity", "gemini-4-carbon") {
		t.Error("the Gemini model may spill, though the reading says nothing about its group")
	}
	if !spill("agent:antigravity", "claude-sonnet-4") {
		t.Error("the Claude model may not spill, though its own group's windows are under the spill percentage")
	}

	geminiOnly := contract.ProviderUsage{
		Provider: "agent:antigravity",
		Windows: []contract.UsageWindow{
			{Label: "5 hours", Used: 0.1, ResetAt: reset},
			{Label: "week", Used: 0.1, ResetAt: reset},
		},
		ObservedAt: now.UTC().Format(time.RFC3339),
	}
	stub.set(geminiOnly)
	if spill("agent:antigravity", "claude-sonnet-4") {
		t.Error("the Claude model may spill, though the reading says nothing about its group")
	}
}

func TestAntigravityPauseHoldsEveryModelOfItsGroupOnly(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	c := NewFactoryController(nil, nil, func() time.Time { return now })
	c.pauseProvider("item", &FactoryProviderLimitedError{
		Provider: "agent:antigravity/claude-sonnet-4",
		Until:    now.Add(time.Hour),
		Cause:    errors.New("limit reached"),
	})
	claudeOther := FactoryProviderPoolRoute{Model: "agent:antigravity/claude-opus-4"}
	gemini := FactoryProviderPoolRoute{Model: "agent:antigravity/gemini-4-carbon"}
	c.obsMu.Lock()
	_, heldClaude := c.poolRoutePausedLocked(claudeOther, now)
	_, heldGemini := c.poolRoutePausedLocked(gemini, now)
	c.obsMu.Unlock()
	if !heldClaude {
		t.Error("another Claude model of the same group is not paused")
	}
	if heldGemini {
		t.Error("a Gemini model is paused by Claude's limit")
	}

	// The opposite: a Gemini model's pause holds Gemini models, not Claude's.
	c2 := NewFactoryController(nil, nil, func() time.Time { return now })
	c2.pauseProvider("item", &FactoryProviderLimitedError{
		Provider: "agent:antigravity/gemini-4-carbon",
		Until:    now.Add(time.Hour),
		Cause:    errors.New("limit reached"),
	})
	geminiOther := FactoryProviderPoolRoute{Model: "agent:antigravity/gemini-helium"}
	c2.obsMu.Lock()
	_, heldGemini = c2.poolRoutePausedLocked(geminiOther, now)
	_, heldClaude = c2.poolRoutePausedLocked(FactoryProviderPoolRoute{Model: "agent:antigravity/claude-sonnet-4"}, now)
	c2.obsMu.Unlock()
	if !heldGemini {
		t.Error("another Gemini model is not paused")
	}
	if heldClaude {
		t.Error("a Claude model is paused by Gemini's limit")
	}

	// Claude Agent's model pause is unchanged: one model only.
	c3 := NewFactoryController(nil, nil, func() time.Time { return now })
	c3.pauseProvider("item", &FactoryProviderLimitedError{
		Provider: "agent:claude/haiku",
		Until:    now.Add(time.Hour),
		Cause:    errors.New("limit reached"),
	})
	c3.obsMu.Lock()
	_, heldOther := c3.poolRoutePausedLocked(FactoryProviderPoolRoute{Model: "agent:claude/opus"}, now)
	_, heldSame := c3.poolRoutePausedLocked(FactoryProviderPoolRoute{Model: "agent:claude/haiku"}, now)
	c3.obsMu.Unlock()
	if heldOther {
		t.Error("a Claude Agent model pause now holds another model")
	}
	if !heldSame {
		t.Error("a Claude Agent model pause no longer holds its own model")
	}
}
