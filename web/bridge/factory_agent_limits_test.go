package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// agentLimitChildError is the error object the bridge receives for a worker
// turn an external agent's account refused, as internal/acp sends it: a JSON-RPC
// server error whose data carries the structured agentLimit.
func agentLimitChildError(agent, model string, reset time.Time) *childError {
	limit := map[string]any{
		"agent":     agent,
		"exhausted": true,
	}
	if model != "" {
		limit["model"] = model
	}
	if !reset.IsZero() {
		limit["resetsAt"] = reset.UTC().Format(time.RFC3339Nano)
	}
	data, err := json.Marshal(map[string]any{"agentLimit": limit})
	if err != nil {
		panic(err)
	}
	title := "Claude Agent"
	return &childError{
		Code:    -32000,
		Message: "server error: turn failed: " + title + " has reached its usage limit: You've hit your limit · resets 1am",
		Data:    data,
	}
}

// agentLimitFrame is agentLimitChildError as a raw JSON error object on the
// wire, the shape the worker's process answers session/prompt with.
func agentLimitFrame(agent, model string, reset time.Time) json.RawMessage {
	e := agentLimitChildError(agent, model, reset)
	raw, err := json.Marshal(e)
	if err != nil {
		panic(err)
	}
	return raw
}

// agentRoute is a route that names an external agent, with an optional model
// option.
func agentRoute(agent, model string) json.RawMessage {
	route := map[string]any{"agent": agent}
	if model != "" {
		route["options"] = map[string]any{"model": model}
	}
	raw, err := json.Marshal(route)
	if err != nil {
		panic(err)
	}
	return raw
}

// routedItem is a queued item whose approved implementer route names agent and
// optionally model.
func agentRoutedItem(id, agent, model string) FactoryItem {
	return FactoryItem{
		ID:    id,
		State: "queued",
		Approvals: []FactoryApproval{{
			Revision: 1,
			Config:   FactoryConfig{ImplementerRouting: agentRoute(agent, model)},
		}},
	}
}

