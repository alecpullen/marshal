package bridge

// This file pins the operator's explicit lifecycle control over a retained
// record: the two routes plan 1.3's agent view advertises (POST
// /api/agents/{id}/pause and .../resume), what they answer, and that they drive
// the fleet's own Pause and Resume rather than a second lifecycle.

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// savedWorkspace is the persisted workspace as it stands now, so a test can
// tell whether an action wrote the intent: every save renames a fresh file over
// the record, so a save always changes the file's identity and an action that
// wrote nothing leaves it exactly as it was.
func savedWorkspace(t *testing.T, f *Fleet) os.FileInfo {
	t.Helper()
	info, err := os.Stat(f.ws.path)
	if err != nil {
		t.Fatalf("stat the persisted workspace: %v", err)
	}
	return info
}

// lifecycleFleet is a fleet whose agent runtimes are a fake child, so a lifecycle
// action is driven over the real route while nothing is spawned.
func lifecycleFleet(t *testing.T, limit int, agents ...Agent) (*Fleet, *fakeAgent) {
	t.Helper()
	f := newTestFleetWithLimit(t, limit)
	spawned := newFakeAgent()
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{Transport: spawned}, nil }
	for _, a := range agents {
		if err := f.ws.PutAgent(a); err != nil {
			t.Fatal(err)
		}
	}
	return f, spawned
}

// intentOf is one record's persisted lifecycle intent.
func intentOf(t *testing.T, f *Fleet, id string) string {
	t.Helper()
	a, ok := f.ws.Agent(id)
	if !ok {
		t.Fatalf("agent %s is not in the workspace", id)
	}
	return a.DesiredLifecycle
}

