package bridge

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// The operator-state store keeps the operator's own unsent words, the asks they
// closed and where they were working, so two devices reaching one daemon see
// the same thing (remote Studio F04, plan 3 task 2).
//
// These tests drive the store and its routes with no transport of their own: an
// httptest request is the browser, and two of them are two devices.

// newOperatorFixture opens a store in a fresh private directory, with a clock
// the test moves by hand.
func newOperatorFixture(t *testing.T) (*operatorStateStore, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	clock := now
	store, err := openOperatorStateStore(filepath.Join(t.TempDir(), "operator"), func() time.Time { return clock })
	if err != nil {
		t.Fatalf("open operator state: %v", err)
	}
	return store, &clock
}

func TestOperatorStoreIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "operator")
	store, err := openOperatorStateStore(dir, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := store.saveDraft(contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-1", ExpectedRevision: 0, Text: "hello",
	}, false); err != nil {
		t.Fatalf("save: %v", err)
	}
	// What this holds is the operator's own unsent words: no other local
	// account may read the directory or the document.
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("directory mode = %o, want 700", got)
	}
	fileInfo, err := os.Stat(filepath.Join(dir, operatorStateName))
	if err != nil {
		t.Fatalf("stat document: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("document mode = %o, want 600", got)
	}
}

func TestOperatorStoreWidensNothingOnReload(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "operator")
	store, err := openOperatorStateStore(dir, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := store.saveDraft(contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-1", Text: "hello",
	}, false); err != nil {
		t.Fatalf("save: %v", err)
	}
	// A directory an earlier build left readable is tightened rather than used.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, operatorStateName), 0o644); err != nil {
		t.Fatal(err)
	}
	reopened, err := openOperatorStateStore(dir, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	dirInfo, _ := os.Stat(dir)
	fileInfo, _ := os.Stat(filepath.Join(dir, operatorStateName))
	if dirInfo.Mode().Perm() != 0o700 || fileInfo.Mode().Perm() != 0o600 {
		t.Fatalf("modes after reopen = %o/%o, want 700/600",
			dirInfo.Mode().Perm(), fileInfo.Mode().Perm())
	}
	if got, ok := reopened.draft("central", contract.OperatorWorkSession, "s-1"); !ok || got.Text != "hello" {
		t.Fatalf("reopened draft = %+v (found %v)", got, ok)
	}
}

func TestOperatorStoreSavesOnlyTheRevisionItWasGiven(t *testing.T) {
	store, clock := newOperatorFixture(t)
	body := contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1", Text: "first",
	}
	body.RequestID = "r-1"
	saved, err := store.saveDraft(body, false)
	if err != nil {
		t.Fatalf("first save: %v", err)
	}
	if saved.Revision != 1 || saved.Text != "first" || saved.Deleted {
		t.Fatalf("first save = %+v", saved)
	}

	// A second device that still holds revision 1 saves against it.
	*clock = clock.Add(time.Minute)
	body.RequestID = "r-2"
	body.ExpectedRevision = 1
	body.Text = "second"
	if _, err := store.saveDraft(body, false); err != nil {
		t.Fatalf("second save: %v", err)
	}

	// The first device's stale save is refused with the stored copy, so a screen
	// can show both texts and ask which to keep.
	body.RequestID = "r-3"
	body.ExpectedRevision = 1
	body.Text = "first, edited later"
	stale, err := store.saveDraft(body, false)
	if err == nil {
		t.Fatalf("stale save was accepted: %+v", stale)
	}
	if !isOperatorConflict(err) {
		t.Fatalf("stale save error = %v, want a conflict", err)
	}
	if stale.Text != "second" || stale.Revision != 2 {
		t.Fatalf("conflict carried %+v, want the stored revision 2", stale)
	}
	if got, _ := store.draft("central", contract.OperatorWorkSession, "s-1"); got.Text != "second" {
		t.Fatalf("stored text = %q, want the newer one", got.Text)
	}
}