// TestAnAgentLimitPausesTheAgentUntilItResets drives the production worker
// adapter with the agent-limit frame: the turn is not uncertain and nobody is
// asked. The agent is paused until a minute after the reset it named, the round
// is given back and the worker's park is prepared.
func TestAnAgentLimitPausesTheAgentUntilItResets(t *testing.T) {
	w := newRefusalWorld(t)
	reset := time.Now().Add(3 * time.Hour)
	tr := w.dw.transports[0]
	tr.mu.Lock()
	tr.rawErrs = map[string]json.RawMessage{"session/prompt": agentLimitFrame("claude", "", reset)}
	tr.mu.Unlock()

	item := w.get()
	if err := w.control.dispatch(context.Background(), item, item.Effects[len(item.Effects)-1]); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	waitFor(t, 5*time.Second, "the limited turn to settle", func() bool {
		return w.get().Effects[1].Status != "dispatched"
	})
	got := w.get()
	if got.Decision != nil {
		t.Fatalf("an agent limit raised a decision for a person: %+v", got.Decision)
	}
	turn := got.Effects[1]
	if turn.Status != "completed" || turn.Outcome == nil || !strings.Contains(turn.Outcome.Error, `provider "agent:claude" limited the implement turn`) {
		t.Fatalf("the limited turn is %s/%s with outcome %+v, want it completed as stopped by the limit", turn.ID, turn.Status, turn.Outcome)
	}
	if len(got.Rounds) != 0 {
		t.Fatalf("the round the limited turn opened was kept: %+v", got.Rounds)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "park" || last.Status != "prepared" || last.ResumeTo != "implement" || last.Worker == nil {
		t.Fatalf("the last effect is %s/%s resumeTo %q worker %+v, want the worker's park that resumes into the turn", last.Kind, last.Status, last.ResumeTo, last.Worker)
	}
	health := w.control.Health()
	if len(health.ProviderPauses) != 1 {
		t.Fatalf("health reports provider pauses %+v, want one for the agent", health.ProviderPauses)
	}
	pause := health.ProviderPauses[0]
	if pause.Provider != "agent:claude" {
		t.Fatalf("pause provider = %q, want agent:claude", pause.Provider)
	}
	want := reset.Add(time.Minute)
	if pause.Until.Before(want.Add(-time.Minute)) || pause.Until.After(want.Add(time.Minute)) {
		t.Fatalf("pause until = %s, want about a minute after the reset %s", pause.Until, reset)
	}
	if !strings.Contains(pause.Reason, "has reached its usage limit") {
		t.Fatalf("the pause's reason %q does not carry the agent's sentence", pause.Reason)
	}
	if strings.HasPrefix(pause.Reason, "jsonrpc error") || strings.HasPrefix(pause.Reason, "server error") {
		t.Fatalf("the pause's reason %q still carries the JSON-RPC rendering", pause.Reason)
	}

	// The prepared park is executed by the next pass, which gives the lane
	// back: the worker is parked and holds none.
	if err := w.control.dispatch(context.Background(), got, last); err != nil {
		t.Fatalf("dispatch park: %v", err)
	}
	waitFor(t, 5*time.Second, "the worker to park", func() bool {
		after := w.get()
		return len(after.Workers) == 1 && after.Workers[0].Parked
	})
}

// TestAWeeklyResetIsNotCutToAnHour checks that an external agent's own reset
// three hours away is honoured: the pause ends a minute after it, not at the
// one-hour cap a model provider's pause uses.
func TestAWeeklyResetIsNotCutToAnHour(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	reset := clock.at.Add(3 * time.Hour)
	until := c.pauseProvider("item", &FactoryProviderLimitedError{Provider: "agent:claude", Until: reset, Cause: errors.New("limit")})
	if want := reset.Add(time.Minute); !until.Equal(want) {
		t.Fatalf("pause until = %s, want %s (one minute after the reset, not the hour cap)", until, want)
	}
}

// TestAnAgentLimitWithNoTimeBacksOff checks that an agent limit that names no
// reset time falls back to the provider backoff: five minutes, then ten.
func TestAnAgentLimitWithNoTimeBacksOff(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	limited := factoryProviderLimitOf(agentLimitChildError("claude", "", time.Time{}))
	if limited == nil {
		t.Fatal("an agentLimit without a reset time was not classified")
	}
	if limited.Provider != "agent:claude" || !limited.Until.IsZero() {
		t.Fatalf("classified as %+v, want agent:claude with no reset time", limited)
	}
	if until := c.pauseProvider("item", limited); until.Sub(clock.now()) != 5*time.Minute {
		t.Fatalf("first pause is %s, want 5m", until.Sub(clock.now()))
	}
	clock.advance(5*time.Minute + time.Second)
	if until := c.pauseProvider("item", limited); until.Sub(clock.now()) != 10*time.Minute {
		t.Fatalf("second pause is %s, want 10m", until.Sub(clock.now()))
	}
}

// TestALaterResetLengthensAPauseAndAnEarlierOneDoesNot checks that a reset
// time that arrives while the agent is already paused lengthens the pause when
// it is later and leaves it alone when it is earlier, and that the pause is held
// to eight days from now.
func TestALaterResetLengthensAPauseAndAnEarlierOneDoesNot(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	reset := func(after time.Duration) time.Time { return clock.at.Add(after) }
	pause := func(after time.Duration) time.Time {
		return c.pauseProvider("item", &FactoryProviderLimitedError{Provider: "agent:claude", Until: reset(after), Cause: errors.New("limit")})
	}

	first := pause(3 * time.Hour)
	if want := reset(3*time.Hour + time.Minute); !first.Equal(want) {
		t.Fatalf("first pause until = %s, want %s", first, want)
	}
	clock.advance(time.Hour)
	later := pause(5 * time.Hour)
	if want := reset(5*time.Hour + time.Minute); !later.Equal(want) {
		t.Fatalf("a later reset set the pause to %s, want %s", later, want)
	}
	earlier := pause(2 * time.Hour)
	if !earlier.Equal(later) {
		t.Fatalf("an earlier reset shortened the pause from %s to %s", later, earlier)
	}

	// Held to eight days from now.
	fresh := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	other := NewFactoryController(nil, nil, fresh.now)
	capped := other.pauseProvider("item", &FactoryProviderLimitedError{Provider: "agent:claude", Until: fresh.at.Add(20 * 24 * time.Hour), Cause: errors.New("limit")})
	if want := fresh.at.Add(8 * 24 * time.Hour); !capped.Equal(want) {
		t.Fatalf("a reset 20 days away set the pause to %s, want it held to %s", capped, want)
	}
}

// TestAQueuedItemOnAPausedAgentWaits checks that a queued item whose implementer
// route names a paused external agent does not start, while one on another
// agent or on a model provider does.
func TestAQueuedItemOnAPausedAgentWaits(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	reset := clock.at.Add(3 * time.Hour)
	c.pauseProvider("source", &FactoryProviderLimitedError{Provider: "agent:claude", Until: reset, Cause: errors.New("limit")})

	if provider, until, waiting := c.providerWait(agentRoutedItem("claude", "claude", "")); !waiting || provider != "agent:claude" || !until.Equal(reset.Add(time.Minute)) {
		t.Fatalf("queued claude item waits=%v provider=%q until=%s, want agent:claude until %s", waiting, provider, until, reset.Add(time.Minute))
	}
	if provider, _, waiting := c.providerWait(agentRoutedItem("claude-opus", "claude", "opus")); !waiting || provider != "agent:claude" {
		t.Fatalf("queued claude/opus item waits=%v provider=%q, want held by the agent's pause", waiting, provider)
	}
	if _, _, waiting := c.providerWait(agentRoutedItem("codex", "codex", "")); waiting {
		t.Fatal("a queued item on another agent is held")
	}
	if _, _, waiting := c.providerWait(agentRoutedItem("model", "", "")); waiting {
		t.Fatal("a queued item with no agent route is held")
	}
	modelItem := FactoryItem{ID: "model-route", State: "queued", Approvals: []FactoryApproval{{Revision: 1, Config: FactoryConfig{ImplementerRouting: factoryModelRouting("ollama-cloud/glm-4.6", "")}}}}
	if _, _, waiting := c.providerWait(modelItem); waiting {
		t.Fatal("a queued item routed to a model provider is held by an agent's pause")
	}
	started := agentRoutedItem("started", "claude", "")
	started.State = "checking"
	if _, _, waiting := c.providerWait(started); waiting {
		t.Fatal("a started item whose own turn was not limited is held by an agent's pause")
	}
}

// TestAModelsLimitLeavesTheAgentsOtherModels checks that a weekly limit on one
// model pauses that model only: items on another model of the same agent keep
// running, and when both the agent and a model are paused the later reset wins.
func TestAModelsLimitLeavesTheAgentsOtherModels(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	reset := clock.at.Add(3 * time.Hour)
	c.pauseProvider("source", &FactoryProviderLimitedError{Provider: "agent:claude/opus", Until: reset, Cause: errors.New("limit")})

	if provider, _, waiting := c.providerWait(agentRoutedItem("opus", "claude", "opus")); !waiting || provider != "agent:claude/opus" {
		t.Fatalf("queued claude/opus item waits=%v provider=%q, want agent:claude/opus", waiting, provider)
	}
	if _, _, waiting := c.providerWait(agentRoutedItem("haiku", "claude", "haiku")); waiting {
		t.Fatal("a queued item on claude/haiku is held by opus's limit")
	}
	if _, _, waiting := c.providerWait(agentRoutedItem("unspecified", "claude", "")); waiting {
		t.Fatal("a queued item naming no model is held by one model's limit")
	}
	if _, _, waiting := c.providerWait(agentRoutedItem("codex", "codex", "opus")); waiting {
		t.Fatal("a queued item on another agent is held by claude/opus's limit")
	}

	// Both the whole agent and one model are paused: the queued item on that
	// model answers the pause that ends last.
	clock.advance(time.Hour)
	agentReset := clock.at.Add(2 * time.Hour)
	modelReset := clock.at.Add(4 * time.Hour)
	c.pauseProvider("agent", &FactoryProviderLimitedError{Provider: "agent:claude", Until: agentReset, Cause: errors.New("limit")})
	c.pauseProvider("model", &FactoryProviderLimitedError{Provider: "agent:claude/opus", Until: modelReset, Cause: errors.New("limit")})
	provider, until, waiting := c.providerWait(agentRoutedItem("opus-again", "claude", "opus"))
	if !waiting || provider != "agent:claude/opus" || !until.Equal(modelReset.Add(time.Minute)) {
		t.Fatalf("queued claude/opus item waits=%v provider=%q until=%s, want the later agent:claude/opus pause until %s", waiting, provider, until, modelReset.Add(time.Minute))
	}
}

// reviewAgentLimitItem journals a started item with a live reviewer whose
// newest effect is a prepared round-1 review, the approval's reviewer route
// naming the external agent claude.
func reviewAgentLimitItem(t *testing.T, s *FactoryStore, request, head string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Title = request
	req.Config.TargetBranch = "main"
	req.Config.ReviewerRouting = agentRoute("claude", "")
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "reviewer-" + request, SessionID: "session-" + request, Role: "reviewer", SpawnEffectID: created.ID + "-1", Agent: "claude", ApprovalRevision: 1}
	item, err := s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "reviewing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-0", BaseSHA: "base", HeadSHA: head, StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "review", Status: "prepared", WorkerRole: "reviewer", ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: head, Worker: &w, CreatedAt: now},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// agentLimitReviewEffects is an effects adapter whose review turns the external
