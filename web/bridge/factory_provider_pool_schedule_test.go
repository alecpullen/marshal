package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// schedulePoolRoutes is the ordered pilot pool the scheduling tests approve:
// alpha first (the primary), beta second (the overflow).
func schedulePoolRoutes() []FactoryProviderPoolRoute {
	return []FactoryProviderPoolRoute{
		{Model: "alpha/model", Thinking: "high"},
		{Model: "beta/model"},
	}
}

// plannedInOrder wraps routes as a planned list that keeps the given order and
// needs no full-speed lane, which is what a high or urgent turn and a pool with
// no unlimited provider plan.
func plannedInOrder(routes []FactoryProviderPoolRoute) []factoryPlannedRoute {
	out := make([]factoryPlannedRoute, len(routes))
	for n, route := range routes {
		out[n] = factoryPlannedRoute{Route: route}
	}
	return out
}

// schedulePoolSettings is the host's pooled OpenScale pilot: twelve lanes,
// eight reserved primary turns and four overflow turns.
func schedulePoolSettings() FactoryHostSettings {
	return FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{
			{Name: "pilot", Routes: schedulePoolRoutes()},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 8, Requests: 8, CapacityErrorCodes: []string{"plan_slots_busy"}},
			"beta":  {Turns: 4},
		},
	}
}

// capacityErrorFrame is the agent's answer for a turn its provider profile
// refused with a configured capacity code, as the worker's process sends it.
func capacityErrorFrame(provider, body string) json.RawMessage {
	raw, err := json.Marshal(map[string]any{
		"code":    -32000,
		"message": fmt.Sprintf("server error: turn failed: provider %q returned HTTP %d: %s", provider, http.StatusTooManyRequests, body),
	})
	if err != nil {
		panic(err)
	}
	return raw
}