func TestOperatorStoreClearsOnlyTheRevisionItWasGiven(t *testing.T) {
	store, _ := newOperatorFixture(t)
	save := contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-1", Text: "typed here",
	}
	if _, err := store.saveDraft(save, false); err != nil {
		t.Fatalf("save: %v", err)
	}
	// A clear naming a revision the store has moved past keeps the newer text.
	conflict, err := store.deleteDraft(contract.OperatorDraftDeleteRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-2", ExpectedRevision: 7,
	})
	if err == nil || !isOperatorConflict(err) {
		t.Fatalf("clear against a moved draft = %v, want a conflict", err)
	}
	if conflict.Text != "typed here" {
		t.Fatalf("conflict = %+v, want the stored text", conflict)
	}
	cleared, err := store.deleteDraft(contract.OperatorDraftDeleteRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-3", ExpectedRevision: 1,
	})
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if !cleared.Deleted || cleared.Text != "" || cleared.Revision != 2 {
		t.Fatalf("tombstone = %+v, want a clear at revision 2", cleared)
	}
}

func TestOperatorStoreKeepsNoTextOfASentPrompt(t *testing.T) {
	store, _ := newOperatorFixture(t)
	// The text was posted under a request ID the bridge holds a receipt for, so
	// the agent owns it: the store must not keep a second durable copy.
	saved, err := store.saveDraft(contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-1", Text: "this was already sent", SentRequestID: "send-1",
	}, true)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if !saved.Deleted || saved.Text != "" {
		t.Fatalf("sent draft = %+v, want a tombstone with no text", saved)
	}
	if _, err := os.ReadFile(filepath.Join(store.dir, operatorStateName)); err != nil {
		t.Fatalf("read document: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(store.dir, operatorStateName))
	if err != nil {
		t.Fatal(err)
	}
	if containsText(raw, "this was already sent") {
		t.Fatalf("the document holds the sent prompt text:\n%s", raw)
	}
}

func TestOperatorStoreRefusesASecretField(t *testing.T) {
	store, _ := newOperatorFixture(t)
	_, err := store.saveDraft(contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-1", Text: "hunter2", Secret: true,
	}, false)
	if err == nil {
		t.Fatal("a secret field was stored")
	}
	if !isOperatorSecret(err) {
		t.Fatalf("error = %v, want a refusal naming the secret", err)
	}
	if _, ok := store.draft("central", contract.OperatorWorkSession, "s-1"); ok {
		t.Fatal("a refused secret left a record behind")
	}
}

func TestOperatorDismissalFollowsTheOperatorAndLaterOccurrencesStay(t *testing.T) {
	store, _ := newOperatorFixture(t)
	// One pull request's failed fix, as the bridge wrote it at time t.
	first := "central|acme/widgets#12|1700000000"
	dismissed, err := store.dismiss(contract.OperatorDismissalSaveRequest{
		Daemon: "central", Occurrence: first, RequestID: "d-1", Dismissed: true,
	})
	if err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	if !dismissed.Dismissed || dismissed.Revision != 1 {
		t.Fatalf("dismissal = %+v", dismissed)
	}
	// Another device reads the operator's dismissals: the same one is gone there
	// too, and the undo carries its own revision.
	state := store.snapshot("central")
	if len(state.Dismissals) != 1 || state.Dismissals[0].Occurrence != first {
		t.Fatalf("dismissals = %+v", state.Dismissals)
	}
	// The same pull request raises a new ask at a later time: a new occurrence,
	// which is not hidden by the earlier dismissal.
	later := "central|acme/widgets#12|1700009999"
	if got := store.snapshot("central"); containsOccurrence(got.Dismissals, later) {
		t.Fatal("a later occurrence was hidden by an earlier dismissal")
	}
	// Undoing the first dismissal keeps the record, so a device still hiding it
	// learns it is back.
	undone, err := store.dismiss(contract.OperatorDismissalSaveRequest{
		Daemon: "central", Occurrence: first, RequestID: "d-2", ExpectedRevision: 1,
	})
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if undone.Dismissed || undone.Revision != 2 {
		t.Fatalf("undo = %+v", undone)
	}
	if got := store.snapshot("central"); len(got.Dismissals) != 0 {
		t.Fatalf("dismissals after undo = %+v, want none dismissed", got.Dismissals)
	}
}

