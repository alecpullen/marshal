package contract

import (
	"encoding/json"
	"time"
)

// AgentState is the lifecycle state an agent reports.
type AgentState string

// The agent states the bridge reports.
const (
	AgentIdle             AgentState = "idle"
	AgentRunning          AgentState = "running"
	AgentAwaitingApproval AgentState = "awaiting-approval"
	AgentAwaitingQuestion AgentState = "awaiting-question"
	AgentError            AgentState = "error"
)

// PendingKind is what an agent is parked on.
type PendingKind string

// The kinds of pending request an agent can be parked on.
const (
	PendingApproval PendingKind = "approval"
	PendingQuestion PendingKind = "question"
)

// RecoveryState is where one retained agent stands in the daemon's start-up
// recovery: work waiting for room, work the operator paused, work being
// brought back, work that came back, and work recovery could not prove either
// way and therefore left for the operator.
//
// It is additive. A daemon older than the field omits AgentStatus.Recovery
// entirely, and a client shows the agent as it always did; a client must not
// read an absent recovery block as "ready" or as "not recovering".
type RecoveryState string

// The recovery states an operator has to be able to tell apart.
const (
	// RecoveryWaiting is retained and eligible with no slot for it. The next
	// released slot admits it, so there is nothing to do but wait.
	RecoveryWaiting RecoveryState = "waiting"
	// RecoveryRecovering is being driven right now.
	RecoveryRecovering RecoveryState = "recovering"
	// RecoveryPaused is the operator's persisted intent, so recovery left the
	// record alone.
	RecoveryPaused RecoveryState = "paused"
	// RecoveryReady was brought back.
	RecoveryReady RecoveryState = "ready"
	// RecoveryNeedsIntervention could not be proven either way. Its record,
	// session id and checkout survive, and the operator resumes it.
	RecoveryNeedsIntervention RecoveryState = "needs-intervention"
)

// RecoveryAction is what the operator can do about an agent in a recovery
// state. It names the operation, not a route: a client sends it with the
// method it already uses for that agent.
type RecoveryAction string

// The recovery operations.
const (
	// RecoveryActionNone means nothing is the operator's to do.
	RecoveryActionNone RecoveryAction = "none"
	// RecoveryActionWait means the fleet will act by itself — a slot release
	// admits a waiting record — so there is nothing to send.
	RecoveryActionWait RecoveryAction = "wait"
	// RecoveryActionResume is the explicit resume: it restores the original
	// record, its session id and its checkout. It never resends the prompt
	// the record was started with.
	RecoveryActionResume RecoveryAction = "resume"
)

// TurnState is what the daemon can still say about the turn a restart lost.
//
// A turn is never reported as completed here: a live container or a historical
// "busy" value cannot prove that a model turn finished, so the honest answers
// are "interrupted" (the record was marked in flight at shutdown and its
// runtime did not come back) and "unknown" (the daemon cannot say).
type TurnState string

// The answers a lost turn admits.
const (
	TurnInterrupted TurnState = "interrupted"
	TurnUnknown     TurnState = "unknown"
)

// AgentRecovery is one agent's place in the daemon's start-up recovery, on the
// agent view that already carries its state. It is set only while the agent is
// part of one: a live agent, a Factory-owned worker and a retired record carry
// no recovery block at all.
type AgentRecovery struct {
	State RecoveryState `json:"state"`
	// Reason is the daemon's own words for why the agent is in this state: a
	// failed attempt's error, why a pause outranks recovery, or that a slot
	// was free for neither. It is the sentence the operator acts on, so a
	// client shows it as it is.
	Reason string `json:"reason,omitempty"`
	// Checkout is the path whose files survive whatever happened to the
	// runtime, so an operator can find unpublished work (F01).
	Checkout string `json:"checkout,omitempty"`
	// LastTurn is what is known about the turn the restart lost.
	LastTurn TurnState `json:"lastTurn,omitempty"`
	// Action is the recovery operation available now.
	Action RecoveryAction `json:"action,omitempty"`
}

// AccessState is the bridge-owned projection of a session's committed
// interaction tuple. Every field is always present on the wire: a client must
// be able to tell an explicit false from an omitted value, so no field carries
// omitempty.
type AccessState struct {
	Mode     string `json:"mode"`
	Auto     bool   `json:"auto"`
	System   bool   `json:"system_access"`
	Revision uint64 `json:"access_revision"`
}

