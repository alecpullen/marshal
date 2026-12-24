package bridge

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests are the durable half of always-on Marshal's stage 1 (MA-2 task 1):
// the watch store, its bounds, the read route and the one act the person has
// over a commitment.

// watchTestCommitment is one commitment with every field set, so a round trip
// that dropped a field would show.
func watchTestCommitment(id string) contract.MarshalCommitment {
	return contract.MarshalCommitment{
		ID:        id,
		Title:     "Ship the parser fix",
		Goal:      "The parser stops eating comments at end of line",
		WaitingOn: "The review of #688",
		Next:      "Reconcile when the checks settle",
		ItemIDs:   []string{"item-a", "item-b"},
		Status:    contract.MarshalCommitmentWatching,
	}
}

// watchTestDecision is one decision offering a command, a place and a reply.
func watchTestDecision() contract.MarshalDecision {
	return contract.MarshalDecision{
		Question:    "Retry the parser fix?",
		Why:         "It stopped with a retryable cause and Marshal has already retried it twice today.",
		Recommended: "retry",
		Options: []contract.MarshalDecisionOption{
			{ID: "retry", Label: "Retry it now", Command: &contract.MarshalDecisionCommand{
				Kind: "retry", ItemID: "item-a", Reason: "the worker stopped on a retryable cause",
			}},
			{ID: "open", Label: "Open the item", OpenItem: "item-a"},
			{ID: "hold", Label: "Hold off", Reply: "Leave it until tomorrow"},
		},
		Basis: []contract.MarshalDecisionBasis{{ItemID: "item-a", State: "stopped"}},
	}
}

// TestWatchStoreRoundTrip pins that what is written is what is read, that it is
// on disk before it is in memory, and that a reopened store holds it.
func TestWatchStoreRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), coordinatorStateSubpath)
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	store, err := openMarshalWatchStore(dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("open watch store: %v", err)
	}
	// An empty watch is a valid answer, not a missing one.
	if snap := store.Snapshot(); len(snap.Commitments) != 0 || len(snap.Decisions) != 0 || len(snap.Actions) != 0 {
		t.Fatalf("a fresh store answered %+v, want nothing", snap)
	}

	commitment, err := store.PutCommitment(watchTestCommitment(""))
	if err != nil {
		t.Fatalf("PutCommitment: %v", err)
	}
	if commitment.ID == "" || !strings.HasPrefix(commitment.ID, "com-") {
		t.Fatalf("a new commitment has id %q, want a minted com- id", commitment.ID)
	}
	if !commitment.CreatedAt.Equal(now) || !commitment.UpdatedAt.Equal(now) {
		t.Errorf("commitment stamped %v / %v, want %v", commitment.CreatedAt, commitment.UpdatedAt, now)
	}

	decision, err := store.PutDecision(watchTestDecision())
	if err != nil {
		t.Fatalf("PutDecision: %v", err)
	}
	if decision.Status != contract.MarshalDecisionOpen {
		t.Errorf("a raised decision is %q, want open", decision.Status)
	}
	action := contract.MarshalAction{ID: "act-1", Kind: "reconcile", ItemID: "item-a", Title: "Ship the parser fix", Reason: "the item stopped"}
	if err := store.RecordAction(action); err != nil {
		t.Fatalf("RecordAction: %v", err)
	}

	// The file is the record: what the store answers is what it wrote.
	path := filepath.Join(dir, marshalWatchName)
	if info, err := os.Stat(path); err != nil {
		t.Fatalf("watch.json: %v", err)
	} else if info.Mode().Perm() != marshalWatchFileMode {
		t.Errorf("watch.json mode %o, want %o", info.Mode().Perm(), marshalWatchFileMode)
	}

	reopened, err := openMarshalWatchStore(dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("reopen watch store: %v", err)
	}
	snap := reopened.Snapshot()
	if len(snap.Commitments) != 1 || len(snap.Decisions) != 1 || len(snap.Actions) != 1 {
		t.Fatalf("reopened watch = %d commitments, %d decisions, %d actions, want one of each",
			len(snap.Commitments), len(snap.Decisions), len(snap.Actions))
	}
	got := snap.Commitments[0]
	if got.ID != commitment.ID || got.Title != "Ship the parser fix" || got.Goal == "" || got.WaitingOn == "" ||
		got.Next != "Reconcile when the checks settle" || len(got.ItemIDs) != 2 || got.Status != contract.MarshalCommitmentWatching {
		t.Errorf("reopened commitment = %+v, want the one written", got)
	}
	gotDecision := snap.Decisions[0]
	if gotDecision.ID != decision.ID || gotDecision.Question != "Retry the parser fix?" || gotDecision.Recommended != "retry" ||
		len(gotDecision.Options) != 3 || len(gotDecision.Basis) != 1 {
		t.Errorf("reopened decision = %+v, want the one raised", gotDecision)
	}
	if cmd := gotDecision.Options[0].Command; cmd == nil || cmd.Kind != "retry" || cmd.ItemID != "item-a" {
		t.Errorf("reopened option command = %+v, want the retry on item-a", cmd)
	}
	if snap.Actions[0].ID != "act-1" || snap.Actions[0].Kind != "reconcile" {
		t.Errorf("reopened action = %+v, want act-1", snap.Actions[0])
	}

	// An update is an update: the identity and the creation time stand, and the
	// record reads as it was last written.
	now = now.Add(time.Hour)
	updated, err := store.PutCommitment(contract.MarshalCommitment{
		ID: commitment.ID, Title: "Ship the parser fix", Goal: "done",
		Status: contract.MarshalCommitmentDone, Outcome: "merged",
	})
	if err != nil {
		t.Fatalf("update commitment: %v", err)
	}
	if updated.ID != commitment.ID || !updated.CreatedAt.Equal(commitment.CreatedAt) {
		t.Errorf("update = id %q created %v, want id %q created %v", updated.ID, updated.CreatedAt, commitment.ID, commitment.CreatedAt)
	}
	if !updated.UpdatedAt.After(commitment.UpdatedAt) {
		t.Errorf("updatedAt did not advance: %v", updated.UpdatedAt)
	}
	if snap := store.Snapshot(); len(snap.Commitments) != 1 || snap.Commitments[0].Status != contract.MarshalCommitmentDone {
		t.Errorf("after the update the store holds %+v, want one done commitment", snap.Commitments)
	}
}

