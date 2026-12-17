package bridge

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// The drain coordinator is the bridge's admission decision for one daemon
// instance: the one place that decides whether new work may still start and
// whether the restart of a requested target may begin.
//
// It serializes the three things that decision depends on — the durable intent,
// the set of work owners, and the reservations the bridge has taken for
// operations it has admitted but not yet accounted for — under a single mutex,
// and it commits every transition to the instance's drain journal before it
// reports it. A transition the journal could not commit is refused, never
// acknowledged: admission stays where the durable record has it, so a daemon
// that cannot write never believes it drained
// (docs/daemon/durable-restart-drain.md, "Closing the last race" and
// "Durability and failed activation").
//
// Owners are abstract here. This unit calls no owner: a caller (the fleet, in a
// later plan) asks its children, hands the answers to AcknowledgeOwner, and
// keeps the answers it gets back in step with the epochs the coordinator
// assigned it. Every acknowledgement, reservation and completion therefore
// names the operation, the owner generation and the process it belongs to, and
// one that names an epoch this coordinator has moved past is ignored rather
// than counted. That is what makes a delayed answer to an owner call harmless
// without any of that call happening under the lock.
//
// Nothing here is durable beyond the record: membership and reservations are
// this process's account of its own work, and a restarted daemon rebuilds them
// by registering the owners it finds and taking reservations for the work it
// admits. Transient ownership proof is deliberately not persisted.
//
// Nothing in this file registers an endpoint or is reachable from one: the
// coordinator is an unfinished slice until the restart flow adopts it.

// The refusals a caller must tell apart. Every one of them is a refusal: the
// mutation did not take effect, or took effect only as far as the returned
// status says.
var (
	// ErrDrainConflict means another operation is already in flight towards a
	// different target. One daemon instance activates one build at a time.
	ErrDrainConflict = errors.New("bridge: a different drain target is in progress")
	// ErrDrainStale means the caller's observation is behind the instance: the
	// revision it named is not the one on disk, or the target it names is not
	// the one the operation recorded. A delayed request cannot reopen a settled
	// one, and a delayed activation cannot commit a different build.
	ErrDrainStale = errors.New("bridge: drain observation is stale")
	// ErrDrainGone means the instance has no such operation: it was never
	// recorded, it belongs to another request, or it has already settled in a
	// phase that does not accept this mutation.
	ErrDrainGone = errors.New("bridge: no such drain operation")
	// ErrDrainWithdrawing means the operation is being withdrawn, so activation
	// must not start: cancellation won the race and has committed.
	ErrDrainWithdrawing = errors.New("bridge: the drain is withdrawing")
	// ErrDrainActivating means activation committed before the caller's mutation
	// arrived. Cancellation reports that activation is under way rather than
	// pretending to withdraw it.
	ErrDrainActivating = errors.New("bridge: the drain is activating")
	// ErrDrainNotReady means activation was refused because an owner has not
	// sealed its gate or a bridge reservation is outstanding. The returned
	// status names what is holding it.
	ErrDrainNotReady = errors.New("bridge: the drain is not ready to activate")
	// ErrDrainIgnored means the acknowledgement is from an epoch this
	// coordinator has moved past — a prior drain, a prior process, or a
	// superseded owner generation — and nothing about the operation changed.
	// It is not an operator-visible failure: the current epoch's answer is what
	// counts, and the caller should keep waiting for it.
	ErrDrainIgnored = errors.New("bridge: drain acknowledgement is from another epoch")
	// ErrDrainCommit means the transition could not be committed, so it was not
	// taken. The status reports the phase that is still in force.
	ErrDrainCommit = errors.New("bridge: drain transition was not committed")
	// ErrDrainGateClosed means a bridge-run effect was refused because the drain
	// no longer admits one: either every remaining blocker is bridge-run work
	// itself, so a stream of it would postpone activation, or the operation has
	// committed past the point where new work may start.
	ErrDrainGateClosed = errors.New("bridge: the drain holds admission for bridge-run work")
	// ErrDrainSuperseding means a supersede asked for a target the operation no
	// longer takes: it is activating, being withdrawn, or settled.
	ErrDrainSuperseding = errors.New("bridge: the drain no longer takes another target")
	// ErrDrainForeignInstance means the mutation names another daemon instance.
	// One coordinator serves one instance, and a record for another instance is
	// never this daemon's to advance.
	ErrDrainForeignInstance = errors.New("bridge: drain belongs to another instance")
	// ErrDrainTargetChanged means the pair the operation recorded is no longer
	// the pair this instance can launch: the catalog selects another build, the
	// private copies are not the bytes that were validated, or the build they
	// were staged from was replaced.
	//
	// The operation is held at target_changed for an explicit retarget or
	// withdrawal, and it never retargets itself. It wraps ErrDrainStale, because a
	// caller that knows only "this observation is behind the instance" still has
	// to refuse the activation (docs/daemon/durable-restart-drain.md, "Durability
	// and failed activation").
	ErrDrainTargetChanged = fmt.Errorf("%w: the recorded target changed on disk", ErrDrainStale)
)

// What a `target_changed` hold says about itself, in the operator's terms: why
// it holds, and the one thing that person does next.
//
// The phase's own words are the status document's (drainWords), so this is the
// record's line: which change was seen, kept in the record's refusal field where
// an offline reader — `marshal daemon status` with the socket down — reports it.
const (
	drainTargetChangedReason = "the staged build changed after the request"
	drainTargetChangedAction = "withdraw the drain or request the staged pair again"
)

// drainJournal is the durable record a coordinator commits its transitions to.
// drainstate.Store is the real one; a test supplies the same contract with a
// write that fails on demand, which is how "a failed write is never an
// acknowledgement" is exercised after every transition.
type drainJournal interface {
	Load() (drainstate.Record, error)
	CompareAndSave(previous uint64, next drainstate.Record) error
}

// drainGate is what an owner reports about its admission gate.
type drainGate string

const (
	// drainGateInstalling means the owner has not installed its gate for this
	// operation yet: it may still admit new work, and it is not accounted for.
	drainGateInstalling drainGate = "installing"
	// drainGateSealed means independent admission is closed and everything the
	// owner had admitted has crossed a safe boundary. The gate stays closed
	// until the operation is withdrawn or the daemon shuts down.
	drainGateSealed drainGate = "sealed"
	// drainGateWaiting means the gate is closed but the owner still holds work
	// that has not crossed a safe boundary. It is distinct from installing
	// because it needs different things from the reader.
	drainGateWaiting drainGate = "waiting"
	// drainGateThawing means a withdrawal is committed and the owner has not yet
	// acknowledged that its gate is open again. An unresolved thaw stays visible
	// and retryable.
	drainGateThawing drainGate = "thawing"
	// drainGateThawed means the owner acknowledged that its gate is open again:
	// the withdrawal reached it and admission is restored.
	drainGateThawed drainGate = "thawed"
	// drainGateExited means the owner's process is gone, verified by the caller.
	// A verified exit accounts for the owner's work the way a seal does, and
	// satisfies a withdrawal the way a thaw does.
	drainGateExited drainGate = "exited"
)

// knownDrainGate reports whether gate is a state this build understands. A gate
// it cannot name is never recorded.
func knownDrainGate(gate drainGate) bool {
	switch gate {
	case drainGateInstalling, drainGateSealed, drainGateWaiting,
		drainGateThawing, drainGateThawed, drainGateExited:
		return true
	}
	return false
}

// drainOwnerAck is one owner's answer about its gate.
//
// It names the operation, the owner generation the coordinator assigned it, and
// the process it is running. All three are checked: an answer to an earlier
// operation, from an earlier process, or from a generation that has been
// recycled is ignored rather than counted, and never advances the operation.
// The counts are the owner's own report and are display only — a snapshot, not
// a proof of safety.
type drainOwnerAck struct {
	// DrainID is the operation this answer belongs to.
	DrainID string
	// Owner is the owner's identity, as it was registered.
	Owner string
	// Generation is the generation RegisterOwner returned for it.
	Generation uint64
	// Process is the process identity registered with it. A different one is a
	// different epoch of the owner, even at the same generation — for example
	// after the coordinator restarted and reused a generation number.
	Process string
	// Gate is what the owner reports about its admission gate.
	Gate drainGate
	// Running is how many agents the owner still has running, and Waiting how
	// many other admitted operations it has not crossed a safe boundary with.
	Running int
	Waiting int
	// NeedsPerson is how many of Waiting are parked on an approval or question.
	NeedsPerson int
	// Detail is what is still holding it, in the operator's terms.
	Detail string
	// CarriedOver says everything this owner still holds runs inside its own
	// socket-served agent, which a hand-over moves rather than ends (fast
	// restart, R3). A hand-over does not wait for such an owner; a full drain
	// waits for it exactly as before.
	//
	// It is the owner's own report, not the coordinator's inference: only the
	// fleet knows whether what it holds is the agent's work or the bridge's own —
	// an open terminal and an unfinished spawn both keep an owner waiting, and
	// neither is carried.
	CarriedOver bool
	// Work names an existing session, approval or item the report belongs to.
	Work *contract.WorkRef
}

// The kinds of reservation the bridge takes. A root reservation is one admitted
// operation headed for an owner; a transfer reservation is a continuation
// crossing from a live parent to a destination owner.
const (
	drainReserveRoot     = "root"
	drainReserveTransfer = "transfer"
	// drainReserveBridge is one bridge-run factory effect: seed, publish,
	// create_pr, stack or restack. It is a reservation like any other — it holds
	// activation until its outcome is recorded — but it is also what a waiting
	// drain admits while something longer holds it, and what tells the
	// coordinator that only bridge work is left (R6).
	drainReserveBridge = "bridge"
)

// bridgeEffectOwnerPrefix names the reservation one bridge-run factory effect
// takes. It is deliberately not an owner: the effect names itself, so the work
// is visible before it starts and is released by its own completion.
const bridgeEffectOwnerPrefix = "effect/"

