package bridge

// coordinator_agent.go is the daemon half of Marshal's conversation: the
// primary task has one agent session behind it, the daemon starts the child in
// the task's own working directory, opens or resumes the session, and reports
// the agent's state for the panel's header (D1, D2, D17).
//
// The agent is started by the daemon, never by a request: a browser opening
// the panel reads the state the worker last set. A restart resumes the stored
// session, and an agent that no longer knows that session opens a new one.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// coordinatorAgentStatus is what this daemon last knew about one task's
// coordinator agent: its state, why it is not running, how many starts have
// failed in a row, and when a failed start may be tried again.
type coordinatorAgentStatus struct {
	state    contract.CoordinatorAgentState
	detail   string
	failures int
	next     time.Time
}

// coordinatorAgentNotRunningDetail is why a recorded running agent that no
// longer holds its child's session reports as not running, and the cause a pass
// records when it finds the agent gone.
const coordinatorAgentNotRunningDetail = "the coordinator agent is not running"

// coordinatorMaxAdditionalDirectories is the most additional directories a
// session/new (and session/resume) accepts: the agent refuses more with
// invalidParams. The task's scope still reaches every project through its
// coordinator binding; only the roots it can read as additional directories
// are bounded.
const coordinatorMaxAdditionalDirectories = 8

// coordinatorAgentBackoff is how long after the nth failure in a row the
// daemon waits before starting the agent again: 20 seconds, a minute, five
// minutes, then every five minutes.
func coordinatorAgentBackoff(failures int) time.Duration {
	switch {
	case failures <= 1:
		return 20 * time.Second
	case failures == 2:
		return time.Minute
	default:
		return 5 * time.Minute
	}
}

// coordinatorAgentStarting records that a start is under way for taskID.
func (svc *coordinatorService) coordinatorAgentStarting(taskID string) {
	svc.agentMu.Lock()
	defer svc.agentMu.Unlock()
	rec := svc.coordinatorAgentLocked(taskID)
	rec.state = contract.CoordinatorAgentStarting
	rec.detail = ""
}

// coordinatorAgentRunning records that the task's agent is running and resets
// its failure backoff.
func (svc *coordinatorService) coordinatorAgentRunning(taskID string) {
	svc.agentMu.Lock()
	defer svc.agentMu.Unlock()
	rec := svc.coordinatorAgentLocked(taskID)
	rec.state = contract.CoordinatorAgentRunning
	rec.detail = ""
	rec.failures = 0
	rec.next = time.Time{}
}

// coordinatorAgentStopped records that a task recorded as running no longer
// has an agent behind it: the child died or its restart did not come back. It
// is a failure for the backoff, so the next pass after it lapses starts the
// agent again rather than leaving the sticky running state to block every pass.
// A starting record belongs to an ensure in flight and is left alone.
func (svc *coordinatorService) coordinatorAgentStopped(taskID string) {
	svc.agentMu.Lock()
	defer svc.agentMu.Unlock()
	rec := svc.agents[taskID]
	if rec == nil || rec.state != contract.CoordinatorAgentRunning {
		return
	}
	rec.state = contract.CoordinatorAgentFailed
	rec.detail = coordinatorAgentNotRunningDetail
	rec.failures++
	rec.next = svc.now().Add(coordinatorAgentBackoff(rec.failures))
}

// coordinatorAgentFailed records why the task's agent could not start, and
// when the next attempt may be made.
func (svc *coordinatorService) coordinatorAgentFailed(taskID string, cause error) {
	detail := ""
	if cause != nil {
		detail = cause.Error()
	}
	svc.agentMu.Lock()
	defer svc.agentMu.Unlock()
	rec := svc.coordinatorAgentLocked(taskID)
	rec.state = contract.CoordinatorAgentFailed
	rec.detail = detail
	rec.failures++
	rec.next = svc.now().Add(coordinatorAgentBackoff(rec.failures))
}

// coordinatorAgentLocked returns the status record for taskID, creating it on
// first use. The caller holds svc.agentMu and the map is never nil once the
// service is built.
func (svc *coordinatorService) coordinatorAgentLocked(taskID string) *coordinatorAgentStatus {
	if svc.agents == nil {
		svc.agents = map[string]*coordinatorAgentStatus{}
	}
	rec := svc.agents[taskID]
	if rec == nil {
		rec = &coordinatorAgentStatus{}
		svc.agents[taskID] = rec
	}
	return rec
}

