package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// daemonRestartPath is the socket's restart route (P6 B5).
const daemonRestartPath = "/api/daemon/restart"

// restartRequestedInterval is how often a requested restart sweeps (decision 4).
var restartRequestedInterval = 2 * time.Second

// The two reasons a self restart names (decision 3).
const (
	selfRestartNewBuild  = "a new webbridge build"
	selfRestartRequested = "a restart was asked for"
)

// errNoOwnBinary is decision 7's refusal: a daemon that never recorded its own
// executable cannot restart itself.
var errNoOwnBinary = errors.New("this daemon cannot restart itself")

// SelfRestart is the fleet's decision to re-execute the daemon (decision 3).
type SelfRestart struct {
	Path    string // the binary to execute
	Version string // what its --version reported
	Reason  string // "a new webbridge build" or "a restart was asked for"
	// DrainID and Target are the coordinator's one-shot activation decision:
	// the operation it committed and the pair it committed for. Both are empty
	// for a legacy restart no drain operation governs, and for an explicit force
	// request, which walks over a drain rather than settling it.
	DrainID string
	Target  string
}

// restartDecision is the coordinator's one-shot answer to one restart attempt.
//
// Exactly one of the three outcomes is set:
//
//   - Legacy: no drain operation is recorded, so this is the plain restart the
//     daemon performed before drains existed.
//   - Committed: the coordinator committed `activating` for DrainID and Target,
//     and those two are what the main loop hands over to.
//   - Waiting: the operation is recorded but the decision is not taken; Waiting
//     names what holds it, and nothing restarts.
type restartDecision struct {
	Legacy    bool
	Committed bool
	DrainID   string
	Target    string
	Waiting   []string
}

// restartBarrier asks the instance's coordinator for the one-shot activation
// decision a restart needs (docs/daemon/durable-restart-drain.md, "Closing the
// last race").
//
// Only the coordinator commits an activation, so every non-forced restart — a
// passive build sweep and the legacy request alike — comes through here. The
// barrier installs the operation's gate on every live owner and seals the owner
// set before it asks, which is what makes the answer a statement about the whole
// fleet rather than about silence. A decision that cannot be committed is
// reported, never worked around: the caller keeps waiting.
//
// passive says the attempt is automatic build detection. A passive attempt is
// suppressed for the build a withdrawn or refused operation settled on, until a
// fresh explicit request or a different build (the design's suppression rule).
// An explicit request is the fresh request that lifts it.
func (f *Fleet) restartBarrier(ctx context.Context, passive bool, version string) restartDecision {
	d := f.drainOwners()
	if d == nil {
		return restartDecision{Legacy: true}
	}
	st := d.c.Status()
	if st.OperationID == "" {
		return restartDecision{Legacy: true}
	}
	switch st.Phase {
	case contract.DrainPhaseInstalling, contract.DrainPhaseDraining:
		// The operation that is in flight owns the decision. Asking every owner
		// for its gate and declaring the set complete is part of the barrier:
		// the coordinator refuses an activation over an owner set nobody sealed,
		// because that is indistinguishable from an empty one.
		f.InstallDrainGates(ctx)
		if st.Target == nil || st.Target.ID == "" {
			return restartDecision{Waiting: []string{"the drain records no target pair"}}
		}
		if st.Yield {
			// The operator asked running Factory worker turns to stop at a safe
			// point rather than be waited for (R5). Each one the bridge can still
			// reach is held and ended; a turn that does not reach its boundary is
			// left running, so the barrier below waits for it as it always did.
			f.yieldFactoryTurns(ctx)
		}
		after, err := d.c.TryActivate(d.inst, st.OperationID, st.Target.ID)
		switch {
		case err == nil:
			return restartDecision{Committed: true, DrainID: after.OperationID, Target: st.Target.ID}
		case errors.Is(err, ErrDrainNotReady):
			return restartDecision{Waiting: drainNotReadyWaiting(after, err)}
		case errors.Is(err, ErrDrainWithdrawing):
			return restartDecision{Waiting: []string{"the drain is being withdrawn"}}
		case errors.Is(err, ErrDrainActivating):
			return restartDecision{Waiting: []string{"activation is already under way"}}
		default:
			// A decision the journal could not commit is not a decision: the
			// record still says what it said, and nothing restarts.
			return restartDecision{Waiting: []string{headerLine(err.Error())}}
		}
	case contract.DrainPhaseWithdrawing:
		return restartDecision{Waiting: []string{"the drain is being withdrawn"}}
	case contract.DrainPhaseActivating, contract.DrainPhaseActive:
		return restartDecision{Waiting: []string{"activation is already under way"}}
	}
	// The operation settled without activating. A passive attempt for the build
	// it settled on stays suppressed; a different build, or an explicit request,
	// is the way past it.
	if !passive {
		return restartDecision{Legacy: true}
	}
	if st.Target != nil && version != "" && st.Target.Version == version {
		return restartDecision{Waiting: []string{
			"the drain settled as " + string(st.Phase) + " for this build"}}
	}
	return restartDecision{Legacy: true}
}

