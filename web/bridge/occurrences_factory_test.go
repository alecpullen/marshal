package bridge

// The factory half of the occurrence ledger (plan 5 task 4): a work item stopped
// on a decision is one of the things that need the person, so it is one
// occurrence of kind "factory", and the notification path delivers it the way it
// delivers an approval — one line, once per destination, resolved when the
// decision is answered.
//
// What these tests do not prove is the phone, the tunnel and the proxy; those
// are the journey tests' (plan 7), as they are for every other kind.

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// startFactoryOccurrenceRig builds a fleet and a server with a factory journal
// of its own, over a state directory a test may keep.
//
// The ledger's loop is not started here: these tests reconcile by hand, so the
// pass they assert is the pass they ran, and no background pass can read the
// factory before the test has given the daemon one.
func startFactoryOccurrenceRig(t *testing.T, publicBase string) (*occurrenceRig, *FactoryStore) {
	t.Helper()
	stateDir, wsPath := occurrenceStateDir(t)
	ws := NewWorkspace(wsPath)
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	f := NewFleet(ws, "unused", nil, stateDir, Limits{}, "")
	f.SetSecrets(&memSecrets{m: map[string][]byte{}})
	sender := &fakePush{}
	f.SetPushSender(sender)
	fastBackoff(f)
	// The fixture assigns the factory after the server exists, and its tests
	// reconcile by hand: the home worker has nothing to pass, and its first
	// pass would read the factory before the test has given the daemon one.
	s := NewServer(f, publicBase, noCoordinatorWorker{})
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	s.factory = NewFactoryAPI(store, NewFactoryController(store, nil, f.now), f)
	rig := &occurrenceRig{t: t, stateDir: stateDir, wsPath: wsPath, f: f, s: s, sender: sender}
	t.Cleanup(rig.stop)
	return rig, store
}

// factoryStoppedItem stores one work item stopped on a decision of the given
// kind: the state a person has to answer before the item moves again.
func factoryStoppedItem(t *testing.T, store *FactoryStore, requestID, title, kind string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID, req.Title = requestID, title
	item, err := store.Create(req, now)
	if err != nil {
		t.Fatalf("create %s: %v", requestID, err)
	}
	stopped, err := store.Update(item.ID, requestID+"-stop", item.Version, json.RawMessage(`{"stop":true}`),
		func(dst *FactoryItem) error {
			dst.State = "needs_input"
			dst.Decision = &FactoryDecision{
				ID: "decision-" + dst.ID, Kind: kind,
				Reason: "the checks could not be read", CreatedAt: now,
			}
			return nil
		}, now)
	if err != nil {
		t.Fatalf("stop %s on a decision: %v", requestID, err)
	}
	if stopped.Decision == nil || stopped.Decision.ID == "" {
		t.Fatalf("stopped item = %+v, want a decision on it", stopped)
	}
	return stopped
}

// factoryAsks keeps the factory asks of one read.
func factoryAsks(read occurrenceRead) []occurrenceAsk {
	var out []occurrenceAsk
	for _, ask := range read.Asks {
		if ask.Ref.Kind == occurrenceKindFactory {
			out = append(out, ask)
		}
	}
	return out
}

