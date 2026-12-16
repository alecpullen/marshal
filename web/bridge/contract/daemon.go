package contract

// DaemonInfo is what GET /api/daemon answers about the local daemon.
type DaemonInfo struct {
	Version   string `json:"version"`
	Profile   string `json:"profile"`
	PID       int    `json:"pid"`
	StartedAt int64  `json:"startedAt"` // Unix milliseconds
	Socket    string `json:"socket"`
	// InstanceID is the daemon's stable instance identity: minted once in its
	// private state directory and kept across restarts. It names the daemon a
	// piece of work belongs to, so relabeling a host, a new public URL or a
	// socket move leaves a work reference to that work intact, while a
	// replacement daemon at the same alias is a different instance. It is
	// empty on a bridge that keeps no state directory and on any daemon older
	// than this field, which is why a client must treat its absence as "no
	// identity to name" rather than as an empty one.
	InstanceID string `json:"instanceId,omitempty"`
	// Capabilities are the additive operations this daemon serves, so a caller
	// uses one only where it is advertised. A daemon older than a capability
	// simply does not list it, and the caller keeps the behaviour it had
	// before the capability existed.
	Capabilities []string `json:"capabilities,omitempty"`
	// WebListen is the web listener's bound address ("unix:<path>" or
	// host:port), and WebError is why it bound nothing (D10).
	WebListen string `json:"webListen,omitempty"`
	WebError  string `json:"webError,omitempty"`
	// PreviewAddr is the preview listener's bound address (host:port), or ""
	// when previews are off.
	PreviewAddr string         `json:"previewAddr,omitempty"`
	Projects    []string       `json:"projects"`          // filled per request
	Pinned      []string       `json:"pinned"`            // filled per request
	Children    []DaemonChild  `json:"children"`          // filled per request
	Refresh     *DaemonRefresh `json:"refresh,omitempty"` // filled per request
	Hosts       []DaemonHost   `json:"hosts"`             // filled per request: the tunnel helper's last report
	Restart     *DaemonRestart `json:"restart,omitempty"` // the daemon's own; filled per request
	// Drain is the daemon's durable restart intent: the newest operation, where
	// it stands and what still holds activation. It is a separate fact from
	// Restart, which stays the legacy field it always was and decodes whether or
	// not this is filled. It is absent on a daemon older than the field and on
	// one that has never recorded a request, so a client keeps what it showed
	// before rather than reading absence as "nothing is draining".
	Drain *DrainStatus `json:"drain,omitempty"`
	// StudioDir is the directory the Studio is served from, or "" when the
	// daemon found none (one-daemon D12).
	StudioDir string `json:"studioDir,omitempty"`
	// Identity is whether the web listener attributes a request to the person
	// the operator's proxy names, whether it trusts the header that carries
	// them, and why not when it does not (who-did-what D2). It reports no
	// names, so a listener that is not trusted never leaks one.
	Identity *DaemonIdentity `json:"identity,omitempty"`
	// Recovery is the fleet's start-up recovery, when this daemon keeps
	// retained agents: the capacity it admits work with and how much retained
	// work is in each state. It is absent on a daemon that keeps no fleet, on
	// one whose build is older than the field, and on a host that never
	// restarted with work retained — so a client must not read its absence
	// as "nothing is recovering".
	Recovery *DaemonRecovery `json:"recovery,omitempty"`
	// Rolling lists the agents still running an older marshal build than the
	// daemon's own, each with the build it runs and what holds its roll back
	// (fast restart, R4 decision 5). Nothing in the roll holds a drain or
	// admission: it is how an operator watches the agents move onto a new
	// build after a hand-over. It is absent when nothing is stale and on a
	// daemon whose build is older than the field, so a client must not read
	// its absence as "every agent is current".
	Rolling []DaemonRolling `json:"rolling,omitempty"`
	// Checks is this host's server setup report: one entry per check, each a
	// sanitized fact and the operator's next step (plan 6 task 2). It is
	// present only where the daemon advertises CapabilityServerChecks, so a
	// client shows the surface only where the daemon fills it, and it holds
	// no secret of any kind.
	Checks []DaemonCheck `json:"checks,omitempty"`
	// ServiceArgs are the arguments this process was started with, its program
	// omitted: what `marshal daemon status` compares the installed unit's own
	// against, so a flag an operator changed in the unit is reported as what
	// the next restart applies rather than staying silent (fast-restart R9).
	// They are the operator's own argv as it reached this process, so they hold
	// whatever it passed — paths, and the values of flags like --agent-env.
	// Unlike Checks this field is not sanitized, and it is omitted when the
	// process was started with no arguments or on a daemon older than it.
	ServiceArgs []string `json:"serviceArgs,omitempty"`
	// AuditError is why the audit log is not being written, when it is not
	// (docs/who-did-what/design.md D4). A daemon that cannot append still
	// answers every request — failing a change because its record could not be
	// written would turn a full disk into an outage — so this is where an
	// operator learns that records are being lost. It is absent while the log
	// is healthy, and a reader must treat absence as "no failure reported"
	// rather than as proof that nothing failed.
	AuditError string `json:"auditError,omitempty"`
}

