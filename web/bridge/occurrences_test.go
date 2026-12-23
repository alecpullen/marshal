package bridge

// The occurrence ledger's tests (docs/remote-studio/plans/05-notifications.md,
// plan 5 task 3).
//
// There is no push service, browser or proxy here: a webhook receiver is an
// httptest server, a device is the fake sender webpush_test.go already uses, and
// an enrolled host is a fake reader. What that proves is the ledger itself —
// identity, one delivery per destination, the receipt, suppression, restarts
// and the labels an unreachable host gets. What it does not prove is named in
// the plan: a locked phone showing the notification, a real proxy's login
// return, and a second machine's tunnel are plan 7's journeys.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// occurrenceRig is one daemon's occurrence ledger over a state directory that a
// test can reuse for a restart.
type occurrenceRig struct {
	t        *testing.T
	stateDir string
	wsPath   string
	f        *Fleet
	s        *Server
	sender   *fakePush
}

// occurrenceStateDir makes a state directory and a workspace path a test can
// keep across two daemons.
func occurrenceStateDir(t *testing.T) (stateDir, wsPath string) {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "state"), filepath.Join(dir, "fleet.json")
}

// startOccurrenceRig builds a fleet and a server over stateDir, with a writable
// secret store and a fake push sender. publicBase is the home origin links are
// composed at; "" is a daemon with none.
func startOccurrenceRig(t *testing.T, stateDir, wsPath, publicBase string) *occurrenceRig {
	t.Helper()
	ws := NewWorkspace(wsPath)
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	f := NewFleet(ws, "unused", nil, stateDir, Limits{}, "")
	bin, args, env := helperCommand("registry")
	f.newRuntime = func(a Agent) (*Child, error) {
		return &Child{MarshalBin: bin, Args: args, Env: env}, nil
	}
	f.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{MarshalBin: bin, Args: args, Env: env}, nil
	}
	f.SetSecrets(&memSecrets{m: map[string][]byte{}})
	sender := &fakePush{}
	f.SetPushSender(sender)
	fastBackoff(f)
	s := NewServer(f, publicBase)
	// The daemon starts the ledger's loop; a rig is a daemon, so it does too.
	s.StartOccurrences()
	rig := &occurrenceRig{t: t, stateDir: stateDir, wsPath: wsPath, f: f, s: s, sender: sender}
	t.Cleanup(rig.stop)
	return rig
}

// stop ends this daemon's loop. It is idempotent, so a test that restarts may
// call it early and the cleanup calls it again.
func (r *occurrenceRig) stop() {
	r.f.Close()
	// The loop reads this daemon's sources and writes beside them, and its
	// first pass runs whether or not the close arrived first. Joining it here
	// keeps a pass in flight from landing a file in the state directory while
	// the test's t.TempDir is removing it.
	r.s.occurrences.wait()
	// A delivery the notifier already dispatched outlives the close too, and it
	// settles its receipt into the same directory: a receiver that has taken the
	// body is not a ledger that has recorded it. Joining the deliveries last
	// keeps that receipt from landing while the directory is being removed.
	r.f.notify.wait()
}

// askPending stores one unconfirmed submission: the simplest pending decision a
// test can make without starting an agent.
func (r *occurrenceRig) askPending(id, title string) {
	r.t.Helper()
	if err := r.f.ws.PutPending(PendingSpawn{
		ID: id, Title: title, RepoID: "repo-1", Prompt: "do the thing",
		CreatedAt: r.f.now(), ExpiresAt: r.f.now().Add(time.Hour),
	}); err != nil {
		r.t.Fatalf("store the submission: %v", err)
	}
}

// answerPending removes the submission, as an answer on this device or another
// would.
func (r *occurrenceRig) answerPending(id string) {
	r.t.Helper()
	if err := r.f.ws.DeletePending(id); err != nil {
		r.t.Fatalf("answer the submission: %v", err)
	}
}

// subscribe configures one webhook that hears needs_you.
func (r *occurrenceRig) subscribe(url string) {
	r.t.Helper()
	if err := r.f.ws.SetNotifications(NotifyConfig{Webhooks: []Webhook{
		{ID: "w1", URL: url, Events: []string{NotifyNeedsYou}},
	}}); err != nil {
		r.t.Fatalf("configure the webhook: %v", err)
	}
}

// reconcile runs one pass and answers what the ledger holds.
func (r *occurrenceRig) reconcile() contract.NotifyOccurrenceList {
	r.t.Helper()
	if r.s.occurrences == nil {
		r.t.Fatal("this daemon kept no occurrence ledger")
	}
	r.s.occurrences.reconcile(context.Background())
	return r.s.occurrences.list()
}

