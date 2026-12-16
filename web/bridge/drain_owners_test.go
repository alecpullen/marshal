package bridge

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

const (
	drainOwnerInstance = "inst-drain-owners"
	drainOwnerBootID   = "boot-1"
)

// drainGateFake is one fake agent's answer to the owner-control drain gate: the
// process side of the protocol, reduced to what the fleet's owner inventory
// needs from it.
type drainGateFake struct {
	mu      sync.Mutex
	gate    string // "draining" or "drained"
	running int
	// installs counts the install requests this process was handed: one per
	// time the fleet asked it to enter an operation. A process started after an
	// operation settled must never see one.
	installs int
	// thaws counts the withdrawals this process was asked for: how a daemon
	// opens a gate the daemon it replaced installed.
	thaws int
	// serves is false for an owner whose process predates the drain protocol: it
	// answers "no such method", as an older agent does.
	serves bool
	// refuseThaw makes the process answer a withdrawal the way an agent does
	// when the drain ID names another operation: the gate stays as it is and
	// the reply reports Thawed false.
	refuseThaw bool
}

// set is what the process's own work does: it changes the gate the fake answers
// with when the fleet asks.
func (g *drainGateFake) set(gate string, running int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.gate, g.running = gate, running
}

// installRequests is how many times the fleet asked this process to enter an
// operation.
func (g *drainGateFake) installRequests() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.installs
}

func (g *drainGateFake) answer(method string, params json.RawMessage) (any, *rpcError, bool) {
	if method != drainInstallMethod && method != drainThawMethod {
		return nil, nil, false
	}
	var p struct {
		DrainID string `json:"drainId"`
	}
	_ = json.Unmarshal(params, &p)
	g.mu.Lock()
	defer g.mu.Unlock()
	if method == drainInstallMethod {
		g.installs++
	}
	if method == drainThawMethod {
		g.thaws++
	}
	if !g.serves {
		return nil, &rpcError{Code: -32601, Message: "method not found: " + method}, true
	}
	if method == drainThawMethod {
		// The real agent answers DrainThawResult: the gate nested under "state"
		// and the outcome in "thawed" (internal/acpwire/drain.go).
		if g.refuseThaw {
			return map[string]any{
				"state":  map[string]any{"drainId": "another-operation", "gate": g.gate},
				"thawed": false,
			}, nil, true
		}
		g.gate = "open"
		return map[string]any{
			"state":  map[string]any{"drainId": "", "gate": "open"},
			"thawed": true,
		}, nil, true
	}
	members := make([]map[string]any, g.running)
	for i := range members {
		members[i] = map[string]any{"kind": "a turn"}
	}
	return map[string]any{
		"drainId": p.DrainID,
		"bootId":  "child-boot",
		"epoch":   1,
		"gate":    g.gate,
		"members": members,
		"empty":   g.gate == "drained",
	}, nil, true
}

// drainOwnerFixture is a fleet whose children are fakes that answer the drain
// gate, with the instance's coordinator installed on it.
type drainOwnerFixture struct {
	f  *Fleet
	c  *drainCoordinator
	mu sync.Mutex
	// gates is each fake's gate, by the fake that serves it.
	gates map[*fakeAgent]*drainGateFake
	byID  map[string]*fakeAgent
	// byRoot is each project child by its cleaned root.
	byRoot map[string]*fakeAgent
	// gateOff names agents whose child does not serve the gate at all.
	gateOff map[string]bool
	// heldRoot parks one project child's creation, so a test can look at the
	// fleet while a spawn is between its admission and its registration.
	heldRoot string
	heldAt   chan struct{}
	heldGo   chan struct{}
	heldOnce sync.Once
	// refuseReservations makes the account answer the next reservations with no
	// identity, which is how a test watches a start the fleet cannot record: the
	// gate is open, and the account behind it is not answering.
	refuseReservations atomic.Bool
}

func newDrainOwnerFixture(t *testing.T) *drainOwnerFixture {
	t.Helper()
	x := &drainOwnerFixture{
		gates:   map[*fakeAgent]*drainGateFake{},
		byID:    map[string]*fakeAgent{},
		byRoot:  map[string]*fakeAgent{},
		gateOff: map[string]bool{},
	}
	x.f = ctlFleet(t, newFakeAgent())
	x.f.streamer = (&fakeStreamer{}).start
	x.f.newProjectChild = func(root, socket string) (*Child, error) {
		x.awaitCreation(root)
		fa, _ := x.newFake()
		fa.mu.Lock()
		fa.results["session/files"] = map[string]any{"root": filepath.Clean(root), "entries": []any{}}
		fa.mu.Unlock()
		x.mu.Lock()
		x.byRoot[filepath.Clean(root)] = fa
		x.mu.Unlock()
		return &Child{Transport: fa}, nil
	}
	x.f.newRuntime = func(a Agent) (*Child, error) {
		fa, gate := x.newFake()
		x.mu.Lock()
		off := x.gateOff[a.ID]
		x.mu.Unlock()
		gate.mu.Lock()
		gate.serves = !off
		gate.mu.Unlock()
		x.mu.Lock()
		x.byID[a.ID] = fa
		x.mu.Unlock()
		return &Child{Transport: fa, Containerized: a.Workspace != nil}, nil
	}
	x.c = x.startCoordinator(t)
	return x
}

