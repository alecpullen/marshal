package bridge

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
	checkspkg "marshal/web/bridge/contract/checks"
	"marshal/web/bridge/drainstate"
)

// DaemonInfo is contract.DaemonInfo; see that declaration.
type DaemonInfo = contract.DaemonInfo

// DaemonRefresh is contract.DaemonRefresh; see that declaration.
type DaemonRefresh = contract.DaemonRefresh

// DaemonChild is contract.DaemonChild; see that declaration.
type DaemonChild = contract.DaemonChild

// DaemonRestart is contract.DaemonRestart; see that declaration.
type DaemonRestart = contract.DaemonRestart

// DaemonRestartRequest is contract.DaemonRestartRequest; see that declaration.
type DaemonRestartRequest = contract.DaemonRestartRequest

// DaemonRestartProgress is contract.DaemonRestartProgress; see that declaration.
type DaemonRestartProgress = contract.DaemonRestartProgress

// DaemonIdentity is contract.DaemonIdentity; see that declaration.
type DaemonIdentity = contract.DaemonIdentity

// instanceIDSubpath is where a daemon keeps its instance identity, under its
// private state directory.
const instanceIDSubpath = "instance-id"

// instanceIDBytes is the entropy in an instance ID: 128 bits, hex encoded, so
// one instance's ID cannot be guessed from another's. It is the same width as
// a project ID, and opaque for the same reason: it names an owner, it does not
// describe one.
const instanceIDBytes = 16

// SetDaemonInfo makes GET /api/daemon answer info; without it the route
// answers 404 (decision 8).
func (s *Server) SetDaemonInfo(info DaemonInfo) {
	s.daemonInfo = &info
}

// SetRefreshHelper makes GET /api/daemon report h.
func (s *Server) SetRefreshHelper(h *Helper) {
	s.refresh = h
}

// instanceIdentity is this daemon's stable instance identity: minted once in
// its private state directory and read back on every later start. A relabeled
// host alias, a new public URL and a moved socket all keep pointing at the
// same daemon, because none of them is part of it; a replacement daemon at the
// same alias is a different identity.
//
// It is empty for a bridge with no private state to keep it in, and for one
// that could not mint it. Both are reported as "no identity to name" rather
// than as an identity, so a caller never binds to something this daemon cannot
// keep.
func (s *Server) instanceIdentity() string {
	s.instanceOnce.Do(func() {
		if s.instanceID != "" {
			return
		}
		dir := ""
		if s.fleet != nil {
			dir = s.fleet.stateDir
		}
		s.instanceID, s.instanceErr = loadOrCreateInstanceID(dir)
		if s.instanceErr != nil {
			// A daemon that cannot name itself still serves everything it
			// served before: it omits the identity and advertises no
			// capability that depends on one, so no caller binds to something
			// this daemon cannot keep.
			slog.Default().Error("webbridge: instance identity unavailable", "err", s.instanceErr)
		}
	})
	return s.instanceID
}

// capabilities are the additive operations this daemon serves right now. A
// client uses one only where it is listed, so an absent capability means the
// behaviour that predates it.
//
// A daemon that cannot name itself cannot resolve a work reference either: a
// reference names an instance, and "local" is an instance too. Such a daemon
// therefore advertises neither, and every caller keeps its scoped local
// operations.
//
// Recording ordinary sends under their request IDs (receipts.go) is listed
// only where the receipts are durable, because that is the promise the
// capability makes: a caller relies on it to hide a safe retry, and a bridge
// that kept receipts in memory alone could not answer for one after a restart.
func (s *Server) capabilities() []string {
	caps := []string{}
	if s.receipts.durable() {
		caps = append(caps, contract.CapabilitySendReceipts)
	}
	if s.fleet != nil {
		// The operator's explicit pause and resume over a retained record
		// (recovery.go's lifecycleConflict and http.go's two routes). It is a
		// property of this daemon, not of its instance identity, so it is
		// listed before the identity check below: a client shows the control
		// only where the routes exist, rather than offering a button that
		// would answer 404.
		caps = append(caps, contract.CapabilityRecoveryControl)
	}
	if s.instanceIdentity() == "" {
		return caps
	}
	caps = append(caps, contract.CapabilityInstanceIdentity, contract.CapabilityWorkRefs)
	if s.durableRestartDrain() {
		// The durable restart is listed only where its three parts are really
		// there; a daemon that could not finish a request never looks like it
		// could (durableRestartDrain).
		caps = append(caps, CapabilityDurableRestartDrain)
		if s.studioDrainControl {
			// The Studio's own two actions ride on the same three parts, and on
			// this destination's opt-in: a browser is offered them only where
			// this daemon would really take them (SetStudioDrainControl).
			caps = append(caps, CapabilityStudioDrainControl)
		}
	}
	return caps
}

