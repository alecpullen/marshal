package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// holdRecorder records every session/hold the bridge sends, and can refuse
// them the way an agent without the method does.
type holdRecorder struct {
	mu    sync.Mutex
	calls []bool
	err   error
}

func (r *holdRecorder) call(_ context.Context, _ string, on bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, on)
	return r.err
}

func (r *holdRecorder) all() []bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]bool(nil), r.calls...)
}

// newHoldEnv is a fleet with one live agent and a hold recorder: the terminal
// side is driven through the same combined-hold path a keystroke takes.
func newHoldEnv(t *testing.T) (*termEnv, *holdRecorder) {
	t.Helper()
	e := newTermEnv(t, false)
	r := &holdRecorder{}
	e.f.holdCall = r.call
	return e, r
}

// terminalWants registers a terminal's want, as the first keystroke after a
// release does.
func terminalWants(t *testing.T, e *termEnv, tid string) {
	t.Helper()
	h := e.f.holdFor(e.id)
	h.mu.Lock()
	h.terminals[tid] = true
	h.lastBy = "terminal"
	h.mu.Unlock()
	e.f.syncAgentHold(e.id)
}

// terminalReleases hands the terminal's want back through the same function a
// close, a release route or the idle timer uses.
func terminalReleases(t *testing.T, e *termEnv, tid string) {
	t.Helper()
	e.f.releaseTerminalHold(&terminal{id: tid, agentID: e.id})
}

