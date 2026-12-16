package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	ErrCapExceeded    = errors.New("bridge: client cap exceeded")
	ErrRepoNotAllowed = errors.New("bridge: repo not allowed for this client")
)

// pendingTTL is how long an unconfirmed submission survives.
const pendingTTL = 24 * time.Hour

// The drain gate's own vocabulary.
//
// Independently submitted work — a scheduled or manual run, an inbound MCP or
// HTTP submission, a recipe dispatch, the issue poller's next issue, a retained
// agent the start-up recovery would restore — passes through intakeAdmission
// before its first side effect. The gate is the fleet's drain account, which is
// the coordinator's decision: while a drain is in flight, no fresh start is
// admitted, and work that has not been admitted leaves no cursor advanced, no
// capacity taken and no dispatch claimed behind it.
//
// Work that already has a durable record is not a fresh start: the gate answers
// with that record so the caller reconciles its outcome instead of starting it
// again. This is what makes a retry under one request id one piece of work.
const (
	// intakeCodeDraining is the refusal code a deferred operation answers with.
	// It is the code acpwire.CodeDraining puts on the wire for the same
	// decision at an owner (internal/acpwire/drain.go); web/ may not import it,
	// so the string is repeated here rather than shared.
	intakeCodeDraining = "daemon_draining"

	// The surfaces an independently submitted operation comes from. The
	// surface is part of the gate's key, so two surfaces can never resolve to
	// one another's records.
	intakeSurfaceSubmission = "submission"
	intakeSurfaceApproval   = "approval"
	intakeSurfaceSchedule   = "schedule"
	intakeSurfaceRecipe     = "recipe"
	intakeSurfacePoll       = "poll"
	intakeSurfaceRecovery   = "recovery"

	// The bridge's own side effects. Each is work the bridge starts itself — a
	// Factory effect turning from prepared into dispatched, the dependent worker
	// prompt a settled delegated turn hands back, an environment build, an
	// external-agent install, an assignment sent to another host — rather than an
	// operation a client submitted. They take their reservations through the same
	// coordinator and answer the same typed refusal, so a drain fences them where
	// they stand and one that already started keeps its owner blocked until its
	// outcome is durable.
	intakeSurfaceFactory      = "factory"
	intakeSurfaceContinuation = "continuation"
	intakeSurfaceBuild        = "build"
	intakeSurfaceInstall      = "install"
	intakeSurfacePeer         = "peer"

	// intakeHeldStatus is the status a held submission answers with. It is
	// deliberately not "pending": that status is work waiting for a human,
	// and a held entry is work waiting for the drain to settle. A client that
	// knows only the old statuses renders it as neither.
	intakeHeldStatus = "held"

	// intakeHoldName is the held-intake journal in the daemon's private state
	// directory. It is a sibling of the coordinator store and the factory
	// journal, and private for the same reason: a held submission names what a
	// client asked for.
	intakeHoldName    = "intake-held.json"
	intakeHoldVersion = 1
)

// ErrIntakeDraining is what a deferred operation unwraps to. The typed refusal
// (intakeRefusal) carries the drain and instance it was deferred by; this
// sentinel is what a caller branches on when it does not need them.
var ErrIntakeDraining = errors.New("bridge: the daemon is draining, so new work is deferred")

// errHeldIntakeUnreadable is what a held-intake journal that cannot be read
// unwraps to. It is not "nothing is held": a daemon that cannot read its queue
// cannot say whether the request it is looking at is already in it, and starting
// the work on that silence is how one submission becomes two
// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
var errHeldIntakeUnreadable = errors.New("bridge: the held intake journal cannot be read")

// intakeKey is one independently submitted operation's identity for the gate:
// the surface it came from and the idempotency key that surface already uses.
// The same key twice is the same operation, which is what lets a repeated
// request resolve to the record the first one left.
type intakeKey struct {
	Surface string
	ID      string
}

func (k intakeKey) String() string { return k.Surface + ":" + k.ID }

// intakeRefusal is the typed daemon_draining answer: the operation was refused
// before its first side effect, and the same request succeeds once the drain
// settles, so the caller keeps its draft and retries.
type intakeRefusal struct {
	// Code is intakeCodeDraining, so a client can branch on it without
	// parsing prose.
	Code string
	// Surface is the intake surface that was refused.
	Surface string
	// DrainID and InstanceID name the drain that deferred it.
	DrainID    string
	InstanceID string
}

func (e *intakeRefusal) Error() string {
	return fmt.Sprintf("bridge: %s (%s): %s is deferred until drain %s on %s settles",
		e.Code, ErrIntakeDraining, e.Surface, e.DrainID, e.InstanceID)
}

// Unwrap makes errors.Is(err, ErrIntakeDraining) answer for the typed refusal.
func (e *intakeRefusal) Unwrap() error { return ErrIntakeDraining }

// intakeAdmission is root admission's answer for one key.
//
// Exactly one of the three outcomes is set:
//
//   - start: the work is admitted, and the start records the reservation it was
//     admitted with — or, on the one build that has no coordinator installed,
//     that there was no account to reserve with. Nothing else reads as
//     admitted: a gate whose account cannot record a start answers with the
//     refusal (see admitIntake), never with an admission that accounts for
//     nothing.
//   - PendingID: a durable record this key already resolves to. The caller
//     reconciles that record's outcome and starts nothing.
//   - Held: the gate deferred a fresh start, and the typed refusal says by what.
type intakeAdmission struct {
	Held      bool
	PendingID string
	Refusal   *intakeRefusal
	start     intakeStart
}

// intakeStart is what admits one start: the reservation the fleet's drain
// account holds for it and the account holding it, or the explicit fact that
// this fleet keeps no account at all. Its zero value admits nothing, so an
// admission that lost its reservation cannot read as admitted.
type intakeStart struct {
	res   *drainReservation
	drain *fleetDrain
	// detached says this fleet has no coordinator installed, so there is no
	// account to reserve with and no drain that could activate over the work.
	// It is the only unreserved admitted start, and only admitIntake sets it.
	detached bool
}

// started reports whether the admission lets its caller start the work.
func (a intakeAdmission) started() bool {
	return a.start.res != nil || a.start.detached
}

// admitDetached is the admission of a fleet with no coordinator installed: every
// start is admitted, and there is no account to give anything back to.
func admitDetached() intakeAdmission {
	return intakeAdmission{start: intakeStart{detached: true}}
}

// admitReserved is the admission of a start the fleet's account has recorded.
func admitReserved(d *fleetDrain, res *drainReservation) intakeAdmission {
	return intakeAdmission{start: intakeStart{drain: d, res: res}}
}

// released completes the reservation the admission took.
func (a intakeAdmission) released() {
	if a.start.res == nil || a.start.drain == nil {
		return
	}
	a.start.drain.finish(a.start.res)
}

// carried marks the admission's reservation as work a hand-over moves rather
// than waits for (fast restart, R3, Decision 3).
//
// It is taken once the work this admission guards has reached an agent that
// outlives the daemon. It never releases: the reservation still accounts for the
// work until its outcome is recorded, so a full drain waits for it as it always
// did, and a fleet with no coordinator has nothing to mark.
func (a intakeAdmission) carried() {
	if a.start.res == nil || a.start.drain == nil {
		return
	}
	a.start.drain.carry(a.start.res)
}

