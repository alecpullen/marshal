package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// projectLinger is how long a project child with no tracked session lives on
// (P4 D2). Tests shorten it.
var projectLinger = 30 * time.Second

// viewerSocketDir is the state subdirectory the project children's viewer
// sockets live in (P4 D2).
const viewerSocketDir = "v"

// projectChildEnv marks the child the bridge starts for a project, the only
// one that keeps a start record (P6 B3). It is a literal because everything
// under web/ is standard-library only and so may not import the agent's
// package that declares the constant; the agent-side test pins the name.
const projectChildEnv = "MARSHAL_ACP_PROJECT_CHILD"

// projectChild is one project root's `marshal acp --viewers` child (P4 D2).
type projectChild struct {
	root    string
	socket  string
	child   *Child
	reg     *Registry
	version string
	// coordinator marks the host's one Marshal conversation's child: it is
	// rooted in a coordinator task's working directory, is never reported as
	// a project, and is never reaped for being idle (D1). It is fixed when
	// the child is created.
	coordinator bool
	// thread marks a thread's child: it runs with --coordinator, is never
	// reported as a project, and is reaped when the idle sweep finds its
	// session idle past threadIdleTimeout. It is fixed when the child is
	// created.
	thread bool
	// envWarning is why the environment the started child runs with fell
	// back, empty when it resolved (P4 D7). It belongs to the generation
	// that was built, so a restart keeps it.
	// log is the child's event log, shared by the fleet's sessions that run
	// on it (P4 D10 decision 3). It is built with the child and kept across a
	// restart, because a restart reuses the same Child and its hooks.
	log *EventLog
	// caps are the capabilities its initialize advertised (P4 D10). They
	// belong to the generation that answered, so every handshake sets them
	// again.
	// mu guards ready, linger, envWarning, caps, restart, refused, refusedText
	// and recycling.
	mu         sync.Mutex
	ready      bool
	linger     func() // stops the armed linger timer; nil when none
	envWarning string
	caps       map[string]bool
	// restart is the last sweep's view of why this child is stale and what
	// holds its restart back; nil when it is current or unknown (P6 B4).
	restart *DaemonRestart
	// refused is the marshal binary whose --version check failed, so a
	// restart that would spawn it is refused until the file changes
	// (decision 8). refusedText is what that build said, kept beside the file
	// it describes so the refusal still reads the same after a sweep that saw
	// the child current.
	refused     os.FileInfo
	refusedText string
	// recycling is open while a restart is in flight: from before the old
	// process ends until the new generation's handshake is done (decision 4).
	recycling chan struct{}

	// startMu serializes a child's start against itself and against the stop of
	// a child whose handshake failed. A failed process still holds the viewer
	// socket path until it has exited, so a replacement must not be started
	// until that cleanup is done. It is separate from mu, which the start holds
	// for the whole handshake, and from stopMu, which a stop waits on.
	startMu sync.Mutex

	// stopMu guards stopping, the marker a resolver waits on so no
	// replacement child is started while the previous process still holds the
	// viewer socket path. It is separate from mu because a stop blocks on the
	// old child exiting, and a restart's handshake takes mu on the child's own
	// supervision goroutine: holding one across the other would deadlock.
	stopMu   sync.Mutex
	stopping chan struct{}
}

// viewerSocketPath is <stateDir>/v/<first 16 hex digits of sha256(root)>.sock.
//
// The name is a digest rather than the root's own path because a unix socket
// path is capped at 104 bytes on macOS (sun_path) and a project root is easily
// longer. Sixteen hex digits stay well inside the cap and out of collision
// range.
func viewerSocketPath(stateDir, root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(stateDir, viewerSocketDir, hex.EncodeToString(sum[:8])+".sock")
}