// DaemonIdentity is what a daemon reports about the person behind the proxy
// (who-did-what D2): whether an identity header is configured, whether this
// listener trusts the header that carries it, and why not when it does not.
// It reports no names: a field naming anyone would leak who is signed in, and
// the Studio shows who *you* are from your own request, not from a document
// anyone can read.
type DaemonIdentity struct {
	Configured bool   `json:"configured"`
	Trusted    bool   `json:"trusted"`
	Reason     string `json:"reason,omitempty"`
}

// DaemonCheck is one server setup check as GET /api/daemon reports it. The
// checks are the ones a host must pass before a browser on another device can
// use it, reported separately because they are set up in different places: the
// service manager, the config, the proxy, the tunnel, the credential store.
//
// Everything in it is sanitized: no token, key, password or authorization code
// appears in any field, and a check about credentials says only whether a
// store could be opened and whether it holds something.
type DaemonCheck struct {
	// ID is the check's stable identifier, one of the CheckID constants.
	ID string `json:"id"`
	// Label is the check's subject, short enough for a row.
	Label string `json:"label"`
	// Status is how it stands: CheckStatusOK, CheckStatusWarn,
	// CheckStatusFail, CheckStatusUnknown or CheckStatusUnverified.
	Status string `json:"status"`
	// Detail is what was found, in the operator's terms.
	Detail string `json:"detail"`
	// Remedy is the one thing the operator does next; empty when Status is ok.
	Remedy string `json:"remedy,omitempty"`
	// Browser is true when only an external browser can prove the check: a
	// request through the operator's proxy, from a device that is not this
	// host, is what makes it a proof. A host-side answer for such a check is
	// evidence, never the proof, and a client that shows the check must say
	// so.
	Browser bool `json:"browser,omitempty"`
}

// The states a DaemonCheck reports. CheckStatusUnverified is deliberately not
// CheckStatusUnknown: unknown means this host could not tell, while unverified
// means only something outside this host — a browser through the proxy, or a
// cold boot — can prove it, and the check names what would.
const (
	CheckStatusOK         = "ok"
	CheckStatusWarn       = "warn"
	CheckStatusFail       = "fail"
	CheckStatusUnknown    = "unknown"
	CheckStatusUnverified = "unverified"
)

// The server setup checks a host reports, one per runbook line.
const (
	CheckIDService    = "service"    // service identity and boot policy
	CheckIDListener   = "listener"   // the web listener, and the socket's ownership
	CheckIDOrigin     = "origin"     // the public Studio origin the listener answers to
	CheckIDProxyLogin = "proxyLogin" // the proxy's login, proved from another device
	CheckIDStream     = "stream"     // the API's event stream and its heartbeat
	CheckIDPreview    = "preview"    // an independent preview origin
	CheckIDSSH        = "ssh"        // this daemon's remote SSH readiness
	CheckIDProvider   = "provider"   // provider readiness, and the credential store
)

// DaemonRecovery is the fleet's start-up recovery as GET /api/daemon reports
// it: the capacity the daemon admits agent work with, and how much retained
// work stands in each of the states an agent's own recovery block names (F02).
//
// It is the fleet-wide half of the same picture `AgentStatus.Recovery` gives
// per agent: capacity is why a record waits, and the counts say how much of
// the retained work waits with it.
type DaemonRecovery struct {
	// Capacity is how many agents may run at once; 0 means unbounded.
	Capacity int `json:"capacity"`
	// Running is how many of those slots are in use.
	Running int `json:"running"`
	// Waiting is how many retained records recovery has queued for a slot,
	// and Queued names them in the order they will be attempted.
	Waiting int      `json:"waiting"`
	Queued  []string `json:"queued,omitempty"`
	// Recovering, Paused, Ready and NeedsIntervention count the retained
	// records in each state, so a total over them accounts for every record
	// recovery is holding.
	Recovering        int `json:"recovering"`
	Paused            int `json:"paused"`
	Ready             int `json:"ready"`
	NeedsIntervention int `json:"needsIntervention"`
}

// PreviewOriginHeader carries the origin a caller reaches this daemon's
// preview listener through. A preview link is built from it, in place of the
// daemon's own preview port (one-daemon open question 1).
const PreviewOriginHeader = "X-Marshal-Preview-Origin"

