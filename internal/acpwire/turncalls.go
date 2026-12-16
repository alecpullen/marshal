package acpwire

// The turn, control and work methods, and the work update (P3 plan 6b).
const (
	MethodPrompt          = "session/prompt"
	MethodStop            = "session/stop"
	MethodReview          = "session/review"
	MethodAgentRun        = "session/agent_run"
	MethodSuggest         = "session/suggest"
	MethodVerifyProposal  = "session/verify_proposal"
	MethodSteer           = "session/steer"
	MethodSteeringPop     = "session/steering_pop"
	MethodSteeringClear   = "session/steering_clear"
	MethodSetMode         = "session/set_mode"
	MethodSetEffort       = "session/set_effort"
	MethodSetSudoUnlock   = "session/set_sudo_unlock"
	MethodSubagentCancel  = "session/subagent_cancel"
	MethodSubagentSteer   = "session/subagent_steer"
	MethodSDDClear        = "session/sdd_clear"
	MethodWatchResumeTake = "session/watch_resume_take"
	MethodWorkList        = "session/work_list"
	MethodWorkInspect     = "session/work_inspect"
	MethodWorkStop        = "session/work_stop"
	MethodTurn            = "session/turn"
	UpdateWork            = "work_snapshot"
	// UpdateTurnEnd is the session/update kind a turn's end is announced with
	// when the connection that sent its prompt is gone (fast restart, R2).
	UpdateTurnEnd = "turn_end"

	// SteerDeliveryNow is session/steer's delivery for Send now.
	SteerDeliveryNow = "now"
	// SteerDeliveryQueued is session/steer's delivery for the queued request.
	// It is the empty string, which the client omits on the wire; the server
	// also accepts ACP's own "queued".
	SteerDeliveryQueued = ""
)

// ControlParams is the params of a call that names only its session:
// session/verify_proposal, steering_pop, steering_clear, sdd_clear and
// watch_resume_take.
type ControlParams struct {
	SessionID string `json:"sessionId"`
}

// TurnReadResult is session/turn's result: the turn a session is running and
// the last one it finished, either of which may be absent. It is a read, so it
// answers on any connection, and it is what a reconnecting daemon uses to learn
// what the agent kept doing while nothing was attached (fast restart, R2).
type TurnReadResult struct {
	Running *TurnRunning `json:"running,omitempty"`
	Last    *TurnLast    `json:"last,omitempty"`
}

// TurnRunning is the running turn: the session's own turn identity, when it
// started, and whether the session is held before its next call.
type TurnRunning struct {
	TurnID    string `json:"turnId"`
	StartedAt int64  `json:"startedAt,omitempty"`
	Held      bool   `json:"held,omitempty"`
}

// TurnLast is the turn that finished last: its identity, how it stopped, its
// final message, and its position in the stack.
type TurnLast struct {
	TurnID       string `json:"turnId"`
	StopReason   string `json:"stopReason,omitempty"`
	FinalMessage string `json:"finalMessage,omitempty"`
	StackIndex   int    `json:"stackIndex,omitempty"`
}

// TurnEndUpdate is the session/update body of a turn-end announcement: which
// turn ended and how. A client that follows the session reads it as the turn's
// end even though the prompt's own response went to a connection that closed.
type TurnEndUpdate struct {
	Kind       string `json:"kind"`
	TurnID     string `json:"turnId"`
	StopReason string `json:"stopReason,omitempty"`
}

// SessionUpdate renders this body as the update map SessionUpdateParams
// carries, so the announcement is built from the type above rather than from a
// hand-written map that could drift from it.
func (u TurnEndUpdate) SessionUpdate() map[string]any {
	out := map[string]any{"kind": u.Kind, "turnId": u.TurnID}
	if u.StopReason != "" {
		out["stopReason"] = u.StopReason
	}
	return out
}

// TextBlock is an ACP text content block. Type is "text".
type TextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// PromptCallParams is session/prompt's params from a marshal client: ACP's
// session and prompt blocks, plus PromptParams' queued text, its images and
// its watch resume. The client sends PromptParams.Text as one text block.
type PromptCallParams struct {
	SessionID   string        `json:"sessionId"`
	Prompt      []TextBlock   `json:"prompt"`
	Queued      bool          `json:"queued,omitempty"`
	Images      []PromptImage `json:"images,omitempty"`
	WatchResume *WatchResume  `json:"watchResume,omitempty"`
	// Driver is the trusted Factory dispatch attribution for a dispatched turn.
	// Only the supervising connection may set it; a viewer's input carrying it
	// is refused.
	Driver *UsageDriver `json:"driver,omitempty"`
}

