package session

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
)

func preflightTestState() *State {
	return New(config.Default(), "/repo", time.Unix(100, 0), Persistence{})
}

// TestPreflightCollectorBoundsSamplesKeepsAggregates pins the two halves of the
// collector's contract: detail is a bounded ring, while the aggregates stay
// complete for the session. A reader who sees Dropped must still be able to
// trust the per-phase totals.
func TestPreflightCollectorBoundsSamplesKeepsAggregates(t *testing.T) {
	s := preflightTestState()
	total := maxPreflightSamples + 3
	var wantTotal int64
	for i := 1; i <= total; i++ {
		s.RecordPreflightTiming(int64(i), []PhaseTiming{{Name: "route", DurationMs: int64(i)}})
		wantTotal += int64(i)
	}

	stats, samples := s.PreflightDiagnostics()
	if stats.Turns != total {
		t.Errorf("Turns = %d, want %d", stats.Turns, total)
	}
	if stats.Dropped != total-maxPreflightSamples {
		t.Errorf("Dropped = %d, want %d", stats.Dropped, total-maxPreflightSamples)
	}
	if len(samples) != maxPreflightSamples {
		t.Fatalf("retained samples = %d, want %d", len(samples), maxPreflightSamples)
	}
	if samples[0].Turn != total-maxPreflightSamples+1 {
		t.Errorf("oldest retained turn = %d, want %d", samples[0].Turn, total-maxPreflightSamples+1)
	}
	if samples[len(samples)-1].Turn != total {
		t.Errorf("newest retained turn = %d, want %d", samples[len(samples)-1].Turn, total)
	}
	if len(stats.Phases) != 1 {
		t.Fatalf("phases = %v, want one", stats.Phases)
	}
	agg := stats.Phases[0]
	if agg.Phase != "route" || agg.Count != total || agg.TotalMs != wantTotal {
		t.Errorf("aggregate = %+v, want phase route count %d total %d", agg, total, wantTotal)
	}
	if agg.MaxMs != int64(total) || agg.MaxTurn != total {
		t.Errorf("max = %d@%d, want %d@%d", agg.MaxMs, agg.MaxTurn, total, total)
	}
}

// TestPreflightAggregateSurvivesEviction proves MaxTurn stays traceable after
// the sample that produced it has been dropped from the ring.
func TestPreflightAggregateSurvivesEviction(t *testing.T) {
	s := preflightTestState()
	s.RecordPreflightTiming(999, []PhaseTiming{{Name: "snapshot", DurationMs: 999}})
	for i := 0; i < maxPreflightSamples; i++ {
		s.RecordPreflightTiming(1, []PhaseTiming{{Name: "snapshot", DurationMs: 1}})
	}

	stats, samples := s.PreflightDiagnostics()
	if stats.Dropped != 1 {
		t.Fatalf("Dropped = %d, want 1", stats.Dropped)
	}
	if samples[0].Turn != 2 {
		t.Fatalf("oldest retained turn = %d, want 2", samples[0].Turn)
	}
	if len(stats.Phases) != 1 {
		t.Fatalf("phases = %v, want one", stats.Phases)
	}
	if got := stats.Phases[0]; got.MaxMs != 999 || got.MaxTurn != 1 {
		t.Errorf("max = %d@%d, want 999@1", got.MaxMs, got.MaxTurn)
	}
}

// TestPreflightCollectorClampsAndCopies covers the input guards and the copy
// contract: a caller mutating what it read must not reach session state.
func TestPreflightCollectorClampsAndCopies(t *testing.T) {
	s := preflightTestState()
	longName := strings.Repeat("x", maxPhaseNameLen*2)
	s.RecordPreflightTiming(-5, []PhaseTiming{
		{Name: "   ", DurationMs: 5},
		{Name: "route", DurationMs: -3},
		{Name: longName, DurationMs: 2},
	})

	stats, samples := s.PreflightDiagnostics()
	if len(samples) != 1 {
		t.Fatalf("samples = %d, want 1", len(samples))
	}
	if samples[0].PromptReadyMs != 0 {
		t.Errorf("PromptReadyMs = %d, want clamped 0", samples[0].PromptReadyMs)
	}
	if len(samples[0].Phases) != 2 {
		t.Fatalf("phases = %+v, want 2", samples[0].Phases)
	}
	if got := samples[0].Phases[0]; got.Name != "route" || got.DurationMs != 0 {
		t.Errorf("first phase = %+v, want route at clamped 0", got)
	}
	if got := samples[0].Phases[1].Name; len(got) != maxPhaseNameLen {
		t.Errorf("long phase name length = %d, want %d", len(got), maxPhaseNameLen)
	}
	if len(stats.Phases) != 2 || stats.Phases[0].Phase != "route" {
		t.Fatalf("aggregates = %+v, want route first", stats.Phases)
	}

	samples[0].Phases[0].DurationMs = 99
	samples[0].PromptReadyMs = 99
	_, again := s.PreflightDiagnostics()
	if again[0].PromptReadyMs != 0 || again[0].Phases[0].DurationMs != 0 {
		t.Errorf("mutating a snapshot changed session state: %+v", again[0])
	}
}