// newFake builds one agent transport whose drain gate the test drives.
func (x *drainOwnerFixture) newFake() (*fakeAgent, *drainGateFake) {
	fa := newFakeAgent()
	gate := &drainGateFake{gate: "drained", serves: true}
	fa.handler = gate.answer
	x.mu.Lock()
	x.gates[fa] = gate
	x.mu.Unlock()
	return fa, gate
}

func (x *drainOwnerFixture) startCoordinator(t *testing.T) *drainCoordinator {
	t.Helper()
	ids := drainTestIDs()
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    newDrainTestJournal(drainOwnerInstance),
		InstanceID: drainOwnerInstance,
		BootID:     drainOwnerBootID,
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
		// An account that cannot mint a reservation is the one the fleet must
		// refuse to start anything behind: returning no identity is how this
		// fixture makes it answer.
		NewID: func() string {
			if x.refuseReservations.Load() {
				return ""
			}
			return ids()
		},
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	x.f.SetDrainCoordinator(c)
	return c
}

// settledDrainCoordinator builds a coordinator over a journal that already holds
// an operation in phase — the `active` a committed activation leaves on disk, or
// any other settled outcome — so the fleet sees an operation nobody is waiting on.
func settledDrainCoordinator(t *testing.T, phase string) *drainCoordinator {
	t.Helper()
	j := newDrainTestJournal(drainOwnerInstance)
	if err := j.CompareAndSave(0, drainstate.Record{
		RequestID:    "drain-settled",
		Phase:        phase,
		SourceBootID: drainOwnerBootID,
		Target:       drainTestPair("pair-active"),
	}); err != nil {
		t.Fatalf("record the %s operation: %v", phase, err)
	}
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    j,
		InstanceID: drainOwnerInstance,
		BootID:     drainOwnerBootID,
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
		NewID:      drainTestIDs(),
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	return c
}

// gateForRoot is the gate the fake serving root's project child answers with.
func (x *drainOwnerFixture) gateForRoot(root string) *drainGateFake {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.gates[x.byRoot[filepath.Clean(root)]]
}

// holdCreation parks the creation of root's project child until release returns.
// It reports a channel closed once the builder has arrived, so a test can look at
// the fleet in the window between admission and registration.
func (x *drainOwnerFixture) holdCreation(root string) (reached <-chan struct{}, release func()) {
	x.mu.Lock()
	x.heldRoot = filepath.Clean(root)
	x.heldAt = make(chan struct{})
	x.heldGo = make(chan struct{})
	at, open := x.heldAt, x.heldGo
	x.mu.Unlock()
	return at, func() {
		x.mu.Lock()
		x.heldRoot = ""
		x.heldGo = nil
		x.mu.Unlock()
		close(open)
	}
}

// awaitCreation parks a project child's builder when the test is holding it.
func (x *drainOwnerFixture) awaitCreation(root string) {
	clean := filepath.Clean(root)
	x.mu.Lock()
	held := x.heldRoot
	at, open := x.heldAt, x.heldGo
	x.mu.Unlock()
	if held != clean || at == nil || open == nil {
		return
	}
	x.heldOnce.Do(func() { close(at) })
	<-open
}

