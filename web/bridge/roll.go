package bridge

// Agents roll onto a new marshal build (fast restart, R4).
//
// After a hand-over the daemon runs a new pair but the agents that came
// through it keep the `marshal` they started on. Each one moves to the
// daemon's current build at its own next quiet moment, one at a time, and
// nothing in the roll holds a drain or admission.
//
// A factory worker moves at its item's step boundary, which the controller
// journals as a park with the step it resumes into (factory_controller.go,
// parkStaleWorker). An operator's agent — one no factory item owns — moves when
// it has no turn, watch or command running, no answer it is waiting for, and no
// viewer that typed in the last minute. Its viewers are told first, as a
// project child's are, and its session is restored the way a daemon restart
// restores one.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sort"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// rollQuiet is how long an agent's viewers must have been silent before it
	// rolls (decision 3): a person typing into a session is not interrupted by
	// a restart they did not ask for. It is the project child's rule
	// (restartQuiet) made shorter, because an agent's roll restores its session
	// rather than losing the turn it was between.
	rollQuiet = time.Minute
	// rollSweepInterval is how often the roll loop looks for an agent to move.
	// It is the restart sweep's interval: both are the same kind of quiet
	// housekeeping and neither is urgent.
	rollSweepInterval = restartSweepInterval
	// rollReasonMax caps the error text a failed roll puts in the status, so a
	// long start error does not become the whole list.
	rollReasonMax = 160
)

// The reasons a stale agent's status carries for not having rolled yet
// (decision 5). They are the operator's words, not the scheduler's.
const (
	rollWaitingTurn    = "a turn is running"
	rollWaitingAsk     = "waiting for an answer"
	rollWaitingViewer  = "a viewer is typing"
	rollWaitingStep    = "waiting for its step"
	rollWaitingItsTurn = "waiting its turn"
	// rollWaitingCollecting is why a factory worker whose item is collecting a
	// turn that ended without a report has not rolled: the item is not at a step
	// boundary yet, and the collection settles the step first.
	rollWaitingCollecting = "collecting a turn that has ended"
	// rollWaitingDrain is why nothing rolls while a drain owns the agents'
	// lifetimes (RollStaleAgents refuses then).
	rollWaitingDrain = "a daemon update is in flight"
	// rollWaitingFailed is the prefix of the reason an agent whose roll
	// stopped its old process and then failed to start again reports.
	rollWaitingFailed = "restarting failed"
)

// rollReason is the reason a viewer is given for its agent's restart. The
// viewer's own screen reads "<label> is restarting: <reason>", so the version
// is folded into the reason: the version field on the frame is carried for
// clients that want it, but no viewer renders it, and a roll nobody can see
// the build of is a restart for no stated cause.
func rollReason(version string) string {
	if version == "" {
		return "a new marshal build"
	}
	return "onto " + version + ", a new marshal build"
}

// rollFailure is one agent whose roll stopped its old process and whose resume
// onto the current build then failed (fast restart, R4 decision 3).
type rollFailure struct {
	Agent   string
	Project string
	// Build is the marshal version the stopped process was running, for the
	// status: the agent is not on the new build yet.
	Build string
	// Err is the failure as the status shows it.
	Err string
}

// staleAgent is one live agent whose own process runs an older marshal build
// than the daemon's current one (fast restart, R4 decision 1).
type staleAgent struct {
	Agent  Agent
	Record agentRecord
	// Build is the marshal version the agent's record names, for the status.
	Build string
}

// digestCache remembers one marshal binary's digest by the identity of the
// file it was taken from, so a sweep does not rehash a fifty-megabyte binary
// that has not changed.
type digestCacheEntry struct {
	mu     sync.Mutex
	path   string
	info   os.FileInfo
	digest string
}

var marshalDigests digestCacheEntry