// coordinatorAgentState reports whether Marshal's conversation has a running
// agent and why it is not running, in words.
//
// A task nothing has started yet reads as starting: the worker starts it on its
// first pass, or on the next pass after the backoff lapses.
func (s *Server) coordinatorAgentState(taskID string) (contract.CoordinatorAgentState, string) {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return contract.CoordinatorAgentFailed, err.Error()
	}
	svc.agentMu.Lock()
	rec := svc.agents[taskID]
	if rec == nil || rec.state == "" {
		svc.agentMu.Unlock()
		return contract.CoordinatorAgentStarting, ""
	}
	// The watch's detail travels with the recorded state: the code after the
	// unlock probes the task and the child outside agentMu, so reading the
	// field there would race the writer the watch's sends run under (MA-3).
	state, detail, watch := rec.state, rec.detail, svc.watcherDetail
	svc.agentMu.Unlock()
	if state == contract.CoordinatorAgentStarting {
		return state, detail
	}
	// The recorded state is not the answer by itself: an agent whose child has
	// died is not running however it was last recorded, and one that came back
	// is running rather than still recorded as failed.
	task, err := svc.store.Get(taskID)
	if err != nil {
		return state, detail
	}
	if !s.coordinatorAgentServing(svc, task) {
		if state == contract.CoordinatorAgentRunning {
			return contract.CoordinatorAgentFailed, coordinatorAgentNotRunningDetail
		}
		return state, detail
	}
	if state == contract.CoordinatorAgentFailed {
		return contract.CoordinatorAgentRunning, ""
	}
	if state == contract.CoordinatorAgentRunning && watch != "" {
		return state, watch
	}
	return state, detail
}

// coordinatorAgentAdditionalDirectories is the roots of the task's scoped
// projects on this daemon, given to the session as additional directories so
// it can read code while investigating (D4). A project another daemon owns is
// that daemon's own root and cannot be given here.
func (s *Server) coordinatorAgentAdditionalDirectories(task contract.CoordinatorTask) []string {
	return s.projectRootsForSession(s.coordinatorScopedProjects(task))
}

// projectRootsForSession is the roots of the given projects on this daemon,
// given to a session as additional directories so it can read code. A project
// this daemon does not own is left out, and at most
// coordinatorMaxAdditionalDirectories are returned in a stable order.
func (s *Server) projectRootsForSession(projectIDs []string) []string {
	if s.fleet == nil || s.fleet.ws == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, projectID := range projectIDs {
		root, ok := s.fleet.ws.ProjectRootByID(projectID)
		if !ok || root == "" || seen[root] {
			continue
		}
		seen[root] = true
		out = append(out, root)
	}
	sort.Strings(out)
	if len(out) > coordinatorMaxAdditionalDirectories {
		// session/new (and session/resume) refuses more than eight additional
		// directories with invalidParams, which would make the conversation
		// unopenable on the hosts with the most projects. Take the first eight
		// in a stable order instead: every scoped project still reaches the
		// conversation through its coordinator binding, so only the roots it may
		// read as additional directories are bounded here.
		out = out[:coordinatorMaxAdditionalDirectories]
	}
	return out
}

// coordinatorScopedProjects is the task's scope limited to this daemon's
// projects: the entries of coordinatorScopeEntries this daemon registered,
// sorted by project ID. A project another daemon owns is not this daemon's
// and is left out; a task with none registered has none.
func (s *Server) coordinatorScopedProjects(task contract.CoordinatorTask) []string {
	if s == nil || s.fleet == nil || s.fleet.ws == nil {
		return nil
	}
	host := s.instanceIdentity()
	seen := map[string]bool{}
	var out []string
	for _, entry := range s.coordinatorScopeEntries(task) {
		if h := strings.TrimSpace(entry.Host); h != "" && h != host {
			continue
		}
		if _, ok := s.fleet.ws.ProjectRootByID(entry.ProjectID); !ok {
			continue
		}
		if seen[entry.ProjectID] {
			continue
		}
		seen[entry.ProjectID] = true
		out = append(out, entry.ProjectID)
	}
	sort.Strings(out)
	return out
}