// drainWaitingLines renders the coordinator's blockers as the lines a status
// answer reports: who is holding the restart, in the operator's terms.
func drainWaitingLines(st contract.DrainStatus) []string {
	if len(st.Blockers) == 0 {
		return []string{"the drain is not ready to activate"}
	}
	lines := make([]string, 0, len(st.Blockers))
	for _, b := range st.Blockers {
		name := b.Name
		if name == "" {
			name = b.Owner
		}
		switch {
		case b.Detail != "":
			lines = append(lines, name+": "+b.Detail)
		case b.Installing:
			lines = append(lines, name+" is installing its drain gate")
		default:
			lines = append(lines, name+" has not sealed its gate")
		}
	}
	return lines
}

// drainNotReadyWaiting is what a refused activation reports as holding it: the
// blockers the owners listed, or, when none is listed, the coordinator's own
// reason. "Not ready" over an empty list tells an operator nothing to answer
// (an owner set nobody sealed, a reservation no owner shows).
func drainNotReadyWaiting(after contract.DrainStatus, err error) []string {
	if len(after.Blockers) == 0 {
		return []string{drainNotReadyLine(err)}
	}
	return drainWaitingLines(after)
}

// drainNotReadyLine is the coordinator's reason an activation was refused as
// not ready, without the sentinel's own prefix.
func drainNotReadyLine(err error) string {
	line := headerLine(err.Error())
	return strings.TrimPrefix(line, ErrDrainNotReady.Error()+": ")
}

// override commits `overridden` for the operation an explicit force restart
// walks over, so the durable outcome says a person chose the restart rather than
// reading as a drain that ran to completion. It is a no-op when no operation is
// in flight, and it never walks over an activation that has already committed:
// that record is what hands the process over, and rewriting it would lose the
// target the new generation is meant to be.
func (c *drainCoordinator) override(instanceID, reason string) (contract.DrainStatus, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkInstance(instanceID); err != nil {
		return c.statusLocked(), err
	}
	if !c.held {
		return c.statusLocked(), nil
	}
	switch c.rec.Phase {
	case drainstate.PhaseInstalling, drainstate.PhaseDraining, drainstate.PhaseWithdrawing:
	default:
		return c.statusLocked(), nil
	}
	next := c.nextRecordLocked(drainstate.PhaseOverridden)
	next.Error = reason
	// No effects: the operation is settled, and the work it was waiting on keeps
	// running until the process this decision restarted is gone.
	if err := c.commitLocked(c.rec.Revision, next, nil); err != nil {
		return c.statusLocked(), err
	}
	return c.statusLocked(), nil
}

// SetOwnBinary records the daemon's own executable for the sweep and the route.

func (f *Fleet) SetOwnBinary(path string) error {
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	f.sweepMu.Lock()
	defer f.sweepMu.Unlock()
	f.ownPath, f.ownInfo = path, info
	f.ownExe.Store(&path)
	f.selfRestart = make(chan SelfRestart, 1)
	return nil
}

// runningPair is the generation this daemon is running, which is what an
// operation records as the pair it replaces and an operator recovers to.
//
// What the daemon runs from is the ground truth: when its own executable is a
// staged generation, that generation is the answer, whatever order the catalog
// saw pairs staged in. A daemon on an installed binary, which no generation
// holds, falls back to the pair the catalog records as active.
func (f *Fleet) runningPair(catalog drainstate.Catalog) drainstate.Pair {
	if own := f.ownExe.Load(); own != nil {
		if pair, ok := drainstate.PairOfExecutable(f.stateDir, *own); ok {
			return pair
		}
	}
	return catalog.Active
}

// SelfRestarts delivers at most one SelfRestart.
func (f *Fleet) SelfRestarts() <-chan SelfRestart {
	return f.selfRestart
}

// hasOwnBinary reports whether the daemon recorded its own executable.
func (f *Fleet) hasOwnBinary() bool {
	f.sweepMu.Lock()
	defer f.sweepMu.Unlock()
	return f.ownPath != ""
}

// forceSelfRestart asks for a restart of the running build now, walking over
// any busy holder, as `marshal daemon restart --now` does.
func (f *Fleet) forceSelfRestart(reason string) {
	f.sweepMu.Lock()
	line := f.fireSelfRestart(context.Background(), reason, false, true)
	f.sweepMu.Unlock()
	slog.Default().Info("webbridge: forced the daemon to restart", "reason", reason, "progress", line)
}

// ownRestart is the daemon's own pending restart for GET /api/daemon. It is a
// fresh value: a caller never shares the field a sweep may be replacing.
func (f *Fleet) ownRestart() *DaemonRestart {
	f.ownRestartMu.Lock()
	defer f.ownRestartMu.Unlock()
	if f.ownRestartState == nil {
		return nil
	}
	out := *f.ownRestartState
	if f.ownRestartState.Reasons != nil {
		out.Reasons = append([]string(nil), f.ownRestartState.Reasons...)
	}
	return &out
}

// setOwnRestart replaces the daemon's own pending restart; nil clears it. The
// value is copied, so nothing outside ownRestartMu can read a torn state.
func (f *Fleet) setOwnRestart(state *DaemonRestart) {
	f.ownRestartMu.Lock()
	defer f.ownRestartMu.Unlock()
	if state == nil {
		f.ownRestartState = nil
		return
	}
	copied := *state
	if state.Reasons != nil {
		copied.Reasons = append([]string(nil), state.Reasons...)
	}
	f.ownRestartState = &copied
}

