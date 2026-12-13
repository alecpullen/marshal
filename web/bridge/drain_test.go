package bridge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// drainTestInstance is the daemon instance every fixture in this file drains.
const drainTestInstance = "inst-A"

// drainTestJournal is one daemon instance's drain record held in memory: the
// same compare-and-replace contract drainstate.Store offers, with one write made
// to fail on demand.
//
// It keeps every committed transition, so a test can say exactly which
// transitions the coordinator was allowed to acknowledge — and, after a failed
// write, that it acknowledged none of them.
type drainTestJournal struct {
	mu         sync.Mutex
	instanceID string
	rec        drainstate.Record
	held       bool
	attempts   int
	failAt     int
	unsyncedAt int
	committed  []drainstate.Record
	// onSave, when set, is called by CompareAndSave before it takes its lock, so
	// a test can hold a transition at the journal while another call arrives.
	onSave func(drainstate.Record)
}

func newDrainTestJournal(instanceID string) *drainTestJournal {
	return &drainTestJournal{instanceID: instanceID}
}

func (j *drainTestJournal) Load() (drainstate.Record, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.held {
		return drainstate.Record{}, drainstate.ErrNoRecord
	}
	return j.rec, nil
}

func (j *drainTestJournal) CompareAndSave(previous uint64, next drainstate.Record) error {
	if hook := j.saveHook(); hook != nil {
		hook(next)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.attempts++
	if j.failAt != 0 && j.attempts == j.failAt {
		return fmt.Errorf("%w: test journal refused write %d", drainstate.ErrIndeterminate, j.attempts)
	}
	switch {
	case !j.held && previous != 0:
		return fmt.Errorf("%w: no record to advance from revision %d", drainstate.ErrRevisionConflict, previous)
	case j.held && previous != j.rec.Revision:
		return fmt.Errorf("%w: stored revision %d, writer expects %d", drainstate.ErrRevisionConflict, j.rec.Revision, previous)
	}
	next.Schema = drainstate.SchemaVersion
	next.InstanceID = j.instanceID
	next.Revision = previous + 1
	unsynced := j.unsyncedAt != 0 && j.attempts == j.unsyncedAt
	j.rec, j.held = next, true
	j.committed = append(j.committed, next)
	if unsynced {
		// The mirror of the store's post-rename path: the record reached its name
		// at the revision it asked for, and the durability of the directory entry
		// could not be confirmed.
		return fmt.Errorf("%w: revision %d is installed but may not be durable: test journal", drainstate.ErrIndeterminate, next.Revision)
	}
	return nil
}

// failNextWrite makes the journal refuse the next write it is asked to make.
func (j *drainTestJournal) failNextWrite() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.failAt = j.attempts + 1
}

// saveHook returns the observer CompareAndSave calls before it commits, outside
// the journal's lock, so a test can hold one transition at the journal while
// another call arrives.
func (j *drainTestJournal) saveHook() func(drainstate.Record) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.onSave
}

// holdSaves makes every write report itself to save until the returned function
// clears it. The hook runs outside the journal's own lock, so a save that calls
// back into the journal would not deadlock.
func (j *drainTestJournal) holdSaves(save func(drainstate.Record)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.onSave = save
}

// failIndeterminateNextWrite makes the journal install the next record it is asked
// to write and then report the write indeterminate, which is what the real store
// does when the rename lands and the directory sync fails.
func (j *drainTestJournal) failIndeterminateNextWrite() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.unsyncedAt = j.attempts + 1
}

func (j *drainTestJournal) allowWrites() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.failAt = 0
}

// record is the committed record. A test that asks before anything committed is
// a broken fixture, so it panics rather than returning a zero record.
func (j *drainTestJournal) record() drainstate.Record {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.held {
		panic("drain test journal: no record has been committed")
	}
	return j.rec
}

// phase is the committed phase, or "" before anything was committed.
func (j *drainTestJournal) phase() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if !j.held {
		return ""
	}
	return j.rec.Phase
}

func (j *drainTestJournal) revision() uint64 { return j.record().Revision }

func (j *drainTestJournal) writes() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return len(j.committed)
}

// drainTestIDs mints opaque identities for one fixture: deterministic, so a
// failure message names the same operation every run.
func drainTestIDs() func() string {
	var mu sync.Mutex
	n := 0
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		n++
		return fmt.Sprintf("id-%d", n)
	}
}

// newTestDrainCoordinator builds a coordinator over the journal with an
// injected clock, identity source and process generation.
func newTestDrainCoordinator(t *testing.T, journal drainJournal) *drainCoordinator {
	t.Helper()
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    journal,
		InstanceID: drainTestInstance,
		BootID:     "boot-1",
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
		NewID:      drainTestIDs(),
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	return c
}

// drainRunningPair is the pair the fixtures treat as active before a request: the
// one an operator recovers to. A coordinator has no seam to the deployed catalog,
// so it is the caller's to supply.
var drainRunningPair = drainstate.Pair{
	ID:         "pair-running",
	Version:    "v-running",
	Digest:     "sha256:running-bridge",
	HostDigest: "sha256:running-host",
}

// drainTestPair is one request's target pair in full: its identity, the version it
// reports and both executable digests, which is what the process that comes up has
// to be checked against before an activation is reported ready.
func drainTestPair(id string) drainstate.Pair {
	return drainstate.Pair{
		ID:         id,
		Version:    "v-" + id,
		Digest:     "sha256:bridge-" + id,
		HostDigest: "sha256:host-" + id,
	}
}

// sealOwners declares the owner set complete for instance, as a caller does once
// its owner discovery has finished, and returns the status it reports.
func sealOwners(t *testing.T, c *drainCoordinator, instance string) contract.DrainStatus {
	t.Helper()
	st, err := c.SealOwners(instance)
	if err != nil {
		t.Fatalf("SealOwners: %v", err)
	}
	return st
}

// registerSealed registers one owner, acknowledges its gate closed with nothing
// outstanding, and returns the generation it was registered at.
func registerSealed(t *testing.T, c *drainCoordinator, drainID, owner, process string) uint64 {
	t.Helper()
	gen, _, err := c.RegisterOwner(drainTestInstance, owner, owner+" name", process)
	if err != nil {
		t.Fatalf("RegisterOwner(%s): %v", owner, err)
	}
	if _, err := c.AcknowledgeOwner(drainTestInstance, drainOwnerAck{
		DrainID:    drainID,
		Owner:      owner,
		Generation: gen,
		Process:    process,
		Gate:       drainGateSealed,
	}); err != nil {
		t.Fatalf("AcknowledgeOwner(%s sealed): %v", owner, err)
	}
	return gen
}