// agent limits a set number of times, then refuses; park and resume succeed.
type agentLimitReviewEffects struct {
	mu     sync.Mutex
	limits int
	limit  error
	ran    []FactoryEffect
	obs    FactoryObservation
}

func (f *agentLimitReviewEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.obs, nil
}

func (f *agentLimitReviewEffects) Execute(_ context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, e)
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "review":
		if f.limits > 0 {
			f.limits--
			return FactoryOutcome{EffectID: e.ID}, f.limit
		}
		return FactoryOutcome{EffectID: e.ID}, ErrFactoryRefused
	case "park":
		return out, nil
	case "resume":
		out.Worker = e.Worker
		return out, nil
	}
	return out, nil
}

func (f *agentLimitReviewEffects) executed() []FactoryEffect {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FactoryEffect(nil), f.ran...)
}

func (f *agentLimitReviewEffects) reviews() []FactoryEffect {
	var out []FactoryEffect
	for _, e := range f.executed() {
		if e.Kind == "review" {
			out = append(out, e)
		}
	}
	return out
}

// TestAReviewersAgentLimitWaits checks that a started item is not held for its
// reviewer's agent before its own review turn is refused; once refused, the
// review waits for the agent's pause, and when the pause lifts the review runs
// again on the same head.
func TestAReviewersAgentLimitWaits(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	reset := clock.at.Add(3 * time.Hour)
	fx := &agentLimitReviewEffects{
		limits: 1,
		limit:  agentLimitChildError("claude", "", reset),
		obs:    FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
	}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	const head = "head-1"
	item := reviewAgentLimitItem(t, s, "review-limit", head, clock.at)

	// The reviewer's agent is already paused when the item's review is due,
	// yet the started item is not held: its turn is sent and refused once.
	c.pauseProvider("seed", &FactoryProviderLimitedError{Provider: "agent:claude", Until: reset, Cause: errors.New("limit")})
	if _, _, waiting := c.providerWait(getItem(t, s, item.ID)); waiting {
		t.Fatal("a started review item is held for its reviewer's agent before its review turn was refused")
	}
	c.admitAfterRecovery()

	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the limited review turn to settle", func() bool {
		ran := fx.reviews()
		return len(ran) == 1 && getItem(t, s, item.ID).Effects[1].Status != "dispatched"
	})
	got := getItem(t, s, item.ID)
	if got.Decision != nil {
		t.Fatalf("a reviewer agent limit raised a decision: %+v", got.Decision)
	}
	if got.Effects[1].Status != "completed" || got.Effects[1].Outcome == nil || !strings.Contains(got.Effects[1].Outcome.Error, `provider "agent:claude"`) {
		t.Fatalf("the limited review is %s with outcome %+v, want it stopped by the agent's limit", got.Effects[1].Status, got.Effects[1].Outcome)
	}
	if len(got.Rounds) != 1 || got.Rounds[0].HeadSHA != head {
		t.Fatalf("rounds after the limited review: %+v, want the same round and head", got.Rounds)
	}

	// The park gives the worker's lane back; while the pause holds, no review
	// or resume is sent.
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the reviewer to park", func() bool {
		after := getItem(t, s, item.ID)
		return len(after.Workers) == 1 && after.Workers[0].Parked
	})
	for pass := 0; pass < 3; pass++ {
		clock.advance(time.Minute)
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(fx.reviews()); n != 1 {
		t.Fatalf("%d review turns were sent while the agent was paused, want only the limited one", n)
	}
	if n := len(fx.executed()); n != 2 {
		t.Fatalf("effects ran %v while paused, want only the review and its park", fx.executed())
	}

	// Once the pause lifts the worker is resumed and the review runs again on
	// the same head.
	clock.advance(4 * time.Hour)
	for pass := 0; pass < 6 && len(fx.reviews()) < 2; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, "the pass's effects to settle", func() bool {
			return !factoryEffectInFlight(getItem(t, s, item.ID))
		})
	}
	reviews := fx.reviews()
	if len(reviews) != 2 {
		t.Fatalf("%d review turns were sent in all, want the retry after the pause (ran %v)", len(reviews), fx.executed())
	}
	again := reviews[1]
	if again.ExpectedHead != head || again.Round != reviews[0].Round {
		t.Fatalf("the review after the pause is on head %q round %d, want the same head %q round %d", again.ExpectedHead, again.Round, head, reviews[0].Round)
	}
}