// TestOccurrenceLedgerReadsAFactoryDecision covers the read: an item stopped on a
// decision is one factory ask, keyed by the decision's own ID, linking to the
// item's thread and worded by its title and what stopped it.
func TestOccurrenceLedgerReadsAFactoryDecision(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	item := factoryStoppedItem(t, store, "restack-1", "Restack the CLI", "ci_unavailable", rig.f.now())

	read := rig.s.occurrences.localRead(rig.f.now())
	if !read.Covers(occurrenceKindFactory) {
		t.Fatal("a daemon holding a factory does not cover factory asks")
	}
	asks := factoryAsks(read)
	if len(asks) != 1 {
		t.Fatalf("factory asks = %d, want one: %+v", len(asks), read.Asks)
	}
	ask := asks[0]
	if ask.Ref.ID != item.Decision.ID {
		t.Errorf("ask id = %q, want the decision's own id %q", ask.Ref.ID, item.Decision.ID)
	}
	if ask.Ref.InstanceID == "" {
		t.Error("the ask names no owner instance")
	}
	if ask.Host != occurrenceLocalHost {
		t.Errorf("host = %q, want the local host", ask.Host)
	}
	if ask.Thread != item.ID {
		t.Errorf("thread = %q, want the item's own id %q", ask.Thread, item.ID)
	}
	if want := factoryFloorLink(occurrenceLocalHost, item.ID); ask.Destination != want {
		t.Errorf("destination = %q, want %q", ask.Destination, want)
	}
	if !strings.HasPrefix(ask.Ask, "Restack the CLI") {
		t.Errorf("ask = %q, want it led by the item's title", ask.Ask)
	}
	if !strings.Contains(ask.Ask, "GitHub can't be reached") {
		t.Errorf("ask = %q, want what stopped the item", ask.Ask)
	}
}

// TestOccurrenceLedgerSkipsATerminalFactoryItem covers the guard: an item that
// finished is not waiting for anything, so a decision it left behind is history
// rather than an ask.
//
// The states are the item's own terminal ones. "complete" is deliberately not
// among them, although it reads like one: it is a completion-batch state and a
// completion record's status, and factoryApplyCompletion says in its own words
// that it changes neither State nor any effect. Naming it here would leave the
// real terminal states — closed and discarded — delivering asks nobody can
// answer, and a factory ask on an item that never leaves List() would never
// resolve.
func TestOccurrenceLedgerSkipsATerminalFactoryItem(t *testing.T) {
	for _, state := range []string{"closed", "discarded", "stopped"} {
		t.Run(state, func(t *testing.T) {
			rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
			item := factoryStoppedItem(t, store, "restack-1", "Restack the CLI", "ci_unavailable", rig.f.now())
			if _, err := store.Update(item.ID, "finish-"+state, item.Version, json.RawMessage(`{}`),
				func(dst *FactoryItem) error {
					dst.State = state
					return nil
				}, rig.f.now()); err != nil {
				t.Fatalf("finish %s as %q: %v", item.ID, state, err)
			}
			read := rig.s.occurrences.localRead(rig.f.now())
			if asks := factoryAsks(read); len(asks) != 0 {
				t.Fatalf("a %q item still holding a decision = %d factory asks, want none: %+v", state, len(asks), asks)
			}
		})
	}
	// The control: "complete" is not an item state at all, which is why naming
	// it in the guard was dead. validateFactoryItem's allowlist is the authority,
	// and it refuses the word outright — so no journal can hold one, and the
	// guard cannot depend on it either way.
	t.Run("complete_is_not_an_item_state", func(t *testing.T) {
		rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
		item := factoryStoppedItem(t, store, "restack-1", "Restack the CLI", "ci_unavailable", rig.f.now())
		_, err := store.Update(item.ID, "finish-complete", item.Version, json.RawMessage(`{}`),
			func(dst *FactoryItem) error {
				dst.State = "complete"
				return nil
			}, rig.f.now())
		if err == nil {
			t.Fatal("the store accepted \"complete\" as an item state; the guard's dead half would be live and this test needs rewriting")
		}
		if !strings.Contains(err.Error(), "invalid state") {
			t.Fatalf("refusing \"complete\" answered %v, want an invalid-state refusal", err)
		}
	})
}

