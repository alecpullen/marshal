package bridge

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// writeMarshalScript writes a stand-in marshal binary under dir and returns
// its path. Two scripts with different bodies have different digests, which is
// what says one build is older than the other.
func writeMarshalScript(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "marshal")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatalf("write the marshal script: %v", err)
	}
	return path
}

// rollFleet builds a fleet on the new build: marshalBin names a script no agent
// was started from, so any agent whose record names another digest is stale.
func rollFleet(t *testing.T) (*Fleet, string, string) {
	t.Helper()
	state := shortStateDir(t)
	newBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v2"`)
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load the workspace: %v", err)
	}
	return NewFleet(ws, newBin, nil, state, Limits{}, "v2"), state, newBin
}

// addRollAgent puts one live agent in the fleet whose own socket record names
// oldBin's build. It returns the transport the agent is served on.
func addRollAgent(t *testing.T, f *Fleet, state, oldBin, id, sid string, active time.Time) *captureTransport {
	t.Helper()
	root := t.TempDir()
	a := Agent{ID: id, Project: root, SessionID: sid, SourceKind: "git"}
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatalf("put agent %s: %v", id, err)
	}
	rec := agentRecord{
		Key: id, PID: os.Getpid(), Token: "tok-" + id,
		Socket:  filepath.Join(state, "c", id+".sock"),
		Marshal: oldBin, Version: "v1",
		MarshalDigest: digestOrEmpty(oldBin),
		StartedAt:     active,
	}
	if err := writeAgentRecord(agentRecordPath(state, id), rec); err != nil {
		t.Fatalf("write the record for %s: %v", id, err)
	}
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/end_work": json.RawMessage(`{}`),
		"session/load":     json.RawMessage(`{}`),
	}}
	c := &Child{Transport: tr, Socket: &SocketServeOptions{StateDir: state, Key: id, Version: "v1"}}
	if err := c.Start(); err != nil {
		t.Fatalf("start the agent %s: %v", id, err)
	}
	t.Cleanup(c.Stop)
	reg := NewRegistry(c)
	reg.track(sid, AgentPath(root))
	reg.mu.Lock()
	if info, ok := reg.sessions[sid]; ok {
		info.lastActive = active
	}
	reg.mu.Unlock()
	f.mu.Lock()
	f.runtimes[id] = &agentRuntime{id: id, root: root, sessionID: sid, child: c, reg: reg}
	f.sessionAgent[sid] = id
	f.mu.Unlock()
	return tr
}

// resumeLog records the runtimes a roll's resume built: how many, and what the
// new runtime was asked to do.
type resumeLog struct {
	mu         sync.Mutex
	transports []*captureTransport
}

func (l *resumeLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.transports)
}

func (l *resumeLog) last() *captureTransport {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.transports) == 0 {
		return nil
	}
	return l.transports[len(l.transports)-1]
}