// TestFactoryProviderCapacityClassification pins the configured capacity code
// rule: a 429 carrying one of the codes the operator configured for the
// profile is typed capacity exhaustion, while an unlisted or missing code
// stays on the existing rate-limit policy.
func TestFactoryProviderCapacityClassification(t *testing.T) {
	budgets := schedulePoolSettings().ProviderBudgets
	coded := func(provider, body, format string, args ...any) error {
		return &rpcError{Code: -32000, Message: fmt.Sprintf("server error: turn failed: provider %q returned HTTP %d: "+format, append([]any{provider, http.StatusTooManyRequests}, args...)...)}
	}
	capacity := factoryProviderCapacityOf(coded("alpha", "", `{"error":{"code":"plan_slots_busy","message":"plan slots busy; try again in 12s"}}`), budgets)
	if capacity == nil || capacity.Provider != "alpha" || capacity.Code != "plan_slots_busy" || capacity.RetryAfter != 12*time.Second || capacity.Progressed {
		t.Fatalf("capacity = %+v, want alpha's plan_slots_busy after 12s, not progressed", capacity)
	}
	if capacity := factoryProviderCapacityOf(&childError{Code: -32000, Message: fmt.Sprintf("server error: turn failed: provider %q returned HTTP 429: plan_slots_busy", "alpha")}, budgets); capacity == nil || capacity.Code != "plan_slots_busy" {
		t.Fatalf("a plain body naming the configured code is %+v, want it classified", capacity)
	}

	for _, tc := range []struct {
		name    string
		message string
	}{
		{"an unlisted code", `server error: turn failed: provider "alpha" returned HTTP 429: {"error":{"code":"other_busy"}}`},
		{"a missing code", `server error: turn failed: provider "alpha" returned HTTP 429: {"error":{"message":"too many requests"}}`},
		{"a code inside a sentence", `server error: turn failed: provider "alpha" returned HTTP 429: {"error":{"message":"plan_slots_busy means the plan is full"}}`},
		{"an unconfigured profile", `server error: turn failed: provider "beta" returned HTTP 429: {"error":{"code":"plan_slots_busy"}}`},
		{"a status other than 429", `server error: turn failed: provider "alpha" returned HTTP 503: {"error":{"code":"plan_slots_busy"}}`},
		{"another JSON-RPC code", `server error: turn failed: provider "alpha" returned HTTP 429: {"error":{"code":"plan_slots_busy"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var err error = &rpcError{Code: -32000, Message: tc.message}
			if tc.name == "another JSON-RPC code" {
				err = &rpcError{Code: -32603, Message: tc.message}
			}
			if got := factoryProviderCapacityOf(err, budgets); got != nil {
				t.Fatalf("%s was classified as capacity of %q", tc.name, got.Provider)
			}
		})
	}

	// An unlisted 429 is still the existing timed provider pause, not capacity.
	unlisted := coded("alpha", "", `{"error":{"code":"other_busy"}}`)
	if factoryProviderCapacityOf(unlisted, budgets) != nil {
		t.Fatal("an unlisted code was classified as capacity")
	}
	limited := factoryProviderLimitOf(unlisted)
	if limited == nil || limited.Provider != "alpha" {
		t.Fatalf("an unlisted 429 stopped being a provider limit: %+v", limited)
	}
}

// schedulePoolItem journals one approved item whose newest effect is a prepared
// round-1 implement bound to a live implementer, with the ordered routes the
// approval froze from the host pool.
func schedulePoolItem(t *testing.T, s *FactoryStore, name string, routes []FactoryProviderPoolRoute, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.Config.ImplementerPool = "pilot"
	return schedulePoolShapedItem(t, s, name, req, routes, now)
}

// schedulePoolPinnedItem journals one approved item whose approval pins its
// implementer route instead of selecting a host pool.
func schedulePoolPinnedItem(t *testing.T, s *FactoryStore, name, model string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.Config.ImplementerRouting = factoryModelRouting(model, "")
	return schedulePoolShapedItem(t, s, name, req, nil, now)
}

// schedulePoolShapedItem journals one approved item with the request's own
// implementer configuration and the ordered routes its approval froze.
func schedulePoolShapedItem(t *testing.T, s *FactoryStore, name string, req FactoryCreate, routes []FactoryProviderPoolRoute, now time.Time) FactoryItem {
	t.Helper()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "implementer-" + name, SessionID: "session-" + name, Role: "implementer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape-"+created.ID, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now, ImplementerPoolRoutes: factoryClonePoolRoutes(routes)}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-2", BaseSHA: "base", StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", Worker: &w, CreatedAt: now},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// scheduleHasHistory reports whether the item holds a history event of one kind.
func scheduleHasHistory(i FactoryItem, kind string) bool {
	for _, ev := range i.History {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

// scheduleCompleteReport is the implement report a settled turn answers with.
func scheduleCompleteReport(e FactoryEffect, head string) *FactoryReport {
	return &FactoryReport{OperationID: e.ID, Outcome: "complete", BaseSHA: e.ExpectedBase, HeadSHA: head, InputsAccessible: true, Summary: "done", Findings: []ReviewFinding{}}
}

// poolBlockEffects holds every implement turn it is sent until the test releases
// it, so each dispatched turn keeps its route reservation.
type poolBlockEffects struct {
	mu      sync.Mutex
	obs     FactoryObservation
	release map[string]chan struct{}
	entered map[string]bool
}

func newPoolBlockEffects() *poolBlockEffects {
	return &poolBlockEffects{
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
		release: map[string]chan struct{}{},
		entered: map[string]bool{},
	}
}

func (f *poolBlockEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.obs, nil
}

func (f *poolBlockEffects) channel(id string) chan struct{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch, ok := f.release[id]
	if !ok {
		ch = make(chan struct{})
		f.release[id] = ch
	}
	return ch
}

func (f *poolBlockEffects) Entered(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.entered[id]
}

func (f *poolBlockEffects) Finish(id string) {
	ch := f.channel(id)
	f.mu.Lock()
	defer f.mu.Unlock()
	select {
	case <-ch:
	default:
		close(ch)
	}
}

func (f *poolBlockEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	if !factoryPooledTurn(e.Kind) {
		return out, nil
	}
	f.mu.Lock()
	f.entered[e.ID] = true
	f.mu.Unlock()
	ch := f.channel(e.ID)
	select {
	case <-ch:
	case <-ctx.Done():
		return out, ctx.Err()
	}
	head := "head-" + item.ID
	out.HeadSHA, out.TreeSHA = head, "tree"
	out.Report = scheduleCompleteReport(e, head)
	return out, nil
}

// dispatchPoolTurn dispatches one item's newest effect and waits until its turn
// reached the effects adapter.
func dispatchPoolTurn(t *testing.T, c *FactoryController, s *FactoryStore, fx *poolBlockEffects, id string) {
	t.Helper()
	stored := getItem(t, s, id)
	e := stored.Effects[len(stored.Effects)-1]
	if err := c.dispatch(context.Background(), stored, e); err != nil {
		t.Fatalf("dispatch %s: %v", id, err)
	}
	if stored.Effects[len(stored.Effects)-1].Status == "prepared" {
		// Left prepared when no route had capacity free.
		return
	}
	waitFor(t, 5*time.Second, "the turn to reach the effects adapter", func() bool { return fx.Entered(e.ID) })
}

// TestFactoryProviderPoolFillsPrimaryThenOverflow pins the admission rule:
// twelve runnable implementer turns fill the eight primary reservations, the
// overflow takes the rest, an item admitted when both are full waits, and a
// freed primary is backfilled without moving an active overflow turn.
func TestFactoryProviderPoolFillsPrimaryThenOverflow(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(schedulePoolSettings(), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	items := make([]FactoryItem, 0, 12)
	for n := 0; n < 12; n++ {
		items = append(items, schedulePoolItem(t, s, fmt.Sprintf("turn-%02d", n), schedulePoolRoutes(), clock.now()))
	}
	for _, item := range items {
		dispatchPoolTurn(t, c, s, fx, item.ID)
	}
	primary, overflow := 0, 0
	for n, item := range items {
		stored := getItem(t, s, item.ID)
		e := stored.Effects[len(stored.Effects)-1]
		if e.Status != "dispatched" || e.PoolRoute == nil {
			t.Fatalf("turn %d is %s with route %+v, want it dispatched on a selected route", n, e.Status, e.PoolRoute)
		}
		if n < 8 {
			primary++
			if e.PoolRoute.Model != "alpha/model" || e.PoolRoute.Thinking != "high" {
				t.Fatalf("turn %d ran on %+v, want the primary alpha/model with its thinking level", n, e.PoolRoute)
			}
		} else {
			overflow++
			if e.PoolRoute.Model != "beta/model" {
				t.Fatalf("turn %d ran on %+v, want the overflow beta/model", n, e.PoolRoute)
			}
		}
	}
	if primary != 8 || overflow != 4 {
		t.Fatalf("admitted %d primary and %d overflow turns, want 8 and 4", primary, overflow)
	}

	// A further runnable turn finds both routes at their caps: it stays
	// prepared, holds no route, and the queue says it waits for the pool.
	extra := schedulePoolItem(t, s, "turn-extra", schedulePoolRoutes(), clock.now())
	dispatchPoolTurn(t, c, s, fx, extra.ID)
	waiting := getItem(t, s, extra.ID)
	last := waiting.Effects[len(waiting.Effects)-1]
	if last.Status != "prepared" || last.PoolRoute != nil {
		t.Fatalf("a turn admitted with both routes saturated is %s with route %+v, want it prepared with none", last.Status, last.PoolRoute)
	}
	poolWaiting := false
	for _, entry := range c.Queue().Items {
		if entry.ItemID == extra.ID && entry.Waiting == "pool" {
			poolWaiting = true
		}
	}
	if !poolWaiting {
		t.Fatalf("the queue does not report the item waiting for a pool route: %+v", c.Queue().Items)
	}

	// Freeing a primary slot: its turn settles, the waiting item takes the
	// primary route, and the active overflow turns stay on the overflow.
	first := items[0]
	fx.Finish(first.Effects[1].ID)
	waitFor(t, 5*time.Second, "the primary turn to settle", func() bool {
		return getItem(t, s, first.ID).Effects[1].Status == "completed"
	})
	dispatchPoolTurn(t, c, s, fx, extra.ID)
	backfilled := getItem(t, s, extra.ID)
	last = backfilled.Effects[len(backfilled.Effects)-1]
	if last.Status != "dispatched" || last.PoolRoute == nil || last.PoolRoute.Model != "alpha/model" {
		t.Fatalf("the freed primary slot admitted %s with route %+v, want the primary route", last.Status, last.PoolRoute)
	}
	for n := 8; n < 12; n++ {
		stored := getItem(t, s, items[n].ID)
		e := stored.Effects[len(stored.Effects)-1]
		if e.Status != "dispatched" || e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" {
			t.Fatalf("active overflow turn %d moved to %+v", n, e.PoolRoute)
		}
	}

	// An explicitly pinned route keeps its own route and takes no pool slot.
	pinned := schedulePoolPinnedItem(t, s, "turn-pinned", "beta/model", clock.now())
	dispatchPoolTurn(t, c, s, fx, pinned.ID)
	pinnedStored := getItem(t, s, pinned.ID)
	pe := pinnedStored.Effects[len(pinnedStored.Effects)-1]
	if pe.Status != "dispatched" || pe.PoolRoute != nil {
		t.Fatalf("a pinned route's turn is %s with pool route %+v, want it dispatched outside the pool", pe.Status, pe.PoolRoute)
	}
}

// TestFactoryProviderPoolStatusReportsUse pins the reports a Studio screen
// reads: the item's status names the route its implementer turn was admitted
// on, and the health report lists each capped or pooled profile with its caps,
// the implementer turns reserved, the requests in flight read from the slot
// lease state, and when a capacity wait on its route lifts.
func TestFactoryProviderPoolStatusReportsUse(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(schedulePoolSettings(), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	c.SetProviderSlotProbe(func(profile string, slots int) (int, bool) {
		if profile == "alpha" {
			return 3, true
		}
		return 0, false
	})

	items := make([]FactoryItem, 0, 9)
	for n := 0; n < 9; n++ {
		item := schedulePoolItem(t, s, fmt.Sprintf("turn-%02d", n), schedulePoolRoutes(), clock.now())
		dispatchPoolTurn(t, c, s, fx, item.ID)
		items = append(items, item)
	}
	// The item's status names the route its turn was admitted on.
	item := getItem(t, s, items[8].ID)
	if route := factoryItemPoolRoute(item); route == nil || route.Model != "beta/model" {
		t.Fatalf("the item's route is %+v, want the overflow beta/model", route)
	}
	primary := getItem(t, s, items[0].ID)
	if route := factoryItemPoolRoute(primary); route == nil || route.Model != "alpha/model" || route.Thinking != "high" {
		t.Fatalf("the primary item's route is %+v, want alpha/model at high", route)
	}
	// A turn outside a pool names no route.
	plain := schedulePoolPinnedItem(t, s, "turn-pinned", "beta/model", clock.now())
	if route := factoryItemPoolRoute(plain); route != nil {
		t.Fatalf("a pinned turn's route is %+v, want none", route)
	}

	pools := c.Health().ProviderPools
	if len(pools) != 2 {
		t.Fatalf("health reports %d provider pools, want alpha and beta", len(pools))
	}
	byName := map[string]FactoryProviderPoolStatus{}
	for _, p := range pools {
		byName[p.Provider] = p
	}
	alpha := byName["alpha"]
	if alpha.Turns != 8 || alpha.Reserved != 8 || alpha.Requests != 8 || !alpha.InFlightKnown || alpha.InFlight != 3 {
		t.Fatalf("alpha's status is %+v, want 8 turns and requests reserved 8 with 3 in flight", alpha)
	}
	beta := byName["beta"]
	if beta.Turns != 4 || beta.Reserved != 1 || beta.Requests != 0 || beta.InFlightKnown {
		t.Fatalf("beta's status is %+v, want 4 turns with 1 reserved and no readable request count", beta)
	}
	if !beta.RetryAt.IsZero() {
		t.Fatalf("beta's retry time is %v, want none while its route is available", beta.RetryAt)
	}
}

// TestFactoryProviderPoolReservations pins the reservation accounting: a live
// or unresolved implement turn with a selected route holds one, including its
// delegated children and continuation, and a confirmed completed turn holds none.
func TestFactoryProviderPoolReservationAccounting(t *testing.T) {
	poolRoute := &FactoryProviderPoolRoute{Model: "alpha/model", Thinking: "high"}
	item := FactoryItem{ID: "i1", Effects: []FactoryEffect{
		{ID: "e1", Kind: "implement", Status: "dispatched", PoolRoute: poolRoute, Delegated: &FactoryDelegatedTurn{State: factoryDelegatedDispatched}},
		{ID: "e2", Kind: "implement", Status: "completed", PoolRoute: poolRoute, Outcome: &FactoryOutcome{Confirmed: false}},
		{ID: "e3", Kind: "implement", Status: "completed", PoolRoute: poolRoute, Outcome: &FactoryOutcome{Confirmed: true}},
		{ID: "e4", Kind: "implement", Status: "dispatched", Delegated: &FactoryDelegatedTurn{State: factoryDelegatedDispatched}},
		{ID: "e5", Kind: "review", Status: "dispatched", PoolRoute: poolRoute},
		{ID: "e6", Kind: "implement", Status: "prepared", PoolRoute: poolRoute},
	}}
	if got := factoryPoolReservedTurns([]FactoryItem{item})["alpha"]; got != 4 {
		t.Fatalf("alpha reservations = %d, want 4 (dispatched implement, unconfirmed completed implement, dispatched review, prepared implement)", got)
	}
	// The selector skips a capped route for the overflow and a temporarily
	// unavailable route for the next one.
	routes := schedulePoolRoutes()
	now := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	planned := plannedInOrder(routes)
	route, _, ok := factorySelectPoolRoute(planned, map[string]factoryPoolCapacity{
		"alpha": {Turns: 8, Reserved: 8},
		"beta":  {Turns: 4, Reserved: 1},
	}, now)
	if !ok || route.Model != "beta/model" {
		t.Fatalf("selected %+v %v, want the overflow", route, ok)
	}
	if _, _, ok := factorySelectPoolRoute(planned, map[string]factoryPoolCapacity{
		"alpha": {Turns: 8, Reserved: 0, Until: now.Add(time.Minute)},
		"beta":  {Turns: 4, Reserved: 4},
	}, now); ok {
		t.Fatal("a temporarily unavailable route and a capped one admitted a turn")
	}
	if route, _, ok := factorySelectPoolRoute(planned, map[string]factoryPoolCapacity{
		"alpha": {Turns: 8, Reserved: 2, Until: now.Add(-time.Second)},
	}, now); !ok || route.Model != "alpha/model" {
		t.Fatalf("a lifted wait admitted %+v %v, want the primary", route, ok)
	}
}

// newPoolCapacityWorld journals one item with a live implementer, an approval
// that froze the pilot pool's routes, the journal and a controller over the
// production effects, with the host's pooled budgets seeded.
func newPoolCapacityWorld(t *testing.T, clock *safeClock, settings FactoryHostSettings) *refusalWorld {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatalf("open the factory journal: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, _, err := store.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed the host settings: %v", err)
	}
	created, err := store.Create(factoryReq(), clock.now())
	if err != nil {
		t.Fatalf("create the item: %v", err)
	}
	dw := newDelegatedWorkers(t, created.ID, "s1")
	w := dw.workers[0]
	req := factoryReq()
	req.Config.TargetBranch = "main"
	req.Config.ImplementerPool = "pilot"
	item, err := store.Update(created.ID, "shape-"+created.ID, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: clock.now(), ImplementerPoolRoutes: schedulePoolRoutes()}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base", StartedAt: clock.now()}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			{ID: "implement-1", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", Worker: &w, CreatedAt: clock.now()},
		}
		return nil
	}, clock.now())
	if err != nil {
		t.Fatalf("shape the item: %v", err)
	}
	dw.item = item
	control := NewFactoryController(store, NewFactoryEffects(dw.fleet), clock.now)
	dw.fleet.SetFactoryController(control)
	return &refusalWorld{t: t, store: store, dw: dw, control: control, item: item}
}

// grantTurnStack is the transcript stack a worker reports when its turn did
// nothing: one turn node, read both before and after the refused prompt.
var grantTurnStack = json.RawMessage(`{"roots":["t1"],"nodes":[{"id":"t1","kind":"turn"}]}`)

// TestFactoryProviderPoolRecoversAfterLimit pins the capacity refusal's
// recovery: a configured plan_slots_busy code before inference leaves the same
// item, round, worker and session, releases the saturated route, skips it for
// overflow at the next admission, and gives the primary back once the wait
// lifts.
func TestFactoryProviderPoolRecoversAfterLimit(t *testing.T) {
	t.Run("capacity refusal before inference skips to overflow then cools", func(t *testing.T) {
		clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
		w := newPoolCapacityWorld(t, clock, schedulePoolSettings())
		tr := w.dw.transports[0]
		tr.mu.Lock()
		tr.stackResult = grantTurnStack
		tr.rawErrs = map[string]json.RawMessage{"session/prompt": capacityErrorFrame("alpha", `{"error":{"code":"plan_slots_busy","message":"plan slots busy; try again in 12s"}}`)}
		tr.mu.Unlock()

		item := w.get()
		if err := w.control.dispatch(context.Background(), item, item.Effects[1]); err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		waitFor(t, 5*time.Second, "the capacity refusal to settle", func() bool {
			return scheduleHasHistory(getItem(t, w.store, item.ID), factoryEventProviderCapacity)
		})
		got := getItem(t, w.store, item.ID)
		if got.Decision != nil {
			t.Fatalf("a capacity refusal raised a decision for a person: %+v", got.Decision)
		}
		if len(got.Rounds) != 1 || got.Rounds[0].ImplementEffectID != "implement-1" || len(got.Workers) != 1 || got.Workers[0].SessionID != "s1" || got.Workers[0].AgentID != "agent-s1" {
			t.Fatalf("a capacity refusal moved the item's round, worker or session: rounds %+v workers %+v", got.Rounds, got.Workers)
		}
		turn := got.Effects[1]
		if turn.Status != "prepared" || turn.PoolRoute != nil {
			t.Fatalf("the refused turn is %s with route %+v, want it prepared with the saturated route released", turn.Status, turn.PoolRoute)
		}
		for _, ev := range got.History {
			if ev.Kind == "provider_limited" {
				t.Fatalf("a configured capacity code journalled the timed provider pause: %+v", ev)
			}
		}
		if pauses := w.control.Health().ProviderPauses; len(pauses) != 0 {
			t.Fatalf("a configured capacity code paused the provider: %+v", pauses)
		}
		until, held := w.control.providerRouteUnavailable("alpha")
		if !held || !until.Equal(clock.at.Add(12*time.Second)) {
			t.Fatalf("alpha route held until %v (%v), want %v", until, held, clock.at.Add(12*time.Second))
		}

		// The next admission skips the saturated route for the overflow, and
		// the item keeps its worker's session.
		tr.mu.Lock()
		tr.rawErrs = nil
		tr.mu.Unlock()
		again := getItem(t, w.store, item.ID)
		if err := w.control.dispatch(context.Background(), again, again.Effects[1]); err != nil {
			t.Fatalf("dispatch overflow: %v", err)
		}
		waitFor(t, 5*time.Second, "the overflow turn to settle", func() bool {
			turn := getItem(t, w.store, item.ID).Effects[1]
			return turn.Status == "completed" && turn.Outcome != nil && turn.Outcome.Confirmed
		})
		settled := getItem(t, w.store, item.ID)
		if route := settled.Effects[1].PoolRoute; route == nil || route.Model != "beta/model" {
			t.Fatalf("the next admission selected %+v, want the overflow beta/model", route)
		}
		if settled.Workers[0].SessionID != "s1" || settled.Workers[0].AgentID != "agent-s1" {
			t.Fatalf("the overflow turn moved the session: %+v", settled.Workers)
		}

		// Once the wait lifts the primary is eligible again.
		clock.advance(13 * time.Second)
		fresh := schedulePoolItem(t, w.store, "after-cooldown", schedulePoolRoutes(), clock.now())
		if err := w.control.dispatch(context.Background(), fresh, fresh.Effects[1]); err != nil {
			t.Fatalf("dispatch after cooldown: %v", err)
		}
		waitFor(t, 5*time.Second, "the turn after the cooldown to settle", func() bool {
			turn := getItem(t, w.store, fresh.ID).Effects[1]
			return turn.Status == "completed" && turn.Outcome != nil && turn.Outcome.Confirmed
		})
		after := getItem(t, w.store, fresh.ID).Effects[1]
		if route := after.PoolRoute; route == nil || route.Model != "alpha/model" {
			t.Fatalf("after the wait lifted the turn selected %+v, want the primary alpha/model", route)
		}
	})

	t.Run("failure after a completed tool action parks and resumes", func(t *testing.T) {
		clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
		w := newPoolCapacityWorld(t, clock, schedulePoolSettings())
		tr := w.dw.transports[0]
		after := json.RawMessage(`{"roots":["t1"],"nodes":[{"id":"t1","kind":"turn"},{"id":"t1:child:1","kind":"tool","parent":"t1"}]}`)
		tr.mu.Lock()
		tr.stackResult = grantTurnStack
		tr.rawErrs = map[string]json.RawMessage{"session/prompt": capacityErrorFrame("alpha", `{"error":{"code":"plan_slots_busy"}}`)}
		tr.onRequest = func(method string) error {
			if method == "session/prompt" {
				tr.mu.Lock()
				tr.stackResult = after
				tr.mu.Unlock()
			}
			return nil
		}
		tr.mu.Unlock()

		item := w.get()
		if err := w.control.dispatch(context.Background(), item, item.Effects[1]); err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		waitFor(t, 5*time.Second, "the progressed capacity refusal to settle", func() bool {
			return scheduleHasHistory(getItem(t, w.store, item.ID), factoryEventProviderCapacity)
		})
		got := getItem(t, w.store, item.ID)
		if got.Decision != nil {
			t.Fatalf("a progressed capacity refusal raised a decision for a person: %+v", got.Decision)
		}
		if len(got.Rounds) != 1 || got.Rounds[0].ImplementEffectID != "implement-1" {
			t.Fatalf("the round was not retained: %+v", got.Rounds)
		}
		if len(got.Workers) != 1 || got.Workers[0].AgentID != "agent-s1" || got.Workers[0].SessionID != "s1" {
			t.Fatalf("the worker or session was not retained: %+v", got.Workers)
		}
		last := got.Effects[len(got.Effects)-1]
		if last.Kind != "park" || last.Status != "prepared" || last.ResumeTo != "implement" || last.Worker == nil || last.Worker.AgentID != "agent-s1" {
			t.Fatalf("the last effect is %s/%s resumeTo %q worker %+v, want the worker's park that resumes into the turn", last.Kind, last.Status, last.ResumeTo, last.Worker)
		}
	})

	t.Run("both routes at capacity keep the blocked turn queued", func(t *testing.T) {
		settings := schedulePoolSettings()
		settings.ProviderBudgets = map[string]FactoryProviderBudget{
			"alpha": {Turns: 1, CapacityErrorCodes: []string{"plan_slots_busy"}},
			"beta":  {Turns: 1},
		}
		s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if _, _, err := s.PutHostSettings(settings, ""); err != nil {
			t.Fatalf("seed host settings: %v", err)
		}
		clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
		fx := newPoolBlockEffects()
		c := NewFactoryController(s, fx, clock.now)
		defer c.Quiesce()
		first := schedulePoolItem(t, s, "first", schedulePoolRoutes(), clock.now())
		second := schedulePoolItem(t, s, "second", schedulePoolRoutes(), clock.now())
		third := schedulePoolItem(t, s, "third", schedulePoolRoutes(), clock.now())
		for _, item := range []FactoryItem{first, second} {
			dispatchPoolTurn(t, c, s, fx, item.ID)
		}
		for n, id := range []string{first.ID, second.ID} {
			want := "alpha/model"
			if n == 1 {
				want = "beta/model"
			}
			route := getItem(t, s, id).Effects[1].PoolRoute
			if route == nil || route.Model != want {
				t.Fatalf("turn %d selected %+v, want %s", n, route, want)
			}
		}
		dispatchPoolTurn(t, c, s, fx, third.ID)
		waiting := getItem(t, s, third.ID)
		if waiting.Effects[1].Status != "prepared" || waiting.Effects[1].PoolRoute != nil {
			t.Fatalf("the third turn is %s with route %+v, want it prepared with none", waiting.Effects[1].Status, waiting.Effects[1].PoolRoute)
		}
		reported := false
		for _, entry := range c.Queue().Items {
			if entry.ItemID == third.ID && entry.Waiting == "pool" {
				reported = true
			}
		}
		if !reported {
			t.Fatal("the queue did not report the blocked turn waiting for a pool route")
		}
	})
}

// poolCapacityEffects refuses the first implement turn each named provider
// admits with the typed capacity error of the route it was admitted on, and
// succeeds afterwards: a saturated route whose wait has lifted is eligible
// again. It is how a fixture swaps the operator's pool order and error code
// without any code change.
type poolCapacityEffects struct {
	mu      sync.Mutex
	obs     FactoryObservation
	fail    map[string]string // provider → capacity code to refuse once
	refused map[string]bool   // the providers whose refusal was given
	calls   []string          // the route each implement turn was admitted on
	done    chan struct{}
	entered map[string]bool
}

func newPoolCapacityEffects(fail map[string]string) *poolCapacityEffects {
	return &poolCapacityEffects{
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
		fail:    fail,
		refused: map[string]bool{},
		done:    make(chan struct{}, 16),
		entered: map[string]bool{},
	}
}

func (f *poolCapacityEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.obs, nil
}

func (f *poolCapacityEffects) Execute(ctx context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	if e.Kind != "implement" {
		return out, nil
	}
	model := ""
	if e.PoolRoute != nil {
		model = e.PoolRoute.Model
	}
	f.mu.Lock()
	f.calls = append(f.calls, model)
	provider, _, _ := parseBridgeModelRef(model)
	code, failing := f.fail[provider]
	if failing && f.refused[provider] {
		failing = false
	}
	if failing {
		f.refused[provider] = true
	}
	f.entered[e.ID] = true
	f.mu.Unlock()
	defer func() {
		select {
		case f.done <- struct{}{}:
		default:
		}
	}()
	if failing {
		return out, &FactoryProviderCapacityError{Provider: provider, Code: code, Cause: errors.New("HTTP 429")}
	}
	head := "head-" + item.ID
	out.HeadSHA, out.TreeSHA = head, "tree"
	out.Report = scheduleCompleteReport(e, head)
	return out, nil
}

func (f *poolCapacityEffects) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *poolCapacityEffects) Entered(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.entered[id]
}

func (f *poolCapacityEffects) wait(t *testing.T, what string) {
	t.Helper()
	select {
	case <-f.done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: the turn never reached the effects adapter", what)
	}
}

// TestFactoryProviderPoolSwapsProfilesThroughSettings proves the pool and the
// configured capacity code belong to the operator's configuration: swapping two
// differently named profiles through settings and approving a fresh item makes
// the new primary and its code hold, with no code change.
func TestFactoryProviderPoolSwapsProfilesThroughSettings(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	settings := FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{
			{Name: "pilot", Routes: schedulePoolRoutes()},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 1, CapacityErrorCodes: []string{"concurrency_busy"}},
			"beta":  {Turns: 1, CapacityErrorCodes: []string{"concurrency_busy"}},
		},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	fx := newPoolCapacityEffects(map[string]string{"alpha": "concurrency_busy", "beta": "concurrency_busy"})
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	// The first item is approved with alpha first, and alpha refuses it.
	first := schedulePoolItem(t, s, "first", schedulePoolRoutes(), clock.now())
	if err := c.dispatch(context.Background(), first, first.Effects[1]); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	waitFor(t, 5*time.Second, "alpha's capacity refusal to settle", func() bool {
		return scheduleHasHistory(getItem(t, s, first.ID), factoryEventProviderCapacity)
	})
	if calls := fx.Calls(); len(calls) != 1 || calls[0] != "alpha/model" {
		t.Fatalf("the first turn was admitted on %v, want the primary alpha/model", calls)
	}
	if _, held := c.providerRouteUnavailable("alpha"); !held {
		t.Fatal("alpha's route was not held after its concurrency_busy refusal")
	}
	clock.advance(time.Minute)

	// The operator swaps the order through settings and approves a fresh item.
	swapped := settings
	swapped.ProviderPools = []FactoryProviderPool{{Name: "pilot", Routes: []FactoryProviderPoolRoute{{Model: "beta/model"}, {Model: "alpha/model", Thinking: "high"}}}}
	if _, _, err := s.PutHostSettings(swapped, ""); err != nil {
		t.Fatalf("swap the host order: %v", err)
	}
	second := schedulePoolItem(t, s, "second", factoryClonePoolRoutes(swapped.ProviderPools[0].Routes), clock.now())
	if err := c.dispatch(context.Background(), second, second.Effects[1]); err != nil {
		t.Fatalf("dispatch the new primary: %v", err)
	}
	waitFor(t, 5*time.Second, "beta's capacity refusal to settle", func() bool {
		return scheduleHasHistory(getItem(t, s, second.ID), factoryEventProviderCapacity)
	})
	if calls := fx.Calls(); len(calls) != 2 || calls[1] != "beta/model" {
		t.Fatalf("the fresh item's turn was admitted on %v, want the new primary beta/model", calls)
	}
	if _, held := c.providerRouteUnavailable("beta"); !held {
		t.Fatal("beta's route was not held after its concurrency_busy refusal")
	}

	// The same item's next admission skips beta for the overflow alpha, and
	// alpha's wait had already lifted, so it succeeds.
	again := getItem(t, s, second.ID)
	if err := c.dispatch(context.Background(), again, again.Effects[1]); err != nil {
		t.Fatalf("dispatch the overflow: %v", err)
	}
	waitFor(t, 5*time.Second, "the overflow turn to settle", func() bool {
		turn := getItem(t, s, second.ID).Effects[1]
		return turn.Status == "completed" && turn.Outcome != nil && turn.Outcome.Confirmed
	})
	if calls := fx.Calls(); len(calls) != 3 || calls[2] != "alpha/model" {
		t.Fatalf("the overflow turn was admitted on %v, want alpha/model", calls)
	}
	if got := getItem(t, s, second.ID).Effects[1].PoolRoute; got == nil || got.Model != "alpha/model" {
		t.Fatalf("the overflow turn's route is %+v, want alpha/model", got)
	}
	_ = strings.TrimSpace
}

// choicePoolSettings is the host's metered-then-unlimited pool: alpha is
// metered and beta is unlimited (background lanes D1).
func choicePoolSettings(alphaTurns, betaTurns int) FactoryHostSettings {
	return FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{
			{Name: "pilot", Routes: schedulePoolRoutes()},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: alphaTurns, Kind: contract.FactoryProviderMetered},
			"beta":  {Turns: betaTurns, Kind: contract.FactoryProviderUnlimited},
		},
	}
}

// TestPooledLeafTurnTakesUnlimitedRoute pins the ordinary choice: an
// implementer turn nothing waits for runs on the unlimited route, and its
// effect and its status record the route and the reason (background lanes
// D2, D4).
func TestPooledLeafTurnTakesUnlimitedRoute(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(choicePoolSettings(4, 4), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	item := schedulePoolItem(t, s, "leaf", schedulePoolRoutes(), clock.now())
	dispatchPoolTurn(t, c, s, fx, item.ID)
	stored := getItem(t, s, item.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.Status != "dispatched" || e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" || e.PoolReason != "normal priority" {
		t.Fatalf("the leaf turn is %s on %+v with reason %q, want it dispatched on beta/model with its tier's reason", e.Status, e.PoolRoute, e.PoolReason)
	}
	api := &factoryAPI{store: s, controller: c}
	st, err := api.Status(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.Route == nil || st.Route.Model != "beta/model" || st.RouteReason != "normal priority" {
		t.Fatalf("the item's status route is %+v with reason %q, want beta/model and its tier's reason", st.Route, st.RouteReason)
	}
}

// TestPooledNeededByNormalStaysNormal pins that priority alone decides: an
// item only a normal item needs keeps its normal tier, so its turn runs on the
// unlimited route and says "normal priority" (priority routing R1, R8).
func TestPooledNeededByNormalStaysNormal(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(choicePoolSettings(4, 4), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	item := schedulePoolItem(t, s, "needed", schedulePoolRoutes(), clock.now())
	waiter := schedulePoolItem(t, s, "waiter", schedulePoolRoutes(), clock.now())
	if _, err := s.Update(waiter.ID, "queue-"+waiter.ID, waiter.Version, json.RawMessage(`{"queued":true}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.Needs = []string{item.ID}
		return nil
	}, clock.now()); err != nil {
		t.Fatalf("queue the dependent: %v", err)
	}
	dispatchPoolTurn(t, c, s, fx, item.ID)
	stored := getItem(t, s, item.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" || e.PoolReason != "normal priority" {
		t.Fatalf("the needed turn ran on %+v with reason %q, want the unlimited route and its tier's reason", e.PoolRoute, e.PoolReason)
	}
	api := &factoryAPI{store: s, controller: c}
	st, err := api.Status(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.Route == nil || st.Route.Model != "beta/model" || st.RouteReason != "normal priority" {
		t.Fatalf("the item's status route is %+v with reason %q, want beta/model and its tier's reason", st.Route, st.RouteReason)
	}
}

// TestARepairRoundKeepsItsTier pins that a repair round no longer makes a
// turn urgent: a normal item in round 2 still runs on the unlimited route and
// says "normal priority" (priority routing R1, R8).
func TestARepairRoundKeepsItsTier(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(choicePoolSettings(4, 4), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	item := schedulePoolItem(t, s, "repair", schedulePoolRoutes(), clock.now())
	if _, err := s.Update(item.ID, "repair-round-"+item.ID, item.Version, json.RawMessage(`{"repair":true}`), func(dst *FactoryItem) error {
		dst.Effects[1].Round = 2
		return nil
	}, clock.now()); err != nil {
		t.Fatalf("make the turn a repair: %v", err)
	}
	item = getItem(t, s, item.ID)
	dispatchPoolTurn(t, c, s, fx, item.ID)
	stored := getItem(t, s, item.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" || e.PoolReason != "normal priority" {
		t.Fatalf("the repair turn ran on %+v with reason %q, want the unlimited route and its normal tier", e.PoolRoute, e.PoolReason)
	}
}

// TestANormalTurnRunsExtraWhenTheQuotaIsHigh pins extra slower work: with the
// unlimited provider's one full-speed lane held and the metered provider over
// its spill percentage, a normal turn still runs as extra work on the
// unlimited provider, up to its top limit, and says so (priority routing R3,
// R8).
func TestANormalTurnRunsExtraWhenTheQuotaIsHigh(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	settings := choicePoolSettings(4, 4)
	settings.ProviderBudgets["beta"] = FactoryProviderBudget{Turns: 4, FullSpeedTurns: 1, Kind: contract.FactoryProviderUnlimited}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	usage := newPlanUsageStub(reading("alpha", "week", 0.6, time.Hour, clock.now()))
	c.SetPlanUsage(usage.seam())

	holder := schedulePoolItem(t, s, "holder", schedulePoolRoutes(), clock.now())
	dispatchPoolTurn(t, c, s, fx, holder.ID)
	if held := getItem(t, s, holder.ID).Effects[1]; held.PoolRoute == nil || held.PoolRoute.Model != "beta/model" {
		t.Fatalf("the holder ran on %+v, want the full-speed beta/model", held.PoolRoute)
	}

	extra := schedulePoolItem(t, s, "extra", schedulePoolRoutes(), clock.now())
	dispatchPoolTurn(t, c, s, fx, extra.ID)
	stored := getItem(t, s, extra.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.Status != "dispatched" || e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" || e.PoolReason != "normal priority, on a busy provider" {
		t.Fatalf("the normal turn is %s on %+v with reason %q, want extra work on beta/model", e.Status, e.PoolRoute, e.PoolReason)
	}
}

// TestAnApprovedPoolNoProviderTakesStillRuns pins the R5 fallback: when a
// later settings change leaves an approved item with no route whose provider
// takes its tier, the whole approved list is used rather than waiting for
// ever.
func TestAnApprovedPoolNoProviderTakesStillRuns(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	settings := FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{
			{Name: "pilot", Routes: []FactoryProviderPoolRoute{
				{Model: "alpha/model"},
				{Model: "beta/model"},
				{Model: "gamma/model"},
			}},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered, Priorities: []string{contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh}},
			"beta":  {Turns: 4, Kind: contract.FactoryProviderUnlimited, Priorities: []string{contract.FactoryPriorityLow}},
			"gamma": {Turns: 4, Kind: contract.FactoryProviderMetered, Priorities: []string{contract.FactoryPriorityNormal}},
		},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	// The approval froze alpha and beta, neither of which takes normal work.
	routes := []FactoryProviderPoolRoute{{Model: "alpha/model"}, {Model: "beta/model"}}
	item := schedulePoolItem(t, s, "stale", routes, clock.now())
	dispatchPoolTurn(t, c, s, fx, item.ID)
	stored := getItem(t, s, item.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.Status != "dispatched" || e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" {
		t.Fatalf("the stale-tier turn is %s on %+v, want it still dispatched on beta/model", e.Status, e.PoolRoute)
	}
}

// TestPooledOrdinaryTurnWaitsOverSpill pins the spill rule: with the
// unlimited route full and the metered route at 60 percent, an ordinary turn
// may not spill and waits for its pool, while an urgent turn still takes the
// metered route (background lanes D2, D3).
func TestPooledOrdinaryTurnWaitsOverSpill(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(choicePoolSettings(4, 1), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	usage := newPlanUsageStub(reading("alpha", "week", 0.6, time.Hour, clock.now()))
	c.SetPlanUsage(usage.seam())

	// The full unlimited lane is held by one dispatched turn.
	holder := schedulePoolItem(t, s, "holder", schedulePoolRoutes(), clock.now())
	dispatchPoolTurn(t, c, s, fx, holder.ID)
	held := getItem(t, s, holder.ID).Effects[1]
	if held.PoolRoute == nil || held.PoolRoute.Model != "beta/model" {
		t.Fatalf("the holder ran on %+v, want the unlimited beta/model", held.PoolRoute)
	}

	ordinary := schedulePoolItem(t, s, "ordinary", schedulePoolRoutes(), clock.now())
	dispatchPoolTurn(t, c, s, fx, ordinary.ID)
	waiting := getItem(t, s, ordinary.ID)
	last := waiting.Effects[1]
	if last.Status != "prepared" || last.PoolRoute != nil || last.PoolReason != "" {
		t.Fatalf("the ordinary turn is %s on %+v with reason %q, want it prepared with no route or reason", last.Status, last.PoolRoute, last.PoolReason)
	}
	poolWaiting := false
	for _, entry := range c.Queue().Items {
		if entry.ItemID == ordinary.ID && entry.Waiting == "pool" {
			poolWaiting = true
		}
	}
	if !poolWaiting {
		t.Fatalf("the queue does not report the ordinary item waiting for a pool route: %+v", c.Queue().Items)
	}

	urgent := schedulePoolItem(t, s, "urgent", schedulePoolRoutes(), clock.now())
	if _, err := s.Update(urgent.ID, "priority-"+urgent.ID, urgent.Version, json.RawMessage(`{"priority":true}`), func(dst *FactoryItem) error {
		dst.Priority = contract.FactoryPriorityHigh
		return nil
	}, clock.now()); err != nil {
		t.Fatalf("raise the priority: %v", err)
	}
	urgent = getItem(t, s, urgent.ID)
	if err := c.dispatch(context.Background(), urgent, urgent.Effects[len(urgent.Effects)-1]); err != nil {
		t.Fatalf("dispatch the urgent turn: %v", err)
	}
	waitFor(t, 5*time.Second, "the urgent turn to reach the effects adapter", func() bool { return fx.Entered(urgent.Effects[len(urgent.Effects)-1].ID) })
	dispatched := getItem(t, s, urgent.ID).Effects[len(urgent.Effects)-1]
	if dispatched.PoolRoute == nil || dispatched.PoolRoute.Model != "alpha/model" || dispatched.PoolReason != "high priority" {
		t.Fatalf("the urgent turn ran on %+v with reason %q, want the metered alpha/model and its priority", dispatched.PoolRoute, dispatched.PoolReason)
	}
}

// TestCapacityRefusalClearsPoolReason pins the refusal's release: a capacity
// refusal clears the selected route and its reason together, so the next
// admission selects again (background lanes D4).
func TestCapacityRefusalClearsPoolReason(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	// Both routes are metered, so the approved order holds and the ordinary
	// turn takes the first alpha route, whose configured code refuses it.
	w := newPoolCapacityWorld(t, clock, schedulePoolSettings())
	tr := w.dw.transports[0]
	tr.mu.Lock()
	tr.stackResult = grantTurnStack
	tr.rawErrs = map[string]json.RawMessage{"session/prompt": capacityErrorFrame("alpha", `{"error":{"code":"plan_slots_busy"}}`)}
	tr.mu.Unlock()

	item := w.get()
	if err := w.control.dispatch(context.Background(), item, item.Effects[1]); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	waitFor(t, 5*time.Second, "the capacity refusal to settle", func() bool {
		return scheduleHasHistory(getItem(t, w.store, item.ID), factoryEventProviderCapacity)
	})
	got := getItem(t, w.store, item.ID)
	turn := got.Effects[1]
	if turn.Status != "prepared" || turn.PoolRoute != nil || turn.PoolReason != "" {
		t.Fatalf("the refused turn is %s on %+v with reason %q, want it prepared with the route and reason cleared", turn.Status, turn.PoolRoute, turn.PoolReason)
	}
}

// schedulePooledReviewItem journals one approved item whose newest effect is a
// prepared reviewer turn bound to a live reviewer, with the reviewer routes the
// approval froze. The implementer routes are frozen too, so a test sees the
// review choose the reviewer pool rather than the implementer's.
func schedulePooledReviewItem(t *testing.T, s *FactoryStore, name string, reviewerRoutes []FactoryProviderPoolRoute, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	req.Config.ImplementerPool = "pilot"
	req.Config.ReviewerPool = "pilot"
	req.Config.ReviewerRouting = factoryModelRouting("test/model", "")
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "reviewer-" + name, SessionID: "review-session-" + name, Role: "reviewer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape-review-"+created.ID, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "reviewing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{
			Revision:              1,
			Plan:                  req.Plan,
			Spec:                  req.Spec,
			PlanHash:              FactoryPlanHash(req.Plan, req.Spec),
			Config:                req.Config,
			ApprovedAt:            now,
			ImplementerPoolRoutes: schedulePoolRoutes(),
			ReviewerPoolRoutes:    factoryClonePoolRoutes(reviewerRoutes),
		}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-0", HeadSHA: "head", BaseSHA: "base", StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "review", Status: "prepared", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head", Worker: &w, CreatedAt: now},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// newReviewCapacityWorld is newPoolCapacityWorld shaped for a reviewer turn:
// the same journal, live worker and production effects, with the review turn
// prepared and the reviewer pool frozen on the approval.
func newReviewCapacityWorld(t *testing.T, clock *safeClock, settings FactoryHostSettings) *refusalWorld {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatalf("open the factory journal: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, _, err := store.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed the host settings: %v", err)
	}
	created, err := store.Create(factoryReq(), clock.now())
	if err != nil {
		t.Fatalf("create the item: %v", err)
	}
	dw := newDelegatedWorkers(t, created.ID, "s1")
	dw.workers[0].Role = "reviewer"
	if agent, ok := dw.fleet.ws.Agent(dw.workers[0].AgentID); ok {
		agent.FactoryRole = "reviewer"
		if err := dw.fleet.ws.PutAgent(agent); err != nil {
			t.Fatalf("mark the worker a reviewer: %v", err)
		}
	}
	w := dw.workers[0]
	req := factoryReq()
	req.Config.TargetBranch = "main"
	req.Config.ImplementerPool = "pilot"
	req.Config.ReviewerPool = "pilot"
	req.Config.ReviewerRouting = factoryModelRouting("test/model", "")
	item, err := store.Update(created.ID, "shape-"+created.ID, created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "reviewing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Approvals = []FactoryApproval{{
			Revision:              1,
			Plan:                  req.Plan,
			Spec:                  req.Spec,
			PlanHash:              FactoryPlanHash(req.Plan, req.Spec),
			Config:                req.Config,
			ApprovedAt:            clock.now(),
			ImplementerPoolRoutes: schedulePoolRoutes(),
			ReviewerPoolRoutes:    schedulePoolRoutes(),
		}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", HeadSHA: "head", BaseSHA: "base", StartedAt: clock.now()}}
		dst.Effects = []FactoryEffect{
			{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", Outcome: &FactoryOutcome{EffectID: "spawn", Confirmed: true, Worker: &w}},
			{ID: "review-1", Kind: "review", Status: "prepared", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head", Worker: &w, CreatedAt: clock.now()},
		}
		return nil
	}, clock.now())
	if err != nil {
		t.Fatalf("shape the item: %v", err)
	}
	dw.item = item
	control := NewFactoryController(store, NewFactoryEffects(dw.fleet), clock.now)
	dw.fleet.SetFactoryController(control)
	return &refusalWorld{t: t, store: store, dw: dw, control: control, item: item}
}

