package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// factoryHostLocal is the host id of the daemon that holds the factory's
// journal: the home itself. Every existing item and worker reads as this host
// until a placement names another (design H1, H2).
const factoryHostLocal = "local"

// factoryHostAny is the approval preference that lets placement choose a host
// (multi-host factory design H5, decision 4).
const factoryHostAny = "any"

// factoryWorkerHost is the host a worker runs on. A worker journalled before
// the host was recorded carries none, and reads as the local host.
func factoryWorkerHost(w FactoryWorker) string {
	if w.Host == "" {
		return factoryHostLocal
	}
	return w.Host
}

// factoryCheckoutState is what the factory reads of a worker's checkout: the
// commit and tree it stands on, the branch it has checked out and whether it
// is dirty or in the middle of a rebase or merge. It is plain data; no path
// crosses the host seam.
type factoryCheckoutState struct {
	Head       string
	Tree       string
	Branch     string
	Dirty      bool
	InProgress bool
}

// factoryHostResult is what a host produces for the home to publish: the head
// and tree of a worker's result, and from a peer a bundle of the commits from
// the base the home named up to that head (design H3). A local host leaves
// Bundle nil: its checkout is the home's own, and its result is read in place
// (design H3, decision 3).
type factoryHostResult struct {
	HeadSHA string
	TreeSHA string
	Bundle  *factoryBundleResult
}

// factoryPrePushRun is the result of running the item's configured pre-push
// check on the host that holds the checkout. StopReason and the fields beside
// it are set exactly when the check stops the publish, as
// factoryPrePushCheckResult does for the home.
type factoryPrePushRun struct {
	Check      *FactoryPrePush
	StopReason string
	Error      string
	Output     string
	Confirmed  bool
	// PlanEvidence is what the factory saw of the pushed head against its
	// plan, when the item's review choice is on.
	PlanEvidence *FactoryPlanEvidence
}