// TestTheRecoveryControlPausesThenResumesOverTheRoute is plan 1.3's closing
// gap: the agent view advertises a resume and nothing could send it. Pause and
// resume are driven over the real routes against a fake child, and each
// accepted action writes the operator's intent exactly once and the runtime
// follows it.
func TestTheRecoveryControlPausesThenResumesOverTheRoute(t *testing.T) {
	rec := retainedRecord("a1")
	rec.SessionID = "sess_1"
	f, spawned := lifecycleFleet(t, 2, rec)
	s := NewServer(f)

	// Resume a retained record: the same record, its session and its checkout,
	// and never the prompt it was started with.
	before := savedWorkspace(t, f)
	resumed := doReq(t, s, http.MethodPost, "/api/agents/a1/resume", nil, nil)
	if resumed.Code != http.StatusAccepted {
		t.Fatalf("POST resume = %d %s, want 202", resumed.Code, resumed.Body)
	}
	var live AgentStatus
	decodeBody(t, resumed, &live)
	if live.ID != "a1" {
		t.Fatalf("the answer names agent %q, want a1", live.ID)
	}
	// A resumed record is not in recovery, so it carries no block at all: its
	// absence means "nothing to report", never "ready".
	if live.Recovery != nil {
		t.Fatalf("a resumed record still reports %+v", live.Recovery)
	}
	if got := intentOf(t, f, "a1"); got != DesiredRunning {
		t.Fatalf("persisted intent = %q, want %q", got, DesiredRunning)
	}
	if os.SameFile(before, savedWorkspace(t, f)) {
		t.Fatal("the accepted resume wrote no intent")
	}
	if _, err := f.runtimeForAgent("a1"); err != nil {
		t.Fatalf("the resume left no live runtime: %v", err)
	}
	loads := spawned.calls("session/load")
	if len(loads) != 1 || !strings.Contains(loads[0], `"sessionId":"sess_1"`) {
		t.Fatalf("session/load calls = %v, want one for sess_1", loads)
	}
	if prompts := spawned.calls("session/prompt"); len(prompts) != 0 {
		t.Fatalf("resuming resent the prompt: %v", prompts)
	}

	// Pause: the runtime is released, the record survives, and the answer is
	// the row the fleet list serves, with the operation the operator has next.
	beforePause := savedWorkspace(t, f)
	paused := doReq(t, s, http.MethodPost, "/api/agents/a1/pause", nil, nil)
	if paused.Code != http.StatusAccepted {
		t.Fatalf("POST pause = %d %s, want 202", paused.Code, paused.Body)
	}
	var parked AgentStatus
	decodeBody(t, paused, &parked)
	if parked.Recovery == nil {
		t.Fatal("a paused record carries no recovery block")
	}
	if parked.Recovery.State != contract.RecoveryPaused {
		t.Fatalf("state = %q, want %q", parked.Recovery.State, contract.RecoveryPaused)
	}
	if parked.Recovery.Action != contract.RecoveryActionResume {
		t.Fatalf("action = %q, want %q", parked.Recovery.Action, contract.RecoveryActionResume)
	}
	if parked.Recovery.Checkout != "/p/a1" {
		t.Fatalf("checkout = %q, want the project the files survive in", parked.Recovery.Checkout)
	}
	if got := intentOf(t, f, "a1"); got != DesiredPaused {
		t.Fatalf("persisted intent = %q, want %q", got, DesiredPaused)
	}
	if os.SameFile(beforePause, savedWorkspace(t, f)) {
		t.Fatal("the accepted pause wrote no intent")
	}
	if _, err := f.runtimeForAgent("a1"); err == nil {
		t.Fatal("the paused agent still has a live runtime")
	}
	if _, ok := f.ws.Agent("a1"); !ok {
		t.Fatal("the pause retired the record; it must survive")
	}

	// A second pause is a no-op the fleet reports as success, and it saves
	// nothing: the intent on disk is written once per accepted action, never
	// once per request.
	beforeRepeat := savedWorkspace(t, f)
	again := doReq(t, s, http.MethodPost, "/api/agents/a1/pause", nil, nil)
	if again.Code != http.StatusAccepted {
		t.Fatalf("a second pause = %d %s, want 202", again.Code, again.Body)
	}
	if !os.SameFile(beforeRepeat, savedWorkspace(t, f)) {
		t.Fatal("a second pause rewrote the intent it had already persisted")
	}

	// And the resume that follows puts the same checkout back to work.
	final := doReq(t, s, http.MethodPost, "/api/agents/a1/resume", nil, nil)
	if final.Code != http.StatusAccepted {
		t.Fatalf("POST resume after a pause = %d %s, want 202", final.Code, final.Body)
	}
	var back AgentStatus
	decodeBody(t, final, &back)
	if back.Recovery != nil {
		t.Fatalf("the resumed record still reports %+v", back.Recovery)
	}
	if got := intentOf(t, f, "a1"); got != DesiredRunning {
		t.Fatalf("persisted intent = %q, want %q", got, DesiredRunning)
	}
	rt, err := f.runtimeForAgent("a1")
	if err != nil {
		t.Fatalf("the second resume left no live runtime: %v", err)
	}
	if got := f.sessionIDFor(rt); got != "sess_1" {
		t.Fatalf("the second resume restored session %q, want sess_1", got)
	}
	if spawned.generations() != 2 {
		t.Fatalf("the fake child was started %d times, want one per resume", spawned.generations())
	}
	if loads := spawned.calls("session/load"); len(loads) != 2 {
		t.Fatalf("session/load calls = %d, want one per resume", len(loads))
	}

	// The socket serves the same routes: it is one mux, not two.
	socket := NewServer(f)
	viaSocket := viaHandler(t, socket.SocketHandler(), http.MethodPost, "/api/agents/a1/resume")
	if viaSocket.Code != http.StatusAccepted {
		t.Fatalf("socket POST resume = %d %s, want 202", viaSocket.Code, viaSocket.Body)
	}
}

// TestTheRecoveryControlAnswerIsTheFleetRow: the body is the same AgentStatus
// GET /api/agents reports, so a client replaces its row instead of guessing
// what the action did.
func TestTheRecoveryControlAnswerIsTheFleetRow(t *testing.T) {
	f, _ := lifecycleFleet(t, 2, retainedRecord("a1"))
	s := NewServer(f)

	answer := doReq(t, s, http.MethodPost, "/api/agents/a1/pause", nil, nil)
	if answer.Code != http.StatusAccepted {
		t.Fatalf("POST pause = %d %s, want 202", answer.Code, answer.Body)
	}
	var fromAction AgentStatus
	decodeBody(t, answer, &fromAction)

	listed := doReq(t, s, http.MethodGet, "/api/agents", nil, nil)
	if listed.Code != http.StatusOK {
		t.Fatalf("GET /api/agents = %d %s", listed.Code, listed.Body)
	}
	var rows []AgentStatus
	decodeBody(t, listed, &rows)
	if len(rows) != 1 {
		t.Fatalf("the fleet list holds %d agents, want 1", len(rows))
	}
	if !reflect.DeepEqual(fromAction, rows[0]) {
		pushed, _ := json.Marshal(fromAction)
		listed, _ := json.Marshal(rows[0])
		t.Fatalf("the action answered %s but the list reports %s", pushed, listed)
	}
}