// agentViewerSocketPath is <stateDir>/v/a-<16 hex of sha256(agentID)>.sock
// (decision 1).
func agentViewerSocketPath(stateDir, agentID string) string {
	sum := sha256.Sum256([]byte(agentID))
	return filepath.Join(stateDir, viewerSocketDir, "a-"+hex.EncodeToString(sum[:8])+".sock")
}

// buildProjectChild returns root's Child, unstarted: newProjectChild's when
// set, else a local process running marshalBin in root with --viewers. The
// warning is the environment's: why the child's Env fell back, empty when it
// resolved or when the fleet has no resolver (P4 D7).
//
// It is to project children what buildControlChild is to the control agent. The
// socket's directory is created before anything can listen on it, so a caller
// that only builds the child still finds it (decision 3).
func (f *Fleet) buildProjectChild(ctx context.Context, root, socket string) (*Child, string, error) {
	if err := os.MkdirAll(filepath.Dir(socket), 0o700); err != nil {
		return nil, "", fmt.Errorf("bridge: create viewer socket dir: %w", err)
	}
	child, err := f.projectChildForRoot(root, socket)
	if err != nil {
		return nil, "", err
	}
	// Only a project child keeps a start record (P6 B3): mark this child so
	// the marshal acp it runs takes one, whether its environment resolves or
	// falls back. A fleet agent's own child, built in fleet.go, stays
	// unmarked.
	child.Env = markProjectChildEnv(child.Env)
	if f.projectEnv == nil {
		env, err := f.withProviderBudgets(child.Env)
		if err != nil {
			return nil, "", err
		}
		child.Env = env
		return child, "", nil
	}
	// The resolver applies to whatever was built, the test seam's fake
	// included, so the wiring is testable without a process (decision 7).
	env, warning := f.projectEnv.Resolve(ctx, root)
	child.Env = markProjectChildEnv(env)
	// The profile-to-slot mapping is the daemon's, not the project's: it wins
	// over anything the resolved environment carried, so a project file cannot
	// lift a capped profile's limit.
	env, err = f.withProviderBudgets(child.Env)
	if err != nil {
		return nil, "", err
	}
	child.Env = env
	return child, warning, nil
}

// markProjectChildEnv copies env and adds the project-child marker. A nil env
// means the child inherits this process's environment (Child), so the copy is
// based on the real one: a marker appended to nil would leave the process
// nothing but the marker. A resolved env is cloned rather than appended into,
// so the resolver's own slice is never written to.
func markProjectChildEnv(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	marked := make([]string, 0, len(env)+1)
	marked = append(marked, env...)
	return append(marked, projectChildEnv+"=1")
}

// projectChildForRoot builds root's child from the seam when a test set one,
// else the local process a project child normally is.
//
// A project child is socket-served unless the fleet is set to pipes (fast
// restart, R1): its control channel is a socket of its own under the state
// directory, so a re-executed daemon reattaches to the process instead of
// starting a new one. Its viewer socket is named on the command line as it
// always was, so a client's attach path does not change.
func (f *Fleet) projectChildForRoot(root, socket string) (*Child, error) {
	if f.newProjectChild != nil {
		return f.newProjectChild(root, socket)
	}
	args := []string{"--viewers", "unix://" + socket}
	if f.isThreadRoot(root) {
		// A thread's child composes Marshal's thread role: the planning tools
		// and prompt, with its projects given as additional directories. It is
		// closed when nobody needs it.
		args = append(args, "--thread")
	} else if f.isCoordinatorRoot(root) {
		// A coordinator child composes Marshal's coordinator conversation
		// (D1): the agent takes the coordination role and its session
		// opens under the task's own working directory.
		args = append(args, "--coordinator")
	}
	return &Child{
		MarshalBin: f.marshalBin,
		Args:       args,
		Dir:        root,
		Socket:     f.socketOptions(root),
		Owner:      "project " + root,
	}, nil
}

