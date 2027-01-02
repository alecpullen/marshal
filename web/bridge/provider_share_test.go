package bridge

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// shareRig is a host whose factory keeps to a provider's daily share, with a
// ledger the test fills directly.
type shareRig struct {
	*holdRig
	ledger *planDays
	loc    *time.Location
}

func newShareRig(t *testing.T, lanes int) *shareRig {
	t.Helper()
	return newShareRigWith(t, lanes, &providerEffects{obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}})
}

func newShareRigWith(t *testing.T, lanes int, effects FactoryEffects) *shareRig {
	t.Helper()
	r := &shareRig{holdRig: newHoldRigWith(t, lanes, effects), loc: time.UTC}
	r.ledger = openPlanDays("", r.loc)
	target := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	r.clock.advance(target.Sub(r.clock.now()))
	r.wire()
	return r
}

// wire installs the controller's seam with this rig's ledger. It is called
// again after a fleet replaces the seam.
func (r *shareRig) wire() {
	seam := r.usage.seam()
	seam.day = func(provider, model string) (contract.ProviderDay, bool) {
		return r.ledger.day(provider, "", r.clock.now())
	}
	r.c.SetPlanUsage(seam)
}

func (r *shareRig) settings(s FactoryHostSettings) {
	r.t.Helper()
	if _, _, err := r.s.PutHostSettings(s, ""); err != nil {
		r.t.Fatalf("put host settings: %v", err)
	}
}

// shareSettings is a host that spreads codex's week over its days.
func shareSettings(lanes int) FactoryHostSettings {
	return FactoryHostSettings{
		Lanes: lanes,
		ProviderBudgets: map[string]FactoryProviderBudget{
			"codex": {DailyShare: true},
		},
	}
}

// observe records one reading in the ledger at the rig's clock.
func (r *shareRig) observe(provider, label string, used float64, reset time.Time) {
	r.ledger.observe(planReading(provider, label, used, reset), r.clock.now())
}

// shareUsed fills today's share of the week window, whose reset is a week out.
func (r *shareRig) shareUsed(provider string) time.Time {
	reset := r.clock.now().Add(6 * 24 * time.Hour)
	r.observe(provider, "week", 0, reset)
	r.observe(provider, "week", 0.5, reset)
	return reset
}

func (r *shareRig) queue(name, model, priority string) FactoryItem {
	r.t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = factoryModelRouting(model, "")
	req.Priority = priority
	draft, err := r.s.Create(req, r.clock.now())
	if err != nil {
		r.t.Fatalf("create %s: %v", name, err)
	}
	r.clock.advance(time.Second)
	approved, err := r.c.Command(context.Background(), draft.ID, FactoryCommand{RequestID: "approve-" + name, Kind: "approve", ExpectedVersion: draft.Version})
	if err != nil {
		r.t.Fatalf("approve %s: %v", name, err)
	}
	return approved
}

func TestProviderShareMovesWorkToTheNextProvider(t *testing.T) {
	r := newShareRig(t, 2)
	r.settings(FactoryHostSettings{
		Lanes: 2,
		ProviderPools: []FactoryProviderPool{
			{Name: "pilot", Routes: schedulePoolRoutes()},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {DailyShare: true},
			"beta":  {},
		},
	})
	r.shareUsed("alpha")
	req := factoryReq()
	req.Config.ImplementerPool = "pilot"
	draft, err := r.s.Create(req, r.clock.now())
	if err != nil {
		t.Fatal(err)
	}
	route, _, ok := r.c.choosePoolRoute(draft, "implement", schedulePoolRoutes())
	if !ok {
		t.Fatal("no route was chosen")
	}
	if route.Model != "beta/model" {
		t.Fatalf("the normal turn took %q, want beta/model", route.Model)
	}
}