// drainReservation is one operation the bridge admitted and has not yet
// accounted for at an owner.
//
// Its ID is opaque and is the only thing its completion names, so a completion
// that arrives after the operation settled is a no-op rather than an error or —
// worse — a release of somebody else's reservation. Generation is the owner
// generation it was taken against: a reservation that outlives its owner's
// generation is still a blocker, because whether the work arrived is then
// ambiguous and an ambiguous transfer must be looked at.
type drainReservation struct {
	ID string
	// Kind is drainReserveRoot or drainReserveTransfer.
	Kind string
	// Owner is the owner the work is admitted toward. It may not be registered
	// yet: a child is reserved before it is created.
	Owner string
	// Parent is the live parent holding the continuation, for a transfer.
	Parent string
	// Generation is the owner generation in force when the reservation was
	// taken, or 0 when the owner was not registered yet.
	Generation uint64
	// DrainID is the unsettled operation in flight when it was taken, empty when
	// there was none or the operation had already settled. A settled operation
	// does not own the work admitted after it, so it is not named here.
	DrainID string
	// Carried says the work this reservation admits runs inside a socket-served
	// agent rather than in the bridge — a Factory worker turn is the case (fast
	// restart, R3). A hand-over does not wait for it: the agent keeps running and
	// the next daemon picks the turn up. A full drain waits for it exactly as it
	// waits for any other admitted work.
	Carried bool
	At      time.Time
}

// drainCoordinatorConfig is what a coordinator needs to run.
type drainCoordinatorConfig struct {
	// Journal is the instance's durable record. It is required, and it is the
	// only thing a transition may be reported through.
	Journal drainJournal
	// InstanceID is the daemon instance this coordinator decides for.
	InstanceID string
	// BootID is the process generation that owns every transition it commits.
	// It is what the record's SourceBootID says, so a record left by an earlier
	// generation names the generation that last advanced it.
	BootID string
	// VerifyTarget re-reads the build the record names from this instance's own
	// staged catalog, and reports drainstate.ErrTargetChanged when the pair on
	// disk is no longer that pair.
	//
	// It is what puts a waiting operation on hold when a second build appears
	// before activation. Nil means this coordinator has no staged catalog to
	// re-read — a unit fixture, not a daemon — and then nothing is verified; a
	// daemon's coordinator is always built with this set
	// (InstallDrainCoordinator).
	VerifyTarget func(target drainstate.Pair) error
	// Agents reports the agents running right now, for the hand-over decision
	// (fast restart, R3): each one's name, whether its control channel survives
	// the daemon, and the control level its build reports.
	//
	// It is called with the coordinator's lock held, so it must be a lock-free
	// read — the fleet publishes a snapshot it rebuilds on its own time, and
	// this reads it. It is nil for a fixture with no agents, which is read as an
	// empty set: nothing is running, so there is nothing a hand-over would fail
	// to carry.
	Agents func() []drainAgentFact
	// Now and NewID are injected: a test drives a fixed clock and deterministic
	// identities, and nothing here reads a global.
	Now   func() time.Time
	NewID func() string
}

// drainOwner is one registered owner's membership.
type drainOwner struct {
	id         string
	name       string
	process    string
	generation uint64
	gate       drainGate
	running    int
	waiting    int
	// needsPerson is how many of waiting are parked on a person's answer.
	needsPerson int
	detail      string
	work        *contract.WorkRef
	// carriedOver says what this owner still holds runs inside its own
	// socket-served agent, so a hand-over moves it rather than ending it (fast
	// restart, R3). It is the owner's report, made by the fleet that knows what
	// the holds are.
	carriedOver bool
}

// drainCoordinator is one daemon instance's admission coordinator.
//
// One mutex, held once per mutation, guards the intent (the committed record),
// owner membership, reservations and the final decision. Nothing that could
// call out of this process happens under it.
type drainCoordinator struct {
	mu      sync.Mutex
	journal drainJournal
	// instanceID and bootID are this coordinator's identity. A mutation that
	// names another instance is refused rather than applied.
	instanceID string
	bootID     string
	now        func() time.Time
	newID      func() string
	// verifyTarget re-reads the build a record names from the instance's own
	// catalog. Nil is a fixture with no catalog, and verifies nothing.
	verifyTarget func(target drainstate.Pair) error
	// agents reports the live agents for the hand-over decision. Nil is a
	// fixture with no agents.
	agents func() []drainAgentFact

	// rec is the committed record and held says whether the instance has one.
	// The record is the intent: a phase it does not have is a phase this
	// coordinator has not been allowed to reach.
	rec  drainstate.Record
	held bool

	// owners is the membership rebuilt from registrations, and reservations the
	// bridge's own admitted operations. Both are this process's account of its
	// own work and are deliberately not persisted.
	owners       map[string]*drainOwner
	reservations map[string]*drainReservation
	// ownersComplete says whether the caller has declared the owner set
	// complete (SealOwners). It is what keeps "every registered owner has
	// installed its gate" from being vacuously true on an owner set that is
	// merely empty: silence is not an answer, and an empty list is not a
	// proof that nothing is running.
	ownersComplete bool
	// ownerSeq hands out owner generations from one sequence, so a generation is
	// never reused in this process even by a recycled owner.
	ownerSeq uint64
	// blockerSince is when each blocker currently holding the operation was first
	// seen holding it, and longest is the longest hold this operation has known.
	// Both are this process's clock and this process's memory: a restarted
	// daemon resumes the last recorded value and starts measuring again, which is
	// what "a snapshot, not a proof" means for the timing (R8).
	blockerSince map[string]blockerHold
	longest      *drainstate.HeldBlocker
}

// blockerHold is one blocker as the timing sees it: what kind of hold it is, its
// name for a reader, and when it started holding.
type blockerHold struct {
	kind  string
	name  string
	since time.Time
}

// newDrainCoordinator restores one instance's intent from its journal and
// returns the coordinator that decides for it.
//
// Restoring is a read: the intent, its phase, its revision and the target it
// was suppressed for survive the process that wrote them, so a restarted daemon
// resumes the decision rather than forgetting it. Membership is not restored,
// because ownership proof is not persisted — the caller re-registers the owners
// it finds, and until it does, nothing is known to be sealed.
//
// An unreadable journal is a recovery error, not an idle daemon: the decision
// is unknown, and the caller must keep admission closed.
func newDrainCoordinator(cfg drainCoordinatorConfig) (*drainCoordinator, error) {
	switch {
	case cfg.Journal == nil:
		return nil, errors.New("bridge: a drain coordinator needs a journal")
	case strings.TrimSpace(cfg.InstanceID) == "":
		return nil, errors.New("bridge: a drain coordinator needs an instance id")
	}
	c := &drainCoordinator{
		journal:      cfg.Journal,
		instanceID:   cfg.InstanceID,
		bootID:       cfg.BootID,
		now:          cfg.Now,
		newID:        cfg.NewID,
		verifyTarget: cfg.VerifyTarget,
		agents:       cfg.Agents,
		owners:       map[string]*drainOwner{},
		reservations: map[string]*drainReservation{},
		blockerSince: map[string]blockerHold{},
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.newID == nil {
		c.newID = randomDrainID
	}
	rec, err := c.journal.Load()
	switch {
	case errors.Is(err, drainstate.ErrNoRecord):
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrDrainCommit, err)
	default:
		c.rec, c.held = rec, true
		// The longest hold is a display fact that survives the process that
		// measured it: a restarted daemon reports what the operation cost before
		// the restart too, and measures its own holds from now on.
		if rec.LongestBlocker != nil {
			c.longest = rec.LongestBlocker
		}
	}
	return c, nil
}

// InstallDrainCoordinator restores this instance's drain intent from the record
// in the fleet's private state and installs the coordinator the fleet's owner
// inventory, intake accounting and restart barrier decide through.
//
// It is the seam a daemon's start reaches the coordinator by. The coordinator
// type itself stays unexported: what a caller outside this package can say is
// which process generation is deciding, while where the record lives and which
// instance it belongs to are this package's own — drainstate.New, and the
// instance identity the Server mints and GET /api/daemon reports. A fleet that
// keeps no private state has no instance identity, and so no coordinator:
// durable restarts are then unavailable rather than silently unscoped, which is
// also what durableRestartDrain reports.
//
// Installing is a read plus an install, never a write: a retained `installing`,
// `draining` or `activating` record is resumed where the process that wrote it
// left it, and the owners this start finds register themselves as they come up.
// It must therefore run before anything that can dispatch work — recovery, the
// Factory, pins, a listener — and before the owner set is sealed.
//
// Called again for an instance that already has one, it adopts the record the
// journal holds now instead of replacing the account: the readiness report that
// closes an activation is a write the starting process makes itself
// (startupAdmission.commitActive), and a coordinator still holding the
// `activating` record it restored a moment ago would keep admission closed for a
// phase the journal has moved past. The owners this start registered stay
// registered, because a second install must not forget work the first one found.
func (f *Fleet) InstallDrainCoordinator(bootID string) error {
	if f == nil {
		return errors.New("bridge: a drain coordinator needs a fleet")
	}
	if d := f.drainOwners(); d != nil {
		if err := d.c.adoptRecord(); err != nil {
			return err
		}
		f.noteHandoverActivation()
		return nil
	}
	id, err := loadOrCreateInstanceID(f.stateDir)
	if err != nil {
		return fmt.Errorf("bridge: drain coordinator instance identity: %w", err)
	}
	if id == "" {
		return errors.New("bridge: a drain coordinator needs an instance identity, and this fleet keeps no private state")
	}
	c, err := newDrainCoordinator(drainCoordinatorConfig{
		Journal:      drainstate.New(f.stateDir, id),
		InstanceID:   id,
		BootID:       bootID,
		VerifyTarget: func(target drainstate.Pair) error { return verifyStagedTarget(f.stateDir, target) },
		// The hand-over decision reads this snapshot, never the fleet: the
		// coordinator decides under its own lock, and a call back into the fleet
		// from there is the lock order that deadlocks (fast restart, R3).
		Agents: f.drainAgentFacts,
	})
	if err != nil {
		return err
	}
	f.SetDrainCoordinator(c)
	// Publish what is running before anything decides a kind: an install is the
	// first moment a restored operation can be asked about.
	f.refreshDrainAgents()
	f.noteHandoverActivation()
	// A build can be replaced under an operation that is already waiting, with
	// nobody asking for an activation in between. The sweep re-reads the staged
	// pair so that change becomes a recorded phase of its own rather than a
	// surprise at the next attempt (RunDrainTargetWatch).
	f.startDrainTargetWatch()
	return nil
}

