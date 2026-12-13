package bridge

// A worker turn the model provider refused with a limit pauses the provider,
// not the item.
//
// Overnight the provider's quota ran out. Eight items' implement and review
// turns failed within twenty minutes with the agent's answer
//
//	jsonrpc error -32000: server error: turn failed: provider "ollama-cloud"
//	returned HTTP 429: {"error":"you (...) have reached your session usage limit, ..."}
//
// and the factory journalled each one uncertain with a recovery decision, so
// every item stopped for a person and still held its lane: eight of fourteen
// lanes sat on items nothing could move.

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

// strixLimitMessage is the agent's message for the turn the provider refused,
// as the bridge received it on strix.
const strixLimitMessage = `server error: turn failed: provider "ollama-cloud" returned HTTP 429: {"error":"you (alec) have reached your session usage limit, add usage credits: https://ollama.com/settings"}`

// strixLimitFrame is that answer as the worker's process sends it: a JSON-RPC
// server error with no data.
var strixLimitFrame = func() json.RawMessage {
	raw, err := json.Marshal(map[string]any{"code": -32000, "message": strixLimitMessage})
	if err != nil {
		panic(err)
	}
	return raw
}()

// safeClock is a test clock the scheduler's goroutines may read.
type safeClock struct {
	mu sync.Mutex
	at time.Time
}

func (k *safeClock) now() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.at
}

func (k *safeClock) advance(d time.Duration) {
	k.mu.Lock()
	k.at = k.at.Add(d)
	k.mu.Unlock()
}

func TestProviderLimitClassification(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		provider string
		after    time.Duration
	}{
		{name: "strix's usage limit", err: &childError{Code: -32000, Message: strixLimitMessage}, provider: "ollama-cloud"},
		{name: "a 429 the provider names a wait for", err: &rpcError{Code: -32000, Message: `server error: turn failed: provider "openai" returned HTTP 429: {"error":{"message":"Rate limit reached. Please try again in 20s."}}`}, provider: "openai", after: 20 * time.Second},
		{name: "a 429 with a retry_after field", err: &rpcError{Code: -32000, Message: `server error: turn failed: provider "groq" returned HTTP 429: {"retry_after": 90}`}, provider: "groq", after: 90 * time.Second},
		{name: "a 403 that names a quota", err: &rpcError{Code: -32000, Message: `server error: turn failed: provider "ollama" returned HTTP 403: {"error":"weekly quota exceeded"}`}, provider: "ollama"},
		{name: "a 503 that names a rate limit", err: &rpcError{Code: -32000, Message: `server error: turn failed: provider "anthropic" returned HTTP 503: rate limit exceeded`}, provider: "anthropic"},
		{name: "wrapped as it leaves the registry", err: errors.Join(errors.New("prompt"), &childError{Code: -32000, Message: strixLimitMessage}), provider: "ollama-cloud"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			limited := factoryProviderLimitOf(tc.err)
			if limited == nil {
				t.Fatalf("%v is not classified as a provider limit", tc.err)
			}
			if limited.Provider != tc.provider || limited.RetryAfter != tc.after {
				t.Fatalf("classified as %q after %s, want %q after %s", limited.Provider, limited.RetryAfter, tc.provider, tc.after)
			}
		})
	}

	notLimits := []struct {
		name string
		err  error
	}{
		{name: "a provider's server error", err: &rpcError{Code: -32000, Message: `server error: turn failed: provider "ollama-cloud" returned HTTP 500: upstream exploded`}},
		{name: "a rejected request", err: &rpcError{Code: -32000, Message: `server error: turn failed: provider "ollama-cloud" returned HTTP 400: bad tool schema`}},
		{name: "a process that died mid-turn", err: &rpcError{Code: -32000, Message: "server error: the process exited"}},
		{name: "the limit's words without the agent's answer", err: errors.New(strixLimitMessage)},
		{name: "another JSON-RPC code", err: &rpcError{Code: -32603, Message: strixLimitMessage}},
		{name: "a provider named outside a failed turn", err: &rpcError{Code: -32000, Message: `provider "ollama-cloud" returned HTTP 429: limit`}},
	}
	for _, tc := range notLimits {
		t.Run("not "+tc.name, func(t *testing.T) {
			if limited := factoryProviderLimitOf(tc.err); limited != nil {
				t.Fatalf("%v was classified as a limit of %q", tc.err, limited.Provider)
			}
		})
	}
}