func TestProviderShareHoldsAChosenModel(t *testing.T) {
	r := newShareRig(t, 2)
	r.settings(shareSettings(2))
	reset := r.shareUsed("codex")
	item := r.queue("held", "codex/model", "")
	_ = reset

	r.tick()
	if got := r.get(item.ID); spawned(got) {
		t.Fatalf("the item spawned while today's share was used: %+v", got.Effects)
	}
	if factoryHoldsLane(r.get(item.ID)) {
		t.Fatal("the held item holds a lane")
	}
	hold, ok := r.c.providerLimitWait(r.get(item.ID))
	if !ok || hold.provider != "codex" || !hold.share {
		t.Fatalf("hold = %+v/%v, want codex's share", hold, ok)
	}
	midnight := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	if !hold.until.Equal(midnight) {
		t.Fatalf("hold until = %s, want midnight %s", hold.until, midnight)
	}

	fleet := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{}, "")
	fleet.SetFactoryController(r.c)
	r.wire()
	st := fleet.providerHold(r.get(item.ID))
	if st == nil || st.Reason != contract.FactoryHoldProviderLimit || st.Provider != "codex" || !st.Share || !st.Until.Equal(midnight) {
		t.Fatalf("status hold = %+v, want codex's share until midnight", st)
	}
}

func TestProviderShareStaysWithoutAFreshReading(t *testing.T) {
	r := newShareRig(t, 2)
	r.settings(shareSettings(2))
	r.shareUsed("codex")
	item := r.queue("held", "codex/model", "")
	r.tick()
	if spawned(r.get(item.ID)) {
		t.Fatal("the item spawned while today's share was used")
	}

	// An hour with no new reading keeps the hold.
	r.clock.advance(time.Hour)
	r.tick()
	if spawned(r.get(item.ID)) {
		t.Fatalf("the item started without a new reading: %+v", r.get(item.ID).Effects)
	}

	// Midnight ends it.
	r.clock.advance(time.Until(time.Date(2026, 12, 30, 0, 1, 0, 0, time.UTC)))
	r.tick()
	if !spawned(r.get(item.ID)) {
		t.Fatalf("the item did not start after midnight: %+v", r.get(item.ID).Effects)
	}
}

func TestProviderShareUrgent(t *testing.T) {
	r := newShareRig(t, 2)
	r.settings(shareSettings(2))
	r.shareUsed("codex")
	urgent := r.queue("urgent", "codex/model", "urgent")
	r.tick()
	if !spawned(r.get(urgent.ID)) {
		t.Fatalf("urgent work did not go over today's share: %+v", r.get(urgent.ID).Effects)
	}

	kept := r.queue("kept", "codex/model", "urgent")
	s := shareSettings(2)
	s.UrgentKeepsShare = true
	r.settings(s)
	r.tick()
	if spawned(r.get(kept.ID)) {
		t.Fatalf("urgent work started with UrgentKeepsShare: %+v", r.get(kept.ID).Effects)
	}
}

func TestProviderShareLastDay(t *testing.T) {
	r := newShareRig(t, 2)
	r.settings(shareSettings(2))
	reset := time.Date(2026, 12, 29, 23, 0, 0, 0, time.UTC)
	r.observe("codex", "week", 0.9, reset)
	item := r.queue("last", "codex/model", "")
	r.tick()
	if !spawned(r.get(item.ID)) {
		t.Fatalf("a turn did not start on the plan's last day: %+v", r.get(item.ID).Effects)
	}
}

func TestProviderShareIgnored(t *testing.T) {
	r := newShareRig(t, 2)
	r.settings(shareSettings(2))
	r.shareUsed("codex")
	if !r.ledger.choose("codex", contract.ProviderShareIgnore, r.clock.now()) {
		t.Fatal("choose ignore refused")
	}
	item := r.queue("ignored", "codex/model", "")
	r.tick()
	if !spawned(r.get(item.ID)) {
		t.Fatalf("a turn did not start with the share ignored: %+v", r.get(item.ID).Effects)
	}
}

