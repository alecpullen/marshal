package bridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestFactoryUsageAttribution pins the bridge and ledger seam: a dispatched
// worker turn carries trusted driver metadata on session/prompt while a
// manual prompt carries none, a synthesis dispatch carries the synthesis phase
// and its measured usage is ledgered once, the ledger keeps attribution and
// dedupes delayed and replayed rows, and an old journal row stays readable and
// unattributed.
func TestFactoryUsageAttribution(t *testing.T) {
	ctx := ctlContext(t)

	t.Run("dispatch carries trusted metadata and manual prompts carry none", func(t *testing.T) {
		tr := &captureTransport{results: map[string]json.RawMessage{
			"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`),
			"session/stack":  json.RawMessage(`{"nodes":[]}`),
		}}
		c := &Child{Transport: tr}
		r := NewRegistry(c)
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Stop)
		r.track("s1", AgentPath(t.TempDir()))

		driver := &UsageDriver{ItemID: "item-1", ApprovalRevision: 2, EffectID: "effect-1", Phase: UsagePhaseImplement}
		h, err := r.StartPromptAttributed(ctx, "s1", "dispatched", driver)
		if err != nil {
			t.Fatalf("StartPromptAttributed: %v", err)
		}
		if _, err := h.Wait(ctx); err != nil {
			t.Fatalf("dispatched turn: %v", err)
		}
		params := tr.promptParams(t)
		var got struct {
			Driver *UsageDriver `json:"driver"`
		}
		if err := json.Unmarshal([]byte(params), &got); err != nil {
			t.Fatalf("decode session/prompt params: %v", err)
		}
		if got.Driver == nil || *got.Driver != *driver {
			t.Fatalf("session/prompt driver = %+v, want %+v", got.Driver, driver)
		}

		// A manual turn sends no driver metadata at all, so it cannot be
		// charged to an effect by the agent.
		h, err = r.StartPrompt(ctx, "s1", "manual")
		if err != nil {
			t.Fatalf("StartPrompt: %v", err)
		}
		if _, err := h.Wait(ctx); err != nil {
			t.Fatalf("manual turn: %v", err)
		}
		params = tr.lastPromptParams(t)
		if strings.Contains(params, `"driver"`) {
			t.Fatalf("manual prompt carried driver metadata: %s", params)
		}
	})

	t.Run("continuation and replacement worker dispatch keep the effect identity", func(t *testing.T) {
		// A continuation is a second turn of the same effect: it carries the
		// effect's identity and phase on the wire.
		fx := newTurnFixture(t, "attribution-continuation")
		worker := fx.worker
		d := &FactoryDelegatedTurn{
			EffectID: "op1", WorkerID: worker.AgentID, SessionID: worker.SessionID,
			ParentTurnID: "turn:1", ContinuationID: "cont-1", State: factoryDelegatedDispatched,
		}
		fx.item.Approvals = []FactoryApproval{{Revision: 3, Plan: "plan", Spec: "spec"}}
		fx.item.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", ApprovalRevision: 3, Worker: &worker, Delegated: d}}
		fx.liveTurn(t,
			synthTurnStack(t, "turn:1", "do the work", nil, ""),
			synthTurnStack(t, "turn:2", "Continuation ID: cont-1", nil, "done"))
		fx.tr.results["session/status"] = delegatedStatus(t, true)
		effect := FactoryEffect{ID: "op1", Kind: "implement", ApprovalRevision: 3, Worker: &worker, Delegated: d}
		if _, err := fx.workers().Continue(ctx, fx.item, effect); err != nil {
			t.Fatalf("Continue: %v", err)
		}
		var continuation struct {
			Driver *UsageDriver `json:"driver"`
		}
		if err := json.Unmarshal([]byte(fx.tr.promptParams(t)), &continuation); err != nil {
			t.Fatalf("decode continuation session/prompt params: %v", err)
		}
		wantContinuation := UsageDriver{ItemID: fx.item.ID, ApprovalRevision: 3, EffectID: "op1", Phase: UsagePhaseImplement}
		if continuation.Driver == nil || *continuation.Driver != wantContinuation {
			t.Fatalf("continuation driver = %+v, want %+v", continuation.Driver, wantContinuation)
		}

		// A replacement worker is dispatched through the same path with the same
		// effect identity.
		dw := newDelegatedWorkers(t, "i1", "s1", "s2")
		dw.item.Approvals = []FactoryApproval{{Revision: 4, Plan: "plan", Spec: "spec"}}
		dw.script(t, 1,
			delegatedTurnStack(t, "turn:1", nil, ""),
			delegatedTurnStack(t, "turn:2", nil, delegatedReport("op1")),
			delegatedStatus(t, true))
		replacement := dw.effect(1, "op1")
		replacement.ApprovalRevision = 4
		if _, err := newFactoryWorkers(dw.fleet).Execute(ctx, dw.item, replacement); err != nil {
			t.Fatalf("replacement Execute: %v", err)
		}
		var replaced struct {
			Driver *UsageDriver `json:"driver"`
		}
		if err := json.Unmarshal([]byte(dw.transports[1].promptParams(t)), &replaced); err != nil {
			t.Fatalf("decode replacement session/prompt params: %v", err)
		}
		wantReplacement := UsageDriver{ItemID: "i1", ApprovalRevision: 4, EffectID: "op1", Phase: UsagePhaseImplement}
		if replaced.Driver == nil || *replaced.Driver != wantReplacement {
			t.Fatalf("replacement driver = %+v, want %+v", replaced.Driver, wantReplacement)
		}
	})

	t.Run("synthesis carries the synthesis driver and ledgers its usage once", func(t *testing.T) {
		f, now := usageFleet(t)
		w := newFactoryWorkers(f)
		item := FactoryItem{ID: "item-1", Title: "Item one", Approvals: []FactoryApproval{{Revision: 2}}}
		effect := FactoryEffect{ID: "effect-1", Kind: "implement", ApprovalRevision: 2}
		worker := FactoryWorker{AgentID: "agent-1", SessionID: "s1", Role: "implementer"}
		var seen factorySynthRequest
		w.synthesize = func(_ context.Context, req factorySynthRequest) (factorySynthResponse, error) {
			seen = req
			return factorySynthResponse{
				Outcome: "complete", Summary: "implemented",
				Narration: &factorySynthNarration{Issue: "issue", Approach: "approach", Verification: "verified"},
				Model:     "ollama/gpt-4o",
				Usage: &factorySynthUsage{
					UsageID: "syn-1", Requests: 1, RequestsKnown: true,
					PromptTokens: 1000, CompletionTokens: 200, CostMicroUSD: 1500, Priced: true,
				},
			}, nil
		}
		turn := factoryTurnOutput{FinalMessage: "Done."}
		if _, err := w.synthesizeReport(ctx, item, effect, worker, turn); err != nil {
			t.Fatalf("synthesizeReport: %v", err)
		}
		if seen.Driver == nil || seen.Driver.ItemID != "item-1" || seen.Driver.ApprovalRevision != 2 ||
			seen.Driver.EffectID != "effect-1" || seen.Driver.Phase != UsagePhaseSynthesis {
			t.Fatalf("synthesis driver = %+v, want item/approval/effect/synthesis", seen.Driver)
		}
		// Recording the same result again (or a delayed replay) counts once.
		if _, err := w.synthesizeReport(ctx, item, effect, worker, turn); err != nil {
			t.Fatalf("second synthesizeReport: %v", err)
		}
		rows, err := f.usage.Range(now.Add(-time.Hour), now.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Fatalf("ledger rows = %d, want 1 (deduped by durable usage id): %+v", len(rows), rows)
		}
		row := rows[0]
		if row.ItemID != "item-1" || row.ApprovalRevision != 2 || row.EffectID != "effect-1" || row.Phase != UsagePhaseSynthesis {
			t.Fatalf("synthesis ledger attribution = %+v", row)
		}
		if row.Requests != 1 || !row.RequestsKnown || !row.Priced || row.CostMicroUSD != 1500 {
			t.Fatalf("synthesis ledger coverage = %+v", row)
		}
		if row.Model != "gpt-4o" || row.Provider != "ollama" {
			t.Fatalf("synthesis ledger model = %q/%q, want ollama/gpt-4o", row.Provider, row.Model)
		}
	})

	t.Run("ledger preserves attribution, dedupes restart replay and reads old journals", func(t *testing.T) {
		now := time.Now().UTC().Truncate(time.Minute)
		stateDir := t.TempDir()
		u := NewUsageLog(stateDir)
		driverRows := []UsageRow{
			{
				ID: 1, StartedAt: now.UnixMilli(), DurationMs: 1000, Role: "implementer",
				Provider: "p", Model: "m", PromptTokens: 10, CompletionTokens: 5, CostMicroUSD: 1500,
				AgentID: "a1", Project: "/p", Origin: OriginUI,
				ItemID: "item-1", ApprovalRevision: 2, EffectID: "effect-1", Phase: UsagePhaseImplement,
				Outcome: "answered", Requests: 2, RequestsKnown: true, Priced: true,
			},
			// The parent's child: same attribution, distinct durable row id.
			{
				ID: 2, StartedAt: now.UnixMilli(), DurationMs: 500, Role: "implementer",
				Provider: "p", Model: "m", PromptTokens: 4, CompletionTokens: 2, CostMicroUSD: 400,
				AgentID: "a1", Project: "/p", Origin: OriginUI,
				ItemID: "item-1", ApprovalRevision: 2, EffectID: "effect-1", Phase: UsagePhaseImplement,
				Outcome: "cancelled", Requests: 1, RequestsKnown: true, UsageGaps: 1, Priced: true,
			},
			// A manual turn on the same worker: no attribution at all.
			{
				ID: 3, StartedAt: now.UnixMilli(), DurationMs: 200, Role: "implementer",
				Provider: "p", Model: "m", PromptTokens: 3, CompletionTokens: 1, CostMicroUSD: 100,
				AgentID: "a1", Project: "/p", Origin: OriginUI,
				Outcome: "answered", Requests: 1, RequestsKnown: true, Priced: true,
			},
		}
		fresh, err := u.Append(driverRows)
		if err != nil || len(fresh) != 3 {
			t.Fatalf("first append = %d rows, %v", len(fresh), err)
		}
		// Delayed telemetry resending the same rows counts nothing twice.
		if fresh, err := u.Append(driverRows); err != nil || len(fresh) != 0 {
			t.Fatalf("delayed replay = %d rows, %v", len(fresh), err)
		}
		// A restarted bridge warms its dedup set from the journal and still
		// counts the replayed rows once.
		if fresh, err := NewUsageLog(stateDir).Append(driverRows); err != nil || len(fresh) != 0 {
			t.Fatalf("restart replay = %d rows, %v", len(fresh), err)
		}
		rows, _ := u.Range(now.Add(-time.Hour), now.Add(time.Hour))
		if len(rows) != 3 {
			t.Fatalf("ledger holds %d rows, want 3", len(rows))
		}
		byID := map[int64]UsageRow{}
		for _, r := range rows {
			byID[r.ID] = r
		}
		if got := byID[1]; got.ItemID != "item-1" || got.Phase != UsagePhaseImplement || got.Requests != 2 || !got.RequestsKnown || !got.Priced {
			t.Fatalf("attributed row = %+v", got)
		}
		if got := byID[2]; got.ItemID != "item-1" || got.Outcome != "cancelled" || !got.RequestsKnown || got.UsageGaps != 1 {
			t.Fatalf("child row = %+v", got)
		}
		if got := byID[3]; got.ItemID != "" || got.EffectID != "" || got.Phase != "" {
			t.Fatalf("manual turn was attributed: %+v", got)
		}

		// An old journal file written before attribution and coverage existed
		// reads back with zero values and its whole-cent cost intact.
		oldDir := t.TempDir()
		oldDirPath := filepath.Join(oldDir, "usage")
		if err := os.MkdirAll(oldDirPath, 0o700); err != nil {
			t.Fatal(err)
		}
		oldLine := `{"id":9,"startedAt":` + jsonInt(now.UnixMilli()) + `,"durationMs":10,"role":"general","provider":"p","model":"m","promptTokens":1,"completionTokens":1,"reasoningTokens":0,"cacheReadTokens":0,"cacheWriteTokens":0,"costUsd":0.5,"costMicroUsd":0,"agentId":"old","project":"/old","origin":"ui"}` + "\n"
		if err := os.WriteFile(filepath.Join(oldDirPath, usageFileName(now)), []byte(oldLine), 0o600); err != nil {
			t.Fatal(err)
		}
		oldRows, err := NewUsageLog(oldDir).Range(now.Add(-time.Hour), now.Add(time.Hour))
		if err != nil || len(oldRows) != 1 {
			t.Fatalf("old journal rows = %+v, err %v", oldRows, err)
		}
		old := oldRows[0]
		if old.ItemID != "" || old.Phase != "" || old.RequestsKnown || old.Priced || old.key() != "old:9" {
			t.Fatalf("old journal row read wrong: %+v", old)
		}
		if old.micro() != 500_000 {
			t.Fatalf("old journal cost = %d micro, want 500000 from CostUSD", old.micro())
		}
	})
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// promptParams returns the newest session/prompt frame's params.
func (t *captureTransport) promptParams(tb testing.TB) string {
	tb.Helper()
	t.mu.Lock()
	defer t.mu.Unlock()
	for i := len(t.seen) - 1; i >= 0; i-- {
		if t.seen[i].method == "session/prompt" {
			return t.seen[i].params
		}
	}
	tb.Fatal("no session/prompt frame was sent")
	return ""
}

func (t *captureTransport) lastPromptParams(tb testing.TB) string { return t.promptParams(tb) }