// record answers one occurrence by its request ID, which is what a test knows
// before the ledger has named the instance.
func (r *occurrenceRig) record(requestID string) (contract.NotifyOccurrence, bool) {
	for _, occ := range r.s.occurrences.list().Occurrences {
		if occ.Ref.ID == requestID {
			return occ, true
		}
	}
	return contract.NotifyOccurrence{}, false
}

// taken answers a copy of what the receiver has taken, under its own lock: the
// handler writes it on its own goroutine.
func (r *receiver) taken() []received {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]received(nil), r.got...)
}

// target answers one destination's entry of an occurrence.
func occurrenceTargetOf(occ contract.NotifyOccurrence, channel, id string) (contract.NotifyOccurrenceTarget, bool) {
	for _, t := range occ.Targets {
		if t.Channel == channel && t.ID == id {
			return t, true
		}
	}
	return contract.NotifyOccurrenceTarget{}, false
}

// firstOccurrence answers the only occurrence a test created.
func (r *occurrenceRig) firstOccurrence() contract.NotifyOccurrence {
	r.t.Helper()
	waitFor(r.t, 5*time.Second, "the ledger to record the ask", func() bool {
		return len(r.s.occurrences.list().Occurrences) == 1
	})
	return r.s.occurrences.list().Occurrences[0]
}

// TestOccurrenceIsDeliveredOncePerDestination covers the core promise: one ask,
// one notification per destination, carrying the ask's own words, the host that
// owns it, a link at the home origin and a stable occurrence ID.
func TestOccurrenceIsDeliveredOncePerDestination(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rc := newReceiver(t)
	rig.subscribe(rc.srv.URL)
	rig.askPending("s-1", "Ship the recovery fix")

	occ := rig.firstOccurrence()

	if occ.Host != occurrenceLocalHost {
		t.Errorf("host = %q, want the local host", occ.Host)
	}
	if !strings.Contains(occ.Ask, "Ship the recovery fix") {
		t.Errorf("ask = %q, want the submission's own title", occ.Ask)
	}
	if want := "https://home.example/inbox?ask=" + url.QueryEscape(occ.ID); occ.URL != want {
		t.Errorf("link = %q, want %q", occ.URL, want)
	}
	if occ.Ref.InstanceID == "" {
		t.Error("the occurrence names no owner instance")
	}
	if occ.Ref.Kind != occurrenceKindIntake || occ.Ref.ID != "s-1" {
		t.Errorf("ref = %+v, want the intake's kind and id", occ.Ref)
	}

	waitFor(t, 5*time.Second, "one delivery", func() bool { return rc.hits.Load() >= 1 })
	got := rc.taken()[0]

	if got.body.Occurrence != occ.ID {
		t.Errorf("occurrenceId = %q, want %q", got.body.Occurrence, occ.ID)
	}
	if got.body.Host != occurrenceLocalHost || !strings.Contains(got.body.Ask, "Ship the recovery fix") {
		t.Errorf("body = %+v, want the ask's words and its host", got.body)
	}
	if got.body.URL != occ.URL || !strings.Contains(got.body.URL, "https://home.example/") {
		t.Errorf("body url = %q, want the home origin's link", got.body.URL)
	}
	// A receiver deduplicates on this ID, so it is the identity and nothing that
	// moves: not the host alias, not the URL, not a timestamp.
	if !strings.HasSuffix(occ.ID, ":intake:s-1") {
		t.Errorf("occurrence id = %q, want the instance, kind and request id", occ.ID)
	}

	// A second reconcile of an unchanged inbox delivers nothing more.
	rig.reconcile()
	time.Sleep(100 * time.Millisecond)
	if n := rc.hits.Load(); n != 1 {
		t.Errorf("hits = %d, want 1: one occurrence is one notification", n)
	}
}

// TestOccurrenceDeliveryIsDeliveredOnceAcrossARestart covers a restart after the
// receipt: the record is read back, the destination stays delivered, and a
// reconcile on the new daemon does not send the same ask a second time.
func TestOccurrenceDeliveryIsDeliveredOnceAcrossARestart(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	first := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rc := newReceiver(t)
	first.subscribe(rc.srv.URL)
	first.askPending("s-1", "Ship the recovery fix")
	occ := first.firstOccurrence()
	waitFor(t, 5*time.Second, "the delivery", func() bool {
		// The body is what the check needs, so wait for the recorded one: a
		// hit is counted before the receiver has read and kept the request.
		return len(rc.taken()) == 1
	})
	waitFor(t, 5*time.Second, "the receipt", func() bool {
		held, _ := first.record("s-1")
		target, ok := occurrenceTargetOf(held, contract.NotifyChannelWebhook, "w1")
		return ok && target.State == contract.NotifyDeliveryDelivered && target.ReceiptAt > 0
	})
	first.stop()

	second := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	waitFor(t, 5*time.Second, "the ledger to be read back", func() bool {
		_, ok := second.record("s-1")
		return ok
	})
	held, _ := second.record("s-1")
	if held.ID != occ.ID {
		t.Errorf("occurrence id after a restart = %q, want %q", held.ID, occ.ID)
	}
	target, ok := occurrenceTargetOf(held, contract.NotifyChannelWebhook, "w1")
	if !ok || target.State != contract.NotifyDeliveryDelivered {
		t.Fatalf("target after a restart = %+v, want the receipt read back", target)
	}
	second.reconcile()
	time.Sleep(150 * time.Millisecond)
	if n := rc.hits.Load(); n != 1 {
		t.Errorf("hits = %d, want 1: a delivered occurrence is not sent again after a restart", n)
	}
}