// admitIntake is root admission: it decides, before the first side effect of
// one independently submitted operation, whether it may start, whether its work
// is already recorded, or whether it has to wait.
//
// The decision reads the fleet's drain account, which reads the coordinator's
// committed record: a build with no coordinator installed admits everything, as
// it did before this gate existed, and says so with admitDetached.
//
// A coordinator that is installed and open decides twice. Its gate may be shut,
// which is the refusal a drain produces; and its account may be unable to record
// the reservation this start needs, which is the same refusal — the work cannot
// be accounted for, so it must not start. The two are deliberately one document:
// the caller keeps its draft and retries either way, and the work it defers is
// left durably queued by the surfaces that have an intake queue.
func (f *Fleet) admitIntake(key intakeKey) (intakeAdmission, error) {
	// Work that is already recorded is not a fresh start. Only the surface
	// with a durable intake queue records work this way, so no other surface
	// can resolve to one.
	if key.Surface == intakeSurfaceSubmission {
		rec, ok, err := f.heldIntake(key)
		switch {
		case errors.Is(err, errHeldIntakeUnreadable):
			// The journal that says whether this request is already queued
			// cannot be read. Treating that as "not held" is what starts the
			// same work twice — once from the receipt the caller never got, and
			// once now — so the request is refused instead, and the client keeps
			// its draft (docs/daemon/durable-restart-drain.md, "Work that gets to
			// finish").
			slog.Default().Warn("webbridge: the held intake journal cannot be read, so a submission is refused",
				"surface", key.Surface, "key", key.ID, "err", err)
			refusal := f.drainOwners().refusal(key.Surface)
			return intakeAdmission{Held: true, Refusal: refusal}, refusal
		case ok:
			return intakeAdmission{
				Held:      true,
				PendingID: rec.ID,
				Refusal:   &intakeRefusal{Code: intakeCodeDraining, Surface: key.Surface, DrainID: rec.DrainID, InstanceID: rec.InstanceID},
			}, nil
		}
	}
	d := f.drainOwners()
	if d == nil {
		return admitDetached(), nil
	}
	if d.busy() {
		refusal := d.refusal(key.Surface)
		return intakeAdmission{Held: true, Refusal: refusal}, refusal
	}
	res, err := d.intake(key)
	if err != nil {
		// The gate is open and its account could not record this start. Work
		// that starts now is work the drain cannot see, so it is refused in the
		// same terms as a closed gate, and a surface with a queue keeps it
		// durably for the release that can run it.
		refusal := d.refusal(key.Surface)
		slog.Default().Warn("webbridge: intake could not be reserved, so it is refused",
			"surface", key.Surface, "key", key.ID, "err", err)
		return intakeAdmission{Held: true, Refusal: refusal}, refusal
	}
	return admitReserved(d, res), nil
}

// intakeGateClosed reports whether a drain is holding admission. It is the
// coarse check the periodic surfaces use: a poller, a scheduler tick or a
// recovery pass that finds it closed does nothing at all, so no cursor moves
// and no capacity is taken for work that cannot start.
func (f *Fleet) intakeGateClosed() bool {
	d := f.drainOwners()
	return d != nil && d.busy()
}

// recoveryGateClosed reports whether a drain defers the restore of retained
// records. It is intakeGateClosed without a hand-over's opening fence.
//
// That fence keeps *new work* out until the carried agents' gates are open, and
// it is the reason the order in a hand-over is reattach-then-open (fast restart,
// R3, Decision 4). Retained records are not new work: restoring them is how this
// process reconnects to the agents it must open, so deferring them on the fence
// they exist to lift would be a daemon that never admits anything again. A drain
// that has not settled still defers the whole pass, exactly as before.
func (f *Fleet) recoveryGateClosed() bool {
	d := f.drainOwners()
	if d == nil {
		return false
	}
	if d.closing.Load() {
		return true
	}
	return unsettledDrainPhase(d.c.Status().Phase)
}

// admissionClosed is the gate a fresh bridge-owned launch answers with: nil
// while admission is open, and the typed refusal once a drain holds it.
//
// It is the check every launch path takes before its first side effect, and the
// one the surfaces above share, so a Factory effect, a build, an install and an
// outgoing assignment are all fenced by the same decision rather than by four
// copies of it. The phase is deliberately the busy set: withdrawal keeps the
// gate shut until it settles, and activation keeps it shut through teardown.
func (d *fleetDrain) admissionClosed(surface string) error {
	if d == nil || !d.busy() {
		return nil
	}
	return d.refusal(surface)
}

// refusal is the typed daemon_draining answer for a surface the gate will not
// admit through. It names the operation in flight, if one is, and the instance
// that owns the decision, which is what the caller renders as "waiting on
// drain X". The same document answers a start the gate's account cannot record:
// whatever kept it from being accounted for, the work must not begin, and the
// caller's next move is the same — keep the draft and retry.
func (d *fleetDrain) refusal(surface string) *intakeRefusal {
	st := d.c.Status()
	return &intakeRefusal{Code: intakeCodeDraining, Surface: surface, DrainID: st.OperationID, InstanceID: st.InstanceID}
}

// admitEffect is the shared start of one bridge-owned side effect that is not an
// independently submitted operation: a Factory effect turning from prepared into
// dispatched, an environment build, an external-agent install.
//
// It reserves the launch before its first side effect and reports the
// reservation that keeps the coordinator waiting until its outcome is durable.
// A drain that is installing or draining refuses it here, which is what makes
// "no new dispatch after fencing" true for work the bridge starts on its own:
// the caller leaves its effect prepared, or answers the route with a retryable
// refusal, and nothing is written.
//
// A bridge with no coordinator installed admits everything and reserves nothing,
// which is what keeps a build with the gate detached behaving as it always did.
func (f *Fleet) admitEffect(key intakeKey) (*drainReservation, error) {
	d := f.drainOwners()
	if err := d.admissionClosed(key.Surface); err != nil {
		return nil, err
	}
	if d == nil {
		// No coordinator installed: nothing to reserve with, so nothing a drain
		// could activate over. The effect starts unaccounted, as it always did.
		return nil, nil
	}
	return d.intake(key)
}

// admitCarriedEffect is admitEffect for work that runs inside a socket-served
// agent rather than in the bridge: a Factory worker's turn (fast restart, R3).
//
// The reservation is the same one, taken the same way and released the same way;
// what differs is that a hand-over does not wait for it, because the agent it
// runs in keeps running across the re-exec and the next daemon picks the turn up.
// A full drain waits for it exactly as before.
func (f *Fleet) admitCarriedEffect(key intakeKey) (*drainReservation, error) {
	d := f.drainOwners()
	if err := d.admissionClosed(key.Surface); err != nil {
		return nil, err
	}
	if d == nil {
		// No coordinator installed: nothing to reserve with, so nothing a drain
		// could activate over.
		return nil, nil
	}
	return d.intakeCarried(key)
}

// admitShortEffect is admitEffect for one bridge-run Factory effect: a seed, a
// publish, a pull request's creation, a stack or a restack. These are the
// effects the bridge runs itself, in seconds, and a restart drain keeps
// admitting them while something longer holds it (R6).
//
// Outside a drain it is admitEffect exactly: the same reservation, named the
// same way, so nothing about an undrained factory changes. Under a drain the
// decision is the coordinator's, taken under its own lock together with the
// reservation, so admission cannot race with activation: a short effect admitted
// a moment before activation commits is a reservation activation waits for.
//
// A refusal is the ordinary typed refusal — the caller leaves the effect
// prepared and retries after the drain — and it is the answer for the two cases
// where the factory must wait: the drain's only remaining work is bridge-run
// effects, and the operation has committed past waiting.
func (f *Fleet) admitShortEffect(key intakeKey, kind string) (*drainReservation, error) {
	d := f.drainOwners()
	if d == nil {
		return nil, nil
	}
	if !d.busy() {
		// No drain in flight: the effect is admitted and accounted for exactly
		// as any other bridge-owned side effect always was.
		return f.admitEffect(key)
	}
	res, err := d.bridgeReserved(bridgeEffectOwnerPrefix + kind + "/" + key.ID)
	if err != nil {
		slog.Default().Warn("webbridge: a bridge-run factory effect was refused by the drain",
			"surface", key.Surface, "key", key.ID, "kind", kind, "err", err)
		return nil, d.refusal(key.Surface)
	}
	return res, nil
}