// TestProviderPauseBackoff: a pause the provider names no time for starts at
// five minutes and doubles each time the limit comes back as soon as the pause
// lifts, up to an hour; limits that arrive while it is paused do not lengthen
// it; a Retry-After is honoured, held to at least thirty seconds.
func TestProviderPauseBackoff(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	limit := func(after time.Duration) time.Duration {
		until := c.pauseProvider("item", &FactoryProviderLimitedError{Provider: "ollama-cloud", RetryAfter: after, Cause: errors.New("429")})
		return until.Sub(clock.now())
	}
	if got := limit(0); got != 5*time.Minute {
		t.Fatalf("first pause is %s, want 5m", got)
	}
	clock.advance(time.Minute)
	if got := limit(0); got != 4*time.Minute {
		t.Fatalf("a limit while paused moved the pause to %s from now, want the same pause (4m left)", got)
	}
	clock.advance(5 * time.Minute)
	if got := limit(0); got != 10*time.Minute {
		t.Fatalf("second pause is %s, want 10m", got)
	}
	for _, want := range []time.Duration{20 * time.Minute, 40 * time.Minute, time.Hour, time.Hour} {
		clock.advance(time.Hour + time.Second)
		if got := limit(0); got != want {
			t.Fatalf("pause is %s, want %s", got, want)
		}
	}
	clock.advance(3 * time.Hour)
	if got := limit(0); got != 5*time.Minute {
		t.Fatalf("a limit long after the last pause is paused %s, want the backoff to start over at 5m", got)
	}
	clock.advance(time.Hour)
	if got := limit(2 * time.Minute); got != 2*time.Minute {
		t.Fatalf("a named Retry-After of 2m paused %s", got)
	}
	clock.advance(time.Hour)
	if got := limit(2 * time.Second); got != 30*time.Second {
		t.Fatalf("a Retry-After of 2s paused %s, want the 30s floor", got)
	}
	clock.advance(time.Hour)
	if got := limit(5 * time.Hour); got != time.Hour {
		t.Fatalf("a Retry-After of 5h paused %s, want the 1h cap", got)
	}
}