// TestOccurrenceInterruptedDeliveryRetriesUnderTheSameID covers a restart after
// a send that nothing confirmed: the entry is retried once, under the same
// occurrence ID, so the receiver can deduplicate it.
func TestOccurrenceInterruptedDeliveryRetriesUnderTheSameID(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rc := newReceiver(t)

	// A record an earlier daemon left mid-delivery: the message may have
	// arrived, and nothing recorded an answer.
	seeded := seedInterruptedOccurrence(t, stateDir, contract.NotifyDeliveryDelivering, 1)

	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rig.subscribe(rc.srv.URL)
	rig.askPending("s-1", "Ship the recovery fix")

	waitFor(t, 5*time.Second, "one retry", func() bool { return rc.hits.Load() >= 1 })
	if n := rc.hits.Load(); n != 1 {
		t.Errorf("hits = %d, want 1 retry under the same occurrence ID", n)
	}
	if got := rc.taken()[0].body.Occurrence; got != seeded {
		t.Errorf("occurrenceId = %q, want the interrupted attempt's ID %q", got, seeded)
	}
	waitFor(t, 5*time.Second, "the receipt", func() bool {
		held, _ := rig.record("s-1")
		target, ok := occurrenceTargetOf(held, contract.NotifyChannelWebhook, "w1")
		return ok && target.State == contract.NotifyDeliveryDelivered
	})
}

// TestOccurrenceAnsweredBeforeDeliveryIsNeverSent covers the rule that a
// resolved ask is never delivered: a delivery in flight when the ask is
// answered is suppressed, not sent.
func TestOccurrenceAnsweredBeforeDeliveryIsNeverSent(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rc := newReceiver(t)

	seedInterruptedOccurrence(t, stateDir, contract.NotifyDeliveryDelivering, 1)

	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rig.subscribe(rc.srv.URL)
	// No submission is stored: it was answered while the delivery was in flight.

	waitFor(t, 5*time.Second, "the ask to be resolved", func() bool {
		held, ok := rig.record("s-1")
		return ok && held.Resolved
	})
	held, _ := rig.record("s-1")
	target, ok := occurrenceTargetOf(held, contract.NotifyChannelWebhook, "w1")
	if !ok || target.State != contract.NotifyDeliverySuppressed {
		t.Fatalf("target = %+v, want it suppressed", target)
	}
	if target.Detail == "" {
		t.Error("a suppressed delivery says nothing about why")
	}
	time.Sleep(150 * time.Millisecond)
	if n := rc.hits.Load(); n != 0 {
		t.Errorf("hits = %d, want 0: an answered ask is never delivered", n)
	}
}