// TestAReviewTakesTheUnlimitedRouteAtNormalPriority pins R9: a normal review
// turn draws from its own pool by the same rules as an implementer turn, so it
// runs on the unlimited route and records why.
func TestAReviewTakesTheUnlimitedRouteAtNormalPriority(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(choicePoolSettings(4, 4), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	item := schedulePooledReviewItem(t, s, "review-normal", schedulePoolRoutes(), clock.now())
	dispatchPoolTurn(t, c, s, fx, item.ID)
	stored := getItem(t, s, item.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.Status != "dispatched" || e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" || e.PoolReason != "normal priority" {
		t.Fatalf("the review turn is %s on %+v with reason %q, want beta/model and its normal tier", e.Status, e.PoolRoute, e.PoolReason)
	}
}

// TestAReviewAtHighPriorityTakesTheFirstRoute pins R2 for a review: a high
// priority turn takes the pool's routes in its approved order.
func TestAReviewAtHighPriorityTakesTheFirstRoute(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(choicePoolSettings(4, 4), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	item := schedulePooledReviewItem(t, s, "review-high", schedulePoolRoutes(), clock.now())
	if _, err := s.Update(item.ID, "priority-"+item.ID, item.Version, json.RawMessage(`{"priority":true}`), func(dst *FactoryItem) error {
		dst.Priority = contract.FactoryPriorityHigh
		return nil
	}, clock.now()); err != nil {
		t.Fatalf("raise the priority: %v", err)
	}
	item = getItem(t, s, item.ID)
	dispatchPoolTurn(t, c, s, fx, item.ID)
	stored := getItem(t, s, item.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.Status != "dispatched" || e.PoolRoute == nil || e.PoolRoute.Model != "alpha/model" || e.PoolReason != "high priority" {
		t.Fatalf("the high priority review is %s on %+v with reason %q, want alpha/model and high priority", e.Status, e.PoolRoute, e.PoolReason)
	}
}

// TestReviewsAndBuildsShareAProvidersLanes pins that a review turn and a build
// turn on one provider share its lanes: the implementer's reservation holds one
// of alpha's one lane, so the review turn overflows to beta.
func TestReviewsAndBuildsShareAProvidersLanes(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(choicePoolSettings(1, 1), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	build := schedulePoolItem(t, s, "build", schedulePoolRoutes(), clock.now())
	if _, err := s.Update(build.ID, "priority-"+build.ID, build.Version, json.RawMessage(`{"priority":true}`), func(dst *FactoryItem) error {
		dst.Priority = contract.FactoryPriorityHigh
		return nil
	}, clock.now()); err != nil {
		t.Fatalf("raise the build priority: %v", err)
	}
	build = getItem(t, s, build.ID)
	dispatchPoolTurn(t, c, s, fx, build.ID)
	built := getItem(t, s, build.ID).Effects[len(getItem(t, s, build.ID).Effects)-1]
	if built.PoolRoute == nil || built.PoolRoute.Model != "alpha/model" {
		t.Fatalf("the build ran on %+v, want alpha/model", built.PoolRoute)
	}

	review := schedulePooledReviewItem(t, s, "review", schedulePoolRoutes(), clock.now())
	if _, err := s.Update(review.ID, "priority-"+review.ID, review.Version, json.RawMessage(`{"priority":true}`), func(dst *FactoryItem) error {
		dst.Priority = contract.FactoryPriorityHigh
		return nil
	}, clock.now()); err != nil {
		t.Fatalf("raise the review priority: %v", err)
	}
	review = getItem(t, s, review.ID)
	dispatchPoolTurn(t, c, s, fx, review.ID)
	reviewed := getItem(t, s, review.ID).Effects[len(getItem(t, s, review.ID).Effects)-1]
	if reviewed.PoolRoute == nil || reviewed.PoolRoute.Model != "beta/model" {
		t.Fatalf("the review ran on %+v, want the overflow beta/model because alpha's lane is held by the build", reviewed.PoolRoute)
	}
}

// TestAReviewRefusedForCapacityTriesTheNextRoute pins that a review turn a
// provider refuses for capacity releases the route and the next admission takes
// the next route of the reviewer pool.
func TestAReviewRefusedForCapacityTriesTheNextRoute(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	w := newReviewCapacityWorld(t, clock, schedulePoolSettings())
	tr := w.dw.transports[0]
	tr.mu.Lock()
	tr.stackResult = grantTurnStack
	tr.rawErrs = map[string]json.RawMessage{"session/prompt": capacityErrorFrame("alpha", `{"error":{"code":"plan_slots_busy"}}`)}
	tr.mu.Unlock()

	item := w.get()
	if err := w.control.dispatch(context.Background(), item, item.Effects[1]); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	waitFor(t, 5*time.Second, "the capacity refusal to settle", func() bool {
		return scheduleHasHistory(getItem(t, w.store, item.ID), factoryEventProviderCapacity)
	})
	refused := getItem(t, w.store, item.ID).Effects[1]
	if refused.Status != "prepared" || refused.PoolRoute != nil || refused.PoolReason != "" {
		t.Fatalf("the refused review is %s on %+v with reason %q, want it prepared with route and reason cleared", refused.Status, refused.PoolRoute, refused.PoolReason)
	}

	tr.mu.Lock()
	tr.rawErrs = nil
	tr.mu.Unlock()
	again := getItem(t, w.store, item.ID)
	if err := w.control.dispatch(context.Background(), again, again.Effects[1]); err != nil {
		t.Fatalf("dispatch the overflow review: %v", err)
	}
	waitFor(t, 5*time.Second, "the overflow review to settle", func() bool {
		turn := getItem(t, w.store, item.ID).Effects[1]
		return turn.Status == "completed" && turn.Outcome != nil && turn.Outcome.Confirmed
	})
	settled := getItem(t, w.store, item.ID).Effects[1]
	if settled.PoolRoute == nil || settled.PoolRoute.Model != "beta/model" {
		t.Fatalf("the next admission selected %+v, want the overflow beta/model", settled.PoolRoute)
	}
}

// TestAReviewWaitsOnlyWhenItsWholePoolIsPaused pins that a review fails over to
// a healthy route of its pool and waits only when every route is paused.
func TestAReviewWaitsOnlyWhenItsWholePoolIsPaused(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	reviewer := FactoryWorker{AgentID: "reviewer-wait", SessionID: "review-wait-session", Role: "reviewer", SpawnEffectID: "review-wait-1"}
	item := FactoryItem{
		ID:    "review-wait",
		State: "reviewing",
		Approvals: []FactoryApproval{{
			Revision:           1,
			Config:             FactoryConfig{ReviewerPool: "pilot"},
			ReviewerPoolRoutes: schedulePoolRoutes(),
		}},
		Workers: []FactoryWorker{reviewer},
		Effects: []FactoryEffect{
			{ID: "review-wait-1", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "review-wait-1", Confirmed: true, Worker: &reviewer}},
			{ID: "review-wait-2", Kind: "review", Status: "prepared", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1, Worker: &reviewer},
		},
	}
	c.pauseProvider("other", &FactoryProviderLimitedError{Provider: "alpha", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	if provider, _, waiting := c.providerWait(item); waiting {
		t.Fatalf("a review with a healthy overflow route waits on %q", provider)
	}
	c.pauseProvider("other", &FactoryProviderLimitedError{Provider: "beta", RetryAfter: 3 * time.Minute, Cause: errors.New("HTTP 429")})
	if _, _, waiting := c.providerWait(item); !waiting {
		t.Fatal("a review whose whole pool is paused does not wait")
	}
}

// TestAReviewerSpawnDrawsFromTheReviewerPool pins that a spawn or resume checks
// the pool of the worker it starts, not the pool of the last effect: after an
// implementer park, a reviewer spawn belongs to the reviewer's pool.
func TestAReviewerSpawnDrawsFromTheReviewerPool(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	usage := newPlanUsageStub()
	c := NewFactoryController(nil, nil, clock.now)
	c.SetPlanUsage(usage.seam())
	implementer := FactoryWorker{AgentID: "impl", Role: "implementer"}
	item := FactoryItem{
		ID:    "spawn-reviewer-pool",
		State: "checking",
		Approvals: []FactoryApproval{{
			Revision:              1,
			Config:                FactoryConfig{ImplementerPool: "pilot", ReviewerPool: "pilot"},
			ImplementerPoolRoutes: []FactoryProviderPoolRoute{{Model: "beta/model"}},
			ReviewerPoolRoutes:    []FactoryProviderPoolRoute{{Model: "alpha/model"}},
		}},
		Workers: []FactoryWorker{implementer},
		Effects: []FactoryEffect{{
			ID: "park", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &implementer,
		}},
	}
	usage.set(reading("alpha", "week", 0.98, 40*time.Minute, clock.at))
	usage.set(reading("beta", "week", 0.10, 40*time.Minute, clock.at))
	if hold, held := c.providerHeld(item, "spawn", "reviewer"); !held {
		t.Fatalf("a reviewer spawn was not held on the full reviewer pool: %+v", hold)
	}
	if hold, held := c.providerHeld(item, "spawn", "implementer"); held {
		t.Fatalf("an implementer spawn was held on the reviewer pool: %+v", hold)
	}
}

// TestAReviewerParkDoesNotBlockTheImplementerTurn pins that providerWait reads
// the step the item would run next: after a reviewer park, a paused reviewer
// pool does not hold the implementer's repair, while a paused implementer pool
// does.
func TestAReviewerParkDoesNotBlockTheImplementerTurn(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	route := func(model string) json.RawMessage {
		return json.RawMessage(`{"model":"` + model + `"}`)
	}
	conf := FactoryConfig{
		ImplementerPool:    "pilot",
		ReviewerPool:       "pilot",
		ImplementerRouting: route("beta/model"),
		ReviewerRouting:    route("alpha/model"),
	}
	item := FactoryItem{
		ID:    "reviewer-park-implementer",
		State: "reviewing",
		Approvals: []FactoryApproval{
			{
				Revision:              1,
				Config:                conf,
				ImplementerPoolRoutes: []FactoryProviderPoolRoute{{Model: "beta/model"}},
				ReviewerPoolRoutes:    []FactoryProviderPoolRoute{{Model: "alpha/model"}},
			},
			{
				Revision:              2,
				Config:                conf,
				ImplementerPoolRoutes: []FactoryProviderPoolRoute{{Model: "beta/model"}},
				ReviewerPoolRoutes:    []FactoryProviderPoolRoute{{Model: "alpha/model"}},
			},
		},
		Rounds:  []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head", BaseSHA: "base"}},
		Workers: []FactoryWorker{{AgentID: "impl", Role: "implementer"}, {AgentID: "rev", Role: "reviewer"}},
		Effects: []FactoryEffect{{ID: "park-review", Kind: "park", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1}},
	}
	if kind, role := c.factoryNextWorkerTurn(item); kind != "resume" && kind != "spawn" || role != "implementer" {
		t.Fatalf("the next worker turn after a reviewer park is %q/%q, want an implementer step", kind, role)
	}
	c.pauseProvider("other", &FactoryProviderLimitedError{Provider: "alpha", RetryAfter: 2 * time.Minute, Cause: errors.New("HTTP 429")})
	if provider, _, waiting := c.providerWait(item); waiting {
		t.Fatalf("the implementer's repair waited on the paused reviewer pool %q", provider)
	}
	c.pauseProvider("other", &FactoryProviderLimitedError{Provider: "beta", RetryAfter: 3 * time.Minute, Cause: errors.New("HTTP 429")})
	if provider, _, waiting := c.providerWait(item); !waiting || provider != "beta" {
		t.Fatalf("the implementer's repair did not wait on its own paused pool: provider %q waiting %v", provider, waiting)
	}
}

// TestTheItemsStatusNamesTheReviewersRoute pins that the item's status reports
// the review turn's selected route and reason.
func TestTheItemsStatusNamesTheReviewersRoute(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(choicePoolSettings(4, 4), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := schedulePooledReviewItem(t, s, "review-status", schedulePoolRoutes(), clock.now())
	dispatchPoolTurn(t, c, s, fx, item.ID)
	api := &factoryAPI{store: s, controller: c}
	st, err := api.Status(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.Route == nil || st.Route.Model != "beta/model" || st.RouteReason != "normal priority" {
		t.Fatalf("the item's status route is %+v with reason %q, want beta/model and normal priority", st.Route, st.RouteReason)
	}
}

// TestAnItemWithNoReviewerPoolReviewsAsToday pins that a review with no
// reviewer pool selected keeps today's pinned reviewer route and takes no pool
// route.
func TestAnItemWithNoReviewerPoolReviewsAsToday(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(choicePoolSettings(4, 4), ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := schedulePooledReviewItem(t, s, "review-pinned", nil, clock.now())
	dispatchPoolTurn(t, c, s, fx, item.ID)
	stored := getItem(t, s, item.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.Status != "dispatched" || e.PoolRoute != nil || e.PoolReason != "" {
		t.Fatalf("a review with no reviewer pool is %s on %+v with reason %q, want it dispatched with no pool route", e.Status, e.PoolRoute, e.PoolReason)
	}
}

// TestAnOrderChangeAppliesToApprovedWork pins R18: the order is read when a
// turn starts, so the next turn of an already approved item uses a new order.
func TestAnOrderChangeAppliesToApprovedWork(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	settings := FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{
			{Name: "pilot", Routes: schedulePoolRoutes()},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered},
			"beta":  {Turns: 4, Kind: contract.FactoryProviderMetered},
		},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	item := schedulePoolItem(t, s, "ordered-turn", schedulePoolRoutes(), clock.now())
	dispatchPoolTurn(t, c, s, fx, item.ID)
	first := getItem(t, s, item.ID).Effects[1]
	if first.PoolRoute == nil || first.PoolRoute.Model != "alpha/model" {
		t.Fatalf("the first turn ran on %+v, want the pool order's alpha/model", first.PoolRoute)
	}

	// The host states a new normal order after the approval; the item's frozen
	// routes are unchanged.
	settings.ProviderPools = []FactoryProviderPool{{
		Name:   "pilot",
		Routes: schedulePoolRoutes(),
		Orders: map[string][]string{
			contract.FactoryPriorityNormal: {"beta/model", "alpha/model"},
		},
	}}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("update the host order: %v", err)
	}
	stored := getItem(t, s, item.ID)
	if _, err := s.Update(item.ID, "append-second-turn", stored.Version, json.RawMessage(`{"second":true}`), func(dst *FactoryItem) error {
		firstEffect := &dst.Effects[1]
		firstEffect.Status = "completed"
		firstEffect.Outcome = &FactoryOutcome{EffectID: firstEffect.ID, Confirmed: true}
		w := dst.Workers[0]
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "second-implement", Kind: "implement", Status: "prepared", WorkerRole: "implementer",
			Round: 2, ApprovalRevision: 1, ExpectedBase: "base", Worker: &w, CreatedAt: clock.now(),
		})
		return nil
	}, clock.now()); err != nil {
		t.Fatalf("append the next turn: %v", err)
	}
	dispatchPoolTurn(t, c, s, fx, item.ID)
	stored = getItem(t, s, item.ID)
	second := stored.Effects[len(stored.Effects)-1]
	if second.Status != "dispatched" || second.PoolRoute == nil || second.PoolRoute.Model != "beta/model" {
		t.Fatalf("the next turn is %s on %+v, want the new order's beta/model", second.Status, second.PoolRoute)
	}
}

// TestAReviewFollowsItsOwnPoolsOrder pins R9 and R15 to R17: a review uses the
// order of its reviewer pool, not the implementer pool's.
func TestAReviewFollowsItsOwnPoolsOrder(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	settings := FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{
			{Name: "implementers", Routes: schedulePoolRoutes()},
			{Name: "reviewers", Routes: schedulePoolRoutes(), Orders: map[string][]string{
				contract.FactoryPriorityNormal: {"beta/model", "alpha/model"},
			}},
		},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 4, Kind: contract.FactoryProviderMetered},
			"beta":  {Turns: 4, Kind: contract.FactoryProviderMetered},
		},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	req := factoryReq()
	req.RequestID = "create-review-order"
	req.Title = "review-order"
	req.Config.TargetBranch = "main"
	req.Config.ImplementerPool = "implementers"
	req.Config.ReviewerPool = "reviewers"
	req.Config.ReviewerRouting = factoryModelRouting("test/model", "")
	created, err := s.Create(req, clock.now())
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "reviewer-order", SessionID: "review-order", Role: "reviewer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape-review-order", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "reviewing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = clock.now()
		dst.Approvals = []FactoryApproval{{
			Revision:              1,
			Plan:                  req.Plan,
			Spec:                  req.Spec,
			PlanHash:              FactoryPlanHash(req.Plan, req.Spec),
			Config:                req.Config,
			ApprovedAt:            clock.now(),
			ImplementerPoolRoutes: schedulePoolRoutes(),
			ReviewerPoolRoutes:    schedulePoolRoutes(),
		}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-0", HeadSHA: "head", BaseSHA: "base", StartedAt: clock.now()}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, CreatedAt: clock.now(), Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "review", Status: "prepared", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head", Worker: &w, CreatedAt: clock.now()},
		}
		return nil
	}, clock.now())
	if err != nil {
		t.Fatal(err)
	}
	dispatchPoolTurn(t, c, s, fx, item.ID)
	stored := getItem(t, s, item.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.Status != "dispatched" || e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" {
		t.Fatalf("the review is %s on %+v, want the reviewer pool order's beta/model", e.Status, e.PoolRoute)
	}
}