// TestProviderLimitedTurnPausesTheProviderNotTheItem drives the production
// worker adapter: the worker's process answers the implement turn exactly as
// strix's did. The turn is not uncertain and nobody is asked: the provider is
// paused, the turn is recorded as stopped by the limit, its round is given back,
// and the worker's park is prepared so the item gives its lane back.
func TestProviderLimitedTurnPausesTheProviderNotTheItem(t *testing.T) {
	w := newRefusalWorld(t)
	tr := w.dw.transports[0]
	tr.mu.Lock()
	tr.rawErrs = map[string]json.RawMessage{"session/prompt": strixLimitFrame}
	tr.mu.Unlock()

	item := w.get()
	if err := w.control.dispatch(context.Background(), item, item.Effects[len(item.Effects)-1]); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	waitFor(t, 5*time.Second, "the limited turn to settle", func() bool {
		got := w.get()
		return got.Effects[1].Status != "dispatched"
	})
	got := w.get()
	if got.Decision != nil {
		t.Fatalf("a provider limit raised a decision for a person: %+v", got.Decision)
	}
	turn := got.Effects[1]
	if turn.ID != "implement-1" || turn.Status != "completed" || turn.Outcome == nil || !strings.Contains(turn.Outcome.Error, `provider "ollama-cloud" limited the implement turn`) {
		t.Fatalf("the limited turn is %s/%s with outcome %+v, want it completed as stopped by the limit", turn.ID, turn.Status, turn.Outcome)
	}
	if len(got.Rounds) != 0 {
		t.Fatalf("the round the limited turn opened was kept: %+v", got.Rounds)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "park" || last.Status != "prepared" || last.ResumeTo != "implement" || last.Worker == nil || last.Worker.AgentID != w.dw.workers[0].AgentID {
		t.Fatalf("the last effect is %s/%s resumeTo %q worker %+v, want the worker's park that resumes into the turn", last.Kind, last.Status, last.ResumeTo, last.Worker)
	}
	for _, ev := range got.History {
		if ev.Kind == "recovery" {
			t.Fatalf("a provider limit journalled a recovery event: %+v", ev)
		}
	}
	health := w.control.Health()
	if len(health.ProviderPauses) != 1 || health.ProviderPauses[0].Provider != "ollama-cloud" || !health.ProviderPauses[0].Until.After(time.Now().Add(4*time.Minute)) {
		t.Fatalf("health reports provider pauses %+v, want ollama-cloud paused about five minutes", health.ProviderPauses)
	}
	if !strings.Contains(health.ProviderPauses[0].Reason, "session usage limit") {
		t.Fatalf("the pause's reason %q does not carry the provider's words", health.ProviderPauses[0].Reason)
	}
}

// providerEffects is an effects adapter whose implement turns the provider
// limits a set number of times, then refuses; parks and resumes succeed, and a
// spawn makes a worker.
type providerEffects struct {
	mu      sync.Mutex
	limits  int
	failure error
	ran     []FactoryEffect
	obs     FactoryObservation
}

func (f *providerEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.obs, nil
}

func (f *providerEffects) Execute(_ context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, e)
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "implement", "review":
		if f.failure != nil {
			return FactoryOutcome{EffectID: e.ID}, f.failure
		}
		if f.limits > 0 {
			f.limits--
			return FactoryOutcome{EffectID: e.ID}, &childError{Code: -32000, Message: strixLimitMessage}
		}
		return FactoryOutcome{EffectID: e.ID}, ErrFactoryRefused
	case "park":
		return out, nil
	case "resume":
		out.Worker = e.Worker
		return out, nil
	case "spawn":
		out.Worker = &FactoryWorker{AgentID: "worker-" + item.ID, SessionID: "session-" + item.ID, Role: e.WorkerRole, SpawnEffectID: e.ID}
		return out, nil
	}
	return FactoryOutcome{EffectID: e.ID}, ErrFactoryRefused
}

func (f *providerEffects) executed() []FactoryEffect {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FactoryEffect(nil), f.ran...)
}

// limitedItem journals a started item whose newest effect is a prepared
// round-1 implement bound to a live implementer.
func limitedItem(t *testing.T, s *FactoryStore, request string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Title = request
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "implementer-" + request, SessionID: "session-" + request, Role: "implementer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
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

func getItem(t *testing.T, s *FactoryStore, id string) FactoryItem {
	t.Helper()
	item, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestProviderPauseGivesTheLaneBack: with one lane, the item whose turn the
// provider limited parks its worker and holds no lane while the provider is
// paused, so the queued item behind it starts; and the paused item derives
// nothing — no resume, which would take a lane back — until the pause lifts.
func TestProviderPauseGivesTheLaneBack(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 1}, ""); err != nil {
		t.Fatal(err)
	}
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	fx := &providerEffects{limits: 1, obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	limited := limitedItem(t, s, "limited", clock.now())
	clock.advance(time.Minute)
	queued := queueItem(t, c, s, "queued", clock.now())
	c.admitAfterRecovery()

	// The limited item's turn is sent and the provider refuses it.
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the limited turn to settle", func() bool {
		return getItem(t, s, limited.ID).Effects[1].Status != "dispatched"
	})
	if got := getItem(t, s, limited.ID); got.Decision != nil || !factoryHoldsLane(got) {
		t.Fatalf("after the limit the item has decision %+v and holds a lane %v; want no decision, and its live worker still on the lane until it parks", got.Decision, factoryHoldsLane(got))
	}
	if c.factoryLaneFree(queued.ID) {
		t.Fatal("the queued item found a lane while the limited item's worker was still live")
	}

	// The next pass parks the worker, and the lane goes to the queued item.
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := getItem(t, s, limited.ID)
	if len(got.Workers) != 1 || !got.Workers[0].Parked {
		t.Fatalf("the limited item's worker was not parked: %+v", got.Workers)
	}
	if factoryHoldsLane(got) {
		t.Fatal("an item waiting on a paused provider holds a lane")
	}
	for _, entry := range c.Queue().Items {
		if entry.ItemID == limited.ID && entry.Lane {
			t.Fatalf("the queue reports the paused item on a lane: %+v", entry)
		}
	}
	waitFor(t, 5*time.Second, "the queued item to start on the lane given back", func() bool {
		return len(getItem(t, s, queued.ID).Workers) > 0
	})

	// While the provider is paused the item derives nothing.
	effects := len(getItem(t, s, limited.ID).Effects)
	for pass := 0; pass < 3; pass++ {
		clock.advance(time.Minute)
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if after := getItem(t, s, limited.ID); len(after.Effects) != effects {
		last := after.Effects[len(after.Effects)-1]
		t.Fatalf("the paused item derived %s/%s while its provider was paused", last.Kind, last.Status)
	}
	if c.factoryLaneWanted(getItem(t, s, limited.ID)) {
		t.Fatal("the paused item asks for a lane it cannot use")
	}
}

