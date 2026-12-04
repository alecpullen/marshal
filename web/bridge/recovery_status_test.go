package bridge

// This file pins the recovery status plan 1.3 puts on the wire: the per-agent
// recovery block, the daemon's fleet-wide capacity and counts, the mixed-version
// response an older daemon sends, and the retryable answer a write to a
// still-recovering agent receives.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// recoveryStatusOf is one agent's recovery block as GET /api/agents would
// report it, or nil when the agent carries none.
func recoveryStatusOf(t *testing.T, f *Fleet, id string) *contract.AgentRecovery {
	t.Helper()
	for _, status := range f.Snapshot() {
		if status.ID != id {
			continue
		}
		return status.Recovery
	}
	t.Fatalf("agent %s is not in the snapshot", id)
	return nil
}

// TestTheAgentViewCarriesWhereRecoveryHasIt pins each recovery state on the
// agent view, with the operation the operator has for it: the five states an
// operator must be able to tell apart (F02), and the retained checkout and
// lost-turn facts beside them.
func TestTheAgentViewCarriesWhereRecoveryHasIt(t *testing.T) {
	cases := []struct {
		state  RecoveryState
		want   contract.RecoveryState
		action contract.RecoveryAction
	}{
		{RecoveryWaiting, contract.RecoveryWaiting, contract.RecoveryActionWait},
		{RecoveryRecovering, contract.RecoveryRecovering, contract.RecoveryActionWait},
		{RecoveryPaused, contract.RecoveryPaused, contract.RecoveryActionResume},
		{RecoveryReady, contract.RecoveryReady, contract.RecoveryActionNone},
		{RecoveryUncertain, contract.RecoveryNeedsIntervention, contract.RecoveryActionResume},
	}
	for _, tc := range cases {
		t.Run(string(tc.state), func(t *testing.T) {
			f := newTestFleetWithLimit(t, 2)
			if err := f.ws.PutAgent(retainedRecord("a1")); err != nil {
				t.Fatal(err)
			}
			f.setRecoveryReason("a1", tc.state, "because the daemon says so")

			got := recoveryStatusOf(t, f, "a1")
			if got == nil {
				t.Fatalf("agent in state %q carries no recovery block", tc.state)
			}
			if got.State != tc.want {
				t.Fatalf("state = %q, want %q", got.State, tc.want)
			}
			if got.Action != tc.action {
				t.Fatalf("action = %q, want %q", got.Action, tc.action)
			}
			if got.Reason != "because the daemon says so" {
				t.Fatalf("reason = %q, want the daemon's own words", got.Reason)
			}
			// The retained checkout is the record's own project for an agent
			// that never had a tree of its own, and it is always named: an
			// operator must be able to find unpublished work (F01).
			if got.Checkout == "" {
				t.Fatal("the recovery block names no retained checkout")
			}
			// Nothing was marked in flight, so the lost turn is unknown
			// rather than invented as interrupted.
			if got.LastTurn != contract.TurnUnknown {
				t.Fatalf("lastTurn = %q, want %q", got.LastTurn, contract.TurnUnknown)
			}
		})
	}
}

// TestTheAgentViewNamesTheCheckoutAndTheLostTurn: a git-sourced agent's
// recovery block names the private tree its files survive in, and a record
// marked in flight when the child went away reports its turn as interrupted.
func TestTheAgentViewNamesTheCheckoutAndTheLostTurn(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	rec := retainedRecord("a1")
	rec.SourceKind = "git"
	rec.Interrupted = true
	if err := f.ws.PutAgent(rec); err != nil {
		t.Fatal(err)
	}
	f.setRecovery("a1", RecoveryUncertain)

	got := recoveryStatusOf(t, f, "a1")
	if got == nil {
		t.Fatal("the git-sourced agent carries no recovery block")
	}
	if want := workspaceDirFor(f.stateDir, "a1"); got.Checkout != want {
		t.Fatalf("checkout = %q, want the retained tree %q", got.Checkout, want)
	}
	if got.LastTurn != contract.TurnInterrupted {
		t.Fatalf("lastTurn = %q for an interrupted turn, want %q", got.LastTurn, contract.TurnInterrupted)
	}
}

