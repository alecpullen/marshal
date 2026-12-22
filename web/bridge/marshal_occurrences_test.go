package bridge

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are MA-2 task 5: a decision Marshal raises reaches a phone the way
// an approval does, once per destination, and a question about an ask the ledger
// is already carrying is not sent twice (docs/marshal-always-on D25).

// marshalAsks keeps the Marshal asks of one read.
func marshalAsks(read occurrenceRead) []occurrenceAsk {
	var out []occurrenceAsk
	for _, ask := range read.Asks {
		if ask.Ref.Kind == occurrenceKindMarshal {
			out = append(out, ask)
		}
	}
	return out
}

// marshalTestDecision is one question with two options, resting on the given
// items.
func marshalTestDecision(question string, basis ...string) contract.MarshalDecision {
	entries := make([]contract.MarshalDecisionBasis, 0, len(basis))
	for _, id := range basis {
		entries = append(entries, contract.MarshalDecisionBasis{ItemID: id, State: "needs_input"})
	}
	return contract.MarshalDecision{
		Question: question, Why: "because the checks could not be read",
		Recommended: "retry",
		Options: []contract.MarshalDecisionOption{
			{ID: "retry", Label: "Retry it now", Reply: "retry it"},
			{ID: "hold", Label: "Hold off", Reply: "leave it"},
		},
		Basis: entries,
	}
}

// TestOccurrenceForStoppedFactory pins the factory's own machinery stopping as
// one Marshal ask on the ledger (MA-3 task 4): the scheduler stopped and a pass
// stuck are one ask each, keyed by the stop's own start, on the page where the
// watch's status says so.
func TestOccurrenceForStoppedFactory(t *testing.T) {
	rig, _ := startFactoryOccurrenceRig(t, "https://home.example/")
	// A factory that runs: no such ask at all.
	if asks := marshalAsks(rig.s.occurrences.localRead(rig.f.now())); len(asks) != 0 {
		t.Fatalf("a running factory stopped nothing: %+v", asks)
	}

	// The scheduler stops at a time the test knows, so the episode's key is
	// its own start.
	stopped := rig.f.now().Add(-time.Minute)
	rig.factoryHealth(t, func(h *factorySchedulerHealth) {
		h.stopped = true
		h.lastErrorAt = stopped
	})
	read := rig.s.occurrences.localRead(rig.f.now())
	asks := marshalAsks(read)
	if len(asks) != 1 {
		t.Fatalf("a stopped factory raised %+v, want one marshal ask", asks)
	}
	ask := asks[0]
	want := "factory-stopped-" + strconv.FormatInt(stopped.UnixMilli(), 10)
	if ask.Ref.ID != want {
		t.Errorf("ask id = %q, want the stop's own start %q", ask.Ref.ID, want)
	}
	if ask.Ask != "The factory's scheduler has stopped; nothing moves until the daemon restarts" {
		t.Errorf("ask = %q, want the stop in the bridge's words", ask.Ask)
	}
	if ask.Destination != "/marshal" || ask.Host != occurrenceLocalHost {
		t.Errorf("ask links %+v, want the local Marshal page", ask)
	}
	// A steady stop is one ask: the same start keys the same occurrence.
	if again := marshalAsks(rig.s.occurrences.localRead(rig.f.now())); len(again) != 1 || again[0].Ref.ID != ask.Ref.ID {
		t.Errorf("a second read of the same stop = %+v, want the one occurrence", again)
	}

	// A pass stuck past its bound is the second episode, keyed by the pass's
	// own start, and names the step it sat in.
	passStart := rig.f.now().Add(-2 * time.Minute)
	rig.factoryHealth(t, func(h *factorySchedulerHealth) {
		h.stopped = false
		h.running = true
		h.stuck = true
		started := passStart
		h.passStartedAt = started
		h.passStep = "the review"
	})
	stuck := marshalAsks(rig.s.occurrences.localRead(rig.f.now()))
	if len(stuck) != 1 {
		t.Fatalf("a stuck pass raised %+v, want the other episode", stuck)
	}
	wantStuck := "factory-stuck-" + strconv.FormatInt(passStart.UnixMilli(), 10)
	if stuck[0].Ref.ID != wantStuck {
		t.Errorf("ask id = %q, want the pass's own start %q", stuck[0].Ref.ID, wantStuck)
	}
	if !strings.Contains(stuck[0].Ask, "A factory pass is stuck") || !strings.Contains(stuck[0].Ask, "the review") {
		t.Errorf("ask = %q, want the stuck pass's work named", stuck[0].Ask)
	}
}