// fake is the transport serving an agent's work: its own child, or its project's.
func (x *drainOwnerFixture) fake(agentID string) *fakeAgent {
	x.mu.Lock()
	fa := x.byID[agentID]
	x.mu.Unlock()
	if fa != nil {
		return fa
	}
	a, ok := x.f.ws.Agent(agentID)
	if !ok {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.byRoot[filepath.Clean(a.Project)]
}

// gate is the gate the transport serving agentID answers with.
func (x *drainOwnerFixture) gate(agentID string) *drainGateFake {
	fa := x.fake(agentID)
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.gates[fa]
}

// ask sends a child-initiated request, as a real agent's session/request_permission
// is: an id is what makes the bridge park it for an answer instead of treating it
// as a notification.
func (x *drainOwnerFixture) ask(fa *fakeAgent, id int, method string, params any) {
	if fa == nil {
		return
	}
	fa.writeMu.Lock()
	defer fa.writeMu.Unlock()
	if fa.out == nil {
		return
	}
	_ = json.NewEncoder(fa.out).Encode(map[string]any{
		"jsonrpc": "2.0", "id": id, "method": method, "params": params,
	})
}

// blockers is the coordinator's status reduced to what each owner is blocking
// with, keyed by owner id.
func drainBlockers(st contract.DrainStatus) map[string]contract.DrainBlocker {
	out := make(map[string]contract.DrainBlocker, len(st.Blockers))
	for _, b := range st.Blockers {
		out[b.Owner] = b
	}
	return out
}

// blockerIDs is the sorted owner ids of a blocker set.
func blockerIDs(blockers map[string]contract.DrainBlocker) []string {
	out := make([]string, 0, len(blockers))
	for id := range blockers {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// drainMemberState reads one owner's bound process generation, which is what an
// acknowledgement has to echo to be counted.
func drainMemberState(d *fleetDrain, owner string) (generation uint64, process string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.owners[owner]
	if o == nil {
		return 0, ""
	}
	return o.generation, o.process
}

func TestDrainOwnerInventory(t *testing.T) {
	x := newDrainOwnerFixture(t)
	f, c := x.f, x.c
	ctx := ctlContext(t)

	// A shared project child, however many agents run on it, is one work owner.
	root := t.TempDir()
	first, err := f.Spawn(ctx, root, SpawnOptions{Name: "one"})
	if err != nil {
		t.Fatalf("spawn the first shared agent: %v", err)
	}
	if _, err := f.Spawn(ctx, root, SpawnOptions{Name: "two"}); err != nil {
		t.Fatalf("spawn the second shared agent: %v", err)
	}
	shared := drainOwnerProject(root)

	// A dedicated git agent and a container agent keep children of their own, so
	// each is an owner of its own.
	gitID := "own-git"
	if _, err := f.startRuntime(ctx, Agent{ID: gitID, Project: t.TempDir(), SourceKind: "git"}); err != nil {
		t.Fatalf("start the git agent's own child: %v", err)
	}
	containerID := "own-container"
	if _, err := f.startRuntime(ctx, Agent{ID: containerID, Project: t.TempDir(),
		Workspace: &AgentWorkspace{Name: "ws"}}); err != nil {
		t.Fatalf("start the container agent's child: %v", err)
	}

	owned := f.drainOwners().ownerIDs()
	wantOwners := []string{drainOwnerAgent(containerID), drainOwnerAgent(gitID), shared}
	if !reflect.DeepEqual(owned, wantOwners) {
		t.Fatalf("owners = %v, want %v (an idle shared child is counted once)", owned, wantOwners)
	}

	// A terminal is the fleet's own work on the shared child's agent, outside the
	// child's session membership.
	terminalID, err := f.OpenTerminal(ctx, first, 80, 24)
	if err != nil {
		t.Fatalf("open a terminal: %v", err)
	}

	// The drain request closes admission. The shared child has a turn in flight,
	// so it is waiting rather than sealed; the dedicated children have nothing.
	x.gate(first).set("draining", 1)
	if _, err := c.Start(drainOwnerInstance, drainTestPair("target-1"), drainRunningPair, 0); err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	if asked := f.InstallDrainGates(ctx); len(asked) != len(wantOwners) {
		t.Fatalf("installed the gate on %d owners, want %d: %v", len(asked), len(wantOwners), asked)
	}
	blockers := drainBlockers(c.Status())
	if ids := blockerIDs(blockers); !reflect.DeepEqual(ids, []string{shared}) {
		t.Fatalf("blockers = %v, want only the shared child", ids)
	}
	if b := blockers[shared]; b.Running != 1 || b.Waiting != 1 || b.Installing {
		t.Fatalf("shared blocker = %+v, want one running turn and one open terminal", b)
	}
	if b := blockers[shared]; !strings.Contains(b.Detail, "terminal") {
		t.Fatalf("shared blocker detail = %q, want it to name the open terminal", b.Detail)
	}

	// A child that is being created is admitted before its process exists, so it
	// is a blocker while its creation is paused.
	pausedRoot := t.TempDir()
	at, release := x.holdCreation(pausedRoot)
	created := make(chan error, 1)
	go func() {
		_, err := f.projectChildFor(ctx, pausedRoot)
		created <- err
	}()
	<-at
	paused := drainOwnerProject(pausedRoot)
	b, ok := drainBlockers(c.Status())[paused]
	if !ok {
		t.Fatalf("a paused spawn is invisible to the drain; blockers = %v", blockerIDs(drainBlockers(c.Status())))
	}
	if !b.Installing || !strings.Contains(b.Detail, "not registered") {
		t.Fatalf("paused spawn blocker = %+v, want an installing owner with no process", b)
	}
	release()
	if err := <-created; err != nil {
		t.Fatalf("start the paused child: %v", err)
	}
	if b, ok := drainBlockers(c.Status())[paused]; ok {
		t.Fatalf("a child that installed its gate is still a blocker: %+v", b)
	}

	// An owner whose process does not serve the gate is reported, and nothing
	// evicts it to obtain an acknowledgement.
	legacyID := "legacy"
	x.mu.Lock()
	x.gateOff[legacyID] = true
	x.mu.Unlock()
	if _, err := f.startRuntime(ctx, Agent{ID: legacyID, Project: t.TempDir(), SourceKind: "git"}); err != nil {
		t.Fatalf("start the agent without the gate: %v", err)
	}
	b, ok = drainBlockers(c.Status())[drainOwnerAgent(legacyID)]
	if !ok || !b.Installing || !strings.Contains(b.Detail, "does not serve") {
		t.Fatalf("unsupported owner blocker = %+v (present %v), want it reported as installing", b, ok)
	}
	if _, err := f.runtimeForAgent(legacyID); err != nil {
		t.Fatalf("an unsupported owner was evicted: %v", err)
	}

	// A continuation crossing owners is reserved before it is dispatched, so the
	// destination is not counted on the empty answer it gave a moment ago.
	d := f.drainOwners()
	destination := drainOwnerAgent(containerID)
	res, err := d.transferReserved(shared, destination, "agent "+containerID)
	if err != nil {
		t.Fatalf("reserving the continuation: %v", err)
	}
	if res == nil {
		t.Fatal("a continuation crossing owners was admitted without a reservation")
	}
	if b, ok := drainBlockers(c.Status())[destination]; !ok || b.Waiting != 1 || b.Installing {
		t.Fatalf("destination blocker = %+v (present %v), want it waiting for the continuation", b, ok)
	}

	// The control connection dies mid-transfer: the process is replaced, and the
	// acknowledgement its predecessor gave never counts for the new one.
	oldGeneration, oldProcess := drainMemberState(d, destination)
	child := f.drainChildFor(destination)
	if child == nil {
		t.Fatal("the destination's child is not reachable")
	}
	if err := child.Recycle(); err != nil {
		t.Fatalf("recycle the destination's control connection: %v", err)
	}
	// The replacement process exists before its supervision hook runs, so wait for
	// the owner to be rebound and its gate installed again: the stale answer has to
	// be judged against a settled owner, not a half-respawned one.
	waitFor(t, 5*time.Second, "the destination to respawn and install its gate", func() bool {
		if child.Generation() <= 1 {
			return false
		}
		b, ok := drainBlockers(c.Status())[destination]
		return ok && !b.Installing
	})
	newGeneration, newProcess := drainMemberState(d, destination)
	if newGeneration == oldGeneration || newProcess == oldProcess {
		t.Fatalf("the respawned owner kept its old epoch: generation %d -> %d, process %q -> %q",
			oldGeneration, newGeneration, oldProcess, newProcess)
	}
	if _, ok := drainBlockers(c.Status())[res.ID]; !ok {
		if _, registered := drainBlockers(c.Status())[destination]; !registered {
			t.Fatalf("an ambiguous transfer stopped being a blocker; blockers = %v",
				blockerIDs(drainBlockers(c.Status())))
		}
	}
	beforeStale := drainBlockers(c.Status())
	staleAck := drainOwnerAck{
		DrainID:    c.Status().OperationID,
		Owner:      destination,
		Generation: oldGeneration,
		Process:    oldProcess,
		Gate:       drainGateSealed,
	}
	if _, err := c.AcknowledgeOwner(drainOwnerInstance, staleAck); !errors.Is(err, ErrDrainIgnored) {
		t.Fatalf("an acknowledgement from the replaced process was counted: %v", err)
	}
	if after := drainBlockers(c.Status()); !reflect.DeepEqual(beforeStale, after) {
		t.Fatalf("a stale acknowledgement changed the blockers:\n before %+v\n after  %+v", beforeStale, after)
	}

	// The destination registers the work, so the parent releases the transfer and
	// the destination is accounted for again. Releasing it and the controller's
	// own view of it are two steps — the status still reads installing until the
	// release is applied — so poll for the status to settle rather than sampling
	// it the instant `finish` returns, which is what made this fail under load.
	d.finish(res)
	deadline := time.Now().Add(5 * time.Second)
	for {
		b, ok := drainBlockers(c.Status())[destination]
		if !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the destination is still a blocker after registering the work: %+v", b)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// A viewer reconnecting to existing work is not new work: resolving the child
	// adopts what is already running and neither restarts it nor registers
	// anything.
	ownersBefore := f.drainOwners().ownerIDs()
	blockersBefore := drainBlockers(c.Status())
	generationBefore := f.drainChildFor(shared).Generation()
	pc, err := f.projectChildFor(ctx, root)
	if err != nil {
		t.Fatalf("attach to the shared child while draining: %v", err)
	}
	if got := pc.child.Generation(); got != generationBefore {
		t.Fatalf("attaching to existing work restarted the child: generation %d -> %d", generationBefore, got)
	}
	if ownersAfter := f.drainOwners().ownerIDs(); !reflect.DeepEqual(ownersBefore, ownersAfter) {
		t.Fatalf("attaching to existing work changed the owners: %v -> %v", ownersBefore, ownersAfter)
	}
	if blockersAfter := drainBlockers(c.Status()); !reflect.DeepEqual(blockersBefore, blockersAfter) {
		t.Fatalf("attaching to existing work changed the blockers:\n before %+v\n after  %+v",
			blockersBefore, blockersAfter)
	}

	// A reply to an existing ask reaches the child the drain has blocked. The ask
	// arrives as a child request; answering it is what an operator does while the
	// drain waits, and it must not be refused because the gate is closed.
	askID := "ask-1"
	x.ask(x.fake(first), 11, "session/request_permission", map[string]any{
		"sessionId": "s-1", "toolCallId": askID,
		"toolCall": map[string]any{"toolCallId": askID, "title": "run"},
	})
	answered := false
	waitFor(t, 5*time.Second, "the existing ask to be answerable", func() bool {
		if err := f.ResolvePermission("s-1", askID, Decision{}); err != nil {
			return false
		}
		answered = true
		return true
	})
	if !answered {
		t.Fatal("an existing ask was never answered")
	}

	// Closing the terminal ends the fleet's own hold on the shared child; the
	// child's own report is what is left.
	if err := f.CloseTerminal(first, terminalID); err != nil {
		t.Fatalf("close the terminal: %v", err)
	}
	waitFor(t, 5*time.Second, "the terminal's hold to lift", func() bool {
		b, ok := drainBlockers(c.Status())[shared]
		return ok && b.Waiting == 0 && b.Running == 1 && !strings.Contains(b.Detail, "terminal")
	})

	// The withdrawal thaws every owner that answers, and the ones that do not are
	// left visible rather than assumed open: the operation stays withdrawing.
	if _, err := c.Withdraw(drainOwnerInstance, c.Status().OperationID); err != nil {
		t.Fatalf("withdraw the drain: %v", err)
	}
	f.ThawDrainGates(ctx)
	st := c.Status()
	if st.Phase != contract.DrainPhaseWithdrawing {
		t.Fatalf("phase after an unresolved thaw = %q, want %q", st.Phase, contract.DrainPhaseWithdrawing)
	}
	blockers = drainBlockers(st)
	b, ok = blockers[drainOwnerAgent(legacyID)]
	if !ok {
		t.Fatalf("an owner that cannot thaw disappeared from the withdrawal: %v", blockerIDs(blockers))
	}
	if !strings.Contains(b.Detail, "withdraw") {
		t.Fatalf("an unresolved thaw reads as %q, want it named as a withdrawal", b.Detail)
	}
	if b, ok := blockers[shared]; ok && strings.Contains(b.Detail, "withdraw") {
		t.Fatalf("a thawed owner still reads as an unresolved withdrawal: %+v", b)
	}
}

// TestDrainOwnerInventoryChildAdmission pins a child's own admission: a fleet
// that cannot reserve the work a child is about to run must refuse the start.
// Nothing is built, nothing is published, and the owner never appears as a
// member the drain has to account for; the same spawn goes through once the
// account can reserve again. A fleet with no coordinator installed admits the
// child exactly as it did before the gate existed.
func TestDrainOwnerInventoryChildAdmission(t *testing.T) {
	x := newDrainOwnerFixture(t)
	f, c := x.f, x.c
	ctx := ctlContext(t)

	// A drain is in flight, and the account behind it stops answering.
	if _, err := c.Start(drainOwnerInstance, drainTestPair("target-1"), drainRunningPair, 0); err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	x.refuseReservations.Store(true)

	// An agent's own child is refused before it is built.
	const gitID = "own-git"
	if _, err := f.startRuntime(ctx, Agent{ID: gitID, Project: t.TempDir(), SourceKind: "git"}); err == nil {
		t.Fatal("a child started with no reservation")
	} else if refusal := refusalOf(t, err); refusal.Surface != intakeSurfaceChild {
		t.Fatalf("refusal surface = %q, want the child admission", refusal.Surface)
	}
	if x.byID[gitID] != nil {
		t.Fatal("a refused child was built")
	}
	if _, err := f.runtimeForAgent(gitID); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("a refused child was published: %v", err)
	}
	if ids := f.drainOwners().ownerIDs(); slices.Contains(ids, drainOwnerAgent(gitID)) {
		t.Fatalf("a refused child appears as a drain member: %v", ids)
	}
	if b, ok := drainBlockers(c.Status())[drainOwnerAgent(gitID)]; ok {
		t.Fatalf("a refused child is a drain blocker: %+v", b)
	}

	// A project's shared child is refused the same way, and its runtime is not
	// published as a failed start.
	root := t.TempDir()
	const projectAgent = "on-project"
	if _, err := f.startRuntime(ctx, Agent{ID: projectAgent, Project: root}); err == nil {
		t.Fatal("a project child started with no reservation")
	} else {
		refusalOf(t, err)
	}
	if x.byRoot[filepath.Clean(root)] != nil {
		t.Fatal("a refused project child was built")
	}
	if _, err := f.runtimeForAgent(projectAgent); !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("a refused project start was published: %v", err)
	}
	if ids := f.drainOwners().ownerIDs(); slices.Contains(ids, drainOwnerProject(root)) {
		t.Fatalf("a refused project child appears as a drain member: %v", ids)
	}

	// The account answers again, and the same starts go through: the refusal
	// left nothing behind to block them.
	x.refuseReservations.Store(false)
	if _, err := f.startRuntime(ctx, Agent{ID: gitID, Project: t.TempDir(), SourceKind: "git"}); err != nil {
		t.Fatalf("retry the child after the account recovered: %v", err)
	}
	if x.byID[gitID] == nil {
		t.Fatal("the retried child was never built")
	}
	if _, err := f.startRuntime(ctx, Agent{ID: projectAgent, Project: root}); err != nil {
		t.Fatalf("retry the project child after the account recovered: %v", err)
	}
	if x.byRoot[filepath.Clean(root)] == nil {
		t.Fatal("the retried project child was never built")
	}

	// With no coordinator installed there is no account to reserve with, and the
	// child is admitted exactly as it was before the gate existed.
	f.SetDrainCoordinator(nil)
	const detachedID = "detached"
	if _, err := f.startRuntime(ctx, Agent{ID: detachedID, Project: t.TempDir(), SourceKind: "git"}); err != nil {
		t.Fatalf("a fleet with no drain account refused a child: %v", err)
	}
	if x.byID[detachedID] == nil {
		t.Fatal("a fleet with no drain account never built the child")
	}
}

// TestDrainSettledOperationInstallsNoGate pins which record is installed on a
// child that starts now: only an operation that has not settled.
//
// The defect this holds shut is the one a committed activation leaves behind. An
// activation settles at `active`, and that record stays on disk for the life of
// the deployment, so every child started afterwards — a project's shared child on
// a first attach, an agent's own child on its spawn — was handed the retired
// operation's ID and closed its gate. The bridge's own admission stayed open (its
// busy set does not include `active`), so the daemon accepted work its children
// refused: a released submission, a fresh prompt, a reattached session. An
// unsettled operation still installs, because its admission is shut and a child
// that started behind it must not admit work either.
func TestDrainSettledOperationInstallsNoGate(t *testing.T) {
	for _, tc := range []struct {
		phase string
		// want is the install requests a child started now receives: one per
		// process the operation has a claim on.
		want int
	}{
		{drainstate.PhaseActive, 0},
		{drainstate.PhaseWithdrawn, 0},
		{drainstate.PhaseOverridden, 0},
		{drainstate.PhaseFailed, 0},
		{drainstate.PhaseDraining, 1},
		{drainstate.PhaseTargetChanged, 1},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			x := newDrainOwnerFixture(t)
			x.f.SetDrainCoordinator(settledDrainCoordinator(t, tc.phase))
			ctx := ctlContext(t)

			root := t.TempDir()
			if _, err := x.f.projectChildFor(ctx, root); err != nil {
				t.Fatalf("start a project child under a %q operation: %v", tc.phase, err)
			}
			gate := x.gateForRoot(root)
			if gate == nil {
				t.Fatal("the project child was never built")
			}
			if got := gate.installRequests(); got != tc.want {
				t.Fatalf("a child started under a %q operation received %d gate installs, want %d",
					tc.phase, got, tc.want)
			}

			// The fleet's own admission reads the same record the same way: closed
			// exactly where a child was asked to close its gate, open where it was
			// not. A gate installed on a child the bridge has reopened admission for
			// is what made the daemon accept work it could never run.
			open := tc.want == 0
			if got := !x.f.drainOwners().busy(); got != open {
				t.Fatalf("the fleet's admission is open=%v under a %q operation, want %v", got, tc.phase, open)
			}
		})
	}
}

