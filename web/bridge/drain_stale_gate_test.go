package bridge

// A child that outlives several hand-overs keeps the drain ID of the last drain
// that installed on it. Once the operation settled, the bridge's reopen named
// only the coordinator's operation, the child's own check refused a thaw naming
// any other drain, and the child refused every prompt for the rest of its life
// while the bridge, the factory's health and its lanes all reported a running
// system. These tests drive the child's side of the ID check with a gate that
// behaves as internal/acp/drain.go's does, which the shared drainGateFake (it
// opens on any thaw) cannot.

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// realGateFake is a process's drain gate with the ID semantics of drainGate in
// internal/acp: install closes it (replacing an older ID), a thaw opens it only
// when it names the ID held, and every answer has the wire shape the process
// uses (daemon/drain_thaw answers {state, thawed}).
type realGateFake struct {
	mu     sync.Mutex
	id     string
	thawed string
	// installed and thawNames record what the bridge asked, in order.
	installed []string
	thawNames []string
}

func (g *realGateFake) stateLocked() map[string]any {
	gate := "open"
	if g.id != "" {
		gate = "drained"
	}
	return map[string]any{"drainId": g.id, "bootId": "child-boot", "epoch": 1, "gate": gate, "empty": g.id != ""}
}

func (g *realGateFake) holds() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.id
}

func (g *realGateFake) answer(method string, params json.RawMessage) (any, *rpcError, bool) {
	var p struct {
		DrainID string `json:"drainId"`
	}
	_ = json.Unmarshal(params, &p)
	g.mu.Lock()
	defer g.mu.Unlock()
	switch method {
	case drainInstallMethod:
		g.installed = append(g.installed, p.DrainID)
		g.id = p.DrainID
		return g.stateLocked(), nil, true
	case drainStateMethod:
		return g.stateLocked(), nil, true
	case drainThawMethod:
		g.thawNames = append(g.thawNames, p.DrainID)
		thawed := false
		switch {
		case p.DrainID == "":
		case g.id == p.DrainID:
			g.id, g.thawed, thawed = "", p.DrainID, true
		case g.id == "" && g.thawed == p.DrainID:
			thawed = true
		}
		return map[string]any{"state": g.stateLocked(), "thawed": thawed}, nil, true
	case "session/prompt":
		if g.id != "" {
			return nil, &rpcError{Code: -32000, Message: "the process is draining: new work is refused until the drain is withdrawn"}, true
		}
		return map[string]any{"stopReason": "end_turn"}, nil, true
	}
	return nil, nil, false
}

// staleGateFixture is the drain fixture whose agent children are realGateFakes
// that start gated under a drain from an earlier generation.
func staleGateFixture(t *testing.T, staleID string) (*drainOwnerFixture, map[string]*realGateFake) {
	t.Helper()
	x := newDrainOwnerFixture(t)
	var mu sync.Mutex
	gates := map[string]*realGateFake{}
	x.f.newRuntime = func(a Agent) (*Child, error) {
		fa := newFakeAgent()
		g := &realGateFake{id: staleID}
		fa.handler = g.answer
		mu.Lock()
		gates[a.ID] = g
		mu.Unlock()
		return &Child{Transport: fa}, nil
	}
	return x, gates
}

func prompt(t *testing.T, x *drainOwnerFixture, id string) error {
	t.Helper()
	rt := x.f.runtimes[id]
	if rt == nil || rt.child == nil {
		t.Fatalf("agent %s has no child", id)
	}
	_, err := rt.child.Request(ctlContext(t), "session/prompt", map[string]any{"sessionId": "s"})
	return err
}

// TestAChildGatedUnderAnOlderDrainOpensWhenTheRecordIsSettled is the live
// failure: the record is `active` (or any other settled phase) for a newer drain,
// and the surviving child holds an older one.
func TestAChildGatedUnderAnOlderDrainOpensWhenTheRecordIsSettled(t *testing.T) {
	for _, phase := range []contract.DrainPhase{
		contract.DrainPhaseActive, contract.DrainPhaseWithdrawn,
		contract.DrainPhaseOverridden, contract.DrainPhaseFailed,
	} {
		t.Run(string(phase), func(t *testing.T) {
			x, gates := staleGateFixture(t, "drain-B")
			x.f.SetDrainCoordinator(settledDrainCoordinator(t, string(phase)))
			agent := Agent{ID: "worker-stale", Project: t.TempDir(), SourceKind: "git"}
			if _, err := x.f.startRuntime(ctlContext(t), agent); err != nil {
				t.Fatalf("start the surviving worker: %v", err)
			}
			if got := gates[agent.ID].holds(); got != "" {
				t.Fatalf("the child still holds drain %q under a settled %q record", got, phase)
			}
			if err := prompt(t, x, agent.ID); err != nil {
				t.Fatalf("a prompt to the opened child was refused: %v", err)
			}
			if got := x.f.drainOwners().recordedGate(drainOwnerAgent(agent.ID)); got != drainGateThawed {
				t.Fatalf("the fleet records gate %q for the opened child, want %q", got, drainGateThawed)
			}
		})
	}
}

