package bridge

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// factoryUsageRoute builds the factory routes over a journal, a fleet with an
// isolated usage ledger and a pinned clock, so a test's windows and row times
// are exact.
func factoryUsageRoute(t *testing.T) (*FactoryStore, *Server, *Fleet, time.Time) {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	fleet.usage = NewUsageLog(t.TempDir())
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	fleet.clock = func() time.Time { return now }
	controller := NewFactoryController(store, nil, fleet.clock)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, controller, fleet))
	return store, srv, fleet, now
}

func factoryUsageGet(t *testing.T, srv *Server, path string) contract.FactoryItemUsage {
	t.Helper()
	resp := doReq(t, srv, http.MethodGet, path, nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("usage route %s answered %d %s", path, resp.Code, resp.Body.String())
	}
	var out contract.FactoryItemUsage
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode usage: %v\n%s", err, resp.Body.String())
	}
	return out
}

func factoryUsagePhase(t *testing.T, u contract.FactoryItemUsage, phase string) contract.FactoryUsagePhase {
	t.Helper()
	for _, p := range u.Phases {
		if p.Phase == phase {
			return p
		}
	}
	t.Fatalf("phase %q absent from %+v", phase, u.Phases)
	return contract.FactoryUsagePhase{}
}

func factoryUsageOutcome(t *testing.T, outcomes []contract.FactoryUsageOutcome, name string) contract.FactoryUsageTotals {
	t.Helper()
	for _, o := range outcomes {
		if o.Outcome == name {
			return o.Totals
		}
	}
	t.Fatalf("outcome %q absent from %+v", name, outcomes)
	return contract.FactoryUsageTotals{}
}

// usageApprovals builds a valid approval sequence of n revisions from the
// item's draft, so a fixture item's stored approvals pass the journal's
// validation.
func usageApprovals(draft FactoryCreate, n int) []FactoryApproval {
	out := make([]FactoryApproval, 0, n)
	for rev := 1; rev <= n; rev++ {
		out = append(out, FactoryApproval{
			Revision: uint64(rev),
			Plan:     draft.Plan,
			Spec:     draft.Spec,
			PlanHash: factoryApprovalHash(draft.Plan, draft.Spec, draft.EditSnapshot),
			Config:   draft.Config,
		})
	}
	return out
}