// TestDrainSettledOperationLetsAReattachedChildRun is the same rule from the
// work's side: an operation that has settled holds nothing, so a child started
// under it registers as ordinary membership and the fleet's admission stays open.
// Nothing about a settled operation is closed behind the work it already finished.
func TestDrainSettledOperationLetsAReattachedChildRun(t *testing.T) {
	x := newDrainOwnerFixture(t)
	c := settledDrainCoordinator(t, drainstate.PhaseActive)
	x.f.SetDrainCoordinator(c)
	ctx := ctlContext(t)

	root := t.TempDir()
	if _, err := x.f.projectChildFor(ctx, root); err != nil {
		t.Fatalf("start a project child after the activation settled: %v", err)
	}
	owner := drainOwnerProject(root)
	if gen, _ := drainMemberState(x.f.drainOwners(), owner); gen == 0 {
		t.Fatal("a child started after the activation never registered with the account")
	}
	if gate := x.gateForRoot(root); gate != nil && gate.installRequests() != 0 {
		t.Fatalf("the child was asked to install a gate %d times after the activation settled", gate.installRequests())
	}
	if st := c.Status(); st.Phase != contract.DrainPhaseActive {
		t.Fatalf("phase = %q, want the settled %q: a start is not a new operation", st.Phase, contract.DrainPhaseActive)
	}
	if x.f.drainOwners().busy() {
		t.Fatal("a settled operation still holds the fleet's admission closed")
	}
}