// verifyStagedTarget reports whether target is still the pair this instance
// staged and can launch: the catalog selects it, its two private copies are the
// bytes that were validated, and the build they were staged from still holds
// them.
//
// It is the check the design asks for before an activation commits — "a second
// build appearing at the installed path before activation puts the request on
// hold for an explicit retarget or withdrawal" — and it is deliberately a
// refusal only: nothing here chooses another pair, and nothing launches from a
// path it has not hashed
// (docs/daemon/durable-restart-drain.md, "Durability and failed activation").
//
// Every refusal is drainstate.ErrTargetChanged, including a catalog or a build
// directory that cannot be read at all: in those cases the pair cannot be shown
// to be the pair on disk, and an operation must not activate on a build nobody
// can re-read.
func verifyStagedTarget(stateDir string, target drainstate.Pair) error {
	catalog, err := drainstate.LoadCatalog(stateDir)
	if err != nil {
		return fmt.Errorf("%w: the staged catalog cannot be read: %w", drainstate.ErrTargetChanged, err)
	}
	if catalog.Selected.ID != target.ID {
		// The selection is the pair a launch would get, so an operation whose
		// target is not the selection is one whose build was replaced after the
		// request.
		return fmt.Errorf("%w: the catalog selects %q, the operation records %q",
			drainstate.ErrTargetChanged, catalog.Selected.ID, target.ID)
	}
	// The private copies are what an activation launches: they are checked
	// against the digests the record carries, not against the catalog's, so a
	// pair directory that was rewritten after staging is refused too.
	for _, a := range []struct{ name, digest string }{
		{drainstate.ArtifactMarshal, target.HostDigest},
		{drainstate.ArtifactWebbridge, target.Digest},
	} {
		if a.digest == "" {
			continue
		}
		path := filepath.Join(catalog.Selected.Dir, a.name)
		if err := drainstate.VerifyInstalled(path, a.digest); err != nil {
			return err
		}
	}
	// And the build directory the pair was staged from: it is not what a launch
	// uses, but a different build appearing there is exactly the change an
	// operator has to see and decide about.
	if err := catalog.Selected.VerifySource(catalog.Selected.Source); err != nil {
		if errors.Is(err, drainstate.ErrTargetChanged) {
			return err
		}
		return fmt.Errorf("%w: the build it was staged from cannot be read: %w", drainstate.ErrTargetChanged, err)
	}
	return nil
}

// adoptRecord replaces the coordinator's record with the one the journal holds
// now, leaving the owner membership, the reservations and the seal this process
// has established exactly as they are.
//
// It is the second half of InstallDrainCoordinator: a start that wrote its own
// transition — the `active` a committed activation is closed with — has to be
// decided against that transition and not against the one it restored. Nothing
// is adopted from a journal the process cannot read: the record it already holds
// stays in force, and admission stays where that record has it.
func (c *drainCoordinator) adoptRecord() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	rec, err := c.journal.Load()
	switch {
	case errors.Is(err, drainstate.ErrNoRecord):
		c.rec, c.held = drainstate.Record{}, false
		return nil
	case err != nil:
		return fmt.Errorf("%w: %w", ErrDrainCommit, err)
	}
	c.rec, c.held = rec, true
	return nil
}

// randomDrainID mints an opaque identity for an operation or a reservation.
func randomDrainID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

// checkInstance rejects a mutation aimed at another daemon instance.
func (c *drainCoordinator) checkInstance(instanceID string) error {
	if instanceID != c.instanceID {
		return fmt.Errorf("%w: %q asked the coordinator for %q", ErrDrainForeignInstance, instanceID, c.instanceID)
	}
	return nil
}

// identity reports the instance this coordinator decides for and the process
// generation that owns its transitions, so a caller that holds one needs no
// second copy of either to name itself in a mutation.
func (c *drainCoordinator) identity() (instanceID, bootID string) {
	return c.instanceID, c.bootID
}

// liveLocked reports whether the committed record is an operation that has not
// settled: one that still holds admission closed and can still be withdrawn or
// activated.
func (c *drainCoordinator) liveLocked() bool {
	if !c.held {
		return false
	}
	switch c.rec.Phase {
	case drainstate.PhaseInstalling, drainstate.PhaseDraining, drainstate.PhaseActivating:
		return true
	}
	return false
}

// drainCommitEffects is what a transition does to this process's in-memory
// account once the journal holds it, written as a function of the committed
// record.
//
// It is a function of the record rather than of the caller's intent so that a
// reconciled commit (see reconcileLocked) applies exactly what a normal one
// does: both paths run the same code, and neither can be the only correct one.
type drainCommitEffects func(committed drainstate.Record)

// commitLocked replaces the record at previous, adopts the revision the journal
// committed, and runs the effects that belong to that transition.
//
// An error is never an acceptance: the caller leaves its phase where the record
// has it, refuses the mutation, and retries when the journal can write again. A
// revision conflict is reported as a stale observation, because the instance
// moved on while the caller had its back turned. An indeterminate write is
// reconciled instead, because there the record may already be the one on disk.
func (c *drainCoordinator) commitLocked(previous uint64, next drainstate.Record, effects drainCommitEffects) error {
	next.InstanceID = c.instanceID
	if err := c.journal.CompareAndSave(previous, next); err != nil {
		switch {
		case errors.Is(err, drainstate.ErrIndeterminate):
			return c.reconcileLocked(previous, next, effects, err)
		case errors.Is(err, drainstate.ErrRevisionConflict):
			return fmt.Errorf("%w: %w", ErrDrainStale, err)
		default:
			return fmt.Errorf("%w: %w", ErrDrainCommit, err)
		}
	}
	// The journal assigns the revision: one past the record it replaced.
	next.Schema, next.Revision = drainstate.SchemaVersion, previous+1
	c.adoptLocked(next, effects)
	return nil
}

// reconcileLocked settles a write the journal could not confirm.
//
// The store reports ErrIndeterminate when the replacement reached the record's
// name and the directory sync failed, so the transition may already be the one
// on disk — installed at revision previous+1 with the phase that was asked for.
// A journal that holds exactly this transition has committed it: the record is
// adopted with the effects that belong to it, and the mutation is not refused.
//
// Refusing while the record says otherwise is what wedges a coordinator: every
// later mutation would compare against the revision it remembers rather than the
// one on disk, every one of them would be reported stale, and even the withdrawal
// that would reopen admission would be refused. Status would report a phase disk
// does not hold, and the transition's in-memory effects would never run.
//
// Anything else is a refusal: a record that is unreadable, is not at previous+1,
// or holds a transition this coordinator did not ask for leaves the in-memory
// record where it was, and admission stays closed.
func (c *drainCoordinator) reconcileLocked(previous uint64, next drainstate.Record, effects drainCommitEffects, cause error) error {
	committed, err := c.journal.Load()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrDrainCommit, errors.Join(cause, err))
	}
	if committed.Revision != previous+1 || committed.RequestID != next.RequestID || committed.Phase != next.Phase {
		return fmt.Errorf("%w: %w", ErrDrainCommit, cause)
	}
	c.adoptLocked(committed, effects)
	return nil
}

// adoptLocked makes rec the committed record and runs the effects that belong to
// it. A confirmed write and a reconciled one both arrive here, which is why the
// effects are a function of the record.
func (c *drainCoordinator) adoptLocked(rec drainstate.Record, effects drainCommitEffects) {
	c.rec, c.held = rec, true
	if effects != nil {
		effects(rec)
	}
}

// applyStartLocked is what a recorded request does to the membership: the
// previous operation's acknowledgements were given for it, and the owners are
// the same live processes with their generations intact. They are members of
// this operation until they answer for it, and an unanswered member holds
// activation.
func (c *drainCoordinator) applyStartLocked(drainstate.Record) {
	for _, o := range c.owners {
		o.gate = drainGateInstalling
		o.running, o.waiting, o.needsPerson = 0, 0, 0
		o.detail, o.work = "", nil
	}
}

// applyWithdrawingLocked is what a committed withdrawal does to the membership:
// it voids every acknowledgement. Each owner is thawing until it says otherwise,
// and an owner that never says otherwise stays visible.
func (c *drainCoordinator) applyWithdrawingLocked(drainstate.Record) {
	for _, o := range c.owners {
		if o.gate == drainGateExited {
			continue
		}
		o.gate = drainGateThawing
		o.running, o.waiting, o.needsPerson = 0, 0, 0
		o.detail, o.work = "withdrawal: the gate has not thawed yet", nil
	}
}

// applyWithdrawnLocked is what a committed withdrawal's outcome does: it releases
// the queued work the bridge had reserved.
//
// The release is this process's own: a reservation that was held through the
// withdrawal stops holding anything, so the dispatcher that took it may run the
// work. Nothing about the release is recorded, and a completion that arrives
// afterwards is a no-op.
func (c *drainCoordinator) applyWithdrawnLocked(drainstate.Record) {
	c.reservations = map[string]*drainReservation{}
}

// nextRecordLocked is the committed record prepared for a new phase, with this
// process generation as its owner and the caller's clock as its time.
//
// It is also where the operation's timing is kept current: the blockers are
// measured as this transition sees them, the longest hold so far travels with the
// record, and the activating commit is the moment the wait ended (R8).
//
// And it is where the operation's kind is recomputed, on every transition (R3).
// A waiting drain is decided over the work that is running now, not the work
// that was running when it was asked for: an agent started on the pipe fallback
// while the drain waits turns a hand-over into a full drain, and the record says
// so from the next transition on.
func (c *drainCoordinator) nextRecordLocked(phase string) drainstate.Record {
	now := c.now().UTC()
	c.trackBlockersLocked(now)
	next := c.rec
	next.Phase = phase
	next.SourceBootID = c.bootID
	next.UpdatedAt = now
	next.LongestBlocker = c.longest
	plan := c.planLocked(next.Target)
	next.Kind, next.FullReason = plan.Kind, plan.FullReason
	if phase == drainstate.PhaseActivating && next.ActivatedAt.IsZero() {
		next.ActivatedAt = now
	}
	return next
}

// planLocked is how the operation recorded for target would end right now: a
// hand-over when the pair can drive every live agent, a full drain otherwise.
//
// It reads the fleet's published agent facts and nothing else, so it is safe
// under the coordinator's lock, and it leaves the record alone: reporting the
// kind is a read, and the next transition is what writes it.
func (c *drainCoordinator) planLocked(target drainstate.Pair) drainPlan {
	var agents []drainAgentFact
	if c.agents != nil {
		agents = c.agents()
	}
	return c.planFor(target, agents)
}