// bridgeReserved takes the reservation one bridge-run effect holds, letting the
// coordinator make the admission decision and the recording in one serialized
// step.
func (d *fleetDrain) bridgeReserved(owner string) (*drainReservation, error) {
	if d == nil {
		return nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closing.Load() {
		// This process has decided to restart, so the work would be ended by the
		// shutdown rather than finished: the same refusal a closed gate gives.
		return nil, fmt.Errorf("%w: this daemon has decided to restart", ErrDrainGateClosed)
	}
	res, _, err := d.c.ReserveBridge(d.inst, owner)
	if err != nil {
		return nil, err
	}
	if res.ID == "" {
		return nil, errors.New("bridge: the account answered no reservation for a bridge-run effect")
	}
	return &res, nil
}

// admitTransfer is admitEffect for a continuation that crosses to an owner: a
// Factory continuation going back to the worker that handed the turn back, or an
// assignment sent to another daemon's host.
//
// It uses the coordinator's transfer rule, so the destination's empty
// acknowledgement is invalidated in the same serialized step the reservation is
// taken: an owner that reported itself settled a moment ago is not counted as
// settled while the continuation is in flight to it. The parent is the live work
// the continuation came from, and owner is where it is going — the same owner for
// a Factory continuation, which is exactly the case the rule exists for.
//
// The reservation is the checked form: a transfer the account cannot record is
// the typed refusal, exactly as a closed gate is, because a continuation that
// ran unreserved is work a restart would tear down. A nil reservation with no
// error is only the fleet with no coordinator installed, which has no account to
// reserve with and admits as it did before the gate existed.
func (f *Fleet) admitTransfer(key intakeKey, parent, owner, name string) (*drainReservation, error) {
	d := f.drainOwners()
	if err := d.admissionClosed(key.Surface); err != nil {
		return nil, err
	}
	res, err := d.transferReserved(parent, owner, name)
	if err != nil {
		// The continuation stays prepared and is dispatched by the first tick
		// after admission reopens; nothing is journalled as sent.
		slog.Default().Warn("webbridge: a continuation could not be reserved, so it is not sent",
			"surface", key.Surface, "key", key.ID, "owner", owner, "err", err)
		return nil, d.refusal(key.Surface)
	}
	return res, nil
}

// settleEffect releases the reservation a launch took, once its outcome is
// durable: the effect's journal record, the build's stored status, the child's
// own install record, or a destination's definite answer.
//
// It is idempotent and nil-safe, so a path that gives up before it starts and one
// that finishes both call it.
func (f *Fleet) settleEffect(res *drainReservation) {
	if res == nil {
		return
	}
	f.drainOwners().finish(res)
}

// holdEffect keeps a reservation whose outcome cannot be proven, because where
// the work went is unknown: a send whose answer never arrived, a transfer whose
// destination never registered it.
//
// Keeping it is the whole point: releasing it would report that the destination
// holds the work, and the bridge would then activate a restart over work that may
// be running there. The reservation stays visible in the coordinator's blockers
// until somebody can say what happened to it.
func (f *Fleet) holdEffect(res *drainReservation, detail string) {
	if res == nil {
		return
	}
	f.drainOwners().ambiguous(res, detail)
}

// submissionKey is a submission's idempotency key.
//
// It is the request id the caller sent, else the coordinated assignment the
// submission dispatches, else a fresh identity: two unrelated submissions must
// never be held under one key, and a caller that names its request must be able
// to retry it.
func submissionKey(req SpawnRequest) string {
	if id := strings.TrimSpace(req.RequestID); id != "" {
		return id
	}
	if id := strings.TrimSpace(req.AssignmentID); id != "" {
		return id
	}
	return newAgentID()
}

// heldIntake is one operation the drain gate deferred, as it is kept: the
// dispatcher that was refused, the key it was refused under, the drain that
// refused it, and the request that dispatcher needs to resume it.
type heldIntake struct {
	ID      string `json:"id"`
	Surface string `json:"surface"`
	// Key is the identity the entry was held under, persisted so a replay
	// resolves to this record. Without it a replay of a submission that named no
	// request id — the key was minted by submissionKey — computes a fresh key,
	// misses this entry and starts the work a second time
	// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
	Key string `json:"key"`
	// AgentID is the agent whose first turn the entry holds, when one already
	// exists. A submission's gate can close after its agent was spawned but
	// before its first turn reached it; recording the agent is what lets the
	// release deliver that turn instead of starting a second agent.
	AgentID string `json:"agentId,omitempty"`
	// DrainID and InstanceID name the drain that deferred it, for the receipt
	// and for the record an operator reads.
	DrainID    string    `json:"drainId,omitempty"`
	InstanceID string    `json:"instanceId,omitempty"`
	HeldAt     time.Time `json:"heldAt"`
	// Request is the submission the original dispatcher re-runs. It is the
	// whole request, because resuming it must not depend on anything this
	// process held in memory.
	Request *SpawnRequest `json:"request,omitempty"`
}

// intakeKey is the identity this entry was held under. The key is stored as its
// own string so a replay never has to recompute it.
func (rec heldIntake) intakeKey() (intakeKey, error) {
	surface, id, ok := strings.Cut(rec.Key, ":")
	if !ok || surface == "" || id == "" {
		return intakeKey{}, fmt.Errorf("bridge: held entry %s names no key to replay it under", rec.ID)
	}
	return intakeKey{Surface: surface, ID: id}, nil
}

// intakeHoldFile is the held-intake journal's body.
type intakeHoldFile struct {
	Version int          `json:"version"`
	Records []heldIntake `json:"records"`
}

// intakeHoldStore is the durable half of the gate's deferral: the entries a
// drain deferred, saved before the caller is answered, and taken again — once —
// when admission reopens.
//
// It is deliberately not the pending-submission store: a held entry is a start
// the gate deferred, an entry there is work waiting for a human, and a human
// approving one must never release the other.
type intakeHoldStore struct {
	mu      sync.Mutex
	path    string
	loaded  bool
	loadErr error
	records map[string]heldIntake
	order   []string
	// claimed names the entries a release has handed to a dispatcher and not
	// yet settled. A claimed entry stays in the journal — the record is what a
	// failed replay is retried from — but it is invisible to a second release
	// and to admission, so one entry can never be resumed twice.
	claimed map[string]struct{}
	// write is the durable write. It is a field so a test can fail it, which
	// is how "a record that cannot be saved is never acknowledged" is
	// exercised with the same request id retried.
	write func(path string, data []byte, mode os.FileMode) error
	// syncs are the two durability steps that write takes, injectable so a test
	// can watch the order they happen in: the temporary file is flushed before
	// the rename, and the directory after it.
	syncs fileSyncs
}

// newIntakeHoldStore builds the store over a state directory. No directory
// means no durable hold: an entry that cannot be saved is refused rather than
// acknowledged, because a receipt for work the daemon cannot keep is a lie.
func newIntakeHoldStore(stateDir string) *intakeHoldStore {
	s := &intakeHoldStore{records: map[string]heldIntake{}, claimed: map[string]struct{}{}, syncs: durableFileSyncs}
	if stateDir != "" {
		s.path = filepath.Join(stateDir, intakeHoldName)
	}
	return s
}

// intakeHolds returns the fleet's held-intake store, creating it once.
func (f *Fleet) intakeHolds() *intakeHoldStore {
	f.intakeMu.Lock()
	defer f.intakeMu.Unlock()
	if f.intakeStore == nil {
		f.intakeStore = newIntakeHoldStore(f.stateDir)
	}
	return f.intakeStore
}

// loadLocked reads the journal once.
func (s *intakeHoldStore) loadLocked() error {
	if s.loaded {
		return s.loadErr
	}
	s.loaded = true
	if s.path == "" {
		s.loadErr = errors.New("bridge: this daemon has no state directory to hold intake in")
		return s.loadErr
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		s.loadErr = fmt.Errorf("bridge: read %s: %w", s.path, err)
		return s.loadErr
	}
	var file intakeHoldFile
	if err := json.Unmarshal(data, &file); err != nil {
		s.loadErr = fmt.Errorf("bridge: parse %s: %w", s.path, err)
		return s.loadErr
	}
	for _, rec := range file.Records {
		if rec.Key == "" || rec.ID == "" {
			continue
		}
		if _, taken := s.records[rec.Key]; taken {
			continue
		}
		s.records[rec.Key] = rec
		s.order = append(s.order, rec.Key)
	}
	return nil
}

// saveLocked writes the journal atomically, through a fsynced temporary file and
// a fsynced directory, so a record the caller was answered with is on the disk
// rather than only in the name it was renamed to.
func (s *intakeHoldStore) saveLocked() error {
	file := intakeHoldFile{Version: intakeHoldVersion}
	for _, key := range s.order {
		if rec, ok := s.records[key]; ok {
			file.Records = append(file.Records, rec)
		}
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	write := s.write
	if write == nil {
		syncs := s.syncs
		write = func(path string, data []byte, mode os.FileMode) error {
			return writeFileAtomicDurable(path, data, mode, syncs)
		}
	}
	return write(s.path, data, 0o600)
}

// put records one held entry, or answers the one the key already has.
//
// The save happens before the caller is answered, and a save that fails leaves
// nothing behind: the entry is not in memory either, so a retry under the same
// request id resolves to one record.
func (s *intakeHoldStore) put(rec heldIntake) (heldIntake, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return heldIntake{}, err
	}
	if cur, ok := s.records[rec.Key]; ok {
		return cur, nil
	}
	s.records[rec.Key] = rec
	s.order = append(s.order, rec.Key)
	if err := s.saveLocked(); err != nil {
		delete(s.records, rec.Key)
		s.order = s.order[:len(s.order)-1]
		return heldIntake{}, err
	}
	return rec, nil
}

// get answers one held entry by key.
//
// An entry a release has claimed is not answered: it is being handed to the very
// dispatcher that asks, and answering "already held" would send that dispatcher
// straight back to the receipt instead of starting the work.
//
// A journal that cannot be read is an error, never "not held": the caller is
// about to decide whether this request is a fresh start, and answer it from a
// journal it could not read is to start work the daemon may already have queued
// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
func (s *intakeHoldStore) get(key string) (heldIntake, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return heldIntake{}, false, err
	}
	if _, busy := s.claimed[key]; busy {
		return heldIntake{}, false, nil
	}
	rec, ok := s.records[key]
	return rec, ok, nil
}