// isCoordinatorRoot reports whether root is a coordinator task's own
// daemon-managed working directory. A fleet whose server opened no
// coordinator store has none.
func (f *Fleet) isCoordinatorRoot(root string) bool {
	svc := f.coordinator.Load()
	if svc == nil || svc.store == nil || root == "" {
		return false
	}
	_, ok := svc.store.ByWorkDir(root)
	return ok
}

// isThreadRoot reports whether root is a thread's own daemon-managed working
// directory. A fleet whose server opened no thread store has none.
func (f *Fleet) isThreadRoot(root string) bool {
	svc := f.threads.Load()
	if svc == nil || svc.store == nil || root == "" {
		return false
	}
	_, ok := svc.store.ByWorkDir(root)
	return ok
}

// projectChild reports one already-created project child entry without
// starting anything. It is nil for a root no child has been built for.
func (f *Fleet) projectChild(root string) *projectChild {
	f.projMu.Lock()
	defer f.projMu.Unlock()
	return f.projects[filepath.Clean(root)]
}

// projectChildFor returns root's project child, starting it on first use.
//
// The lookup and the insert both happen under projMu, so concurrent first
// callers share one entry; the start itself runs under the child's own mutex, so
// one project's slow handshake never blocks another's (decision 1).
func (f *Fleet) projectChildFor(ctx context.Context, root string) (*projectChild, error) {
	select {
	case <-f.done:
		return nil, fmt.Errorf("bridge: fleet is closing")
	default:
	}
	root = filepath.Clean(root)

	f.projMu.Lock()
	if f.projects == nil {
		f.projects = make(map[string]*projectChild)
	}
	pc, ok := f.projects[root]
	if !ok {
		pc = &projectChild{
			root:        root,
			socket:      viewerSocketPath(f.stateDir, root),
			coordinator: f.isCoordinatorRoot(root),
			thread:      f.isThreadRoot(root),
		}
		f.projects[root] = pc
	}
	f.projMu.Unlock()

	// Resolving a project child is an attach, so an armed linger is called off
	// (decision 4). Only a start arms one, which is why a second resolve of a
	// live child leaves nothing armed.
	pc.cancelLinger()

	if err := f.startProjectChild(ctx, pc); err != nil {
		// A child that could not come up must not be found again by the next
		// caller: drop this exact entry and let the next call build a fresh
		// one. Only an entry with nothing running is dropped: a concurrent
		// caller that succeeded in starting this same child while this one
		// failed keeps the entry and the child it started.
		if !f.projectChildLive(pc) {
			f.forgetProjectChild(pc)
		}
		return nil, err
	}
	return pc, nil
}

// projectChildLive reports whether pc still holds a child that started and has
// not been cleared, so a failed start does not throw away an entry a concurrent
// caller brought up.
func (f *Fleet) projectChildLive(pc *projectChild) bool {
	pc.mu.Lock()
	child, ready := pc.child, pc.ready
	pc.mu.Unlock()
	return child != nil && ready && !child.ended()
}

// forgetProjectChild removes pc from the map, if it is still the entry there.
func (f *Fleet) forgetProjectChild(pc *projectChild) {
	f.projMu.Lock()
	if f.projects[pc.root] == pc {
		delete(f.projects, pc.root)
	}
	f.projMu.Unlock()
}

// waitRecycle blocks while a restart of this child is in flight, until ctx ends.
func (pc *projectChild) waitRecycle(ctx context.Context) error {
	pc.mu.Lock()
	marker := pc.recycling
	pc.mu.Unlock()
	if marker == nil {
		return nil
	}
	select {
	case <-marker:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("bridge: wait for the project child of %s to restart: %w", pc.root, ctx.Err())
	}
}

// closeRecycleLocked ends a restart's marker, if one is open, so an attach
// waiting on it goes on (decision 4). The caller holds pc.mu.
func (pc *projectChild) closeRecycleLocked() {
	if pc.recycling == nil {
		return
	}
	close(pc.recycling)
	pc.recycling = nil
}