// TestDrainCoordinator holds the admission decision to the serialization the
// design requires (docs/daemon/durable-restart-drain.md, "Closing the last
// race"): one operation per instance, acknowledgements that name their epoch,
// reservations the final decision waits for, and one committed outcome when
// withdrawal and activation race.
func TestDrainCoordinator(t *testing.T) {
	t.Run("an identical start returns the existing operation", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)

		first, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if first.OperationID == "" {
			t.Fatal("Start returned no operation id")
		}
		if first.Phase != contract.DrainPhaseInstalling {
			t.Fatalf("Phase = %q, want %q", first.Phase, contract.DrainPhaseInstalling)
		}
		if got := j.phase(); got != drainstate.PhaseInstalling {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseInstalling)
		}
		if got := j.writes(); got != 1 {
			t.Fatalf("journal writes = %d, want 1", got)
		}

		// The same request retried after a disconnect is the operation that is
		// already recorded, not a second one.
		again, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("repeated Start: %v", err)
		}
		if again.OperationID != first.OperationID {
			t.Fatalf("repeated Start minted %q, want the existing %q", again.OperationID, first.OperationID)
		}
		// Identity comes from the target, not from the caller's observation: a
		// duplicate that has fallen behind still names the operation in flight.
		stale, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 41)
		if err != nil {
			t.Fatalf("repeated Start at a passed revision: %v", err)
		}
		if stale.OperationID != first.OperationID {
			t.Fatalf("repeated Start minted %q, want the existing %q", stale.OperationID, first.OperationID)
		}
		if got := j.writes(); got != 1 {
			t.Fatalf("journal writes = %d after duplicates, want 1", got)
		}
	})

	t.Run("a different target conflicts with the operation in flight", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		if _, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0); err != nil {
			t.Fatalf("Start: %v", err)
		}
		if _, err := c.Start(drainTestInstance, drainTestPair("pair-2"), drainRunningPair, 1); !errors.Is(err, ErrDrainConflict) {
			t.Fatalf("Start of a second target returned %v, want ErrDrainConflict", err)
		}
		if got := j.phase(); got != drainstate.PhaseInstalling {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseInstalling)
		}
		if got := j.record().Target.ID; got != "pair-1" {
			t.Fatalf("journal target = %q, want pair-1", got)
		}
		if got := j.writes(); got != 1 {
			t.Fatalf("journal writes = %d, want 1: a conflict writes nothing", got)
		}
	})

	t.Run("a start bearing a pre-withdrawal revision cannot reopen the drain", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		beforeWithdrawal := start.Revision
		withdrawn, err := c.Withdraw(drainTestInstance, start.OperationID)
		if err != nil {
			t.Fatalf("Withdraw: %v", err)
		}
		if withdrawn.Phase != contract.DrainPhaseWithdrawn {
			t.Fatalf("Phase after withdrawal = %q, want %q", withdrawn.Phase, contract.DrainPhaseWithdrawn)
		}
		if got := j.record().SuppressedTarget; got != "pair-1" {
			t.Fatalf("SuppressedTarget = %q, want pair-1: a withdrawn target is not picked up again", got)
		}
		writes := j.writes()

		// A start that observed the journal before the withdrawal is a delayed
		// duplicate of the request that was withdrawn. It must not reopen it.
		if _, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, beforeWithdrawal); !errors.Is(err, ErrDrainStale) {
			t.Fatalf("delayed Start returned %v, want ErrDrainStale", err)
		}
		if got := j.phase(); got != drainstate.PhaseWithdrawn {
			t.Fatalf("journal phase = %q after a delayed start, want %q", got, drainstate.PhaseWithdrawn)
		}
		if got := j.writes(); got != writes {
			t.Fatalf("journal writes = %d after a delayed start, want %d", got, writes)
		}

		// An explicit retry at the revision the instance is actually at is a new
		// request, linked to the outcome it retries.
		retry, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, j.revision())
		if err != nil {
			t.Fatalf("explicit retry: %v", err)
		}
		if retry.OperationID == start.OperationID {
			t.Fatalf("retry reused the withdrawn operation id %q", retry.OperationID)
		}
		if got := j.record().PredecessorID; got != start.OperationID {
			t.Fatalf("PredecessorID = %q, want %q", got, start.OperationID)
		}
		if got := j.record().SuppressedTarget; got != "" {
			t.Fatalf("SuppressedTarget = %q under an explicit request, want empty", got)
		}
	})

	t.Run("delayed acknowledgements from another epoch are ignored", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		gen, _, err := c.RegisterOwner(drainTestInstance, "child-1", "alpha", "boot-child-1")
		if err != nil {
			t.Fatalf("RegisterOwner: %v", err)
		}
		// Owner discovery is over: this is the complete set, and one installing
		// member in it.
		sealOwners(t, c, drainTestInstance)
		sealed := drainOwnerAck{
			DrainID:    start.OperationID,
			Owner:      "child-1",
			Generation: gen,
			Process:    "boot-child-1",
			Gate:       drainGateSealed,
		}

		// A prior drain: the acknowledgement names an operation this instance
		// never had.
		priorDrain := sealed
		priorDrain.DrainID = "drain-from-a-previous-boot"
		if _, err := c.AcknowledgeOwner(drainTestInstance, priorDrain); !errors.Is(err, ErrDrainIgnored) {
			t.Fatalf("acknowledgement from a prior drain returned %v, want ErrDrainIgnored", err)
		}
		// A prior process: the owner is the same generation, but the process that
		// acknowledged has been replaced.
		priorProcess := sealed
		priorProcess.Process = "boot-child-0"
		if _, err := c.AcknowledgeOwner(drainTestInstance, priorProcess); !errors.Is(err, ErrDrainIgnored) {
			t.Fatalf("acknowledgement from a prior process returned %v, want ErrDrainIgnored", err)
		}
		// A prior owner epoch: the owner was registered again, so the generation
		// it holds is one the coordinator has already superseded.
		priorEpoch := sealed
		priorEpoch.Generation = gen - 1
		if _, err := c.AcknowledgeOwner(drainTestInstance, priorEpoch); !errors.Is(err, ErrDrainIgnored) {
			t.Fatalf("acknowledgement from a prior owner epoch returned %v, want ErrDrainIgnored", err)
		}

		// None of them moved the operation: the owner is still installing.
		st := c.Status()
		if st.Phase != contract.DrainPhaseInstalling {
			t.Fatalf("Phase = %q after ignored acknowledgements, want %q", st.Phase, contract.DrainPhaseInstalling)
		}
		if len(st.Blockers) != 1 || !st.Blockers[0].Installing {
			t.Fatalf("Blockers = %+v after ignored acknowledgements, want one installing owner", st.Blockers)
		}
		if got := j.phase(); got != drainstate.PhaseInstalling {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseInstalling)
		}
		if got := j.writes(); got != 1 {
			t.Fatalf("journal writes = %d after ignored acknowledgements, want 1", got)
		}

		// The acknowledgement of this epoch is the one that counts.
		accepted, err := c.AcknowledgeOwner(drainTestInstance, sealed)
		if err != nil {
			t.Fatalf("AcknowledgeOwner: %v", err)
		}
		if accepted.Phase != contract.DrainPhaseDraining {
			t.Fatalf("Phase = %q once every owner installed its gate, want %q", accepted.Phase, contract.DrainPhaseDraining)
		}
		if len(accepted.Blockers) != 0 {
			t.Fatalf("Blockers = %+v with every owner sealed, want none", accepted.Blockers)
		}
		if got := j.phase(); got != drainstate.PhaseDraining {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseDraining)
		}

		// A recycled owner is a new generation, and its predecessor's
		// acknowledgement cannot carry into it.
		gen2, _, err := c.RegisterOwner(drainTestInstance, "child-1", "alpha", "boot-child-2")
		if err != nil {
			t.Fatalf("RegisterOwner of the recycled owner: %v", err)
		}
		if gen2 <= gen {
			t.Fatalf("generation went from %d to %d, want an advance", gen, gen2)
		}
		if _, err := c.AcknowledgeOwner(drainTestInstance, sealed); !errors.Is(err, ErrDrainIgnored) {
			t.Fatalf("acknowledgement after recycling returned %v, want ErrDrainIgnored", err)
		}
		st = c.Status()
		if len(st.Blockers) != 1 || !st.Blockers[0].Installing {
			t.Fatalf("Blockers = %+v after recycling, want one installing owner", st.Blockers)
		}
		if st.Blockers[0].Generation != gen2 {
			t.Fatalf("blocker generation = %d, want %d", st.Blockers[0].Generation, gen2)
		}
		// The record's phase is not a verdict about safety, and a recycled owner
		// is what a reader sees in the blockers.
		if got := j.phase(); got != drainstate.PhaseDraining {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseDraining)
		}
	})

	t.Run("a transfer invalidates an empty acknowledgement", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		parentGen := registerSealed(t, c, start.OperationID, "child-parent", "boot-parent")
		destGen := registerSealed(t, c, start.OperationID, "child-dest", "boot-dest")
		// Both owners are discovered and have installed their gates, so the
		// operation is draining before the continuation is admitted.
		if st := sealOwners(t, c, drainTestInstance); st.Phase != contract.DrainPhaseDraining {
			t.Fatalf("Phase = %q once the sealed owner set is declared complete, want %q", st.Phase, contract.DrainPhaseDraining)
		}

		// The destination reported empty: nothing running, nothing waiting.
		st := c.Status()
		if len(st.Blockers) != 0 {
			t.Fatalf("Blockers = %+v before the transfer, want none", st.Blockers)
		}

		// The continuation crosses owners, so the parent takes a transfer
		// reservation before dispatch, and the destination's empty
		// acknowledgement is void in the same serialized step.
		res, _, err := c.ReserveTransfer(drainTestInstance, "child-parent", "child-dest")
		if err != nil {
			t.Fatalf("ReserveTransfer: %v", err)
		}
		if res.ID == "" {
			t.Fatal("ReserveTransfer returned no reservation id")
		}
		if res.Generation != destGen {
			t.Fatalf("reservation generation = %d, want the destination's %d", res.Generation, destGen)
		}
		st = c.Status()
		if len(st.Blockers) != 1 {
			t.Fatalf("Blockers = %+v after the transfer, want the destination and its reservation", st.Blockers)
		}
		var dest contract.DrainBlocker
		for _, b := range st.Blockers {
			if b.Owner == "child-dest" {
				dest = b
			}
		}
		if dest.Owner == "" {
			t.Fatalf("Blockers = %+v name no destination", st.Blockers)
		}
		if dest.Generation != destGen || dest.Running != 0 || dest.Installing {
			t.Fatalf("destination blocker = %+v, want generation %d, nothing running, not installing", dest, destGen)
		}
		if dest.Waiting != 1 {
			t.Fatalf("destination waiting = %d, want the transferred continuation counted", dest.Waiting)
		}

		// The stale empty acknowledgement cannot permit activation.
		if _, err := c.TryActivate(drainTestInstance, start.OperationID, "pair-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("TryActivate during a transfer returned %v, want ErrDrainNotReady", err)
		}
		if got := j.phase(); got != drainstate.PhaseDraining {
			t.Fatalf("journal phase = %q during a transfer, want %q", got, drainstate.PhaseDraining)
		}

		// The parent releases the reservation once the destination has the work.
		if _, err := c.CompleteReservation(drainTestInstance, res.ID); err != nil {
			t.Fatalf("CompleteReservation: %v", err)
		}
		// Completion is idempotent: a lost response is retried, not refused.
		if _, err := c.CompleteReservation(drainTestInstance, res.ID); err != nil {
			t.Fatalf("repeated CompleteReservation: %v", err)
		}
		// The destination registers the work and reports it closed again.
		if _, err := c.AcknowledgeOwner(drainTestInstance, drainOwnerAck{
			DrainID:    start.OperationID,
			Owner:      "child-dest",
			Generation: destGen,
			Process:    "boot-dest",
			Gate:       drainGateSealed,
		}); err != nil {
			t.Fatalf("AcknowledgeOwner after the transfer: %v", err)
		}
		if _, err := c.TryActivate(drainTestInstance, start.OperationID, "pair-1"); err != nil {
			t.Fatalf("TryActivate with every owner sealed and no reservation: %v", err)
		}
		if got := j.phase(); got != drainstate.PhaseActivating {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseActivating)
		}
		t.Logf("parent generation %d, destination generation %d", parentGen, destGen)
	})

	t.Run("cancel and activate yield exactly one committed outcome", func(t *testing.T) {
		// The two mutations race from a shared barrier: no sleeps, and the
		// winner is whichever the coordinator serialized first.
		for round := 0; round < 8; round++ {
			j := newDrainTestJournal(drainTestInstance)
			c := newTestDrainCoordinator(t, j)
			start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
			if err != nil {
				t.Fatalf("round %d: Start: %v", round, err)
			}
			registerSealed(t, c, start.OperationID, "child-1", "boot-child-1")
			// The complete owner set has installed its gate: the operation is
			// draining, and the race is between the two transitions past it.
			sealOwners(t, c, drainTestInstance)

			type outcome struct {
				name string
				err  error
			}
			barrier := make(chan struct{})
			results := make(chan outcome, 2)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-barrier
				_, err := c.Withdraw(drainTestInstance, start.OperationID)
				results <- outcome{"withdraw", err}
			}()
			go func() {
				defer wg.Done()
				<-barrier
				_, err := c.TryActivate(drainTestInstance, start.OperationID, "pair-1")
				results <- outcome{"activate", err}
			}()
			close(barrier)
			wg.Wait()
			close(results)

			var committed []string
			refused := map[string]error{}
			for res := range results {
				if res.err == nil {
					committed = append(committed, res.name)
					continue
				}
				switch {
				case errors.Is(res.err, ErrDrainActivating),
					errors.Is(res.err, ErrDrainWithdrawing),
					errors.Is(res.err, ErrDrainNotReady),
					errors.Is(res.err, ErrDrainGone):
					refused[res.name] = res.err
				default:
					t.Fatalf("round %d: %s returned %v, want a typed refusal", round, res.name, res.err)
				}
			}
			if len(committed) != 1 {
				t.Fatalf("round %d: %v committed, want exactly one of withdraw and activate", round, committed)
			}
			// Exactly one transition past draining reached the journal.
			if got := j.writes(); got != 3 {
				t.Fatalf("round %d: journal writes = %d, want 3 (start, draining, one outcome)", round, got)
			}
			switch committed[0] {
			case "withdraw":
				if got := j.phase(); got != drainstate.PhaseWithdrawing {
					t.Fatalf("round %d: journal phase = %q after a committed withdrawal, want %q", round, got, drainstate.PhaseWithdrawing)
				}
				// Cancellation committed first, so activation must be refused
				// because the withdrawal is in flight.
				if !errors.Is(refused["activate"], ErrDrainWithdrawing) {
					t.Fatalf("round %d: activation during a withdrawal returned %v, want ErrDrainWithdrawing", round, refused["activate"])
				}
			case "activate":
				if got := j.phase(); got != drainstate.PhaseActivating {
					t.Fatalf("round %d: journal phase = %q after a committed activation, want %q", round, got, drainstate.PhaseActivating)
				}
				// Activation committed first: cancellation reports that
				// activation is under way rather than claiming a withdrawal.
				if !errors.Is(refused["withdraw"], ErrDrainActivating) {
					t.Fatalf("round %d: cancellation after activation returned %v, want ErrDrainActivating", round, refused["withdraw"])
				}
			}
		}
	})

	t.Run("a failed write is never an acknowledgement", func(t *testing.T) {
		// failTransition drives one transition against a journal that refuses the
		// write, and holds it to the two rules that make a failed transition safe:
		// the mutation is refused, and the coordinator reports nothing it could
		// not commit.
		failTransition := func(t *testing.T, j *drainTestJournal, mutate func() (contract.DrainStatus, error)) {
			t.Helper()
			committed := j.phase()
			j.failNextWrite()
			status, err := mutate()
			if !errors.Is(err, ErrDrainCommit) {
				t.Fatalf("mutation returned %v, want ErrDrainCommit", err)
			}
			if got := j.phase(); got != committed {
				t.Fatalf("journal phase = %q after a refused write, want the committed %q", got, committed)
			}
			if got := string(status.Phase); got != committed {
				t.Fatalf("status reports phase %q after a refused write, want the committed %q", got, committed)
			}
			j.allowWrites()
		}

		t.Run("start", func(t *testing.T) {
			j := newDrainTestJournal(drainTestInstance)
			c := newTestDrainCoordinator(t, j)
			failTransition(t, j, func() (contract.DrainStatus, error) {
				return c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
			})
			st, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
			if err != nil {
				t.Fatalf("Start after a refused write: %v", err)
			}
			if st.Phase != contract.DrainPhaseInstalling {
				t.Fatalf("Phase = %q, want %q", st.Phase, contract.DrainPhaseInstalling)
			}
			if got := j.phase(); got != drainstate.PhaseInstalling {
				t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseInstalling)
			}
		})

		t.Run("draining", func(t *testing.T) {
			j := newDrainTestJournal(drainTestInstance)
			c := newTestDrainCoordinator(t, j)
			start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			gen, _, err := c.RegisterOwner(drainTestInstance, "child-1", "alpha", "boot-child-1")
			if err != nil {
				t.Fatalf("RegisterOwner: %v", err)
			}
			ack := drainOwnerAck{
				DrainID:    start.OperationID,
				Owner:      "child-1",
				Generation: gen,
				Process:    "boot-child-1",
				Gate:       drainGateSealed,
			}
			// The owner set is complete and this owner is the whole of it.
			sealOwners(t, c, drainTestInstance)
			failTransition(t, j, func() (contract.DrainStatus, error) {
				return c.AcknowledgeOwner(drainTestInstance, ack)
			})
			// The acknowledgement itself is a fact about the owner, not a
			// transition: a retry of the same acknowledgement commits the phase.
			if _, err := c.AcknowledgeOwner(drainTestInstance, ack); err != nil {
				t.Fatalf("AcknowledgeOwner after a refused write: %v", err)
			}
			if got := j.phase(); got != drainstate.PhaseDraining {
				t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseDraining)
			}
		})

		t.Run("withdrawing", func(t *testing.T) {
			j := newDrainTestJournal(drainTestInstance)
			c := newTestDrainCoordinator(t, j)
			start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			registerSealed(t, c, start.OperationID, "child-1", "boot-child-1")
			failTransition(t, j, func() (contract.DrainStatus, error) {
				return c.Withdraw(drainTestInstance, start.OperationID)
			})
			st, err := c.Withdraw(drainTestInstance, start.OperationID)
			if err != nil {
				t.Fatalf("Withdraw after a refused write: %v", err)
			}
			if st.Phase != contract.DrainPhaseWithdrawing {
				t.Fatalf("Phase = %q, want %q: the sealed owner has not thawed", st.Phase, contract.DrainPhaseWithdrawing)
			}
			if got := j.phase(); got != drainstate.PhaseWithdrawing {
				t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseWithdrawing)
			}
		})

		t.Run("withdrawn", func(t *testing.T) {
			j := newDrainTestJournal(drainTestInstance)
			c := newTestDrainCoordinator(t, j)
			start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			gen := registerSealed(t, c, start.OperationID, "child-1", "boot-child-1")
			if _, err := c.Withdraw(drainTestInstance, start.OperationID); err != nil {
				t.Fatalf("Withdraw: %v", err)
			}
			thawed := drainOwnerAck{
				DrainID:    start.OperationID,
				Owner:      "child-1",
				Generation: gen,
				Process:    "boot-child-1",
				Gate:       drainGateThawed,
			}
			failTransition(t, j, func() (contract.DrainStatus, error) {
				return c.AcknowledgeOwner(drainTestInstance, thawed)
			})
			st, err := c.AcknowledgeOwner(drainTestInstance, thawed)
			if err != nil {
				t.Fatalf("thaw acknowledgement after a refused write: %v", err)
			}
			if st.Phase != contract.DrainPhaseWithdrawn {
				t.Fatalf("Phase = %q once every owner thawed, want %q", st.Phase, contract.DrainPhaseWithdrawn)
			}
			if got := j.phase(); got != drainstate.PhaseWithdrawn {
				t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseWithdrawn)
			}
		})

		t.Run("activating", func(t *testing.T) {
			j := newDrainTestJournal(drainTestInstance)
			c := newTestDrainCoordinator(t, j)
			start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			registerSealed(t, c, start.OperationID, "child-1", "boot-child-1")
			sealOwners(t, c, drainTestInstance)
			failTransition(t, j, func() (contract.DrainStatus, error) {
				return c.TryActivate(drainTestInstance, start.OperationID, "pair-1")
			})
			if _, err := c.TryActivate(drainTestInstance, start.OperationID, "pair-1"); err != nil {
				t.Fatalf("TryActivate after a refused write: %v", err)
			}
			if got := j.phase(); got != drainstate.PhaseActivating {
				t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseActivating)
			}
		})
	})

	t.Run("activation waits for an unresolved thaw and for the exact target", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		gen := registerSealed(t, c, start.OperationID, "child-1", "boot-child-1")
		if _, err := c.Withdraw(drainTestInstance, start.OperationID); err != nil {
			t.Fatalf("Withdraw: %v", err)
		}
		// A withdrawal that has not been acknowledged everywhere is visible as
		// itself, and activation cannot start under it.
		st := c.Status()
		if st.Phase != contract.DrainPhaseWithdrawing {
			t.Fatalf("Phase = %q, want %q", st.Phase, contract.DrainPhaseWithdrawing)
		}
		if len(st.Blockers) != 1 {
			t.Fatalf("Blockers = %+v, want the owner that has not thawed", st.Blockers)
		}
		if _, err := c.TryActivate(drainTestInstance, start.OperationID, "pair-1"); !errors.Is(err, ErrDrainWithdrawing) {
			t.Fatalf("TryActivate during a withdrawal returned %v, want ErrDrainWithdrawing", err)
		}
		// Withdrawal is idempotent: a repeat reports the state the first one
		// reached rather than a second withdrawal.
		again, err := c.Withdraw(drainTestInstance, start.OperationID)
		if err != nil {
			t.Fatalf("repeated Withdraw: %v", err)
		}
		if again.Phase != contract.DrainPhaseWithdrawing {
			t.Fatalf("Phase = %q on a repeated withdrawal, want %q", again.Phase, contract.DrainPhaseWithdrawing)
		}

		// A fresh operation for another target is the only way forward, and it
		// can only activate its own target.
		next, err := c.Start(drainTestInstance, drainTestPair("pair-2"), drainRunningPair, j.revision())
		if err != nil {
			t.Fatalf("Start of a different target after withdrawal: %v", err)
		}
		// The owners that were live for the withdrawn operation are still live,
		// and each enters the new one: an owner that never answers for it holds
		// activation rather than being assumed safe.
		if _, err := c.AcknowledgeOwner(drainTestInstance, drainOwnerAck{
			DrainID:    next.OperationID,
			Owner:      "child-1",
			Generation: gen,
			Process:    "boot-child-1",
			Gate:       drainGateSealed,
		}); err != nil {
			t.Fatalf("AcknowledgeOwner of the surviving owner: %v", err)
		}
		registerSealed(t, c, next.OperationID, "child-2", "boot-child-2")
		// Both owners of the new operation are known and installed its gate, so
		// the target check is what the next activation is refused by.
		sealOwners(t, c, drainTestInstance)
		if _, err := c.TryActivate(drainTestInstance, next.OperationID, "pair-1"); !errors.Is(err, ErrDrainStale) {
			t.Fatalf("TryActivate of another target returned %v, want ErrDrainStale", err)
		}
		if got := j.phase(); got != drainstate.PhaseDraining {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseDraining)
		}
		if _, err := c.TryActivate(drainTestInstance, next.OperationID, "pair-2"); err != nil {
			t.Fatalf("TryActivate of the recorded target: %v", err)
		}
		if got := j.record().Target.ID; got != "pair-2" {
			t.Fatalf("journal target = %q, want pair-2", got)
		}
	})

	t.Run("a restarted process rebuilds the intent and its membership", func(t *testing.T) {
		// The withdrawn operation, seen by the process that comes after it.
		j := newDrainTestJournal(drainTestInstance)
		c1 := newTestDrainCoordinator(t, j)
		start, err := c1.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if _, err := c1.Withdraw(drainTestInstance, start.OperationID); err != nil {
			t.Fatalf("Withdraw: %v", err)
		}
		revision := j.revision()

		c2, err := newDrainCoordinator(drainCoordinatorConfig{
			Journal:    j,
			InstanceID: drainTestInstance,
			BootID:     "boot-2",
			Now:        func() time.Time { return time.Unix(1700000100, 0).UTC() },
			NewID:      drainTestIDs(),
		})
		if err != nil {
			t.Fatalf("newDrainCoordinator after a restart: %v", err)
		}
		st := c2.Status()
		if st.OperationID != start.OperationID || st.Phase != contract.DrainPhaseWithdrawn || st.Revision != revision {
			t.Fatalf("restored status = %+v, want %q at revision %d in %q", st, start.OperationID, revision, contract.DrainPhaseWithdrawn)
		}
		if st.Target == nil || st.Target.ID != "pair-1" {
			t.Fatalf("restored target = %+v, want pair-1", st.Target)
		}
		// A request from the new process links to the outcome it retries, and a
		// different build is the other way to leave the suppression behind.
		if _, err := c2.Start(drainTestInstance, drainTestPair("pair-2"), drainRunningPair, revision); err != nil {
			t.Fatalf("Start after a restart: %v", err)
		}
		if got := j.record().PredecessorID; got != start.OperationID {
			t.Fatalf("PredecessorID = %q, want %q", got, start.OperationID)
		}
		if got := j.record().SourceBootID; got != "boot-2" {
			t.Fatalf("SourceBootID = %q, want the process generation that now owns it", got)
		}
		if got := j.record().SuppressedTarget; got != "" {
			t.Fatalf("SuppressedTarget = %q under a fresh explicit request, want empty", got)
		}

		// Membership is rebuilt by registration, not restored from the journal:
		// a retained drain is never safe because nobody said otherwise.
		live := newDrainTestJournal(drainTestInstance)
		c3 := newTestDrainCoordinator(t, live)
		liveStart, err := c3.Start(drainTestInstance, drainTestPair("pair-9"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		c4, err := newDrainCoordinator(drainCoordinatorConfig{
			Journal:    live,
			InstanceID: drainTestInstance,
			BootID:     "boot-4",
			Now:        func() time.Time { return time.Unix(1700000200, 0).UTC() },
			NewID:      drainTestIDs(),
		})
		if err != nil {
			t.Fatalf("newDrainCoordinator after a restart: %v", err)
		}
		if got := c4.Status().Phase; got != contract.DrainPhaseInstalling {
			t.Fatalf("Phase = %q after a restart, want %q", got, contract.DrainPhaseInstalling)
		}
		gen, _, err := c4.RegisterOwner(drainTestInstance, "child-1", "alpha", "boot-child-3")
		if err != nil {
			t.Fatalf("RegisterOwner: %v", err)
		}
		// An owner registered after the restart holds activation until it seals.
		if _, err := c4.TryActivate(drainTestInstance, liveStart.OperationID, "pair-9"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("TryActivate before the owner sealed returned %v, want ErrDrainNotReady", err)
		}
		if _, err := c4.AcknowledgeOwner(drainTestInstance, drainOwnerAck{
			DrainID:    liveStart.OperationID,
			Owner:      "child-1",
			Generation: gen,
			Process:    "boot-child-3",
			Gate:       drainGateSealed,
		}); err != nil {
			t.Fatalf("AcknowledgeOwner: %v", err)
		}
		// Discovery is complete: the one owner the restarted daemon found is the
		// whole owner set, and it has installed its gate.
		sealOwners(t, c4, drainTestInstance)
		if _, err := c4.TryActivate(drainTestInstance, liveStart.OperationID, "pair-9"); err != nil {
			t.Fatalf("TryActivate once the owner sealed: %v", err)
		}
		if got := live.phase(); got != drainstate.PhaseActivating {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseActivating)
		}
	})

	t.Run("the coordinator drives the durable store", func(t *testing.T) {
		dir := t.TempDir()
		store := drainstate.New(dir, drainTestInstance)
		c, err := newDrainCoordinator(drainCoordinatorConfig{
			Journal:    store,
			InstanceID: drainTestInstance,
			BootID:     "boot-1",
			Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
			NewID:      drainTestIDs(),
		})
		if err != nil {
			t.Fatalf("newDrainCoordinator: %v", err)
		}
		start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		if start.OperationID == "" {
			t.Fatal("Start returned no operation id")
		}
		// A second process reading the same instance sees what was committed.
		restored, err := drainstate.New(dir, drainTestInstance).Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if restored.RequestID != start.OperationID {
			t.Fatalf("stored request = %q, want %q", restored.RequestID, start.OperationID)
		}
		if restored.Phase != drainstate.PhaseInstalling {
			t.Fatalf("stored phase = %q, want %q", restored.Phase, drainstate.PhaseInstalling)
		}
		if restored.Target.ID != "pair-1" {
			t.Fatalf("stored target = %q, want pair-1", restored.Target.ID)
		}
	})

	t.Run("an indeterminate write is reconciled instead of wedging the coordinator", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		gen := registerSealed(t, c, start.OperationID, "child-1", "boot-child-1")
		sealOwners(t, c, drainTestInstance)

		// The withdrawal's rename lands and the directory sync fails: the record is
		// installed at the next revision with the new phase, and the write is
		// reported as indeterminate.
		beforeWithdrawal := j.revision()
		j.failIndeterminateNextWrite()
		st, err := c.Withdraw(drainTestInstance, start.OperationID)
		if err != nil {
			t.Fatalf("Withdraw over an indeterminate write: %v", err)
		}
		// The coordinator reconciled: it reports the phase and the revision the
		// journal holds, not the ones it remembered.
		if st.Phase != contract.DrainPhaseWithdrawing {
			t.Fatalf("Phase = %q, want the committed %q", st.Phase, contract.DrainPhaseWithdrawing)
		}
		if got, want := st.Revision, beforeWithdrawal+1; got != want || got != j.revision() {
			t.Fatalf("status revision = %d, want the installed %d (journal at %d)", got, want, j.revision())
		}
		// The transition's in-memory effects ran: the committed withdrawal thawed the
		// owner, rather than the stale record leaving it sealed.
		blockers := drainBlockers(st)
		if b, ok := blockers["child-1"]; !ok || !strings.Contains(b.Detail, "withdraw") {
			t.Fatalf("blockers after the reconciled withdrawal = %+v, want the owner thawing", blockers)
		}

		// The retried withdrawal proceeds rather than being refused as stale, which is
		// the state a coordinator left on its old revision would be stuck in.
		again, err := c.Withdraw(drainTestInstance, start.OperationID)
		if err != nil {
			t.Fatalf("retried Withdraw after a reconciled commit: %v", err)
		}
		if again.Phase != contract.DrainPhaseWithdrawing {
			t.Fatalf("Phase = %q on a retried withdrawal, want %q", again.Phase, contract.DrainPhaseWithdrawing)
		}

		// Every later mutation compares against the adopted revision, so the thaw that
		// settles the withdrawal can still be committed.
		if _, err := c.AcknowledgeOwner(drainTestInstance, drainOwnerAck{
			DrainID:    start.OperationID,
			Owner:      "child-1",
			Generation: gen,
			Process:    "boot-child-1",
			Gate:       drainGateThawed,
		}); err != nil {
			t.Fatalf("thaw acknowledgement after a reconciled commit: %v", err)
		}
		if got := j.phase(); got != drainstate.PhaseWithdrawn {
			t.Fatalf("journal phase = %q after the thaw, want %q", got, drainstate.PhaseWithdrawn)
		}
	})

	t.Run("activation refuses an owner set nobody sealed", func(t *testing.T) {
		// A restarted daemon: the intent survives, the membership does not. A request
		// already draining is resumed with no owner registered at all.
		j := newDrainTestJournal(drainTestInstance)
		c1 := newTestDrainCoordinator(t, j)
		start, err := c1.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		registerSealed(t, c1, start.OperationID, "child-1", "boot-child-1")
		sealOwners(t, c1, drainTestInstance)
		if got := j.phase(); got != drainstate.PhaseDraining {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseDraining)
		}

		c2, err := newDrainCoordinator(drainCoordinatorConfig{
			Journal:    j,
			InstanceID: drainTestInstance,
			BootID:     "boot-2",
			Now:        func() time.Time { return time.Unix(1700000100, 0).UTC() },
			NewID:      drainTestIDs(),
		})
		if err != nil {
			t.Fatalf("newDrainCoordinator after a restart: %v", err)
		}
		// Discovery has not run. An empty owner set is not an empty world, so an
		// activation here would tear down work nobody has looked for yet.
		if _, err := c2.TryActivate(drainTestInstance, start.OperationID, "pair-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation with an unsealed, empty owner set = %v, want ErrDrainNotReady", err)
		}
		if got := j.phase(); got != drainstate.PhaseDraining {
			t.Fatalf("journal phase = %q after a refused activation, want %q", got, drainstate.PhaseDraining)
		}
		// The explicit call says the empty set is the whole set, and then it may go.
		if st := sealOwners(t, c2, drainTestInstance); st.Phase != contract.DrainPhaseDraining {
			t.Fatalf("Phase = %q once the empty owner set was sealed, want %q", st.Phase, contract.DrainPhaseDraining)
		}
		if _, err := c2.TryActivate(drainTestInstance, start.OperationID, "pair-1"); err != nil {
			t.Fatalf("activation once the empty owner set was sealed: %v", err)
		}
		if got := j.phase(); got != drainstate.PhaseActivating {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseActivating)
		}

		// A set that grew is not the set that was sealed: an owner discovered after the
		// seal clears it, and the decision waits for discovery again.
		grown := newDrainTestJournal(drainTestInstance)
		c3 := newTestDrainCoordinator(t, grown)
		grownStart, err := c3.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		sealOwners(t, c3, drainTestInstance)
		if _, _, err := c3.RegisterOwner(drainTestInstance, "child-late", "late", "boot-late"); err != nil {
			t.Fatalf("RegisterOwner after the seal: %v", err)
		}
		if _, err := c3.TryActivate(drainTestInstance, grownStart.OperationID, "pair-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation after an owner joined a sealed set = %v, want ErrDrainNotReady", err)
		}
	})

	t.Run("a root reservation invalidates an owner's earlier sealed acknowledgement", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		start, err := c.Start(drainTestInstance, drainTestPair("pair-1"), drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		gen := registerSealed(t, c, start.OperationID, "child-1", "boot-child-1")
		sealOwners(t, c, drainTestInstance)

		// The owner reported itself sealed and empty; the bridge then admits one
		// operation aimed at it, which is work this owner does not have yet.
		res, st, err := c.ReserveRoot(drainTestInstance, "child-1")
		if err != nil {
			t.Fatalf("ReserveRoot: %v", err)
		}
		b, ok := drainBlockers(st)["child-1"]
		if !ok || b.Waiting != 1 || b.Installing {
			t.Fatalf("owner after a root reservation = %+v (present %v), want it waiting for the work", b, ok)
		}
		// The reservation completes because the work reached the owner. That is not a
		// fresh report: the acknowledgement it gave before the reservation is stale, and
		// completing the reservation must not resurrect it.
		if _, err := c.CompleteReservation(drainTestInstance, res.ID); err != nil {
			t.Fatalf("CompleteReservation: %v", err)
		}
		if _, err := c.TryActivate(drainTestInstance, start.OperationID, "pair-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation after a completed root reservation = %v, want ErrDrainNotReady", err)
		}
		// Its next report, after registering the work, re-seals it.
		if _, err := c.AcknowledgeOwner(drainTestInstance, drainOwnerAck{
			DrainID:    start.OperationID,
			Owner:      "child-1",
			Generation: gen,
			Process:    "boot-child-1",
			Gate:       drainGateSealed,
		}); err != nil {
			t.Fatalf("AcknowledgeOwner after registering the work: %v", err)
		}
		if _, err := c.TryActivate(drainTestInstance, start.OperationID, "pair-1"); err != nil {
			t.Fatalf("activation after the fresh sealed acknowledgement: %v", err)
		}
	})

	t.Run("a request records the whole target pair and the pair it replaces", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		target := drainTestPair("pair-1")
		st, err := c.Start(drainTestInstance, target, drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		rec := j.record()
		if rec.Target != target {
			t.Fatalf("recorded target = %+v, want the requested %+v", rec.Target, target)
		}
		// A readiness report checks the bytes that are running against the digests the
		// operation recorded, so an identity on its own can never confirm an activation.
		if rec.Target.Digest == "" || rec.Target.HostDigest == "" {
			t.Fatalf("recorded target carries no executable digests: %+v", rec.Target)
		}
		if rec.Previous != drainRunningPair {
			t.Fatalf("recorded previous = %+v, want the pair an operator recovers to %+v", rec.Previous, drainRunningPair)
		}
		if st.Target == nil || st.Target.Version != target.Version {
			t.Fatalf("status target = %+v, want the recorded pair's version %q", st.Target, target.Version)
		}
		// A request that names no pair is not a request.
		if _, err := c.Start(drainTestInstance, drainstate.Pair{Version: "v-2"}, drainRunningPair, st.Revision); err == nil {
			t.Fatal("Start accepted a target with no pair identity")
		}
	})

	t.Run("a mutation from another instance is refused", func(t *testing.T) {
		j := newDrainTestJournal(drainTestInstance)
		c := newTestDrainCoordinator(t, j)
		if _, err := c.Start("inst-B", drainTestPair("pair-1"), drainRunningPair, 0); !errors.Is(err, ErrDrainForeignInstance) {
			t.Fatalf("Start for another instance returned %v, want ErrDrainForeignInstance", err)
		}
		if _, _, err := c.RegisterOwner("inst-B", "child-1", "alpha", "boot-child-1"); !errors.Is(err, ErrDrainForeignInstance) {
			t.Fatalf("RegisterOwner for another instance returned %v, want ErrDrainForeignInstance", err)
		}
		if got := j.writes(); got != 0 {
			t.Fatalf("journal writes = %d, want 0", got)
		}
	})
}