// factoryHost names every operation the factory performs on a worker or its
// checkout (design H2, decision 1). Each operation is named, bounded and
// checked on the host; none takes a path, a command or arbitrary git
// arguments. Operations that work on the forge, the home's mirror, pull
// requests, integration bases and conflict confirmation stay on the home and
// are not part of this interface.
type factoryHost interface {
	// Spawn starts one worker for an item's role.
	Spawn(ctx context.Context, item FactoryItem, role, effectID string) (FactoryWorker, error)
	// Observe reads the item's workers from the host alone: which run, and
	// whether their turns and active work are idle, including the workers a
	// dispatched spawn created before the journal copied them.
	Observe(ctx context.Context, item FactoryItem) (FactoryObservation, error)
	// ObserveWorkers is Observe without the spawn recovery scan, for the
	// scheduler's read that must not touch the forge.
	ObserveWorkers(ctx context.Context, item FactoryItem) (FactoryObservation, error)
	// ExecuteTurn runs one implement or review turn.
	ExecuteTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error)
	// ContinueTurn runs a dependent continuation prompt on a worker session.
	ContinueTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error)
	// CollectTurn completes a dispatched turn from the turn it was journalled
	// with, as fast-restart 2 defines its outcome.
	CollectTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error)
	// ObserveChildren reads a worker session's child projection.
	ObserveChildren(ctx context.Context, item FactoryItem, delegated FactoryDelegatedTurn) (FactoryChildSession, error)
	// CancelChildren stops the children a delegated turn owns.
	CancelChildren(ctx context.Context, item FactoryItem) error
	// ContinuationEvidence reads a session's transcript proof for one
	// delegated continuation.
	ContinuationEvidence(ctx context.Context, item FactoryItem, effect FactoryEffect) (factoryContinuationEvidence, error)
	// Park stops an idle worker's runtime and records it parked, keeping its
	// checkout and saved session.
	Park(ctx context.Context, item FactoryItem, worker FactoryWorker) error
	// Resume restarts a parked worker on its retained checkout and session.
	Resume(ctx context.Context, item FactoryItem, worker FactoryWorker) error
	// ResumeFresh starts a new runtime and session for a worker from the
	// published head, retaining the checkout.
	ResumeFresh(ctx context.Context, item FactoryItem, worker FactoryWorker) (FactoryWorker, error)
	// Stop ends every live worker runtime of the item.
	Stop(ctx context.Context, item FactoryItem) ([]string, error)
	// LiveWorkerRuntimes names the item's workers that have a live runtime and
	// refuses when stopping them would be unsafe.
	LiveWorkerRuntimes(ctx context.Context, item FactoryItem) ([]string, error)
	// Cancel sends the ACP turn cancellation to an item's live workers.
	Cancel(ctx context.Context, item FactoryItem) error
	// SettleLost settles a worker whose runtime a restart or lost host took.
	SettleLost(ctx context.Context, item FactoryItem, worker FactoryWorker) error
	// Reattach brings a persisted worker's runtime back after a restart.
	Reattach(ctx context.Context, item FactoryItem, worker FactoryWorker) error
	// WorkerLive reports whether the host holds a live runtime for a worker.
	WorkerLive(ctx context.Context, item FactoryItem, worker FactoryWorker) bool
	// Seed creates the item's owned branch and commits the approved inputs.
	Seed(ctx context.Context, item FactoryItem, worker FactoryWorker) (head, tree string, err error)
	// CommitSession commits the worker's session in its checkout.
	CommitSession(ctx context.Context, item FactoryItem, worker FactoryWorker, message string) error
	// CheckoutState reads the worker's checkout state.
	CheckoutState(ctx context.Context, item FactoryItem, worker FactoryWorker) (factoryCheckoutState, error)
	// PrePush runs the item's configured pre-push check in the worker's
	// checkout, whichever the approval in force selected — an approved
	// verification profile or the project's legacy command — against the exact
	// candidate at head and tree.
	PrePush(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, base, head, tree string) (factoryPrePushRun, error)
	// Restack replays the worker's branch onto a new base.
	Restack(ctx context.Context, item FactoryItem, worker FactoryWorker, oldBase, newBase string) (head, tree string, conflicts []string, err error)
	// ReviewCarried reports whether a restack replayed the same patches.
	ReviewCarried(ctx context.Context, item FactoryItem, worker FactoryWorker, oldBase, oldHead, newBase, newHead string) (bool, error)
	// MergeTarget merges the target head into the worker's published head.
	MergeTarget(ctx context.Context, item FactoryItem, worker FactoryWorker, head, target string) (newHead, tree string, conflicts []string, err error)
	// UndoTargetMerge puts the checkout back after a merge the factory will not
	// push.
	UndoTargetMerge(ctx context.Context, item FactoryItem, worker FactoryWorker, head string) error
	// ProduceResult reads the worker's result for the home to push, and from a
	// peer a bundle of the commits from the base the home named up to its head
	// (design H3, decision 2). The base is the commit the home named for the
	// operation: the round's base for a publish, the new base for a restack,
	// the target for an update.
	ProduceResult(ctx context.Context, item FactoryItem, worker FactoryWorker, base string) (factoryHostResult, error)
	// MirrorTips reports the commits the host's mirror of the item's
	// repository holds, so the home sends only what it lacks (design H3,
	// decision 1). A host with no mirror reports none.
	MirrorTips(ctx context.Context, item FactoryItem) (factoryMirrorTips, error)
	// ReceiveBundle verifies a bundle the home sent and fetches it into the
	// host's mirror. Nothing is fetched when it fails verification or its
	// checksum, and nothing of the host's mirror changes (design H3,
	// decision 1).
	ReceiveBundle(ctx context.Context, item FactoryItem, bundle factoryBundleResult) error
	// Release removes a finished item's worker and its checkout.
	Release(ctx context.Context, item FactoryItem, worker FactoryWorker) error
	// Capacity answers the home's read-only capacity call (multi-host
	// factory design H5, decision 1): the host's slot limit and free slots,
	// the free disk above its floor, the memory it has available or nil when
	// unknown, and the projects and workspaces it can run for the home. It
	// changes nothing on the host.
	Capacity(ctx context.Context, item FactoryItem) (FactoryHostCapacity, error)
}