// TestWatchStoreBounds pins every bound the plan names: fifty open commitments,
// five open decisions, two hundred actions and a hundred settled records,
// oldest dropped. Nothing unbounded reaches the document.
func TestWatchStoreBounds(t *testing.T) {
	dir := filepath.Join(t.TempDir(), coordinatorStateSubpath)
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	store, err := openMarshalWatchStore(dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("open watch store: %v", err)
	}

	// Fifty commitments may be watched; the fifty-first is refused.
	for n := 0; n < marshalWatchOpenCommitmentLimit; n++ {
		if _, err := store.PutCommitment(contract.MarshalCommitment{Title: "watch " + string(rune('a'+n%26))}); err != nil {
			t.Fatalf("commitment %d: %v", n, err)
		}
	}
	if _, err := store.PutCommitment(contract.MarshalCommitment{Title: "one too many"}); !errors.Is(err, errMarshalWatchInput) {
		t.Fatalf("the 51st commitment = %v, want a refusal", err)
	}
	if open := len(store.Snapshot().Commitments); open != marshalWatchOpenCommitmentLimit {
		t.Fatalf("the store holds %d open commitments, want %d", open, marshalWatchOpenCommitmentLimit)
	}

	// Settled ones are kept up to their own bound, oldest dropped, and the open
	// ones are never dropped to make room.
	for n := 0; n < marshalWatchSettledLimit+5; n++ {
		now = now.Add(time.Second)
		if _, err := store.PutCommitment(contract.MarshalCommitment{
			Title: "settled", Status: contract.MarshalCommitmentDone, Outcome: "done",
		}); err != nil {
			t.Fatalf("settled commitment %d: %v", n, err)
		}
	}
	settled, stillOpen := 0, 0
	for _, commitment := range store.Snapshot().Commitments {
		if commitment.Status == contract.MarshalCommitmentWatching {
			stillOpen++
			continue
		}
		settled++
	}
	if settled != marshalWatchSettledLimit {
		t.Fatalf("the store kept %d settled commitments, want %d", settled, marshalWatchSettledLimit)
	}
	if stillOpen != marshalWatchOpenCommitmentLimit {
		t.Fatalf("settling dropped open commitments: %d, want %d", stillOpen, marshalWatchOpenCommitmentLimit)
	}

	// Settling one frees its place: the open bound counts what is watched now.
	first := store.Snapshot().Commitments[0]
	if _, err := store.DropCommitment(first.ID); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if _, err := store.PutCommitment(contract.MarshalCommitment{Title: "a freed place"}); err != nil {
		t.Fatalf("a place freed by a drop could not be taken: %v", err)
	}

	// Five decisions may wait; the sixth is refused in the person's words.
	for n := 0; n < marshalWatchOpenDecisionLimit; n++ {
		decision := watchTestDecision()
		decision.Options[0].Command.ItemID = "item-" + string(rune('a'+n))
		decision.Basis = nil
		if _, err := store.PutDecision(decision); err != nil {
			t.Fatalf("decision %d: %v", n, err)
		}
	}
	sixth := watchTestDecision()
	sixth.Options[0].Command.ItemID = "item-z"
	sixth.Basis = nil
	_, err = store.PutDecision(sixth)
	if !errors.Is(err, errMarshalWatchDecisionsFull) {
		t.Fatalf("the sixth open decision = %v, want %v", err, errMarshalWatchDecisionsFull)
	}
	if err == nil || !strings.Contains(err.Error(), "five decisions are already waiting; settle one first") {
		t.Fatalf("the sixth open decision says %q, want the person's words", err)
	}

	// Actions are kept newest first and the oldest is dropped past the bound.
	for n := 0; n < marshalWatchActionLimit+10; n++ {
		now = now.Add(time.Second)
		if err := store.RecordAction(contract.MarshalAction{
			ID: "act-" + string(rune('a'+n%26)) + "-" + watchTestItoa(n), Kind: "reconcile", ItemID: "item-a",
			Title: "t", Reason: "r", At: now,
		}); err != nil {
			t.Fatalf("action %d: %v", n, err)
		}
	}
	// A replay of one action id is the same action, not a second one.
	if err := store.RecordAction(contract.MarshalAction{ID: "act-a-0", Kind: "reconcile", ItemID: "item-a", Title: "t", Reason: "r"}); err != nil {
		t.Fatalf("replayed action: %v", err)
	}
	// The document holds no more than the bound, and the read returns fifty.
	reopened, err := openMarshalWatchStore(dir, func() time.Time { return now })
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	snap := reopened.Snapshot()
	if len(snap.Actions) != marshalWatchSnapshotActionLimit {
		t.Fatalf("the read returns %d actions, want %d", len(snap.Actions), marshalWatchSnapshotActionLimit)
	}
	if !snap.Actions[0].At.After(snap.Actions[1].At) && !snap.Actions[0].At.Equal(snap.Actions[1].At) {
		t.Fatalf("actions are not newest first: %v then %v", snap.Actions[0].At, snap.Actions[1].At)
	}
	data, err := os.ReadFile(filepath.Join(dir, marshalWatchName))
	if err != nil {
		t.Fatalf("read document: %v", err)
	}
	var doc marshalWatchDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	if len(doc.Actions) > marshalWatchActionLimit {
		t.Fatalf("the document holds %d actions, want at most %d", len(doc.Actions), marshalWatchActionLimit)
	}
}