// TestTheRecoveryControlRefusesAStateItCannotActOn: an action that does not
// apply is a definite 409 in the bridge's own words, and it wrote nothing.
func TestTheRecoveryControlRefusesAStateItCannotActOn(t *testing.T) {
	t.Run("a record waiting for a slot is the fleet's to admit", func(t *testing.T) {
		f, _ := lifecycleFleet(t, 2, retainedRecord("a1"))
		f.setRecovery("a1", RecoveryWaiting)
		s := NewServer(f)
		before := savedWorkspace(t, f)

		rec := doReq(t, s, http.MethodPost, "/api/agents/a1/resume", nil, nil)
		if rec.Code != http.StatusConflict {
			t.Fatalf("resume of a waiting record = %d %s, want 409", rec.Code, rec.Body)
		}
		var body map[string]string
		decodeBody(t, rec, &body)
		if !strings.Contains(body["error"], "waiting for a capacity slot") {
			t.Fatalf("the refusal says %q, want the bridge's own words about the slot", body["error"])
		}
		if got := intentOf(t, f, "a1"); got != "" {
			t.Fatalf("the refused resume persisted intent %q", got)
		}
		if !os.SameFile(before, savedWorkspace(t, f)) {
			t.Fatal("the refused resume wrote the workspace")
		}
		if _, err := f.runtimeForAgent("a1"); err == nil {
			t.Fatal("the refused resume started a runtime")
		}
	})

	t.Run("a Factory worker's parking belongs to its item", func(t *testing.T) {
		worker := retainedRecord("w1")
		worker.FactoryItemID = "item-1"
		f, _ := lifecycleFleet(t, 2, worker)
		s := NewServer(f)
		before := savedWorkspace(t, f)

		rec := doReq(t, s, http.MethodPost, "/api/agents/w1/pause", nil, nil)
		if rec.Code != http.StatusConflict {
			t.Fatalf("pause of a Factory worker = %d %s, want 409", rec.Code, rec.Body)
		}
		var body map[string]string
		decodeBody(t, rec, &body)
		if !strings.Contains(body["error"], "Factory item") {
			t.Fatalf("the refusal says %q, want the bridge's own words about the item", body["error"])
		}
		if !os.SameFile(before, savedWorkspace(t, f)) {
			t.Fatal("the refused pause wrote the workspace")
		}
	})
}

// TestTheRecoveryControlOfAnUnknownAgentIs404.
func TestTheRecoveryControlOfAnUnknownAgentIs404(t *testing.T) {
	f, _ := lifecycleFleet(t, 2)
	s := NewServer(f)
	for _, path := range []string{"/api/agents/nope/pause", "/api/agents/nope/resume"} {
		rec := doReq(t, s, http.MethodPost, path, nil, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("POST %s = %d %s, want 404", path, rec.Code, rec.Body)
		}
	}
}

// TestTheRecoveryControlWhileRecoveringIsRetryable: an agent whose start-up
// recovery is still driving it answers 503 with a Retry-After, because the same
// write succeeds once the attempt settles and nothing was changed.
func TestTheRecoveryControlWhileRecoveringIsRetryable(t *testing.T) {
	for _, path := range []string{"/api/agents/a1/pause", "/api/agents/a1/resume"} {
		t.Run(path, func(t *testing.T) {
			f, _ := lifecycleFleet(t, 2, retainedRecord("a1"))
			f.lifecycleWait = 10 * time.Millisecond
			release, ok := f.tryBeginLifecycle("a1")
			if !ok {
				t.Fatal("the lifecycle entry was already held")
			}
			defer release()
			s := NewServer(f)
			before := savedWorkspace(t, f)

			rec := doReq(t, s, http.MethodPost, path, nil, nil)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("POST %s while recovering = %d %s, want 503", path, rec.Code, rec.Body)
			}
			if got := rec.Header().Get("Retry-After"); got == "" {
				t.Fatal("a retryable answer carries no Retry-After")
			}
			var body map[string]string
			decodeBody(t, rec, &body)
			if body["code"] != "agent_recovering" {
				t.Fatalf("code = %q, want agent_recovering", body["code"])
			}
			if !os.SameFile(before, savedWorkspace(t, f)) {
				t.Fatal("the refused write persisted an intent")
			}
		})
	}
}