// CapabilityDurableRestartDrain is advertised by a daemon that can serve a
// durable restart: its instance has a coordinator, a drain store it can read,
// and the managed launcher a committed activation hands the next generation to.
// A caller offers `restart --drain` only where it is listed, so a daemon that
// would answer a request it cannot finish never looks like it could.
const CapabilityDurableRestartDrain = "durableRestartDrain"

// CapabilityStudioDrainControl is contract.CapabilityStudioDrainControl: the
// Studio's durable-restart actions, advertised only where this destination
// opted in and the durable restart above is really installed.
const CapabilityStudioDrainControl = contract.CapabilityStudioDrainControl

// durableRestartDrain reports whether this daemon can serve a durable restart.
//
// It is the three things the operation needs, checked rather than assumed: a
// coordinator installed for its instance (the admission decision), a drain store
// the instance can read (the durable record), and the stable launcher a
// committed activation re-executes (docs/daemon/durable-restart-drain.md,
// "Durability and failed activation"). A daemon missing any of them answers the
// capability's absence, and the caller keeps the plain restart it always had.
//
// The launcher lives beside the state directory, not inside it
// (internal/daemon.PathsForInstance holds the layout); the bridge is stdlib-only
// and keeps no private path of its own, so it looks beside the state directory it
// was given.
func (s *Server) durableRestartDrain() bool {
	d := s.drainAccount()
	if d == nil {
		return false
	}
	id := s.instanceIdentity()
	if id == "" {
		return false
	}
	// A store this build cannot read is damage, not absence: the capability is
	// only honest when the record it would write can be read back.
	if _, err := drainstate.New(s.fleet.stateDir, id).Load(); err != nil && !errors.Is(err, drainstate.ErrNoRecord) {
		return false
	}
	launcher := filepath.Join(filepath.Dir(s.fleet.stateDir), "launcher", "marshal")
	info, err := os.Stat(launcher)
	return err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0
}

// drainStatusOf is one coordinator's projection enriched with the pairs this
// instance's catalog staged and is running, and with the words an operator
// reads.
//
// The coordinator owns the decision and names the target; where the builds are
// is the catalog's fact, not the operation's. Nothing here acts: a status read
// reports, and only an explicit request activates a generation.
func (s *Server) drainStatusOf(d *fleetDrain) contract.DrainStatus {
	if d == nil {
		return contract.DrainStatus{}
	}
	// A status read reports the kind the operation would have right now, and
	// that is a fact about the agents running now: publishing them before the
	// read is what keeps "handover" from outliving the pipe-served agent that
	// makes it a full drain (fast restart, R3).
	s.fleet.refreshDrainAgents()
	st := d.c.Status()
	if s.fleet != nil && s.fleet.stateDir != "" {
		if catalog, err := drainstate.LoadCatalog(s.fleet.stateDir); err == nil {
			if catalog.Active.ID != "" {
				st.Running = &contract.DrainPair{ID: catalog.Active.ID, Version: catalog.Active.Version}
			}
			if catalog.Selected.ID != "" {
				st.Staged = &contract.DrainPair{ID: catalog.Selected.ID, Version: catalog.Selected.Version}
			}
		}
	}
	if st.Running == nil && st.Phase == contract.DrainPhaseActive && st.Target != nil {
		// A settled activation names the pair this generation was launched to
		// serve, and that pair is what is running. The catalog is the other
		// witness; when nothing has written its active pair, the record is still
		// the daemon's own statement, and a status that omitted it would tell an
		// operator the update is active while claiming nothing is running.
		st.Running = st.Target
	}
	st.Reason, st.Action = drainWords(st)
	if st.Phase == contract.DrainPhaseInstalling || st.Phase == contract.DrainPhaseDraining {
		// Work parked on a person is the one hold that only a person ends, so
		// the next step says so and where, instead of "let the work finish".
		if action := drainPersonAction(st); action != "" {
			st.Action = action
		}
	}
	if len(st.Blockers) == 0 && (st.Phase == contract.DrainPhaseInstalling || st.Phase == contract.DrainPhaseDraining) {
		// An empty blocker list is not an empty hold: drainWords points at "the
		// work named below", and nothing is below. Name the condition itself.
		st.Reason, st.Action = d.c.quietHold()
	}
	return st
}