// watchTestItoa is a small decimal renderer, so a test id is not a rune.
func watchTestItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// TestWatchStoreRefusesNewerVersion pins that a document a newer build wrote is
// refused rather than read as an empty watch: "Marshal is watching nothing" is
// a claim this build has no evidence for.
func TestWatchStoreRefusesNewerVersion(t *testing.T) {
	dir := filepath.Join(t.TempDir(), coordinatorStateSubpath)
	if err := os.MkdirAll(dir, coordinatorDirMode); err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{
		"version": marshalWatchVersion + 1,
		"commitments": []contract.MarshalCommitment{
			{ID: "com-future", Title: "from a newer build", Status: contract.MarshalCommitmentWatching},
		},
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, marshalWatchName), data, marshalWatchFileMode); err != nil {
		t.Fatal(err)
	}
	store, err := openMarshalWatchStore(dir, nil)
	if err == nil {
		t.Fatal("a document from a newer build was opened")
	}
	if !errors.Is(err, errMarshalWatchUnavailable) {
		t.Fatalf("opening a newer document = %v, want %v", err, errMarshalWatchUnavailable)
	}
	if store != nil {
		t.Fatal("a store was returned for a document it could not read")
	}

	// The route answers unavailable rather than an empty watch. No worker runs,
	// so it cannot read the coordinator's watch fields beside the test setting
	// them.
	fx := newCoordinatorFixture(t, noCoordinatorWorker{})
	fx.srv.coordinator.watch = nil
	fx.srv.coordinator.watchErr = err
	rec := doReq(t, fx.srv, http.MethodGet, "/api/marshal/watch", nil, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/marshal/watch with an unreadable store = %d %s, want 503", rec.Code, rec.Body)
	}
}