// TestAForwardCarriesTheRecoveryControl: the Studio sends the action through
// the host forward, so /api/hosts/<name>/api/agents/<id>/resume reaches the
// host's own daemon as POST /api/agents/<id>/resume. A control a forwarded
// client cannot send would be a control that does not exist for it.
func TestAForwardCarriesTheRecoveryControl(t *testing.T) {
	s := NewServer(testFleet(t))
	tunnel := newFakeTunnel(t, okTunnel())
	reportHosts(t, s, liveHost("box", tunnel.socket))

	for _, route := range []string{"pause", "resume"} {
		rec := doReq(t, s, http.MethodPost,
			hostForwardPrefix+"box/api/agents/a1/"+route, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("a forwarded %s = %d %s, want the host's own answer", route, rec.Code, rec.Body)
		}
		seen := tunnel.next(t)
		if seen.method != http.MethodPost || seen.path != "/api/agents/a1/"+route {
			t.Fatalf("the host was sent %s %s, want POST /api/agents/a1/%s",
				seen.method, seen.path, route)
		}
	}
}

// TestTheDaemonAdvertisesTheRecoveryControl: the capability is additive, so an
// older Studio hides the control instead of offering a button that answers 404.
func TestTheDaemonAdvertisesTheRecoveryControl(t *testing.T) {
	s := daemonTestServer(t)
	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/daemon = %d %s", rec.Code, rec.Body)
	}
	var got DaemonInfo
	decodeBody(t, rec, &got)
	for _, cap := range got.Capabilities {
		if cap == contract.CapabilityRecoveryControl {
			return
		}
	}
	t.Fatalf("capabilities = %v, want %q", got.Capabilities, contract.CapabilityRecoveryControl)
}

// TestDrainRecoveryRequeueWakesWhenSlotBecomesAvailable: a record requeued
// because an attempt found no free slot must be woken again when capacity is
// free. The release that frees the slot can land between the attempt's
// tryAcquire failing and its requeue, and its wake would then have found an
// empty queue — leaving the record in RecoveryWaiting with nobody coming back
// for it.
func TestDrainRecoveryRequeueWakesWhenSlotBecomesAvailable(t *testing.T) {
	f := newTestFleetWithLimit(t, 1)
	if err := f.ws.PutAgent(retainedRecord("a1")); err != nil {
		t.Fatal(err)
	}
	// A running queue, as startRecovery installs it: the wake channel and the
	// state map both exist before any record is queued.
	f.rec.mu.Lock()
	f.rec.wake = make(chan struct{}, 1)
	f.rec.state = make(map[string]RecoveryState)
	f.rec.mu.Unlock()

	// No capacity: the record keeps its place, and no wake is invented.
	if !f.slots.tryAcquire() {
		t.Fatal("the only slot was not free")
	}
	f.requeueRecoveryForCapacity("a1")
	select {
	case <-f.rec.wake:
		t.Fatal("the requeue signalled a wake with no capacity free")
	default:
	}
	if got := f.RecoveryQueue(); len(got) != 1 || got[0] != "a1" {
		t.Fatalf("queue = %v after the requeue, want [a1]", got)
	}
	if got := f.Recovery("a1"); got != RecoveryWaiting {
		t.Fatalf("state = %q after the requeue, want %q", got, RecoveryWaiting)
	}

	// Capacity frees between the failed attempt and the requeue: the requeue
	// re-signals, so the record is not stranded.
	f.slots.release()
	f.requeueRecoveryForCapacity("a1")
	select {
	case <-f.rec.wake:
	case <-time.After(time.Second):
		t.Fatal("the requeue signalled no wake with a slot free: the record is stranded in waiting")
	}
}