// TestOccurrenceOfAnAnsweredAskReadsResolved covers the receipt a link reads
// after sign-in: the ask is gone from the inbox, so the occurrence is resolved
// and the route says when — even though the answer was given on another device.
func TestOccurrenceOfAnAnsweredAskReadsResolved(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rc := newReceiver(t)
	rig.subscribe(rc.srv.URL)
	rig.askPending("s-1", "Ship the recovery fix")
	occ := rig.firstOccurrence()

	// The other device answers it: the inbox stops carrying it here.
	rig.answerPending("s-1")
	rig.reconcile()
	waitFor(t, 5*time.Second, "the occurrence to resolve", func() bool {
		held, ok := rig.record("s-1")
		return ok && held.Resolved && held.ResolvedAt > 0
	})

	rec := doReq(t, rig.s, http.MethodGet, "/api/notifications/occurrences/"+occ.ID, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET the occurrence = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got contract.NotifyOccurrence
	decodeBody(t, rec, &got)
	if !got.Resolved || got.ResolvedAt == 0 {
		t.Errorf("occurrence = %+v, want it resolved with a receipt time", got)
	}
	if got.Ask == "" || got.Host == "" {
		t.Errorf("occurrence = %+v, want the ask's words and its host kept for the receipt", got)
	}
}

// TestOccurrenceRefusedDeliveryIsSurfaced covers a receiver that refuses: the
// destination reads failed with the bridge's own words, and it is not retried
// forever.
func TestOccurrenceRefusedDeliveryIsSurfaced(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rc := newReceiver(t)
	rc.status = func(int) int { return http.StatusBadGateway }
	rig.subscribe(rc.srv.URL)
	rig.askPending("s-1", "Ship the recovery fix")
	rig.firstOccurrence()

	waitFor(t, 5*time.Second, "the refusal", func() bool {
		held, _ := rig.record("s-1")
		target, ok := occurrenceTargetOf(held, contract.NotifyChannelWebhook, "w1")
		return ok && target.State == contract.NotifyDeliveryFailed
	})
	held, _ := rig.record("s-1")
	target, _ := occurrenceTargetOf(held, contract.NotifyChannelWebhook, "w1")
	if target.Detail != "the receiver answered 502" {
		t.Errorf("detail = %q, want the status code in the bridge's words", target.Detail)
	}
	if strings.Contains(strings.ToLower(target.Detail), "endpoint") || strings.Contains(target.Detail, rc.srv.URL) {
		t.Errorf("detail %q repeats the receiver's address", target.Detail)
	}
	if target.ReceiptAt == 0 {
		t.Error("a failed delivery records when it failed")
	}
	// Bounded: a second reconcile does not try again, because the attempts are
	// spent. The event is surfaced rather than retried forever.
	before := rc.hits.Load()
	rig.reconcile()
	time.Sleep(150 * time.Millisecond)
	if after := rc.hits.Load(); after != before {
		t.Errorf("hits = %d, want %d: a bounded delivery stops trying", after, before)
	}
}

// TestOccurrenceAmbiguousDeliveryIsRetriedAndThenUnconfirmed covers the outcome
// nobody can establish: the connection fails after the message may have
// arrived. The bridge retries a bounded number of times and then says so,
// leaving the occurrence ID as the receiver's way to deduplicate.
func TestOccurrenceAmbiguousDeliveryIsRetriedAndThenUnconfirmed(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	dropped := newDroppingReceiver(t)
	rig.subscribe(dropped.URL)
	rig.askPending("s-1", "Ship the recovery fix")
	rig.firstOccurrence()

	waitFor(t, 5*time.Second, "the unconfirmed receipt", func() bool {
		held, _ := rig.record("s-1")
		target, ok := occurrenceTargetOf(held, contract.NotifyChannelWebhook, "w1")
		return ok && target.State == contract.NotifyDeliveryUnconfirmed
	})
	held, _ := rig.record("s-1")
	target, _ := occurrenceTargetOf(held, contract.NotifyChannelWebhook, "w1")
	if !strings.Contains(target.Detail, "may have received") {
		t.Errorf("detail = %q, want the bridge to say the outcome is unknown", target.Detail)
	}
	// One queued attempt, with the notifier's own bounded retries inside it.
	if target.Attempts != 1 {
		t.Errorf("attempts = %d, want 1 queued attempt", target.Attempts)
	}
}

// TestOccurrenceToADeviceCarriesAStableTag covers the device channel: the same
// occurrence reaches the device once, with the occurrence ID as the payload's
// tag so the browser replaces its notification rather than stacking one.
func TestOccurrenceToADeviceCarriesAStableTag(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	device, err := rig.f.notify.push.register(context.Background(), pushRegistration(t, "phone", NotifyNeedsYou))
	if err != nil {
		t.Fatalf("register the device: %v", err)
	}
	rig.askPending("s-1", "Ship the recovery fix")
	occ := rig.firstOccurrence()

	waitFor(t, 5*time.Second, "one push delivery", func() bool {
		rig.sender.mu.Lock()
		defer rig.sender.mu.Unlock()
		return len(rig.sender.sent) == 1
	})
	rig.sender.mu.Lock()
	sent := rig.sender.sent[0]
	rig.sender.mu.Unlock()
	var payload pushPayload
	if err := json.Unmarshal(sent.Payload, &payload); err != nil {
		t.Fatalf("decode the payload: %v", err)
	}
	if payload.Tag != occ.ID {
		t.Errorf("tag = %q, want the occurrence ID %q", payload.Tag, occ.ID)
	}
	if !strings.Contains(payload.Body, "Ship the recovery fix") {
		t.Errorf("body = %q, want the ask's own words", payload.Body)
	}
	if payload.URL != occ.URL {
		t.Errorf("url = %q, want %q", payload.URL, occ.URL)
	}
	waitFor(t, 5*time.Second, "the device's receipt", func() bool {
		held, _ := rig.record("s-1")
		target, ok := occurrenceTargetOf(held, contract.NotifyChannelDevice, device.ID)
		return ok && target.State == contract.NotifyDeliveryDelivered
	})
}

// TestOccurrenceOnAnEnrolledHost covers a remote ask with no public URL of its
// own: the home daemon reads the host's snapshot, and the link is composed at
// the home origin, so a phone can open it.
func TestOccurrenceOnAnEnrolledHost(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rc := newReceiver(t)
	rig.subscribe(rc.srv.URL)
	rig.remote(map[string][]contract.AgentStatus{
		"box": {{
			ID: "a-1", Project: "/srv/work", Status: contract.AgentIdle,
			Pending: &contract.PendingRequest{
				Kind: contract.PendingApproval, ID: "call-1",
				Params: json.RawMessage(`{"command":"rm -rf build","toolName":"shell.run"}`),
			},
			UpdatedAt: time.Now(),
		}},
	})

	waitFor(t, 5*time.Second, "the remote occurrence", func() bool {
		_, ok := rig.record("call-1")
		return ok
	})
	occ, _ := rig.record("call-1")
	if occ.Host != "box" {
		t.Errorf("host = %q, want the owning host's alias", occ.Host)
	}
	if occ.Ask != "rm -rf build" {
		t.Errorf("ask = %q, want the approval's own command", occ.Ask)
	}
	if !strings.HasPrefix(occ.URL, "https://home.example/thread/box/a-1?ask=") {
		t.Errorf("link = %q, want the home origin and the owning thread", occ.URL)
	}
	if occ.Source != contract.CoordinatorSourceRemote {
		t.Errorf("source = %q, want a remote source labelled as such", occ.Source)
	}
	waitFor(t, 5*time.Second, "the delivery", func() bool {
		return len(rc.taken()) == 1
	})
	if got := rc.taken()[0].body.Host; got != "box" {
		t.Errorf("notification host = %q, want the owning host", got)
	}
}

// TestOccurrenceFromAnUnreachableHostIsLabelled covers lost connectivity: a host
// that stops answering keeps its last state, labelled as last evidence, and is
// never resolved by its silence.
func TestOccurrenceFromAnUnreachableHostIsLabelled(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rc := newReceiver(t)
	rig.subscribe(rc.srv.URL)
	rig.remote(map[string][]contract.AgentStatus{
		"box": {{
			ID: "a-1", Pending: &contract.PendingRequest{
				Kind: contract.PendingApproval, ID: "call-1", Params: json.RawMessage(`{"command":"make"}`),
			},
			UpdatedAt: time.Now(),
		}},
	})
	waitFor(t, 5*time.Second, "the remote occurrence", func() bool {
		_, ok := rig.record("call-1")
		return ok
	})

	// The host stops answering.
	rig.remoteFails()
	rig.reconcile()
	waitFor(t, 5*time.Second, "the unreachable label", func() bool {
		held, _ := rig.record("call-1")
		return held.Source == contract.CoordinatorSourceUnavailable
	})
	held, _ := rig.record("call-1")
	if held.Resolved {
		t.Error("an unreachable host's silence resolved the ask")
	}
	if !strings.Contains(held.SourceReason, "did not answer") {
		t.Errorf("source reason = %q, want it to say the host did not answer", held.SourceReason)
	}
	// The read is never an all-clear.
	list := rig.s.occurrences.list()
	if !list.Partial {
		t.Error("an unreadable host produced a complete read")
	}
	if len(list.Sources) < 2 {
		t.Errorf("sources = %+v, want this daemon and the host it could not read", list.Sources)
	}
}

// TestOccurrenceListSaysNothingWhenNothingWasRead covers a read with no sources
// at all: an empty list is not an all-clear.
func TestOccurrenceListSaysNothingWhenNothingWasRead(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	// No reconcile has run: nothing was read.
	list := rig.s.occurrences.list()
	if !list.Partial {
		t.Error("a read with no sources reported itself complete")
	}
	if len(list.Occurrences) != 0 {
		t.Errorf("occurrences = %+v, want none", list.Occurrences)
	}
}

// TestOccurrenceReadAnswersUnknownAndCarriesNoCredential covers the route: a
// daemon with no ledger answers 404, an unknown ID is 404, and a record carries
// the ask's words and no destination credential.
func TestOccurrenceReadAnswersUnknownAndCarriesNoCredential(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rc := newReceiver(t)
	rig.subscribe(rc.srv.URL)
	rig.askPending("s-1", "Ship the recovery fix")
	occ := rig.firstOccurrence()

	if rec := doReq(t, rig.s, http.MethodGet, "/api/notifications/occurrences/nope:nope:nope", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown occurrence = %d, want 404", rec.Code)
	}
	rec := doReq(t, rig.s, http.MethodGet, "/api/notifications/occurrences/"+occ.ID, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("occurrence = %d, body = %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, rc.srv.URL) {
		t.Error("the occurrence read repeats a webhook's address")
	}
	if strings.Contains(body, "p256dh") || strings.Contains(body, "auth") {
		t.Error("the occurrence read carries subscription key material")
	}

	// A server that never opened a ledger says so, rather than answering an
	// empty list a caller would read as "nothing needs you". A fleet always
	// gets a state directory, so this is the hand-built seam the receipts use.
	recorder := httptest.NewRecorder()
	(&Server{}).occurrencesGet(recorder, httptest.NewRequest(http.MethodGet, "/api/notifications/occurrences", nil))
	if recorder.Code != http.StatusNotFound {
		t.Errorf("no-ledger list = %d, want 404", recorder.Code)
	}
}

// TestOccurrenceAskWords pins the wording rule: a notification carries the
// decision's own words, never a generic "you have work".
func TestOccurrenceAskWords(t *testing.T) {
	approval := AgentStatus{ID: "a-1", Pending: &contract.PendingRequest{
		Kind: contract.PendingApproval, ID: "call-1",
		Params: json.RawMessage(`{"command":"go test ./...","toolName":"shell.run"}`),
	}}
	if got := occurrencePendingWords(approval); got != "go test ./..." {
		t.Errorf("approval words = %q, want the command", got)
	}
	question := AgentStatus{ID: "a-1", Pending: &contract.PendingRequest{
		Kind: contract.PendingQuestion, ID: "q-1",
		Params: json.RawMessage(`{"questions":[{"question":"Which branch should this land on?"}]}`),
	}}
	if got := occurrencePendingWords(question); got != "Which branch should this land on?" {
		t.Errorf("question words = %q, want the question", got)
	}
	// A request with no words of its own says what kind it is, and never claims
	// there is vague work somewhere.
	bare := AgentStatus{ID: "a-1", Name: "builder", Pending: &contract.PendingRequest{
		Kind: contract.PendingApproval, ID: "call-2",
	}}
	if got := occurrencePendingWords(bare); !strings.Contains(got, "builder") || !strings.Contains(got, "Approval required") {
		t.Errorf("bare words = %q, want the ask named and its kind", got)
	}
}

// TestOccurrencePendingChoices pins the button rule: only a single question
// that takes one answer, with one or two unambiguous choices, offers buttons.
func TestOccurrencePendingChoices(t *testing.T) {
	question := func(params string) AgentStatus {
		return AgentStatus{ID: "a-1", Pending: &contract.PendingRequest{
			Kind: contract.PendingQuestion, ID: "q-1", Params: json.RawMessage(params),
		}}
	}
	cases := []struct {
		name string
		st   AgentStatus
		want []string
	}{
		{
			name: "two string options",
			st:   question(`{"questions":[{"question":"Which branch?","options":["main","release"]}]}`),
			want: []string{"main", "release"},
		},
		{
			name: "two objects with labels",
			st:   question(`{"questions":[{"question":"Which branch?","options":[{"label":"main","value":"m"},{"label":"release","value":"r"}]}]}`),
			want: []string{"main", "release"},
		},
		{
			name: "one option",
			st:   question(`{"questions":[{"question":"Proceed?","options":["Yes"]}]}`),
			want: []string{"Yes"},
		},
		{
			name: "three options",
			st:   question(`{"questions":[{"question":"Which branch?","options":["a","b","c"]}]}`),
		},
		{
			name: "multi",
			st:   question(`{"questions":[{"question":"Which?","multi":true,"options":["a","b"]}]}`),
		},
		{
			name: "two questions",
			st:   question(`{"questions":[{"question":"One?","options":["a","b"]},{"question":"Two?","options":["c"]}]}`),
		},
		{
			name: "a 61-rune label",
			st:   question(`{"questions":[{"question":"Which?","options":["` + strings.Repeat("x", 61) + `","b"]}]}`),
		},
		{
			name: "two equal labels",
			st:   question(`{"questions":[{"question":"Which?","options":["main","main"]}]}`),
		},
		{
			name: "an approval",
			st: AgentStatus{ID: "a-1", Pending: &contract.PendingRequest{
				Kind: contract.PendingApproval, ID: "call-1",
				Params: json.RawMessage(`{"command":"go test ./...","options":["a","b"]}`),
			}},
		},
		{
			name: "no params",
			st:   AgentStatus{ID: "a-1", Pending: &contract.PendingRequest{Kind: contract.PendingQuestion, ID: "q-1"}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := occurrencePendingChoices(tc.st)
			if len(got) != len(tc.want) {
				t.Fatalf("choices = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("choices = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

// remoteQuestion builds one enrolled host's snapshot with a single one-answer
// question that has two choices.
func remoteQuestion() map[string][]contract.AgentStatus {
	return map[string][]contract.AgentStatus{
		"box": {{
			ID: "a-1", Project: "/srv/work", Status: contract.AgentIdle,
			Pending: &contract.PendingRequest{
				Kind:   contract.PendingQuestion,
				ID:     "q-1",
				Params: json.RawMessage(`{"questions":[{"question":"Which branch should this land on?","options":["main","release"]}]}`),
			},
			UpdatedAt: time.Now(),
		}},
	}
}

// TestOccurrenceChoicesReachADevice covers a question's choices in the push
// payload: the device shows them as buttons.
func TestOccurrenceChoicesReachADevice(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	if _, err := rig.f.notify.push.register(context.Background(), pushRegistration(t, "phone", NotifyNeedsYou)); err != nil {
		t.Fatalf("register the device: %v", err)
	}
	rig.remote(remoteQuestion())

	waitFor(t, 5*time.Second, "one push delivery", func() bool {
		rig.sender.mu.Lock()
		defer rig.sender.mu.Unlock()
		return len(rig.sender.sent) == 1
	})
	rig.sender.mu.Lock()
	sent := rig.sender.sent[0]
	rig.sender.mu.Unlock()
	var payload pushPayload
	if err := json.Unmarshal(sent.Payload, &payload); err != nil {
		t.Fatalf("decode the payload: %v", err)
	}
	want := []string{"main", "release"}
	if len(payload.Actions) != len(want) {
		t.Fatalf("actions = %v, want %v", payload.Actions, want)
	}
	for i := range want {
		if payload.Actions[i] != want[i] {
			t.Fatalf("actions = %v, want %v", payload.Actions, want)
		}
	}
}

// TestOccurrenceChoicesStayOutOfAWebhook pins that a webhook's body is
// unchanged: the choices go only to a device.
func TestOccurrenceChoicesStayOutOfAWebhook(t *testing.T) {
	stateDir, wsPath := occurrenceStateDir(t)
	rig := startOccurrenceRig(t, stateDir, wsPath, "https://home.example/")
	rc := newReceiver(t)
	rig.subscribe(rc.srv.URL)
	rig.remote(remoteQuestion())

	waitFor(t, 5*time.Second, "one delivery", func() bool { return len(rc.taken()) == 1 })
	got := rc.taken()[0]
	if strings.Contains(string(got.raw), `"actions"`) {
		t.Errorf("webhook body = %s, want no actions", got.raw)
	}
}

// TestOccurrenceFactoryWordsExplainRecoveryCauses pins the recovery copy a
// notification carries: a stale reviewer checkout says the review was on an
// older checkout and that the Factory is replacing it, and an outcome the
// bridge could not confirm names the step, never that a worker was lost. A
// legacy decision with no failure code keeps the conservative wording
// (factory stop recovery R3, R4, D4).
func TestOccurrenceFactoryWordsExplainRecoveryCauses(t *testing.T) {
	recovery := func(code string, last FactoryEffect) FactoryItem {
		i := stoppedItem("recovery", "worker outcome uncertain")
		i.Title = "Factory polish 2"
		if last.Kind == "" {
			last.Kind = "review"
		}
		last.FailureCode = code
		i.Effects = []FactoryEffect{last}
		return i
	}
	stale := occurrenceFactoryWords(recovery(
		factoryFailureReviewCheckoutChanged,
		FactoryEffect{Kind: "review", Status: "completed", WorkerRole: "reviewer"},
	))
	if !strings.Contains(stale, "The review was on an older checkout") ||
		!strings.Contains(stale, "Factory is replacing it") {
		t.Errorf("the stale checkout says %q, want the older checkout and its replacement", stale)
	}
	for _, tc := range []struct {
		name string
		code string
		step string
		want string
	}{
		{"a named outcome", factoryFailureOutcomeUnconfirmed, "implement", "the implementation"},
		{"a legacy decision", "", "review", "the review"},
		{"the description step", "", "describe", "the description"},
		{"an unknown step", "", "a_kind_from_a_newer_bridge", "a step"},
	} {
		got := occurrenceFactoryWords(recovery(tc.code, FactoryEffect{Kind: tc.step, Status: "completed"}))
		if !strings.Contains(got, "can't confirm whether "+tc.want+" finished") {
			t.Errorf("%s says %q, want the step named as %q", tc.name, got, tc.want)
		}
		lower := strings.ToLower(got)
		if strings.Contains(lower, "lost track") || strings.Contains(lower, "worker step") {
			t.Errorf("%s says %q, want no lost-track or worker-step claim", tc.name, got)
		}
	}
	bare := stoppedItem("recovery", "worker outcome uncertain")
	bare.Title = "Factory polish 2"
	if got := occurrenceFactoryWords(bare); !strings.Contains(got, "can't confirm whether a step finished") {
		t.Errorf("no effect says %q, want an unnamed step, never the worker", got)
	}
}

// TestOccurrenceIsBoundedAndKeepsResolvedReceipts covers the ledger's bound: it
// keeps a resolved record long enough for a link to read it, and drops the
// oldest records when the bound is reached.
func TestOccurrenceIsBoundedAndKeepsResolvedReceipts(t *testing.T) {
	l := &occurrenceLedger{records: map[string]*occurrenceRecord{}}
	now := time.Now()
	for i := 0; i < occurrenceMaxRecords+8; i++ {
		rec := &occurrenceRecord{ID: "r" + string(rune('a'+i%26)) + string(rune('a'+i/26)), FirstSeenAt: now.UnixMilli()}
		l.records[rec.ID] = rec
		l.order = append(l.order, rec.ID)
	}
	// Make it one over the bound with enough distinct ids.
	for len(l.order) > occurrenceMaxRecords+1 {
		delete(l.records, l.order[0])
		l.order = l.order[1:]
	}
	if !l.boundLocked(now) {
		t.Fatal("boundLocked reported no change")
	}
	if len(l.order) > occurrenceMaxRecords {
		t.Errorf("records = %d, want at most %d", len(l.order), occurrenceMaxRecords)
	}
	// A resolved record older than the keep window goes; one inside it stays,
	// so a link opened after sign-in still reads a receipt.
	kept := &occurrenceLedger{records: map[string]*occurrenceRecord{
		"fresh": {ID: "fresh", FirstSeenAt: now.UnixMilli(), Resolved: true, ResolvedAt: now.UnixMilli()},
		"stale": {ID: "stale", FirstSeenAt: now.UnixMilli(), Resolved: true,
			ResolvedAt: now.Add(-2 * occurrenceResolvedKeep).UnixMilli()},
	}, order: []string{"fresh", "stale"}}
	kept.boundLocked(now)
	if _, ok := kept.records["fresh"]; !ok {
		t.Error("a resolved receipt inside the window was dropped")
	}
	if _, ok := kept.records["stale"]; ok {
		t.Error("a resolved receipt older than the window was kept")
	}
}

// remote installs a fake host report and a fake snapshot reader: one enrolled
// host called "box", whose daemon is live, answering the snapshots by host name.
func (r *occurrenceRig) remote(snapshots map[string][]contract.AgentStatus) {
	r.t.Helper()
	var hosts []contract.DaemonHost
	for name := range snapshots {
		host := liveHost(name, "/tmp/"+name+".sock")
		host.InstanceID = "inst-" + name
		hosts = append(hosts, host)
	}
	reportHosts(r.t, r.s, hosts...)
	r.s.occurrences.setRemoteReader(func(ctx context.Context, host DaemonHost) ([]contract.AgentStatus, error) {
		agents, ok := snapshots[host.Name]
		if !ok {
			return nil, errors.New("no snapshot")
		}
		return agents, nil
	})
}

// remoteFails makes every enrolled host stop answering.
func (r *occurrenceRig) remoteFails() {
	r.s.occurrences.setRemoteReader(func(context.Context, DaemonHost) ([]contract.AgentStatus, error) {
		return nil, errors.New("connection refused")
	})
}

// seedInterruptedOccurrence writes the ledger an earlier daemon left for one
// intake ask on this daemon's own instance, and answers the occurrence ID it
// wrote. The instance is the state directory's: an occurrence's owner is its
// identity, so a record naming another instance belongs to another daemon.
func seedInterruptedOccurrence(t *testing.T, stateDir string, state contract.NotifyDeliveryState, attempts int) string {
	t.Helper()
	instance, err := loadOrCreateInstanceID(stateDir)
	if err != nil {
		t.Fatalf("instance id: %v", err)
	}
	id := instance + ":intake:s-1"
	writeOccurrenceFile(t, stateDir, &occurrenceFile{
		Version: occurrenceFileVersion,
		Records: []*occurrenceRecord{{
			ID: id, InstanceID: instance, Kind: occurrenceKindIntake, RequestID: "s-1",
			Host: occurrenceLocalHost, Ask: "Ship the recovery fix",
			URL:         "https://home.example/inbox?ask=" + url.QueryEscape(id),
			FirstSeenAt: time.Now().UnixMilli(), UpdatedAt: time.Now().UnixMilli(),
			Targets: []*occurrenceTarget{{
				Channel: contract.NotifyChannelWebhook, ID: "w1", State: state, Attempts: attempts,
			}},
		}},
	})
	return id
}

// writeOccurrenceFile writes one ledger file, as an earlier daemon left it.
func writeOccurrenceFile(t *testing.T, stateDir string, file *occurrenceFile) {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatalf("make the state directory: %v", err)
	}
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatalf("marshal the ledger: %v", err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, occurrenceFileName), data, occurrenceFileMode); err != nil {
		t.Fatalf("write the ledger: %v", err)
	}
}

// droppingReceiver accepts a connection and closes it without an answer: a
// transport failure the bridge cannot tell from a message that arrived.
func newDroppingReceiver(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hijacker, ok := w.(http.Hijacker); ok {
			if conn, _, err := hijacker.Hijack(); err == nil {
				if tcp, ok := conn.(*net.TCPConn); ok {
					_ = tcp.SetLinger(0)
				}
				_ = conn.Close()
				return
			}
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)
	return srv
}