// TestAChildThatHoldsTheRecordedDrainStillOpensByIt keeps the ordinary case on
// one request: nothing is read or withdrawn by another name.
func TestAChildThatHoldsTheRecordedDrainStillOpensByIt(t *testing.T) {
	x, gates := staleGateFixture(t, "drain-settled")
	x.f.SetDrainCoordinator(settledDrainCoordinator(t, string(contract.DrainPhaseActive)))
	agent := Agent{ID: "worker-current", Project: t.TempDir(), SourceKind: "git"}
	if _, err := x.f.startRuntime(ctlContext(t), agent); err != nil {
		t.Fatalf("start the worker: %v", err)
	}
	g := gates[agent.ID]
	if got := g.holds(); got != "" {
		t.Fatalf("the child holds drain %q", got)
	}
	if len(g.thawNames) != 1 || g.thawNames[0] != "drain-settled" {
		t.Fatalf("thaws = %v, want one naming the recorded operation", g.thawNames)
	}
}

// TestAWithdrawalOpensAChildThatHoldsAnOlderDrain is the withdrawing path: the
// operation's own thaw (ThawDrainGates) reaches a child whose gate names an
// older drain that the live installation never replaced.
func TestAWithdrawalOpensAChildThatHoldsAnOlderDrain(t *testing.T) {
	x, gates := staleGateFixture(t, "")
	ctx := ctlContext(t)
	agent := Agent{ID: "worker-w", Project: t.TempDir(), SourceKind: "git"}
	if _, err := x.f.startRuntime(ctx, agent); err != nil {
		t.Fatalf("start the worker: %v", err)
	}
	op := startDrain(t, x)
	x.f.drainOwners().install(ctx, drainOwnerAgent(agent.ID), x.f.drainChildFor(drainOwnerAgent(agent.ID)), nil)
	g := gates[agent.ID]
	if got := g.holds(); got != op {
		t.Fatalf("the live drain installed %q, want %q", got, op)
	}
	// A gate from an earlier generation that the installation did not replace:
	// the withdrawal must still open it.
	g.mu.Lock()
	g.id = "drain-B"
	g.mu.Unlock()
	if _, err := x.c.Withdraw(drainOwnerInstance, op); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	x.f.ThawDrainGates(ctx)
	if got := g.holds(); got != "" {
		t.Fatalf("the withdrawal left the child gated under %q", got)
	}
	if err := prompt(t, x, agent.ID); err != nil {
		t.Fatalf("a prompt after the withdrawal was refused: %v", err)
	}
	if st := x.c.Status(); st.Phase != contract.DrainPhaseWithdrawn {
		t.Fatalf("phase = %q, want the withdrawal settled", st.Phase)
	}
}

// TestAStaleThawNeverOpensALiveDrain: while an operation is live, a child that
// holds another ID is given the live one instead of being opened.
func TestAStaleThawNeverOpensALiveDrain(t *testing.T) {
	x, gates := staleGateFixture(t, "")
	ctx := ctlContext(t)
	agent := Agent{ID: "worker-live", Project: t.TempDir(), SourceKind: "git"}
	if _, err := x.f.startRuntime(ctx, agent); err != nil {
		t.Fatalf("start the worker: %v", err)
	}
	op := startDrain(t, x)
	if !gatedDrainPhase(x.c.Status().Phase) {
		t.Fatalf("phase %q is not live", x.c.Status().Phase)
	}
	g := gates[agent.ID]
	g.mu.Lock()
	g.id = "drain-B"
	g.mu.Unlock()

	// A reopen that raced the start of the operation (it was decided while the
	// record was settled) reaches the child now.
	child := x.f.drainChildFor(drainOwnerAgent(agent.ID))
	x.f.drainOwners().reopen(ctx, drainOwnerAgent(agent.ID), child)

	if got := g.holds(); got != op {
		t.Fatalf("the child holds %q after a stale reopen under a live drain, want %q (gated, by the live drain)", got, op)
	}
	if err := prompt(t, x, agent.ID); err == nil {
		t.Fatal("a prompt was admitted by a child whose drain is live")
	}
	for _, n := range g.thawNames {
		if n == "drain-B" {
			t.Fatalf("the stale drain was withdrawn while %q is live: %v", op, g.thawNames)
		}
	}
	// And the live drain's own withdrawal still opens it.
	if _, err := x.c.Withdraw(drainOwnerInstance, op); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	x.f.ThawDrainGates(ctx)
	if got := g.holds(); got != "" {
		t.Fatalf("the withdrawal left the child gated under %q", got)
	}
}