// calls reports how many times one method reached the newest resumed runtime.
func (l *resumeLog) calls(method string) int {
	tr := l.last()
	if tr == nil {
		return 0
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	n := 0
	for _, f := range tr.seen {
		if f.method == method {
			n++
		}
	}
	return n
}

// stubResumeRuntime gives the fleet a runtime builder that starts no process,
// so a roll's resume works without a real marshal binary.
func stubResumeRuntime(f *Fleet) *resumeLog {
	log := &resumeLog{}
	f.newRuntime = func(a Agent) (*Child, error) {
		tr := &captureTransport{results: map[string]json.RawMessage{
			"session/load":     json.RawMessage(`{}`),
			"session/end_work": json.RawMessage(`{}`),
		}}
		log.mu.Lock()
		log.transports = append(log.transports, tr)
		log.mu.Unlock()
		return &Child{Transport: tr}, nil
	}
	return log
}

// TestAgentOnAnOlderMarshalIsStale pins R4 decision 1: an agent whose recorded
// marshal digest differs from the daemon's current build is stale.
func TestAgentOnAnOlderMarshalIsStale(t *testing.T) {
	f, state, _ := rollFleet(t)
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	addRollAgent(t, f, state, oldBin, "a1", "s1", time.Now().Add(-time.Hour))

	stale := f.staleAgents()
	if len(stale) != 1 || stale[0].Agent.ID != "a1" {
		t.Fatalf("staleAgents = %+v, want the agent on the older build", stale)
	}
	if stale[0].Build != "v1" {
		t.Errorf("build = %q, want the record's version", stale[0].Build)
	}
}

// TestAgentOnTheActivePairIsNotStale pins the other half: an agent started from
// the daemon's own marshal is not stale, and nothing is listed for it.
func TestAgentOnTheActivePairIsNotStale(t *testing.T) {
	f, state, newBin := rollFleet(t)
	addRollAgent(t, f, state, newBin, "a1", "s1", time.Now())

	if stale := f.staleAgents(); len(stale) != 0 {
		t.Fatalf("staleAgents = %+v, want none: the agent runs the daemon's own build", stale)
	}
	if got := f.rollingStatus(time.Now()); len(got) != 0 {
		t.Errorf("rolling status = %+v, want none", got)
	}
}

// TestContainerAgentIsNotRolled pins decision 1's exclusion: a containerized
// agent's build is its image, which the existing image check decides, and this
// plan neither lists nor rolls it.
func TestContainerAgentIsNotRolled(t *testing.T) {
	f, state, _ := rollFleet(t)
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	addRollAgent(t, f, state, oldBin, "a1", "s1", time.Now().Add(-time.Hour))
	rt, err := f.runtimeForAgent("a1")
	if err != nil {
		t.Fatal(err)
	}
	rt.containerized = true

	if stale := f.staleAgents(); len(stale) != 0 {
		t.Fatalf("staleAgents = %+v, want none for a containerized agent", stale)
	}
	if f.RollStaleAgents(context.Background(), time.Now()) {
		t.Fatal("RollStaleAgents rolled a containerized agent")
	}
}

// TestIdleStaleAgentRestartsOnTheNewBuildWithItsSession pins decision 3: a
// stale operator agent that is idle restarts on the current build, and its
// session is restored the way a daemon restart restores one.
func TestIdleStaleAgentRestartsOnTheNewBuildWithItsSession(t *testing.T) {
	f, state, _ := rollFleet(t)
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	old := addRollAgent(t, f, state, oldBin, "a1", "s1", time.Now().Add(-time.Hour))
	resumes := stubResumeRuntime(f)

	if !f.RollStaleAgents(context.Background(), time.Now()) {
		t.Fatal("RollStaleAgents did not roll an idle stale agent")
	}
	if got := resumes.count(); got != 1 {
		t.Fatalf("resumes = %d, want the agent restarted once", got)
	}
	rt, err := f.runtimeForAgent("a1")
	if err != nil {
		t.Fatalf("the agent has no runtime after its roll: %v", err)
	}
	if rt.child.Transport == old {
		t.Error("the agent kept its old process: it was reattached to instead of restarted")
	}
	if rt.sessionID != "s1" {
		t.Errorf("session = %q, want the saved s1 restored", rt.sessionID)
	}
	if resumes.calls("session/load") == 0 {
		t.Error("the new runtime was never asked to load the saved session")
	}
}

// TestStaleAgentWithAViewerTypingWaits pins decision 3's quiet rule: a viewer
// that typed within the last minute holds the roll back.
func TestStaleAgentWithAViewerTypingWaits(t *testing.T) {
	f, state, _ := rollFleet(t)
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	now := time.Now()
	addRollAgent(t, f, state, oldBin, "a1", "s1", now.Add(-time.Hour))
	rt, _ := f.runtimeForAgent("a1")
	rt.reg.attachViewer("s1")
	rt.reg.touch("s1")
	stubResumeRuntime(f)

	if f.RollStaleAgents(context.Background(), now) {
		t.Fatal("RollStaleAgents rolled an agent a viewer was typing into")
	}
	status := f.rollingStatus(now)
	if len(status) != 1 || status[0].Waiting != rollWaitingViewer {
		t.Fatalf("rolling status = %+v, want it waiting for the viewer", status)
	}
	// A quiet minute later, it rolls.
	if !f.RollStaleAgents(context.Background(), now.Add(2*time.Minute)) {
		t.Fatal("RollStaleAgents did not roll the agent once its viewer was quiet")
	}
}

// TestStaleAgentWithAPendingAskWaits pins the other hold of decision 3: an
// agent with an ask outstanding is not restarted.
func TestStaleAgentWithAPendingAskWaits(t *testing.T) {
	f, state, _ := rollFleet(t)
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	now := time.Now()
	addRollAgent(t, f, state, oldBin, "a1", "s1", now.Add(-time.Hour))
	rt, _ := f.runtimeForAgent("a1")
	rt.reg.permMu.Lock()
	rt.reg.permissions[requestKey{Session: "s1", ID: "tc1"}] = make(chan Decision, 1)
	rt.reg.permMu.Unlock()
	stubResumeRuntime(f)

	if f.RollStaleAgents(context.Background(), now) {
		t.Fatal("RollStaleAgents rolled an agent with an ask pending")
	}
	status := f.rollingStatus(now)
	if len(status) != 1 || status[0].Waiting != rollWaitingAsk {
		t.Fatalf("rolling status = %+v, want it waiting for an answer", status)
	}
}

// TestViewersSeeTheRestartLine pins decision 3's courtesy: the agent's viewers
// are told once, as a project child's are, before the process ends.
func TestViewersSeeTheRestartLine(t *testing.T) {
	f, state, _ := rollFleet(t)
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	now := time.Now()
	addRollAgent(t, f, state, oldBin, "a1", "s1", now.Add(-time.Hour))
	stubResumeRuntime(f)
	rt, _ := f.runtimeForAgent("a1")

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	r := &relay{fleet: f, end: relayEnd{reg: rt.reg}, client: client, session: "s1", watches: map[string]*relayWatch{}}
	f.trackRelay(r)
	defer f.untrackRelay(r)

	lineCh := make(chan string, 1)
	go func() {
		buf := make([]byte, 4096)
		_ = server.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := server.Read(buf)
		if err == nil {
			lineCh <- string(buf[:n])
		}
		close(lineCh)
	}()

	if !f.RollStaleAgents(context.Background(), now) {
		t.Fatal("RollStaleAgents did not roll the idle agent")
	}
	line, ok := <-lineCh
	if !ok {
		t.Fatal("the viewer heard nothing before the agent restarted")
	}
	if !strings.Contains(line, `"method":"marshal/restarting"`) {
		t.Fatalf("viewer heard %q, want marshal/restarting", line)
	}
	if !strings.Contains(line, `"version":"v2"`) {
		t.Errorf("viewer heard %q, want the new build's version", line)
	}
}

// TestOnlyOneAgentRollsAtOnce pins decision 4: two idle stale agents do not
// both roll in one pass, and the one that waits says so.
func TestOnlyOneAgentRollsAtOnce(t *testing.T) {
	f, state, _ := rollFleet(t)
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	now := time.Now()
	addRollAgent(t, f, state, oldBin, "a1", "s1", now.Add(-2*time.Hour))
	addRollAgent(t, f, state, oldBin, "a2", "s2", now.Add(-time.Hour))
	resumes := stubResumeRuntime(f)
	before2, err := f.runtimeForAgent("a2")
	if err != nil {
		t.Fatal(err)
	}
	child2 := before2.child

	// Before the roll: a1 is next, a2 says it is waiting its turn.
	before := f.rollingStatus(now)
	if len(before) != 2 {
		t.Fatalf("rolling status = %+v, want both stale agents", before)
	}
	if before[0].AgentID != "a1" || before[0].Waiting != "" {
		t.Errorf("first = %+v, want a1 next with nothing holding it", before[0])
	}
	if before[1].AgentID != "a2" || before[1].Waiting != rollWaitingItsTurn {
		t.Errorf("second = %+v, want a2 %q", before[1], rollWaitingItsTurn)
	}

	if !f.RollStaleAgents(context.Background(), now) {
		t.Fatal("RollStaleAgents rolled nothing")
	}
	if got := resumes.count(); got != 1 {
		t.Fatalf("resumes = %d, want exactly one agent rolled per pass", got)
	}
	// The second agent still holds the runtime it had: it did not roll.
	rt, err := f.runtimeForAgent("a2")
	if err != nil {
		t.Fatal(err)
	}
	if rt.child != child2 {
		t.Fatal("a2 was replaced: it rolled when it was another agent's turn")
	}
	if rt.reg.count() == 0 {
		t.Error("a2 lost its tracked session")
	}
}

// TestLongestIdleRollsFirst pins decision 4's order: of two agents that may
// roll, the one that has been idle longest goes first.
func TestLongestIdleRollsFirst(t *testing.T) {
	f, state, _ := rollFleet(t)
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	now := time.Now()
	// a1 was active an hour ago, a2 a minute ago: a1 is idle longer.
	addRollAgent(t, f, state, oldBin, "a1", "s1", now.Add(-time.Hour))
	addRollAgent(t, f, state, oldBin, "a2", "s2", now.Add(-time.Minute))
	stubResumeRuntime(f)
	before1, _ := f.runtimeForAgent("a1")
	before2, _ := f.runtimeForAgent("a2")
	child1, child2 := before1.child, before2.child

	f.RollStaleAgents(context.Background(), now)

	after1, err := f.runtimeForAgent("a1")
	if err != nil {
		t.Fatal(err)
	}
	after2, err := f.runtimeForAgent("a2")
	if err != nil {
		t.Fatal(err)
	}
	if after1.child == child1 {
		t.Error("a1, idle longer, kept its old runtime: the longest idle did not roll first")
	}
	if after2.child != child2 {
		t.Error("a2 rolled before the agent that had been idle longer")
	}
}

// ---------------------------------------------------------------------------
// factory workers roll between steps
// ---------------------------------------------------------------------------

// staleWorkerFleet builds a fleet with one worker agent that runs an older
// marshal than the fleet's own, and an item whose implement step has just
// completed with that worker live.
func staleWorkerFleet(t *testing.T) (*Fleet, *FactoryStore, *captureTransport) {
	t.Helper()
	f, w, tr, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	f.stateDir = t.TempDir()
	oldBin := writeMarshalScript(t, t.TempDir(), `echo "marshal v1"`)
	f.marshalBin = writeMarshalScript(t, t.TempDir(), `echo "marshal v2"`)
	rt, err := f.runtimeForAgent(w.AgentID)
	if err != nil {
		t.Fatalf("runtime for %s: %v", w.AgentID, err)
	}
	rt.child.Socket = &SocketServeOptions{StateDir: f.stateDir, Key: w.AgentID, Version: "v1"}
	rec := agentRecord{
		Key: w.AgentID, PID: os.Getpid(), Token: "tok",
		Socket:  filepath.Join(f.stateDir, "c", w.AgentID+".sock"),
		Marshal: oldBin, Version: "v1",
		MarshalDigest: digestOrEmpty(oldBin),
		StartedAt:     time.Now().Add(-time.Hour),
	}
	if err := writeAgentRecord(agentRecordPath(f.stateDir, w.AgentID), rec); err != nil {
		t.Fatalf("write the worker's record: %v", err)
	}
	if !f.agentStale(Agent{ID: w.AgentID}) {
		t.Fatal("the worker is not stale: the fixture did not set up an older build")
	}
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return f, s, tr
}

// staleWorkerItem stores an item the fleet's worker belongs to, whose implement
// step has completed and whose journal is otherwise idle. The agent's own
// record is re-tagged with the created item's identity, so ParkFactoryWorker
// finds the item it is parking the worker for.
func staleWorkerItem(t *testing.T, f *Fleet, s *FactoryStore, w FactoryWorker, effects ...FactoryEffect) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "req-stale"
	created, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(effects) == 0 {
		effects = []FactoryEffect{completedImplement()}
	}
	item, err := s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":"stale"}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Approvals = loopItem().Approvals
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{w}
		dst.Effects = effects
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	a, ok := f.ws.Agent(w.AgentID)
	if !ok {
		t.Fatalf("the fixture's worker %s is not in the workspace", w.AgentID)
	}
	a.FactoryItemID = item.ID
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatalf("tag the worker with its item: %v", err)
	}
	return item
}