// snapshot returns the held entries in the order they were taken, and the
// journal's own error when it cannot be read.
func (s *intakeHoldStore) snapshot() ([]heldIntake, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	out := make([]heldIntake, 0, len(s.order))
	for _, key := range s.order {
		if rec, ok := s.records[key]; ok {
			out = append(out, rec)
		}
	}
	return out, nil
}

// entries answers the journal's keys in the order they were held, so a release
// walks every entry once, oldest first, and a record it decides to keep is still
// there for the next pass.
func (s *intakeHoldStore) entries() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(s.order))
	for _, key := range s.order {
		if _, ok := s.records[key]; ok {
			out = append(out, key)
		}
	}
	return out, nil
}

// claim marks one entry as being resumed by a release, and answers it. The
// record stays in the journal until settle removes it, so a replay that fails
// is retried from the same record; a key already handed to a dispatcher is not
// handed out again, so two releases can never resume one entry.
func (s *intakeHoldStore) claim(key string) (heldIntake, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return heldIntake{}, false, err
	}
	rec, ok := s.records[key]
	if !ok {
		return heldIntake{}, false, nil
	}
	if _, busy := s.claimed[key]; busy {
		return heldIntake{}, false, nil
	}
	s.claimed[key] = struct{}{}
	return rec, true, nil
}

// settle removes a claimed entry from the journal, now that a dispatcher has
// accepted its work — the submission resolved to the agent it named, or was
// re-held under the same key. The removal is durable before this returns.
//
// A save that fails puts the record back where the file still has it, and keeps
// it claimed: this process must not hand the same accepted work to a second
// dispatcher because it could not write the removal. The record stays visible in
// the journal, and a later process reconciles it.
func (s *intakeHoldStore) settle(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.records[key]
	if !ok {
		delete(s.claimed, key)
		return nil
	}
	at := -1
	for i, k := range s.order {
		if k == key {
			at = i
			break
		}
	}
	delete(s.records, key)
	if at >= 0 {
		s.order = append(s.order[:at], s.order[at+1:]...)
	}
	if err := s.saveLocked(); err != nil {
		s.records[key] = rec
		if at >= 0 {
			s.order = append(s.order, "")
			copy(s.order[at+1:], s.order[at:])
			s.order[at] = key
		} else {
			s.order = append(s.order, key)
		}
		return err
	}
	delete(s.claimed, key)
	return nil
}

// unclaim gives a claimed entry back without removing it: its dispatcher
// refused it or failed, so the record stays queued for a later release.
func (s *intakeHoldStore) unclaim(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.claimed, key)
}

// snapshotLocked is snapshot for a caller that holds the lock.
func (s *intakeHoldStore) snapshotLocked() ([]heldIntake, error) {
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	out := make([]heldIntake, 0, len(s.order))
	for _, key := range s.order {
		if rec, ok := s.records[key]; ok {
			out = append(out, rec)
		}
	}
	return out, nil
}

// heldIntake answers the entry the gate already holds for one key, and the
// journal's own error when it cannot be read: whether this request is a fresh
// start must never be decided from a journal nobody could read.
func (f *Fleet) heldIntake(key intakeKey) (heldIntake, bool, error) {
	rec, ok, err := f.intakeHolds().get(key.String())
	if err != nil {
		return heldIntake{}, false, fmt.Errorf("%w: %w", errHeldIntakeUnreadable, err)
	}
	return rec, ok, nil
}

// holdIntake records one deferred operation durably and answers the entry the
// key resolves to. The receipt a caller sends is built from what this returns,
// so it is never handed out before the record is saved.
func (f *Fleet) holdIntake(key intakeKey, rec heldIntake) (heldIntake, error) {
	rec.Key = key.String()
	if rec.Surface == "" {
		rec.Surface = key.Surface
	}
	if rec.ID == "" {
		rec.ID = newAgentID()
	}
	if rec.HeldAt.IsZero() {
		rec.HeldAt = f.now().UTC()
	}
	return f.intakeHolds().put(rec)
}