// currentBlockerHoldsLocked is the set of blockers holding admission right now,
// keyed as the status lists them, with the kind and name the timing records.
//
// It is the same rule blockersLocked applies — an owner that has not sealed or
// exited holds, and a reservation whose owner is not registered is its own
// blocker — so the timing measures exactly what the operator sees.
func (c *drainCoordinator) currentBlockerHoldsLocked() map[string]blockerHold {
	out := make(map[string]blockerHold, len(c.owners)+len(c.reservations))
	for _, o := range c.owners {
		switch o.gate {
		case drainGateSealed, drainGateExited, drainGateThawed:
			continue
		}
		out[o.id] = blockerHold{kind: drainBlockerOwner, name: o.name}
	}
	for _, r := range c.reservations {
		if _, ok := c.owners[r.Owner]; ok {
			continue
		}
		out[r.ID] = blockerHold{kind: r.Kind, name: "admission reservation"}
	}
	return out
}

// drainAgentFact is one live agent process as the hand-over decision sees it
// (fast restart, R3): whether its control channel survives the daemon, and the
// control level its build reports.
//
// It is a fact about a process, not about an owner: a project child and a fleet
// agent both appear here, and an agent that is not socket-served appears with
// SocketServed false rather than being left out. Leaving it out would be the one
// reading a hand-over must never take — silence as compatibility.
type drainAgentFact struct {
	// Name is how the agent is shown, never a path.
	Name string
	// SocketServed says the agent's control channel is a socket a re-executed
	// daemon reattaches to, rather than a pipe that dies with the daemon.
	SocketServed bool
	// ControlLevel is the daemon–agent control level its build reports, or zero
	// when it reports none.
	ControlLevel int
}

// drainPlan is how one operation will end, and why.
type drainPlan struct {
	Kind       string
	FullReason string
}

// handoverPlan is what a pair that can drive the agents already running is: a
// hand-over, and no reason a full drain would need.
var handoverPlan = drainPlan{Kind: drainstate.KindHandover}

// fullPlan is a full drain with the reason it cannot hand over.
func fullPlan(format string, args ...any) drainPlan {
	return drainPlan{Kind: drainstate.KindFull, FullReason: fmt.Sprintf(format, args...)}
}

// planFor is Decision 2 of fast restart R3: whether this daemon can hand the
// agents it is running to target.
//
// Two things decide it, and both have to hold:
//
//   - every live agent is socket-served, so the next process can reconnect to
//     the process rather than to a pipe a re-exec closes; and
//   - the target's bridge accepts the control level every live agent's build
//     reports, so the daemon that comes up can actually drive them.
//
// Anything else is a full drain, and it says why. A pair that names no level is
// not compatible: a record staged before the levels existed carries zeros, and
// comparing a zero would silently accept an agent of any level.
//
// It is a pure function of the target and the facts, which is what lets the
// coordinator call it under its own lock: the facts are a lock-free snapshot the
// fleet publishes, never a call back into it.
func (c *drainCoordinator) planFor(target drainstate.Pair, agents []drainAgentFact) drainPlan {
	if target.AcceptsControlLevel <= 0 {
		// Nothing to compare against. A pair staged before the levels existed,
		// or one whose bridge named none, cannot be shown to drive anything.
		return fullPlan("the staged pair names no daemon–agent control level, so it cannot be shown to drive the agents already running")
	}
	var notSocket, unreadable, tooOld, tooNew []string
	for _, a := range agents {
		switch {
		case !a.SocketServed:
			notSocket = append(notSocket, a.Name)
		case a.ControlLevel <= 0:
			unreadable = append(unreadable, a.Name)
		case a.ControlLevel < target.AcceptsControlLevel:
			tooOld = append(tooOld, a.Name)
		case a.ControlLevel > target.ControlLevel:
			tooNew = append(tooNew, a.Name)
		}
	}
	switch {
	case len(notSocket) > 0:
		return fullPlan("these agents are not socket-served, so a new daemon could not reattach to them: %s",
			strings.Join(notSocket, ", "))
	case len(unreadable) > 0:
		return fullPlan("these agents report no daemon–agent control level, so the staged pair cannot be shown to drive them: %s",
			strings.Join(unreadable, ", "))
	case len(tooOld) > 0:
		return fullPlan("the staged pair drives agents from control level %d, and these agents are older: %s",
			target.AcceptsControlLevel, strings.Join(tooOld, ", "))
	case len(tooNew) > 0:
		return fullPlan("the staged pair speaks control level %d, and these agents are newer: %s",
			target.ControlLevel, strings.Join(tooNew, ", "))
	}
	return handoverPlan
}

// drainBlockerOwner is the kind the timing records for a registered work owner.
const drainBlockerOwner = "owner"

// trackBlockersLocked updates when each blocker started holding, and remembers
// the longest hold that has ended.
//
// A blocker that is still holding keeps the moment it was first seen; one that
// stopped holding is settled, and its duration is what the record may report. It
// is called from every transition and from the status read, which is what keeps
// the measurement following the work rather than a timer of its own.
func (c *drainCoordinator) trackBlockersLocked(now time.Time) {
	current := c.currentBlockerHoldsLocked()
	for key, hold := range c.blockerSince {
		if _, ok := current[key]; ok {
			continue
		}
		c.recordHoldLocked(hold, now)
		delete(c.blockerSince, key)
	}
	for key, hold := range current {
		if seen, ok := c.blockerSince[key]; ok {
			// The name can change under a blocker — an owner registered with a
			// later name, say — and the start of the hold is what is kept.
			seen.kind, seen.name = hold.kind, hold.name
			c.blockerSince[key] = seen
			continue
		}
		hold.since = now
		c.blockerSince[key] = hold
	}
}

// recordHoldLocked keeps hold as the longest this operation has known, when it
// is.
func (c *drainCoordinator) recordHoldLocked(hold blockerHold, now time.Time) {
	seconds := int64(now.Sub(hold.since) / time.Second)
	if seconds < 0 {
		seconds = 0
	}
	if c.longest != nil && seconds < c.longest.Seconds {
		return
	}
	c.longest = &drainstate.HeldBlocker{Kind: hold.kind, Name: hold.name, Seconds: seconds}
}

// Status is the coordinator's projection of the operation for a status line,
// a status document or a test. It reads under the lock and returns a snapshot:
// no caller holds a reference into the coordinator.
func (c *drainCoordinator) Status() contract.DrainStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statusLocked()
}

// statusLocked is Status for callers that already hold the lock.
func (c *drainCoordinator) statusLocked() contract.DrainStatus {
	now := c.now().UTC()
	// The read is also what settles a hold that has ended, so a status line never
	// shows a blocker the operation has already got past.
	c.trackBlockersLocked(now)
	st := contract.DrainStatus{
		InstanceID: c.instanceID,
		ObservedAt: now.UnixMilli(),
	}
	if c.held {
		st.OperationID = c.rec.RequestID
		st.Revision = c.rec.Revision
		st.Phase = contract.DrainPhase(c.rec.Phase)
		st.Target = &contract.DrainPair{ID: c.rec.Target.ID, Version: c.rec.Target.Version}
		if !c.rec.RequestedAt.IsZero() {
			st.RequestedAt = c.rec.RequestedAt.UTC().UnixMilli()
		}
		if !c.rec.ActivatedAt.IsZero() {
			st.ActivatedAt = c.rec.ActivatedAt.UTC().UnixMilli()
		}
		st.SupersededFrom = c.rec.SupersededFrom
		// The kind is reported as the operation would end right now, not as the
		// last transition wrote it: a pipe-served agent started during the wait
		// turns a hand-over into a full drain, and an operator watching a host
		// has to see that before the next transition happens (R3).
		plan := c.planLocked(c.rec.Target)
		st.Kind, st.FullReason = plan.Kind, plan.FullReason
		st.Yield = c.rec.Yield
	}
	if c.longest != nil {
		st.LongestBlocker = &contract.DrainBlockerHeld{
			Kind:    c.longest.Kind,
			Name:    c.longest.Name,
			Seconds: c.longest.Seconds,
		}
	}
	st.Blockers = c.blockersLocked()
	return st
}

// blockersLocked is what still holds activation or a settled withdrawal, as the
// owners last reported it.
//
// It is a snapshot, and it is not an answer to "is anything still running?": an
// owner that has not answered is a blocker, and an empty list is only reached
// when every registered owner is sealed or verified gone.
//
// A settled phase reports no owner hold: `withdrawn`, `active`, `failed` and
// `overridden` are outcomes, every decision an owner hold could inform is
// already taken, and nothing advances a gate once the phase is settled (see
// fleetDrain.ackLocked) — so an owner left at `installing` under a settled
// record can never resolve, and reporting it made a healthy daemon claim 76
// holds it did not have: 75 owners the new incarnation had re-registered after
// an activation, each listed as still installing its gate.
//
// A settled phase still reports every outstanding admission. An admission is
// work that exists whether or not an operation names it, and under a settled
// record it is necessarily work admitted after settlement: `busy()` has
// reopened admission, TryActivate commits `activating` only with no reservation
// outstanding, a withdrawal releases the ones it held, and a `failed` record
// arrives from the journal to a process whose account starts empty. `overridden`
// is the one exception to the ordering — a forced restart settles while the work
// it was waiting on keeps running — and the reservation it reports is still a
// real, incomplete admission. Hiding any of them would make "no blockers" a lie
// for as long as the record is held, which for a settled `failed` is
// indefinitely. The tag says which operation an admission belongs to (reserve
// names only an unsettled one), never whether the work is real.
//
// No record at all is the other state with nothing to drain, and there the
// account is the fleet's own in the same way: a reservation this process took
// and has not completed is admitted work, and it is reported
// (drain_effects_test.go relies on seeing one).
func (c *drainCoordinator) blockersLocked() []contract.DrainBlocker {
	// Owners are the phantom half of a settled record; reservations are not.
	settled := c.held && !unsettledDrainPhase(contract.DrainPhase(c.rec.Phase))
	if settled {
		// No owner line can resolve once the phase has settled, so only the
		// admissions are left — and each one is reported on its own line,
		// whether or not its owner is registered: the owner line it would
		// otherwise be counted on is not drawn at all.
		return c.reservationBlockersLocked(false, false)
	}
	out := make([]contract.DrainBlocker, 0, len(c.owners)+len(c.reservations))
	// A hand-over shows the work it is leaving running, marked as carried over,
	// rather than hiding it: an operator watching a restart has to see the turn
	// that keeps going, and the same blocker is not one activation waits for
	// (fast restart, R3).
	handover := c.planLocked(c.rec.Target).Kind == drainstate.KindHandover
	for _, o := range c.owners {
		switch o.gate {
		case drainGateSealed, drainGateExited, drainGateThawed:
			// Sealed and exited account for the owner's work; thawed says its
			// gate is open again, which is what a withdrawal is waiting for. A
			// thawed owner is therefore not something an operator has to
			// resolve, and listing it would keep a settled withdrawal looking
			// blocked.
			continue
		}
		out = append(out, contract.DrainBlocker{
			Owner:       o.id,
			Name:        o.name,
			Generation:  o.generation,
			Running:     o.running,
			Waiting:     o.waiting,
			NeedsPerson: o.needsPerson,
			Installing:  o.gate == drainGateInstalling,
			CarriedOver: handover && o.gate == drainGateWaiting && o.carriedOver,
			Detail:      o.detail,
			Work:        o.work,
		})
	}
	// A reservation is visible as its owner's count once that owner is
	// registered; before then it is its own blocker, because a child being
	// created is exactly the work that would otherwise be invisible.
	out = append(out, c.reservationBlockersLocked(true, handover)...)
	sort.Slice(out, func(i, j int) bool { return out[i].Owner < out[j].Owner })
	return out
}