// startProjectChild builds, starts and handshakes pc's child, once. Concurrent
// callers share one start through pc.mu.
func (f *Fleet) startProjectChild(ctx context.Context, pc *projectChild) error {
	// An attach waits for a restart in flight, so it never reaches a child
	// whose process is on its way out (decision 4).
	if err := pc.waitRecycle(ctx); err != nil {
		return err
	}
	// A stop in flight keeps the viewer socket until its process is gone, so
	// wait it out rather than start a replacement that cannot bind.
	pc.waitStop()

	// A child that is already up is not admitted again: resolving or attaching
	// to existing work is not new work, and re-registering the owner would throw
	// away the answer its process already gave.
	if f.projectChildReady(pc) {
		return nil
	}
	// The shared project child is one work owner however many agents run on it,
	// and it is registered and reserved before its process exists: a child that
	// is being created is accounted for from its first side effect, and one
	// paused before registration is a blocker rather than an invisible one
	// (design, "Closing the last race").
	//
	// A reservation the account cannot record refuses the start before anything is
	// built, so the caller answers the same retryable refusal a closed gate
	// produces rather than attaching to a child no drain can see.
	drain := f.drainOwners()
	owner := drainOwnerProject(pc.root)
	res, beginErr := drain.begin(owner, "project "+pc.root)
	if beginErr != nil {
		slog.Default().Warn("webbridge: a project child admission could not be reserved, so it is refused",
			"root", pc.root, "owner", owner, "err", beginErr)
		return drain.refusal(intakeSurfaceChild)
	}
	defer drain.finish(res)

	// One start at a time per child, and a failed child's process is fully
	// stopped before the lock is released: a replacement that bound the same
	// viewer socket while the failed process still held it would fail to bind,
	// so the cleanup is inside the same critical section as the start.
	pc.startMu.Lock()
	defer pc.startMu.Unlock()
	child, err := f.startProjectChildLocked(ctx, pc)
	if child != nil {
		// A child whose handshake failed is unusable. It is stopped here, off
		// the lock, before the next caller tries the same viewer socket path:
		// a process that has not let go of its socket yet would make the
		// replacement fail to bind.
		pc.stopChild(child)
	}
	if err != nil {
		return err
	}
	if err := f.projectChildUsable(pc); err != nil {
		// The fleet closed, or this entry was reaped, while the start was in
		// flight: nothing would ever stop this child, so end it here rather
		// than leave a marshal acp process with no owner.
		pc.stop()
		return err
	}
	return nil
}

// projectChildReady reports whether pc's child has already come up, so an
// admission that resolves it attaches to existing work instead of starting a new
// process.
func (f *Fleet) projectChildReady(pc *projectChild) bool {
	pc.mu.Lock()
	child, ready := pc.child, pc.ready
	pc.mu.Unlock()
	// A child whose supervision has ended is not ready: its process is gone
	// and requests fail, so the next caller has to build a replacement
	// rather than reuse it.
	return child != nil && ready && !child.ended()
}

// projectChildUsable reports whether pc is still the fleet's live entry for
// its root. A nil projects map means the fleet is closing.
//
// A concurrent caller's failed start can drop the entry while this caller is
// bringing the same child up — the two share one projectChild — so an empty slot
// is taken back by the live one rather than failing a start that did come up. A
// slot holding a different child is a genuine replacement, and this one is
// stopped.
func (f *Fleet) projectChildUsable(pc *projectChild) error {
	f.projMu.Lock()
	defer f.projMu.Unlock()
	if f.projects == nil {
		return fmt.Errorf("bridge: fleet is closing")
	}
	if f.projects[pc.root] == pc {
		return nil
	}
	if f.projects[pc.root] != nil {
		return fmt.Errorf("bridge: project child for %s was reaped", pc.root)
	}
	f.projects[pc.root] = pc
	return nil
}