// TestFactoryUsageReport pins the item usage read and the project/window
// projection: measured and unpriced rows stay distinct, cache tokens are
// counted once, partial coverage and stale approval revisions stay visible,
// legacy/manual rows are never charged to an effect, stopped and exhausted
// items are included, the window and page are bounded and paginated, late rows
// deduplicate by durable identity, and an old journal row still reads.
func TestFactoryUsageReport(t *testing.T) {
	t.Run("measured, unpriced, partial, stale and legacy rows by phase and outcome", func(t *testing.T) {
		store, srv, fleet, now := factoryUsageRoute(t)
		item := statusItem(t, store, "usage-measured", func(dst *FactoryItem) error {
			dst.Title = "Usage item"
			dst.State = "checking"
			dst.ProjectRoot = "/proj/a"
			dst.Approvals = usageApprovals(dst.Draft, 2)
			dst.Workers = []FactoryWorker{
				{AgentID: "agent-impl", SessionID: "s-impl", Role: "implementer", SpawnEffectID: "spawn-1"},
				{AgentID: "agent-rev", SessionID: "s-rev", Role: "reviewer", SpawnEffectID: "spawn-2"},
			}
			dst.Effects = []FactoryEffect{
				{ID: "effect-impl", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 2, CreatedAt: now.Add(-2 * time.Hour)},
				{ID: "effect-publish", Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 2, CreatedAt: now.Add(-time.Hour)},
			}
			dst.Rounds = []FactoryRound{{
				Number: 1, ApprovalRevision: 2, StartedAt: now.Add(-40 * time.Minute), FinishedAt: now.Add(-20 * time.Minute),
				PrePush: &FactoryPrePush{DurationMillis: 1200, Passed: false},
			}}
			dst.History = []FactoryEvent{
				{At: now.Add(-110 * time.Minute), Kind: "effect_completed", EffectID: "effect-impl"},
				{At: now.Add(-50 * time.Minute), Kind: "effect_completed", EffectID: "effect-publish"},
				{At: now.Add(-50 * time.Minute), Kind: "checks_started"},
				{At: now.Add(-30 * time.Minute), Kind: "requested_repair"},
				{At: now.Add(-25 * time.Minute), Kind: "prepush_failed", EffectID: "effect-publish"},
				{At: now.Add(-25 * time.Minute), Kind: "prepush_failed", EffectID: "effect-publish"},
			}
			return nil
		})
		rows := []UsageRow{
			{
				ID: 1, AgentID: "agent-impl", StartedAt: now.Add(-2 * time.Hour).UnixMilli(), DurationMs: 1000,
				Role: "implementer", Provider: "p", Model: "gpt-4o",
				PromptTokens: 1000, CompletionTokens: 200, ReasoningTokens: 50, CacheReadTokens: 400, CacheWriteTokens: 100,
				CostMicroUSD: 1500, Priced: true, Requests: 3, RequestsKnown: true, Outcome: "answered",
				ItemID: item.ID, ApprovalRevision: 2, EffectID: "effect-impl", Phase: UsagePhaseImplement,
				Project: "/proj/a", Origin: "factory",
			},
			{
				ID: 2, AgentID: "agent-rev", StartedAt: now.Add(-time.Hour).UnixMilli(), DurationMs: 500,
				Role: "reviewer", Provider: "p", Model: "unpriced-model",
				PromptTokens: 100, CompletionTokens: 10, CostMicroUSD: 0, Priced: false,
				Requests: 2, RequestsKnown: true, UsageGaps: 1, Outcome: "failed",
				ItemID: item.ID, ApprovalRevision: 2, EffectID: "effect-rev", Phase: UsagePhaseReview,
				Project: "/proj/a", Origin: "factory",
			},
			{
				ID: 3, AgentID: "agent-impl", StartedAt: now.Add(-30 * time.Minute).UnixMilli(), DurationMs: 300,
				Role: "implementer", Provider: "p", Model: "gpt-4o",
				PromptTokens: 10, CompletionTokens: 5, CostMicroUSD: 500, Priced: true,
				Requests: 1, RequestsKnown: true, Outcome: "answered",
				ItemID: item.ID, ApprovalRevision: 1, EffectID: "effect-old", Phase: UsagePhaseImplement,
				Project: "/proj/a", Origin: "factory",
			},
			{
				// An older agent's row at a manual turn: no driver, no request
				// count, no priced flag, whole-cent CostUSD only.
				ID: 4, AgentID: "agent-impl", StartedAt: now.Add(-15 * time.Minute).UnixMilli(), DurationMs: 200,
				Role: "implementer", Provider: "p", Model: "m",
				PromptTokens: 50, CompletionTokens: 10, CostUSD: 0.25, Outcome: "answered",
				Project: "/proj/a", Origin: "ui",
			},
			{
				RowKey: "synthesis:u1", AgentID: "agent-impl", StartedAt: now.Add(-50 * time.Minute).UnixMilli(),
				Role: "implementer", Provider: "ollama", Model: "gpt-4o",
				PromptTokens: 100, CompletionTokens: 20, CostMicroUSD: 250, Priced: true,
				Requests: 1, RequestsKnown: true, Outcome: "synthesized",
				ItemID: item.ID, ApprovalRevision: 2, EffectID: "effect-impl", Phase: UsagePhaseSynthesis,
				Project: "/proj/a", Origin: "factory",
			},
		}
		if fresh, err := fleet.usage.Append(rows); err != nil || len(fresh) != len(rows) {
			t.Fatalf("append usage = %d rows, %v", len(fresh), err)
		}

		u := factoryUsageGet(t, srv, "/api/factory/items/"+url.PathEscape(item.ID)+"/usage")
		if u.ItemID != item.ID || u.Title != "Usage item" || u.State != "checking" || u.ApprovalRevision != 2 {
			t.Fatalf("identity = %+v", u)
		}
		wantTotals := contract.FactoryUsageTotals{
			Turns: 4, SynthesisCalls: 1, Requests: 7, RequestsPartial: true,
			PromptTokens: 1260, CompletionTokens: 245, ReasoningTokens: 50,
			CacheReadTokens: 400, CacheWriteTokens: 100, TokensPartial: true,
			CostMicroUSD: 252250, UnpricedTurns: 1, DurationMs: 2000,
		}
		if u.Totals != wantTotals {
			t.Fatalf("totals = %+v\nwant     %+v", u.Totals, wantTotals)
		}
		wantGaps := contract.FactoryUsageGaps{
			UnattributedTurns: 1, UnknownRequestTurns: 1, MissingUsageRequests: 1, UnpricedTurns: 1, StaleTurns: 1,
		}
		if u.Gaps != wantGaps {
			t.Fatalf("gaps = %+v\nwant     %+v", u.Gaps, wantGaps)
		}

		// Phase order is canonical: implementation, review, synthesis, then the
		// unattributed bucket that a manual/legacy row lands in.
		gotPhases := make([]string, 0, len(u.Phases))
		for _, p := range u.Phases {
			gotPhases = append(gotPhases, p.Phase)
		}
		wantPhases := []string{UsagePhaseImplement, UsagePhaseReview, UsagePhaseSynthesis, factoryUsagePhaseUnattributed}
		if len(gotPhases) != len(wantPhases) {
			t.Fatalf("phases = %v, want %v", gotPhases, wantPhases)
		}
		for i := range wantPhases {
			if gotPhases[i] != wantPhases[i] {
				t.Fatalf("phases = %v, want %v", gotPhases, wantPhases)
			}
		}
		implement := factoryUsagePhase(t, u, UsagePhaseImplement)
		if implement.Totals.Turns != 2 || implement.Totals.Requests != 4 || implement.Totals.CostMicroUSD != 2000 ||
			implement.Totals.CacheReadTokens != 400 || implement.Totals.CacheWriteTokens != 100 || implement.Totals.DurationMs != 1300 {
			t.Fatalf("implement phase = %+v", implement.Totals)
		}
		if answered := factoryUsageOutcome(t, implement.Outcomes, "answered"); answered.Turns != 2 || answered.CostMicroUSD != 2000 {
			t.Fatalf("implement answered outcome = %+v", answered)
		}
		review := factoryUsagePhase(t, u, UsagePhaseReview)
		if review.Totals.Turns != 1 || review.Totals.Requests != 2 || review.Totals.UnpricedTurns != 1 ||
			review.Totals.CostMicroUSD != 0 || !review.Totals.TokensPartial {
			t.Fatalf("review phase = %+v", review.Totals)
		}
		if failed := factoryUsageOutcome(t, review.Outcomes, "failed"); failed.Turns != 1 {
			t.Fatalf("review failed outcome = %+v", failed)
		}
		synth := factoryUsagePhase(t, u, UsagePhaseSynthesis)
		if synth.Totals.SynthesisCalls != 1 || synth.Totals.Turns != 0 || synth.Totals.Requests != 1 || synth.Totals.CostMicroUSD != 250 {
			t.Fatalf("synthesis phase = %+v", synth.Totals)
		}
		unattributed := factoryUsagePhase(t, u, factoryUsagePhaseUnattributed)
		if unattributed.Totals.Turns != 1 || unattributed.Totals.Requests != 0 || unattributed.Totals.RequestsPartial != true ||
			unattributed.Totals.CostMicroUSD != 250000 {
			t.Fatalf("unattributed phase = %+v", unattributed.Totals)
		}
		if answered := factoryUsageOutcome(t, unattributed.Outcomes, "answered"); answered.Turns != 1 {
			t.Fatalf("unattributed answered outcome = %+v", answered)
		}

		// Effects are charged only rows that name them: the legacy/manual row's
		// 0.25 USD stays out of every effect, while the effect-phase pairs carry
		// their own rows.
		var effectCost int64
		seenEffect := map[string]bool{}
		for _, e := range u.Effects {
			effectCost += e.Totals.CostMicroUSD
			seenEffect[e.EffectID+"/"+e.Phase] = true
			if e.EffectID == "effect-old" && e.ApprovalRevision != 1 {
				t.Fatalf("effect-old revision = %d, want 1", e.ApprovalRevision)
			}
		}
		if effectCost != 2250 {
			t.Fatalf("effects cost = %d, want 2250 (legacy/manual row not charged to an effect)", effectCost)
		}
		for _, key := range []string{
			"effect-impl/" + UsagePhaseImplement, "effect-impl/" + UsagePhaseSynthesis,
			"effect-rev/" + UsagePhaseReview, "effect-old/" + UsagePhaseImplement,
		} {
			if !seenEffect[key] {
				t.Fatalf("effect %q missing from %+v", key, u.Effects)
			}
		}

		// Journal evidence: CI wait from the timeline, pre-push duration and
		// failure, and repair causes recorded in history.
		if u.Timeline.CIWaitSeconds != 3000 {
			t.Fatalf("ciWaitSeconds = %d, want 3000", u.Timeline.CIWaitSeconds)
		}
		if u.Timeline.PrePushMillis != 1200 || u.Timeline.PrePushFailures != 1 {
			t.Fatalf("prepush timeline = %+v", u.Timeline)
		}
		if u.Timeline.Repairs != 3 || len(u.Timeline.RepairCauses) != 2 ||
			u.Timeline.RepairCauses[0] != (contract.FactoryUsageRepairCause{Kind: "prepush_failed", Count: 2}) ||
			u.Timeline.RepairCauses[1] != (contract.FactoryUsageRepairCause{Kind: "requested_repair", Count: 1}) {
			t.Fatalf("repair timeline = %+v", u.Timeline)
		}
	})

	t.Run("early failure is a known zero, not missing", func(t *testing.T) {
		store, srv, _, _ := factoryUsageRoute(t)
		item := statusItem(t, store, "usage-early", func(dst *FactoryItem) error {
			dst.State = "needs_input"
			dst.ProjectRoot = "/proj/a"
			return nil
		})
		u := factoryUsageGet(t, srv, "/api/factory/items/"+url.PathEscape(item.ID)+"/usage")
		if u.Totals != (contract.FactoryUsageTotals{}) {
			t.Fatalf("early failure totals = %+v, want known zero", u.Totals)
		}
		if u.Totals.RequestsPartial || u.Totals.TokensPartial || len(u.Phases) != 0 || len(u.Effects) != 0 {
			t.Fatalf("early failure claimed partial or phases: %+v", u)
		}
	})

	t.Run("stopped and exhausted items are included in the projection", func(t *testing.T) {
		store, srv, fleet, now := factoryUsageRoute(t)
		stopped := statusItem(t, store, "usage-stopped", func(dst *FactoryItem) error {
			dst.State = "stopped"
			dst.ProjectRoot = "/proj/a"
			dst.Approvals = usageApprovals(dst.Draft, 1)
			dst.Workers = []FactoryWorker{{AgentID: "agent-stop", Role: "implementer"}}
			return nil
		})
		exhausted := statusItem(t, store, "usage-exhausted", func(dst *FactoryItem) error {
			dst.State = "needs_input"
			dst.ProjectRoot = "/proj/a"
			dst.Approvals = usageApprovals(dst.Draft, 3)
			dst.Workers = []FactoryWorker{{AgentID: "agent-ex", Role: "reviewer"}}
			return nil
		})
		ready := statusItem(t, store, "usage-ready", func(dst *FactoryItem) error {
			dst.State = "ready"
			dst.ProjectRoot = "/proj/a"
			dst.Approvals = usageApprovals(dst.Draft, 1)
			dst.Workers = []FactoryWorker{{AgentID: "agent-ready", Role: "implementer"}}
			return nil
		})
		other := statusItem(t, store, "usage-other-project", func(dst *FactoryItem) error {
			dst.State = "checking"
			dst.ProjectRoot = "/proj/b"
			dst.Workers = []FactoryWorker{{AgentID: "agent-other", Role: "implementer"}}
			return nil
		})
		discarded := statusItem(t, store, "usage-discarded", func(dst *FactoryItem) error {
			dst.State = "discarded"
			dst.ProjectRoot = "/proj/a"
			return nil
		})
		_ = discarded
		rows := []UsageRow{
			{
				ID: 1, AgentID: "agent-stop", StartedAt: now.Add(-time.Hour).UnixMilli(), Role: "implementer",
				Provider: "p", Model: "gpt-4o", PromptTokens: 100, CompletionTokens: 20, CostMicroUSD: 1000, Priced: true,
				Requests: 2, RequestsKnown: true, Outcome: "cancelled",
				ItemID: stopped.ID, ApprovalRevision: 1, EffectID: "stop-impl", Phase: UsagePhaseImplement,
			},
			{
				ID: 2, AgentID: "agent-ex", StartedAt: now.Add(-time.Hour).UnixMilli(), Role: "reviewer",
				Provider: "p", Model: "gpt-4o", PromptTokens: 200, CompletionTokens: 40, CostMicroUSD: 2000, Priced: true,
				Requests: 1, RequestsKnown: true, Outcome: "failed",
				ItemID: exhausted.ID, ApprovalRevision: 3, EffectID: "ex-review", Phase: UsagePhaseReview,
			},
			{
				ID: 4, AgentID: "agent-ready", StartedAt: now.Add(-time.Hour).UnixMilli(), Role: "implementer",
				Provider: "p", Model: "gpt-4o", PromptTokens: 50, CompletionTokens: 10, CostMicroUSD: 400, Priced: true,
				Requests: 1, RequestsKnown: true, Outcome: "answered",
				ItemID: ready.ID, ApprovalRevision: 1, EffectID: "ready-impl", Phase: UsagePhaseImplement,
			},
			{
				ID: 3, AgentID: "agent-other", StartedAt: now.Add(-time.Hour).UnixMilli(), Role: "implementer",
				Provider: "p", Model: "gpt-4o", PromptTokens: 999, CostMicroUSD: 9999, Priced: true,
				Requests: 1, RequestsKnown: true, Outcome: "answered",
				ItemID: other.ID, ApprovalRevision: 1, EffectID: "other-impl", Phase: UsagePhaseImplement,
			},
		}
		if _, err := fleet.usage.Append(rows); err != nil {
			t.Fatal(err)
		}
		resp := doReq(t, srv, http.MethodGet, "/api/factory/usage?project="+url.QueryEscape("/proj/a")+"&since="+url.QueryEscape(now.Add(-time.Hour).Format(time.RFC3339))+"&until="+url.QueryEscape(now.Format(time.RFC3339)), nil, nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("project usage answered %d %s", resp.Code, resp.Body.String())
		}
		var rep contract.FactoryUsageReport
		if err := json.Unmarshal(resp.Body.Bytes(), &rep); err != nil {
			t.Fatalf("decode report: %v", err)
		}
		if len(rep.Items) != 3 {
			t.Fatalf("items = %+v, want the stopped, exhausted and ready items", rep.Items)
		}
		seen := map[string]bool{}
		totalsByItem := map[string]contract.FactoryUsageTotals{}
		for _, entry := range rep.Items {
			seen[entry.ItemID] = true
			totalsByItem[entry.ItemID] = entry.Totals
		}
		if !seen[stopped.ID] || !seen[exhausted.ID] || !seen[ready.ID] {
			t.Fatalf("stopped/exhausted/ready missing from %+v", rep.Items)
		}
		// A stopped item's spend is still counted, and so is a ready item that
		// reached its end: the report shows each item's own totals.
		if got := totalsByItem[stopped.ID]; got.Turns != 1 || got.CostMicroUSD != 1000 || got.PromptTokens != 100 {
			t.Fatalf("stopped item totals = %+v, want 1 turn, 1000 micro, 100 prompt", got)
		}
		if got := totalsByItem[ready.ID]; got.Turns != 1 || got.CostMicroUSD != 400 || got.PromptTokens != 50 {
			t.Fatalf("ready item totals = %+v, want 1 turn, 400 micro, 50 prompt", got)
		}
		if rep.Totals.Turns != 3 || rep.Totals.CostMicroUSD != 3400 || rep.Totals.PromptTokens != 350 {
			t.Fatalf("project totals = %+v, want stopped+exhausted+ready only", rep.Totals)
		}
	})

	t.Run("pagination and window bounds", func(t *testing.T) {
		store, srv, fleet, now := factoryUsageRoute(t)
		var ids []string
		for _, reqID := range []string{"usage-page-a", "usage-page-b", "usage-page-c"} {
			item := statusItem(t, store, reqID, func(dst *FactoryItem) error {
				dst.State = "checking"
				dst.ProjectRoot = "/proj/a"
				dst.Approvals = usageApprovals(dst.Draft, 1)
				dst.Workers = []FactoryWorker{{AgentID: "agent-" + reqID, Role: "implementer"}}
				return nil
			})
			ids = append(ids, item.ID)
		}
		rows := []UsageRow{
			{ID: 1, AgentID: "agent-usage-page-a", StartedAt: now.Add(-time.Hour).UnixMilli(), PromptTokens: 10, CostMicroUSD: 100, Priced: true, Requests: 1, RequestsKnown: true, Outcome: "answered", ItemID: ids[0], Phase: UsagePhaseImplement},
			{ID: 2, AgentID: "agent-usage-page-b", StartedAt: now.Add(-2 * time.Hour).UnixMilli(), PromptTokens: 20, CostMicroUSD: 200, Priced: true, Requests: 1, RequestsKnown: true, Outcome: "answered", ItemID: ids[1], Phase: UsagePhaseImplement},
			{ID: 3, AgentID: "agent-usage-page-c", StartedAt: now.Add(-3 * time.Hour).UnixMilli(), PromptTokens: 30, CostMicroUSD: 300, Priced: true, Requests: 1, RequestsKnown: true, Outcome: "answered", ItemID: ids[2], Phase: UsagePhaseImplement},
			// Outside the default 30-day window.
			{ID: 4, AgentID: "agent-usage-page-a", StartedAt: now.Add(-40 * 24 * time.Hour).UnixMilli(), PromptTokens: 999, CostMicroUSD: 9999, Priced: true, Requests: 1, RequestsKnown: true, Outcome: "answered", ItemID: ids[0], Phase: UsagePhaseImplement},
		}
		if _, err := fleet.usage.Append(rows); err != nil {
			t.Fatal(err)
		}
		// First page of one item, newest id first, no duplicate between pages.
		seen := map[string]bool{}
		var before string
		for page := 0; page < 3; page++ {
			path := "/api/factory/usage?project=" + url.QueryEscape("/proj/a") + "&limit=1"
			if before != "" {
				path += "&before=" + url.QueryEscape(before)
			}
			resp := doReq(t, srv, http.MethodGet, path, nil, nil)
			if resp.Code != http.StatusOK {
				t.Fatalf("page %d answered %d %s", page, resp.Code, resp.Body.String())
			}
			var rep contract.FactoryUsageReport
			if err := json.Unmarshal(resp.Body.Bytes(), &rep); err != nil {
				t.Fatal(err)
			}
			if len(rep.Items) != 1 {
				t.Fatalf("page %d items = %d, want 1", page, len(rep.Items))
			}
			id := rep.Items[0].ItemID
			if seen[id] {
				t.Fatalf("item %s repeated on page %d", id, page)
			}
			seen[id] = true
			if page < 2 {
				if !rep.Truncated || rep.NextBefore == "" {
					t.Fatalf("page %d = %+v, want truncated with a cursor", page, rep)
				}
				before = rep.NextBefore
			} else if rep.Truncated || rep.NextBefore != "" {
				t.Fatalf("last page = %+v, want no cursor", rep)
			}
		}
		if len(seen) != 3 {
			t.Fatalf("pages covered %d items, want 3", len(seen))
		}
		// The default window excluded the 40-day-old row; widening to 60 days
		// includes it.
		u := factoryUsageGet(t, srv, "/api/factory/items/"+url.PathEscape(ids[0])+"/usage")
		if u.Totals.Turns != 1 || u.Totals.CostMicroUSD != 100 || u.Totals.PromptTokens != 10 {
			t.Fatalf("default-window totals = %+v, want the in-window row only", u.Totals)
		}
		wide := factoryUsageGet(t, srv, "/api/factory/items/"+url.PathEscape(ids[0])+"/usage?since="+url.QueryEscape(now.Add(-60*24*time.Hour).Format(time.RFC3339)))
		if wide.Totals.Turns != 2 || wide.Totals.CostMicroUSD != 10099 || wide.Totals.PromptTokens != 1009 {
			t.Fatalf("wide-window totals = %+v, want both rows", wide.Totals)
		}
		// A window wider than 90 days is clamped to the cap.
		clamped := factoryUsageGet(t, srv, "/api/factory/items/"+url.PathEscape(ids[0])+"/usage?since="+url.QueryEscape(now.Add(-200*24*time.Hour).Format(time.RFC3339)))
		if want := now.Add(-90 * 24 * time.Hour); !clamped.Window.Since.Equal(want) {
			t.Fatalf("clamped since = %s, want %s", clamped.Window.Since, want)
		}
		// Bad inputs are 400s, not quiet defaults.
		for _, query := range []string{
			"since=yesterday",
			"until=not-a-time",
			"since=" + url.QueryEscape(now.Add(time.Hour).Format(time.RFC3339)) + "&until=" + url.QueryEscape(now.Format(time.RFC3339)),
			"limit=0",
			"limit=101",
		} {
			resp := doReq(t, srv, http.MethodGet, "/api/factory/usage?"+query, nil, nil)
			if resp.Code != http.StatusBadRequest {
				t.Errorf("%s answered %d %s, want 400", query, resp.Code, resp.Body.String())
			}
		}
	})

	t.Run("late metrics deduplicate and old journal rows still read", func(t *testing.T) {
		store, srv, fleet, now := factoryUsageRoute(t)
		item := statusItem(t, store, "usage-dedupe", func(dst *FactoryItem) error {
			dst.State = "checking"
			dst.ProjectRoot = "/proj/a"
			dst.Approvals = usageApprovals(dst.Draft, 1)
			dst.Workers = []FactoryWorker{{AgentID: "agent-old", Role: "implementer"}}
			return nil
		})
		// A row written by an older agent: no attribution or coverage keys at all.
		oldLine := `{"id":9,"startedAt":` + jsonInt(now.Add(-time.Hour).UnixMilli()) +
			`,"durationMs":10,"role":"implementer","provider":"p","model":"m","promptTokens":7,"completionTokens":3,` +
			`"reasoningTokens":0,"cacheReadTokens":0,"cacheWriteTokens":0,"costUsd":0.5,"costMicroUsd":0,` +
			`"agentId":"agent-old","project":"/proj/a","origin":"ui"}` + "\n"
		ledgerDir := filepath.Join(fleet.usage.dir, usageFileName(now))
		if err := os.MkdirAll(fleet.usage.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ledgerDir, []byte(oldLine), 0o600); err != nil {
			t.Fatal(err)
		}
		// A late duplicate of the same durable row (agent:id) arrives.
		data, err := os.ReadFile(ledgerDir)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(ledgerDir, os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}

		u := factoryUsageGet(t, srv, "/api/factory/items/"+url.PathEscape(item.ID)+"/usage")
		if u.Totals.Turns != 1 || u.Totals.PromptTokens != 7 || u.Totals.CompletionTokens != 3 {
			t.Fatalf("duplicate late row counted twice: %+v", u.Totals)
		}
		if u.Totals.CostMicroUSD != 500000 || u.Totals.RequestsPartial != true || u.Gaps.UnattributedTurns != 1 || u.Gaps.UnknownRequestTurns != 1 {
			t.Fatalf("old journal row read wrong: totals %+v gaps %+v", u.Totals, u.Gaps)
		}
		if len(u.Effects) != 0 {
			t.Fatalf("old journal row charged to an effect: %+v", u.Effects)
		}
		if phase := factoryUsagePhase(t, u, factoryUsagePhaseUnattributed); phase.Totals.Turns != 1 || phase.Totals.CostMicroUSD != 500000 {
			t.Fatalf("unattributed phase = %+v", phase.Totals)
		}
	})
}