// drainStatus is what GET /api/daemon reports as the daemon's drain, or nil
// when this daemon serves none and has nothing to report: no coordinator, and
// no staged pair waiting under one.
func (s *Server) drainStatus() *contract.DrainStatus {
	d := s.drainAccount()
	if d == nil {
		return nil
	}
	st := s.drainStatusOf(d)
	if st.OperationID == "" && st.Staged == nil && st.Running == nil {
		return nil
	}
	return &st
}

// drainWords is the operation's phase in an operator's terms: why it stands
// where it does, and the one thing that person does next. Both are display only,
// and both are empty when nothing is wanted.
func drainWords(st contract.DrainStatus) (reason, action string) {
	switch st.Phase {
	case contract.DrainPhaseInstalling:
		return "the request is recorded and owners are installing their admission gates",
			"Let the work finish, or withdraw it with `marshal daemon restart --cancel-drain " + st.OperationID + "`."
	case contract.DrainPhaseDraining:
		return "admission is closed and the work already running has to finish",
			"Finish or stop the work named below, or withdraw this deployment."
	case contract.DrainPhaseTargetChanged:
		return "a different build appeared where this pair was staged from",
			"Stage the build you mean and request it again, or withdraw this deployment."
	case contract.DrainPhaseWithdrawing:
		return "the withdrawal is committed and owners are reopening their gates",
			"Nothing: the withdrawal settles as each owner acknowledges it."
	case contract.DrainPhaseWithdrawn:
		return "the withdrawal settled and admission is open again",
			"Request it again with `marshal daemon restart --drain` if you still mean to deploy."
	case contract.DrainPhaseActivating:
		return "activation has begun and the process is being replaced",
			"Nothing: teardown cannot be withdrawn once it has begun."
	case contract.DrainPhaseActive:
		return "the requested build is running",
			"Nothing."
	case contract.DrainPhaseFailed:
		return "activation did not complete",
			"Recover to a verified pair with `marshal daemon recover --drain " + st.OperationID + " --target PAIR_ID`."
	case contract.DrainPhaseOverridden:
		return "an explicit restart overrode this operation",
			"Nothing: the restart that walked over it is the outcome."
	}
	return "", ""
}

// loadOrCreateInstanceID loads the instance ID at dir/instance-id, minting it
// on first use. The create is atomic: the fresh ID is written to a private
// temporary file and linked into place, and link fails if another process got
// there first. Two daemons starting at once therefore agree on one identity
// instead of overwriting each other's, and a reader never sees a half-written
// ID.
func loadOrCreateInstanceID(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("bridge: instance state directory: %w", err)
	}
	path := filepath.Join(dir, instanceIDSubpath)
	id, err := readInstanceID(path)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	fresh, err := newInstanceID()
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".instance-id-")
	if err != nil {
		return "", fmt.Errorf("bridge: instance identity: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.WriteString(fresh + "\n"); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("bridge: instance identity: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("bridge: instance identity: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("bridge: instance identity: %w", err)
	}
	if err := os.Link(tmp.Name(), path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			// Another process minted it first; its ID is the daemon's.
			return readInstanceID(path)
		}
		return "", fmt.Errorf("bridge: instance identity: %w", err)
	}
	return fresh, nil
}

// readInstanceID reads the instance ID at path. A missing file is
// fs.ErrNotExist; an empty or malformed one is a fault, not a missing
// identity, because minting a second ID over it would silently orphan
// everything the first one named.
func readInstanceID(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if len(id) != 2*instanceIDBytes {
		return "", fmt.Errorf("bridge: %s does not hold an instance id", path)
	}
	return id, nil
}