// sweepOwnRestart is the unasked restart at the end of a sweep: a replaced
// webbridge restarts the daemon once every child is walked and nothing holds it
// (decisions 3 and 4). The caller holds sweepMu.
func (f *Fleet) sweepOwnRestart(ctx context.Context, now time.Time) {
	// A fleet that is closing has no daemon left to restart: an in-flight
	// sweep would otherwise announce a restart and push a decision into a run
	// that has already returned. f.done may be nil, and a select with a nil
	// case and a default still takes the default.
	select {
	case <-f.done:
		return
	default:
	}
	if f.ownPath == "" || f.selfFired {
		return
	}
	// A recorded drain decides the daemon's own restart through the same
	// barrier whatever the file at ownPath does, and a managed update never
	// changes it.
	if f.driveDrain(ctx) {
		return
	}
	info, err := os.Stat(f.ownPath)
	if err != nil {
		// The file the daemon was started from is not readable right now, so
		// nothing is known about a new build: the state is left as it was.
		slog.Default().Warn("webbridge: stat its own binary", "path", f.ownPath, "err", err)
		return
	}
	if sameBinary(f.ownInfo, info) {
		// The daemon is running the build on disk. An unasked restart is about
		// that build, so it is over; a requested one is not, and it stays
		// reported until it fires or its client goes away (decision 4).
		if current := f.ownRestart(); current == nil || len(current.Reasons) == 0 || current.Reasons[0] != selfRestartRequested {
			f.setOwnRestart(nil)
		}
		return
	}
	if sameBinary(f.ownRefused, info) {
		// This exact build already failed its check, and restarting would
		// execute it: the refusal stands until the file changes (decision 9).
		return
	}

	holds := f.daemonHolds(ctx, now, true)
	state := &DaemonRestart{Reasons: []string{selfRestartNewBuild}}
	if len(holds) > 0 {
		state.WaitingFor = strings.Join(holds, ", ")
	}
	f.setOwnRestart(state)
	if len(holds) > 0 {
		return
	}
	f.fireSelfRestart(ctx, selfRestartNewBuild, true, false)
}

// daemonHolds lists what keeps the daemon from restarting at now: every
// project child's busy lines, the quiet lines when quiet is true, and the
// running agents (decision 1). The caller holds sweepMu.
//
// Under a hand-over those lines are not holds. The work they name runs inside an
// agent that outlives the re-exec, so the restart moves it rather than ending it,
// and the coordinator's final barrier is what decides — it refuses on everything
// the bridge itself is running, and on any agent whose own gate is not answered
// (fast restart, R3, Decision 3). Reporting the carried work here as well would
// make a hand-over impossible: this list is read before the barrier is asked, so
// a turn in flight would keep the restart waiting for itself.
//
// What is kept is the anomaly: a project that does not answer is not the agent's
// own work, and nothing else would report it.
func (f *Fleet) daemonHolds(ctx context.Context, now time.Time, quiet bool) []string {
	var lines []string
	seen := make(map[string]bool)
	add := func(line string) {
		if line == "" || seen[line] {
			return
		}
		seen[line] = true
		lines = append(lines, line)
	}
	carried := f.handoverInFlight()

	children := f.projectChildSnapshot()
	// Root order, so the first hold a caller reports is the same one twice.
	sort.Slice(children, func(i, j int) bool { return children[i].root < children[j].root })
	for _, pc := range children {
		pc.mu.Lock()
		child, reg, ready, recycling, root := pc.child, pc.reg, pc.ready, pc.recycling, pc.root
		pc.mu.Unlock()
		if child == nil || !ready || recycling != nil {
			// A child that is not serving yet, or is being replaced, is not
			// something a restart would interrupt: the sweep skips it too.
			continue
		}
		// Asked fresh, and never with pc.mu held: this is a request.
		state, err := f.askProjectState(ctx, pc)
		if err != nil {
			add("project " + root + " did not answer")
			continue
		}
		if carried {
			continue
		}
		for _, line := range state.Busy {
			add(line)
		}
		if quiet && reg != nil && !reg.quietSince(now.Add(-restartQuiet)) {
			add(waitingForQuiet)
		}
	}

	if carried {
		return lines
	}
	for _, a := range f.Snapshot() {
		name := a.Name
		if name == "" {
			name = a.ID
		}
		switch a.Status {
		case contract.AgentRunning:
			add("agent " + name + " is running")
		case contract.AgentAwaitingApproval, contract.AgentAwaitingQuestion:
			add("agent " + name + " is waiting for an answer")
		}
	}
	return lines
}

// handoverInFlight reports whether the operation recorded on this instance would
// be a hand-over under the agents running right now: the work they hold moves with
// them, so a restart does not wait for it. A full drain, and no operation at all,
// answer false, and both keep the pre-hand-over behaviour exactly.
func (f *Fleet) handoverInFlight() bool {
	d := f.drainOwners()
	if d == nil {
		return false
	}
	return d.c.liveKind() == drainstate.KindHandover
}