// TestProviderPauseRetriesTheTurnWhenItLifts: when the pause lifts the worker
// is resumed and the same step — the round-1 implement — is sent again, with no
// decision raised and no round spent.
func TestProviderPauseRetriesTheTurnWhenItLifts(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	fx := &providerEffects{limits: 1, obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := limitedItem(t, s, "limited", clock.now())
	c.admitAfterRecovery()

	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the limited turn to settle", func() bool {
		return getItem(t, s, item.ID).Effects[1].Status != "dispatched"
	})
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := getItem(t, s, item.ID); !got.Workers[0].Parked {
		t.Fatalf("the worker was not parked: %+v", got.Workers)
	}
	turns := func() []FactoryEffect {
		out := []FactoryEffect{}
		for _, e := range fx.executed() {
			if e.Kind == "implement" {
				out = append(out, e)
			}
		}
		return out
	}
	if n := len(turns()); n != 1 {
		t.Fatalf("%d implement turns were sent before the pause lifted, want the limited one", n)
	}

	clock.advance(5*time.Minute + time.Second)
	for pass := 0; pass < 3 && len(turns()) < 2; pass++ {
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, "the pass's effects to settle", func() bool {
			return !factoryEffectInFlight(getItem(t, s, item.ID))
		})
	}
	sent := turns()
	if len(sent) != 2 {
		t.Fatalf("after the pause lifted %d implement turns were sent in all, want the retry (ran %v)", len(sent), fx.executed())
	}
	retry := sent[1]
	if retry.Round != 1 || retry.ExpectedBase != "base" || retry.Worker == nil || retry.Worker.AgentID != "implementer-limited" {
		t.Fatalf("the retry is round %d on %q by %+v, want round 1 on base by the same worker", retry.Round, retry.ExpectedBase, retry.Worker)
	}
	kinds := []string{}
	for _, e := range fx.executed() {
		kinds = append(kinds, e.Kind)
	}
	if strings.Join(kinds, ",") != "implement,park,resume,implement" {
		t.Fatalf("the effects ran %v, want the limited turn, the park, the resume and the turn again", kinds)
	}
	got := getItem(t, s, item.ID)
	for _, ev := range got.History {
		if ev.Kind == "recovery" {
			t.Fatalf("the pause journalled a recovery: %+v", ev)
		}
	}
	if len(got.Rounds) != 1 || got.Rounds[0].Number != 1 {
		t.Fatalf("rounds after the retry: %+v, want round 1 only", got.Rounds)
	}
}

// TestNonLimitTurnFailureStaysUncertain: a turn failure the classification does
// not recognise as the provider's limit keeps today's path — the outcome is
// uncertain and a recovery decision asks the person — and pauses no provider.
func TestNonLimitTurnFailureStaysUncertain(t *testing.T) {
	failures := map[string]error{
		"a provider's server error": &childError{Code: -32000, Message: `server error: turn failed: provider "ollama-cloud" returned HTTP 500: upstream exploded`},
		"a broken transport":        errors.New("write |1: broken pipe: " + strixLimitMessage),
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			fx := &providerEffects{failure: failure, obs: FactoryObservation{BaseSHA: "base"}}
			c := NewFactoryController(s, fx, time.Now)
			defer c.Quiesce()
			item := limitedItem(t, s, "failing", time.Now())
			c.admitAfterRecovery()
			if err := c.dispatch(context.Background(), item, item.Effects[1]); err != nil {
				t.Fatal(err)
			}
			waitFor(t, 5*time.Second, "the failed turn to settle", func() bool {
				return getItem(t, s, item.ID).Effects[1].Status != "dispatched"
			})
			got := getItem(t, s, item.ID)
			if got.Effects[1].Status != "uncertain" || got.Decision == nil || got.Decision.Kind != "recovery" {
				t.Fatalf("the failure left %s with decision %+v, want uncertain with a recovery decision", got.Effects[1].Status, got.Decision)
			}
			if pauses := c.Health().ProviderPauses; len(pauses) != 0 {
				t.Fatalf("a failure that is not a limit paused %+v", pauses)
			}
		})
	}
}