// TestAnAgentOutsideRecoveryCarriesNoBlock: a live agent, a Factory worker and
// a record recovery is not holding report nothing, so a client never shows
// recovery controls for work that is not in recovery.
func TestAnAgentOutsideRecoveryCarriesNoBlock(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	if err := f.ws.PutAgent(retainedRecord("a1")); err != nil {
		t.Fatal(err)
	}
	if got := recoveryStatusOf(t, f, "a1"); got != nil {
		t.Fatalf("a record outside recovery carries %+v", got)
	}

	// A retired record never reports a state it no longer has.
	f.setRecovery("a1", RecoveryWaiting)
	if err := f.ws.RemoveAgent("a1"); err != nil {
		t.Fatal(err)
	}
	if got := f.Recovery("a1"); got != RecoveryNone {
		t.Fatalf("a retired record reports %q, want none", got)
	}
}

// TestARecoveryBlockAbsentIsNoRecoveryNotReady pins the mixed-version
// direction: an older daemon omits the field entirely, and its absence means
// "no recovery to report" rather than "ready" or "not recovering".
func TestARecoveryBlockAbsentIsNoRecoveryNotReady(t *testing.T) {
	var older AgentStatus
	legacy := `{"id":"a-1","project":"/p","status":"idle","updatedAt":"2026-01-02T03:04:05Z"}`
	if err := json.Unmarshal([]byte(legacy), &older); err != nil {
		t.Fatalf("decode an older daemon's agent: %v", err)
	}
	if older.Recovery != nil {
		t.Fatalf("an absent recovery block decoded as %+v", older.Recovery)
	}

	// An explicit null is the same statement.
	var nulled AgentStatus
	if err := json.Unmarshal([]byte(`{"id":"a-1","project":"/p","status":"idle","recovery":null}`), &nulled); err != nil {
		t.Fatalf("decode a null recovery block: %v", err)
	}
	if nulled.Recovery != nil {
		t.Fatalf("an explicit null recovered block decoded as %+v", nulled.Recovery)
	}

	// And a daemon that predates the summary answers without one.
	var olderDaemon DaemonInfo
	if err := json.Unmarshal([]byte(`{"version":"0.9.0","profile":"local","pid":1}`), &olderDaemon); err != nil {
		t.Fatalf("decode an older daemon's info: %v", err)
	}
	if olderDaemon.Recovery != nil {
		t.Fatalf("an older daemon's info carries %+v", olderDaemon.Recovery)
	}
}

// TestAnAgentOutsideRecoveryOmitsTheField is the other half of the mixed-version
// contract: this build does not grow an older client's agent document.
func TestAnAgentOutsideRecoveryOmitsTheField(t *testing.T) {
	raw, err := json.Marshal(AgentStatus{ID: "a-1", Project: "/p", Status: "idle"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), "recovery") {
		t.Fatalf("an agent outside recovery encodes %s", raw)
	}
}

// TestTheDaemonReportsRecoveryCapacity: GET /api/daemon carries the capacity
// agents are admitted with, the records waiting for it in order, and how much
// retained work stands in each state, so a fleet with more retained records
// than slots accounts for all of them.
func TestTheDaemonReportsRecoveryCapacity(t *testing.T) {
	f := newTestFleetWithLimit(t, 1)
	for _, id := range []string{"a1", "a2"} {
		if err := f.ws.PutAgent(retainedRecord(id)); err != nil {
			t.Fatal(err)
		}
	}
	paused := retainedRecord("p1")
	paused.DesiredLifecycle = DesiredPaused
	if err := f.ws.PutAgent(paused); err != nil {
		t.Fatal(err)
	}
	// Queue the retained records without attempting them: the excess waits.
	f.StartRecovery(context.Background())

	s := NewServer(f)
	s.SetDaemonInfo(DaemonInfo{Version: "v1", Profile: "local"})
	rec := doReq(t, s, http.MethodGet, "/api/daemon", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/daemon = %d %s", rec.Code, rec.Body)
	}
	var got DaemonInfo
	decodeBody(t, rec, &got)
	if got.Recovery == nil {
		t.Fatal("a daemon holding retained work reports no recovery summary")
	}
	if got.Recovery.Capacity != 1 {
		t.Fatalf("capacity = %d, want 1", got.Recovery.Capacity)
	}
	if got.Recovery.Waiting != 2 || len(got.Recovery.Queued) != 2 {
		t.Fatalf("waiting = %d, queued = %v, want both records waiting", got.Recovery.Waiting, got.Recovery.Queued)
	}
	if got.Recovery.Queued[0] != "a1" || got.Recovery.Queued[1] != "a2" {
		t.Fatalf("queued = %v, want the record order [a1 a2]", got.Recovery.Queued)
	}
	if got.Recovery.Paused != 1 {
		t.Fatalf("paused = %d, want 1", got.Recovery.Paused)
	}
	if got.Recovery.Recovering != 0 || got.Recovery.NeedsIntervention != 0 {
		t.Fatalf("recovering = %d, needsIntervention = %d, want none attempted yet",
			got.Recovery.Recovering, got.Recovery.NeedsIntervention)
	}
}