func TestOperatorStoreRemembersRecentDestinations(t *testing.T) {
	store, clock := newOperatorFixture(t)
	for _, id := range []string{"a", "b", "c"} {
		*clock = clock.Add(time.Minute)
		if _, _, _, err := store.rememberDestination(contract.OperatorDestinationSaveRequest{
			Daemon: "central", Kind: contract.OperatorWorkSession, ID: id, Project: "/home/u/p",
		}, "dest-"+id); err != nil {
			t.Fatalf("remember %s: %v", id, err)
		}
	}
	state := store.snapshot("central")
	if len(state.Destinations) != 3 {
		t.Fatalf("destinations = %+v", state.Destinations)
	}
	// Newest first: a fresh device offers the last place first.
	if state.Destinations[0].ID != "c" || state.Destinations[2].ID != "a" {
		t.Fatalf("destination order = %v", destinationIDs(state.Destinations))
	}
	// A destination is a place, not its content.
	if state.Destinations[0].Project != "/home/u/p" {
		t.Fatalf("destination project = %q", state.Destinations[0].Project)
	}
}

func TestOperatorStoreKeepsDaemonsApart(t *testing.T) {
	store, _ := newOperatorFixture(t)
	if _, err := store.saveDraft(contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-1", Text: "central's reply",
	}, false); err != nil {
		t.Fatalf("save on central: %v", err)
	}
	// The same session id on another daemon is different work: a browser
	// reaching two daemons must not see one's reply on the other.
	if _, ok := store.draft("laptop", contract.OperatorWorkSession, "s-1"); ok {
		t.Fatal("a draft appeared on another daemon under the same id")
	}
	if state := store.snapshot("laptop"); len(state.Drafts) != 0 {
		t.Fatalf("laptop state = %+v, want no drafts", state.Drafts)
	}
}

func TestOperatorStoreReplaysOneRequestIDAndRefusesAMismatch(t *testing.T) {
	store, _ := newOperatorFixture(t)
	body := contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-1", Text: "typed",
	}
	first, err := store.saveDraft(body, false)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	// The same request again resolves the answer it already gave: a lost reply
	// is not turned into a conflict with itself.
	replay, err := store.saveDraft(body, false)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if replay != first {
		t.Fatalf("replay = %+v, want %+v", replay, first)
	}
	// The same ID naming other text is a conflict rather than a second answer.
	body.Text = "different"
	if _, err := store.saveDraft(body, false); err == nil || !isOperatorConflict(err) {
		t.Fatalf("reused request id = %v, want a conflict", err)
	}
}

func TestOperatorStoreSurvivesARestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "operator")
	store, err := openOperatorStateStore(dir, nil)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := store.saveDraft(contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "r-1", Text: "half a reply",
	}, false); err != nil {
		t.Fatalf("save: %v", err)
	}
	if _, err := store.dismiss(contract.OperatorDismissalSaveRequest{
		Daemon: "central", Occurrence: "o-1", RequestID: "d-1", Dismissed: true,
	}); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	reopened, err := openOperatorStateStore(dir, nil)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got, ok := reopened.draft("central", contract.OperatorWorkSession, "s-1"); !ok || got.Text != "half a reply" {
		t.Fatalf("draft after restart = %+v (found %v)", got, ok)
	}
	if state := reopened.snapshot("central"); len(state.Dismissals) != 1 {
		t.Fatalf("dismissals after restart = %+v", state.Dismissals)
	}
}

func TestOperatorStoreRefusesACorruptDocument(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "operator")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, operatorStateName)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A document that cannot be read is unavailable, not empty: reporting empty
	// would hand a fresh device a blank Studio over unsent words.
	if _, err := openOperatorStateStore(dir, nil); err == nil {
		t.Fatal("a corrupt document opened as an empty store")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "{not json" {
		t.Fatalf("the corrupt document was replaced: %q (%v)", raw, err)
	}
}