// TestOccurrenceLedgerResolvesAnAnsweredFactoryDecision covers the receipt: once
// the decision is answered, the source carries no such ask, so the occurrence is
// resolved rather than left pending forever.
func TestOccurrenceLedgerResolvesAnAnsweredFactoryDecision(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	item := factoryStoppedItem(t, store, "restack-1", "Restack the CLI", "ci_unavailable", rig.f.now())
	rig.reconcile()

	pending, ok := rig.record(item.Decision.ID)
	if !ok {
		t.Fatalf("the ledger holds no %q", item.Decision.ID)
	}
	if pending.Resolved {
		t.Fatal("a pending decision read as resolved")
	}
	if pending.Ref.Kind != occurrenceKindFactory {
		t.Errorf("kind = %q, want %q", pending.Ref.Kind, occurrenceKindFactory)
	}

	// The person answers it, on this device or another: the journal no longer
	// carries a decision and the item moves on.
	if _, err := store.Update(item.ID, "answer-the-stop", item.Version, json.RawMessage(`{"answer":"continue"}`),
		func(dst *FactoryItem) error {
			dst.Decision = nil
			dst.State = "checking"
			return nil
		}, rig.f.now()); err != nil {
		t.Fatalf("answer the decision: %v", err)
	}
	rig.reconcile()

	answered, ok := rig.record(item.Decision.ID)
	if !ok {
		t.Fatalf("the ledger forgot %q instead of resolving it", item.Decision.ID)
	}
	if !answered.Resolved || answered.ResolvedAt == 0 {
		t.Errorf("occurrence = %+v, want it resolved with a receipt time", answered)
	}
	if answered.Ask == "" {
		t.Error("a resolved occurrence kept no words for its receipt")
	}
}

// TestOccurrenceLedgerWithoutAFactoryCoversNoFactoryAsks covers the daemon that
// holds no factory: it cannot read a factory ask, so it must not claim to cover
// one — otherwise an occurrence from before the journal existed would read as
// answered.
func TestOccurrenceLedgerWithoutAFactoryCoversNoFactoryAsks(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")

	read := rig.s.occurrences.localRead(rig.f.now())
	if read.Covers(occurrenceKindFactory) {
		t.Error("a daemon with no factory claims to cover factory asks")
	}
	// The kinds it can read are still covered, so the check above is about the
	// factory and not about a read that covers nothing.
	if !read.Covers(occurrenceKindApproval) {
		t.Error("the local read covers no approvals at all")
	}
}

// TestOccurrenceFactoryDecisionIsDeliveredOnce follows
// TestOccurrenceIsDeliveredOncePerDestination with a factory decision: one ask,
// one notification, carrying the item's own words and its link, and no second
// notification for an unchanged journal.
func TestOccurrenceFactoryDecisionIsDeliveredOnce(t *testing.T) {
	rig, store := startFactoryOccurrenceRig(t, "https://home.example/")
	rc := newReceiver(t)
	rig.subscribe(rc.srv.URL)
	item := factoryStoppedItem(t, store, "restack-1", "Restack the CLI", "ci_unavailable", rig.f.now())
	rig.reconcile()

	occ, ok := rig.record(item.Decision.ID)
	if !ok {
		t.Fatalf("the ledger holds no %q", item.Decision.ID)
	}
	if !strings.HasSuffix(occ.ID, ":"+occurrenceKindFactory+":"+item.Decision.ID) {
		t.Errorf("occurrence id = %q, want the instance, kind and decision id", occ.ID)
	}

	waitFor(t, 5*time.Second, "one delivery", func() bool { return len(rc.taken()) == 1 })
	got := rc.taken()[0]
	if got.body.Occurrence != occ.ID {
		t.Errorf("occurrenceId = %q, want %q", got.body.Occurrence, occ.ID)
	}
	if got.body.Host != occurrenceLocalHost {
		t.Errorf("notification host = %q, want the owning host", got.body.Host)
	}
	if !strings.Contains(got.body.Ask, "Restack the CLI") {
		t.Errorf("notification ask = %q, want the item's own words", got.body.Ask)
	}
	if got.body.URL != occ.URL || !strings.Contains(got.body.URL, factoryFloorLink(occurrenceLocalHost, item.ID)) {
		t.Errorf("notification url = %q, want the item's Floor link at the home origin", got.body.URL)
	}

	// An unchanged journal is not a second notification.
	rig.reconcile()
	time.Sleep(100 * time.Millisecond)
	if n := rc.hits.Load(); n != 1 {
		t.Errorf("hits = %d, want 1: one occurrence is one notification", n)
	}
}