// PreviewCapability is what preview links this daemon can issue for the caller
// that asked, and when it can issue none the caller can open, why and what sets
// it up.
//
// It answers before a link is issued: a published Studio that has no public
// preview origin must say so, with the setup step, rather than hand out a link
// that names a port only this machine can reach.
type PreviewCapability struct {
	// Available is true when a link issued to this caller opens from the
	// device it asked on.
	Available bool `json:"available"`
	// Local is true when the preview listener is bound, so a caller on this
	// machine still opens a loopback preview whatever Available says. A
	// daemon with no listener serves none at all.
	Local bool `json:"local,omitempty"`
	// Origin is the origin issued links name: the configured public
	// preview_url, or "" when a link takes the caller's own loopback way in.
	Origin string `json:"origin,omitempty"`
	// Templated is true when Origin carries {token}, so each preview gets an
	// origin of its own from it.
	Templated bool `json:"templated,omitempty"`
	// Reason is why this caller cannot open a preview, and Action is the setup
	// step that provides one. Both are empty when Available is true.
	Reason string `json:"reason,omitempty"`
	Action string `json:"action,omitempty"`
}

// DaemonRestartRequest is POST /api/daemon/restart's body (P6 B5).
type DaemonRestartRequest struct {
	Now bool `json:"now,omitempty"`
}

// DaemonRestartProgress is one line of POST /api/daemon/restart's answer:
// newline-delimited JSON, one line per sweep, ending with Restarting or Error.
type DaemonRestartProgress struct {
	WaitingFor []string `json:"waitingFor,omitempty"`
	Restarting bool     `json:"restarting,omitempty"`
	Version    string   `json:"version,omitempty"` // the build it restarts on
	Error      string   `json:"error,omitempty"`   // why it will not; the answer ends
}

// DaemonRefresh is the refresh helper as GET /api/daemon reports it.
type DaemonRefresh struct {
	PID      int `json:"pid"`
	Restarts int `json:"restarts"`
}

// The capabilities a daemon advertises in DaemonInfo.Capabilities. Each names
// one additive operation, so a caller uses it only where it is listed, and a
// daemon that predates it keeps the behaviour it always had.
const (
	// CapabilityInstanceIdentity is advertised by a daemon that reports a
	// stable InstanceID and pins the identity of the hosts it reaches.
	CapabilityInstanceIdentity = "instanceIdentity"
	// CapabilityWorkRefs is advertised by a daemon that resolves a WorkRef to
	// the transport serving it (POST /api/work/resolve).
	CapabilityWorkRefs = "workRefs"
	// CapabilityRecoveryStatus is advertised by a daemon that reports where
	// each retained agent stands in its start-up recovery — AgentStatus.
	// Recovery and DaemonInfo.Recovery — so a client shows the recovery
	// surfaces only where the daemon it is talking to can fill them.
	CapabilityRecoveryStatus = "recoveryStatus"
	// CapabilityServerChecks is advertised by a daemon that reports its server
	// setup checks — DaemonInfo.Checks — so the Studio shows the setup surface
	// only where the daemon fills it (plan 6 task 2).
	CapabilityServerChecks = "serverChecks"
	// CapabilityRecoveryControl is advertised by a daemon that serves the
	// operator's explicit lifecycle control over a retained record:
	// POST /api/agents/{id}/pause and POST /api/agents/{id}/resume. A client
	// offers the control only where it is listed, so a daemon older than the
	// routes hides it instead of serving a button that answers 404.
	CapabilityRecoveryControl = "recoveryControl"
	// CapabilityStudioDrainControl is advertised by a destination that lets the
	// Studio in a browser ask it for, and withdraw, a durable restart:
	// POST /api/daemon/update/start and POST /api/daemon/update/withdraw, with
	// the same bodies and the same answer document as the socket's own drain
	// routes. It is listed only where that destination's own configuration
	// opted in ([daemon] studio_drain_control) and a durable restart is really
	// installed, so a browser is never offered an action the daemon would
	// refuse.
	CapabilityStudioDrainControl = "studioDrainControl"
)

// HostIdentity is what this daemon knows about the identity behind a host
// alias. It is a statement about the peer, not about the tunnel: the tunnel
// can be live while the peer is a stranger.
type HostIdentity string

const (
	// HostIdentityUnknown is a host this daemon has not confirmed: it has not
	// answered an identity yet, or it answers with none (an older daemon).
	// Such a host keeps the scoped local operations it always had.
	HostIdentityUnknown HostIdentity = "unknown"
	// HostIdentityPinned is a host whose answer matches the identity pinned
	// for its alias, or whose first answer was pinned when it arrived.
	HostIdentityPinned HostIdentity = "pinned"
	// HostIdentityDuplicate is an alias whose answer is an instance another
	// alias already pinned: a second name for one daemon. It contributes once
	// to a total, and the first alias (by name) is the one that counts.
	HostIdentityDuplicate HostIdentity = "duplicate"
	// HostIdentityChanged is a host whose alias now answers a different
	// instance than the one pinned for it: a replacement daemon. It grants
	// nothing until the alias is rebound explicitly.
	HostIdentityChanged HostIdentity = "changed"
)

