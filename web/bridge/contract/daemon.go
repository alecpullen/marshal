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
	// StudioDir is the directory the Studio is served from, or "" when the
	// daemon found none (one-daemon D12).
	StudioDir string `json:"studioDir,omitempty"`
}

// PreviewOriginHeader carries the origin a caller reaches this daemon's
// preview listener through. A preview link is built from it, in place of the
// daemon's own preview port (one-daemon open question 1).
const PreviewOriginHeader = "X-Marshal-Preview-Origin"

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
	// Identity is how that answer stands against the identity pinned for this
	// alias. It is unknown for a daemon that answers no ID, and for a host
	// this daemon has not confirmed yet.
	Identity HostIdentity `json:"identity,omitempty"`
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
}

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