// TestTheDaemonOmitsRecoveryItDoesNotHave: a fleet holding nothing in recovery
// grows no summary, so an ordinary daemon's answer is what it always was.
func TestTheDaemonOmitsRecoveryItDoesNotHave(t *testing.T) {
	s := daemonTestServer(t)
	rec := viaHandler(t, s.SocketHandler(), http.MethodGet, "/api/daemon")
	if rec.Code != http.StatusOK {
		t.Fatalf("socket /api/daemon = %d %s", rec.Code, rec.Body)
	}
	// The summary field itself, not the word: the daemon advertises the
	// recoveryControl capability whether or not it holds anything retained
	// (daemoninfo.go), and that is a statement about its routes rather than a
	// recovery summary it does not have.
	if strings.Contains(rec.Body.String(), `"recovery":`) {
		t.Fatalf("a daemon with nothing in recovery answers %s", rec.Body)
	}
}

// TestARecoveringWriteIsRetryable closes plan 1.2's known gap: a write to an
// agent whose start-up recovery is still driving it is a retryable conflict,
// not a gateway fault. The write changed nothing, so the client sends it again.
func TestARecoveringWriteIsRetryable(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	if err := f.ws.PutAgent(retainedRecord("a1")); err != nil {
		t.Fatal(err)
	}
	f.lifecycleWait = 10 * time.Millisecond
	// Recovery is driving the agent: the entry is held for the length of the
	// attempt, exactly as an attempt in flight holds it.
	release, ok := f.tryBeginLifecycle("a1")
	if !ok {
		t.Fatal("the lifecycle entry was already held")
	}
	defer release()

	rec := doReq(t, NewServer(f), http.MethodPost, "/api/agents/a1/discard", nil, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("discard of a recovering agent = %d %s, want 503", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Retry-After"); got == "" {
		t.Fatal("a retryable answer carries no Retry-After")
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if body["code"] != "agent_recovering" {
		t.Fatalf("code = %q, want agent_recovering (body %s)", body["code"], rec.Body)
	}
	// Nothing was removed: the same write succeeds once recovery settles.
	if _, ok := f.ws.Agent("a1"); !ok {
		t.Fatal("the refused discard removed the record anyway")
	}
}

// TestARecoveredSessionRetiresAStaleApprovalAndIsRetryable is plan 1.3's
// operator case end to end. A session that was parked on an approval loses that
// request when its child goes away; after the restart its history is restored,
// the stale approval id answers 410 instead of hanging, and a second device can
// inspect the record and retry it — without the retry ever resending the prompt
// the record was started with.
func TestARecoveredSessionRetiresAStaleApprovalAndIsRetryable(t *testing.T) {
	f := newTestFleetWithLimit(t, 2)
	if f.git == nil {
		t.Skip("git not installed")
	}
	spawned := newFakeAgent()
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{Transport: spawned}, nil }
	if err := f.ws.PutRepo(Repo{ID: "r1", URL: newBareRepoFixture(t),
		Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	id, err := f.Spawn(context.Background(), "", SpawnOptions{RepoID: "r1", Prompt: "do the thing"})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	a, ok := f.ws.Agent(id)
	if !ok || a.SessionID == "" {
		t.Fatalf("the fixture's agent = %+v, want a session", a)
	}
	sessionID, checkout := a.SessionID, a.Project

	// The approval the first runtime was parked on. The bridge saw it arrive,
	// which is why the stale id is in its cache at all.
	f.live.observePending(id, observedPending{
		kind: "approval", id: "tc-stale", params: json.RawMessage(`{"toolCallId":"tc-stale"}`),
	})

	// The restart: every runtime is gone, and the records the daemon kept are
	// marked in flight. The record, its session id, its checkout and the ask
	// the bridge last saw are what restoration works from.
	f.dropRuntimesForTest()
	f.slots = newSlots(2)
	if err := f.ws.MarkAllInterrupted(); err != nil {
		t.Fatalf("mark interrupted: %v", err)
	}

	// The restored child answers session/load (the history) and nothing else.
	restored := newFakeAgent()
	var failLoad atomic.Bool
	failLoad.Store(true)
	restored.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "session/load" && failLoad.Load() {
			return nil, &rpcError{Code: -32603, Message: "the child no longer holds that session"}, true
		}
		return nil, nil, false
	}
	f.newRuntime = func(a Agent) (*Child, error) { return &Child{Transport: restored}, nil }

	// The first attempt fails, which is F01's case: a failed restoration is
	// not a retirement.
	f.StartRecovery(context.Background())
	if errs := f.RecoverQueued(); len(errs) == 0 {
		t.Fatal("the failed attempt reported no error")
	}
	if got := f.Recovery(id); got != RecoveryUncertain {
		t.Fatalf("after the failed attempt the record is %q, want %q", got, RecoveryUncertain)
	}
	if _, ok := f.ws.Agent(id); !ok {
		t.Fatal("the failed attempt retired the record")
	}
	if a, _ := f.ws.Agent(id); a.SessionID != sessionID || a.Project != checkout {
		t.Fatalf("the failed attempt changed the record: %+v", a)
	}

	// A second device: its own server, the same daemon. It can see what
	// survived, and what to do about it.
	second := NewServer(f)
	statuses := getJSON(t, second, "/api/agents")
	if !strings.Contains(statuses, `"state":"needs-intervention"`) {
		t.Fatalf("a second device cannot see the interrupted record: %s", statuses)
	}
	if !strings.Contains(statuses, `"checkout":"`+checkout+`"`) {
		t.Fatalf("the recovery block names no retained checkout: %s", statuses)
	}
	if !strings.Contains(statuses, `"lastTurn":"interrupted"`) {
		t.Fatalf("the lost turn is not reported as interrupted: %s", statuses)
	}
	if !strings.Contains(statuses, `"action":"resume"`) {
		t.Fatalf("the operator has no resume offered: %s", statuses)
	}

	// The stale approval link is retired, not left hanging: the request's
	// session is gone, so resolving it is a definite 410.
	stale := doReq(t, second, http.MethodPost, "/api/permissions/tc-stale",
		map[string]any{"allow": true}, nil)
	if stale.Code != http.StatusGone {
		t.Fatalf("resolving a stale approval = %d %s, want 410", stale.Code, stale.Body)
	}
	// And the agent view stops advertising it, so a client is not handed an
	// id that can only answer 410.
	if strings.Contains(statuses, "tc-stale") {
		t.Fatalf("the agent view still advertises the retired approval: %s", statuses)
	}

	// The retry: the same record, the same session, the same checkout.
	failLoad.Store(false)
	if err := f.Resume(context.Background(), id); err != nil {
		t.Fatalf("the retry did not restore the record: %v", err)
	}
	rt, err := f.runtimeForAgent(id)
	if err != nil {
		t.Fatalf("the retry left no live runtime: %v", err)
	}
	if rt.root != checkout {
		t.Fatalf("the retry works in %q, want the retained checkout %q", rt.root, checkout)
	}
	if got := f.sessionIDFor(rt); got != sessionID {
		t.Fatalf("the retry restored session %q, want %q", got, sessionID)
	}
	// The history was loaded — twice, once per attempt — and the prompt the
	// record was started with was never sent again.
	loads := restored.calls("session/load")
	if len(loads) != 2 {
		t.Fatalf("session/load calls = %d, want one per attempt", len(loads))
	}
	if !strings.Contains(loads[1], `"sessionId":"`+sessionID+`"`) {
		t.Fatalf("the retry loaded %s, want session %s", loads[1], sessionID)
	}
	if prompts := restored.calls("session/prompt"); len(prompts) != 0 {
		t.Fatalf("retrying recovery resent the prompt: %v", prompts)
	}
	// The retry was an explicit resume, so the record is live and out of
	// recovery: there is nothing left for the operator to act on.
	if got := recoveryStatusOf(t, f, id); got != nil {
		t.Fatalf("after the retry the record still reports %+v, want no recovery block", got)
	}
}