// releaseHeldIntake resumes the entries the gate deferred, once each, through
// the dispatcher that was refused.
//
// It does nothing while a drain still holds admission: work deferred by a drain
// is released when that drain settles (a withdrawal reopens admission; an
// activation keeps it shut through teardown, and the next generation's start-up
// release is what resumes it).
//
// The entries are released one at a time, and an entry leaves the journal only
// after its dispatcher accepted it: a submission that resolves to the work it
// named, or one the gate re-held durably under the same key. An entry whose
// replay fails stays exactly where it is, so the receipt a client holds keeps
// naming work that is pending, and a later release retries it. The entry is
// claimed for the length of its replay, so a concurrent second release cannot
// see it and resume it too.
func (f *Fleet) releaseHeldIntake(ctx context.Context) int {
	if f.intakeGateClosed() {
		return 0
	}
	store := f.intakeHolds()
	keys, err := store.entries()
	if err != nil {
		slog.Default().Warn("webbridge: held intake could not be released", "err", err)
		return 0
	}
	resumed := 0
	for _, key := range keys {
		if f.intakeGateClosed() {
			// A drain took admission again mid-release: everything left stays
			// queued for the release that settles it.
			break
		}
		rec, ok, err := store.claim(key)
		if err != nil {
			slog.Default().Warn("webbridge: held intake could not be read", "key", key, "err", err)
			continue
		}
		if !ok {
			// Another release is resuming it, or it has already settled.
			continue
		}
		if accepted, err := f.resumeHeldIntake(ctx, rec); err != nil {
			slog.Default().Warn("webbridge: held intake was not resumed",
				"surface", rec.Surface, "key", rec.Key, "err", err)
			store.unclaim(rec.Key)
		} else if accepted {
			if err := store.settle(rec.Key); err != nil {
				slog.Default().Warn("webbridge: resumed held intake could not be cleared from the journal",
					"surface", rec.Surface, "key", rec.Key, "err", err)
				continue
			}
			resumed++
		} else {
			store.unclaim(rec.Key)
		}
	}
	// A retained record the gate deferred kept its place in the recovery queue;
	// a release is what admits the next one, so the queue is woken here rather
	// than waiting for a slot to free. A queue no drain deferred is left alone:
	// waking it would start a restore nobody asked this release for.
	if f.takeRecoveryDeferred() {
		f.wakeRecovery()
	}
	return resumed
}

// resumeHeldIntake runs one held entry through the dispatcher that refused it,
// and reports whether that dispatcher accepted the work: the submission either
// started the agent it named, or the gate deferred it again and re-held the same
// record under the same key.
//
// An accepted entry is one whose record may leave the journal, because the
// client's receipt now names either running work or a record that is still
// saved. A refused one must keep its record: the alternative is a receipt for
// work that is neither pending nor visibly unsent.
func (f *Fleet) resumeHeldIntake(ctx context.Context, rec heldIntake) (bool, error) {
	switch rec.Surface {
	case intakeSurfaceSubmission:
		if rec.Request == nil {
			return false, fmt.Errorf("bridge: held %s entry %s carries no request to resume", rec.Surface, rec.Key)
		}
		// The entry is replayed under the key it was held under, never under a
		// key recomputed from the request: a submission that named no request id
		// has its key minted once, at hold time, and re-deriving it here would
		// miss the held lookup and start the work a second time
		// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
		key, err := rec.intakeKey()
		if err != nil {
			return false, err
		}
		if rec.AgentID != "" {
			// The gate deferred a first turn whose agent already exists, so
			// resuming it delivers that turn rather than starting a second agent
			// for the same submission.
			return f.resumeHeldFirstTurn(ctx, key, rec), nil
		}
		// The original dispatcher, under the recorded key: the submission
		// resolves to the work it named, and a gate that closed again in
		// between re-holds it under the same key.
		res, err := f.submit(ctx, *rec.Request, key)
		if err != nil {
			return false, err
		}
		// A submission that came back held is the same record, saved again: the
		// work is durably queued, and its receipt still resolves to it.
		return res.Status != intakeHeldStatus, nil
	default:
		return false, fmt.Errorf("bridge: no dispatcher for held %s intake %s", rec.Surface, rec.Key)
	}
}

// resumeHeldFirstTurn delivers the first turn a gate deferred to the agent that
// submission already started.
//
// It is a delivery, not a start: the agent exists, and starting the submission
// again would leave the daemon with two agents for one request. The turn keeps
// the record — and the record's own receipt — until it has been handed to the
// owner, so a gate that refuses it again leaves the work durably where it was.
func (f *Fleet) resumeHeldFirstTurn(ctx context.Context, key intakeKey, rec heldIntake) bool {
	admission, err := f.admitIntake(key)
	if err != nil || admission.PendingID != "" {
		// The gate is shut again, which keeps the record: releaseHeldIntake
		// unclaims it and a later release retries it.
		return false
	}
	if !admission.started() {
		return false
	}
	f.deliverFirstTurn(key, *rec.Request, rec.AgentID, admission)
	return true
}

// SpawnRequest is one submission, whatever adapter produced it.
type SpawnRequest struct {
	Origin   string
	ClientID string
	RepoID   string
	Ref      string
	// RequestID is the caller's idempotency key for this submission, when it
	// named one: a retry under the same id is the same submission, so a drain
	// that deferred it holds one entry and resumes that one. Empty for an
	// adapter that names none, which keeps every such request its own work.
	RequestID string
	// Title is what the operator reads when confirming. Required, and
	// untrusted: it originates from the submitting client.
	Title  string
	Prompt string
	// Plan is markdown in pipeline.ParsePlan's format. Mutually
	// exclusive with Prompt.
	Plan string
	Mode string
	// Auto is the optional Auto modifier of the requested starting tuple.
	// Nil means the submission named none; an explicit false is preserved.
	Auto *bool
	// Verify is the optional build-and-test grant of the requested starting
	// tuple. Nil means the submission named none; an explicit false is
	// preserved. It never changes the mode and never grants editing.
	Verify *bool
	// IssueNumber and IssueURL are set when the submission came from an
	// issue, so the exit path can link the pull request back to it.
	IssueNumber int
	IssueURL    string
	// Project, TaskID and AssignmentID carry a coordinated assignment's target
	// and identity through intake (agent-first Studio, task 6). They are set
	// only by AssignmentDispatch, which is reached from a coordinator dispatch
	// after its own access check — never from a request body or a tool
	// argument — so an adapter cannot claim an assignment identity.
	Project      string
	TaskID       string
	AssignmentID string
}

// AssignmentDispatch is one coordinated assignment as the intake and worker
// paths need it: the dispatch identity that must follow the submission into its
// worker, and the project and instruction it targets.
//
// The identity is the assignment's own ID (agent-first Studio, task 6). It is
// written by the coordinator store before this is called, and everything below
// resolves it: the pending submission's ID, the spawn claim's request ID and the
// worker's agent record all carry it, so a retry, a confirmation, a reconnect
// and a restart meet at one outcome.
type AssignmentDispatch struct {
	TaskID       string
	AssignmentID string
	// Project is the target project's root, resolved from its canonical ID by
	// the caller. A dispatch never names a display name or a path from a model.
	Project string
	Title   string
	Prompt  string
	Mode    string
	Auto    *bool
}