// binaryDigest is the "sha256:<hex>" digest of the file at path — the form
// every digest in this tree is written in — cached by the file's identity. A
// bare name is resolved through PATH first, as the child's own process is.
func binaryDigest(path string) (string, error) {
	if path == "" {
		return "", errors.New("bridge: no marshal binary to digest")
	}
	resolved, err := exec.LookPath(path)
	if err != nil {
		resolved = path
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	marshalDigests.mu.Lock()
	if marshalDigests.path == resolved && sameBinary(marshalDigests.info, info) {
		digest := marshalDigests.digest
		marshalDigests.mu.Unlock()
		return digest, nil
	}
	marshalDigests.mu.Unlock()

	f, err := os.Open(resolved)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	digest := "sha256:" + hex.EncodeToString(h.Sum(nil))
	marshalDigests.mu.Lock()
	marshalDigests.path, marshalDigests.info, marshalDigests.digest = resolved, info, digest
	marshalDigests.mu.Unlock()
	return digest, nil
}

// digestOrEmpty is binaryDigest with a failure read as "no digest recorded":
// a record without one falls back to the version, so a binary that has since
// been removed must not fail an agent start.
func digestOrEmpty(path string) string {
	digest, err := binaryDigest(path)
	if err != nil {
		slog.Default().Debug("webbridge: an agent's marshal binary cannot be hashed",
			"bin", path, "err", err)
		return ""
	}
	return digest
}

// currentMarshalDigest is the digest of the marshal build this daemon starts
// new agents from: the active pair's own copy when the instance runs a staged
// pair, and the installed binary otherwise. An empty digest — a daemon with no
// readable marshal — makes nothing stale, because a roll would only guess at
// what it was moving an agent onto.
func (f *Fleet) currentMarshalDigest() string {
	if f == nil || f.marshalBin == "" {
		return ""
	}
	digest, err := binaryDigest(f.marshalBin)
	if err != nil {
		slog.Default().Debug("webbridge: the marshal binary cannot be hashed",
			"bin", f.marshalBin, "err", err)
		return ""
	}
	return digest
}

// recordOlderMarshal reports whether a socket record names a marshal build
// other than the daemon's current one. The digest is what decides; a record
// written before the digest was recorded falls back to the version it names,
// which is the one other fact it carries.
func recordOlderMarshal(rec agentRecord, digest string, fleet *Fleet) bool {
	if digest != "" && rec.MarshalDigest != "" {
		return rec.MarshalDigest != digest
	}
	if rec.Version != "" && fleet != nil && fleet.buildVersion != "" {
		return rec.Version != fleet.buildVersion
	}
	return false
}

// staleRecordFor is staleAgentRecord for a runtime already in hand, so an
// observation over many workers does not resolve each one twice.
func (f *Fleet) staleRecordFor(rt *agentRuntime) (agentRecord, bool) {
	if f == nil || f.stateDir == "" || rt == nil || rt.child == nil {
		return agentRecord{}, false
	}
	if rt.project != nil || rt.containerized || rt.child.Containerized {
		return agentRecord{}, false
	}
	if rt.child.Socket == nil {
		return agentRecord{}, false
	}
	rec, err := readAgentRecord(agentRecordPath(f.stateDir, rt.child.Socket.Key))
	if err != nil {
		return agentRecord{}, false
	}
	return rec, true
}

// staleAgentRecord is the socket record of one live agent's own child, when
// that agent runs a process of its own that this plan may roll: a project's
// shared child is the project's process and a container's build is its image,
// so neither is here.
func (f *Fleet) staleAgentRecord(a Agent) (agentRecord, bool) {
	if f == nil || f.stateDir == "" {
		return agentRecord{}, false
	}
	rt, err := f.runtimeForAgent(a.ID)
	if err != nil || rt == nil {
		return agentRecord{}, false
	}
	return f.staleRecordFor(rt)
}

// agentStale reports whether one agent's own process runs an older marshal
// build than the daemon's (fast restart, R4 decision 1): the fact a factory
// worker's roll turns on.
func (f *Fleet) agentStale(a Agent) bool {
	rec, ok := f.staleAgentRecord(a)
	if !ok {
		return false
	}
	digest := f.currentMarshalDigest()
	if digest == "" {
		return false
	}
	return recordOlderMarshal(rec, digest, f)
}

// agentStaleAt is agentStale for a runtime in hand: the worker observation
// resolves the runtime itself, so asking twice per worker per tick is a record
// read and a map lock it does not need.
func (f *Fleet) agentStaleAt(rt *agentRuntime) bool {
	rec, ok := f.staleRecordFor(rt)
	if !ok {
		return false
	}
	digest := f.currentMarshalDigest()
	if digest == "" {
		return false
	}
	return recordOlderMarshal(rec, digest, f)
}

// staleAgents lists the live agents whose own process runs an older marshal
// build than the daemon's (fast restart, R4 decision 1).
//
// A containerized agent is not here: its build is its image, which the
// existing image check decides, and this plan does not roll it. Nor is an
// agent on a project's shared child — that process belongs to the project and
// the restart sweep already recycles it (restart.go).
func (f *Fleet) staleAgents() []staleAgent {
	if f == nil || f.stateDir == "" {
		return nil
	}
	digest := f.currentMarshalDigest()
	if digest == "" {
		return nil
	}
	var out []staleAgent
	for _, a := range f.ws.Agents() {
		rec, ok := f.staleAgentRecord(a)
		if !ok || !recordOlderMarshal(rec, digest, f) {
			continue
		}
		out = append(out, staleAgent{Agent: a, Record: rec, Build: rec.Version})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Agent.ID < out[j].Agent.ID })
	return out
}

