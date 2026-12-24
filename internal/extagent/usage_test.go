package extagent_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
)

// reports collects every TurnReport an engine hands its reporter.
type reports struct {
	mu   sync.Mutex
	seen []extagent.TurnReport
}

func (r *reports) collect(report extagent.TurnReport) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, report)
}

func (r *reports) all() []extagent.TurnReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]extagent.TurnReport(nil), r.seen...)
}

// TestATurnReportsItsTokens: the usage object's cached tokens are counted in
// the prompt, as Marshal's own turns count them.
func TestATurnReportsItsTokens(t *testing.T) {
	var got reports
	f := newFixtureWith(t, func(deps *extagent.Deps) { deps.Report = got.collect })
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.SetUsage(map[string]any{
			"inputTokens":       100,
			"outputTokens":      20,
			"cachedReadTokens":  40,
			"cachedWriteTokens": 10,
		})
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("hello"); err != nil {
		t.Fatal(err)
	}
	seen := got.all()
	if len(seen) != 1 {
		t.Fatalf("reported %d turns, want 1", len(seen))
	}
	r := seen[0]
	if !r.Known {
		t.Fatal("the turn's counts were not known")
	}
	if r.PromptTokens != 150 || r.CompletionTokens != 20 || r.CacheReadTokens != 40 || r.CacheWriteTokens != 10 {
		t.Fatalf("counts = prompt %d completion %d cacheRead %d cacheWrite %d, want 150/20/40/10",
			r.PromptTokens, r.CompletionTokens, r.CacheReadTokens, r.CacheWriteTokens)
	}
	if r.Outcome != "answered" {
		t.Fatalf("outcome = %q, want answered", r.Outcome)
	}
}

// TestATurnWithSubagentsReportsTheirTokens: the model_usage rows are summed
// (they include subagents), and the model that used the most names the turn.
func TestATurnWithSubagentsReportsTheirTokens(t *testing.T) {
	var got reports
	f := newFixtureWith(t, func(deps *extagent.Deps) { deps.Report = got.collect })
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.SetModelUsage(
			map[string]any{
				"model": "claude-opus-4",
				"token_count": map[string]any{
					"inputTokens": 100, "cachedInputTokens": 50,
					"cachedWriteTokens": 10, "outputTokens": 20,
				},
			},
			map[string]any{
				"model": "claude-haiku-4",
				"token_count": map[string]any{
					"inputTokens": 200, "cachedInputTokens": 30,
					"cachedWriteTokens": 5, "outputTokens": 15,
				},
			},
		)
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("hello"); err != nil {
		t.Fatal(err)
	}
	seen := got.all()
	if len(seen) != 1 {
		t.Fatalf("reported %d turns, want 1", len(seen))
	}
	r := seen[0]
	if r.Model != "claude-haiku-4" {
		t.Fatalf("model = %q, want the model that used the most tokens", r.Model)
	}
	if r.PromptTokens != 395 || r.CompletionTokens != 35 || r.CacheReadTokens != 80 || r.CacheWriteTokens != 15 {
		t.Fatalf("counts = prompt %d completion %d cacheRead %d cacheWrite %d, want 395/35/80/15",
			r.PromptTokens, r.CompletionTokens, r.CacheReadTokens, r.CacheWriteTokens)
	}
	if !r.Known {
		t.Fatal("the turn's counts were not known")
	}
}

// TestATurnWithNoCountsSaysSo: an agent that reported no tokens is counted as
// a turn whose usage is unknown, never as free.
func TestATurnWithNoCountsSaysSo(t *testing.T) {
	var got reports
	f := newFixtureWith(t, func(deps *extagent.Deps) { deps.Report = got.collect })
	f.agent.Options = []extagenttest.Option{{
		ID: "model", Category: "model", Current: "opus",
		Values: []extagenttest.OptionValue{{Value: "opus", Name: "Opus"}},
	}}
	if err := f.run("hello"); err != nil {
		t.Fatal(err)
	}
	seen := got.all()
	if len(seen) != 1 {
		t.Fatalf("reported %d turns, want 1", len(seen))
	}
	r := seen[0]
	if r.Known {
		t.Fatal("a turn with no counts was reported as known")
	}
	if r.PromptTokens != 0 || r.CompletionTokens != 0 {
		t.Fatalf("counts = %d/%d, want zero", r.PromptTokens, r.CompletionTokens)
	}
	if r.Model != "Opus" {
		t.Fatalf("model = %q, want the session's model option", r.Model)
	}
	if r.Outcome != "answered" {
		t.Fatalf("outcome = %q, want answered", r.Outcome)
	}
}

// TestACancelledTurnReportsOnce: a turn the person cancelled still reports
// once, with the usage the agent answered the cancel with.
func TestACancelledTurnReportsOnce(t *testing.T) {
	var got reports
	f := newFixtureWith(t, func(deps *extagent.Deps) { deps.Report = got.collect })
	started := make(chan struct{})
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.SetUsage(map[string]any{"inputTokens": 7, "outputTokens": 3})
		close(started)
		<-turn.Cancelled()
		return "cancelled", nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := f.runAsync(ctx, "wait")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}
	cancel()
	_ = f.waitTurn(t, done)

	seen := got.all()
	if len(seen) != 1 {
		t.Fatalf("reported %d turns, want 1", len(seen))
	}
	r := seen[0]
	if r.Outcome != "cancelled" {
		t.Fatalf("outcome = %q, want cancelled", r.Outcome)
	}
	if !r.Known || r.PromptTokens != 7 || r.CompletionTokens != 3 {
		t.Fatalf("counts = %v prompt %d completion %d, want the answer's usage",
			r.Known, r.PromptTokens, r.CompletionTokens)
	}
}

// TestARefusedTurnReportsNothing: a turn refused before its prompt was sent
// has no usage to report.
func TestARefusedTurnReportsNothing(t *testing.T) {
	var got reports
	f := newFixtureWith(t, func(deps *extagent.Deps) { deps.Report = got.collect })
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.AskMode = "ask" })
	f.ask(t)
	if err := f.run("hello"); err == nil {
		t.Fatal("a mode the agent does not offer was accepted")
	}
	if seen := got.all(); len(seen) != 0 {
		t.Fatalf("a refused turn reported %+v", seen)
	}
}