// TestOperatorRoutesAcrossTwoDevices drives the routes the way two browsers do:
// one types a reply, the second reopens it, both edit, and the one that read the
// older revision is told what it collided with.
func TestOperatorRoutesAcrossTwoDevices(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	s := NewServer(f)

	// Device A opens the state and finds nothing typed yet.
	rec := doReq(t, s, http.MethodGet, "/api/operator/state?daemon=central", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("read state: %d %s", rec.Code, rec.Body.String())
	}
	var state contract.OperatorState
	decodeBody(t, rec, &state)
	if len(state.Drafts) != 0 || len(state.Dismissals) != 0 {
		t.Fatalf("fresh state = %+v", state)
	}

	// A types a reply: the save is conditional on "nothing stored yet".
	rec = doReq(t, s, http.MethodPut, "/api/operator/drafts", contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "a-1", ExpectedRevision: 0, Text: "device A's reply",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("A save: %d %s", rec.Code, rec.Body.String())
	}
	var saved struct {
		Draft contract.OperatorDraft `json:"draft"`
		Sent  bool                   `json:"sent"`
	}
	decodeBody(t, rec, &saved)
	if saved.Draft.Revision != 1 || saved.Draft.Text != "device A's reply" || saved.Sent {
		t.Fatalf("A save = %+v", saved)
	}

	// B reopens: it reads the same shared base revision, not a blank box.
	rec = doReq(t, s, http.MethodGet, "/api/operator/state?daemon=central", nil, nil)
	decodeBody(t, rec, &state)
	if len(state.Drafts) != 1 || state.Drafts[0].Text != "device A's reply" || state.Drafts[0].Revision != 1 {
		t.Fatalf("B read = %+v", state.Drafts)
	}

	// Both edit; B saves first.
	if rec := doReq(t, s, http.MethodPut, "/api/operator/drafts", contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "b-1", ExpectedRevision: 1, Text: "device B's reply",
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("B save: %d %s", rec.Code, rec.Body.String())
	}
	// A has been offline and comes back holding revision 1. Its save is refused
	// with B's text, which is what lets the screen show both and ask.
	rec = doReq(t, s, http.MethodPut, "/api/operator/drafts", contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "a-2", ExpectedRevision: 1, Text: "device A, edited offline",
	}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("A stale save: %d %s", rec.Code, rec.Body.String())
	}
	var conflict struct {
		Code  string                 `json:"code"`
		Draft contract.OperatorDraft `json:"draft"`
	}
	decodeBody(t, rec, &conflict)
	if conflict.Code != "conflict" || conflict.Draft.Text != "device B's reply" {
		t.Fatalf("A conflict = %+v, want both texts", conflict)
	}
	// A's text is still its own to keep, and keeping it is a save against B's
	// revision — the explicit choice.
	if rec := doReq(t, s, http.MethodPut, "/api/operator/drafts", contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "a-3", ExpectedRevision: 2, Text: "device A, edited offline",
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("A resolved by keeping its text: %d %s", rec.Code, rec.Body.String())
	}
}

func TestOperatorRoutesKeepSentTextOutOfTheStore(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	s := NewServer(f)
	// A send the bridge holds a receipt for: the text belongs to the agent now.
	s.receiptStore().records[sendKey{
		SessionID: "s-1", Operation: contract.SendOperationPrompt, RequestID: "send-1",
	}] = sendRecord{SendReceipt: contract.SendReceipt{
		SessionID: "s-1", Operation: contract.SendOperationPrompt, RequestID: "send-1",
		// The fingerprint is what tells the exact text the agent already has
		// from a draft the operator edited after sending it.
		Fingerprint: sendFingerprint(contract.SendOperationPrompt, contract.PromptRequest{Text: "already sent"}),
		State:       contract.SendAccepted,
	}}

	rec := doReq(t, s, http.MethodPut, "/api/operator/drafts", contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "p-1", Text: "already sent", SentRequestID: "send-1",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("save after send: %d %s", rec.Code, rec.Body.String())
	}
	var answer struct {
		Draft contract.OperatorDraft `json:"draft"`
		Sent  bool                   `json:"sent"`
	}
	decodeBody(t, rec, &answer)
	if !answer.Sent || !answer.Draft.Deleted || answer.Draft.Text != "" {
		t.Fatalf("answer = %+v, want the send acknowledged with a tombstone", answer)
	}
}

func TestOperatorRoutesRefuseASecretField(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	s := NewServer(f)
	rec := doReq(t, s, http.MethodPut, "/api/operator/drafts", contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "p-1", Text: "hunter2", Secret: true,
	}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("secret save: %d %s", rec.Code, rec.Body.String())
	}
	var answer struct {
		Code string `json:"code"`
	}
	decodeBody(t, rec, &answer)
	if answer.Code != "secret_refused" {
		t.Fatalf("code = %q, want secret_refused", answer.Code)
	}
}