// validate refuses a dispatch that could not be resolved to one worker.
func (d AssignmentDispatch) validate() error {
	if strings.TrimSpace(d.TaskID) == "" || strings.TrimSpace(d.AssignmentID) == "" {
		return fmt.Errorf("bridge: an assignment dispatch needs its task and assignment identity")
	}
	if strings.TrimSpace(d.Project) == "" {
		return fmt.Errorf("bridge: an assignment dispatch needs a target project")
	}
	return nil
}

// StartAssignment starts the worker one authorized assignment resolves to, at
// most once, and reports whether its instruction still has to be delivered.
//
// The assignment's identity is the spawn claim's request ID, so the worker's
// identity is settled durably before the spawn has any side effect: a dispatch
// interrupted before or after the worker existed resumes under the same
// identity, and a replay of a request that already delivered its instruction
// answers with the same worker and delivers nothing.
//
// It is reached only by a coordinator dispatch that authorized the target under
// the access policy, and by the confirmation of the submission such a dispatch
// stored. Nothing here presents an operator identity: the origin is the
// coordinator's own.
func (f *Fleet) StartAssignment(ctx context.Context, d AssignmentDispatch) (string, bool, error) {
	if err := d.validate(); err != nil {
		return "", false, err
	}
	opts := SpawnOptions{
		Name: d.Title, Mode: d.Mode, Auto: d.Auto, Prompt: d.Prompt,
		Origin:                  OriginCoordinator,
		CoordinatorTaskID:       d.TaskID,
		CoordinatorAssignmentID: d.AssignmentID,
	}
	return f.SpawnClaimed(ctx, d.Project, opts, d.AssignmentID)
}

// QueueAssignment stores one assignment's instruction as a submission awaiting
// confirmation, carrying the assignment identity into the queue.
//
// The pending submission's ID is the assignment's own identity, so the same
// dispatch can never queue two submissions for one target, and confirming it
// starts the worker that identity settled.
func (f *Fleet) QueueAssignment(d AssignmentDispatch) (PendingSpawn, error) {
	if err := d.validate(); err != nil {
		return PendingSpawn{}, err
	}
	if strings.TrimSpace(d.Title) == "" {
		return PendingSpawn{}, fmt.Errorf("bridge: a submission requires a title")
	}
	if d.Prompt == "" {
		return PendingSpawn{}, fmt.Errorf("bridge: a submission requires a prompt or a plan")
	}
	now := f.now()
	p := PendingSpawn{
		ID: d.AssignmentID, Origin: OriginCoordinator,
		Title: d.Title, Prompt: d.Prompt, Mode: d.Mode, Auto: d.Auto,
		CreatedAt: now, ExpiresAt: now.Add(pendingTTL),
		Project: d.Project,
		TaskID:  d.TaskID, AssignmentID: d.AssignmentID,
	}
	if err := f.ws.PutPending(p); err != nil {
		return PendingSpawn{}, fmt.Errorf("persist pending submission: %w", err)
	}
	return p, nil
}

// deliverInstruction hands one assignment's instruction to the worker that
// acknowledged its session.
//
// The durable claim recorded the delivery before this is called, so a retry
// never sends the same instruction twice; a delivery lost to a crash is
// recovered from the assignment's thread, where a duplicate turn would be a
// second instruction nobody gave. A delivery that fails while this daemon is
// still running is different from one lost to a crash: onDone hears about it
// (deliverInstructionThen), and the caller takes its claim back so the next pass
// sends the instruction instead of the worker sitting on a task it never got.
func (f *Fleet) deliverInstruction(agentID, prompt string) {
	f.deliverInstructionThen(agentID, prompt, nil)
}

// deliverInstructionThen is deliverInstruction with the caller's own record of
// the outcome: onDone is called once with the delivery's error, or nil when the
// prompt reached the worker. It is called from the delivery's own goroutine,
// after the prompt returned, so it never runs under the fleet's locks.
func (f *Fleet) deliverInstructionThen(agentID, prompt string, onDone func(error)) {
	if strings.TrimSpace(agentID) == "" || strings.TrimSpace(prompt) == "" {
		if onDone != nil {
			onDone(fmt.Errorf("bridge: an instruction needs a worker and its text"))
		}
		return
	}
	go func() {
		rt, err := f.RuntimeForSession(agentID)
		if err != nil {
			slog.Default().Warn("webbridge: assignment instruction not delivered", "agent", agentID, "err", err)
			if onDone != nil {
				onDone(err)
			}
			return
		}
		if err := rt.reg.Prompt(context.Background(), f.sessionIDFor(rt), prompt); err != nil {
			slog.Default().Warn("webbridge: assignment instruction failed", "agent", agentID, "err", err)
			if onDone != nil {
				onDone(err)
			}
			return
		}
		if onDone != nil {
			onDone(nil)
		}
	}()
}

// SubmitResult reports what happened. Status is "pending" or "running".
type SubmitResult struct {
	AgentID   string `json:"agentId,omitempty"`
	PendingID string `json:"pendingId,omitempty"`
	Status    string `json:"status"`
	// DrainID names the drain that deferred a held submission, so a client can
	// say which operation it is waiting on without parsing the status.
	DrainID string `json:"drainId,omitempty"`
}

// Submit is the single origin-tagged intake entry point. Every adapter
// goes through it so policy is enforced once rather than per-adapter.
//
// The gate key is settled here, once, and every later step of the same
// submission works under it: the record a refused submission is held as, the
// record a retry resolves to, and the key its replay re-enters the gate under.
// A submission that named no request id gets a key minted at this point and
// kept with its record, because re-deriving one from the same request later
// would name different work (submissionKey mints a fresh identity each call).
func (f *Fleet) Submit(ctx context.Context, req SpawnRequest) (SubmitResult, error) {
	return f.submit(ctx, req, intakeKey{Surface: intakeSurfaceSubmission, ID: submissionKey(req)})
}