// startProjectChildLocked is startProjectChild's body under pc.mu. It returns a
// non-nil child only when that child must be stopped: it started, but its
// handshake failed.
func (f *Fleet) startProjectChildLocked(ctx context.Context, pc *projectChild) (*Child, error) {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	if pc.ready && pc.child != nil && !pc.child.ended() {
		return nil, nil
	}
	child := pc.child
	if child != nil && child.ended() {
		// A child whose supervision gave up (its process died and no
		// replacement could start, or its stop finished) cannot be reused:
		// drop it and its registry so the next generation is built fresh.
		pc.child, pc.reg, pc.ready = nil, nil, false
		child = nil
	}
	if child == nil {
		built, warning, err := f.buildProjectChild(ctx, pc.root, pc.socket)
		if err != nil {
			return nil, err
		}
		// The warning belongs to the generation being built: a restart keeps
		// the same Child and Env, so it keeps the warning it started with
		// (P4 D7).
		pc.envWarning = warning
		// A restarted child has forgotten every session. Re-run initialize on
		// the new generation before NewRegistry chains resumeAll after this
		// handler, so each session/resume is ordered after the re-initialize
		// (decision 4).
		built.OnRestart = func() { f.reinitProjectChild(pc) }
		child = built
		pc.child = child
		pc.reg = NewRegistry(child)
		// A project child's sessions belong to a marshal client (the fleet's
		// viewers, or the TUI over the attach relay), so the child lets that
		// client answer the trust question (P4 D8). A coordinator child or a
		// thread child has no attached client to answer: the daemon opens its
		// session, so nobody may answer a trust question (D1).
		pc.reg.ClientTrust = !pc.coordinator && !pc.thread
		// One event log and one classifier for the child, installed before
		// it starts, as Attach requires (P4 D10 decision 3). The log keeps
		// every session the child serves, the fleet's and a client's alike:
		// a followed run's events and the Studio's session index both read
		// it (P7 D4). A restart reuses this Child and its hooks, so the log,
		// the change hook and both of the others carry over to the next
		// generation.
		pc.log = newBootEventLog()
		reg := pc.reg
		// An SSE client disconnecting from a session was watching it, so the
		// disconnect counts as activity: the sweep gives the session a full
		// timeout from that moment rather than closing one the client saw
		// (P4 D7a). The callback runs under the log's lock, hence the lock
		// order: the log's mu, then the registry's. The registry never calls
		// into the log while holding its own mu.
		pc.log.OnUnsubscribe = func(sessionID string) { reg.touch(sessionID) }
		attachSessions(pc.log, child, reg, nil)
		// Every change of the child's sessions is announced on the fleet's
		// stream, so the Studio reads the index again (decision 1). A change
		// that can move a title or a message count — a new track and a turn's
		// end — also drops the root's cached listing. OnChange runs with the
		// registry's locks released, and neither emit nor dropListing takes
		// one back.
		pc.reg.OnChange = func(sessionID string, change registryChange) {
			f.emit(contract.SessionsDelta{Kind: contract.DeltaSessions, Project: pc.root})
			switch change {
			case changeTracked, changeTurnEnded:
				f.dropListing(pc.root)
			}
			if pc.thread {
				if svc := f.threads.Load(); svc != nil {
					if change == changeTurnEnded {
						// A thread's turn ended: a waiting message may go now,
						// on a goroutine of its own.
						svc.changed()
						if svc.onTurnEnd != nil {
							go svc.onTurnEnd(sessionID)
						}
					} else {
						svc.changed()
					}
				}
			}
			if !pc.thread && (change == changePending || change == changeTurnEnded) && f.isCoordinatorRoot(pc.root) {
				if svc := f.threads.Load(); svc != nil {
					svc.changed()
				}
			}
		}
		f.installClassifier(child, reg, f.agentForSession)
		pc.ready, pc.version = false, ""
		// A reattached agent re-sends the approval or question it held the
		// moment its socket attaches, before any client has loaded a session —
		// and a project child serves whichever client attaches, so it has no
		// session ids to hand beginRestore. The window therefore parks an ask
		// for any session, bounded by restoreWindow (fast restart, R2 decision
		// 1). A generation that started fresh has nothing to park, so its
		// window closes as soon as Start says which happened.
		pc.reg.beginAnyRestore()
		if err := child.Start(); err != nil {
			pc.reg.endAnyRestore()
			pc.child = nil
			return nil, fmt.Errorf("bridge: start project child for %s: %w (stderr: %s)",
				pc.root, err, child.StderrLog())
		}
		if !child.SocketReattached() {
			pc.reg.endAnyRestore()
		}
		// The process exists now: its generation is what the coordinator binds,
		// so an acknowledgement the previous process gave is never carried into
		// this one.
		f.drainOwners().bind(drainOwnerProject(pc.root), "project "+pc.root, child.Generation())
	}

	hctx, cancel := context.WithTimeout(ctx, controlHandshakeTimeout)
	defer cancel()
	if err := f.projectHandshake(hctx, pc); err != nil {
		// A handshake that fails on a live child means it is unusable, and the
		// next call should build a fresh one.
		pc.disarmLinger()
		pc.child, pc.ready = nil, false
		return child, err
	}
	// A child nothing has attached to yet lingers rather than living on
	// forever (decision 4). It is armed only once the handshake has finished:
	// the start is an attach, and an armed timer running down during a slow
	// handshake would reap the very child the caller is waiting for.
	f.armLinger(pc)
	// A pinned root's child holds it, so nothing reaps it and a restart comes
	// back to a root that is still held (decision 2). A hold that fails is
	// logged and the start goes on: an attach is never refused because of a
	// pin.
	if f.pinned(pc.root) {
		if err := f.holdLocked(hctx, pc); err != nil {
			slog.Default().Warn("webbridge: hold a pinned project child",
				"root", pc.root, "err", err)
		}
	}
	return nil, nil
}