// newInstanceID mints a fresh instance ID.
func newInstanceID() (string, error) {
	var b [instanceIDBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("bridge: generate instance id: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// daemon answers what this daemon is. The info is copied and its projects
// replaced with the workspace's current list, so a project added or
// removed since startup is reported without restarting the daemon. The
// children are current for the same reason, and so is the refresh helper,
// and so are the hosts.
func (s *Server) daemon(w http.ResponseWriter, r *http.Request) {
	if s.daemonInfo == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not a daemon"})
		return
	}
	out := *s.daemonInfo
	// The instance identity and the capabilities that follow from it are the
	// server's own, read from its private state: a caller cannot set them by
	// describing this daemon, and a daemon that cannot keep one says so by
	// omitting it.
	if id := s.instanceIdentity(); id != "" {
		out.InstanceID = id
		out.Capabilities = s.capabilities()
	}
	out.Projects = s.projectRoots()
	out.Pinned = s.pinnedRoots()
	out.Children = s.projectChildren()
	out.Restart = nil
	if s.fleet != nil {
		out.Restart = s.fleet.ownRestart()
		// The fleet's start-up recovery: the capacity agents are admitted
		// with, and how much retained work stands in each state. Absent when
		// the fleet holds none, so a daemon that never restarted with work
		// retained does not grow the field (F02).
		out.Recovery = s.fleet.RecoverySummary()
		// The agents still on an older marshal build than the daemon's, each
		// with what holds its roll back (fast restart, R4 decision 5). Reading
		// this holds nothing and starts nothing: the roll is not a drain.
		out.Rolling = s.fleet.rollingStatus(time.Now())
	}
	// The durable restart intent, when this daemon serves one or has a staged
	// pair waiting: the legacy Restart field above stays the field it always
	// was, so a client older than the drain keeps reading it (durableRestartDrain).
	out.Drain = s.drainStatus()
	out.Refresh = nil
	if s.refresh != nil {
		pid, restarts := s.refresh.State()
		out.Refresh = &DaemonRefresh{PID: pid, Restarts: restarts}
	}
	out.Hosts = s.reportedHosts()
	// The Studio's directory is read from the server, not the info: a
	// daemon serves whatever directory it was given, and answers "" when it
	// found no files (one-daemon D12).
	out.StudioDir = s.studioDir
	// Who the proxy says is asking, and whether this listener may believe it
	// (who-did-what D2). It is the listener's own state, reported without a
	// name: the Studio learns who *you* are from your request, not from this.
	out.Identity = s.identityState()
	// Whether the audit log is being written (who-did-what D4). A daemon that
	// cannot append keeps serving; this is where it says so.
	out.AuditError = ""
	if log := s.auditLog(); log != nil {
		if _, detail, ok := log.Failure(); ok {
			out.AuditError = detail
		}
	}
	// The preview listener's own address, for a caller that reaches it
	// through a way of its own: it names it back as the origin of the links
	// it issues (one-daemon open question 1).
	out.PreviewAddr = ""
	if addr := s.previewAddr.Load(); addr != nil {
		out.PreviewAddr = *addr
	}
	// The server setup report (plan 6 task 2): the checks this daemon can
	// answer about itself, each sanitized and each with the operator's next
	// step. The two it cannot answer — the installed service's boot policy,
	// and the credential store the CLI's own account can open — are reported
	// as unobservable here rather than asserted, and name the command that
	// can.
	out.Checks = s.setupChecks()
	if len(out.Checks) > 0 && out.InstanceID != "" {
		out.Capabilities = append(out.Capabilities, contract.CapabilityServerChecks)
	}
	writeJSON(w, http.StatusOK, out)
}

// setupChecks is this daemon's server setup report: the checks it can answer
// from its own state, in runbook order.
//
// It answers six of the eight. The service's identity and boot policy belong to
// the service manager, and a subscription's credential store belongs to the
// account a terminal runs as: neither is this process's to read, so both are
// reported as unobservable with the command that does read them, rather than
// guessed at. Everything here is sanitized — no host, path, tunnel or store
// entry carries a credential.
func (s *Server) setupChecks() []contract.DaemonCheck {
	checks := []contract.DaemonCheck{
		checkspkg.Unobservable(checkspkg.CheckIDService,
			"the installed service's identity and boot policy are the service manager's, not this daemon's",
			"run `marshal daemon check` on the host as the account that runs the daemon: it reports the unit, Linux's linger bit, and the macOS LaunchAgent's GUI-login dependency"),
	}

	listen, webErr := "", ""
	if s.daemonInfo != nil {
		listen, webErr = s.daemonInfo.WebListen, s.daemonInfo.WebError
	}
	checks = append(checks, checkspkg.Listener(listen, webErr, nil))

	// The origin answer is the daemon's own rule, so it is exact: the listener
	// answers the published host when that host is the one it allows.
	origin := checkspkg.OriginProbe{}
	if host, ok := publicHostName(s.publicURLBase); ok {
		origin.Host = host
		if !s.allowedHost(host) {
			origin.Refusal = "this daemon does not answer to host " + host
		}
	}
	checks = append(checks, checkspkg.Origin(s.publicURLBase, listen, origin))
	checks = append(checks, checkspkg.ProxyLogin(s.publicURLBase))
	checks = append(checks, checkspkg.Stream(s.streamHeartbeat(), nil))

	previewAddr := ""
	if addr := s.previewAddr.Load(); addr != nil {
		previewAddr = *addr
	}
	_, templated, tErr := parsePreviewTemplate(s.previewURL)
	if tErr != nil {
		templated = false
	}
	checks = append(checks, checkspkg.Preview(previewAddr, s.previewURL, s.publicURLBase, templated))

	hosts := s.reportedHosts()
	for i := range hosts {
		hosts[i].Problem = hostProblem(hosts[i])
	}
	checks = append(checks, checkspkg.SSH(hosts))

	checks = append(checks, checkspkg.Unobservable(checkspkg.CheckIDProvider,
		"provider readiness is the host's: which providers are configured, and whether the daemon's account can open a credential store, are read from that account's config and keyring",
		"run `marshal daemon check` on the host as the account that runs the daemon: it reports each provider's endpoint, whether a key or token is present, and an unreachable keyring"))
	return checks
}

// streamHeartbeat is the interval this daemon's event streams send their
// keepalive comment on, so a check can name the proxy idle timeout it needs.
func (s *Server) streamHeartbeat() time.Duration {
	log := s.log
	if log == nil && s.fleet != nil {
		log = s.fleet.FleetLog()
	}
	if log != nil && log.HeartbeatInterval > 0 {
		return log.HeartbeatInterval
	}
	return checkspkg.StreamHeartbeat
}

// projectRoots is the workspace's projects, sorted and never nil so the
// response encodes as [] rather than null.
func (s *Server) projectRoots() []string {
	out := []string{}
	if s.fleet != nil {
		out = append(out, s.fleet.ws.Projects()...)
	}
	sort.Strings(out)
	return out
}

// pinnedRoots is the workspace's pinned projects, sorted and never nil so the
// response encodes as [] rather than null.
func (s *Server) pinnedRoots() []string {
	if s.fleet == nil {
		return []string{}
	}
	return s.fleet.ws.Pinned()
}

// projectChildren is the fleet's project children, never nil so the
// response encodes as [] rather than null.
func (s *Server) projectChildren() []DaemonChild {
	if s.fleet == nil {
		return []DaemonChild{}
	}
	return s.fleet.projectChildren()
}

// projectChildren reports the live project children, sorted by root, each
// with its initialize version, why its environment fell back, and its tracked
// sessions (decisions 9 and 7).
func (f *Fleet) projectChildren() []DaemonChild {
	f.projMu.Lock()
	children := make([]*projectChild, 0, len(f.projects))
	for _, pc := range f.projects {
		children = append(children, pc)
	}
	f.projMu.Unlock()

	out := make([]DaemonChild, 0, len(children))
	for _, pc := range children {
		if pc.coordinator || pc.thread {
			// Marshal's conversation is not a project (D1): its child runs
			// through the project-child machinery but is never reported in
			// the daemon's project children.
			continue
		}
		pc.mu.Lock()
		version, envWarning, reg, restart := pc.version, pc.envWarning, pc.reg, pc.restart
		pc.mu.Unlock()
		child := DaemonChild{
			Root:       pc.root,
			Version:    version,
			EnvWarning: envWarning,
			Pinned:     f.pinned(pc.root),
			Sessions:   []DaemonSession{},
			Restart:    restart,
		}
		if reg != nil {
			child.Sessions = reg.summaries()
		}
		out = append(out, child)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Root < out[j].Root })
	return out
}