// submit is Submit under an explicit gate key, which is how a replay re-enters
// the gate as the operation it was held as rather than as a new one.
func (f *Fleet) submit(ctx context.Context, req SpawnRequest, key intakeKey) (SubmitResult, error) {
	if strings.TrimSpace(req.Title) == "" {
		return SubmitResult{}, fmt.Errorf("bridge: a submission requires a title")
	}
	if req.Prompt == "" && req.Plan == "" {
		return SubmitResult{}, fmt.Errorf("bridge: a submission requires a prompt or a plan")
	}
	if req.Ref != "" {
		// The ref is checked here, where the client sends it, rather than at
		// the clone that uses it: a value git would read as a flag must fail
		// the submission, not surface as a spawn error later.
		if err := validateGitRef(req.Ref); err != nil {
			return SubmitResult{}, fmt.Errorf("bridge: %w", err)
		}
	}

	// A non-UI origin may only target a registered repo: the registry is
	// the allowlist that stops a compromised client aiming an agent at
	// an unvetted remote.
	if req.Origin != OriginUI {
		if _, ok := f.ws.Repo(req.RepoID); !ok {
			f.auditf(AuditEvent{Event: AuditSpawnDenied, OwnerID: DefaultOwnerID,
				ClientID: req.ClientID, RepoID: req.RepoID, Origin: req.Origin,
				Reason: "unregistered repo"})
			return SubmitResult{}, fmt.Errorf("%w: %s", ErrUnregisteredRepo, req.RepoID)
		}
	}

	var client MCPClient
	if req.ClientID != "" {
		c, ok := f.clientByID(req.ClientID)
		if !ok {
			return SubmitResult{}, fmt.Errorf("bridge: unknown client %s", req.ClientID)
		}
		client = c
		if !repoAllowed(client, req.RepoID) {
			f.auditf(AuditEvent{Event: AuditSpawnDenied, OwnerID: DefaultOwnerID,
				ClientID: req.ClientID, RepoID: req.RepoID, Origin: req.Origin,
				Reason: "repo not allowed for client"})
			return SubmitResult{}, fmt.Errorf("%w: %s", ErrRepoNotAllowed, req.RepoID)
		}
		if err := f.checkCaps(client); err != nil {
			f.auditf(AuditEvent{Event: AuditSpawnDenied, OwnerID: DefaultOwnerID,
				ClientID: req.ClientID, RepoID: req.RepoID, Origin: req.Origin,
				Reason: err.Error()})
			return SubmitResult{}, err
		}
	}

	// Validate the requested starting tuple before anything is queued or
	// spawned, and canonicalize it in place: a spelling the bridge cannot read
	// must fail the submission where the client sends it, not surface later
	// when a pending entry is approved. It is a pure check, so it comes before
	// the drain gate: an unreadable submission is refused as unreadable whether
	// or not the daemon is draining.
	mode, auto, _, err := canonicalModeTuple(req.Mode, req.Auto)
	if err != nil {
		return SubmitResult{}, err
	}
	req.Mode, req.Auto = mode, auto

	// A submission that would start work is admitted here, before the first
	// side effect (a sweep, a stored record, a spawn). A submission that only
	// waits for a human stores the work and starts nothing, so a drain does not
	// change what intake keeps for it — the approval it eventually gets is
	// gated in turn.
	startable := req.Origin == OriginUI || client.Autonomous
	var admission intakeAdmission
	if startable {
		admission, err = f.admitIntake(key)
		switch {
		case err != nil:
			// The gate deferred this start. This entry point has a durable
			// intake queue, so the work is queued rather than unsent: the record
			// is saved before the answer, and it is not a submission awaiting a
			// human (design, "New interactive prompt, spawn or terminal"). A
			// record that cannot be saved is refused — nothing is acknowledged
			// that the daemon cannot keep.
			held, herr := f.holdIntake(key, heldIntake{
				DrainID:    admission.Refusal.DrainID,
				InstanceID: admission.Refusal.InstanceID,
				Request:    &req,
			})
			if herr != nil {
				return SubmitResult{}, fmt.Errorf("hold submission for the drain: %w: %w", err, herr)
			}
			return SubmitResult{PendingID: held.ID, Status: intakeHeldStatus, DrainID: held.DrainID}, nil
		case admission.PendingID != "":
			// The same request is already held under this key: answer with the
			// record it resolves to and start nothing.
			return SubmitResult{PendingID: admission.PendingID, Status: intakeHeldStatus,
				DrainID: admission.Refusal.DrainID}, nil
		}
		// The admission is deliberately not deferred here: it is given back by
		// whichever path below has settled what it admitted — the delivery that
		// hands the first turn over, the hold that keeps it durably, or the
		// refusal that never started anything. A release on return would let an
		// activation commit while the prompt was still on its way to the owner.
	}

	// Sweeping here as well as on load keeps the queue bounded without a
	// background timer.
	f.ws.SweepExpired(time.Now().UTC())

	if !startable {
		now := time.Now().UTC()
		p := PendingSpawn{
			ID: newAgentID(), Origin: req.Origin, ClientID: req.ClientID,
			Title: req.Title, RepoID: req.RepoID, Ref: req.Ref,
			Prompt: req.Prompt, Plan: req.Plan, Mode: req.Mode, Auto: req.Auto,
			CreatedAt: now, ExpiresAt: now.Add(pendingTTL),
			IssueNumber: req.IssueNumber, IssueURL: req.IssueURL,
		}
		if err := f.ws.PutPending(p); err != nil {
			return SubmitResult{}, fmt.Errorf("persist pending submission: %w", err)
		}
		return SubmitResult{PendingID: p.ID, Status: "pending"}, nil
	}

	id, deliver, err := f.spawnFromRequestClaimed(ctx, req, key.ID)
	if err != nil {
		admission.released()
		return SubmitResult{}, err
	}
	if !deliver {
		// The first turn this key names has already been dispatched: the agent an
		// earlier attempt started is the work, so the honest answer is the one
		// every other in-flight receipt gets. Dispatching again would be a second
		// turn nobody asked for on the same submission
		// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
		admission.released()
		return SubmitResult{AgentID: id, Status: "running"}, nil
	}
	// Spawning an agent is not the same as admitting its work: a startable
	// submission is work the caller asked to begin now, so its first turn is
	// handed over here, exactly as an approved pending submission's is. Without
	// this a release from the drain's held intake leaves the new agent idle.
	//
	// The admission stays open until that hand-off has settled. A spawn during
	// a drain installs the gate on the child it started, and the child then
	// refuses a prompt with the typed daemon_draining; answering "running" for
	// a turn that owner will not run is a receipt for work that is neither
	// owned nor held, so the work is held durably instead and the client is
	// told so (docs/daemon/durable-restart-drain.md, "Work that gets to
	// finish").
	if refusal := f.drainOwners().refusesNewWork(f.drainOwnerForAgent(id)); refusal != nil {
		held, herr := f.holdIntake(key, heldIntake{
			AgentID:    id,
			DrainID:    refusal.DrainID,
			InstanceID: refusal.InstanceID,
			Request:    &req,
		})
		admission.released()
		if herr != nil {
			return SubmitResult{}, fmt.Errorf("hold submission for the drain: %w", herr)
		}
		return SubmitResult{PendingID: held.ID, AgentID: id, Status: intakeHeldStatus, DrainID: held.DrainID}, nil
	}
	f.deliverFirstTurn(key, req, id, admission)
	return SubmitResult{AgentID: id, Status: "running"}, nil
}

// deliverFirstTurn hands one submission's first turn to the owner that will run
// it, and keeps the work held durably when that owner refuses it.
//
// It is the only path that hands a first turn over, so the rule lives here
// once: a prompt the owner's gate refuses is not dropped with a log line. The
// submission is recorded under its own gate key — naming the agent it already
// started — so the release that follows the drain delivers that turn instead of
// starting a second agent for the same request
// (docs/daemon/durable-restart-drain.md, "Work that gets to finish").
//
// release gives back the admission that admitted the submission, and it is
// called only once the hand-off has settled: an accepted turn, a refused one,
// or a delivery that failed. Keeping it open until then is what stops an
// activation from committing over a turn that has been dispatched but that no
// owner has registered yet.
//
// The admission is marked carried once its turn has reached an agent that
// outlives the daemon — a socket-served one — because from that moment the work
// it accounts for is the agent's own turn, which a hand-over moves rather than
// waits for (fast restart, R3, Decision 3). It is a mark and not a release: the
// reservation still accounts for the work until its outcome is recorded, so a
// full drain waits for it exactly as it always did. Until the owner exists, the
// reservation holds: a spawn is the bridge creating a process, and a re-exec
// would end one.
func (f *Fleet) deliverFirstTurn(key intakeKey, req SpawnRequest, agentID string, admission intakeAdmission) {
	if strings.TrimSpace(agentID) == "" || strings.TrimSpace(req.Prompt) == "" {
		admission.released()
		return
	}
	go func() {
		// The admission is given back only once this hand-off has settled: an
		// accepted turn, a refused one, or a delivery that failed. Releasing it
		// before the prompt has reached the owner is what let an activation
		// commit over work no owner had registered yet.
		defer admission.released()
		rt, err := f.RuntimeForSession(agentID)
		if err != nil {
			slog.Default().Warn("webbridge: a submission's first turn was not delivered",
				"agent", agentID, "err", err)
			return
		}
		if rt.child != nil && rt.child.socketServed() {
			admission.carried()
		}
		err = rt.reg.Prompt(context.Background(), f.sessionIDFor(rt), req.Prompt)
		if err == nil || !ownerDrainRefusal(err) {
			if err != nil {
				slog.Default().Warn("webbridge: a submission's first turn failed",
					"agent", agentID, "err", err)
			}
			return
		}
		// The owner's fence refused the turn before it ran anything: nothing
		// started, so the work is queued rather than lost, and the release
		// delivers it once admission reopens.
		f.holdRefusedFirstTurn(key, req, agentID)
	}()
}