// projectHandshake runs initialize on the current generation and records the
// version it reported (decision 3). The caller holds pc.mu.
func (f *Fleet) projectHandshake(ctx context.Context, pc *projectChild) error {
	child := pc.child
	if child == nil {
		return fmt.Errorf("bridge: project child for %s is not running", pc.root)
	}
	raw, err := child.Request(ctx, "initialize", bridgeInitializeParams())
	if err != nil {
		pc.ready = false
		return fmt.Errorf("bridge: project initialize for %s: %w (stderr: %s)",
			pc.root, err, child.StderrLog())
	}
	var res struct {
		AgentInfo struct {
			Version string `json:"version"`
		} `json:"agentInfo"`
		AgentCapabilities   map[string]json.RawMessage `json:"agentCapabilities"`
		SessionCapabilities map[string]json.RawMessage `json:"sessionCapabilities"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		// A child that answers its handshake with something that is not the
		// initialize result is unusable, the same as one that does not answer.
		pc.ready = false
		return fmt.Errorf("bridge: decode project initialize for %s: %w", pc.root, err)
	}
	pc.version = res.AgentInfo.Version
	// The capabilities belong to the generation that answered, so every
	// handshake records them again (P4 D10). The fleet's agents on this child
	// read them as their own, as checkAgentVersion reads a child of an agent's
	// own.
	caps := make(map[string]bool, len(res.AgentCapabilities)+len(res.SessionCapabilities))
	for k := range res.AgentCapabilities {
		caps[k] = true
	}
	for k := range res.SessionCapabilities {
		caps[k] = true
	}
	pc.caps = caps
	// The gate is installed before the child is exposed: nothing resolves this
	// child or submits work to it until the coordinator knows which owner is
	// serving, which is what "a new dependent child inherits the gate before it
	// exposes its socket" means for a child this fleet starts.
	f.drainOwners().install(ctx, drainOwnerProject(pc.root), child, pc.reg)
	pc.ready = true
	return nil
}

// reinitProjectChild re-runs the handshake on a restarted generation, so the
// registry's chained resumeAll resumes the tracked sessions against an
// initialized agent (decision 4).
func (f *Fleet) reinitProjectChild(pc *projectChild) {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	// The restart's marker is ended here, on every path: an attach waiting on
	// it takes the child as this handshake left it (decision 9).
	defer pc.closeRecycleLocked()
	pc.ready = false
	if pc.child == nil {
		return
	}
	// A restarted generation has no gate, and its process is a new epoch of the
	// owner: binding it here invalidates the acknowledgement the previous
	// process gave, so a stale answer cannot outlive the process that gave it.
	// The handshake below installs the gate again before the child is reused.
	f.drainOwners().bind(drainOwnerProject(pc.root), "project "+pc.root, pc.child.Generation())
	ctx, cancel := context.WithTimeout(context.Background(), controlHandshakeTimeout)
	defer cancel()
	if err := f.projectHandshake(ctx, pc); err != nil {
		slog.Default().Warn("webbridge: project child restart handshake failed",
			"root", pc.root, "err", err)
		return
	}
	// A restarted child has forgotten the hold the previous generation took,
	// so a pinned root is held again here (decision 2). A hold that fails is
	// logged and the restart goes on.
	if f.pinned(pc.root) {
		if err := f.holdLocked(ctx, pc); err != nil {
			slog.Default().Warn("webbridge: hold a restarted pinned project child",
				"root", pc.root, "err", err)
		}
	}
}

// lingerDuration is how long an empty project child lives on: the fleet's own
// duration when a test set one, else projectLinger.
func (f *Fleet) lingerDuration() time.Duration {
	if f.lingerDur > 0 {
		return f.lingerDur
	}
	return projectLinger
}

// armLinger arms the stop timer for a child with no tracked session, through
// the fleet's deadline seam when one is set (decision 4). It is a no-op when a
// timer is already armed, and for a pinned root: a pin is what keeps a child
// running, so nothing reaps it (decision 2). The caller holds pc.mu.
func (f *Fleet) armLinger(pc *projectChild) {
	if pc.linger != nil {
		return
	}
	if pc.coordinator && !pc.thread {
		// Marshal's conversation has an agent behind it for the host's
		// lifetime (D1): its child is never stopped for being idle. A
		// thread's child is closed by the idle sweep instead.
		return
	}
	if f.pinned(pc.root) {
		return
	}
	if f.drainOwners().busy() {
		// A drain owns the child's lifetime until it settles. Reaping a child
		// here would invalidate the acknowledgement that says its work is
		// accounted for, so nothing is armed while an operation is in flight
		// ("suspend any sweep cleanup that invalidates ownership").
		return
	}
	d := f.lingerDuration()
	fire := func() {
		// The timer has fired, so nothing is armed any more. Read the
		// registry under the same lock the start path uses: a session that
		// arrived while the timer was armed keeps the child alive, because
		// the linger is for a project child with no tracked session
		// (decision 4) and a session only ever leaves through the registry.
		pc.mu.Lock()
		pc.linger = nil
		reg := pc.reg
		pc.mu.Unlock()
		if reg != nil && reg.count() > 0 {
			return
		}
		// A pin that arrived while the timer was armed keeps the child too,
		// so the pin is read again here rather than only when arming
		// (decision 2).
		if f.pinned(pc.root) {
			return
		}
		// Only the child still registered for its root is reaped: a child that
		// a later resolve has already replaced must be left alone. It is
		// stopped before it is forgotten, so a resolver arriving in between
		// waits for the process (waitStop) instead of racing it for the
		// viewer socket path.
		f.projMu.Lock()
		current := f.projects[pc.root] == pc
		f.projMu.Unlock()
		if !current {
			return
		}
		pc.stop()
		f.projMu.Lock()
		if f.projects[pc.root] == pc {
			delete(f.projects, pc.root)
		}
		f.projMu.Unlock()
	}
	if f.afterFunc != nil {
		stop := f.afterFunc(d, fire)
		if stop == nil {
			stop = func() {}
		}
		pc.linger = stop
		return
	}
	timer := time.AfterFunc(d, fire)
	pc.linger = func() { timer.Stop() }
}

// armProjectLinger arms the linger on a project child that tracks no
// session, taking the child's own lock (the relay end path has none).
func (f *Fleet) armProjectLinger(pc *projectChild) {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	f.armLinger(pc)
}

// cancelLinger disarms an armed linger timer, if any (decision 4).
func (pc *projectChild) cancelLinger() {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	pc.disarmLinger()
}

// disarmLinger stops an armed timer. The caller holds pc.mu.
func (pc *projectChild) disarmLinger() {
	if pc.linger == nil {
		return
	}
	stop := pc.linger
	pc.linger = nil
	stop()
}

// stop ends a project child. It stops it rather than detaching it: a project
// child holds no work worth reattaching to (decision 4).
func (pc *projectChild) stop() {
	pc.cancelLinger()
	pc.mu.Lock()
	child := pc.child
	pc.child, pc.ready = nil, false
	pc.mu.Unlock()
	pc.stopChild(child)
}

// stopChild ends one child and keeps a marker open until its process is gone,
// so a resolver that arrives meanwhile waits for the viewer socket path rather
// than starting a replacement whose process cannot bind it.
func (pc *projectChild) stopChild(child *Child) {
	if child == nil {
		return
	}
	pc.stopMu.Lock()
	if pc.stopping == nil {
		pc.stopping = make(chan struct{})
	}
	marker := pc.stopping
	pc.stopMu.Unlock()
	child.Stop()
	pc.stopMu.Lock()
	if pc.stopping == marker {
		close(marker)
		pc.stopping = nil
	}
	pc.stopMu.Unlock()
}

// waitStop blocks while a stop of this child is in flight. A stop is bounded by
// Child.Stop's own grace period, so this cannot wait forever.
func (pc *projectChild) waitStop() {
	pc.stopMu.Lock()
	marker := pc.stopping
	pc.stopMu.Unlock()
	if marker != nil {
		<-marker
	}
}

// rearmLinger restores the linger an attach cancelled when it resolved this
// child. Resolving cancels the timer (decision 4), so an attach that fails
// afterwards must put it back: otherwise the child is left with no tracked
// session and nothing armed to reap it.
func (f *Fleet) rearmLinger(pc *projectChild) {
	if pc.reg == nil || pc.reg.count() > 0 {
		return
	}
	f.armProjectLinger(pc)
}

// stopProjectChildren ends every project child; Close calls it. A detaching
// close leaves the socket-served ones running instead, so the next daemon image
// reattaches to them (fast restart, R1 decision 6); a pipe-served child cannot
// outlive the daemon and is stopped either way, as Detach itself does.
func (f *Fleet) stopProjectChildren(detach bool) {
	f.projMu.Lock()
	children := make([]*projectChild, 0, len(f.projects))
	for _, pc := range f.projects {
		children = append(children, pc)
	}
	f.projects = nil
	f.projMu.Unlock()

	var wg sync.WaitGroup
	for _, pc := range children {
		wg.Add(1)
		go func(pc *projectChild) {
			defer wg.Done()
			if detach {
				pc.detach()
				return
			}
			pc.stop()
		}(pc)
	}
	wg.Wait()
}

// detach leaves a project child's agent running for the next daemon image to
// reattach to, instead of stopping it (fast restart, R1 decision 6). A child on
// pipes is ended by its own Detach, which is the only thing it can do: a bare
// process has no name to reattach by.
func (pc *projectChild) detach() {
	pc.cancelLinger()
	pc.mu.Lock()
	child := pc.child
	pc.child, pc.ready = nil, false
	pc.mu.Unlock()
	if child == nil {
		return
	}
	child.Detach()
}