// activatingCoordinator is a coordinator restored over a retained `activating`
// record, with the journal the test advances to `active` the way the readiness
// report does.
func activatingCoordinator(t *testing.T) (*drainCoordinator, *drainTestJournal) {
	t.Helper()
	j := newDrainTestJournal(drainOwnerInstance)
	if err := j.CompareAndSave(0, drainstate.Record{
		RequestID:    "drain-settled",
		Phase:        string(contract.DrainPhaseActivating),
		SourceBootID: drainOwnerBootID,
		Target:       drainTestPair("pair-active"),
	}); err != nil {
		t.Fatalf("record the activating operation: %v", err)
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
	return c, j
}

// commitActive is the readiness report's own write of `active`, adopted by the
// coordinator (cmd/webbridge: commitActiveBy, then InstallDrainCoordinator).
func commitActive(t *testing.T, c *drainCoordinator, j *drainTestJournal) {
	t.Helper()
	rec, err := j.Load()
	if err != nil {
		t.Fatalf("load the journal: %v", err)
	}
	next := rec
	next.Phase = string(contract.DrainPhaseActive)
	if err := j.CompareAndSave(rec.Revision, next); err != nil {
		t.Fatalf("commit active: %v", err)
	}
	if err := c.adoptRecord(); err != nil {
		t.Fatalf("adopt the active record: %v", err)
	}
}

// TestASurvivorFoundDuringActivationOpensOnceTheDrainIsActive is the live
// failure after #529: a child that outlived the hand-over is found while the
// retained activation is still `activating` (the Factory's recovery reattaches
// workers before the readiness report), so it is given the live drain in place
// of the older one it held. The report then commits `active` and no child
// reconnects, so nothing ever withdrew that drain and the child refused every
// prompt for the life of the process.
func TestASurvivorFoundDuringActivationOpensOnceTheDrainIsActive(t *testing.T) {
	x, gates := staleGateFixture(t, "drain-B")
	c, j := activatingCoordinator(t)
	x.f.SetDrainCoordinator(c)
	ctx := ctlContext(t)
	agent := Agent{ID: "worker-survivor", Project: t.TempDir(), SourceKind: "git"}
	if _, err := x.f.startRuntime(ctx, agent); err != nil {
		t.Fatalf("adopt the surviving worker: %v", err)
	}
	g := gates[agent.ID]
	if got := g.holds(); got != "drain-settled" {
		t.Fatalf("the survivor holds %q during the activation, want the live drain", got)
	}
	if err := prompt(t, x, agent.ID); err == nil {
		t.Fatal("a prompt was admitted by a survivor under a live activation")
	}

	// A pass while the activation is live changes nothing.
	if asked := x.f.ReopenSettledDrainGates(ctx); len(asked) != 0 {
		t.Fatalf("a live activation reopened %v", asked)
	}
	if got := g.holds(); got != "drain-settled" {
		t.Fatalf("a live activation let %q go", got)
	}

	commitActive(t, c, j)
	x.f.ReopenSettledDrainGates(ctx)
	if got := g.holds(); got != "" {
		t.Fatalf("the survivor is still gated under %q after the drain became active", got)
	}
	if err := prompt(t, x, agent.ID); err != nil {
		t.Fatalf("a prompt to the reopened survivor was refused: %v", err)
	}
	if got := x.f.drainOwners().recordedGate(drainOwnerAgent(agent.ID)); got != drainGateThawed {
		t.Fatalf("the fleet records gate %q for the reopened survivor, want %q", got, drainGateThawed)
	}

	// Idempotent: a second pass over an open gate is not an error and keeps it open.
	x.f.ReopenSettledDrainGates(ctx)
	if err := prompt(t, x, agent.ID); err != nil {
		t.Fatalf("a prompt after a repeated reopen was refused: %v", err)
	}
}

// TestASurvivorHoldingAnOlderDrainOpensOnceTheDrainIsActive is the same
// reconcile for a child that was never given the live drain (it was adopted
// without an install) and holds one from an earlier generation.
func TestASurvivorHoldingAnOlderDrainOpensOnceTheDrainIsActive(t *testing.T) {
	x, gates := staleGateFixture(t, "")
	c, j := activatingCoordinator(t)
	x.f.SetDrainCoordinator(c)
	ctx := ctlContext(t)
	agent := Agent{ID: "worker-older", Project: t.TempDir(), SourceKind: "git"}
	if _, err := x.f.startRuntime(ctx, agent); err != nil {
		t.Fatalf("adopt the surviving worker: %v", err)
	}
	g := gates[agent.ID]
	g.mu.Lock()
	g.id = "drain-B"
	g.mu.Unlock()

	commitActive(t, c, j)
	x.f.ReopenSettledDrainGates(ctx)
	if got := g.holds(); got != "" {
		t.Fatalf("the survivor is still gated under %q after the drain became active", got)
	}
	if err := prompt(t, x, agent.ID); err != nil {
		t.Fatalf("a prompt to the reopened survivor was refused: %v", err)
	}
}