// workerObservingEffects is waitingParkEffects with the fleet-only observation
// the scheduler asks while the forge is paused.
type workerObservingEffects struct {
	*waitingParkEffects
	forgeReads, workerReads int
}

func (f *workerObservingEffects) Observe(ctx context.Context, item FactoryItem) (FactoryObservation, error) {
	f.mu.Lock()
	f.forgeReads++
	f.mu.Unlock()
	return f.waitingParkEffects.Observe(ctx, item)
}

func (f *workerObservingEffects) ObserveWorkers(context.Context, FactoryItem) (FactoryObservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workerReads++
	return f.observation, nil
}

// TestDecisionItemParksWhileTheForgeIsPaused: an item stopped for the person
// whose worker's turn has ended gives back its lane even while the forge is
// rate limited, when no forge observation reaches it: whether the worker is
// idle is the fleet's to say.
func TestDecisionItemParksWhileTheForgeIsPaused(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := waitingItem(t, s, "forge-paused")
	f := &workerObservingEffects{waitingParkEffects: &waitingParkEffects{store: s, observation: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}}
	c := NewFactoryController(s, f, time.Now)
	defer c.Quiesce()
	c.obsMu.Lock()
	c.obs.pauseUntil = time.Now().Add(time.Hour)
	c.obsMu.Unlock()
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := getItem(t, s, item.ID)
	if len(got.Workers) != 1 || !got.Workers[0].Parked || factoryHoldsLane(got) {
		t.Fatalf("a decision item kept its live worker and lane while the forge was paused: %+v", got.Workers)
	}
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("the person's decision was lost: %+v", got.Decision)
	}
	if f.forgeReads != 0 || f.workerReads == 0 {
		t.Fatalf("forge reads %d, worker reads %d: want the workers read alone while the forge is paused", f.forgeReads, f.workerReads)
	}
}