// WorkKind is what kind of resource a work reference names.
type WorkKind string

// The resource kinds a work reference can carry. One it does not name is
// reported as unsupported rather than guessed at.
const (
	WorkKindProject WorkKind = "project"
	WorkKindAgent   WorkKind = "agent"
	WorkKindSession WorkKind = "session"
	WorkKindTask    WorkKind = "task"
)

// WorkRef names one resource on one daemon instance: the instance that owns
// it, the project it belongs to where one applies, and what it is. It is the
// durable address a link, a subscription or a coordinated task carries, so it
// survives a relabeled host, a new public URL and a socket move — none of
// which is part of it — and does not survive a replacement daemon, which is a
// different InstanceID.
type WorkRef struct {
	InstanceID string `json:"instanceId"`
	// ProjectID is the owning project's opaque ID (ProjectStatus.MCPProjectID),
	// when the resource belongs to a project. A path is never a project
	// identity: two daemons can hold the same path.
	ProjectID string   `json:"projectId,omitempty"`
	Kind      WorkKind `json:"kind"`
	ID        string   `json:"id"`
}

// WorkTargetState is where a work reference resolves now.
type WorkTargetState string

// The ways a work reference resolves.
const (
	// WorkTargetLocal is this daemon's own instance: the caller uses the
	// scoped local operations it always used.
	WorkTargetLocal WorkTargetState = "local"
	// WorkTargetEnrolled is an enrolled host whose daemon confirmed the
	// instance the reference names.
	WorkTargetEnrolled WorkTargetState = "enrolled"
	// WorkTargetUnverified is an enrolled host that serves the reference but
	// answers no instance ID (an older daemon). The caller keeps the existing
	// scoped local operations through that host's forward.
	WorkTargetUnverified WorkTargetState = "unverified"
	// WorkTargetUnavailable is an enrolled host that serves the reference and
	// is not answering now: its last evidence is all a caller can show.
	WorkTargetUnavailable WorkTargetState = "unavailable"
	// WorkTargetChanged is an alias that now answers a different instance
	// than the one pinned for it. It requires an explicit rebinding before it
	// carries anything.
	WorkTargetChanged WorkTargetState = "changed"
	// WorkTargetUnknown is an instance no host this daemon reaches claims.
	WorkTargetUnknown WorkTargetState = "unknown"
)

// WorkTarget is where POST /api/work/resolve sends one work reference: the
// transport that serves it right now and the route on that transport. A
// reference is resolved per request, so a relabeled alias or a moved socket
// resolves to the same work without the caller storing either.
//
// The reference is written out field by field rather than embedded: a Go
// embedded field has no Dart mapping (dartgen), and the wire is flat anyway
// because an embedded struct's fields are inlined by encoding/json.
type WorkTarget struct {
	InstanceID string          `json:"instanceId"`
	ProjectID  string          `json:"projectId,omitempty"`
	Kind       WorkKind        `json:"kind"`
	ID         string          `json:"id"`
	State      WorkTargetState `json:"state"`
	// Host is the enrolled alias whose tunnel carries the reference, empty
	// for a local one.
	Host string `json:"host,omitempty"`
	// Path is the collection route on that daemon that serves this kind of
	// resource, e.g. /api/agents. A caller applies the resource-specific route
	// it already uses beneath it, so a route this build does not know is not
	// invented here.
	Path string `json:"path,omitempty"`
	// Reason says why a reference resolved to anything but local, enrolled or
	// unverified.
	Reason string `json:"reason,omitempty"`
}

// HostInstance is one daemon instance this daemon reaches, and every alias it
// reaches it by. Two aliases to one instance are one entry here, so a total
// over instances counts it once.
type HostInstance struct {
	InstanceID string   `json:"instanceId"`
	Aliases    []string `json:"aliases"`
	// State is live when any alias is.
	State HostState `json:"state"`
}

// HostState is a remote host's tunnel state (one-daemon D7).
type HostState string

const (
	HostConnecting HostState = "connecting" // before the first attempt has an outcome
	HostLive       HostState = "live"       // the tunnel answers GET /api/daemon
	HostDown       HostState = "down"       // the last attempt failed; LastError says why
)

// HostProblemKind is one distinct reason a host is not carrying traffic. It is
// one of a closed set so a surface names the operator's next step, rather than
// quoting ssh.
type HostProblemKind string