// fireSelfRestart checks the own binary, announces and sends; it answers the
// last progress line. With recheck, what holds the restart is asked again once
// the build check has passed: the check can take seconds, and a turn that
// starts in that window is ended by the restart, which decision 2 promises never
// to do for a restart nobody asked for — --now passes false because it asks for
// exactly that. The caller holds sweepMu.
//
// forced is the explicit `--now`: it is the one restart that walks over a drain,
// and it records that it did. Every other attempt takes the coordinator's final
// barrier, so only that coordinator can commit the one-shot activation decision
// a safe restart hands to the main loop.
func (f *Fleet) fireSelfRestart(ctx context.Context, reason string, recheck, forced bool) DaemonRestartProgress {
	if f.selfFired {
		// The decision is already made: the same version is answered, and
		// nothing is announced or sent a second time.
		return DaemonRestartProgress{Restarting: true, Version: f.selfVersion}
	}

	cctx, cancel := context.WithTimeout(ctx, buildCheckTimeout)
	version, managed, err := f.checkRestartBuild(cctx, forced)
	cancel()
	if err != nil && managed {
		// The refusal is about the staged pair's own copy, not about the file
		// this daemon runs from, so nothing is remembered against that file: a
		// later attempt checks the pair again.
		line := headerLine(err.Error())
		f.setOwnRestart(&DaemonRestart{Reasons: []string{reason}, Refused: line})
		slog.Default().Warn("webbridge: the staged build could not start", "err", line)
		return DaemonRestartProgress{Error: "the staged build could not start (" + line + ")"}
	}
	if err != nil {
		line := headerLine(err.Error())
		// The file on disk is what failed, so the refusal is recorded against
		// it: no later sweep restarts on this build (decision 9).
		if info, statErr := os.Stat(f.ownPath); statErr == nil {
			f.ownRefused = info
		}
		// The reason is the one this fire was asked for: what is refused is
		// this attempt, and a requested restart that fails must not report the
		// build sweep's reason instead. Only what the daemon is waiting for
		// carries over from what the status already said.
		state := &DaemonRestart{Reasons: []string{reason}, Refused: line}
		if current := f.ownRestart(); current != nil {
			state.WaitingFor = current.WaitingFor
		}
		f.setOwnRestart(state)
		slog.Default().Warn("webbridge: the new webbridge build could not start",
			"path", f.ownPath, "err", line)
		return DaemonRestartProgress{Error: "the new webbridge build could not start (" + line + ")"}
	}

	if recheck {
		// Asked fresh, after the check: the answer daemonHolds gave before it
		// is up to buildCheckTimeout old by now, and a restart does not end a
		// turn it never waited for. A new build keeps the quiet gate it was
		// swept with; a requested restart never waits on one (decision 4).
		holds := f.daemonHolds(ctx, time.Now(), reason == selfRestartNewBuild)
		if len(holds) > 0 {
			f.setOwnRestart(&DaemonRestart{Reasons: []string{reason}, WaitingFor: strings.Join(holds, ", ")})
			return DaemonRestartProgress{WaitingFor: holds}
		}
	}

	// The final barrier (docs/daemon/durable-restart-drain.md, "Closing the last
	// race"): a restart is committed by the instance's coordinator, over its
	// complete owner set and with nothing reserved, or it does not begin. The
	// passive sweep and the legacy request both come through here, so neither can
	// tear down work the operation still owns. A passive attempt takes no fence of
	// its own: it installs the operation's gate, which belongs to the operation,
	// and reports what holds it when it cannot commit.
	var decision restartDecision
	if forced {
		// An explicit force request walks over the drain. That is a durable
		// outcome of its own: the record says an operator overrode the operation,
		// rather than that the drain settled.
		if d := f.drainOwners(); d != nil {
			if _, err := d.c.override(d.inst, "an explicit force request restarted the daemon"); err != nil {
				slog.Default().Warn("webbridge: record the force restart", "err", err)
			}
		}
	} else {
		decision = f.restartBarrier(ctx, reason == selfRestartNewBuild, version)
		if !decision.Legacy && !decision.Committed {
			f.setOwnRestart(&DaemonRestart{
				Reasons:    []string{reason},
				WaitingFor: strings.Join(decision.Waiting, ", "),
			})
			return DaemonRestartProgress{WaitingFor: decision.Waiting}
		}
	}

	// Admission stays shut from here to the process's end. An activation says so
	// in the record (`activating`); a forced restart has to say so itself,
	// because `overridden` is a settled phase admission would otherwise reopen on
	// during the shutdown (docs/daemon/durable-restart-drain.md, "Durability and
	// failed activation").
	f.drainOwners().close()
	f.selfFired, f.selfVersion = true, version
	// The status keeps saying what is happening until the process re-executes:
	// with nothing left to wait for, the restart on its way would otherwise
	// read as none.
	f.setOwnRestart(&DaemonRestart{Reasons: []string{reason}})
	f.announceRestartAll(reason, version)
	// At most one decision per process, so a full channel means the decision
	// is already on its way; never block a sweep on a main that stopped
	// listening.
	select {
	case f.selfRestart <- SelfRestart{Path: f.ownPath, Version: version, Reason: reason,
		DrainID: decision.DrainID, Target: decision.Target}:
	default:
	}
	slog.Default().Info("webbridge: restarting the daemon", "version", version, "reason", reason)
	return DaemonRestartProgress{Restarting: true, Version: version}
}