// strixWedgedItem journals what strix holds: a round-1 implement uncertain on
// the provider's limit, with the recovery decision the bridge raised before the
// limit had a classification.
func strixWedgedItem(t *testing.T, s *FactoryStore, checked bool) (FactoryItem, FactoryWorker) {
	t.Helper()
	at := time.Date(2026, 12, 13, 1, 12, 0, 0, time.UTC)
	item := limitedItem(t, s, "wedged", at)
	w := item.Workers[0]
	reason := "factory effect outcome uncertain: jsonrpc error -32000: " + strixLimitMessage
	item, err := s.Update(item.ID, "wedge", item.Version, json.RawMessage(`{"wedge":true}`), func(dst *FactoryItem) error {
		dst.Effects[1].Status = "uncertain"
		factoryDecision(dst, "recovery", reason, at.Add(time.Minute))
		if checked {
			factoryDecision(dst, "recovery", "implement outcome or worker ownership unconfirmed; attestation refused: a runtime is still live for "+w.AgentID, at.Add(time.Hour))
			dst.State = "recovering"
		}
		return nil
	}, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return item, w
}

// TestStrixWedgedLimitRecoversOnCheck: an item already journalled uncertain on
// the provider's limit is settled by the ordinary Check (recover or reconcile)
// — no attestation, no round spent, the live worker untouched — and the same
// implement is what the scheduler sends next.
func TestStrixWedgedLimitRecoversOnCheck(t *testing.T) {
	for _, checked := range []bool{false, true} {
		for _, kind := range []string{"recover", "reconcile"} {
			name := kind
			if checked {
				name += " after an earlier check replaced the decision"
			}
			t.Run(name, func(t *testing.T) {
				s, err := OpenFactoryStore(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				item, w := strixWedgedItem(t, s, checked)
				fx := &wedgeEffects{alive: w.AgentID}
				c := NewFactoryController(s, fx, time.Now)
				defer c.Quiesce()
				c.admitAfterRecovery()
				if _, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "retry-1", ExpectedVersion: item.Version, Kind: "retry", DecisionID: item.Decision.ID, Reason: "again"}); err == nil {
					t.Fatal("retry was accepted on the wedged item, which the factory refuses while the effect is uncertain")
				}
				got, err := c.Command(context.Background(), item.ID, FactoryCommand{RequestID: "check-1", ExpectedVersion: item.Version, Kind: kind, Reason: "quota restored"})
				if err != nil {
					t.Fatalf("%s: %v", kind, err)
				}
				last := got.Effects[len(got.Effects)-1]
				if last.ID != item.Effects[1].ID || last.Status != "prepared" {
					t.Fatalf("the implement is %s/%s, want %s prepared", last.ID, last.Status, item.Effects[1].ID)
				}
				if got.Decision != nil || got.State != "implementing" {
					t.Fatalf("the item is %s with decision %+v, want implementing with none", got.State, got.Decision)
				}
				if len(got.Rounds) != 1 || len(got.Workers) != 1 || got.Workers[0].Parked {
					t.Fatalf("settling spent a round or touched the worker: rounds %+v workers %+v", got.Rounds, got.Workers)
				}
				if err := c.tick(context.Background()); err != nil {
					t.Fatal(err)
				}
				waitFor(t, 5*time.Second, "the settled implement to be sent", func() bool { return len(fx.executed()) > 0 })
				if ran := fx.executed()[0]; ran.ID != item.Effects[1].ID || ran.Round != 1 {
					t.Fatalf("sent %+v, want the round-1 implement", ran)
				}
			})
		}
	}
}

// TestStrixWedgedLimitSettlesOnRestart: start-up recovery reconciles every
// unfinished item, so deploying the fix and restarting the daemon clears the
// items without a command.
func TestStrixWedgedLimitSettlesOnRestart(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, w := strixWedgedItem(t, s, false)
	c := NewFactoryController(s, &wedgeEffects{alive: w.AgentID}, time.Now)
	defer c.Quiesce()
	if err := c.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := getItem(t, s, item.ID)
	if last := got.Effects[len(got.Effects)-1]; last.Status != "prepared" || got.Decision != nil {
		t.Fatalf("recovery left %s with decision %+v", last.Status, got.Decision)
	}
}