// drainMemberGate reads one owner's gate as the fleet's own account holds it.
func drainMemberGate(d *fleetDrain, owner string) drainGate {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	o := d.owners[owner]
	if o == nil {
		return ""
	}
	return o.gate
}

// startDrain commits one drain request on the fixture's coordinator and returns
// its operation, so a test can drive the lifecycle the routes drive.
func startDrain(t *testing.T, x *drainOwnerFixture) string {
	t.Helper()
	st, err := x.c.Start(drainOwnerInstance, drainTestPair("target-1"), drainRunningPair, 0)
	if err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	return st.OperationID
}

// TestDrainOwnerExit pins finding 1: an owner whose process goes away after a
// successful start is recorded gone, so the operation it belongs to can still
// activate and still settle a withdrawal.
//
// The defect this holds shut is the owner that outlives its own runtime. Every
// path that drops an agent's child — a discard, a retirement, a failed restore
// that gave up — leaves an owner nothing can ever answer for, and a pass that
// reported it as merely unreachable parked it at "installing" for the life of
// the daemon: the final barrier was refused and a withdrawal could not settle,
// so every submission answered daemon_draining until the next restart.
func TestDrainOwnerExit(t *testing.T) {
	t.Run("a stopped agent no longer blocks activation", func(t *testing.T) {
		x := newDrainOwnerFixture(t)
		f, c := x.f, x.c
		ctx := ctlContext(t)

		// An agent's own child is a work owner of its own.
		const gitID = "own-git"
		if _, err := f.startRuntime(ctx, Agent{ID: gitID, Project: t.TempDir(), SourceKind: "git"}); err != nil {
			t.Fatalf("start the agent's own child: %v", err)
		}
		opID := startDrain(t, x)
		f.InstallDrainGates(ctx)
		if _, ok := drainBlockers(c.Status())[drainOwnerAgent(gitID)]; ok {
			t.Fatalf("the sealed owner is still a blocker: %v", blockerIDs(drainBlockers(c.Status())))
		}

		// The operator discards the agent while the drain is in flight.
		f.stopAgent(gitID)
		if _, err := f.runtimeForAgent(gitID); err == nil {
			t.Fatal("the discarded agent still has a runtime")
		}

		// A retry pass must not regress an owner that is proven gone, and the
		// final barrier must accept it.
		f.InstallDrainGates(ctx)
		if b, ok := drainBlockers(c.Status())[drainOwnerAgent(gitID)]; ok {
			t.Fatalf("the retry pass parked a departed owner at %+v", b)
		}
		if _, err := c.TryActivate(drainOwnerInstance, opID, "target-1"); err != nil {
			t.Fatalf("activation over a departed owner: %v", err)
		}
		if st := c.Status(); st.Phase != contract.DrainPhaseActivating {
			t.Fatalf("phase = %q after activation, want activating", st.Phase)
		}
	})

	t.Run("a stopped agent no longer blocks a withdrawal", func(t *testing.T) {
		x := newDrainOwnerFixture(t)
		f, c := x.f, x.c
		ctx := ctlContext(t)

		const gitID = "own-git"
		if _, err := f.startRuntime(ctx, Agent{ID: gitID, Project: t.TempDir(), SourceKind: "git"}); err != nil {
			t.Fatalf("start the agent's own child: %v", err)
		}
		opID := startDrain(t, x)
		f.InstallDrainGates(ctx)

		// The withdrawal commits, and the owner is thawing until it answers.
		if _, err := c.Withdraw(drainOwnerInstance, opID); err != nil {
			t.Fatalf("withdraw the drain: %v", err)
		}
		if st := c.Status(); st.Phase != drainstate.PhaseWithdrawing {
			t.Fatalf("phase = %q after the withdrawal committed, want withdrawing", st.Phase)
		}

		// The operator discards the agent before asking it to thaw: its process
		// is gone, so the withdrawal must settle rather than wait on it.
		f.stopAgent(gitID)
		f.ThawDrainGates(ctx)
		if st := c.Status(); st.Phase != drainstate.PhaseWithdrawn {
			t.Fatalf("phase = %q after the thaw pass, want withdrawn: %v",
				st.Phase, blockerIDs(drainBlockers(st)))
		}
		if f.drainOwners().busy() {
			t.Fatal("the fleet still refuses work after the withdrawal settled")
		}
	})

	t.Run("a detached container is not reported gone", func(t *testing.T) {
		x := newDrainOwnerFixture(t)
		f := x.f
		ctx := ctlContext(t)

		// A container agent's child keeps running under its own name when the
		// fleet parks it, so its work is not accounted for and it may not be
		// reported exited.
		const containerID = "own-container"
		if _, err := f.startRuntime(ctx, Agent{ID: containerID, Project: t.TempDir(),
			Workspace: &AgentWorkspace{Name: "ws"}}); err != nil {
			t.Fatalf("start the container agent's child: %v", err)
		}
		startDrain(t, x)
		f.InstallDrainGates(ctx)

		f.releaseAgent(containerID, false)
		// Its process keeps running under its own name, so its work is not
		// accounted for: the owner must not be reported gone.
		if gate := drainMemberGate(f.drainOwners(), drainOwnerAgent(containerID)); gate == drainGateExited {
			t.Fatalf("a detached container was reported gone: %v", gate)
		}
		if gate := drainMemberGate(f.drainOwners(), drainOwnerAgent(containerID)); gate != drainGateSealed {
			t.Fatalf("detached owner gate = %q, want the sealed answer its process gave", gate)
		}
	})
}