// newChangedTargetCoordinator builds a coordinator whose target verification
// passes until replace is called, so a test can hold an operation without
// staging anything: the coordinator's only question about a target is whether it
// still verifies, and this fixture is that answer.
func newChangedTargetCoordinator(t *testing.T) (c *drainCoordinator, j *drainTestJournal, target drainstate.Pair, replace func()) {
	t.Helper()
	j = newDrainTestJournal(drainTestInstance)
	var mu sync.Mutex
	changed := false
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:    j,
		InstanceID: drainTestInstance,
		BootID:     "boot-1",
		Now:        func() time.Time { return time.Unix(1700000000, 0).UTC() },
		NewID:      drainTestIDs(),
		VerifyTarget: func(drainstate.Pair) error {
			mu.Lock()
			defer mu.Unlock()
			if changed {
				return fmt.Errorf("%w: the build was replaced", drainstate.ErrTargetChanged)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("newDrainCoordinator: %v", err)
	}
	return c, j, drainTestPair("pair-1"), func() {
		mu.Lock()
		changed = true
		mu.Unlock()
	}
}

// heldOperation starts one operation, seals the owner set around a sealed owner,
// and holds it at target_changed the way a build that changed under a waiting
// drain does. It returns the owner generation its one owner was registered at, so
// a caller can answer for it.
func heldOperation(t *testing.T) (c *drainCoordinator, j *drainTestJournal, target drainstate.Pair, held contract.DrainStatus, generation uint64) {
	t.Helper()
	c, j, target, replace := newChangedTargetCoordinator(t)
	start, err := c.Start(drainTestInstance, target, drainRunningPair, 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	generation = registerSealed(t, c, start.OperationID, "owner-1", "boot-1/e1")
	sealOwners(t, c, drainTestInstance)
	replace()
	held, err = c.ObserveTarget(drainTestInstance)
	if !errors.Is(err, ErrDrainTargetChanged) {
		t.Fatalf("observing a waiting operation over a changed target = %v, want ErrDrainTargetChanged", err)
	}
	return c, j, target, held, generation
}

// TestDrainHoldsAChangedTarget is the design's target-change rule on the
// coordinator alone: a waiting operation whose build changed moves to
// target_changed, holds there, keeps the pair it recorded, and waits for a
// withdrawal or a fresh explicit request instead of retargeting
// (docs/daemon/durable-restart-drain.md, "Durability and failed activation").
func TestDrainHoldsAChangedTarget(t *testing.T) {
	t.Run("a waiting operation is held, not retargeted", func(t *testing.T) {
		c, j, target, held, _ := heldOperation(t)

		if held.Phase != contract.DrainPhaseTargetChanged {
			t.Fatalf("phase after a changed target = %q, want %q", held.Phase, contract.DrainPhaseTargetChanged)
		}
		if got := j.phase(); got != drainstate.PhaseTargetChanged {
			t.Fatalf("journal phase = %q, want %q", got, drainstate.PhaseTargetChanged)
		}
		if held.Target == nil || held.Target.ID != target.ID {
			t.Fatalf("the hold reports target %+v, want the recorded pair %s: it must not retarget",
				held.Target, target.ID)
		}
		if got := j.record().Target; got != target {
			t.Fatalf("the held record's target = %+v, want the recorded pair %+v", got, target)
		}
		// Admission stays closed for the hold: it is not a settled operation.
		if !unsettledDrainPhase(held.Phase) {
			t.Fatalf("admission reopens at phase %q, want a phase that still holds it closed", held.Phase)
		}
		// The record says why it holds and what an operator does next, so the
		// reason survives a process that never got to report it.
		rec := j.record()
		if !strings.Contains(rec.Error, drainTargetChangedReason) {
			t.Fatalf("the held record reads %q, want it to name the change (%q)", rec.Error, drainTargetChangedReason)
		}
		if !strings.Contains(rec.Error, drainTargetChangedAction) {
			t.Fatalf("the held record reads %q, want it to name the next step (%q)", rec.Error, drainTargetChangedAction)
		}

		// It holds: further observation commits nothing and changes nothing, and
		// activation is refused rather than taken for the pair on disk.
		writes := j.writes()
		again, err := c.ObserveTarget(drainTestInstance)
		if err != nil {
			t.Fatalf("observing a held operation: %v", err)
		}
		if again.Phase != contract.DrainPhaseTargetChanged || again.Revision != held.Revision {
			t.Fatalf("a second observation reported %q at revision %d, want the held %q at %d",
				again.Phase, again.Revision, contract.DrainPhaseTargetChanged, held.Revision)
		}
		if got := j.writes(); got != writes {
			t.Fatalf("journal writes = %d after observing a held operation, want %d", got, writes)
		}
		if _, err := c.TryActivate(drainTestInstance, held.OperationID, target.ID); !errors.Is(err, ErrDrainGone) {
			t.Fatalf("activation of a held operation = %v, want ErrDrainGone", err)
		}
	})

	t.Run("a fresh explicit request replaces the hold", func(t *testing.T) {
		c, j, target, held, _ := heldOperation(t)

		fresh, err := c.Start(drainTestInstance, target, drainRunningPair, held.Revision)
		if err != nil {
			t.Fatalf("a fresh request after a hold was refused: %v", err)
		}
		if fresh.OperationID == held.OperationID {
			t.Fatalf("the fresh request reused the held operation's identity %q", held.OperationID)
		}
		if fresh.Phase != contract.DrainPhaseInstalling {
			t.Fatalf("the fresh operation's phase = %q, want %q", fresh.Phase, contract.DrainPhaseInstalling)
		}
		rec := j.record()
		if rec.PredecessorID != held.OperationID {
			t.Fatalf("the fresh request records predecessor %q, want the held %q", rec.PredecessorID, held.OperationID)
		}
		// The same pair, asked for again: a new operation, never a retarget.
		if rec.Target != target {
			t.Fatalf("the fresh request records target %+v, want the requested %+v", rec.Target, target)
		}
	})

	t.Run("withdrawal settles the hold", func(t *testing.T) {
		c, j, target, held, generation := heldOperation(t)

		// The withdrawal is committed before anything is asked of an owner, and
		// it thaws this one: the hold settles like any other operation, once the
		// last owner answers for its gate.
		withdrawing, err := c.Withdraw(drainTestInstance, held.OperationID)
		if err != nil {
			t.Fatalf("withdrawing a held operation: %v", err)
		}
		if withdrawing.Phase != contract.DrainPhaseWithdrawing {
			t.Fatalf("phase after committing the withdrawal = %q, want %q", withdrawing.Phase, contract.DrainPhaseWithdrawing)
		}
		withdrawn, err := c.AcknowledgeOwner(drainTestInstance, drainOwnerAck{
			DrainID:    held.OperationID,
			Owner:      "owner-1",
			Generation: generation,
			Process:    "boot-1/e1",
			Gate:       drainGateThawed,
		})
		if err != nil {
			t.Fatalf("AcknowledgeOwner after the withdrawal: %v", err)
		}
		if withdrawn.Phase != contract.DrainPhaseWithdrawn {
			t.Fatalf("phase after the thaw = %q, want %q", withdrawn.Phase, contract.DrainPhaseWithdrawn)
		}
		if got := j.record().SuppressedTarget; got != target.ID {
			t.Fatalf("SuppressedTarget = %q, want the held target %q", got, target.ID)
		}
		if unsettledDrainPhase(withdrawn.Phase) {
			t.Fatalf("admission is still closed at %q after the hold was withdrawn", withdrawn.Phase)
		}
	})

	t.Run("a committed activation is left alone", func(t *testing.T) {
		c, j, target, replace := newChangedTargetCoordinator(t)
		start, err := c.Start(drainTestInstance, target, drainRunningPair, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		registerSealed(t, c, start.OperationID, "owner-1", "boot-1/e1")
		sealOwners(t, c, drainTestInstance)
		if _, err := c.TryActivate(drainTestInstance, start.OperationID, target.ID); err != nil {
			t.Fatalf("activation of a verified target: %v", err)
		}
		// Once activation has committed, a build that changes no longer holds
		// anything: the decision is taken, and a hold here would rewrite it.
		replace()
		writes := j.writes()
		st, err := c.ObserveTarget(drainTestInstance)
		if err != nil {
			t.Fatalf("observing a committed activation: %v", err)
		}
		if st.Phase != contract.DrainPhaseActivating {
			t.Fatalf("phase after observing a committed activation = %q, want %q", st.Phase, contract.DrainPhaseActivating)
		}
		if got := j.writes(); got != writes {
			t.Fatalf("journal writes = %d after observing a committed activation, want %d", got, writes)
		}
	})
}

// stageTestPair publishes one verified pair of executable scripts into stateDir
// and returns it with the build directory it was staged from. The scripts answer
// --version, which is all a staging probe asks of them.
func stageTestPair(t *testing.T, stateDir, flavour string) (drainstate.Target, string) {
	t.Helper()
	build := filepath.Join(t.TempDir(), "build-"+flavour)
	if err := os.MkdirAll(build, 0o700); err != nil {
		t.Fatalf("create the %s build directory: %v", flavour, err)
	}
	for _, name := range []string{drainstate.ArtifactMarshal, drainstate.ArtifactWebbridge} {
		path := filepath.Join(build, name)
		body := "#!/bin/sh\n# " + flavour + "\necho \"" + name + " 9.9.9\"\n"
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	target, err := drainstate.StagePair(stateDir, build)
	if err != nil {
		t.Fatalf("stage the %s pair: %v", flavour, err)
	}
	return target, build
}

// TestDrainVerifiesTheStagedPair pins the check the design asks for before an
// activation commits, against real staged artifacts: the pair a record names has
// to be the pair this instance can launch, and every way it can stop being that
// pair is a refusal, never a silent retarget.
func TestDrainVerifiesTheStagedPair(t *testing.T) {
	t.Run("a staged pair that has not changed verifies", func(t *testing.T) {
		stateDir := t.TempDir()
		target, _ := stageTestPair(t, stateDir, "one")
		if err := verifyStagedTarget(stateDir, target.Pair); err != nil {
			t.Fatalf("the pair that is staged and unchanged does not verify: %v", err)
		}
	})

	t.Run("a rewritten private copy is a changed target", func(t *testing.T) {
		stateDir := t.TempDir()
		target, _ := stageTestPair(t, stateDir, "one")
		// The private copy is what an activation launches, so its bytes are the
		// pair's identity: it is checked against the digests the record carries.
		path := filepath.Join(target.Dir, drainstate.ArtifactWebbridge)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"webbridge 9.9.9\"\n"), 0o755); err != nil {
			t.Fatalf("replace the staged copy: %v", err)
		}
		err := verifyStagedTarget(stateDir, target.Pair)
		if !errors.Is(err, drainstate.ErrTargetChanged) {
			t.Fatalf("verifying a rewritten private copy = %v, want drainstate.ErrTargetChanged", err)
		}
	})

	t.Run("a second staged pair is a changed target", func(t *testing.T) {
		stateDir := t.TempDir()
		first, _ := stageTestPair(t, stateDir, "one")
		second, _ := stageTestPair(t, stateDir, "two")
		if second.ID == first.ID {
			t.Fatalf("two differently built pairs share the identity %s", second.ID)
		}
		err := verifyStagedTarget(stateDir, first.Pair)
		if !errors.Is(err, drainstate.ErrTargetChanged) {
			t.Fatalf("verifying the pair the catalog no longer selects = %v, want drainstate.ErrTargetChanged", err)
		}
		if !strings.Contains(err.Error(), second.ID) {
			t.Fatalf("the refusal reads %q, want it to name the selection %s", err, second.ID)
		}
	})

	t.Run("a replaced build directory is a changed target", func(t *testing.T) {
		stateDir := t.TempDir()
		target, build := stageTestPair(t, stateDir, "one")
		// A second build appears where the pair was staged from: the bytes there
		// are not the ones the operation validated.
		path := filepath.Join(build, drainstate.ArtifactWebbridge)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"webbridge 9.9.9\"\n"), 0o755); err != nil {
			t.Fatalf("replace the build directory's copy: %v", err)
		}
		if err := verifyStagedTarget(stateDir, target.Pair); !errors.Is(err, drainstate.ErrTargetChanged) {
			t.Fatalf("verifying a replaced build directory = %v, want drainstate.ErrTargetChanged", err)
		}
	})

	t.Run("a vanished build directory is not a changed target", func(t *testing.T) {
		stateDir := t.TempDir()
		target, build := stageTestPair(t, stateDir, "one")
		// A deploy helper builds into a scratch directory and removes it when it
		// exits, which is before an accepted drain may activate. The private
		// copies are what launches and they are verified by digest, so a source
		// that is simply gone is not a different build appearing.
		if err := os.RemoveAll(build); err != nil {
			t.Fatalf("remove the build directory: %v", err)
		}
		if err := verifyStagedTarget(stateDir, target.Pair); err != nil {
			t.Fatalf("the pair whose scratch build directory was removed does not verify: %v", err)
		}
	})

	t.Run("a build directory that lost an artifact is not a changed target", func(t *testing.T) {
		stateDir := t.TempDir()
		target, build := stageTestPair(t, stateDir, "one")
		if err := os.Remove(filepath.Join(build, drainstate.ArtifactWebbridge)); err != nil {
			t.Fatalf("remove the build's webbridge: %v", err)
		}
		if err := verifyStagedTarget(stateDir, target.Pair); err != nil {
			t.Fatalf("a source missing an artifact is not another build, and does not verify: %v", err)
		}
	})

	t.Run("a vanished build directory does not hide a rewritten private copy", func(t *testing.T) {
		stateDir := t.TempDir()
		target, build := stageTestPair(t, stateDir, "one")
		if err := os.RemoveAll(build); err != nil {
			t.Fatalf("remove the build directory: %v", err)
		}
		path := filepath.Join(target.Dir, drainstate.ArtifactWebbridge)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"webbridge 9.9.9\"\n"), 0o755); err != nil {
			t.Fatalf("replace the staged copy: %v", err)
		}
		if err := verifyStagedTarget(stateDir, target.Pair); !errors.Is(err, drainstate.ErrTargetChanged) {
			t.Fatalf("verifying a rewritten private copy under a vanished source = %v, want drainstate.ErrTargetChanged", err)
		}
	})

	t.Run("the barrier holds instead of activating a changed build", func(t *testing.T) {
		stateDir := t.TempDir()
		target, build := stageTestPair(t, stateDir, "one")
		j := newDrainTestJournal(drainTestInstance)
		c, err := newDrainCoordinator(drainCoordinatorConfig{
			Journal:      j,
			InstanceID:   drainTestInstance,
			BootID:       "boot-1",
			Now:          func() time.Time { return time.Unix(1700000000, 0).UTC() },
			NewID:        drainTestIDs(),
			VerifyTarget: func(pair drainstate.Pair) error { return verifyStagedTarget(stateDir, pair) },
		})
		if err != nil {
			t.Fatalf("newDrainCoordinator: %v", err)
		}
		start, err := c.Start(drainTestInstance, target.Pair, drainstate.Pair{}, 0)
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
		registerSealed(t, c, start.OperationID, "owner-1", "boot-1/e1")
		sealOwners(t, c, drainTestInstance)

		// The build is replaced under the operation, and the barrier is asked.
		path := filepath.Join(build, drainstate.ArtifactMarshal)
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho \"marshal 9.9.9\"\n"), 0o755); err != nil {
			t.Fatalf("replace the build directory's marshal: %v", err)
		}
		held, err := c.TryActivate(drainTestInstance, start.OperationID, target.ID)
		if !errors.Is(err, ErrDrainTargetChanged) {
			t.Fatalf("activating over a changed build = %v, want ErrDrainTargetChanged", err)
		}
		// The sentinel wraps the stale-observation refusal, so a caller that knows
		// only "this observation is behind the instance" still refuses.
		if !errors.Is(err, ErrDrainStale) {
			t.Fatalf("the changed-target refusal does not wrap ErrDrainStale: %v", err)
		}
		if !errors.Is(err, drainstate.ErrTargetChanged) {
			t.Fatalf("the changed-target refusal does not name drainstate.ErrTargetChanged: %v", err)
		}
		if held.Phase != contract.DrainPhaseTargetChanged {
			t.Fatalf("phase after the refused activation = %q, want %q", held.Phase, contract.DrainPhaseTargetChanged)
		}
		if got := j.record().Phase; got != drainstate.PhaseTargetChanged {
			t.Fatalf("journal phase = %q, want %q: the hold is the recorded state", got, drainstate.PhaseTargetChanged)
		}
		if got := j.record().Target; got != target.Pair {
			t.Fatalf("the held record's target = %+v, want the pair the operator asked for %+v", got, target.Pair)
		}
	})
}