// reservationBlockersLocked is every outstanding admission as its own blocker,
// sorted by owner id.
//
// countedOnOwner says whether a reservation whose owner is registered is left to
// that owner's line, which is what an unsettled operation does: the owner reports
// the work in its own counts, and listing the reservation again would double it.
// When the owner lines are not drawn — a settled phase — nothing else would show
// the admission, so it is always reported on its own line.
func (c *drainCoordinator) reservationBlockersLocked(countedOnOwner bool, handover bool) []contract.DrainBlocker {
	out := make([]contract.DrainBlocker, 0, len(c.reservations))
	for _, r := range c.reservations {
		if countedOnOwner {
			if _, ok := c.owners[r.Owner]; ok {
				continue
			}
		}
		out = append(out, contract.DrainBlocker{
			Owner:       r.ID,
			Name:        "admission reservation",
			Generation:  r.Generation,
			Waiting:     1,
			CarriedOver: handover && r.Carried,
			Detail:      reservationDetail(*r),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Owner < out[j].Owner })
	return out
}

// reservationDetail says what a reservation is holding, in the operator's terms
// and without a path.
func reservationDetail(r drainReservation) string {
	switch r.Kind {
	case drainReserveTransfer:
		return fmt.Sprintf("a continuation is being transferred from %s to %s", r.Parent, r.Owner)
	case drainReserveBridge:
		// A short effect the bridge is running itself. It holds activation only
		// for its own seconds, and while it is the only thing left the gate
		// stops admitting more of them.
		return fmt.Sprintf("the bridge is running %s itself; it holds activation only until its outcome is recorded",
			strings.TrimPrefix(r.Owner, bridgeEffectOwnerPrefix))
	default:
		if r.Owner == "" {
			return "an admitted operation is being handed to a work owner"
		}
		// An operation's own reservation names the operation, never a work
		// owner: it is held until the operation's outcome is durable, and the
		// work it started is counted on its owner meanwhile. Saying "not
		// registered" for it, as for a child still being created, told an
		// operator that a turn which was in fact running had never started.
		if key, ok := strings.CutPrefix(r.Owner, "intake/"); ok {
			return fmt.Sprintf("the admitted operation %s is held until its outcome is recorded (any turn it started is counted on its own owner)", key)
		}
		return fmt.Sprintf("an admitted operation for %s has not been registered yet", r.Owner)
	}
}

// Start records a request to restart into target and closes admission for it.
//
// target is the pair the operation validated, in full: its identity, the version
// it reports, and both executable digests. A pair ID alone is not an identity the
// readiness report can be checked against — the process that comes up has to
// confirm that the bytes running are the bytes that were validated — so the caller
// hands over the pair it staged. previous is the pair an operator recovers to; it
// comes from the deployed catalog's active pair, which this coordinator has no
// seam to read, so it is the caller's to supply (the zero pair when nothing is
// known to be running).
//
// observedRevision is the journal revision the caller last read; a request that
// names a revision this instance has moved past is refused, so a duplicate that
// arrives after the request it repeats was withdrawn cannot reopen it. The same
// request arriving twice while it is in flight is answered with the operation
// already recorded — identity comes from the target, not from the observation,
// because a client that lost the first answer must not create a second
// operation.
//
// A second target while one is in flight is a conflict. A request that follows
// a settled one is a new operation linked to the outcome it retries, and it is
// the explicit request that lifts the suppression of a withdrawn target; a
// different build is the other way to lift it.
func (c *drainCoordinator) Start(instanceID string, target, previous drainstate.Pair, observedRevision uint64) (contract.DrainStatus, error) {
	return c.StartWithYield(instanceID, target, previous, observedRevision, false)
}

// StartWithYield records a new operation, optionally asking it to yield running
// Factory worker turns at a safe point (R5).
//
// The yield is the operator's explicit request and nothing else sets it: it is
// recorded on the operation so a daemon that restarts mid-drain still knows the
// operator asked, and it is never cleared once set (Withdraw is the way back).
func (c *drainCoordinator) StartWithYield(instanceID string, target, previous drainstate.Pair, observedRevision uint64, yield bool) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if strings.TrimSpace(target.ID) == "" {
		return c.statusLocked(), errors.New("bridge: a drain needs a target pair")
	}
	if c.liveLocked() {
		if c.rec.Target.ID == target.ID {
			// The same request arriving twice reports the operation in flight;
			// a yield asked for on the repeat is still recorded, because it is
			// the operator's request, not a second operation. It is recorded only
			// while the operation waits: once it is activating or settled there
			// is nothing left to shorten, and the repeat answers with the
			// operation rather than writing a revision SetYield would refuse.
			if yield && !c.rec.Yield {
				if err := c.yieldPhaseRefusalLocked(); err != nil {
					return c.statusLocked(), nil
				}
				return c.applyYieldLocked()
			}
			return c.statusLocked(), nil
		}
		return c.statusLocked(), fmt.Errorf("%w: %q is draining towards %q", ErrDrainConflict, c.rec.RequestID, c.rec.Target.ID)
	}
	observed := uint64(0)
	if c.held {
		observed = c.rec.Revision
	}
	if observedRevision != observed {
		return c.statusLocked(), fmt.Errorf("%w: observed revision %d, this instance is at %d", ErrDrainStale, observedRevision, observed)
	}
	requestID := c.newID()
	if requestID == "" {
		return c.statusLocked(), errors.New("bridge: a drain operation could not be given an identity")
	}
	now := c.now().UTC()
	// The kind is part of the request: a hand-over or a full drain is what the
	// operation was asked for, given the agents running now, and an operator
	// reads it before anything waits (fast restart, R3).
	plan := c.planLocked(target)
	next := drainstate.Record{
		RequestID:    requestID,
		Phase:        drainstate.PhaseInstalling,
		SourceBootID: c.bootID,
		Target:       target,
		Previous:     previous,
		RequestedAt:  now,
		UpdatedAt:    now,
		Kind:         plan.Kind,
		FullReason:   plan.FullReason,
		Yield:        yield,
	}
	if c.held {
		// A retry is a new request linked to the outcome it retries, never a
		// reuse of its identity.
		next.PredecessorID = c.rec.RequestID
	}
	if err := c.commitLocked(observed, next, c.applyStartLocked); err != nil {
		return c.statusLocked(), err
	}
	return c.statusLocked(), nil
}

// SetYield records the operator's request to yield running Factory worker turns
// at a safe point on a drain already waiting (R5).
//
// It names the one operation, never "whatever is in flight", and it is
// idempotent: a repeat reports the operation without writing another revision. A
// yield cannot be unset — there is no argument that clears it — because the
// request exists to shorten a wait that has already started; withdrawing the
// drain is what takes it back.
//
// It is accepted while the operation waits (installing, draining or held at
// target_changed). Once it is activating or settled there is nothing left to
// shorten, and the refusal says so.
func (c *drainCoordinator) SetYield(instanceID, drainID string) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if !c.held || c.rec.RequestID != drainID {
		return c.statusLocked(), fmt.Errorf("%w: no drain %q on this instance", ErrDrainGone, drainID)
	}
	if err := c.yieldPhaseRefusalLocked(); err != nil {
		return c.statusLocked(), err
	}
	return c.applyYieldLocked()
}

// yieldPhaseRefusalLocked reports why the operation in flight cannot take a
// yield, or nil when it can. A yield only shortens a wait, so it is accepted
// while the operation waits and refused once it is activating or settled. Both
// entry points consult it, so a repeat of the request that started the drain
// agrees with SetYield about the same state.
func (c *drainCoordinator) yieldPhaseRefusalLocked() error {
	switch c.rec.Phase {
	case drainstate.PhaseInstalling, drainstate.PhaseDraining, drainstate.PhaseTargetChanged:
		return nil
	case drainstate.PhaseActivating, drainstate.PhaseActive:
		return fmt.Errorf("%w: drain %q is under way", ErrDrainActivating, c.rec.RequestID)
	case drainstate.PhaseWithdrawing, drainstate.PhaseWithdrawn:
		return fmt.Errorf("%w: drain %q is being withdrawn", ErrDrainWithdrawing, c.rec.RequestID)
	default:
		return fmt.Errorf("%w: drain %q settled as %q", ErrDrainGone, c.rec.RequestID, c.rec.Phase)
	}
}

// applyYieldLocked records the yield on the operation in flight. It is the one
// transition the two entry points share, so a repeat never writes a second
// revision and a settled operation never takes one.
func (c *drainCoordinator) applyYieldLocked() (contract.DrainStatus, error) {
	if c.rec.Yield {
		return c.statusLocked(), nil
	}
	next := c.nextRecordLocked(c.rec.Phase)
	next.Yield = true
	if err := c.commitLocked(c.rec.Revision, next, nil); err != nil {
		return c.statusLocked(), err
	}
	return c.statusLocked(), nil
}