func TestProviderShareReplacesTheKeptShare(t *testing.T) {
	r := newShareRig(t, 2)
	settings := FactoryHostSettings{
		Lanes: 2,
		ProviderBudgets: map[string]FactoryProviderBudget{
			"codex": {DailyShare: true},
		},
	}
	reset := r.clock.now().Add(6 * 24 * time.Hour)

	// 85% of the week, with room today: ordinary work may spill onto it.
	r.observe("codex", "week", 0.85, reset)
	r.usage.set(reading("codex", "week", 0.85, 6*24*time.Hour, r.clock.now()))
	if !r.c.factoryMaySpill(settings, r.clock.now())("codex", "") {
		t.Fatal("at 85% of the week with room today the provider may not spill")
	}

	// 85% of its five hours keeps the spill rule: ordinary work may not.
	r2 := newShareRig(t, 2)
	r2.usage.set(contract.ProviderUsage{
		Provider:   "codex",
		ObservedAt: r2.clock.now().UTC().Format(time.RFC3339),
		Windows: []contract.UsageWindow{
			{Label: "week", Used: 0.1, ResetAt: reset.UTC().Format(time.RFC3339)},
			{Label: "5 hours", Used: 0.85, ResetAt: r2.clock.now().Add(time.Hour).UTC().Format(time.RFC3339)},
		},
	})
	r2.observe("codex", "week", 0.1, reset)
	if r2.c.factoryMaySpill(settings, r2.clock.now())("codex", "") {
		t.Fatal("at 85% of its five hours the provider may spill")
	}
}

func TestProviderShareWithTheLimitTurnedOff(t *testing.T) {
	r := newShareRig(t, 2)
	s := shareSettings(2)
	s.ProviderLimitPercent = 100
	r.settings(s)
	r.shareUsed("codex")
	item := r.queue("held", "codex/model", "")
	r.tick()
	r.tick()
	if spawned(r.get(item.ID)) {
		t.Fatalf("the item started with the limit off and today's share used: %+v", r.get(item.ID).Effects)
	}
	hold, ok := r.c.providerLimitWait(r.get(item.ID))
	if !ok || !hold.share {
		t.Fatalf("hold = %+v/%v, want the share hold", hold, ok)
	}
}

func TestProviderShareNeverStopsARunningTurn(t *testing.T) {
	effects := newRunningTurnEffects()
	defer close(effects.release)
	r := newShareRigWith(t, 2, effects)
	r.settings(shareSettings(2))
	reset := r.clock.now().Add(6 * 24 * time.Hour)
	r.observe("codex", "week", 0, reset)
	running := r.runningTo("running", "codex/model")
	r.tick()
	effects.awaitTurn(t)

	r.observe("codex", "week", 0.5, reset)
	r.tick()
	r.tick()

	got := r.get(running.ID)
	last := got.Effects[len(got.Effects)-1]
	if last.Status != "dispatched" {
		t.Fatalf("the running turn is %s, want it left dispatched", last.Status)
	}
	if got.Decision != nil {
		t.Fatalf("a share hold raised a decision for a person: %+v", got.Decision)
	}
}

func TestProviderShareOffChangesNothing(t *testing.T) {
	r := newShareRig(t, 2)
	r.shareUsed("codex")
	item := r.queue("free", "codex/model", "")
	r.tick()
	if !spawned(r.get(item.ID)) {
		t.Fatalf("the item did not start with no budget asking for a share: %+v", r.get(item.ID).Effects)
	}
}

// newShareServer builds a server whose fleet holds a share rig's factory
// store, ledger and clock, so a route test states the plan directly.
func newShareServer(t *testing.T) (*Server, *Fleet, *fakeAgent, *shareRig) {
	t.Helper()
	r := newShareRig(t, 2)
	r.settings(shareSettings(2))
	agent := newFakeAgent()
	f := ctlFleet(t, agent)
	f.clock = r.clock.now
	f.factory = r.c
	f.planDays = r.ledger
	s := NewServer(f)
	return s, f, agent, r
}