// factoryCollectingItem reports whether the fleet's factory journal says item
// id is collecting a turn that ended without a report (factoryCollectingTurn).
// It reads the journal through the fleet's factory seam, so the roll loop never
// reaches the controller itself; a fleet with no controller, or an item it does
// not know, answers false.
func (f *Fleet) factoryCollectingItem(id string) bool {
	item, ok := f.factoryItem(id)
	return ok && factoryCollectingTurn(item) != ""
}

// rollWaiting is why a stale agent has not rolled yet, or "" when nothing
// holds it (fast restart, R4 decisions 2 and 3). It reads only the bridge's own
// state, so a status read can ask it without a request to the agent.
func (f *Fleet) rollWaiting(a Agent, rt *agentRuntime, now time.Time) string {
	sid := f.sessionIDFor(rt)
	if rt.reg != nil {
		if info, ok := rt.reg.lookup(sid); ok && info.Busy {
			return rollWaitingTurn
		}
		if rt.reg.Pending(sid) != "" {
			return rollWaitingAsk
		}
		if !rt.reg.quietSince(now.Add(-rollQuiet)) {
			return rollWaitingViewer
		}
	}
	if a.FactoryItemID != "" {
		// A factory worker moves at its item's step boundary, which the
		// controller journals. While the item is collecting a turn whose worker
		// reports no turn running, the collection settles the step first.
		if f.factoryCollectingItem(a.FactoryItemID) {
			return rollWaitingCollecting
		}
		return rollWaitingStep
	}
	return ""
}

// rollIdleSince is when the agent last did anything the bridge saw: its newest
// session activity, or the moment its process started when no session was ever
// tracked. The longest idle rolls first (decision 4).
func (f *Fleet) rollIdleSince(sa staleAgent, rt *agentRuntime) time.Time {
	if rt != nil && rt.reg != nil {
		if newest := rt.reg.lastActivity(); !newest.IsZero() {
			return newest
		}
	}
	if !sa.Record.StartedAt.IsZero() {
		return sa.Record.StartedAt
	}
	return sa.Agent.CreatedAt
}

// rollCandidate is one stale operator agent that nothing holds back, with the
// moment it went idle.
type rollCandidate struct {
	stale staleAgent
	rt    *agentRuntime
	idle  time.Time
}