// TestOffPathCollectorBoundsSamplesKeepsAggregates holds the off-path collector
// to the preflight collector's two halves: detail is a bounded ring, while the
// per-name aggregates stay complete. A reader who sees the detail truncated must
// still be able to trust the totals.
func TestOffPathCollectorBoundsSamplesKeepsAggregates(t *testing.T) {
	s := preflightTestState()
	total := maxPreflightSamples + 3
	var wantTotal int64
	for i := 1; i <= total; i++ {
		// One preflight per turn is what gives the off-path sample its turn:
		// the turn joins its off-path work before RunTask returns.
		s.RecordPreflightTiming(int64(i), nil)
		s.RecordOffPathTiming("title", int64(i), "applied")
		wantTotal += int64(i)
	}

	aggs, samples := s.OffPathDiagnostics()
	if len(samples) != maxPreflightSamples {
		t.Fatalf("retained samples = %d, want %d", len(samples), maxPreflightSamples)
	}
	if samples[0].Turn != total-maxPreflightSamples+1 {
		t.Errorf("oldest retained turn = %d, want %d", samples[0].Turn, total-maxPreflightSamples+1)
	}
	if last := samples[len(samples)-1]; last.Turn != total || last.DurationMs != int64(total) || last.Outcome != "applied" {
		t.Errorf("newest retained sample = %+v, want turn %d at %dms applied", last, total, total)
	}
	if len(aggs) != 1 {
		t.Fatalf("aggregates = %+v, want one", aggs)
	}
	agg := aggs[0]
	if agg.Name != "title" || agg.Count != total || agg.TotalMs != wantTotal {
		t.Errorf("aggregate = %+v, want title count %d total %d", agg, total, wantTotal)
	}
	if agg.MaxMs != int64(total) || agg.MaxTurn != total {
		t.Errorf("max = %d@%d, want %d@%d", agg.MaxMs, agg.MaxTurn, total, total)
	}
	if got := agg.Outcomes["applied"]; got != total {
		t.Errorf("applied count = %d, want %d", got, total)
	}
}

// TestOffPathCollectorClampsAndCopies covers the input guards and the copy
// contract: names and outcomes are length-capped, a nameless sample is dropped
// rather than written, negative durations clamp to zero, and a caller mutating
// what it read cannot reach session state.
func TestOffPathCollectorClampsAndCopies(t *testing.T) {
	s := preflightTestState()
	long := strings.Repeat("n", maxPhaseNameLen*2)
	longOutcome := strings.Repeat("o", maxPhaseNameLen*2)
	s.RecordPreflightTiming(10, nil)
	s.RecordOffPathTiming("   ", 5, "applied")
	s.RecordOffPathTiming(long, -4, longOutcome)

	aggs, samples := s.OffPathDiagnostics()
	if len(samples) != 1 {
		t.Fatalf("samples = %+v, want only the named sample", samples)
	}
	got := samples[0]
	if len(got.Name) != maxPhaseNameLen {
		t.Errorf("name length = %d, want %d", len(got.Name), maxPhaseNameLen)
	}
	if len(got.Outcome) != maxPhaseNameLen {
		t.Errorf("outcome length = %d, want %d", len(got.Outcome), maxPhaseNameLen)
	}
	if got.DurationMs != 0 {
		t.Errorf("DurationMs = %d, want clamped 0", got.DurationMs)
	}
	if got.Turn != 1 {
		t.Errorf("Turn = %d, want 1", got.Turn)
	}
	if len(aggs) != 1 || aggs[0].Name != got.Name || aggs[0].Outcomes[got.Outcome] != 1 {
		t.Fatalf("aggregates = %+v, want one for the truncated name", aggs)
	}

	aggs[0].Outcomes[got.Outcome] = 99
	aggs[0].Count = 99
	samples[0].DurationMs = 99
	againAggs, againSamples := s.OffPathDiagnostics()
	if againAggs[0].Count != 1 || againAggs[0].Outcomes[got.Outcome] != 1 {
		t.Errorf("mutating an aggregate snapshot changed session state: %+v", againAggs[0])
	}
	if againSamples[0].DurationMs != 0 {
		t.Errorf("mutating a sample snapshot changed session state: %+v", againSamples[0])
	}
}

// TestOffPathDiagnosticsOrderedByName keeps the report's shape stable: map
// iteration order must not leak into the aggregates a reader groups by name.
func TestOffPathDiagnosticsOrderedByName(t *testing.T) {
	s := preflightTestState()
	for _, name := range []string{"snapshot", "title", "classify"} {
		s.RecordOffPathTiming(name, 1, "applied")
	}

	aggs, _ := s.OffPathDiagnostics()
	got := make([]string, 0, len(aggs))
	for _, agg := range aggs {
		got = append(got, agg.Name)
	}
	want := []string{"classify", "snapshot", "title"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("aggregate order = %v, want %v", got, want)
	}
}

// TestOffPathCollectorNilReceiver: recording is best effort by contract, so a
// nil state must tolerate it exactly as the preflight collector does.
func TestOffPathCollectorNilReceiver(t *testing.T) {
	var s *State
	s.RecordOffPathTiming("title", 5, "applied")
	aggs, samples := s.OffPathDiagnostics()
	if aggs != nil || samples != nil {
		t.Fatalf("nil state diagnostics = %+v, %+v, want nil", aggs, samples)
	}
}