// WorkerSubagent is one child of an agent's session, as the agent reports it.
// It is what an agent's row nests under it, so a worker's own children show
// where the work is.
//
// The agent sends it on its status and on the "subagents" delta, both from the
// same projection, so the two cannot describe a child differently.
type WorkerSubagent struct {
	// ID is the session's own child id: the id a client drills into for the
	// child's transcript, stable for the child's life.
	ID int64 `json:"id"`
	// Label is what the session called the child (its agent name, or a short
	// description of the task).
	Label string `json:"label,omitempty"`
	// Status is exactly what the agent reported — "running", "done" or
	// "failed". A client counts a status it does not know as neither done nor
	// failed: a newer agent may report one this client has never seen.
	Status string `json:"status"`
	// Model and Provider are the route the child runs on, as the session
	// dispatched it. Empty is unknown, never a guess.
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	// Headline is the first sentence of the running child's latest narration.
	// Empty for a child that has not narrated, and for one no longer running.
	Headline string `json:"headline,omitempty"`
	// Drillable is true when the agent keeps the child's state, which is what
	// makes its transcript readable. False is a status-only card: a client then
	// offers no drill rather than a dead one.
	Drillable bool `json:"drillable,omitempty"`
	// Mode and Integration are the child's owned-workspace evidence: how it
	// ran, and what became of its integration. Empty is unknown — a record
	// that predates the field, or has not settled — and is never success.
	Mode        string `json:"mode,omitempty"`
	Integration string `json:"integration,omitempty"`
}