// TestStaleWorkerIsParkedAfterItsStepAndResumedOnTheNewBuild pins decision 2:
// a factory worker on an older build is parked at its step boundary with
// ResumeTo naming the step the derivation would send next, and that step is
// derived as a resume.
func TestStaleWorkerIsParkedAfterItsStepAndResumedOnTheNewBuild(t *testing.T) {
	f, s, _ := staleWorkerFleet(t)
	w := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "e1"}
	item := staleWorkerItem(t, f, s, w)
	c := NewFactoryController(s, parkedResumeEffects(f, item), time.Now)
	obs := FactoryObservation{StaleWorkers: []string{w.AgentID}, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}

	parked, err := c.parkStaleWorker(context.Background(), item, obs)
	if err != nil {
		t.Fatalf("parkStaleWorker: %v", err)
	}
	if !parked {
		t.Fatal("parkStaleWorker did not park the stale worker at its step boundary")
	}
	got, _ := s.Get(item.ID)
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "park" {
		t.Fatalf("last effect = %q, want a park", last.Kind)
	}
	if last.ResumeTo == "" {
		t.Fatal("the park names no step to resume into")
	}
	if last.Worker == nil || last.Worker.AgentID != w.AgentID {
		t.Fatalf("the park names worker %+v, want %s", last.Worker, w.AgentID)
	}
	// The derivation that follows resumes the parked worker on the current
	// build (a runtime built from the fleet's marshal) before sending the step.
	_, next, err := AdvanceFactory(got, obs, time.Now())
	if err != nil {
		t.Fatalf("AdvanceFactory: %v", err)
	}
	if next == nil || next.Kind != "resume" {
		t.Fatalf("next effect = %+v, want the resume that brings the worker onto the new build", next)
	}
}