// Supersede replaces the staged pair a waiting operation targets, in one durable
// commit, without opening admission (R7).
//
// A second build staged while a drain waits used to hold at `target_changed`
// until somebody withdrew and asked again — two drains, two thaws, and a factory
// that stopped in between. Merging three fixes in a row therefore cost three
// waits. Superseding is the one transition that retargets the operation that is
// already waiting.
//
// What it does and does not do:
//
//   - It is accepted while the operation waits: installing, draining, or held at
//     target_changed. Once it is activating or settled there is nothing left to
//     retarget, and the refusal says so.
//   - The target is replaced in one commit, so the record never holds half of
//     one pair and half of another. Every gate stays closed across the commit:
//     nothing thaws, nothing refreezes, and no owner is asked for its gate
//     again. That is why owner acknowledgements stay valid: a target change does
//     not change anyone's work.
//   - The phase is recomputed from the owners rather than carried over, so an
//     operation held at `target_changed` returns to waiting exactly where it was
//     — draining when every owner has installed its gate, installing otherwise —
//     and the hold's reason is cleared.
//   - The new pair is validated as Start validates it: it must name a pair, and
//     it must be the pair this instance can launch. A pair that is not the staged
//     pair on disk is refused rather than recorded, because the process that
//     comes up has to prove it is running those bytes.
//
// It never happens on its own: the daemon cannot tell whether one build descends
// from another, so only an operator or the deploy helper asks for it
// (docs/daemon/durable-restart-drain.md, "Operator workflow").
func (c *drainCoordinator) Supersede(instanceID, drainID string, target drainstate.Pair) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if !c.held || c.rec.RequestID != drainID {
		return c.statusLocked(), fmt.Errorf("%w: no drain %q on this instance", ErrDrainGone, drainID)
	}
	switch c.rec.Phase {
	case drainstate.PhaseInstalling, drainstate.PhaseDraining, drainstate.PhaseTargetChanged:
	case drainstate.PhaseActivating, drainstate.PhaseActive:
		return c.statusLocked(), fmt.Errorf("%w: drain %q is under way", ErrDrainActivating, drainID)
	case drainstate.PhaseWithdrawing:
		return c.statusLocked(), fmt.Errorf("%w: drain %q is being withdrawn", ErrDrainWithdrawing, drainID)
	default:
		return c.statusLocked(), fmt.Errorf("%w: drain %q settled as %q", ErrDrainGone, drainID, c.rec.Phase)
	}
	if strings.TrimSpace(target.ID) == "" {
		return c.statusLocked(), errors.New("bridge: a supersede needs a target pair")
	}
	if c.rec.Target.ID == target.ID {
		// Asking for the pair the operation already targets is the same request
		// arriving twice: it reports the operation rather than writing another
		// revision.
		return c.statusLocked(), nil
	}
	// The pair has to be the one this instance staged, for the same reason Start
	// takes its bytes from the catalog: the readiness report checks the running
	// executables against the digests the record carries.
	if c.verifyTarget != nil {
		if cause := c.verifyTarget(target); cause != nil {
			return c.statusLocked(), fmt.Errorf("%w: %w", ErrDrainTargetChanged, cause)
		}
	}
	next := c.nextRecordLocked(c.waitingPhaseLocked())
	next.Target = target
	next.Error = ""
	next.LaunchAttempt = false
	// The pair it was waiting for is recorded as superseded, so the one restart
	// that installed three fixes can say what it replaced.
	next.SupersededFrom = append(append([]string(nil), c.rec.SupersededFrom...), c.rec.Target.ID)
	// No effects: the owners keep the gates they installed and the answers they
	// gave, because a different pair does not change anyone's work.
	if err := c.commitLocked(c.rec.Revision, next, nil); err != nil {
		return c.statusLocked(), err
	}
	return c.statusLocked(), nil
}

// waitingPhaseLocked is the phase a waiting operation belongs in, recomputed from
// its owners: `draining` once the complete owner set has installed its gate, and
// `installing` until then. It is what a supersede returns an operation held at
// target_changed to, so the hold never leaves the operation in a phase its owners
// have moved past.
func (c *drainCoordinator) waitingPhaseLocked() string {
	if c.installedLocked() {
		return drainstate.PhaseDraining
	}
	return drainstate.PhaseInstalling
}

// Withdraw commits the withdrawal of one operation and thaws every owner.
//
// The withdrawal is committed before anything is asked of an owner: a client
// that loses the answer still finds the withdrawal recorded. Committing it
// voids every outstanding acknowledgement and suppresses the target, so the
// same pair is not picked up again by a passive activation, even across a
// restart. It settles in the same call when every owner is already accounted
// for — verified gone, or never registered — and otherwise stays `withdrawing`
// until each owner acknowledges that its gate is open again.
//
// It is idempotent: a repeat reports the state the first one reached. Once
// activation has committed, cancellation reports that activation is under way
// rather than withdrawing it.
func (c *drainCoordinator) Withdraw(instanceID, drainID string) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if !c.held || c.rec.RequestID != drainID {
		return c.statusLocked(), fmt.Errorf("%w: no drain %q on this instance", ErrDrainGone, drainID)
	}
	switch c.rec.Phase {
	case drainstate.PhaseActivating, drainstate.PhaseActive:
		return c.statusLocked(), fmt.Errorf("%w: drain %q is under way", ErrDrainActivating, drainID)
	case drainstate.PhaseWithdrawing, drainstate.PhaseWithdrawn:
		return c.statusLocked(), nil
	}
	next := c.nextRecordLocked(drainstate.PhaseWithdrawing)
	next.SuppressedTarget = c.rec.Target.ID
	// The committed withdrawal voids every acknowledgement: the effects of the
	// transition thaw the owners, whether the journal confirmed the write or the
	// record was reconciled to it.
	if err := c.commitLocked(c.rec.Revision, next, c.applyWithdrawingLocked); err != nil {
		return c.statusLocked(), err
	}
	if err := c.settleWithdrawalLocked(); err != nil {
		return c.statusLocked(), err
	}
	return c.statusLocked(), nil
}

// SettleWithdrawal commits `withdrawn` when nothing is left to thaw, and is a
// no-op otherwise.
//
// It is the second half of a withdrawal, for the callers that finish one
// without an acknowledgement to ride on: a start that restored a withdrawal an
// earlier process committed and could not settle, and a withdrawal whose owners
// were all reachable but none of which owed an answer. The settlement itself is
// the coordinator's — the same transition, with the same release of queued work
// — so a caller cannot settle an operation the record does not have.
func (c *drainCoordinator) SettleWithdrawal(instanceID string) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if err := c.settleWithdrawalLocked(); err != nil {
		return c.statusLocked(), err
	}
	return c.statusLocked(), nil
}

// settleWithdrawalLocked commits `withdrawn` once no owner is unresolved, and
// releases the queued work the bridge had reserved.
//
// The release is this process's own: a reservation that was held through the
// withdrawal stops holding anything, so the dispatcher that took it may run the
// work. Nothing about the release is recorded, and a completion that arrives
// afterwards is a no-op.
func (c *drainCoordinator) settleWithdrawalLocked() error {
	if !c.held || c.rec.Phase != drainstate.PhaseWithdrawing {
		return nil
	}
	for _, o := range c.owners {
		if o.gate != drainGateThawed && o.gate != drainGateExited {
			return nil
		}
	}
	return c.commitLocked(c.rec.Revision, c.nextRecordLocked(drainstate.PhaseWithdrawn), c.applyWithdrawnLocked)
}

// RegisterOwner records an owner's current process generation and returns it.
//
// Registering is how membership is built, and it is the call the bridge makes
// when it creates a child or attaches to one — before the child's viewer socket
// is exposed, so the work it can admit is already accounted for. Registering an
// owner that is already a member is how a recycled process is recorded: it
// receives a new generation, and the acknowledgement its predecessor gave is
// invalidated, so it cannot carry into the operation.
//
// The returned generation is what the owner must echo in every acknowledgement;
// it is this coordinator's to assign, so a caller never invents one and a
// delayed answer can always be told from a current one.
func (c *drainCoordinator) RegisterOwner(instanceID, owner, name, process string) (uint64, contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return 0, c.statusLocked(), err
	}
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(process) == "" {
		return 0, c.statusLocked(), errors.New("bridge: an owner needs an identity and a process")
	}
	c.ownerSeq++
	o := c.owners[owner]
	if o == nil {
		o = &drainOwner{id: owner}
		c.owners[owner] = o
		// A set that grew is not the set that was declared complete: an owner the
		// caller has just discovered was not covered by the seal, so the
		// activation decision has to wait until discovery finishes again.
		c.ownersComplete = false
	}
	o.name, o.process, o.generation = name, process, c.ownerSeq
	// A registration installs a gate only while an operation is being drained.
	// Once the record has settled there is nothing to install for: the request
	// is over, admission is open, and the fleet takes no acknowledgement from a
	// settled phase at all (fleetDrain.ackLocked), so a gate reset to
	// "installing" here would never advance again. That is what a running daemon
	// reported after an activation: every owner the new incarnation
	// re-registered sat at "installing" for the life of the process, and the
	// operation claimed holds it did not have. The gate a process that starts
	// under a settled record holds is open, which is the state the fleet records
	// for one it reopens (fleetDrain.reopen). A later request resets every owner
	// to "installing" itself (applyStartLocked), so nothing about the next
	// operation is lost by leaving it open here.
	if c.held && unsettledDrainPhase(contract.DrainPhase(c.rec.Phase)) {
		o.gate = drainGateInstalling
	} else {
		o.gate = drainGateThawed
	}
	o.running, o.waiting, o.needsPerson = 0, 0, 0
	o.detail, o.work = "", nil
	return o.generation, c.statusLocked(), nil
}