const (
	// HostProblemStatusProbe is the host's daemon not answering the status
	// probe the tunnel reads before it forwards anything.
	HostProblemStatusProbe HostProblemKind = "statusProbe"
	// HostProblemMarshalPath is no marshal binary on the host, or one the
	// account the tunnel runs as cannot execute.
	HostProblemMarshalPath HostProblemKind = "marshalPath"
	// HostProblemAuthentication is a refused host key or login.
	HostProblemAuthentication HostProblemKind = "authentication"
	// HostProblemDaemonDown is a host that answers but whose daemon is not
	// running: there is no socket to forward.
	HostProblemDaemonDown HostProblemKind = "daemonDown"
	// HostProblemForwarding is a tunnel that came up but whose forwarded
	// socket or listener does not answer.
	HostProblemForwarding HostProblemKind = "forwarding"
	// HostProblemOther is a failure none of the kinds above names: the
	// tunnel's own words are all there is to show.
	HostProblemOther HostProblemKind = "other"
)

// HostProblem is why a host is not carrying traffic, in the terms the operator
// can act on: one of a few kinds, the tunnel's own words, and the remedy.
//
// It is a separate fact from HostEnrollment: an enrolled profile can have a
// problem, and a problem is about the transport, not the file.
//
// It is additive: a daemon that predates it reports a host with no problem, and
// a client falls back to the tunnel's last error, which is what it showed
// before.
type HostProblem struct {
	Kind HostProblemKind `json:"kind"`
	// Detail is the tunnel's own words, kept whole so nothing is lost.
	Detail string `json:"detail,omitempty"`
	// Remedy is the one thing the operator does next, naming the account the
	// home daemon runs as where that is what matters.
	Remedy string `json:"remedy"`
}

// DaemonHost is one remote host's tunnel as GET /api/daemon reports it
// (one-daemon D7, D9).
type DaemonHost struct {
	Name   string    `json:"name"`
	SSH    string    `json:"ssh"` // the destination, as fleet.toml names it
	State  HostState `json:"state"`
	Socket string    `json:"socket"` // this machine's end of the tunnel
	// PreviewPort is this machine's loopback port forwarded to the host's
	// preview listener, or 0 when the host serves no previews.
	PreviewPort int    `json:"previewPort,omitempty"`
	LastError   string `json:"lastError,omitempty"`
	Since       int64  `json:"since"` // Unix milliseconds: when State last changed
	// InstanceID is the identity the host's daemon answered, as this daemon
	// last confirmed it; empty until it answers one, and on a daemon older
	// than the field.
	InstanceID string `json:"instanceId,omitempty"`
	// Instance is the daemon instance on that destination the alias reaches, as
	// the host's fleet.toml table names it: "" and "default" are that
	// destination's default daemon, which is what every alias meant before a
	// table could name one. It is empty on a daemon older than the field, so a
	// client must not read its absence as "no daemon".
	Instance string `json:"instance,omitempty"`
	// Identity is how that answer stands against the identity pinned for this
	// alias. It is unknown for a daemon that answers no ID, and for a host
	// this daemon has not confirmed yet.
	Identity HostIdentity `json:"identity,omitempty"`
	// Problem is why the host is not carrying traffic, when it is not: the
	// operator's next step, rather than the tunnel's raw words. It is empty
	// while the host is live or still making its first attempt, and on a
	// daemon that predates the field.
	Problem *HostProblem `json:"problem,omitempty"`
	// EnrolledAt is when this daemon's fleet file first named the host, Unix
	// milliseconds: the enrollment result. It is a separate fact from State,
	// which is the transport's: a profile can be enrolled while the tunnel to
	// it has never carried a request, and a tunnel can be live for a profile
	// written long before. It is 0 on a daemon that predates the field, and
	// for a daemon that has not yet seen a report naming the host.
	EnrolledAt int64 `json:"enrolledAt,omitempty"`
}

// DaemonHostsReport is PUT /api/daemon/hosts's body: every host the tunnel
// helper keeps, replacing its last report.
type DaemonHostsReport struct {
	Hosts []DaemonHost `json:"hosts"`
}

// HostList is GET /api/hosts's answer: the hosts this daemon keeps a tunnel
// to, as its tunnel helper last reported them (one-daemon D10), and the
// distinct instances those aliases reach.
type HostList struct {
	Hosts []DaemonHost `json:"hosts"`
	// Instances is every confirmed instance once, with the aliases that reach
	// it. A total over hosts counts aliases; a total over instances counts a
	// daemon reached twice once.
	Instances []HostInstance `json:"instances,omitempty"`
	// Preview is what preview links this daemon can issue for the caller that
	// asked, so a published Studio knows before it offers one whether the
	// link would open on the device it is running on. It is absent on a
	// daemon older than the field, and such a caller keeps the behaviour it
	// had.
	Preview *PreviewCapability `json:"preview,omitempty"`
	// Capabilities are the additive host operations this daemon serves, so a
	// client uses one only where it is listed. A daemon older than a
	// capability does not list it, and the client keeps the behaviour it had
	// before it existed.
	Capabilities []string `json:"capabilities,omitempty"`
}