// personHold takes the route the Studio calls.
func personHold(t *testing.T, e *termEnv, on bool) (held bool, by string) {
	t.Helper()
	body, _ := json.Marshal(map[string]bool{"on": on})
	rec := e.post(t, "POST", "/api/agents/"+e.id+"/hold", string(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("hold on=%v = %d %s", on, rec.Code, rec.Body)
	}
	var out struct {
		Held bool   `json:"held"`
		By   string `json:"by"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("hold body %s: %v", rec.Body, err)
	}
	return out.Held, out.By
}

// TestHoldSendsOnlyChanges pins that the agent is told about a hold when the
// combined answer changes and not otherwise (agent control, decision 6).
func TestHoldSendsOnlyChanges(t *testing.T) {
	e, r := newHoldEnv(t)

	if held, by := personHold(t, e, true); !held || by != "person" {
		t.Fatalf("hold on = held %v by %q, want held by person", held, by)
	}
	// The same want again is not a second call: the agent is already where
	// the holder wants it.
	if held, _ := personHold(t, e, true); !held {
		t.Fatal("holding an already held agent released it")
	}
	if got := len(r.all()); got != 1 {
		t.Fatalf("hold calls = %v, want one", r.all())
	}

	if held, _ := personHold(t, e, false); held {
		t.Fatal("resuming left the agent held")
	}
	if got := r.all(); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("hold calls = %v, want [true false]", got)
	}
}

// TestPersonHoldSurvivesTerminalRelease pins finding 7's bug fixed: a person's
// hold is not released by the terminal that stopped typing.
func TestPersonHoldSurvivesTerminalRelease(t *testing.T) {
	e, r := newHoldEnv(t)

	terminalWants(t, e, "t-1")
	if got := r.all(); len(got) != 1 || !got[0] {
		t.Fatalf("hold calls = %v, want [true]", got)
	}

	// A person holds while the terminal types: the agent is already held, so
	// nothing is sent.
	if held, by := personHold(t, e, true); !held || by != "person,terminal" {
		t.Fatalf("hold on = held %v by %q, want both holders", held, by)
	}
	if got := len(r.all()); got != 1 {
		t.Fatalf("hold calls = %v, want the terminal's one", r.all())
	}

	// The terminal stops typing: the person still holds it.
	terminalReleases(t, e, "t-1")
	if got := len(r.all()); got != 1 {
		t.Fatalf("hold calls after the terminal released = %v, want one", r.all())
	}
	if held, by := personHold(t, e, true); !held || by != "person" {
		t.Fatalf("still held = %v by %q, want held by person", held, by)
	}

	// The person resumes, which is what hands it back.
	if held, _ := personHold(t, e, false); held {
		t.Fatal("resuming left the agent held")
	}
	if got := r.all(); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("hold calls = %v, want [true false]", got)
	}
}

// TestTerminalHoldSurvivesPersonResume is the same rule the other way round: a
// person who resumes releases only their own hold.
func TestTerminalHoldSurvivesPersonResume(t *testing.T) {
	e, r := newHoldEnv(t)

	if held, _ := personHold(t, e, true); !held {
		t.Fatal("hold on did not hold")
	}
	terminalWants(t, e, "t-1")
	if got := len(r.all()); got != 1 {
		t.Fatalf("hold calls = %v, want the person's one", r.all())
	}

	if held, by := personHold(t, e, false); !held || by != "terminal" {
		t.Fatalf("resume = held %v by %q, want still held by the terminal", held, by)
	}
	if got := len(r.all()); got != 1 {
		t.Fatalf("hold calls after the person resumed = %v, want one", r.all())
	}

	terminalReleases(t, e, "t-1")
	if got := r.all(); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("hold calls = %v, want [true false]", got)
	}
}

// TestPersonHoldEndsWhenTheChildRestarts pins the other half of decision 6: the
// hold lives in the agent's own process, so a restarted child is unheld. The
// bridge must stop reporting the old hold, and the person must be able to take
// a fresh one — a want equal to what the old process acknowledged would send
// nothing.
func TestPersonHoldEndsWhenTheChildRestarts(t *testing.T) {
	e, r := newHoldEnv(t)

	if held, by := personHold(t, e, true); !held || by != "person" {
		t.Fatalf("hold on = held %v by %q, want held by person", held, by)
	}
	if got := r.all(); len(got) != 1 || !got[0] {
		t.Fatalf("hold calls = %v, want [true]", got)
	}

	rt, err := e.f.runtimeForAgent(e.id)
	if err != nil {
		t.Fatal(err)
	}
	if rt.child.OnRestart == nil {
		t.Fatal("the agent's child has no restart hook")
	}
	// The replacement process never took the hold: the bridge's own restart
	// hook is what drops the record.
	rt.child.OnRestart()

	if e.f.agentHeld(e.id) {
		t.Fatal("a restarted child is still reported held")
	}
	// The Studio is told, or it would keep the last delta it saw: its thread
	// would still say "Held by you" and offer a Resume that sends nothing.
	deltas := holdDeltas(e.f)
	if len(deltas) == 0 {
		t.Fatal("the restart told nobody the hold ended")
	}
	last := deltas[len(deltas)-1]
	if last.Held == nil || *last.Held {
		t.Fatalf("last hold delta = held %v, want held false", last.Held)
	}
	if held, by, err := e.f.SetPersonHold(e.id, true); err != nil || !held || by != "person" {
		t.Fatalf("hold after the restart = held %v by %q err %v, want a fresh hold", held, by, err)
	}
	if got := r.all(); len(got) != 2 || !got[0] || !got[1] {
		t.Fatalf("hold calls = %v, want [true true]", got)
	}
}

// holdDeltas is every hold delta the fleet published, oldest first.
func holdDeltas(f *Fleet) []contract.FleetDelta {
	var out []contract.FleetDelta
	for _, e := range f.fleetLog.Tail(fleetStreamKey) {
		var d contract.FleetDelta
		if json.Unmarshal(e.Data, &d) == nil && d.Kind == "hold" {
			out = append(out, d)
		}
	}
	return out
}

// TestRestartResetsAnOpenTerminalsWant pins the other half of the restart: an
// open terminal believed it held the old process, so its own want is cleared
// with the record, and the next keystroke takes a hold on the replacement
// rather than typing into an agent it believes is already held.
func TestRestartResetsAnOpenTerminalsWant(t *testing.T) {
	e, r := newHoldEnv(t)

	// The terminal is open and holding, as it is after someone typed.
	t0 := &terminal{id: "t-1", owner: e.id, agentID: e.id, want: true, held: true}
	st := e.f.terminals()
	st.mu.Lock()
	st.byID[e.id] = append(st.byID[e.id], t0)
	st.mu.Unlock()
	// A fake shell has no process, so it leaves the registry before the
	// fleet's own cleanup closes every real one.
	t.Cleanup(func() { st.remove(t0) })
	h := e.f.holdFor(e.id)
	h.mu.Lock()
	h.terminals["t-1"] = true
	h.lastBy = "terminal"
	h.mu.Unlock()
	e.f.syncAgentHold(e.id)
	if got := r.all(); len(got) != 1 || !got[0] {
		t.Fatalf("hold calls = %v, want [true]", got)
	}

	e.f.forgetHold(e.id)

	t0.mu.Lock()
	want, held := t0.want, t0.held
	t0.mu.Unlock()
	if want || held {
		t.Fatalf("the terminal still holds the old process: want=%v held=%v", want, held)
	}
	// The next keystroke's own path: its want is taken again and the new
	// process is told, because the fresh record has acknowledged nothing.
	terminalWants(t, e, "t-1")
	if got := r.all(); len(got) != 2 || !got[0] || !got[1] {
		t.Fatalf("hold calls = %v, want [true true]", got)
	}
}

// TestHoldUnsupported pins the sentence an agent without session/hold answers:
// the screen shows it rather than offering a control that cannot work.
func TestHoldUnsupported(t *testing.T) {
	e, r := newHoldEnv(t)
	r.err = ErrUnsupported{Feature: "hold"}

	body, _ := json.Marshal(map[string]bool{"on": true})
	rec := e.post(t, "POST", "/api/agents/"+e.id+"/hold", string(body))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("hold on an agent without it = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "This agent cannot be held.") {
		t.Fatalf("hold refusal = %s, want the sentence its screen shows", rec.Body)
	}
}

// TestFailedResumeIsRetried pins that a resume the agent did not acknowledge is
// tried again in the background. The person's want is cleared by the resume, so
// no later sync has a reason to send: without the retry the agent would stay
// paused until they pressed Resume again (agent control, decision 6 — a hold
// lasts until they resume it).
func TestFailedResumeIsRetried(t *testing.T) {
	e, _ := newHoldEnv(t)
	e.f.releaseRetry = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond, 10 * time.Millisecond}
	var mu sync.Mutex
	var calls []bool
	failOnce := true
	e.f.holdCall = func(_ context.Context, _ string, on bool) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, on)
		if !on && failOnce {
			failOnce = false
			return errors.New("the agent is unreachable")
		}
		return nil
	}

	if held, by := personHold(t, e, true); !held || by != "person" {
		t.Fatalf("hold on = held %v by %q, want held by person", held, by)
	}
	// The release call fails. The answer says what is true — still held — rather
	// than reporting a release that has not happened.
	if held, by := personHold(t, e, false); !held || by != "person" {
		t.Fatalf("failed resume = held %v by %q, want still held by person", held, by)
	}
	waitFor(t, 5*time.Second, "the retried release to land", func() bool {
		return !e.f.agentHeld(e.id)
	})

	mu.Lock()
	defer mu.Unlock()
	if len(calls) < 3 {
		t.Fatalf("hold calls = %v, want the hold, the failed release and a retry", calls)
	}
	if last := calls[len(calls)-1]; last {
		t.Fatalf("hold calls = %v, want the retry to send a release", calls)
	}
}

// TestATerminalsFailedHandBackYieldsToAPersonHold pins that a retried hand-back
// does not strand its marker while someone else wants the agent held: the
// marker outlived the hold, and agentHeld reports it first, so the fleet kept
// saying Held long after the person resumed and the deltas said otherwise.
func TestATerminalsFailedHandBackYieldsToAPersonHold(t *testing.T) {
	e := newTermEnv(t, false)
	e.f.releaseRetry = []time.Duration{100 * time.Millisecond, 100 * time.Millisecond, 100 * time.Millisecond}
	var mu sync.Mutex
	var calls []bool
	failedRelease := false
	failReleases := true
	e.f.holdCall = func(_ context.Context, _ string, on bool) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, on)
		if !on && failReleases && !failedRelease {
			// Only the terminal's hand-back fails: the person's resume must land.
			failedRelease = true
			return errors.New("the agent is unreachable")
		}
		return nil
	}

	// A terminal holds the agent alone, then closes: its hand-back cannot land,
	// so the agent stays held and a retry is scheduled.
	tid := e.open(t)
	e.input(t, tid, "a")
	e.settled(t)
	e.post(t, "DELETE", "/api/agents/"+e.id+"/terminal/"+tid, "")
	// The person takes the hold while that retry is still outstanding.
	if held, _ := personHold(t, e, true); !held {
		t.Fatal("the person's hold was not taken")
	}
	// Let the retry schedule run out with the person holding.
	time.Sleep(400 * time.Millisecond)

	mu.Lock()
	failReleases = false
	mu.Unlock()
	if held, _ := personHold(t, e, false); held {
		t.Fatal("the person's resume left the agent held")
	}
	if e.f.agentHeld(e.id) {
		t.Fatal("the fleet still reports the agent held after the person resumed")
	}
	st := e.f.terminals()
	st.mu.Lock()
	unreleased := st.unreleased[e.id]
	st.mu.Unlock()
	if unreleased {
		t.Fatal("the hand-back marker outlived the hold")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) < 2 || calls[1] {
		t.Fatalf("hold calls = %v, want a release attempt after the terminal's hold", calls)
	}
}

// TestAStrandedMarkerIsClearedWhenTheReleaseLands pins what the marker means: a
// hand-back that has not gone through *yet*. When one the bridge itself asked
// for lands — here a person's resume after a whole retry schedule had already
// failed — the marker has nothing left to say. Left standing it outlived the
// hold, and agentHeld reports it first, so the fleet kept saying Held while
// every delivered delta said released, until a child restart happened to clear
// it (agent control, decision 6).
func TestAStrandedMarkerIsClearedWhenTheReleaseLands(t *testing.T) {
	e := newTermEnv(t, false)
	e.f.releaseRetry = []time.Duration{10 * time.Millisecond, 10 * time.Millisecond, 10 * time.Millisecond}
	var mu sync.Mutex
	var calls []bool
	failReleases := true
	e.f.holdCall = func(_ context.Context, _ string, on bool) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, on)
		if !on && failReleases {
			return errors.New("the agent is unreachable")
		}
		return nil
	}

	if held, by := personHold(t, e, true); !held || by != "person" {
		t.Fatalf("hold on = held %v by %q, want held by person", held, by)
	}
	// The resume cannot land, so the retry schedule burns out with the marker
	// standing: the agent really is still held.
	if held, _ := personHold(t, e, false); !held {
		t.Fatal("a resume the agent never acknowledged reported a release")
	}
	time.Sleep(200 * time.Millisecond) // the whole retry schedule
	if !e.f.agentHeld(e.id) {
		t.Fatal("the agent was reported released although no release landed")
	}

	// The person holds again — the marker stands, and the agent is where they
	// want it, so nothing is sent — and then resumes, which this time lands.
	mu.Lock()
	failReleases = false
	mu.Unlock()
	if held, _ := personHold(t, e, true); !held {
		t.Fatal("the second hold did not hold")
	}
	if held, _ := personHold(t, e, false); held {
		t.Fatal("the resume that landed still reported the agent held")
	}
	if e.f.agentHeld(e.id) {
		t.Fatal("a stranded marker outlived the release that landed: the fleet still reports the agent held")
	}
	st := e.f.terminals()
	st.mu.Lock()
	unreleased := st.unreleased[e.id]
	st.mu.Unlock()
	if unreleased {
		t.Fatal("the release marker outlived the release that landed")
	}
	deltas := holdDeltas(e.f)
	if len(deltas) == 0 {
		t.Fatal("the release told nobody")
	}
	if last := deltas[len(deltas)-1]; last.Held == nil || *last.Held {
		t.Fatalf("last hold delta = held %v, want held false: the fleet's Held and the deltas must agree", last.Held)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) < 3 || !calls[0] {
		t.Fatalf("hold calls = %v, want the hold, the failed release and the retried one", calls)
	}
}

// TestAHolderJoiningIsAnnounced pins that who holds the agent reaches the
// Studio even when the answer does not change: the thread reads the holder set
// from the last delta, not from the route's answer, so a terminal typing under
// a person's hold must be announced.
func TestAHolderJoiningIsAnnounced(t *testing.T) {
	e, r := newHoldEnv(t)

	if held, by := personHold(t, e, true); !held || by != "person" {
		t.Fatalf("hold on = held %v by %q", held, by)
	}
	// A terminal types under the person's hold: the agent is already held, so
	// nothing is sent.
	terminalWants(t, e, "t-1")
	if got := r.all(); len(got) != 1 {
		t.Fatalf("hold calls = %v, want only the person's hold", got)
	}
	deltas := holdDeltas(e.f)
	if last := deltas[len(deltas)-1]; last.By != "person,terminal" || last.Held == nil || !*last.Held {
		t.Fatalf("last delta = held %v by %q, want held by person,terminal", last.Held, last.By)
	}

	// The terminal lets go under the person's hold: still nothing sent, and who
	// holds it is announced again.
	terminalReleases(t, e, "t-1")
	if got := r.all(); len(got) != 1 {
		t.Fatalf("hold calls = %v, want no release while the person holds", got)
	}
	deltas = holdDeltas(e.f)
	if last := deltas[len(deltas)-1]; last.By != "person" || last.Held == nil || !*last.Held {
		t.Fatalf("last delta = held %v by %q, want held by person", last.Held, last.By)
	}
}

// TestTheHoldRecordIsNotHeldAcrossACall pins the lock discipline: the per-agent
// record is not held across a session/hold call, so a keystroke's own
// bookkeeping — which takes it briefly to start a hold — does not wait out a
// slow or hung agent.
func TestTheHoldRecordIsNotHeldAcrossACall(t *testing.T) {
	e := newTermEnv(t, false)
	inCall := make(chan struct{}, 1)
	release := make(chan struct{})
	var open sync.Once
	unblock := func() { open.Do(func() { close(release) }) }
	// Unblock any in-flight call before the fleet's own cleanup closes it: a
	// call that never returned would hold the agent's call lock, and the
	// fleet's terminal teardown waits on that lock.
	t.Cleanup(unblock)
	e.f.holdCall = func(ctx context.Context, _ string, _ bool) error {
		select {
		case inCall <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = e.f.SetPersonHold(e.id, true)
	}()
	<-inCall // the hold call is in flight

	// The keystroke's bookkeeping: a brief take of the agent's record.
	got := make(chan struct{})
	go func() {
		h := e.f.holdFor(e.id)
		h.mu.Lock()
		h.mu.Unlock()
		close(got)
	}()
	select {
	case <-got:
	case <-time.After(2 * time.Second):
		unblock()
		<-done
		t.Fatal("the agent's hold record was held across a session/hold call")
	}
	unblock()
	<-done
}