func TestOperatorRoutesRecordADismissalOnce(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	s := NewServer(f)
	occurrence := "central|acme/widgets#12|1700000000"
	rec := doReq(t, s, http.MethodPut, "/api/operator/dismissals", contract.OperatorDismissalSaveRequest{
		Daemon: "central", Occurrence: occurrence, RequestID: "d-1", Dismissed: true,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss: %d %s", rec.Code, rec.Body.String())
	}
	// The same request again is the same dismissal, not a second revision.
	rec = doReq(t, s, http.MethodPut, "/api/operator/dismissals", contract.OperatorDismissalSaveRequest{
		Daemon: "central", Occurrence: occurrence, RequestID: "d-1", Dismissed: true,
	}, nil)
	var repeated struct {
		Dismissal contract.OperatorDismissal `json:"dismissal"`
	}
	decodeBody(t, rec, &repeated)
	if repeated.Dismissal.Revision != 1 {
		t.Fatalf("replayed dismissal = %+v, want revision 1", repeated.Dismissal)
	}
	// The other device reads it from the state route.
	rec = doReq(t, s, http.MethodGet, "/api/operator/state?daemon=central", nil, nil)
	var state contract.OperatorState
	decodeBody(t, rec, &state)
	if len(state.Dismissals) != 1 || state.Dismissals[0].Occurrence != occurrence {
		t.Fatalf("state dismissals = %+v", state.Dismissals)
	}
}

func TestOperatorRoutesResolveThisDaemonsIdentity(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	s := NewServer(f)
	// A client that names no daemon — the ordinary case, one browser reaching
	// the daemon that served it — is answered by this daemon's own identity, so
	// a draft still belongs to one daemon rather than to an unnamed bucket.
	rec := doReq(t, s, http.MethodGet, "/api/operator/state", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("state without a daemon: %d %s", rec.Code, rec.Body.String())
	}
	var state contract.OperatorState
	decodeBody(t, rec, &state)
	if state.Daemon == "" {
		t.Fatal("the state named no daemon at all")
	}
	// A save that names none lands under that same identity, so the next read
	// finds it rather than opening on a blank box.
	if rec := doReq(t, s, http.MethodPut, "/api/operator/drafts", contract.OperatorDraftSaveRequest{
		WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "p-1", Text: "typed",
	}, nil); rec.Code != http.StatusOK {
		t.Fatalf("unlabelled save: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodGet, "/api/operator/state", nil, nil)
	decodeBody(t, rec, &state)
	if len(state.Drafts) != 1 || state.Drafts[0].Text != "typed" {
		t.Fatalf("unlabelled drafts = %+v", state.Drafts)
	}
}

func TestOperatorRoutesSayUnavailableWithNoStore(t *testing.T) {
	// A bridge with no state directory keeps none, and says so rather than
	// pretending a save happened.
	s := &Server{mux: http.NewServeMux()}
	s.operatorStateRoutes(nil)
	rec := doReq(t, s, http.MethodPut, "/api/operator/drafts", contract.OperatorDraftSaveRequest{
		Daemon: "central", WorkKind: contract.OperatorWorkSession, WorkID: "s-1",
		RequestID: "p-1", Text: "typed",
	}, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("save without a store: %d %s", rec.Code, rec.Body.String())
	}
	var answer struct {
		Code string `json:"code"`
	}
	decodeBody(t, rec, &answer)
	if answer.Code != "unavailable" {
		t.Fatalf("code = %q, want unavailable", answer.Code)
	}
}

// isOperatorConflict reports whether err is the store's revision conflict.
func isOperatorConflict(err error) bool {
	return err != nil && errorsIs(err, errOperatorConflict)
}

// isOperatorSecret reports whether err is the store's refusal of a secret field.
func isOperatorSecret(err error) bool {
	return err != nil && errorsIs(err, errOperatorSecret)
}

// errorsIs is errors.Is, wrapped so this file's helpers read as prose at their
// call sites.
func errorsIs(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// containsText reports whether raw mentions text, without pulling in a string
// search for one assertion's sake.
func containsText(raw []byte, text string) bool {
	for i := 0; i+len(text) <= len(raw); i++ {
		if string(raw[i:i+len(text)]) == text {
			return true
		}
	}
	return false
}

// containsOccurrence reports whether one of dismissals names occurrence.
func containsOccurrence(dismissals []contract.OperatorDismissal, occurrence string) bool {
	for _, d := range dismissals {
		if d.Occurrence == occurrence {
			return true
		}
	}
	return false
}

// destinationIDs is a destination list's ids, for a readable failure message.
func destinationIDs(destinations []contract.OperatorDestination) []string {
	out := make([]string, 0, len(destinations))
	for _, d := range destinations {
		out = append(out, d.ID)
	}
	return out
}

// keep json imported for the decode helper a later route test may use.
var _ = json.Marshal