// rollCandidates is the stale agents this loop may move now — the ones no
// factory item owns and nothing holds — the longest idle first (decision 4).
func (f *Fleet) rollCandidates(now time.Time) []rollCandidate {
	var out []rollCandidate
	for _, sa := range f.staleAgents() {
		if sa.Agent.FactoryItemID != "" {
			// A factory worker rolls at its item's step boundary, never here.
			continue
		}
		rt, err := f.runtimeForAgent(sa.Agent.ID)
		if err != nil || rt == nil {
			continue
		}
		if f.rollWaiting(sa.Agent, rt, now) != "" {
			continue
		}
		out = append(out, rollCandidate{stale: sa, rt: rt, idle: f.rollIdleSince(sa, rt)})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].idle.Equal(out[j].idle) {
			return out[i].idle.Before(out[j].idle)
		}
		return out[i].stale.Agent.ID < out[j].stale.Agent.ID
	})
	return out
}

// rollingStatus is the daemon's list of the agents still on an older marshal
// build, each with the build it runs and what holds its roll back (decision 5).
// Nothing in the roll is a drain: reading this holds nothing and starts
// nothing.
func (f *Fleet) rollingStatus(now time.Time) []contract.DaemonRolling {
	stale := f.staleAgents()
	failed := f.rollFailures()
	if len(stale) == 0 && len(failed) == 0 {
		return nil
	}
	// Which of the rollable agents rolls next: everything else that nothing
	// else holds is waiting its turn. While a drain is in flight the loop rolls
	// nothing at all, so nothing is next and the drain is what holds them.
	next := ""
	draining := f.intakeGateClosed()
	if !draining {
		if c := f.rollCandidates(now); len(c) > 0 {
			next = c[0].stale.Agent.ID
		}
	}
	out := make([]contract.DaemonRolling, 0, len(stale)+len(failed))
	seen := make(map[string]bool, len(stale))
	for _, sa := range stale {
		seen[sa.Agent.ID] = true
		waiting := ""
		if rt, err := f.runtimeForAgent(sa.Agent.ID); err == nil && rt != nil {
			waiting = f.rollWaiting(sa.Agent, rt, now)
		}
		if waiting == "" {
			if draining {
				waiting = rollWaitingDrain
			} else if sa.Agent.ID != next {
				waiting = rollWaitingItsTurn
			}
		}
		out = append(out, contract.DaemonRolling{
			AgentID:     sa.Agent.ID,
			ProjectRoot: sa.Agent.Project,
			Build:       sa.Build,
			Waiting:     waiting,
		})
	}
	// An agent whose roll stopped its old process and whose resume then failed
	// has no runtime and no record, so staleAgents no longer sees it. It is the
	// one entry an operator most needs: the agent is down, not merely old.
	sort.Slice(failed, func(i, j int) bool { return failed[i].Agent < failed[j].Agent })
	for _, fail := range failed {
		if seen[fail.Agent] {
			continue
		}
		out = append(out, contract.DaemonRolling{
			AgentID:     fail.Agent,
			ProjectRoot: fail.Project,
			Build:       fail.Build,
			Waiting:     fail.Err,
		})
	}
	return out
}

// rollFailures is a snapshot of the agents whose roll left them stopped.
func (f *Fleet) rollFailures() []rollFailure {
	f.rollFailedMu.Lock()
	defer f.rollFailedMu.Unlock()
	if len(f.rollFailed) == 0 {
		return nil
	}
	out := make([]rollFailure, 0, len(f.rollFailed))
	for _, fail := range f.rollFailed {
		out = append(out, fail)
	}
	return out
}

// recordRollFailure remembers an agent whose roll stopped its old process and
// then failed to start again (decision 3), so the next sweep retries it and
// the status says it is down.
func (f *Fleet) recordRollFailure(sa staleAgent, err error) {
	msg := err.Error()
	if len(msg) > rollReasonMax {
		msg = msg[:rollReasonMax]
	}
	f.rollFailedMu.Lock()
	defer f.rollFailedMu.Unlock()
	if f.rollFailed == nil {
		f.rollFailed = map[string]rollFailure{}
	}
	f.rollFailed[sa.Agent.ID] = rollFailure{
		Agent:   sa.Agent.ID,
		Project: sa.Agent.Project,
		Build:   sa.Build,
		Err:     rollWaitingFailed + ": " + msg,
	}
}