// The host operations a daemon advertises in HostList.Capabilities.
const (
	// CapabilityHostProblem is advertised by a daemon that names each host's
	// failure as a HostProblem with a remedy, rather than leaving the raw
	// transport error to be read.
	CapabilityHostProblem = "hostProblem"
	// CapabilityHostEnrollment is advertised by a daemon that reports when
	// each host's profile was enrolled (EnrolledAt), so a client can show the
	// profile's result apart from whether the tunnel carries anything.
	CapabilityHostEnrollment = "hostEnrollment"
	// CapabilityPreviewCapability is advertised by a daemon that answers
	// HostList.Preview, so a caller knows before it asks for a link whether
	// one can open where it is.
	CapabilityPreviewCapability = "previewCapability"
)

// HostAdd is POST /api/hosts's body: a host to add to fleet.toml on this
// daemon's machine (one-daemon D15, plan 7).
type HostAdd struct {
	Name    string `json:"name"`
	SSH     string `json:"ssh"`
	Marshal string `json:"marshal,omitempty"`
}

// HostRebind is POST /api/hosts/{name}/rebind's body: the daemon an existing
// alias now reaches, which an operator accepts explicitly after a replacement.
// The instance ID is required, so the acceptance names one identity rather
// than whatever happens to answer the alias.
type HostRebind struct {
	InstanceID string `json:"instanceId"`
}

// DaemonChild is one project child as GET /api/daemon reports it.
type DaemonChild struct {
	Root       string          `json:"root"`
	Version    string          `json:"version"`
	EnvWarning string          `json:"envWarning,omitempty"`
	Pinned     bool            `json:"pinned,omitempty"`
	Sessions   []DaemonSession `json:"sessions"`
	Restart    *DaemonRestart  `json:"restart,omitempty"` // nil while the child is current
}

// DaemonRestart is a restart the daemon is holding, as GET /api/daemon
// reports it (P6 B4).
type DaemonRestart struct {
	Reasons    []string `json:"reasons"`
	WaitingFor string   `json:"waitingFor,omitempty"` // "" when nothing holds it
	Refused    string   `json:"refused,omitempty"`    // the new build's failure; "" when none
}

// DaemonRolling is one agent still running an older marshal build, as GET
// /api/daemon reports it while agents roll onto the daemon's current one after
// a hand-over (fast restart, R4 decision 5). It names the agent, the project it
// works in when it has one, the build it runs, and what holds its roll back —
// a turn that is running, a viewer that is typing, or simply its turn in the
// one-at-a-time queue.
type DaemonRolling struct {
	AgentID     string `json:"agentId"`
	ProjectRoot string `json:"projectRoot,omitempty"`
	// Build is the marshal build the agent runs, as its start recorded it. It
	// is display text: two builds of one version are different builds, and the
	// digest is what the roll compares.
	Build string `json:"build,omitempty"`
	// Waiting says what holds the roll back, or "" when nothing does and the
	// agent moves at its next quiet moment.
	Waiting string `json:"waiting,omitempty"`
}

// DrainPhase is where one drain operation stands, as its durable record says.
// It is the record's phase, not a verdict about safety: a phase that is not
// activating with no blockers is not a promise that activation is near.
type DrainPhase string

// The phases a drain operation moves through. They are the store's phases,
// spelled once here so the CLI, the Studio and the journal cannot disagree.
const (
	// DrainPhaseInstalling means the request is durable and every owner is
	// installing its admission gate. Work that wins admission before an owner's
	// gate closes joins the drain.
	DrainPhaseInstalling DrainPhase = "installing"
	// DrainPhaseDraining means every current owner has installed its gate: no
	// new work is admitted, and the drain waits for what is already running.
	DrainPhaseDraining DrainPhase = "draining"
	// DrainPhaseTargetChanged means a second build appeared at the installed
	// path before activation. The request is on hold until an operator retargets
	// or withdraws it: the pair that was validated is not the pair that is there
	// now, and a version string would not tell them apart.
	DrainPhaseTargetChanged DrainPhase = "target_changed"
	// DrainPhaseWithdrawing means a withdrawal is committed and owners are
	// thawing. Incomplete thaw stays visible and retryable.
	DrainPhaseWithdrawing DrainPhase = "withdrawing"
	// DrainPhaseWithdrawn means the withdrawal settled: outstanding
	// acknowledgements are void, every reachable owner is thawed and queued work
	// is released through its own dispatcher.
	DrainPhaseWithdrawn DrainPhase = "withdrawn"
	// DrainPhaseActivating means teardown has begun for the exact target, with
	// every owner sealed and no reservation outstanding. Gates stay closed.
	DrainPhaseActivating DrainPhase = "activating"
	// DrainPhaseActive means a process of the requested build is running and has
	// reconciled retained work; admission is open again.
	DrainPhaseActive DrainPhase = "active"
	// DrainPhaseFailed means activation did not complete. Admission stays closed
	// and the failure and the prior generation are readable here, so an operator
	// can select a compatible verified pair.
	DrainPhaseFailed DrainPhase = "failed"
	// DrainPhaseOverridden means a forced restart overrode the drain. The
	// operation says so rather than claiming the drain ran to completion.
	DrainPhaseOverridden DrainPhase = "overridden"
)

