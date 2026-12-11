package contract

// WatchSample is one reading of a watch's condition.
type WatchSample struct {
	At      int64   `json:"at"`
	Value   float64 `json:"value"`
	Tripped bool    `json:"tripped"`
}

// RerouteRule names what a tripped watch rebinds and what it binds it to. The
// direct form names a slot and a canonical "<provider>/<model>"; the preset
// form, kept until M6, names a role and a preset.
type RerouteRule struct {
	// Slot is one of default, fast or reviewer; Model names what it runs.
	Slot  string `json:"slot,omitempty"`
	Model string `json:"model,omitempty"`
	// Deprecated: the preset-era fields, accepted until M6.
	Role   string `json:"role,omitempty"`
	Preset string `json:"preset,omitempty"`
}

// OnTrip is what a watch does when it trips. On a row it is what the bridge
// started it with; on a create request only `reroute` is sent.
type OnTrip struct {
	Notify  *bool        `json:"notify,omitempty"`
	Resume  *bool        `json:"resume,omitempty"`
	Reroute *RerouteRule `json:"reroute,omitempty"`
}

// LastReroute names the reroute a watch's most recent trip made, so a client
// can undo it (POST /api/reroutes/{id}/undo). The bridge holds reroutes in
// memory only, so a watch whose trip predates a bridge restart carries none.
type LastReroute struct {
	ID string `json:"id"`
	At int64  `json:"at"`
}

// WatchInfo is one watch as GET /api/watches answers it: what the engine
// reports about it, the agent that started it, and what it does on trip
// (web/bridge/watches.go, internal/acp/watch.go). Times are Unix
// milliseconds.
type WatchInfo struct {
	// AgentID is the agent whose session started the watch, or `studio` for
	// the bridge's own control session.
	AgentID     string        `json:"agentId"`
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Kind        string        `json:"kind"`
	State       string        `json:"state"`
	Condition   string        `json:"condition,omitempty"`
	Mode        string        `json:"mode"`
	IntervalMs  int64         `json:"intervalMs"`
	Owner       string        `json:"owner,omitempty"`
	FireCount   int           `json:"fireCount"`
	LastSample  string        `json:"lastSample,omitempty"`
	LastError   string        `json:"lastError,omitempty"`
	CreatedAt   int64         `json:"createdAt"`
	LastFiredAt int64         `json:"lastFiredAt,omitempty"`
	Samples     []WatchSample `json:"samples"`
	// OnTrip, Notify and Resume are held by the bridge, so they appear only
	// on watches it started. LastReroute is also the bridge's: it is the
	// record of the watch's last trip that a reroute can still be undone
	// from, and absent when that trip made no reroute or it was undone.
	OnTrip      *OnTrip      `json:"onTrip,omitempty"`
	Notify      *bool        `json:"notify,omitempty"`
	Resume      *bool        `json:"resume,omitempty"`
	LastReroute *LastReroute `json:"lastReroute,omitempty"`
}

// WatchSpec is what a watch watches: POST /api/watches' `spec`, which the
// agent's session hands to its watch engine unchanged. Exactly one of
// Command, JobID and Path carries the source, chosen by Kind.
type WatchSpec struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"` // command, job or file
	Command    string `json:"command,omitempty"`
	JobID      string `json:"jobId,omitempty"`
	Path       string `json:"path,omitempty"`
	Condition  string `json:"condition,omitempty"`
	Mode       string `json:"mode"` // once or repeat
	IntervalMs int64  `json:"intervalMs"`
	Notify     *bool  `json:"notify,omitempty"`
	Resume     *bool  `json:"resume,omitempty"`
}

// WatchCreate is POST /api/watches' body: the spec, the agent whose session
// starts it (absent means the bridge's own control session), and the action
// on trip. A reroute is allowed only on a Studio watch: it rewrites
// user-global config, which no single agent's watch should be able to do.
type WatchCreate struct {
	AgentID string    `json:"agentId,omitempty"`
	Spec    WatchSpec `json:"spec"`
	OnTrip  *OnTrip   `json:"onTrip,omitempty"`
}

// WatchStarted is POST /api/watches' answer: what the engine made.
type WatchStarted struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	AgentID string `json:"agentId,omitempty"`
}