// AgentStatus is one agent as GET /api/agents reports it.
type AgentStatus struct {
	ID      string `json:"id"`
	Project string `json:"project"`
	Name    string `json:"name,omitempty"`
	// Title is what the agent was asked, in one line: the first non-blank
	// line of its spawn prompt, runs of whitespace collapsed to one space,
	// at most 80 runes, ending in "…" when cut. Empty when it was spawned
	// with no prompt.
	Title string `json:"title,omitempty"`
	// OwnerID, Origin and ClientID mirror Agent.OwnerID, Agent.Origin and
	// Agent.ClientID in workspace.go.
	OwnerID  string `json:"ownerId,omitempty"`
	Origin   string `json:"origin,omitempty"`
	ClientID string `json:"clientId,omitempty"`
	// Access is the session's committed interaction state, as the agent last
	// reported it. Nil means the bridge cannot vouch for it — the agent has
	// not reported, or the read failed — and a client must present that as
	// unavailable rather than inferring privileges from the project's
	// defaults or the agent's persisted starting mode.
	Access   *AccessState `json:"access,omitempty"`
	Status   AgentState   `json:"status"`
	Activity string       `json:"activity,omitempty"`
	// ProcessID is the process ID the agent's socket record names, zero when
	// the bridge holds no record for it (a containerized agent, or a fleet with
	// no state directory). It is what lets a person reading the fleet list
	// from outside tell whether the agent's process runs (stale-worker status,
	// decision 4).
	ProcessID    int `json:"processId,omitempty"`
	ContextPct   int `json:"contextPct,omitempty"`
	ChangedFiles int `json:"changedFiles,omitempty"`
	// StepsDone is how many steps the current turn has taken. A turn's steps
	// are discovered as the model narrates, so there is no total while it
	// runs: a client shows a step number, never a fraction.
	StepsDone int `json:"stepsDone,omitempty"`
	// TodosDone and TodosTotal are how many of the session's todos are
	// completed and how many it holds, as the agent last reported its list.
	// Both are zero when it has no list (or has not reported one): a client
	// shows a progress row only for a non-zero total, never "0 of 0".
	TodosDone  int `json:"todosDone,omitempty"`
	TodosTotal int `json:"todosTotal,omitempty"`
	// Subagents are the session's children, whole. Nil means the agent has not
	// reported children — an agent on an older marshal, or one that has never
	// dispatched a child — and an empty list means it reported none. A client
	// keeps the two apart, because only the second is evidence that a child it
	// was showing is gone.
	Subagents []WorkerSubagent `json:"subagents,omitempty"`
	// TodoCurrent is the content of the first todo in progress, in one line,
	// or empty when none is.
	TodoCurrent string `json:"todoCurrent,omitempty"`
	// Model, Provider and Preset are the route the session last reported it
	// answers on: the model, the provider serving it, and the preset that
	// resolved to them. A preset id can differ from the bare model name
	// ("ollama-cloud/deepseek-v4.1-flash:1017"), so it is kept apart. All are
	// empty until the agent has resolved a route; a client leaves the route
	// out rather than guessing one.
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	Preset   string `json:"preset,omitempty"`
	// Effort is the effort an external agent answers with, by its own name;
	// empty for Marshal's own.
	Effort      string `json:"effort,omitempty"`
	Interrupted bool   `json:"interrupted,omitempty"`
	// VersionWarning, when non-empty, says the agent runs a marshal other
	// than the daemon's, in the daemon's own words: "agent runs marshal
	// <theirs>; the daemon is <ours>". It is empty when the versions agree,
	// or when either side named none. The fleet screen shows it as it is.
	VersionWarning string `json:"versionWarning,omitempty"`
	// Held is true while a terminal is holding the agent (the agent is
	// paused for someone typing), so a reloaded page shows it without
	// waiting for the next "hold" delta.
	Held      bool      `json:"held,omitempty"`
	Isolated  bool      `json:"isolated,omitempty"`
	Branch    string    `json:"branch,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	// SourceKind is "local" or "git"; the exit panel routes on it and
	// ReadOnly to decide between merge, push, and patch.
	SourceKind string `json:"sourceKind,omitempty"`
	// ReadOnly marks an arbitrary-URL clone with no push path.
	ReadOnly bool `json:"readOnly,omitempty"`
	// TargetBranch is the repo's default branch at spawn time.
	TargetBranch string `json:"targetBranch,omitempty"`
	// PRUrl is the validated pull-request URL from the last push.
	PRUrl string `json:"prUrl,omitempty"`
	// PushedAt is when the agent's branch last reached the remote.
	PushedAt *time.Time `json:"pushedAt,omitempty"`
	// GateOverride, when non-nil, records a pushed-despite-failure decision.
	GateOverride *GateOverride `json:"gateOverride,omitempty"`
	// Workspace is the workspace the agent runs in, when it has one.
	Workspace *AgentWorkspace `json:"workspace,omitempty"`
	// ExternalAgent is the title of the external agent the session runs on;
	// "" is Marshal's own.
	ExternalAgent string `json:"externalAgent,omitempty"`
	// Planning marks a thread that plans and changes nothing: it started in
	// Ask and its first prompt asked for a plan (external-agents plan 5).
	Planning bool `json:"planning,omitempty"`
	// Pending is set only while the agent is genuinely parked on an
	// approval or question, so the dashboard can resolve it in place.
	Pending *PendingRequest `json:"pending,omitempty"`
	// Recovery is where this agent stands in the daemon's start-up recovery,
	// and what the operator can do about it. It is nil for an agent that is
	// not part of one — live, Factory-owned, or retired — and on a daemon
	// older than the field, which is why a client must treat its absence as
	// "no recovery to report" rather than as "ready" (F02).
	Recovery *AgentRecovery `json:"recovery,omitempty"`
}

// PendingRequest is an agent's outstanding approval or question.
type PendingRequest struct {
	// Kind is "approval" or "question", matching Registry.Pending.
	Kind PendingKind `json:"kind"`
	// ID is the toolCallId or questionId to POST the resolution to.
	ID string `json:"id"`
	// SessionID is the session that issued the request. An id is only
	// unique within its session (two agents can both park "skillgate-x"), so
	// the resolution is POSTed with it as the sessionId query parameter.
	SessionID string `json:"sessionId,omitempty"`
	// Params is the original request payload, verbatim.
	Params json.RawMessage `json:"params,omitempty"`
	// At is when the bridge first saw the request parked, in Unix
	// milliseconds. Zero (absent) when it did not see it arrive.
	At int64 `json:"at,omitempty"`
}

// GateOverride records a pushed-despite-failure decision.
type GateOverride struct {
	Reason        string    `json:"reason"`
	At            time.Time `json:"at"`
	By            string    `json:"by"` // OwnerID
	FailedCommand string    `json:"failedCommand,omitempty"`
	Skipped       bool      `json:"skipped,omitempty"`
}

// WorkspaceSource says where an agent's workspace came from.
type WorkspaceSource string

// The workspace sources.
const (
	WorkspaceFromStudio WorkspaceSource = "studio"
	WorkspaceFromRepo   WorkspaceSource = "repo"
)

// AgentWorkspace is the workspace an agent runs in.
type AgentWorkspace struct {
	Name    string `json:"name"`
	Version int    `json:"version,omitempty"`
	// Source is "studio" or "repo".
	Source WorkspaceSource `json:"source"`
	// Timeout is the agent deadline from [resources], armed on the first
	// prompt, so a restarted runtime can arm it again.
	Timeout string `json:"timeout,omitempty"`
}