// StopParams is session/stop's params.
type StopParams struct {
	SessionID string `json:"sessionId"`
	Cause     string `json:"cause,omitempty"`
}

// ReviewCallParams is session/review's params.
type ReviewCallParams struct {
	SessionID string       `json:"sessionId"`
	Review    ReviewParams `json:"review"`
}

// AgentRunCallParams is session/agent_run's params.
type AgentRunCallParams struct {
	SessionID string         `json:"sessionId"`
	Run       AgentRunParams `json:"run"`
}

// SuggestParams is session/suggest's params.
type SuggestParams struct {
	SessionID   string `json:"sessionId"`
	LastMessage string `json:"lastMessage,omitempty"`
}

// SuggestResult is session/suggest's result.
type SuggestResult struct {
	Text string `json:"text"`
}

// SteerCallParams is session/steer's params: ACP's, whose delivery "now" with
// a turn and a request ID is Send now.
type SteerCallParams struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	Delivery  string `json:"delivery,omitempty"`
	TurnID    string `json:"turnId,omitempty"`
	RequestID string `json:"requestId,omitempty"`
}

// SteeringPopResult is session/steering_pop's result.
type SteeringPopResult struct {
	Text string `json:"text,omitempty"`
	OK   bool   `json:"ok"`
}

// EffortParams is session/set_effort's params.
type EffortParams struct {
	SessionID string `json:"sessionId"`
	Effort    string `json:"effort"`
}

// EffortResult is session/set_effort's result: the level asked for, and when
// it applies.
type EffortResult struct {
	Effort      string `json:"effort"`
	AppliesFrom string `json:"appliesFrom"`
}

// SudoUnlockParams is session/set_sudo_unlock's params.
type SudoUnlockParams struct {
	SessionID string `json:"sessionId"`
	On        bool   `json:"on"`
}

// SubagentCancelParams is session/subagent_cancel's params.
type SubagentCancelParams struct {
	SessionID  string `json:"sessionId"`
	SubagentID int64  `json:"subagentId"`
}

// SubagentCancelResult is session/subagent_cancel's result.
type SubagentCancelResult struct {
	Cancelled bool `json:"cancelled"`
}

// SubagentSteerParams is session/subagent_steer's params: one user instruction
// for a live child, named by the request ID that makes it a single delivery.
type SubagentSteerParams struct {
	SessionID  string `json:"sessionId"`
	SubagentID int64  `json:"subagentId"`
	RequestID  string `json:"requestId"`
	Message    string `json:"message"`
}

// SubagentSteerResult is session/subagent_steer's result.
type SubagentSteerResult struct {
	RequestID string `json:"requestId"`
	Status    string `json:"status"` // accepted; model consumption is separate
}

// SubagentSteerStatusAccepted is SubagentSteerResult.Status when the child's
// steering queue took the instruction. Acceptance is not consumption: the child
// reads it at its next step, and a child that settles before then never does.
const SubagentSteerStatusAccepted = "accepted"

// WatchResumeTakeResult is session/watch_resume_take's result.
type WatchResumeTakeResult struct {
	Name   string `json:"name,omitempty"`
	Repeat bool   `json:"repeat,omitempty"`
	OK     bool   `json:"ok"`
}

// WorkListParams is session/work_list's params. An empty or "live" view asks
// for the live snapshot.
type WorkListParams struct {
	SessionID string `json:"sessionId"`
	View      string `json:"view,omitempty"`
	Query     string `json:"query,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

// WorkTargetParams is session/work_inspect's and session/work_stop's params.
type WorkTargetParams struct {
	SessionID string `json:"sessionId"`
	TaskKey   string `json:"taskKey"`
	Raw       bool   `json:"raw,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// WorkState is what the work mirror holds: Session.Work's two results.
type WorkState struct {
	Exists   bool         `json:"exists"`
	Snapshot WorkSnapshot `json:"snapshot"`
}

// WorkUpdate is a work_snapshot update: the whole state, sent whenever it
// differs from the last one sent on the connection.
type WorkUpdate struct {
	Kind string    `json:"kind"`
	Work WorkState `json:"work"`
}