// TestStaleWorkerIsNotParkedWithAStepInFlight pins decision 2's first guard: a
// worker whose item has an effect in flight is left alone.
func TestStaleWorkerIsNotParkedWithAStepInFlight(t *testing.T) {
	f, s, _ := staleWorkerFleet(t)
	w := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "e1"}
	inFlight := FactoryEffect{ID: "implement-1", Kind: "implement", Status: "dispatched", Round: 1, WorkerRole: "implementer", Worker: &w}
	item := staleWorkerItem(t, f, s, w, inFlight)
	c := NewFactoryController(s, parkedResumeEffects(f, item), time.Now)
	obs := FactoryObservation{StaleWorkers: []string{w.AgentID}, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}

	parked, err := c.parkStaleWorker(context.Background(), item, obs)
	if err != nil {
		t.Fatalf("parkStaleWorker: %v", err)
	}
	if parked {
		t.Fatal("a worker with a step in flight was parked")
	}
}

// TestStaleWorkerOnADecisionIsNotParked pins the third guard: an item waiting
// on a person keeps its worker where it is.
func TestStaleWorkerOnADecisionIsNotParked(t *testing.T) {
	f, s, _ := staleWorkerFleet(t)
	w := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "e1"}
	item := staleWorkerItem(t, f, s, w)
	item.Decision = &FactoryDecision{Kind: "needs_input", Reason: "a person's answer"}
	c := NewFactoryController(s, parkedResumeEffects(f, item), time.Now)
	obs := FactoryObservation{StaleWorkers: []string{w.AgentID}, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}

	parked, err := c.parkStaleWorker(context.Background(), item, obs)
	if err != nil {
		t.Fatalf("parkStaleWorker: %v", err)
	}
	if parked {
		t.Fatal("a worker whose item waits on a decision was parked")
	}
}