// TestTheReasonNamesTheProviderWithNoRoom pins R19: a turn that did not get
// the first provider in its order records that provider in its reason.
func TestTheReasonNamesTheProviderWithNoRoom(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	settings := FactoryHostSettings{
		Lanes: 12,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: schedulePoolRoutes(),
			Orders: map[string][]string{
				contract.FactoryPriorityHigh: {"alpha/model", "beta/model"},
			},
		}},
		ProviderBudgets: map[string]FactoryProviderBudget{
			"alpha": {Turns: 1, Kind: contract.FactoryProviderMetered},
			"beta":  {Turns: 4, Kind: contract.FactoryProviderMetered},
		},
	}
	if _, _, err := s.PutHostSettings(settings, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)}
	fx := newPoolBlockEffects()
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()

	first := schedulePoolItem(t, s, "first-high", schedulePoolRoutes(), clock.now())
	second := schedulePoolItem(t, s, "second-high", schedulePoolRoutes(), clock.now())
	for _, id := range []string{first.ID, second.ID} {
		stored := getItem(t, s, id)
		if _, err := s.Update(id, "high-"+id, stored.Version, json.RawMessage(`{"high":true}`), func(dst *FactoryItem) error {
			dst.Priority = contract.FactoryPriorityHigh
			return nil
		}, clock.now()); err != nil {
			t.Fatalf("set %s high: %v", id, err)
		}
	}
	dispatchPoolTurn(t, c, s, fx, first.ID)
	dispatchPoolTurn(t, c, s, fx, second.ID)
	stored := getItem(t, s, second.ID)
	e := stored.Effects[len(stored.Effects)-1]
	if e.Status != "dispatched" || e.PoolRoute == nil || e.PoolRoute.Model != "beta/model" {
		t.Fatalf("the second high turn is %s on %+v, want beta/model with alpha full", e.Status, e.PoolRoute)
	}
	if want := "high priority, alpha had no room"; e.PoolReason != want {
		t.Fatalf("reason = %q, want %q", e.PoolReason, want)
	}
}