// TestOccurrenceClearsOnRecovery pins the ask's life on the ledger: a stopped
// factory is one occurrence delivered once, its recovery resolves it, and a
// second stop is a second occurrence of its own.
func TestOccurrenceClearsOnRecovery(t *testing.T) {
	rig, _ := startFactoryOccurrenceRig(t, "https://home.example/")
	rc := newReceiver(t)
	rig.subscribe(rc.srv.URL)
	stop := rig.f.now().Add(-time.Minute)
	rig.factoryHealth(t, func(h *factorySchedulerHealth) {
		h.stopped = true
		h.lastErrorAt = stop
	})
	rig.reconcile()

	want := "factory-stopped-" + strconv.FormatInt(stop.UnixMilli(), 10)
	occ, ok := rig.record(want)
	if !ok {
		t.Fatalf("the ledger holds no stopped factory %q", want)
	}
	if occ.Resolved {
		t.Fatal("a stop the factory has not recovered from is pending")
	}
	waitFor(t, 5*time.Second, "one delivery", func() bool { return len(rc.taken()) == 1 })
	if got := rc.taken()[0]; !strings.Contains(got.body.Ask, "scheduler has stopped") {
		t.Errorf("notification = %q, want the stop's own words", got.body.Ask)
	}

	// The factory runs again: the read carries no stop, so the occurrence
	// resolves.
	rig.factoryHealth(t, func(h *factorySchedulerHealth) {
		h.stopped = false
		h.running = true
		h.lastErrorAt = time.Time{}
	})
	rig.reconcile()
	if rec, ok := rig.record(want); !ok || !rec.Resolved {
		t.Fatalf("recovered occurrence = %+v (held %v), want it resolved", rec, ok)
	}

	// A second stop is a second episode: a new key, a new ask.
	later := rig.f.now().Add(time.Minute)
	rig.factoryHealth(t, func(h *factorySchedulerHealth) {
		h.running = false
		h.stopped = true
		h.lastErrorAt = later
	})
	rig.reconcile()
	second := "factory-stopped-" + strconv.FormatInt(later.UnixMilli(), 10)
	if rec, ok := rig.record(second); !ok || rec.Resolved {
		t.Fatalf("second stop = %+v (held %v), want its own pending occurrence", rec, ok)
	}
}

// factoryHealth rewrites the rig's controller's own health, standing in for
// what its run loop would have said. The controller never runs here, so the
// write races nothing.
func (rig *occurrenceRig) factoryHealth(t *testing.T, mutate func(*factorySchedulerHealth)) {
	t.Helper()
	api, ok := any(rig.s.factory).(*factoryAPI)
	if !ok || api.controller == nil {
		t.Fatal("the rig holds no factory controller")
	}
	factoryLocked(&api.controller.healthMu, func() { mutate(&api.controller.health) })
}