// TestStaleWorkerRollSpendsNoRound pins decision 2: the park and the resume it
// names use no round, grant or decision.
func TestStaleWorkerRollSpendsNoRound(t *testing.T) {
	f, s, _ := staleWorkerFleet(t)
	w := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "e1"}
	item := staleWorkerItem(t, f, s, w)
	before := item
	c := NewFactoryController(s, parkedResumeEffects(f, item), time.Now)
	obs := FactoryObservation{StaleWorkers: []string{w.AgentID}, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}

	if parked, err := c.parkStaleWorker(context.Background(), item, obs); err != nil || !parked {
		t.Fatalf("parkStaleWorker = %v, %v", parked, err)
	}
	got, _ := s.Get(item.ID)
	if len(got.Rounds) != len(before.Rounds) {
		t.Errorf("rounds = %d, want %d: the roll spent a round", len(got.Rounds), len(before.Rounds))
	}
	if len(got.Grants) != len(before.Grants) {
		t.Errorf("grants = %d, want %d: the roll asked for more", len(got.Grants), len(before.Grants))
	}
	if got.Decision != nil {
		t.Errorf("decision = %+v, want none: the roll is not a question for a person", got.Decision)
	}
}

// TestStaleWorkerInADelegatedTurnWaitsForTheContinuation pins decision 2's last
// guard: a worker in the middle of a delegated turn is not parked until the
// continuation settles.
func TestStaleWorkerInADelegatedTurnWaitsForTheContinuation(t *testing.T) {
	f, s, _ := staleWorkerFleet(t)
	w := FactoryWorker{AgentID: "a1", SessionID: "s1", Role: "implementer", SpawnEffectID: "e1"}
	delegated := FactoryEffect{
		ID: "implement-1", Kind: "implement", Status: "dispatched", Round: 1, WorkerRole: "implementer", Worker: &w,
		Delegated: &FactoryDelegatedTurn{State: factoryDelegatedWaiting, SessionID: w.SessionID, ParentTurnID: "turn-1", ChildIDs: []int64{7}},
	}
	item := staleWorkerItem(t, f, s, w, delegated)
	c := NewFactoryController(s, parkedResumeEffects(f, item), time.Now)
	obs := FactoryObservation{StaleWorkers: []string{w.AgentID}, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}

	parked, err := c.parkStaleWorker(context.Background(), item, obs)
	if err != nil {
		t.Fatalf("parkStaleWorker: %v", err)
	}
	if parked {
		t.Fatal("a worker in the middle of a delegated turn was parked before its continuation settled")
	}
}

// TestNewWorkerAfterHandoverStartsOnTheActivePair pins decision 6: new work
// always starts on the daemon's current marshal. A fleet that came through a
// hand-over builds its new children from the build it is now running, and its
// socket options name that build.
func TestNewWorkerAfterHandoverStartsOnTheActivePair(t *testing.T) {
	f, _, newBin := rollFleet(t)
	a := Agent{ID: "n1", Project: t.TempDir(), SourceKind: "git"}
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	if child.MarshalBin != newBin {
		t.Errorf("a new agent runs %q, want the active build %q", child.MarshalBin, newBin)
	}
	opts := f.socketOptions(a.ID)
	if opts == nil {
		t.Fatal("a new agent has no socket options: it would not record its build")
	}
	if opts.Version != f.buildVersion {
		t.Errorf("socket version = %q, want the active pair's %q", opts.Version, f.buildVersion)
	}
	// A new project child is built the same way.
	if f.marshalBin != newBin {
		t.Errorf("fleet marshal = %q, want %q", f.marshalBin, newBin)
	}
}