// factoryLocalHost is today's code behind the host seam: the fleet of the home
// daemon itself and the git and worker code that drives its checkouts and
// agents.

// Capacity answers the home's read-only capacity call (multi-host factory
// design H5, decision 1) from this daemon's own fleet: its agent slots, the
// disk above its floor, the memory it can see, and the projects and
// workspaces those agents can run for. It changes nothing on the host.
func (h *factoryLocalHost) Capacity(ctx context.Context, _ FactoryItem) (FactoryHostCapacity, error) {
	cap := FactoryHostCapacity{Host: factoryHostLocal, ObservedAt: time.Now().UTC()}
	if h.fleet == nil {
		return cap, nil
	}
	if h.fleet.stateDir != "" {
		if id, err := loadOrCreateInstanceID(h.fleet.stateDir); err == nil {
			cap.InstanceID = id
		}
	}
	if h.fleet.slots != nil {
		cap.SlotLimit, cap.FreeSlots = h.fleet.slots.capacity()
	}
	if h.fleet.ws != nil {
		cap.Projects = append([]string(nil), h.fleet.ws.Projects()...)
	}
	if h.fleet.ws != nil && h.fleet.templates != nil {
		if entries, err := h.fleet.ListWorkspaces(ctx); err == nil {
			for _, w := range entries {
				cap.Workspaces = append(cap.Workspaces, w.Name)
			}
		}
	}
	if h.fleet.factory != nil {
		room := h.fleet.factory.factoryDiskRoom()
		if room.Known {
			floor := h.fleet.factory.factoryDiskFloor()
			cap.FreeDisk, cap.DiskKnown = room.Free-floor.floor(room.Total), true
		}
		if available, ok := h.fleet.factory.factoryMemoryAvailable(); ok {
			cap.MemoryAvailable = &available
		}
	} else if h.fleet.stateDir != "" {
		if free, total, ok := defaultDiskSpace()(h.fleet.stateDir); ok {
			cap.FreeDisk, cap.DiskKnown = free-factoryDiskFloorSpec{}.floor(total), true
		}
		if available, ok := factoryMemoryAvailable(); ok {
			cap.MemoryAvailable = &available
		}
	}
	return cap, nil
}

type factoryLocalHost struct {
	fleet   *Fleet
	workers *factoryWorkers
	git     *factoryGit
	// runPrePush runs whichever pre-push check the item's approval in force
	// selected — an approved verification profile when one is named, otherwise
	// the project's legacy command. It is the effects adapter's own runner,
	// bound when the host belongs to one; a bare host (no adapter behind it)
	// runs the legacy command check alone.
	runPrePush func(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, dir, base, head, tree string, out *FactoryOutcome) bool
	// origin is the home's instance identity, when another daemon's factory
	// runs a worker on this daemon: its agents carry it (multi-host factory
	// design H4, decision 4). Empty for this daemon's own factory.
	origin string
	// secondLook asks one review nit whether it must be fixed before its
	// change merges. Nil runs `<marshalBin> decide nit`; a test states the
	// answer through this seam.
	secondLook func(ctx context.Context, req factoryNitRequest) (factoryNitAnswer, error)
}

func newFactoryLocalHost(fleet *Fleet, workers *factoryWorkers, git *factoryGit) *factoryLocalHost {
	if workers == nil {
		workers = newFactoryWorkers(fleet)
	}
	if git == nil {
		git = newFactoryGit(fleet)
	}
	return &factoryLocalHost{fleet: fleet, workers: workers, git: git}
}