// TestAFailedTurnWithNoLimitDataStaysUncertain checks that a turn failure that
// only says "usage limit" in its message, with no structured agentLimit data
// and no provider route to derive, keeps today's uncertain path and pauses
// nothing.
func TestAFailedTurnWithNoLimitDataStaysUncertain(t *testing.T) {
	w := newRefusalWorld(t)
	tr := w.dw.transports[0]
	tr.mu.Lock()
	tr.rawErrs = map[string]json.RawMessage{"session/prompt": json.RawMessage(`{"code":-32000,"message":"server error: turn failed: Claude Agent has reached its usage limit: You've hit your limit"}`)}
	tr.mu.Unlock()

	item := w.get()
	if err := w.control.dispatch(context.Background(), item, item.Effects[len(item.Effects)-1]); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	waitFor(t, 5*time.Second, "the failed turn to settle", func() bool {
		return w.get().Effects[1].Status != "dispatched"
	})
	got := w.get()
	if got.Effects[1].Status != "uncertain" || got.Decision == nil || got.Decision.Kind != "recovery" {
		t.Fatalf("the failure left %s with decision %+v, want uncertain with a recovery decision", got.Effects[1].Status, got.Decision)
	}
	if pauses := w.control.Health().ProviderPauses; len(pauses) != 0 {
		t.Fatalf("a failure with no structured limit data paused %+v", pauses)
	}
}