// TestDrainWithdrawalWithAFreshChild pins finding 4: a child that starts while
// the operation is being withdrawn carries no admitted work, so it must not be
// gated, and the withdrawal still settles.
//
// The defect this holds shut is the withdrawing gate. A withdrawal is unsettled,
// so a child starting behind it was handed the operation's ID and closed its own
// gate; nothing ever asked it to thaw, because the thaw pass had already run, so
// the owner owed an acknowledgement no process could give. Admission stayed shut
// and a deployment an operator had withdrawn went on refusing work.
func TestDrainWithdrawalWithAFreshChild(t *testing.T) {
	x := newDrainOwnerFixture(t)
	f, c := x.f, x.c
	ctx := ctlContext(t)

	// An owner that exists before the withdrawal, so the operation has something
	// to thaw and does not settle on the spot.
	const first = "before"
	if _, err := f.startRuntime(ctx, Agent{ID: first, Project: t.TempDir(), SourceKind: "git"}); err != nil {
		t.Fatalf("start the first agent's own child: %v", err)
	}
	opID := startDrain(t, x)
	f.InstallDrainGates(ctx)
	if _, err := c.Withdraw(drainOwnerInstance, opID); err != nil {
		t.Fatalf("withdraw the drain: %v", err)
	}

	// A child starts now, while the withdrawal is in flight.
	const second = "during"
	if _, err := f.startRuntime(ctx, Agent{ID: second, Project: t.TempDir(), SourceKind: "git"}); err != nil {
		t.Fatalf("start a child during the withdrawal: %v", err)
	}
	// It carries no admitted work, so its gate was never installed.
	if gate := x.gate(second); gate != nil && gate.installRequests() != 0 {
		t.Fatalf("a child that started during the withdrawal was given the gate %d times",
			gate.installRequests())
	}
	// And it is not left as a blocker waiting to thaw a gate it never had.
	if b, ok := drainBlockers(c.Status())[drainOwnerAgent(second)]; ok {
		t.Fatalf("a child that started during the withdrawal blocks it: %+v", b)
	}

	// The withdrawal settles once the owner that was fenced has answered.
	f.ThawDrainGates(ctx)
	if st := c.Status(); st.Phase != drainstate.PhaseWithdrawn {
		t.Fatalf("phase = %q after the thaw pass, want withdrawn: %v",
			st.Phase, blockerIDs(drainBlockers(st)))
	}
	if f.drainOwners().busy() {
		t.Fatal("admission is still shut after the withdrawal settled")
	}
}