// coordinatorAgentEnsure starts the primary conversation's child and resumes or
// opens its session, storing the session the agent returned on the task.
//
// It is serialized per task with svc.lockTask, so two passes cannot open two
// sessions for one conversation. A resume the agent answers as an unknown
// session opens a replacement and records it in the log.
func (s *Server) coordinatorAgentEnsure(ctx context.Context, task contract.CoordinatorTask) error {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return err
	}
	if s.fleet == nil {
		return ErrCoordinatorUnavailable
	}
	release := svc.lockTask(task.ID)
	defer release()

	current, err := svc.store.Get(task.ID)
	if err != nil {
		return err
	}
	if s.coordinatorAgentLive(svc, current) {
		// Another opener has already started this agent while this one
		// waited on the task lock, so there is nothing to start again.
		return nil
	}
	workDir, err := svc.store.WorkDir(current.ID)
	if err != nil {
		svc.coordinatorAgentFailed(current.ID, err)
		return err
	}
	svc.coordinatorAgentStarting(current.ID)
	// The opening mark lets the enrollment the agent makes during the open
	// bind this task and nothing else on its work directory (D3).
	endOpening := svc.beginOpening(current.ID)
	defer endOpening()
	pc, err := s.fleet.projectChildFor(ctx, workDir)
	if err != nil {
		svc.coordinatorAgentFailed(current.ID, err)
		return err
	}
	additional := s.coordinatorAgentAdditionalDirectories(current)
	if current.SessionID != "" {
		err := pc.reg.ResumeWithAdditionalDirectories(ctx, AgentPath(workDir), current.SessionID, additional)
		if err == nil {
			svc.coordinatorAgentRunning(current.ID)
			return nil
		}
		if !isCoordinatorUnknownSession(err) {
			svc.coordinatorAgentFailed(current.ID, err)
			return err
		}
		replacement, nerr := pc.reg.NewWithAdditionalDirectories(ctx, AgentPath(workDir), "", additional)
		if nerr != nil {
			svc.coordinatorAgentFailed(current.ID, nerr)
			return nerr
		}
		if _, serr := svc.store.SetTaskSession(current.ID, replacement); serr != nil {
			svc.coordinatorAgentFailed(current.ID, serr)
			return serr
		}
		slog.Default().Warn("webbridge: coordinator session was unknown, opened a replacement",
			"task", current.ID, "session", current.SessionID, "replacement", replacement)
		svc.coordinatorAgentRunning(current.ID)
		return nil
	}
	sessionID, err := pc.reg.NewWithAdditionalDirectories(ctx, AgentPath(workDir), "", additional)
	if err != nil {
		svc.coordinatorAgentFailed(current.ID, err)
		return err
	}
	if _, err := svc.store.SetTaskSession(current.ID, sessionID); err != nil {
		svc.coordinatorAgentFailed(current.ID, err)
		return err
	}
	svc.coordinatorAgentRunning(current.ID)
	return nil
}

// isCoordinatorUnknownSession reports whether a resume's error says the agent
// does not know the session id it named: the agent's own server error, never a
// transport failure.
func isCoordinatorUnknownSession(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrUnknownSession) {
		return true
	}
	var rpc *rpcError
	if errors.As(err, &rpc) {
		if rpc.Code != rpcServerError {
			return false
		}
		msg := strings.ToLower(rpc.Message)
		return strings.Contains(msg, "unknown session") || strings.Contains(msg, "no such session")
	}
	return false
}

// coordinatorAgentLive reports whether the task's agent is running: the last
// start succeeded and the child still holds its session.
func (s *Server) coordinatorAgentLive(svc *coordinatorService, task contract.CoordinatorTask) bool {
	svc.agentMu.Lock()
	rec := svc.agents[task.ID]
	svc.agentMu.Unlock()
	if rec == nil || rec.state != contract.CoordinatorAgentRunning {
		return false
	}
	return s.coordinatorAgentServing(svc, task)
}

