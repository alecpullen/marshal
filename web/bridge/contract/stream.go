package contract

import "encoding/json"

// DeltaKind is the discriminator of a fleet-stream delta.
type DeltaKind string

// The fleet stream's delta kinds.
const (
	DeltaActivity  DeltaKind = "activity"
	DeltaMode      DeltaKind = "mode"
	DeltaTelemetry DeltaKind = "telemetry"
	// DeltaTodos reports the session's todo summary: TodosDone, TodosTotal and
	// TodoCurrent. A telemetry delta carries the same fields when the agent's
	// telemetry did.
	DeltaTodos DeltaKind = "todos"
	// DeltaRoute reports the model route the session answers on: Model,
	// Provider and Preset. A telemetry delta carries them when the agent's
	// telemetry did.
	DeltaRoute DeltaKind = "route"
	// DeltaSubagents reports the session's children: Subagents, whole. The
	// delta always carries the complete list rather than a patch — lists are
	// short, and a whole list cannot drift the way a patch can.
	DeltaSubagents      DeltaKind = "subagents"
	DeltaWatch          DeltaKind = "watch"
	DeltaRun            DeltaKind = "run"
	DeltaPending        DeltaKind = "pending"
	DeltaGate           DeltaKind = "gate"
	DeltaHold           DeltaKind = "hold"
	DeltaBudget         DeltaKind = "budget"
	DeltaProjectRemoved DeltaKind = "project_removed"
	DeltaProjectAdded   DeltaKind = "project_added"
	DeltaInbox          DeltaKind = "inbox"
	// DeltaPull announces a pull request record added or changed, or one
	// removed. Its payload is PullDelta.
	DeltaPull DeltaKind = "pull"
	// DeltaSchedules announces that a schedule was saved or deleted, or that
	// the result of a scheduled run changed. Its payload is
	// SchedulesDelta; read GET /api/schedules again for the rows.
	DeltaSchedules DeltaKind = "schedules"
)

// DeltaSessions announces that a project's sessions changed. Its payload is
// SessionsDelta.
const DeltaSessions DeltaKind = "sessions"

const DeltaFactoryItem DeltaKind = "factory_item"

// FleetDelta is one entry on the fleet stream.
type FleetDelta struct {
	Kind         DeltaKind    `json:"kind"`
	SessionID    string       `json:"sessionId"`
	Activity     string       `json:"activity,omitempty"`
	Access       *AccessState `json:"access,omitempty"`
	ContextPct   *int         `json:"contextPct,omitempty"`
	ChangedFiles *int         `json:"changedFiles,omitempty"`
	StepsDone    *int         `json:"stepsDone,omitempty"`
	// TodosDone, TodosTotal and TodoCurrent are the agent's todo summary. A
	// delta that carries them replaces all three: a cleared list is reported as
	// a zero total and an empty current todo, not by leaving them out.
	TodosDone   *int    `json:"todosDone,omitempty"`
	TodosTotal  *int    `json:"todosTotal,omitempty"`
	TodoCurrent *string `json:"todoCurrent,omitempty"`
	// Model, Provider and Preset are the route the session answers on. A delta
	// that carries a Model replaces all three.
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	Preset   string `json:"preset,omitempty"`
	// Effort is the effort an external agent answers with, by its own name.
	Effort string `json:"effort,omitempty"`
	// Subagents is the session's child list, whole. A delta that carries it
	// replaces the agent's list; a delta that does not says nothing about it.
	// An empty list is the agent's report that it has no children, which is
	// not the same as a nil (absent) list.
	Subagents   []WorkerSubagent `json:"subagents,omitempty"`
	PendingKind PendingKind      `json:"pendingKind,omitempty"`
	Gate        *GateRecord      `json:"gate,omitempty"`
	AgentID     string           `json:"agentId,omitempty"`
	Run         json.RawMessage  `json:"run,omitempty"`
	Watch       json.RawMessage  `json:"event,omitempty"`
	At          int64            `json:"at,omitempty"`
	ToolStats   json.RawMessage  `json:"toolStats,omitempty"`
	Rules       json.RawMessage  `json:"rules,omitempty"`
	Held        *bool            `json:"held,omitempty"`
	By          string           `json:"by,omitempty"`
}

// BudgetScope is which cap a budget delta reports on.
type BudgetScope string

// The budget scopes.
const (
	BudgetScopeDaily BudgetScope = "daily"
	BudgetScopeAgent BudgetScope = "agent"
)

// BudgetDelta is a "budget" fleet delta. Its fields are flat, as the spec
// lists them.
type BudgetDelta struct {
	Kind      DeltaKind   `json:"kind"`
	SessionID string      `json:"sessionId"`
	Scope     BudgetScope `json:"scope"`
	AgentID   string      `json:"agentId,omitempty"`
	SpentUSD  float64     `json:"spentUsd"`
	CapUSD    float64     `json:"capUsd"`
	Action    string      `json:"action"`
}

// ProjectRemovedDelta is a "project_removed" fleet delta.
type ProjectRemovedDelta struct {
	Kind    DeltaKind `json:"kind"`
	Project string    `json:"project"`
}

// ProjectAddedDelta is a "project_added" fleet delta: the host registered a
// project, so read its projects again.
type ProjectAddedDelta struct {
	Kind    DeltaKind `json:"kind"`
	Project string    `json:"project"`
}

// SessionsDelta is a "sessions" fleet delta: read the index for Project again.
type SessionsDelta struct {
	Kind    DeltaKind `json:"kind"`
	Project string    `json:"project"`
}

// SchedulesDelta is a "schedules" fleet delta: a schedule was saved or
// deleted, or a scheduled run's result changed. The delta names the schedule
// when one is known and carries no rows, so read GET /api/schedules again.
type SchedulesDelta struct {
	Kind       DeltaKind `json:"kind"`
	ScheduleID string    `json:"scheduleId,omitempty"`
}

type FactoryItemDelta struct {
	Kind    DeltaKind `json:"kind"`
	ItemID  string    `json:"itemId,omitempty"`
	Version uint64    `json:"version,omitempty"`
	Resync  bool      `json:"resync,omitempty"`
}