// The two kinds a drain operation can have (fast restart, R3), as
// DrainStatus.Kind reports them.
const (
	// DrainKindHandover means the operation waits only for work that runs in the
	// bridge process: its own factory effects, management actions and terminals.
	// An agent's turn, watch or command does not hold it, because the next daemon
	// reattaches to that agent and the turn keeps running there.
	DrainKindHandover = "handover"
	// DrainKindFull means the operation waits for every owner, as the first
	// version of the drain did. DrainStatus.FullReason says why it cannot hand
	// over.
	DrainKindFull = "full"
)

// DrainPair is one build pair's identity: the ID minted for the pair of
// artifacts the daemon verified, and the version they report.
//
// The ID is what names a pair. Two builds of one version are different pairs,
// so a status that carried only the version could not say whether the build
// running now is the one requested. Nothing here is a location: where the pair
// is staged or installed is the daemon's private state.
type DrainPair struct {
	ID string `json:"id"`
	// Version is what the pair reports, for display. It is empty when the pair
	// could not be asked (a build that exits before opening its socket still
	// has an ID, which is how a failure names what it tried).
	Version string `json:"version,omitempty"`
}

// DrainBlocker is one work owner keeping a drain from activating: who it is,
// the process generation that must be accounted for, what it still holds, and
// — where this build can tell — the session, approval or Factory item to open.
//
// A blocker is a snapshot an owner reported. It is display and identity only,
// and it is never a proof of safety: an owner that has not reported is not
// known safe, and silence is not an empty answer.
type DrainBlocker struct {
	// Owner is the owner's own identity: a project child, a host or container
	// agent child, or a bridge reservation. It is opaque, and never a path.
	Owner string `json:"owner"`
	// Name is how the owner is shown — a project's name, or an agent's title.
	// It is display text, never a path.
	Name string `json:"name,omitempty"`
	// Generation is the owner's process generation, as it acknowledged it. A
	// different generation invalidates that acknowledgement, which is why the
	// generation travels with the blocker rather than being assumed.
	Generation uint64 `json:"generation,omitempty"`
	// Running is how many agents the owner still has running, and Waiting how
	// many other admitted operations it has not yet crossed a safe boundary
	// with (open terminals, watches, outstanding answers). Zero running agents
	// is written as zero: a client must not read a missing count as none.
	Running int `json:"running"`
	Waiting int `json:"waiting,omitempty"`
	// NeedsPerson is how many of the Waiting operations are parked on an
	// approval or question only a person can answer. They are not running and
	// will not finish by themselves: the drain waits until someone answers
	// (or stops the work), and Detail names which request and where. Work, when
	// set for such a blocker, is the session holding the first of them.
	NeedsPerson int `json:"needsPerson,omitempty"`
	// Installing is true while the owner has not installed its gate yet: it is
	// still admitting new work, rather than waiting for the work it has. Status
	// distinguishes the two because they need different things from the reader.
	Installing bool `json:"installing,omitempty"`
	// Detail is what is still holding it, in the operator's terms.
	Detail string `json:"detail,omitempty"`
	// CarriedOver marks a blocker a hand-over does not wait for: the work runs
	// inside a socket-served agent, which the next daemon reattaches to rather
	// than ends (fast restart, R3). It is shown so an operator can see what the
	// restart is leaving running, and it is never a reason activation waits.
	CarriedOver bool `json:"carriedOver,omitempty"`
	// Work names an existing session, approval or Factory item the blocker
	// belongs to, so a screen can open it.
	Work *WorkRef `json:"work,omitempty"`
}