// checkRestartBuild is the bounded check of the build a restart is about to
// hand over to, and answers its version. managed says the build checked is a
// staged pair rather than the file this daemon runs from.
//
// A restart a recorded drain governs hands over to the managed launcher, which
// runs the staged pair's private copies: the file this daemon was started from
// is the build being retired, and says nothing about the one that will run. For
// that restart the pair is what is checked — its two copies against the digests
// the operation recorded, then the bridge copy's own --version. A pair that no
// longer verifies is not refused here: the final barrier re-reads the same pair
// under its own lock and records the hold, which is the one place that decides
// it (TryActivate).
//
// Every other restart — a legacy request, an unmanaged daemon, a force request
// that walks over a drain — checks the file the daemon runs from, as it always
// has.
func (f *Fleet) checkRestartBuild(ctx context.Context, forced bool) (version string, managed bool, err error) {
	if !forced {
		if d := f.drainOwners(); d != nil {
			if target, ok := d.c.waitingTarget(); ok {
				if catalog, lerr := drainstate.LoadCatalog(f.stateDir); lerr == nil {
					if verifyStagedTarget(f.stateDir, target) != nil {
						return target.Version, true, nil
					}
					version, err = f.checkNewBuild(ctx, catalog.Selected.Bridge.Path)
					return version, true, err
				}
			}
		}
	}
	version, err = f.checkNewBuild(ctx, f.ownPath)
	return version, false, err
}

// BeginDrainDiscovery marks the start of finding the work owners a restored
// drain is decided over, and EndDrainDiscovery its end. A recorded drain is not
// driven to activation between them: an owner set still being found is not a
// complete one, however quiet it looks.
func (f *Fleet) BeginDrainDiscovery() { f.drainDiscovering.Store(true) }

// EndDrainDiscovery is the other half of BeginDrainDiscovery.
func (f *Fleet) EndDrainDiscovery() { f.drainDiscovering.Store(false) }

// driveDrain is what takes a recorded drain the rest of the way: it runs the
// restart barrier for an operation that is installing or draining, and fires the
// restart when the barrier commits. It reports whether a drain is in flight, in
// which case it has decided everything this sweep has to say about the daemon's
// own restart.
//
// A durable drain belongs to the daemon, not to the client that asked for it
// ("Closing SSH after acceptance has no effect"). The request that waits on a
// connection is one way to reach the barrier, and a replaced binary at the
// daemon's own path is another, but a managed deployment stages a new pair and
// never touches that path, so without this nothing re-evaluated a drain whose
// requester had gone. The barrier is the same one those paths take, so this
// adds no second way to decide, only a reason to ask. The caller holds sweepMu.
func (f *Fleet) driveDrain(ctx context.Context) bool {
	d := f.drainOwners()
	if d == nil {
		return false
	}
	if _, ok := d.c.waitingTarget(); !ok {
		return false
	}
	if f.drainDiscovering.Load() {
		// Still finding owners: asking the barrier now would seal a set that
		// is not complete yet.
		return true
	}
	// The same holds a requested restart waits on, so a daemon with work the
	// coordinator cannot see yet still says what it is waiting for.
	// Ask every owner for its gate before anything else is decided. What the
	// status reports for an owner is the last answer it gave, and the barrier is
	// the only other place that asks again: the holds below return before the
	// barrier whenever any agent is running, so without this an owner whose turn
	// had ended kept reporting the turn it had when its gate was installed, for
	// as long as any other agent ran. The request is idempotent in the owner and
	// seals nothing new (docs/daemon/durable-restart-drain.md, "Closing the last
	// race").
	f.InstallDrainGates(ctx)
	holds := f.daemonHolds(ctx, time.Now(), false)
	if len(holds) > 0 {
		f.setOwnRestart(&DaemonRestart{
			Reasons:    []string{selfRestartRequested},
			WaitingFor: strings.Join(holds, ", "),
		})
		return true
	}
	f.fireSelfRestart(ctx, selfRestartRequested, true, false)
	return true
}

// announceRestartAll is announceRestart for every tracked relay: every viewer
// of every child hears the same frame, because the restart ends them all.
func (f *Fleet) announceRestartAll(reason, version string) int {
	f.relayMu.Lock()
	regs := make([]*Registry, 0, len(f.relays))
	for reg := range f.relays {
		regs = append(regs, reg)
	}
	f.relayMu.Unlock()

	reached := 0
	for _, reg := range regs {
		reached += f.announceRestart(reg, reason, version)
	}
	return reached
}

