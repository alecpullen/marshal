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
//   - reservation: the work is admitted, and the reservation accounts for it at
//     the coordinator until release; nil when no coordinator is installed, which
//     is every build before the restart flow adopts one.
//   - PendingID: a durable record this key already resolves to. The caller
//     reconciles that record's outcome and starts nothing.
//   - Held: the gate deferred a fresh start, and the typed refusal says by what.
type intakeAdmission struct {
	Held      bool
	PendingID string
	Refusal   *intakeRefusal
	// release hands the reservation back to the fleet's drain account once the
	// work has reached its owner, or the operation gave up before it did. It is
	// safe to call twice and on an admission that took none.
	release func()
}

// released completes the reservation the admission took.
func (a intakeAdmission) released() {
	if a.release == nil {
		return
	}
	a.release()
}

// admitIntake is root admission: it decides, before the first side effect of
// one independently submitted operation, whether it may start, whether its work
// is already recorded, or whether it has to wait.
//
// The decision reads the fleet's drain account, which reads the coordinator's
// committed record: a build with no coordinator installed admits everything, as
// it did before this gate existed.
func (f *Fleet) admitIntake(key intakeKey) (intakeAdmission, error) {
	// Work that is already recorded is not a fresh start. Only the surface
	// with a durable intake queue records work this way, so no other surface
	// can resolve to one.
	if key.Surface == intakeSurfaceSubmission {
		if rec, ok := f.heldIntake(key); ok {
			return intakeAdmission{
				Held:      true,
				PendingID: rec.ID,
				Refusal:   &intakeRefusal{Code: intakeCodeDraining, Surface: key.Surface, DrainID: rec.DrainID, InstanceID: rec.InstanceID},
			}, nil
		}
	}
	d := f.drainOwners()
	if d == nil || !d.busy() {
		res := d.intake(key)
		return intakeAdmission{release: func() { d.finish(res) }}, nil
	}
	st := d.c.Status()
	refusal := &intakeRefusal{
		Code:       intakeCodeDraining,
		Surface:    key.Surface,
		DrainID:    st.OperationID,
		InstanceID: st.InstanceID,
	}
	return intakeAdmission{Held: true, Refusal: refusal}, refusal
}

// intakeGateClosed reports whether a drain is holding admission. It is the
// coarse check the periodic surfaces use: a poller, a scheduler tick or a
// recovery pass that finds it closed does nothing at all, so no cursor moves
// and no capacity is taken for work that cannot start.
func (f *Fleet) intakeGateClosed() bool {
	d := f.drainOwners()
	return d != nil && d.busy()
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
	return d.intake(key), nil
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
func (f *Fleet) admitTransfer(key intakeKey, parent, owner, name string) (*drainReservation, error) {
	d := f.drainOwners()
	if err := d.admissionClosed(key.Surface); err != nil {
		return nil, err
	}
	return d.transfer(parent, owner, name), nil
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
	Key     string `json:"key"`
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
	// write is the durable write. It is a field so a test can fail it, which
	// is how "a record that cannot be saved is never acknowledged" is
	// exercised with the same request id retried.
	write func(path string, data []byte, mode os.FileMode) error
}

// newIntakeHoldStore builds the store over a state directory. No directory
// means no durable hold: an entry that cannot be saved is refused rather than
// acknowledged, because a receipt for work the daemon cannot keep is a lie.
func newIntakeHoldStore(stateDir string) *intakeHoldStore {
	s := &intakeHoldStore{records: map[string]heldIntake{}, write: writeFileAtomic}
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

// saveLocked writes the journal atomically.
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
		write = writeFileAtomic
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
func (s *intakeHoldStore) get(key string) (heldIntake, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return heldIntake{}, false
	}
	rec, ok := s.records[key]
	return rec, ok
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

// takeAll removes every held entry and answers them, so the release that
// resumes them can never resume one twice: the journal no longer has them
// before the first dispatcher is called.
func (s *intakeHoldStore) takeAll() ([]heldIntake, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	recs, err := s.snapshotLocked()
	if err != nil {
		return nil, err
	}
	if len(recs) == 0 {
		return nil, nil
	}
	s.records, s.order = map[string]heldIntake{}, nil
	if err := s.saveLocked(); err != nil {
		// The journal still has the entries, so putting them back is what
		// keeps the file and this process agreeing.
		for _, rec := range recs {
			s.records[rec.Key] = rec
			s.order = append(s.order, rec.Key)
		}
		return nil, err
	}
	return recs, nil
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

// heldIntake answers the entry the gate already holds for one key.
func (f *Fleet) heldIntake(key intakeKey) (heldIntake, bool) {
	return f.intakeHolds().get(key.String())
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

// releaseHeldIntake resumes every entry the gate deferred, once, through the
// dispatcher that was refused.
//
// It does nothing while a drain still holds admission: work deferred by a drain
// is released when that drain settles (a withdrawal reopens admission; an
// activation keeps it shut through teardown, and the next generation's start-up
// release is what resumes it). The entries are taken from the journal before
// the first dispatcher runs, so a crash mid-release can lose a replay but can
// never repeat one.
func (f *Fleet) releaseHeldIntake(ctx context.Context) int {
	if f.intakeGateClosed() {
		return 0
	}
	recs, err := f.intakeHolds().takeAll()
	if err != nil {
		slog.Default().Warn("webbridge: held intake could not be released", "err", err)
		return 0
	}
	resumed := 0
	for _, rec := range recs {
		switch rec.Surface {
		case intakeSurfaceSubmission:
			if rec.Request == nil {
				continue
			}
			// The original dispatcher, with the request id the entry was held
			// under: the submission resolves to the work it named, and a gate
			// that closed again in between re-holds it under the same key.
			if _, err := f.Submit(ctx, *rec.Request); err != nil {
				slog.Default().Warn("webbridge: held intake was not resumed",
					"surface", rec.Surface, "key", rec.Key, "err", err)
				continue
			}
			resumed++
		default:
			slog.Default().Warn("webbridge: no dispatcher for held intake",
				"surface", rec.Surface, "key", rec.Key)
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
// second instruction nobody gave.
func (f *Fleet) deliverInstruction(agentID, prompt string) {
	if strings.TrimSpace(agentID) == "" || strings.TrimSpace(prompt) == "" {
		return
	}
	go func() {
		rt, err := f.RuntimeForSession(agentID)
		if err != nil {
			slog.Default().Warn("webbridge: assignment instruction not delivered", "agent", agentID, "err", err)
			return
		}
		if err := rt.reg.Prompt(context.Background(), f.sessionIDFor(rt), prompt); err != nil {
			slog.Default().Warn("webbridge: assignment instruction failed", "agent", agentID, "err", err)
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
func (f *Fleet) Submit(ctx context.Context, req SpawnRequest) (SubmitResult, error) {
	if strings.TrimSpace(req.Title) == "" {
		return SubmitResult{}, fmt.Errorf("bridge: a submission requires a title")
	}
	if req.Prompt == "" && req.Plan == "" {
		return SubmitResult{}, fmt.Errorf("bridge: a submission requires a prompt or a plan")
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
		key := intakeKey{Surface: intakeSurfaceSubmission, ID: submissionKey(req)}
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
		defer admission.released()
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

	id, err := f.spawnFromRequest(ctx, req)
	if err != nil {
		return SubmitResult{}, err
	}
	return SubmitResult{AgentID: id, Status: "running"}, nil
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