// AcknowledgeOwner records one owner's report about its gate.
//
// The report names an operation, a generation and a process, and all three have
// to be current: an answer to an earlier operation, from a replaced process, or
// from a generation the coordinator has moved past is ignored, because it says
// nothing about the work that is running now. A report that is current is
// recorded even when it does not move the phase, so the blockers a screen shows
// are what the owner last said.
//
// Two transitions ride on an acknowledgement, and both are committed before
// they are reported: `draining` once every registered owner has installed its
// gate, and `withdrawn` once every owner has acknowledged its thaw or been
// verified gone. A journal that cannot write refuses the acknowledgement and
// leaves the phase where the record has it.
func (c *drainCoordinator) AcknowledgeOwner(instanceID string, ack drainOwnerAck) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if !c.held || ack.DrainID == "" || ack.DrainID != c.rec.RequestID {
		return c.statusLocked(), fmt.Errorf("%w: %q belongs to another operation", ErrDrainIgnored, ack.Owner)
	}
	o, ok := c.owners[ack.Owner]
	if !ok {
		return c.statusLocked(), fmt.Errorf("%w: %q is not a registered owner", ErrDrainIgnored, ack.Owner)
	}
	if ack.Generation != o.generation {
		return c.statusLocked(), fmt.Errorf("%w: %q answered as generation %d, it is at %d", ErrDrainIgnored, ack.Owner, ack.Generation, o.generation)
	}
	if ack.Process != o.process {
		return c.statusLocked(), fmt.Errorf("%w: %q answered from process %q, it is running %q", ErrDrainIgnored, ack.Owner, ack.Process, o.process)
	}
	if !knownDrainGate(ack.Gate) {
		return c.statusLocked(), fmt.Errorf("bridge: %q is not a drain gate", ack.Gate)
	}
	o.gate = ack.Gate
	o.running, o.waiting = nonNegative(ack.Running), nonNegative(ack.Waiting)
	o.needsPerson = min(nonNegative(ack.NeedsPerson), o.waiting)
	o.detail, o.work = ack.Detail, ack.Work
	o.carriedOver = ack.CarriedOver

	switch c.rec.Phase {
	case drainstate.PhaseInstalling:
		if !c.installedLocked() {
			return c.statusLocked(), nil
		}
		if err := c.commitLocked(c.rec.Revision, c.nextRecordLocked(drainstate.PhaseDraining), nil); err != nil {
			return c.statusLocked(), err
		}
	case drainstate.PhaseWithdrawing:
		if err := c.settleWithdrawalLocked(); err != nil {
			return c.statusLocked(), err
		}
	}
	return c.statusLocked(), nil
}

// installedLocked reports whether the complete owner set has installed its gate
// for the operation: it is sealed, waiting for work to cross a boundary, or
// verified gone. An owner that has not answered is not installed.
//
// An owner set the caller has not declared complete is not installed either,
// however quiet it is: a coordinator that has registered nobody yet cannot tell
// "no owners exist" from "discovery has not finished", and reading that silence
// as an empty set is what would let an activation tear down live work.
func (c *drainCoordinator) installedLocked() bool {
	if !c.ownersComplete {
		return false
	}
	for _, o := range c.owners {
		if o.gate == drainGateInstalling {
			return false
		}
	}
	return true
}

// SealOwners declares the owner set complete: the caller has registered every
// work owner it has — every child, every open terminal, every operation it has
// admitted — and nothing it has not registered can still admit work.
//
// It is the explicit call the final decision needs. Requiring acknowledgement from
// "every registered owner" is vacuous while no owner is registered, which is
// exactly the state a restarted daemon is in until owner discovery finishes; an
// activation asked in that window would otherwise commit with an empty set and
// tear down live work. The seal is taken under this lock, so it cannot interleave
// with a registration or a gate install: after it returns, every owner the caller
// found is a member, and registering one it missed clears the seal again rather
// than leaving an owner nobody counted.
//
// It also commits `draining` when the set it seals has already installed every
// gate, because sealing can be the last thing an installing operation was waiting
// for.
func (c *drainCoordinator) SealOwners(instanceID string) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	c.ownersComplete = true
	if c.held && c.rec.Phase == drainstate.PhaseInstalling && c.installedLocked() {
		if err := c.commitLocked(c.rec.Revision, c.nextRecordLocked(drainstate.PhaseDraining), nil); err != nil {
			return c.statusLocked(), err
		}
	}
	return c.statusLocked(), nil
}

// ReserveRoot admits one operation the bridge is about to hand to an owner —
// a child it is creating, a prompt it is about to deliver — and returns the
// reservation that accounts for it.
//
// It is taken before the first side effect, so work that wins admission while a
// drain is installing is still counted: the coordinator sees the reservation
// before it sees the work, and activation waits for the completion that says
// the owner has it. Completing it (CompleteReservation) or withdrawing the
// operation releases it; nothing else does.
func (c *drainCoordinator) ReserveRoot(instanceID, owner string) (drainReservation, contract.DrainStatus, error) {
	return c.reserve(instanceID, drainReserveRoot, "", owner, false)
}

// ReserveCarriedRoot is ReserveRoot for work that runs inside a socket-served
// agent rather than in the bridge: a Factory worker's turn (fast restart, R3,
// Decision 3).
//
// The reservation is taken exactly as any other — it is the bridge's proof that
// the work was admitted, and it is released only once its outcome is recorded —
// but a hand-over does not wait for it, because the agent it runs in keeps
// running across the re-exec and the next daemon picks the turn up. A full drain
// waits for it as before: a daemon that is stopping should not leave a turn
// running in a process it is about to end with nobody to collect it.
func (c *drainCoordinator) ReserveCarriedRoot(instanceID, owner string) (drainReservation, contract.DrainStatus, error) {
	return c.reserve(instanceID, drainReserveRoot, "", owner, true)
}

// ReserveTransfer admits a continuation crossing owners: the live parent holds
// the reservation from before it dispatches, and releases it only once the
// destination has registered the work or confirmed it was refused before
// admission.
//
// In the same serialized step the destination's acknowledgement is invalidated,
// because an owner that reported empty a moment ago is not empty now. A
// destination that had sealed its gate is waiting again, so a stale empty
// acknowledgement cannot permit activation while the continuation is in flight.
func (c *drainCoordinator) ReserveTransfer(instanceID, parent, owner string) (drainReservation, contract.DrainStatus, error) {
	return c.reserve(instanceID, drainReserveTransfer, parent, owner, false)
}

// ReserveBridge admits one bridge-run factory effect — a seed, a publish, a pull
// request's creation, a stack or a restack — while a longer blocker holds the
// drain.
//
// These are the effects the bridge runs itself, in seconds: a push, a merge, a
// `gh` call. Holding every one of them for the length of a worker turn stops the
// whole factory for half an hour, and holding a push also holds the CI run it
// would start, which is often the longest wait an item has
// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
//
// The rule is one decision under the lock, so it cannot race with activation:
//
//   - while any blocker other than a bridge reservation holds the operation — a
//     worker turn, an agent's work, an owner still installing its gate, or owner
//     discovery that has not finished — the effect is admitted, and its
//     reservation holds activation for its own seconds;
//   - once every remaining blocker is a bridge reservation, it is refused, so a
//     stream of short effects cannot postpone activation;
//   - an operation that has committed past waiting (activating, withdrawing)
//     refuses it as the closed gate always did.
//
// It is never the way a worker turn is admitted: a turn goes through
// ReserveRoot or ReserveTransfer, which the gate refuses as before.
func (c *drainCoordinator) ReserveBridge(instanceID, owner string) (drainReservation, contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return drainReservation{}, c.statusLocked(), err
	}
	if !c.bridgeEffectAdmittedLocked() {
		return drainReservation{}, c.statusLocked(), fmt.Errorf("%w: %s", ErrDrainGateClosed, owner)
	}
	return c.reserveLocked(drainReserveBridge, "", owner, false)
}

// bridgeEffectAdmittedLocked is the R6 decision itself: whether one more
// bridge-run effect may start now.
func (c *drainCoordinator) bridgeEffectAdmittedLocked() bool {
	if !c.held {
		return true
	}
	switch c.rec.Phase {
	case drainstate.PhaseInstalling, drainstate.PhaseDraining, drainstate.PhaseTargetChanged:
		// The operation is waiting for work, and what it waits for is what
		// decides: a short effect is admitted only while something longer holds
		// it.
		return c.longerHoldLocked()
	case drainstate.PhaseWithdrawing, drainstate.PhaseActivating:
		// Past the point where new work may start: the gate is shut for its own
		// reason, and no shorter blocker makes admitting an effect safe.
		return false
	}
	// Settled: admission is open again, and the ordinary gate decides — which
	// is also what a daemon with no operation in flight does.
	return true
}

// longerHoldLocked reports whether something other than bridge-run work would
// still hold activation after one more short effect is admitted.
//
// An owner that has not sealed its gate is a longer hold — a turn, a watch, a
// command, or a gate still being installed — and so is owner discovery that has
// not finished, because that state cannot tell an idle daemon from one it has
// not looked at. A reservation that is not a bridge reservation is a hold too:
// an admitted operation that has not reached its owner, or a continuation in
// flight.
func (c *drainCoordinator) longerHoldLocked() bool {
	if !c.ownersComplete {
		return true
	}
	// Under a hand-over, an owner whose work is carried no longer holds
	// activation, so it is not a longer hold either: otherwise a stream of short
	// bridge effects would keep being admitted against work that is not going to
	// be waited for, and each one would postpone the swap by its own seconds
	// (fast restart, R3, Decision 3).
	handover := c.planLocked(c.rec.Target).Kind == drainstate.KindHandover
	for _, o := range c.owners {
		switch o.gate {
		case drainGateSealed, drainGateExited, drainGateThawed:
		default:
			if handover && o.gate == drainGateWaiting && o.carriedOver {
				continue
			}
			return true
		}
	}
	for _, r := range c.reservations {
		if r.Kind == drainReserveBridge {
			continue
		}
		if handover && r.Carried {
			continue
		}
		return true
	}
	return false
}

// reserve takes one reservation under the lock, and is the only path that adds
// one.
func (c *drainCoordinator) reserve(instanceID, kind, parent, owner string, carried bool) (drainReservation, contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return drainReservation{}, c.statusLocked(), err
	}
	return c.reserveLocked(kind, parent, owner, carried)
}