// requestRestart serves one restart request until it fires, fails or ctx ends.
// Nothing is left behind when the caller goes away: the request withdraws by
// its context alone.
func (f *Fleet) requestRestart(ctx context.Context, now bool, progress func(DaemonRestartProgress)) error {
	if !f.hasOwnBinary() {
		return errNoOwnBinary
	}
	// The poll interval is read once, here: the loop's timing is not a setting
	// that changes under a request in flight, and reading it every pass would let
	// a caller that shortened it for this request change the wait under a request
	// that is already running.
	interval := restartRequestedInterval
	if now {
		f.sweepMu.Lock()
		// --now asks for the restart now: the busy child holding it is what
		// the caller asked to walk over, so nothing is asked again after the
		// build check.
		line := f.fireSelfRestart(ctx, selfRestartRequested, false, true)
		f.sweepMu.Unlock()
		progress(line)
		return nil
	}
	for {
		f.sweepMu.Lock()
		// An operation in flight is asked again before the holds are read, for
		// the reason driveDrain does: the holds return before the barrier.
		f.InstallDrainGates(ctx)
		holds := f.daemonHolds(ctx, time.Now(), false)
		var line DaemonRestartProgress
		if len(holds) > 0 {
			// Asked for and not yet possible: the status says so, so `marshal
			// daemon status` reports a request it is waiting on (decision 4).
			f.setOwnRestart(&DaemonRestart{
				Reasons:    []string{selfRestartRequested},
				WaitingFor: strings.Join(holds, ", "),
			})
		} else {
			line = f.fireSelfRestart(ctx, selfRestartRequested, true, false)
		}
		f.sweepMu.Unlock()
		if len(holds) > 0 {
			// The line is written without sweepMu held: a slow client must not
			// hold up a sweep.
			progress(DaemonRestartProgress{WaitingFor: holds})
		} else {
			progress(line)
			if line.Restarting || line.Error != "" {
				// The answer ended: it restarts, or it was refused.
				return nil
			}
			// The daemon went busy again while the build was checked, so the
			// request keeps waiting rather than ending a turn nobody asked to
			// end (decision 2).
		}
		select {
		case <-ctx.Done():
			f.withdrawRestartRequest()
			return ctx.Err()
		case <-f.done:
			// The fleet is closing: nothing is left to restart.
			f.withdrawRestartRequest()
			return nil
		case <-time.After(interval):
		}
	}
}

// withdrawRestartRequest clears the daemon's own pending restart when the
// request that asked for it has gone away.
//
// A request is withdrawn by its context alone — nothing else is left behind —
// so the status entry it published has to be cleared here too. Without this a
// client that disconnects, or a caller whose context is cancelled, leaves
// `marshal daemon status` reporting a restart nobody is waiting for. A restart
// that has already fired, or one published by another owner (a new build rather
// than a request), is left alone: this only withdraws the request it belongs to.
func (f *Fleet) withdrawRestartRequest() {
	f.sweepMu.Lock()
	defer f.sweepMu.Unlock()
	if f.selfFired {
		// The hand-over is already under way: its status is what the next
		// generation reports, and clearing it would erase a restart in flight.
		return
	}
	if current := f.ownRestart(); current != nil && len(current.Reasons) > 0 && current.Reasons[0] == selfRestartRequested {
		f.setOwnRestart(nil)
	}
}

// restartDaemon serves POST /api/daemon/restart on the socket (P6 B5). The
// answer is newline-delimited JSON: one line per sweep, ending with the fire
// or its refusal.
func (s *Server) restartDaemon(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "restart is a POST"})
		return
	}
	if s.fleet == nil || !s.fleet.hasOwnBinary() {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": errNoOwnBinary.Error()})
		return
	}

	// An empty body is {"now": false}: the request asks for a restart, not
	// necessarily this second.
	var req DaemonRestartRequest
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err := dec.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body: " + err.Error()})
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	progress := func(line DaemonRestartProgress) {
		data, err := json.Marshal(line)
		if err != nil {
			return
		}
		data = append(data, '\n')
		if _, err := w.Write(data); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	if err := s.fleet.requestRestart(r.Context(), req.Now, progress); err != nil && !errors.Is(err, context.Canceled) {
		slog.Default().Warn("webbridge: restart request ended", "err", err)
	}
}

// The durable restart's own mutation routes (docs/daemon/durable-restart-drain.md,
// plan 5 task 1). They are the socket's operations: draining a daemon is its
// owner's decision, so the network listener answers both 404 and a host forward
// refuses them (http.go's socketOnly).
const (
	daemonDrainStartPath     = "/api/daemon/drain/start"
	daemonDrainWithdrawPath  = "/api/daemon/drain/withdraw"
	daemonDrainSupersedePath = "/api/daemon/drain/supersede"
	daemonDrainYieldPath     = "/api/daemon/drain/yield"
)

// daemonDrainStartRequest is POST /api/daemon/drain/start's body: the instance
// the caller believes it is talking to and the staged pair it asks for. The
// revision it observed rides If-Match, so a request the daemon cannot compare
// is refused rather than guessed at.
//
// Yield asks the new operation to pause running Factory worker turns at a safe
// point rather than wait for them (R5). It is omitted on every drain that did
// not ask, so a request that never mentions it records exactly what it always
// did.
type daemonDrainStartRequest struct {
	InstanceID string `json:"instanceId"`
	TargetID   string `json:"targetId"`
	Yield      bool   `json:"yield,omitempty"`
}

// daemonDrainWithdrawRequest is POST /api/daemon/drain/withdraw's body: the
// instance and the one operation the caller withdraws. A withdrawal never names
// "whatever is in flight".
type daemonDrainWithdrawRequest struct {
	InstanceID string `json:"instanceId"`
	DrainID    string `json:"drainId"`
}

// daemonDrainSupersedeRequest is POST /api/daemon/drain/supersede's body: the
// instance, the one waiting operation the caller retargets, and the pair it
// retargets it to. The pair's bytes come from the instance's own catalog, so a
// caller names an identity and never a path.
type daemonDrainSupersedeRequest struct {
	InstanceID string `json:"instanceId"`
	DrainID    string `json:"drainId"`
	TargetID   string `json:"targetId"`
}