// TestDrainWithdrawalThawIsNotRegressed pins the other half of finding 4:
// a pass that cannot reach an owner the withdrawal already thawed must not undo
// that answer, or the operation can never settle.
func TestDrainWithdrawalThawIsNotRegressed(t *testing.T) {
	x := newDrainOwnerFixture(t)
	d := x.f.drainOwners()

	const owner = "agent:thawed"
	// Binding registers the owner with the coordinator and gives it the process
	// generation every acknowledgement has to echo.
	d.bind(owner, owner, 1)
	if _, err := x.c.Start(drainOwnerInstance, drainTestPair("target-1"), drainRunningPair, 0); err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	opID := x.c.Status().OperationID
	if _, err := x.c.Withdraw(drainOwnerInstance, opID); err != nil {
		t.Fatalf("withdraw the drain: %v", err)
	}

	// The owner acknowledges its thaw.
	gen, process := drainMemberState(d, owner)
	if _, err := x.c.AcknowledgeOwner(drainOwnerInstance, drainOwnerAck{
		DrainID: opID, Owner: owner, Generation: gen, Process: process, Gate: drainGateThawed,
	}); err != nil {
		t.Fatalf("acknowledge the thaw: %v", err)
	}
	if st := x.c.Status(); st.Phase != drainstate.PhaseWithdrawn {
		t.Fatalf("phase = %q after the last thaw, want withdrawn", st.Phase)
	}

	// A later pass that cannot reach the process must not undo that answer:
	// nothing can thaw it a second time, so the operation would never settle.
	d.unreachable(owner)
	if st := x.c.Status(); st.Phase != drainstate.PhaseWithdrawn {
		t.Fatalf("phase = %q after an unreachable pass, want withdrawn", st.Phase)
	}
	if block := drainBlockers(x.c.Status()); len(block) != 0 {
		t.Fatalf("a thawed owner is a blocker again: %v", blockerIDs(block))
	}
}