// TestItemPoolRouteIsTheNewestTurns proves the status names only the route the
// item's newest implement or review turn drew: a turn after a pool turn that
// drew from no pool, as a pinned item's does, reports no route and no reason,
// and the reverse order reports the route.
func TestItemPoolRouteIsTheNewestTurns(t *testing.T) {
	route := &FactoryProviderPoolRoute{Model: "alpha/model", Thinking: "high"}
	pinnedAfterPool := FactoryItem{ID: "i1", Effects: []FactoryEffect{
		{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", PoolRoute: route, PoolReason: "the only route"},
		{ID: "implement-2", Kind: "implement", Status: "completed", WorkerRole: "implementer", PoolReason: "pinned"},
	}}
	if got := factoryItemPoolRoute(pinnedAfterPool); got != nil {
		t.Fatalf("route = %+v, want nil: the newest turn drew from no pool", got)
	}
	if got := factoryItemPoolReason(pinnedAfterPool); got != "" {
		t.Fatalf("reason = %q, want none: the newest turn drew from no pool", got)
	}

	poolAfterPinned := FactoryItem{ID: "i2", Effects: []FactoryEffect{
		{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", PoolReason: "pinned"},
		{ID: "implement-2", Kind: "implement", Status: "completed", WorkerRole: "implementer", PoolRoute: route, PoolReason: "the only route"},
	}}
	got := factoryItemPoolRoute(poolAfterPinned)
	if got == nil || *got != *route {
		t.Fatalf("route = %+v, want %+v", got, route)
	}
	if got := factoryItemPoolReason(poolAfterPinned); got != "the only route" {
		t.Fatalf("reason = %q, want %q", got, "the only route")
	}
}

// TestItemPoolRouteSkipsOtherSteps proves steps that are not implement or
// review steps — publish, park — do not hide the newest pooled turn's route.
func TestItemPoolRouteSkipsOtherSteps(t *testing.T) {
	route := &FactoryProviderPoolRoute{Model: "alpha/model", Thinking: "high"}
	item := FactoryItem{ID: "i1", Effects: []FactoryEffect{
		{ID: "implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", PoolRoute: route, PoolReason: "the only route"},
		{ID: "publish", Kind: "publish", Status: "completed", WorkerRole: "implementer"},
		{ID: "park", Kind: "park", Status: "completed", WorkerRole: "reviewer"},
	}}
	got := factoryItemPoolRoute(item)
	if got == nil || *got != *route {
		t.Fatalf("route = %+v, want %+v", got, route)
	}
	if got := factoryItemPoolReason(item); got != "the only route" {
		t.Fatalf("reason = %q, want %q", got, "the only route")
	}
}

// TestItemPoolRouteKeepsTurnRoutePastRouteLessSpawn proves an implementer spawn
// that drew no pool route — a spawn on the Marshal models — leaves the newest
// turn's route standing: the item is still on its pool while the worker starts.
func TestItemPoolRouteKeepsTurnRoutePastRouteLessSpawn(t *testing.T) {
	route := &FactoryProviderPoolRoute{Model: "alpha/model", Thinking: "high"}
	item := FactoryItem{ID: "i1", Effects: []FactoryEffect{
		{ID: "implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", PoolRoute: route, PoolReason: "the only route"},
		{ID: "spawn", Kind: "spawn", Status: "completed", WorkerRole: "implementer"},
	}}
	got := factoryItemPoolRoute(item)
	if got == nil || *got != *route {
		t.Fatalf("route = %+v, want %+v", got, route)
	}
	if got := factoryItemPoolReason(item); got != "the only route" {
		t.Fatalf("reason = %q, want %q", got, "the only route")
	}
}