// daemonDrainYieldRequest is POST /api/daemon/drain/yield's body: the instance
// and the one waiting operation the caller asks to yield running Factory worker
// turns at a safe point (R5).
//
// It takes only those two identities: a yield is a request on an operation that
// is already recorded, and it carries no pair, no path and no force option.
type daemonDrainYieldRequest struct {
	InstanceID string `json:"instanceId"`
	DrainID    string `json:"drainId"`
}

// drainAnswer is what both routes answer: the operation the daemon
// authoritatively holds, and its sentence when it refused the mutation. The
// operation is present either way, so a caller that lost an answer reads the
// same document a caller that received one did.
type drainAnswer struct {
	Drain contract.DrainStatus `json:"drain"`
	Error string               `json:"error,omitempty"`
}

// startDrain serves POST /api/daemon/drain/start: it records the operator's
// request for the staged pair, closing admission for it, and answers with the
// operation the coordinator now holds.
//
// Acceptance means the intent is durable: the record is committed before this
// answers, so a caller whose connection drops has still asked, and the status
// route reports what became of it. The request names only the pair's identity;
// the bytes it records come from the instance's own catalog, so a caller cannot
// name a path or a build the daemon has not staged.
func (s *Server) startDrain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, drainAnswer{Error: "a drain start is a POST"})
		return
	}
	d := s.drainAccount()
	if d == nil {
		writeJSON(w, http.StatusNotImplemented, drainAnswer{Error: "this daemon does not serve durable restarts"})
		return
	}

	var req daemonDrainStartRequest
	if !s.decodeDrainBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.TargetID) == "" || strings.TrimSpace(req.InstanceID) == "" {
		writeJSON(w, http.StatusBadRequest, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "a drain start needs the instance and the staged pair it is for",
		})
		return
	}
	observed, ok := observedRevision(r.Header.Get("If-Match"))
	if !ok {
		// The compare-and-start is the whole point: without the revision the
		// caller observed, the daemon cannot tell an identical retry from a
		// deliberate new operation, so it refuses rather than guessing.
		writeJSON(w, http.StatusPreconditionRequired, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "a drain start needs the revision it observed in If-Match",
		})
		return
	}

	catalog, err := drainstate.LoadCatalog(s.fleet.stateDir)
	switch {
	case errors.Is(err, drainstate.ErrNoCatalog):
		writeJSON(w, http.StatusConflict, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "nothing is staged: run `marshal daemon stage --from DIR` first",
		})
		return
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "read the staged pair: " + headerLine(err.Error()),
		})
		return
	}
	if catalog.Selected.ID != req.TargetID {
		// The identity is what names a pair: a caller that names another one is
		// asking for a build this instance did not stage, which is a conflict
		// the caller resolves by reading the status again.
		writeJSON(w, http.StatusConflict, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "the staged pair is " + catalog.Selected.ID + ", not " + req.TargetID,
		})
		return
	}

	// The kind of the operation is decided over the agents running now, so the
	// facts are published before the request that decides it (fast restart, R3).
	s.fleet.refreshDrainAgents()
	st, err := d.c.StartWithYield(req.InstanceID, catalog.Selected.Pair, s.fleet.runningPair(catalog), observed, req.Yield)
	if err != nil {
		s.writeDrainRefusal(w, d, st, err)
		return
	}
	// The intent is durable; asking the owners for their gates is progress, not
	// acceptance, so a busy turn does not hold this answer up — the request is a
	// control call each child answers beside its work.
	s.fleet.InstallDrainGates(r.Context())
	writeJSON(w, http.StatusOK, drainAnswer{Drain: s.drainStatusOf(d)})
}

// withdrawDrain serves POST /api/daemon/drain/withdraw: it commits the
// withdrawal of the one operation the caller names and answers with it.
//
// It is idempotent, so a caller that lost the answer repeats it and reads the
// state the first one reached. Once activation has committed, the withdrawal is
// refused with the phase that won rather than pretending to take it back.
func (s *Server) withdrawDrain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, drainAnswer{Error: "a drain withdrawal is a POST"})
		return
	}
	d := s.drainAccount()
	if d == nil {
		writeJSON(w, http.StatusNotImplemented, drainAnswer{Error: "this daemon does not serve durable restarts"})
		return
	}

	var req daemonDrainWithdrawRequest
	if !s.decodeDrainBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.DrainID) == "" || strings.TrimSpace(req.InstanceID) == "" {
		writeJSON(w, http.StatusBadRequest, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "a drain withdrawal needs the instance and the operation it withdraws",
		})
		return
	}

	st, err := d.c.Withdraw(req.InstanceID, req.DrainID)
	if err != nil {
		s.writeDrainRefusal(w, d, st, err)
		return
	}
	// The withdrawal is committed; a reachable owner is asked to thaw, and one
	// that does not answer stays visible and retryable.
	s.fleet.ThawDrainGates(r.Context())
	writeJSON(w, http.StatusOK, drainAnswer{Drain: s.drainStatusOf(d)})
}