// coordinatorAgentServing reports whether the task's child is up and holds the
// task's session, whatever state was recorded: a child that died and whose
// restart never came back no longer serves it, and one that reattached on its
// own serves it again.
func (s *Server) coordinatorAgentServing(svc *coordinatorService, task contract.CoordinatorTask) bool {
	if s.fleet == nil || task.SessionID == "" {
		return false
	}
	workDir, err := svc.store.WorkDir(task.ID)
	if err != nil {
		return false
	}
	pc := s.fleet.projectChild(workDir)
	if pc == nil {
		return false
	}
	pc.mu.Lock()
	ready, reg, child := pc.ready, pc.reg, pc.child
	pc.mu.Unlock()
	// A child whose supervision gave up is not serving, even though the
	// handshake that last succeeded still set ready: its process is gone and
	// requests fail, so a replacement has to be built.
	if !ready || reg == nil || child == nil || child.ended() {
		return false
	}
	return reg.tracked(task.SessionID)
}

// coordinatorAgentRecordedState returns the state this daemon last recorded
// for the task's agent, or "" when nothing has been recorded yet.
func (svc *coordinatorService) coordinatorAgentRecordedState(taskID string) contract.CoordinatorAgentState {
	svc.agentMu.Lock()
	defer svc.agentMu.Unlock()
	rec := svc.agents[taskID]
	if rec == nil {
		return ""
	}
	return rec.state
}

// coordinatorAgentDue reports whether a pass may try to start the agent now: a
// running or already-starting agent is not started again, and a failed one
// waits out its backoff.
func (s *Server) coordinatorAgentDue(svc *coordinatorService, taskID string) bool {
	svc.agentMu.Lock()
	defer svc.agentMu.Unlock()
	rec := svc.agents[taskID]
	if rec == nil {
		return true
	}
	switch rec.state {
	case contract.CoordinatorAgentRunning, contract.CoordinatorAgentStarting:
		return false
	}
	if rec.next.IsZero() {
		return true
	}
	return !svc.now().Before(rec.next)
}

// coordinatorAgentPass ensures the primary conversation's agent on one pass: at
// start-up, after the start-up barrier, and again whenever a pass finds it not
// running. Backoff between failures keeps a broken agent from being started on
// every tick.
func (s *Server) coordinatorAgentPass(ctx context.Context) {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return
	}
	tasks, err := svc.store.List()
	if err != nil {
		return
	}
	for _, task := range tasks {
		if ctx.Err() != nil {
			return
		}
		if !task.Primary {
			continue
		}
		if s.coordinatorAgentLive(svc, task) {
			return
		}
		if svc.coordinatorAgentRecordedState(task.ID) == contract.CoordinatorAgentFailed && s.coordinatorAgentServing(svc, task) {
			// The child came back on its own after a recorded failure and
			// already holds the session: record it running rather than leave
			// a stale failed state behind. A fresh server's absent record is
			// not this case: it still has to resume or open the session.
			svc.coordinatorAgentRunning(task.ID)
			return
		}
		// The recorded running state no longer matches the child: move it to a
		// failed record with its backoff, so a sticky running state does not
		// block every later pass from starting or resuming the agent.
		svc.coordinatorAgentStopped(task.ID)
		if !s.coordinatorAgentDue(svc, task.ID) {
			return
		}
		if err := s.coordinatorAgentEnsure(ctx, task); err != nil {
			slog.Default().Warn("webbridge: coordinator agent could not start", "task", task.ID, "err", err)
		}
		return
	}
}

// marshalHome answers GET /api/marshal/home: this host's one Marshal
// conversation and whether an agent is behind it (D16, D17).
//
// It ensures the primary task exists, and answers with the agent state the
// worker last set: opening the page never starts the agent itself (D2).
func (s *Server) marshalHome(w http.ResponseWriter, r *http.Request) {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		writeCoordinatorError(w, err)
		return
	}
	task, _, err := svc.store.EnsurePrimary()
	if err != nil {
		writeCoordinatorError(w, err)
		return
	}
	task.Host = s.coordinatorHost()
	agent, detail := s.coordinatorAgentState(task.ID)
	writeJSON(w, http.StatusOK, contract.MarshalHome{Task: task, Agent: agent, Detail: detail})
}