func TestProviderShareRoute(t *testing.T) {
	s, _, _, r := newShareServer(t)
	reset := r.clock.now().Add(6 * 24 * time.Hour)
	r.observe("codex", "week", 0, reset)
	r.observe("codex", "week", 0.15, reset)
	held := r.queue("held", "codex/model", "")
	r.tick()
	if spawned(r.get(held.ID)) {
		t.Fatal("the item spawned while today's share was used")
	}

	rec := doReq(t, s, http.MethodPost, "/api/models/usage/share",
		map[string]any{"provider": "codex", "action": contract.ProviderShareMore}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("more: %d %s", rec.Code, rec.Body.String())
	}
	r.tick()
	if !spawned(r.get(held.ID)) {
		t.Fatalf("the held item did not start after more: %+v", r.get(held.ID).Effects)
	}

	next := r.queue("next", "codex/model", "")
	rec = doReq(t, s, http.MethodPost, "/api/models/usage/share",
		map[string]any{"provider": "codex", "action": contract.ProviderShareBack}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("back: %d %s", rec.Code, rec.Body.String())
	}
	r.tick()
	if spawned(r.get(next.ID)) {
		t.Fatalf("the next item started after back: %+v", r.get(next.ID).Effects)
	}
}

func TestProviderShareRouteRefusals(t *testing.T) {
	t.Run("unknown action", func(t *testing.T) {
		s, _, _, _ := newShareServer(t)
		rec := doReq(t, s, http.MethodPost, "/api/models/usage/share",
			map[string]any{"provider": "codex", "action": "later"}, nil)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown action") {
			t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("provider without a daily share", func(t *testing.T) {
		s, _, _, _ := newShareServer(t)
		rec := doReq(t, s, http.MethodPost, "/api/models/usage/share",
			map[string]any{"provider": "other", "action": contract.ProviderShareMore}, nil)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "has no daily share") {
			t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("provider with no window", func(t *testing.T) {
		s, _, _, _ := newShareServer(t)
		rec := doReq(t, s, http.MethodPost, "/api/models/usage/share",
			map[string]any{"provider": "codex", "action": contract.ProviderShareMore}, nil)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "has no plan window") {
			t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("an agent", func(t *testing.T) {
		s, _, _, _ := newShareServer(t)
		_, token := testAddClient(t, s, MCPClient{ID: "agent-client"})
		rec := doReq(t, s, http.MethodPost, "/api/models/usage/share",
			map[string]any{"provider": "codex", "action": contract.ProviderShareMore},
			map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not_allowed") {
			t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
		}
	})
}

func TestProviderShareUnlimitedRefused(t *testing.T) {
	err := factoryValidateProviderBudgets(map[string]FactoryProviderBudget{
		"alpha": {Kind: contract.FactoryProviderUnlimited, Turns: 2, DailyShare: true},
	})
	if err == nil {
		t.Fatal("an unlimited provider's daily share was accepted")
	}
	want := `host settings provider budget "alpha" has a daily share and no usage limit`
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want %q", err, want)
	}
}

func TestProviderShareStaleReadingDoesNotReopenTheDay(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	reset := now.Add(6 * 24 * time.Hour).UTC().Format(time.RFC3339)
	f := &Fleet{}
	f.clock = func() time.Time { return now }
	f.planDays = openPlanDays("", time.UTC)

	reading := func(at time.Time, used float64) contract.ProviderUsageAnswer {
		return contract.ProviderUsageAnswer{Providers: []contract.ProviderUsage{{
			Provider:   "codex",
			ObservedAt: at.Format(time.RFC3339),
			Windows:    []contract.UsageWindow{{Label: "week", Used: used, ResetAt: reset}},
		}}}
	}

	// The first reading starts the day at 0; a fresh one takes it to 50%, and
	// a child's older 20% figure must not move it back.
	f.planUsage.record(planUsageControl, reading(now.Add(-20*time.Minute), 0))
	f.observePlanDays()
	f.planUsage.record(planUsageControl, reading(now.Add(-time.Minute), 0.5))
	f.observePlanDays()
	f.planUsage.record("child", reading(now.Add(-10*time.Minute), 0.2))
	f.observePlanDays()

	day, ok := f.planDays.day("codex", "", now)
	if !ok {
		t.Fatal("day answered no window")
	}
	planNear(t, "Today", day.Today, 0.5)
}