// supersedeDrain serves POST /api/daemon/drain/supersede: it retargets the one
// waiting operation the caller names at the pair this instance has staged, in one
// durable commit (R7).
//
// It is the third of the socket's drain mutations, and socket-only like the other
// two: which build a daemon installs is its owner's decision. A caller that lost
// the answer reads the status route, which reports the operation and its target
// either way. The pair's bytes come from the catalog, so a caller cannot name a
// path or a build this daemon did not stage.
func (s *Server) supersedeDrain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, drainAnswer{Error: "a drain supersede is a POST"})
		return
	}
	d := s.drainAccount()
	if d == nil {
		writeJSON(w, http.StatusNotImplemented, drainAnswer{Error: "this daemon does not serve durable restarts"})
		return
	}

	var req daemonDrainSupersedeRequest
	if !s.decodeDrainBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.TargetID) == "" || strings.TrimSpace(req.DrainID) == "" || strings.TrimSpace(req.InstanceID) == "" {
		writeJSON(w, http.StatusBadRequest, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "a drain supersede needs the instance, the operation it retargets and the staged pair",
		})
		return
	}

	catalog, err := drainstate.LoadCatalog(s.fleet.stateDir)
	switch {
	case errors.Is(err, drainstate.ErrNoCatalog):
		writeJSON(w, http.StatusConflict, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "nothing is staged: run `marshal daemon stage --from DIR` first",
		})
		return
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "read the staged pair: " + headerLine(err.Error()),
		})
		return
	}
	if catalog.Selected.ID != req.TargetID {
		// The identity is what names a pair: a retarget to a build this instance
		// did not stage is a conflict the caller resolves by reading the status.
		writeJSON(w, http.StatusConflict, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "the staged pair is " + catalog.Selected.ID + ", not " + req.TargetID,
		})
		return
	}

	st, err := d.c.Supersede(req.InstanceID, req.DrainID, catalog.Selected.Pair)
	if err != nil {
		s.writeDrainRefusal(w, d, st, err)
		return
	}
	// Nothing is asked of an owner: every gate that was closed stays closed, and
	// every acknowledgement its owner gave stays current.
	writeJSON(w, http.StatusOK, drainAnswer{Drain: s.drainStatusOf(d)})
}

// yieldDrain serves POST /api/daemon/drain/yield: it records the operator's
// request that the one waiting operation the caller names yield running Factory
// worker turns at a safe point (R5).
//
// It is socket-only like the other three drain mutations, and it takes only the
// instance and the operation: a yield never names a pair, a path or a force
// option, and it is never the default. A repeat reports the operation without
// writing another revision, and an operation that has committed past waiting
// refuses it rather than pretending to shorten it.
func (s *Server) yieldDrain(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, drainAnswer{Error: "a drain yield is a POST"})
		return
	}
	d := s.drainAccount()
	if d == nil {
		writeJSON(w, http.StatusNotImplemented, drainAnswer{Error: "this daemon does not serve durable restarts"})
		return
	}

	var req daemonDrainYieldRequest
	if !s.decodeDrainBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.DrainID) == "" || strings.TrimSpace(req.InstanceID) == "" {
		writeJSON(w, http.StatusBadRequest, drainAnswer{
			Drain: s.drainStatusOf(d),
			Error: "a drain yield needs the instance and the operation it shortens",
		})
		return
	}

	st, err := d.c.SetYield(req.InstanceID, req.DrainID)
	if err != nil {
		s.writeDrainRefusal(w, d, st, err)
		return
	}
	writeJSON(w, http.StatusOK, drainAnswer{Drain: s.drainStatusOf(d)})
}

// drainAccount is the fleet's drain account, nil when this server has no
// coordinator to serve a durable restart with.
func (s *Server) drainAccount() *fleetDrain {
	if s.fleet == nil {
		return nil
	}
	return s.fleet.drainOwners()
}

// decodeDrainBody decodes one drain mutation's body, answering the caller
// itself when it cannot. It reports whether the caller should carry on.
func (s *Server) decodeDrainBody(w http.ResponseWriter, r *http.Request, into any) bool {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err := dec.Decode(into); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, drainAnswer{Error: "invalid JSON body: " + err.Error()})
		return false
	}
	return true
}

// writeDrainRefusal answers a refused mutation with the coordinator's own
// status and sentence, at the code that names the refusal.
func (s *Server) writeDrainRefusal(w http.ResponseWriter, d *fleetDrain, st contract.DrainStatus, err error) {
	code := http.StatusConflict
	switch {
	case errors.Is(err, ErrDrainGone):
		code = http.StatusNotFound
	case errors.Is(err, ErrDrainCommit):
		code = http.StatusInternalServerError
	case errors.Is(err, ErrDrainConflict), errors.Is(err, ErrDrainStale),
		errors.Is(err, ErrDrainWithdrawing), errors.Is(err, ErrDrainActivating),
		errors.Is(err, ErrDrainNotReady), errors.Is(err, ErrDrainForeignInstance):
		code = http.StatusConflict
	}
	// The refusal carries the operation the daemon authoritatively holds, not
	// the one the caller asked for: a caller that lost a race reads what won.
	if st.InstanceID == "" {
		st = s.drainStatusOf(d)
	}
	writeJSON(w, code, drainAnswer{Drain: st, Error: headerLine(err.Error())})
}

// observedRevision reads the journal revision a caller observed from an
// If-Match header. An entity tag's quotes are trimmed, so a caller that sends
// `"4"` as well as `4` is understood.
func observedRevision(v string) (uint64, bool) {
	v = strings.Trim(strings.TrimSpace(v), `"`)
	if v == "" || v == "*" {
		return 0, false
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}