func (h *factoryLocalHost) Spawn(ctx context.Context, item FactoryItem, role, effectID string) (FactoryWorker, error) {
	if h.fleet == nil {
		return FactoryWorker{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	if h.origin != "" {
		return h.fleet.SpawnFactoryWorkerFrom(ctx, item, role, effectID, h.origin)
	}
	return h.fleet.SpawnFactoryWorker(ctx, item, role, effectID)
}

func (h *factoryLocalHost) Observe(ctx context.Context, item FactoryItem) (FactoryObservation, error) {
	if h.fleet == nil || h.workers == nil {
		return FactoryObservation{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	o, err := h.workers.Observe(ctx, item)
	if err != nil {
		return o, err
	}
	// A spawn response can be lost before the worker is copied into the
	// item. The persisted agent tag is the only acceptable recovery match.
	// The origin is part of the match: a host serving two homes must not
	// adopt another origin's worker as its own, and the worker carries the
	// host id the item names, which is the peer's id as the home journals
	// it (design H4, decision 4).
	host := factoryItemHost(item)
	for _, e := range item.Effects {
		if e.Kind != "spawn" || (e.Status != "dispatched" && e.Status != "uncertain") {
			continue
		}
		for _, a := range h.fleet.ws.Agents() {
			if a.FactoryOrigin != h.origin || a.FactoryItemID != item.ID || a.FactorySpawnEffectID != e.ID || a.FactoryRole != e.WorkerRole {
				continue
			}
			o.Workers = append(o.Workers, FactoryWorker{AgentID: a.ID, SessionID: a.SessionID, Role: a.FactoryRole, SpawnEffectID: e.ID, Parked: a.FactoryParked, Host: host})
		}
	}
	return o, nil
}

func (h *factoryLocalHost) ObserveWorkers(ctx context.Context, item FactoryItem) (FactoryObservation, error) {
	if h.fleet == nil || h.workers == nil {
		return FactoryObservation{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	return h.workers.Observe(ctx, item)
}

func (h *factoryLocalHost) ExecuteTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	out, err := h.workers.Execute(ctx, item, effect)
	h.afterReviewTurn(ctx, item, effect, out, err)
	return h.keepShots(item, effect, out, err)
}

func (h *factoryLocalHost) ContinueTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	out, err := h.workers.Continue(ctx, item, effect)
	h.afterReviewTurn(ctx, item, effect, out, err)
	return h.keepShots(item, effect, out, err)
}

func (h *factoryLocalHost) CollectTurn(ctx context.Context, item FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	out, err := h.workers.Collect(ctx, item, effect)
	h.afterReviewTurn(ctx, item, effect, out, err)
	return h.keepShots(item, effect, out, err)
}

// afterReviewTurn asks quick decisions about a completed review's nits (spec
// O3), and passes the result through unchanged.
func (h *factoryLocalHost) afterReviewTurn(ctx context.Context, item FactoryItem, effect FactoryEffect, out FactoryOutcome, err error) {
	if err != nil || effect.Kind != "review" || out.Report == nil || out.Report.Outcome != "complete" {
		return
	}
	h.secondLookNits(ctx, item, effect, out.Report)
}

// keepShots runs after an implementer's turn came back from any of the three
// turn methods, and passes the result through unchanged. It keeps the pictures
// of a turn that completed without an error, and of no other.
// Once an implementer's turn has completed, the before and after screens it
// rendered are collected into the item's record beside the pictures (pictures
// P3, P4). A missing picture never stops an item: a capture that fails is
// logged and the outcome stands (P6).
func (h *factoryLocalHost) keepShots(item FactoryItem, effect FactoryEffect, out FactoryOutcome, err error) (FactoryOutcome, error) {
	if err == nil && effect.Kind == "implement" {
		h.afterImplementTurn(item, effect)
	}
	return out, err
}

// afterImplementTurn collects a completed implementer turn's pictures and logs
// a capture that fails, never failing the round (pictures P6).
func (h *factoryLocalHost) afterImplementTurn(item FactoryItem, effect FactoryEffect) {
	if h == nil || effect.Kind != "implement" {
		return
	}
	if cerr := h.collectShots(item, effect); cerr != nil {
		slog.Default().Warn("webbridge: collecting a round's pictures",
			"item", item.ID, "round", effect.Round, "err", cerr)
	}
}

// collectShots reads the manifest the implementer's last `--compare` wrote in its
// checkout and stores the pictures it names in the item's round record.
func (h *factoryLocalHost) collectShots(item FactoryItem, effect FactoryEffect) error {
	if h.git == nil || h.git.pictures == nil || h.git.pictures.dir == "" {
		return nil
	}
	worker, ok := factoryEffectWorkerFor(item, effect)
	if !ok {
		return fmt.Errorf("factory: effect has no worker")
	}
	a, _, err := h.git.checkout(item, worker)
	if err != nil {
		return err
	}
	shots, err := factoryCollectShots(a.Project, h.git.pictures)
	if err != nil {
		return err
	}
	// A round that made no pictures keeps the last record, so an empty round
	// never hides the round the shots came from (pictures S4).
	if len(shots) == 0 {
		return nil
	}
	return factoryWriteShots(h.git.pictures, item.ID, effect.Round, shots)
}

func (h *factoryLocalHost) ObserveChildren(ctx context.Context, item FactoryItem, delegated FactoryDelegatedTurn) (FactoryChildSession, error) {
	return h.workers.observeChildren(ctx, item, delegated)
}

func (h *factoryLocalHost) CancelChildren(ctx context.Context, item FactoryItem) error {
	return h.workers.cancelChildren(ctx, item)
}

func (h *factoryLocalHost) ContinuationEvidence(ctx context.Context, item FactoryItem, effect FactoryEffect) (factoryContinuationEvidence, error) {
	return h.workers.continuationEvidence(ctx, item, effect)
}

func (h *factoryLocalHost) Park(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	if h.fleet == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	return h.fleet.ParkFactoryWorker(ctx, worker)
}

func (h *factoryLocalHost) Resume(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	if h.fleet == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	return h.fleet.ResumeFactoryWorker(ctx, worker.AgentID)
}

func (h *factoryLocalHost) ResumeFresh(ctx context.Context, item FactoryItem, worker FactoryWorker) (FactoryWorker, error) {
	if h.fleet == nil {
		return FactoryWorker{}, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	return h.fleet.ResumeFactoryWorkerFresh(ctx, item, worker)
}

func (h *factoryLocalHost) Stop(ctx context.Context, item FactoryItem) ([]string, error) {
	if h.fleet == nil {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	return h.fleet.StopFactoryWorkerRuntimes(ctx, item)
}

func (h *factoryLocalHost) LiveWorkerRuntimes(ctx context.Context, item FactoryItem) ([]string, error) {
	if h.fleet == nil {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	return h.fleet.FactoryLiveWorkerRuntimes(ctx, item)
}

func (h *factoryLocalHost) Cancel(ctx context.Context, item FactoryItem) error {
	if h.fleet == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	for _, w := range item.Workers {
		if w.Parked {
			continue
		}
		a, ok := h.fleet.ws.Agent(w.AgentID)
		if !ok || a.FactoryItemID != item.ID || a.FactoryRole != w.Role || a.SessionID != w.SessionID {
			return fmt.Errorf("%w: worker ownership unconfirmed", ErrFactoryUncertain)
		}
		rt, err := h.fleet.runtimeForAgent(w.AgentID)
		if err != nil {
			return fmt.Errorf("%w: runtime unavailable: %v", ErrFactoryUncertain, err)
		}
		if err = rt.reg.Cancel(ctx, w.SessionID); err != nil {
			return fmt.Errorf("%w: ACP cancel: %v", ErrFactoryUncertain, err)
		}
	}
	return nil
}

func (h *factoryLocalHost) SettleLost(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	if h.fleet == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	a, ok := h.fleet.ws.Agent(worker.AgentID)
	if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID {
		return fmt.Errorf("factory: worker ownership mismatch")
	}
	if a.FactoryParked {
		return nil
	}
	if _, err := h.fleet.runtimeForAgent(worker.AgentID); err != nil {
		if errors.Is(err, ErrUnknownAgent) && a.Interrupted && a.SessionID != "" {
			return h.fleet.parkAbsentFactoryWorker(a)
		}
		return err
	}
	return h.fleet.ParkFactoryWorker(ctx, worker)
}

func (h *factoryLocalHost) Reattach(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	if h.fleet == nil {
		return nil
	}
	return h.fleet.reattachFactoryWorker(ctx, item, worker)
}

func (h *factoryLocalHost) WorkerLive(_ context.Context, _ FactoryItem, worker FactoryWorker) bool {
	if h.fleet == nil {
		return false
	}
	_, err := h.fleet.runtimeForAgent(worker.AgentID)
	return err == nil
}

func (h *factoryLocalHost) Seed(ctx context.Context, item FactoryItem, worker FactoryWorker) (head, tree string, err error) {
	if h.git == nil {
		return "", "", fmt.Errorf("factory: git unavailable")
	}
	return h.git.Seed(ctx, item, worker)
}

func (h *factoryLocalHost) CommitSession(ctx context.Context, item FactoryItem, worker FactoryWorker, message string) error {
	if h.git == nil || h.fleet == nil {
		return fmt.Errorf("factory: git unavailable")
	}
	_, rt, err := h.git.checkout(item, worker)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFactoryRefused, err)
	}
	_, err = h.fleet.commitSession(ctx, rt, message)
	return err
}

func (h *factoryLocalHost) CheckoutState(ctx context.Context, item FactoryItem, worker FactoryWorker) (factoryCheckoutState, error) {
	if h.git == nil {
		return factoryCheckoutState{}, fmt.Errorf("factory: git unavailable")
	}
	a, _, err := h.git.checkout(item, worker)
	if err != nil {
		return factoryCheckoutState{}, err
	}
	head, tree, branch, dirty, err := h.git.state(ctx, a.Project)
	if err != nil {
		return factoryCheckoutState{}, err
	}
	return factoryCheckoutState{
		Head:       head,
		Tree:       tree,
		Branch:     branch,
		Dirty:      dirty,
		InProgress: h.workers.checkoutMidOperation(ctx, a.Project),
	}, nil
}

func (h *factoryLocalHost) PrePush(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, base, head, tree string) (factoryPrePushRun, error) {
	if h.git == nil {
		return factoryPrePushRun{}, fmt.Errorf("factory: git unavailable")
	}
	a, _, err := h.git.checkout(item, worker)
	if err != nil {
		return factoryPrePushRun{}, err
	}
	// The candidate is the checkout the check runs in. A caller that already
	// read it (an update's merge) passes it; otherwise the host reads the exact
	// committed head and tree once here, so a profile check and the push that
	// follows it are bound to the same candidate.
	if head == "" || tree == "" {
		checkedHead, checkedTree, _, _, stateErr := h.git.state(ctx, a.Project)
		if stateErr != nil {
			return factoryPrePushRun{}, fmt.Errorf("%w: publish state: %v", ErrFactoryUncertain, stateErr)
		}
		head, tree = checkedHead, checkedTree
	}
	out := FactoryOutcome{}
	var stopped bool
	if h.runPrePush != nil {
		stopped = h.runPrePush(ctx, item, effect, worker, a.Project, base, head, tree, &out)
	} else {
		stopped = factoryRunPrePushForPush(ctx, item, a.Project, base, &out)
	}
	run := factoryPrePushRun{Check: out.PrePush}
	if stopped {
		run.StopReason, run.Error, run.Output, run.Confirmed = out.StopReason, out.Error, out.Output, out.Confirmed
	} else if item.ReviewChoice != nil && item.ReviewChoice.SkipIfClean {
		run.PlanEvidence = h.factoryPrePushPlanEvidence(ctx, item, a.Project, base, head, &out)
	}
	return run, nil
}

func (h *factoryLocalHost) Restack(ctx context.Context, item FactoryItem, worker FactoryWorker, oldBase, newBase string) (head, tree string, conflicts []string, err error) {
	if h.git == nil {
		return "", "", nil, fmt.Errorf("factory: git unavailable")
	}
	return h.git.Restack(ctx, item, worker, oldBase, newBase)
}

func (h *factoryLocalHost) ReviewCarried(ctx context.Context, item FactoryItem, worker FactoryWorker, oldBase, oldHead, newBase, newHead string) (bool, error) {
	if h.git == nil {
		return false, fmt.Errorf("factory: git unavailable")
	}
	return h.git.ReviewCarried(ctx, item, worker, oldBase, oldHead, newBase, newHead)
}

func (h *factoryLocalHost) MergeTarget(ctx context.Context, item FactoryItem, worker FactoryWorker, head, target string) (newHead, tree string, conflicts []string, err error) {
	if h.git == nil {
		return "", "", nil, fmt.Errorf("factory: git unavailable")
	}
	return h.git.MergeTarget(ctx, item, worker, head, target)
}

func (h *factoryLocalHost) UndoTargetMerge(ctx context.Context, item FactoryItem, worker FactoryWorker, head string) error {
	if h.git == nil {
		return fmt.Errorf("factory: git unavailable")
	}
	return h.git.UndoTargetMerge(ctx, item, worker, head)
}

func (h *factoryLocalHost) ProduceResult(ctx context.Context, item FactoryItem, worker FactoryWorker, _ string) (factoryHostResult, error) {
	if h.git == nil {
		return factoryHostResult{}, fmt.Errorf("factory: git unavailable")
	}
	a, _, err := h.git.checkout(item, worker)
	if err != nil {
		return factoryHostResult{}, err
	}
	if worker.Role != "implementer" {
		return factoryHostResult{}, fmt.Errorf("factory: only implementer can publish")
	}
	head, tree, branch, dirty, err := h.git.state(ctx, a.Project)
	if err != nil {
		return factoryHostResult{}, err
	}
	if branch != item.Branch || dirty {
		return factoryHostResult{}, fmt.Errorf("factory: publication requires clean owned branch")
	}
	// Nothing travels from the local host (design H3, decision 3): its checkout
	// is the home's own, and the home reads the result in place. The base the
	// home named changes nothing here, and no bundle is made.
	return factoryHostResult{HeadSHA: head, TreeSHA: tree}, nil
}

// MirrorTips reports the home's own mirror of the item's repository. The local
// host's mirror is the home's mirror, so the home never has to send it
// anything; the answer is still truthful for a caller that asks.
func (h *factoryLocalHost) MirrorTips(ctx context.Context, item FactoryItem) (factoryMirrorTips, error) {
	if h.fleet == nil || h.fleet.git == nil || item.RepoID == "" {
		return factoryMirrorTips{RepoID: item.RepoID, Refs: map[string]string{}}, nil
	}
	return factoryMirrorTipsAt(ctx, h.fleet.git, item.RepoID, h.fleet.mirrorDirForSource(item.RepoID))
}

// ReceiveBundle refuses on the local host: its mirror is the home's mirror, so
// a bundle to it is a bundle to the repository the home already holds. The
// home never sends one (design H3, decision 3).
func (h *factoryLocalHost) ReceiveBundle(context.Context, FactoryItem, factoryBundleResult) error {
	return fmt.Errorf("%w: the local host shares the home's mirror; nothing travels to it", ErrFactoryRefused)
}

func (h *factoryLocalHost) Release(ctx context.Context, item FactoryItem, worker FactoryWorker) error {
	if h.fleet == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	if h.origin != "" {
		// A worker another daemon's factory ran here belongs to that origin's
		// grant, not to this daemon's own factory: the origin's retirement
		// and its revoked grant are the authority it has.
		return h.fleet.RetireOriginFactoryWorker(ctx, item, worker)
	}
	return h.fleet.RetireFactoryWorker(ctx, item, worker)
}