// clearRollFailure forgets a failed roll: the agent is back, or it is gone.
func (f *Fleet) clearRollFailure(id string) {
	f.rollFailedMu.Lock()
	defer f.rollFailedMu.Unlock()
	delete(f.rollFailed, id)
}

// retryRolled resumes one agent whose earlier roll stopped it and could not
// start it again, and reports whether it is back (decision 3). A roll that
// ends with nothing running would otherwise leave the agent down until a person
// resumed it, because the record its staleness was read from went with the
// process.
func (f *Fleet) retryRolled(ctx context.Context) bool {
	for _, fail := range f.rollFailures() {
		a, ok := f.ws.Agent(fail.Agent)
		if !ok || a.DesiredLifecycle == DesiredPaused {
			// Removed, or an operator paused it: there is nothing to bring back.
			// An agent with no intent recorded is retried: a failed resume's
			// revert leaves it unset, and the roll is what stopped it.
			f.clearRollFailure(fail.Agent)
			continue
		}
		if err := f.resume(ctx, a.ID, true); err != nil {
			f.rollFailedMu.Lock()
			if kept, ok := f.rollFailed[a.ID]; ok {
				msg := err.Error()
				if len(msg) > rollReasonMax {
					msg = msg[:rollReasonMax]
				}
				kept.Err = rollWaitingFailed + ": " + msg
				f.rollFailed[a.ID] = kept
			}
			f.rollFailedMu.Unlock()
			slog.Default().Warn("webbridge: restoring an agent whose roll failed did not start it",
				"agent", a.ID, "err", err)
			// Nothing started, so the pass may still roll another agent: the one
			// at a time rule is about resumes that cost a prompt.
			continue
		}
		f.clearRollFailure(a.ID)
		slog.Default().Info("webbridge: restored an agent whose roll failed",
			"agent", a.ID, "version", f.buildVersion)
		return true
	}
	return false
}

// RunAgentRoll rolls stale agents onto the daemon's current marshal every
// rollSweepInterval until ctx ends or the fleet closes.
func (f *Fleet) RunAgentRoll(ctx context.Context) {
	ticker := time.NewTicker(rollSweepInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.done:
			return
		case <-ticker.C:
			f.RollStaleAgents(ctx, time.Now())
		}
	}
}

// RollStaleAgents moves at most one stale operator agent onto the daemon's
// current marshal, the one that has been idle longest (fast restart, R4
// decisions 3 and 4), and reports whether it rolled one.
//
// One at a time is the whole point: a resume costs a full prompt, so a burst
// after a deploy would spend the prompt cache of every worker together. The
// rest wait their turn and say so in the daemon's status.
//
// It holds no drain and no admission: an agent that is not quiet is left alone
// and nothing is waited for.
func (f *Fleet) RollStaleAgents(ctx context.Context, now time.Time) bool {
	if f == nil || f.intakeGateClosed() {
		// A drain owns every agent's lifetime until it settles: rolling one
		// under it would invalidate the acknowledgement that accounted for its
		// process (docs/daemon/durable-restart-drain.md, "Closing the last
		// race").
		return false
	}
	// One roll at a time per host. A second sweep that arrives while one is in
	// flight returns rather than queueing behind it.
	if !f.rollMu.TryLock() {
		return false
	}
	defer f.rollMu.Unlock()
	// An agent an earlier roll left stopped is brought back first: it is down,
	// and it is the one agent here whose absence an operator notices.
	if f.retryRolled(ctx) {
		return true
	}
	cands := f.rollCandidates(now)
	if len(cands) == 0 {
		return false
	}
	c := cands[0]
	if err := f.rollAgent(ctx, c); err != nil {
		slog.Default().Warn("webbridge: rolling an agent onto the current marshal failed",
			"agent", c.stale.Agent.ID, "err", err)
		return false
	}
	slog.Default().Info("webbridge: rolled an agent onto the current marshal",
		"agent", c.stale.Agent.ID, "version", f.buildVersion)
	return true
}