// TestOccurrenceForDecision pins that an open decision is one occurrence of kind
// marshal, keyed by the decision's own id, with its question as the text and
// /marshal as its link — and that a settled decision leaves the read, so the
// ledger suppresses an undelivered one by its own rule.
func TestOccurrenceForDecision(t *testing.T) {
	rig, _ := startFactoryOccurrenceRig(t, "https://home.example/")
	watch, err := rig.s.marshalWatchAvailable()
	if err != nil {
		t.Fatalf("watch store: %v", err)
	}
	decision, err := watch.PutDecision(marshalTestDecision("Retry the restack?"))
	if err != nil {
		t.Fatalf("raise the decision: %v", err)
	}

	read := rig.s.occurrences.localRead(rig.f.now())
	if !read.Covers(occurrenceKindMarshal) {
		t.Fatal("a daemon holding a watch does not cover Marshal's own questions")
	}
	asks := marshalAsks(read)
	if len(asks) != 1 {
		t.Fatalf("marshal asks = %d, want one: %+v", len(asks), read.Asks)
	}
	ask := asks[0]
	if ask.Ref.ID != decision.ID {
		t.Errorf("ask id = %q, want the decision's own id %q", ask.Ref.ID, decision.ID)
	}
	if ask.Ref.InstanceID == "" {
		t.Error("the ask names no owner instance")
	}
	if ask.Ask != "Retry the restack?" {
		t.Errorf("ask text = %q, want the question itself", ask.Ask)
	}
	if ask.Destination != "/marshal" {
		t.Errorf("destination = %q, want /marshal", ask.Destination)
	}
	if ask.Host != occurrenceLocalHost {
		t.Errorf("host = %q, want the local host", ask.Host)
	}

	// Answering it settles the card, and a settled card is no longer in the read
	// — which is what makes the ledger suppress a delivery it had not made yet.
	if _, _, err := watch.SettleDecision(decision.ID, contract.MarshalDecisionAnswered, "retry", ""); err != nil {
		t.Fatalf("settle the decision: %v", err)
	}
	if asks := marshalAsks(rig.s.occurrences.localRead(rig.f.now())); len(asks) != 0 {
		t.Fatalf("a settled decision is still an ask: %+v", asks)
	}

	// A second question is a second occurrence, with its own id.
	other, err := watch.PutDecision(marshalTestDecision("Retry the second restack?"))
	if err != nil {
		t.Fatalf("raise the second decision: %v", err)
	}
	asks = marshalAsks(rig.s.occurrences.localRead(rig.f.now()))
	if len(asks) != 1 || asks[0].Ref.ID != other.ID {
		t.Fatalf("marshal asks = %+v, want only the new question %s", asks, other.ID)
	}
}

// TestDecisionAboutKnownAskNotSentTwice pins D25's second half: a question whose
// every item already carries a factory ask in the same read is the ask the ledger
// is already telling the person about, so it is not sent a second time.
func TestDecisionAboutKnownAskNotSentTwice(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	watch, err := rig.s.marshalWatchAvailable()
	if err != nil {
		t.Fatalf("watch store: %v", err)
	}
	stopped := factoryStoppedItem(t, store, "restack-1", "Restack the CLI", "ci_unavailable", rig.f.now())
	if _, err := watch.PutDecision(marshalTestDecision("Retry the restack?", stopped.ID)); err != nil {
		t.Fatalf("raise the decision: %v", err)
	}

	read := rig.s.occurrences.localRead(rig.f.now())
	if len(factoryAsks(read)) != 1 {
		t.Fatalf("the factory ask the question is about is missing: %+v", read.Asks)
	}
	if asks := marshalAsks(read); len(asks) != 0 {
		t.Fatalf("a question about an ask the ledger already carries was sent too: %+v", asks)
	}

	// One item the ledger is not already carrying is enough for the question to
	// be its own news: the second item has no factory ask at all.
	second := factoryReq()
	second.RequestID, second.Title = "restack-2", "Restack the other CLI"
	quiet, err := store.Create(second, rig.f.now())
	if err != nil {
		t.Fatalf("create the quiet item: %v", err)
	}
	both, err := watch.PutDecision(marshalTestDecision("Retry both restacks?", stopped.ID, quiet.ID))
	if err != nil {
		t.Fatalf("raise the second decision: %v", err)
	}
	asks := marshalAsks(rig.s.occurrences.localRead(rig.f.now()))
	if len(asks) != 1 || asks[0].Ref.ID != both.ID {
		t.Fatalf("marshal asks = %+v, want the question that names one unknown ask", asks)
	}
}