// DrainStatus is a daemon's durable restart intent as GET /api/daemon reports
// it: the newest operation's identity, the journal revision it was read at,
// the build pairs involved, its phase and what still holds activation.
//
// It is a projection of the private drain record, not the record: it names no
// path, carries no prompt, credential or ownership proof, and nothing in it is
// the daemon's own state. An owner's blocker snapshot is what it last reported,
// kept for display.
//
// It is additive. A daemon older than the field omits it, and a client keeps
// the legacy DaemonInfo.Restart it always read, which stays independently
// decodable whether or not this is present.
type DrainStatus struct {
	// InstanceID is the daemon instance the operation belongs to (its
	// DaemonInfo.InstanceID). A record for another instance is not this
	// daemon's, so the identity travels with the operation rather than being
	// assumed from the daemon answering.
	InstanceID string `json:"instanceId"`
	// OperationID is the newest operation's identity, and Revision is the
	// journal revision this status was read at: a client tells a re-read from a
	// transition by the revision, and a stale acknowledgement never advances
	// past a newer operation. OperationID is empty when no operation has been
	// recorded, which is the case where a pair is merely staged.
	OperationID string `json:"operationId,omitempty"`
	Revision    uint64 `json:"revision"`
	// Phase is where the operation stands. It is empty when there is none: a
	// deployment can publish a pair with no operation asking for it, and that
	// is reported by Staged alone rather than as a phase.
	Phase DrainPhase `json:"phase"`
	// Running is the pair running now, and Target the pair the newest operation
	// asked for. A target is a pair identity, not a version string, so a
	// rebuild that reports the same version is still a different target.
	Running *DrainPair `json:"running,omitempty"`
	Target  *DrainPair `json:"target,omitempty"`
	// Staged is the pair a deployment has published, with its own identity.
	// Staging is a separate fact: it says what is there to activate, not what an
	// operation wants. A change under a waiting operation is TargetChanged.
	Staged *DrainPair `json:"staged,omitempty"`
	// ObservedAt is when this status was observed, in Unix milliseconds.
	ObservedAt int64 `json:"observedAt"`
	// Reason says where the operation stands in words meant for a person, and
	// Action is the one thing that person does next. Both are empty when
	// nothing is wanted.
	Reason string `json:"reason,omitempty"`
	Action string `json:"action,omitempty"`
	// Blockers are the work owners still holding activation, in the daemon's
	// own order. It is empty when no owner reported one, which is not the same
	// as every owner being sealed: see DrainBlocker.
	Blockers []DrainBlocker `json:"blockers,omitempty"`
	// ActivatedAt is when the operation's activation committed, in Unix
	// milliseconds, and is zero while it has not. With RequestedAt it is what
	// makes a deploy's cost measurable.
	ActivatedAt int64 `json:"activatedAt,omitempty"`
	// RequestedAt is when the operation was asked for, in Unix milliseconds,
	// and is zero on a record written before this field. It is what a screen
	// measures "waiting" from, and what ActivatedAt is compared with to say
	// what a deploy cost (fast restart, R8).
	RequestedAt int64 `json:"requestedAt,omitempty"`
	// LongestBlocker is the work that held this operation longest, and for how
	// long. It is display-only, and it survives the process that measured it.
	LongestBlocker *DrainBlockerHeld `json:"longestBlocker,omitempty"`
	// SupersededFrom names the earlier targets this operation was retargeted
	// away from, newest last: one restart that installed three fixes can say
	// what it replaced.
	SupersededFrom []string `json:"supersededFrom,omitempty"`
	// Kind is how this operation can end: a hand-over, which waits only for the
	// bridge's own work and leaves the agents running for the next process to
	// reattach to, or a full drain, which waits for everything as the first
	// version did (fast restart, R3). It is empty when there is no operation.
	Kind string `json:"kind,omitempty"`
	// FullReason says why a full drain cannot hand over: the pair names no
	// level it can compare, the staged bridge cannot drive an agent build, or
	// the agents it names are not socket-served. It is empty for a hand-over.
	FullReason string `json:"fullReason,omitempty"`
	// Yield is whether the operator asked this operation to yield running
	// Factory worker turns at a safe point rather than wait for them (R5). It is
	// never set on its own, and once set it stays set: withdrawing the operation
	// is the way to take it back.
	Yield bool `json:"yield,omitempty"`
}

// DrainBlockerHeld is the work that held a drain longest: what kind of hold it
// was ("owner", or the reservation kind for bridge-admitted work), its name for
// a reader, and how many seconds it lasted.
type DrainBlockerHeld struct {
	Kind    string `json:"kind,omitempty"`
	Name    string `json:"name,omitempty"`
	Seconds int64  `json:"seconds,omitempty"`
}

// DaemonSession is one tracked session as GET /api/daemon reports it.
type DaemonSession struct {
	ID         string `json:"id"`
	Viewers    int    `json:"viewers"`
	LastActive int64  `json:"lastActive"` // Unix milliseconds
}

// PinState is a project's pin state.
type PinState struct {
	Root    string `json:"root"`
	Pinned  bool   `json:"pinned"`
	Running bool   `json:"running"`
}