// TestWatchDeltaOnChange pins that every durable change to the watch announces
// itself on the fleet stream, carrying no rows, and that the read answers what
// was written through the store.
func TestWatchDeltaOnChange(t *testing.T) {
	fx := newCoordinatorFixture(t)
	store, err := fx.srv.marshalWatchAvailable()
	if err != nil {
		t.Fatalf("watch store: %v", err)
	}
	countDeltas := func() int {
		n := 0
		for _, event := range fx.f.fleetLog.Tail(fleetStreamKey) {
			var delta contract.MarshalWatchDelta
			if json.Unmarshal(event.Data, &delta) == nil && delta.Kind == contract.DeltaMarshalWatch {
				n++
			}
		}
		return n
	}
	before := countDeltas()

	commitment, err := store.PutCommitment(contract.MarshalCommitment{Title: "Watch the parser fix"})
	if err != nil {
		t.Fatalf("PutCommitment: %v", err)
	}
	if got := countDeltas(); got != before+1 {
		t.Fatalf("putting a commitment emitted %d watch deltas, want %d", got-before, 1)
	}
	if _, err := store.PutDecision(watchTestDecision()); err != nil {
		t.Fatalf("PutDecision: %v", err)
	}
	if got := countDeltas(); got != before+2 {
		t.Fatalf("raising a decision emitted %d watch deltas in all, want %d", got-before, 2)
	}

	// The read answers what the store wrote, through the route the Studio uses.
	rec := doReq(t, fx.srv, http.MethodGet, "/api/marshal/watch", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/marshal/watch = %d %s", rec.Code, rec.Body)
	}
	var watch contract.MarshalWatch
	if err := json.Unmarshal(rec.Body.Bytes(), &watch); err != nil {
		t.Fatalf("decode watch: %v", err)
	}
	if len(watch.Commitments) != 1 || watch.Commitments[0].ID != commitment.ID {
		t.Fatalf("the read holds %+v, want the commitment just written", watch.Commitments)
	}
	if len(watch.Decisions) != 1 || watch.Decisions[0].Status != contract.MarshalDecisionOpen {
		t.Fatalf("the read holds %+v, want the open decision just raised", watch.Decisions)
	}
	if watch.Watching.Paused || !watch.Watching.LastCheckAt.IsZero() {
		t.Errorf("watching = %+v, want its zero value until the watcher lands", watch.Watching)
	}

	// A refusal writes nothing, so it announces nothing.
	if _, err := store.PutCommitment(contract.MarshalCommitment{}); err == nil {
		t.Fatal("a commitment with no title was stored")
	}
	if got := countDeltas(); got != before+2 {
		t.Fatalf("a refused commitment emitted a delta: %d, want %d", got, before+2)
	}
}

// TestDropCommitment pins the person's one act over a commitment: it settles as
// dropped, a repeat answers the same record, and a commitment nobody is watching
// answers 404.
func TestDropCommitment(t *testing.T) {
	fx := newCoordinatorFixture(t)
	store, err := fx.srv.marshalWatchAvailable()
	if err != nil {
		t.Fatalf("watch store: %v", err)
	}
	commitment, err := store.PutCommitment(contract.MarshalCommitment{Title: "Watch the parser fix", Goal: "it stops eating comments"})
	if err != nil {
		t.Fatalf("PutCommitment: %v", err)
	}

	rec := doReq(t, fx.srv, http.MethodPost, "/api/marshal/commitments/"+commitment.ID+"/drop", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("drop = %d %s", rec.Code, rec.Body)
	}
	var dropped contract.MarshalCommitment
	if err := json.Unmarshal(rec.Body.Bytes(), &dropped); err != nil {
		t.Fatalf("decode drop: %v", err)
	}
	if dropped.Status != contract.MarshalCommitmentDropped || dropped.Outcome == "" {
		t.Fatalf("dropped commitment = %+v, want dropped with an outcome", dropped)
	}
	if dropped.ID != commitment.ID || !dropped.CreatedAt.Equal(commitment.CreatedAt) {
		t.Errorf("drop rewrote the record: %+v, want id %q kept", dropped, commitment.ID)
	}

	// Repeating it answers the same record rather than settling it twice.
	again := doReq(t, fx.srv, http.MethodPost, "/api/marshal/commitments/"+commitment.ID+"/drop", nil, nil)
	if again.Code != http.StatusOK {
		t.Fatalf("repeated drop = %d %s", again.Code, again.Body)
	}
	var repeated contract.MarshalCommitment
	if err := json.Unmarshal(again.Body.Bytes(), &repeated); err != nil {
		t.Fatalf("decode repeated drop: %v", err)
	}
	if repeated.Status != dropped.Status || !repeated.UpdatedAt.Equal(dropped.UpdatedAt) {
		t.Errorf("a repeated drop = %+v, want %+v", repeated, dropped)
	}
	// And the read shows it settled, once.
	watch := store.Snapshot()
	if len(watch.Commitments) != 1 || watch.Commitments[0].Status != contract.MarshalCommitmentDropped {
		t.Fatalf("the watch after a drop = %+v", watch.Commitments)
	}

	// A commitment nobody is watching is not found, and nothing is invented.
	if rec := doReq(t, fx.srv, http.MethodPost, "/api/marshal/commitments/com-nope/drop", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("dropping an unknown commitment = %d %s, want 404", rec.Code, rec.Body)
	}
}