// reserveLocked takes one reservation, for callers that already hold the lock
// and have checked the instance.
func (c *drainCoordinator) reserveLocked(kind, parent, owner string, carried bool) (drainReservation, contract.DrainStatus, error) {
	id := c.newID()
	if id == "" {
		return drainReservation{}, c.statusLocked(), errors.New("bridge: a reservation could not be given an identity")
	}
	r := drainReservation{ID: id, Kind: kind, Owner: owner, Parent: parent, Carried: carried, At: c.now().UTC()}
	if o, ok := c.owners[owner]; ok {
		r.Generation = o.generation
	}
	// The tag names the operation an admission belongs to, and only an unsettled
	// one does: a settled record holds no gate open (busy() has reopened
	// admission), so work taken under it was admitted after that operation
	// finished and is not its work. Tagging it with the settled request would
	// report this process's admissions as that operation's leftovers.
	if c.held && unsettledDrainPhase(contract.DrainPhase(c.rec.Phase)) {
		r.DrainID = c.rec.RequestID
	}
	c.reservations[r.ID] = &r
	// Any reservation handed to an owner invalidates what that owner last said
	// about its gate, whatever the kind: an owner that reported itself sealed and
	// empty a moment ago is neither now, and its acknowledgement must not outlive
	// the reservation that contradicts it. It is not only a continuation that
	// contradicts it — a root reservation hands the owner work it has not
	// registered yet, and if the acknowledgement survived that, activation would
	// see a sealed owner with no reservation and commit while the work runs.
	//
	// The owner's next report after registering the work re-seals it, so the
	// invalidation costs one report rather than a stuck drain.
	if o, ok := c.owners[owner]; ok && (o.gate == drainGateSealed || o.gate == drainGateWaiting) {
		o.gate = drainGateWaiting
		o.waiting++
		o.detail = reservationDetail(r)
	}
	return r, c.statusLocked(), nil
}

// CompleteReservation releases one reservation, by its opaque ID.
//
// Completion is idempotent: a completion that arrives twice, or after a
// withdrawal released the reservation, is a no-op rather than an error, so a
// client that lost the answer can safely repeat it. An ambiguous transfer is
// not completed at all — it stays a blocker until somebody can say where the
// work went.
// CarryReservation marks one admission's reservation as work a hand-over moves
// rather than waits for (fast restart, R3, Decision 3).
//
// The reservation itself stays, and the work it accounts for is still owned
// until its outcome is recorded: only what a *hand-over* decides changes. A full
// drain waits for it exactly as before, which is why this is a mark and never a
// release. It is taken when the work it admits has begun running inside an agent
// that outlives the daemon — before that it is a process being created, which a
// re-exec ends.
func (c *drainCoordinator) CarryReservation(instanceID, reservationID string) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if r, ok := c.reservations[reservationID]; ok {
		r.Carried = true
	}
	return c.statusLocked(), nil
}

func (c *drainCoordinator) CompleteReservation(instanceID, reservationID string) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	delete(c.reservations, reservationID)
	return c.statusLocked(), nil
}

// waitingDrainPhase reports whether phase is an operation still waiting on its
// owners, and so one a build that changed can still hold. It is the set a
// target re-read is made for: an operation that is activating has committed, and
// a settled one has nothing left to refuse.
func waitingDrainPhase(phase string) bool {
	return phase == drainstate.PhaseInstalling || phase == drainstate.PhaseDraining
}

// holdChangedTargetLocked re-reads the build the operation recorded and, when it
// is no longer the pair on disk, commits `target_changed` and refuses.
//
// It is the design's rule made durable: "a second build appearing at the
// installed path before activation puts the request on hold for an explicit
// retarget or withdrawal" (docs/daemon/durable-restart-drain.md, "Durability and
// failed activation"). It never retargets — the record keeps the pair the
// operator asked for — and admission stays closed for the hold. Only a
// withdrawal or a fresh explicit request moves the operation off it.
//
// A hold the journal would not accept is reported as the commit's own failure,
// never as this refusal: an unacknowledged transition is not a state the record
// holds, and the operation must not report a phase it never reached.
func (c *drainCoordinator) holdChangedTargetLocked() (contract.DrainStatus, error) {
	if c.verifyTarget == nil {
		return c.statusLocked(), nil
	}
	cause := c.verifyTarget(c.rec.Target)
	if cause == nil {
		return c.statusLocked(), nil
	}
	next := c.nextRecordLocked(drainstate.PhaseTargetChanged)
	// The record carries why it holds and what an operator does next, so an
	// offline reader — `marshal daemon status` with the socket down — reports the
	// change rather than a bare phase.
	next.Error = drainTargetChangedReason + "; " + drainTargetChangedAction
	if err := c.commitLocked(c.rec.Revision, next, nil); err != nil {
		return c.statusLocked(), err
	}
	return c.statusLocked(), fmt.Errorf("%w: %w", ErrDrainTargetChanged, cause)
}

// ObserveTarget re-reads the build a waiting operation recorded and holds the
// operation at `target_changed` when it is no longer the pair on disk.
//
// It is what turns "a second build appeared" into a recorded phase before anybody
// asks for an activation: the hold is a state of the operation, not a side effect
// of the attempt that discovered it, and an operator watching a host has to see
// it while the drain is still merely waiting (RunDrainTargetWatch calls this). It
// is not a way to change the target, and an operation that is not waiting —
// activating, or settled in any phase — is left exactly as it is.
func (c *drainCoordinator) ObserveTarget(instanceID string) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if !c.held || !waitingDrainPhase(c.rec.Phase) {
		return c.statusLocked(), nil
	}
	return c.holdChangedTargetLocked()
}

// TryActivate is the final barrier: it commits `activating` only for the exact
// target the operation recorded, with every registered owner sealed or verified
// gone and no reservation outstanding.
//
// The decision is one serialized step, which is what makes activation and
// withdrawal produce exactly one committed outcome: whichever takes the lock
// first commits, and the other is refused with the state the winner committed.
// A refusal names what is holding it in the returned status, and gates stay
// closed afterwards — teardown happens behind this barrier, never before it.
func (c *drainCoordinator) TryActivate(instanceID, drainID, targetID string) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if !c.held || c.rec.RequestID != drainID {
		return c.statusLocked(), fmt.Errorf("%w: no drain %q on this instance", ErrDrainGone, drainID)
	}
	switch c.rec.Phase {
	case drainstate.PhaseActivating, drainstate.PhaseActive:
		return c.statusLocked(), fmt.Errorf("%w: drain %q is under way", ErrDrainActivating, drainID)
	case drainstate.PhaseWithdrawing:
		return c.statusLocked(), fmt.Errorf("%w: drain %q is being withdrawn", ErrDrainWithdrawing, drainID)
	case drainstate.PhaseWithdrawn, drainstate.PhaseFailed, drainstate.PhaseOverridden, drainstate.PhaseTargetChanged:
		return c.statusLocked(), fmt.Errorf("%w: drain %q settled as %q", ErrDrainGone, drainID, c.rec.Phase)
	}
	// Only the build this operation validated may be activated: a target that
	// says the same version but is another pair is still another build.
	if targetID != c.rec.Target.ID {
		return c.statusLocked(), fmt.Errorf("%w: activation names %q, the operation records %q", ErrDrainStale, targetID, c.rec.Target.ID)
	}
	// And the pair on disk is re-read before anything commits: a build that
	// changed after the request holds the operation at `target_changed` for an
	// explicit retarget or withdrawal. Nothing is ever launched from a path that
	// is no longer the bytes this operation validated, and the hold is recorded
	// here whether or not the owners are ready — the change is a fact about the
	// target, not about the work.
	if st, err := c.holdChangedTargetLocked(); err != nil {
		return st, err
	}
	// Safety is never inferred from silence. Until the caller has declared the
	// owner set complete, "no owner has failed to seal" is equally the state of a
	// coordinator that has registered nobody yet, so an empty set is refused
	// rather than read as an empty world.
	if !c.ownersComplete {
		return c.statusLocked(), fmt.Errorf("%w: no owner set has been sealed: owner discovery has not finished", ErrDrainNotReady)
	}
	// What a hand-over waits for is narrowed, and only a hand-over narrows it
	// (fast restart, R3, Decision 3): work that runs inside a socket-served agent
	// moves rather than ends, so it is carried over instead of waited for. The
	// agent still had to acknowledge its gate — an owner that never answered is
	// an owner nobody fenced — and everything the bridge itself is running still
	// holds, because a re-exec ends it.
	//
	// A full drain takes none of this: it waits for every owner and every
	// reservation exactly as the first version did.
	handover := c.planLocked(c.rec.Target).Kind == drainstate.KindHandover
	for _, o := range c.owners {
		switch o.gate {
		case drainGateSealed, drainGateExited:
			continue
		case drainGateWaiting:
			if handover && o.carriedOver {
				continue
			}
		}
		return c.statusLocked(), fmt.Errorf("%w: %q has not sealed its gate", ErrDrainNotReady, o.id)
	}
	outstanding := 0
	for _, r := range c.reservations {
		if handover && r.Carried {
			// A Factory worker turn, or any other admitted work that runs inside a
			// socket-served agent: the next daemon picks it up, so it is shown and
			// not waited for.
			continue
		}
		outstanding++
	}
	if outstanding > 0 {
		return c.statusLocked(), fmt.Errorf("%w: %d admission reservation(s) are outstanding", ErrDrainNotReady, outstanding)
	}
	if err := c.commitLocked(c.rec.Revision, c.nextRecordLocked(drainstate.PhaseActivating), nil); err != nil {
		return c.statusLocked(), err
	}
	return c.statusLocked(), nil
}

// waitingTarget is the pair the operation in flight asked for, and whether an
// operation is in flight at all: installing, or draining. It is what a driver
// reads to know there is a decision to take, and which build it is about.
func (c *drainCoordinator) waitingTarget() (drainstate.Pair, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.held || !waitingDrainPhase(c.rec.Phase) {
		return drainstate.Pair{}, false
	}
	return c.rec.Target, true
}

// quietHold says why an operation that lists no blocker has not activated, in
// the operator's terms, and what that person does about it. It is meant for an
// operation that is installing or draining with an empty blocker list: the list
// is what an owner reported, and an empty one does not mean nothing holds the
// operation.
func (c *drainCoordinator) quietHold() (reason, action string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.ownersComplete:
		return "this daemon has not finished finding the work owners it has, so it cannot yet tell an idle daemon from one it has not looked at",
			"Nothing: the owner set is sealed once discovery finishes. If this stays, withdraw the drain and restart the daemon."
	case len(c.reservations) > 0:
		return fmt.Sprintf("%d admitted operation(s) have not reached a work owner yet", len(c.reservations)),
			"Nothing: activation follows once each reaches its owner."
	default:
		return "every owner is sealed and nothing is reserved: the drain is ready, and activates at the daemon's next restart sweep (every " + restartSweepInterval.String() + ")",
			"Nothing: activation follows by itself. If it does not, read the daemon's log for the refusal."
	}
}

// nonNegative keeps a reported count from going backwards: a negative count is
// a broken report, and zero is the only honest reading of it.
func nonNegative(n int) int {
	if n < 0 {
		return 0
	}
	return n
}