// rollAgent restarts one agent on the daemon's current build: its viewers are
// told first, its old process is stopped, and its saved session is restored on
// a runtime started from the current binary (decision 3).
func (f *Fleet) rollAgent(ctx context.Context, c rollCandidate) error {
	id := c.stale.Agent.ID
	release, err := f.beginLifecycle(ctx, id)
	if err != nil {
		return err
	}
	// Re-read under the lifecycle entry: the agent may have gained a turn or
	// lost its runtime between the sweep's check and here.
	a, ok := f.ws.Agent(id)
	if !ok {
		release()
		return fmt.Errorf("%w: agent %s", ErrUnknownAgent, id)
	}
	rt, err := f.runtimeForAgent(id)
	if err != nil {
		release()
		return nil
	}
	if why := f.rollWaiting(a, rt, f.now()); why != "" {
		release()
		return nil
	}
	// The agent's own work snapshot is the last thing asked, because it is a
	// request to the agent: a watch or command still running is work, and a
	// turn whose state cannot be read is not confirmed idle.
	if err := f.confirmAgentIdle(ctx, rt); err != nil {
		release()
		return err
	}
	// One line to the viewers before anything ends, as a project child's
	// viewers are told.
	f.announceRestart(rt.reg, rollReason(f.buildVersion), f.buildVersion)
	// End this process for good. A detach would leave it running, and the start
	// below would reattach to it — still on the old build.
	if err := f.stopForRoll(a, rt); err != nil {
		release()
		return err
	}
	release()
	// Its session is restored the way a daemon restart restores one. If that
	// fails the agent is down with neither record nor runtime, so the failure
	// is remembered: the next sweep retries it and the status says so.
	if err := f.resume(ctx, id, true); err != nil {
		f.recordRollFailure(c.stale, err)
		return err
	}
	f.clearRollFailure(id)
	return nil
}

// confirmAgentIdle reads the agent's own work snapshot: a watch or a command
// still running is work (decision 3), and a state that cannot be read is not a
// quiet moment.
func (f *Fleet) confirmAgentIdle(ctx context.Context, rt *agentRuntime) error {
	sid := f.sessionIDFor(rt)
	if sid == "" || rt.child == nil {
		// A state that cannot be read is not a quiet moment: the agent is left
		// running on its own build and the next sweep asks again.
		return errors.New("the agent's session cannot be read")
	}
	if info, ok := rt.reg.lookup(sid); ok && info.Busy {
		return errors.New("a turn is running")
	}
	if rt.reg.Pending(sid) != "" {
		return errors.New("the agent is waiting for an answer")
	}
	rctx, cancel := context.WithTimeout(ctx, restartStateTimeout)
	defer cancel()
	raw, err := rt.child.Request(rctx, "session/end_work", map[string]any{"sessionId": sid})
	if err != nil {
		return fmt.Errorf("the agent's active work cannot be read: %w", err)
	}
	if known, idle := decodeFactoryWork(raw); !known || !idle {
		return errors.New("a watch or command is still running")
	}
	return nil
}

// stopForRoll ends an agent's current process so the resume that follows
// starts a fresh one on the current build. It is a stop, not a detach: a
// socket-served process that survived would be reattached to instead of
// replaced. The checkout, the saved session and the agent's own record stay.
func (f *Fleet) stopForRoll(a Agent, rt *agentRuntime) error {
	rt.stopTimeout()
	f.closeTerminals(a.ID)
	if rt.child != nil {
		if err := rt.child.stopConfirmed(); err != nil {
			return fmt.Errorf("the old process would not confirm its exit: %w", err)
		}
	}
	if rt.viewerSocket != "" {
		if err := os.Remove(rt.viewerSocket); err != nil && !os.IsNotExist(err) {
			slog.Default().Warn("webbridge: remove the rolled agent's viewer socket failed",
				"agent", a.ID, "path", rt.viewerSocket, "err", err)
		}
	}
	f.forgetRuntime(a.ID, rt, a.SessionID)
	f.slots.release()
	return nil
}