// holdRefusedFirstTurn records a first turn one owner's fence refused, under
// the key the submission was admitted as and naming the agent it started.
func (f *Fleet) holdRefusedFirstTurn(key intakeKey, req SpawnRequest, agentID string) {
	rec := heldIntake{AgentID: agentID, Request: &req}
	if d := f.drainOwners(); d != nil {
		st := d.c.Status()
		rec.DrainID, rec.InstanceID = st.OperationID, st.InstanceID
	}
	held, err := f.holdIntake(key, rec)
	if err != nil {
		slog.Default().Warn("webbridge: a refused first turn could not be held durably, so it is lost",
			"agent", agentID, "key", key.String(), "err", err)
		return
	}
	slog.Default().Info("webbridge: the owner's gate refused a submission's first turn, so it is held",
		"agent", agentID, "key", key.String(), "held", held.ID, "drain", held.DrainID)
}

// repoAllowed reports whether a client may target a repo. An empty
// AllowedRepos means every registered repo.
func repoAllowed(c MCPClient, repoID string) bool {
	if len(c.AllowedRepos) == 0 {
		return true
	}
	for _, r := range c.AllowedRepos {
		if r == repoID {
			return true
		}
	}
	return false
}

// intakeDir is where an approved submission's plan is written, relative
// to the agent's workspace.
const intakeDir = ".marshal/intake"

// planPathFor is the destination for a submitted plan.
//
// The path is derived entirely from the workspace and the pending id,
// and the id is sanitised to a bare base name: a client-influenced path
// component here would be an arbitrary write into the host filesystem.
func planPathFor(workDir, pendingID string) string {
	safe := filepath.Base(filepath.Clean("/" + pendingID))
	if safe == "." || safe == string(filepath.Separator) || safe == ".." {
		safe = "plan"
	}
	return filepath.Join(workDir, intakeDir, safe+".md")
}

// Approve turns a confirmed submission into a running agent.
//
// A coordinated assignment's submission (agent-first Studio, task 6) carries the
// dispatch identity its coordinator stored before this submission existed, so
// confirming it starts the worker that identity settled and hands it the
// assignment's instruction once — never a second worker, and never an operator
// identity the model did not have.
func (f *Fleet) Approve(ctx context.Context, pendingID string) (string, error) {
	p, ok := f.ws.PendingByID(pendingID)
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownPending, pendingID)
	}
	// The fleet's clock, not the wall clock: QueueAssignment stamps ExpiresAt
	// from it, so checking against a different source makes a submission that
	// was just queued unapprovable whenever the clock is pinned ahead.
	if !p.ExpiresAt.IsZero() && f.now().After(p.ExpiresAt) {
		_ = f.ws.DeletePending(pendingID)
		return "", fmt.Errorf("%w: %s expired at %s", ErrUnknownPending, pendingID, p.ExpiresAt)
	}

	// Confirming a submission starts work, so it is admitted here: a drain
	// defers the start and leaves the record for the human to approve once
	// admission is open again, which is why the refusal never consumes it.
	admission, gateErr := f.admitIntake(intakeKey{Surface: intakeSurfaceApproval, ID: pendingID})
	if gateErr != nil {
		return "", gateErr
	}
	defer admission.released()

	var (
		agentID string
		deliver bool
		err     error
	)
	if p.TaskID != "" {
		agentID, deliver, err = f.StartAssignment(ctx, AssignmentDispatch{
			TaskID: p.TaskID, AssignmentID: p.AssignmentID, Project: p.Project,
			Title: p.Title, Prompt: p.Prompt, Mode: p.Mode, Auto: p.Auto,
		})
	} else {
		agentID, err = f.spawnFromRequest(ctx, SpawnRequest{
			Origin: p.Origin, ClientID: p.ClientID, RepoID: p.RepoID, Ref: p.Ref,
			Title: p.Title, Prompt: p.Prompt, Plan: p.Plan, Mode: p.Mode, Auto: p.Auto,
			IssueNumber: p.IssueNumber, IssueURL: p.IssueURL,
		})
	}
	if err != nil {
		return "", err
	}
	if err := f.ws.DeletePending(pendingID); err != nil {
		return "", fmt.Errorf("clear pending submission: %w", err)
	}
	if p.Plan != "" {
		if err := f.startPlan(ctx, agentID, pendingID, p.Plan); err != nil {
			return "", err
		}
	}
	if deliver {
		f.deliverInstruction(agentID, p.Prompt)
	}
	f.auditf(AuditEvent{Event: AuditPendingApproved, OwnerID: DefaultOwnerID,
		AgentID: agentID, ClientID: p.ClientID, RepoID: p.RepoID, Origin: p.Origin})
	return agentID, nil
}

// Deny discards a submission without starting anything.
func (f *Fleet) Deny(pendingID string) error {
	p, ok := f.ws.PendingByID(pendingID)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownPending, pendingID)
	}
	if err := f.ws.DeletePending(pendingID); err != nil {
		return err
	}
	f.auditf(AuditEvent{Event: AuditPendingDenied, OwnerID: DefaultOwnerID,
		ClientID: p.ClientID, RepoID: p.RepoID, Origin: p.Origin})
	return nil
}

// startPlan writes a submitted plan into the agent's workspace and asks
// the agent to execute it. It is StartRun for an intake submission: the
// pending id names the plan file.
func (f *Fleet) startPlan(ctx context.Context, agentID, pendingID, plan string) error {
	return f.startRun(ctx, agentID, RunRequest{Kind: RunSDD, Plan: plan}, pendingID)
}

// checkCaps enforces the client's concurrency and daily budgets.
//
// Counts are scoped to the calling client: one client's agents must not
// count against another's cap.
func (f *Fleet) checkCaps(c MCPClient) error {
	if c.MaxConcurrent <= 0 && c.MaxPerDay <= 0 {
		return nil
	}
	var live, today int
	cutoff := time.Now().UTC().Add(-24 * time.Hour)
	for _, a := range f.ws.Agents() {
		if a.Origin != OriginMCP || a.ClientID != c.ID {
			continue
		}
		if a.CreatedAt.After(cutoff) {
			today++
		}
		if _, err := f.runtimeForAgent(a.ID); err == nil {
			live++
		}
	}
	if c.MaxConcurrent > 0 && live >= c.MaxConcurrent {
		return fmt.Errorf("%w: %d concurrent agents", ErrCapExceeded, live)
	}
	if c.MaxPerDay > 0 && today >= c.MaxPerDay {
		return fmt.Errorf("%w: %d agents in the last day", ErrCapExceeded, today)
	}
	return nil
}