// TestProviderPauseHoldsATurnThatCannotPark: a turn whose step a park and
// resume would not derive again — here one standing on a base other than the
// one the item's rounds name, as a conflict repair's does — is prepared again
// rather than parked, and the scheduler holds it until the pause lifts.
func TestProviderPauseHoldsATurnThatCannotPark(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	fx := &providerEffects{limits: 1, obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := limitedItem(t, s, "repair", clock.now())
	item, err = s.Update(item.ID, "reshape-repair", item.Version, json.RawMessage(`{"reshape":"repair"}`), func(dst *FactoryItem) error {
		dst.Effects[1].ExpectedBase = "target-head"
		dst.Rounds[0].BaseSHA = "target-head"
		return nil
	}, clock.now())
	if err != nil {
		t.Fatal(err)
	}
	c.admitAfterRecovery()
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the limited turn to settle", func() bool {
		return getItem(t, s, item.ID).Effects[1].Status != "dispatched"
	})
	got := getItem(t, s, item.ID)
	if len(got.Effects) != 2 || got.Effects[1].Status != "prepared" || got.Decision != nil || len(got.Rounds) != 1 {
		t.Fatalf("the turn is %s with %d effects, %d rounds and decision %+v; want the same turn prepared again", got.Effects[len(got.Effects)-1].Status, len(got.Effects), len(got.Rounds), got.Decision)
	}
	for pass := 0; pass < 3; pass++ {
		clock.advance(time.Minute)
		if err := c.tick(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(fx.executed()); n != 1 {
		t.Fatalf("%d effects ran while the provider was paused, want only the limited turn", n)
	}
	clock.advance(5 * time.Minute)
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the turn to be sent again", func() bool { return len(fx.executed()) == 2 })
	if again := fx.executed()[1]; again.ID != item.Effects[1].ID || again.ExpectedBase != "target-head" {
		t.Fatalf("sent %+v after the pause, want the same turn", again)
	}
}

// TestProviderLimitedContinuationWaitsForThePause: a delegated turn's
// continuation the provider limited goes back to a prepared continuation, asks
// nobody, and is not sent again while the provider is paused.
func TestProviderLimitedContinuationWaitsForThePause(t *testing.T) {
	w := newRefusalWorld(t)
	item := w.get()
	d := FactoryDelegatedTurn{EffectID: "implement-1", WorkerID: w.dw.workers[0].AgentID, SessionID: "s1", ParentTurnID: "turn:1", ChildIDs: []int64{7}, State: factoryDelegatedDispatched, ContinuationID: "cont-1"}
	if _, err := w.store.Update(item.ID, "delegate", item.Version, json.RawMessage(`{"delegate":true}`), func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		last.Status = "dispatched"
		last.Delegated = &d
		return nil
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	w.control.admitAfterRecovery()
	limited := factoryProviderLimitOf(&childError{Code: -32000, Message: strixLimitMessage})
	w.control.mu.Lock()
	err := w.control.settleProviderLimited(w.get(), w.last(), limited)
	w.control.mu.Unlock()
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	got := w.last()
	if got.Status != "dispatched" || got.Delegated == nil || got.Delegated.State != factoryDelegatedPrepared || got.Delegated.ContinuationID != "cont-1" {
		t.Fatalf("the limited continuation is %s/%+v, want the same continuation prepared", got.Status, got.Delegated)
	}
	if w.get().Decision != nil {
		t.Fatal("a limited continuation raised a decision")
	}
	started, err := w.control.advanceDelegated(context.Background(), w.store.List())
	if err != nil {
		t.Fatal(err)
	}
	if started || w.last().Delegated.State != factoryDelegatedPrepared {
		t.Fatalf("the continuation was started while its provider was paused (state %s)", w.last().Delegated.State)
	}
}

// TestPausedProviderHoldsQueuedItemsRoutedToIt: a queued item whose
// implementer route names the paused provider does not start — it would only
// spawn a worker to wait — while one routed elsewhere, or one already started
// whose own turn was not limited, is not held.
func TestPausedProviderHoldsQueuedItemsRoutedToIt(t *testing.T) {
	clock := &safeClock{at: time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)}
	c := NewFactoryController(nil, nil, clock.now)
	c.pauseProvider("limited", factoryProviderLimitOf(&childError{Code: -32000, Message: strixLimitMessage}))
	routed := func(id, model string, started bool) FactoryItem {
		i := FactoryItem{ID: id, State: "queued", Approvals: []FactoryApproval{{Revision: 1, Config: FactoryConfig{ImplementerRouting: factoryModelRouting(model, "")}}}}
		if started {
			i.State = "checking"
		}
		return i
	}
	if provider, _, waiting := c.providerWait(routed("queued-same", "ollama-cloud/glm-4.6", false)); !waiting || provider != "ollama-cloud" {
		t.Fatal("a queued item routed to the paused provider is not held")
	}
	if _, _, waiting := c.providerWait(routed("queued-other", "anthropic/claude", false)); waiting {
		t.Fatal("a queued item routed to another provider is held")
	}
	if _, _, waiting := c.providerWait(routed("started-same", "ollama-cloud/glm-4.6", true)); waiting {
		t.Fatal("a started item whose own turn was not limited is held")
	}
	if _, _, waiting := c.providerWait(FactoryItem{ID: "limited", State: "implementing"}); !waiting {
		t.Fatal("the item whose turn was limited is not held")
	}
	clock.advance(5*time.Minute + time.Second)
	if _, _, waiting := c.providerWait(FactoryItem{ID: "limited", State: "implementing"}); waiting {
		t.Fatal("the item is still held after the pause lifted")
	}
	if len(c.Health().ProviderPauses) != 0 {
		t.Fatal("health still reports a pause that has lifted")
	}
}
