package contract

// The session routes a client outside the agent process uses to drive one
// session: its summary in the project's session list, the prompt, steer and
// mode requests, the committed access state, and the roster of live role
// bindings. The bridge reads or writes each of these shapes in
// web/bridge/http.go; naming them here is what lets TypeScript and Dart be
// generated instead of hand-written.

// SessionSummary is one session as GET /api/sessions lists it: the entry an
// agent's session/list returns for this project.
type SessionSummary struct {
	SessionID string `json:"sessionId"`
	Title     string `json:"title,omitempty"`
	// UpdatedAt is when the session last changed, Unix milliseconds.
	UpdatedAt    int64 `json:"updatedAt,omitempty"`
	MessageCount int   `json:"messageCount,omitempty"`
	// ExternalAgent is the title of the external agent the session runs on;
	// "" is Marshal's own.
	ExternalAgent string `json:"externalAgent,omitempty"`
}

// SessionList is GET /api/sessions' answer: the project's sessions.
type SessionList struct {
	Sessions []SessionSummary `json:"sessions"`
}

// PromptRequest is a POST /api/sessions/{id}/prompt body: the text that
// starts a turn, and, when the caller names one, the request ID the bridge
// records the send under.
type PromptRequest struct {
	Text string `json:"text"`
	// RequestID names this send. A bridge that keeps receipts
	// (CapabilitySendReceipts) records the ID, the payload's fingerprint and
	// the admission state before it acknowledges or dispatches, so a retry
	// after a lost answer resolves the send it already made instead of
	// starting a second turn, and one whose dispatch cannot be proved answers
	// an explicit unknown rather than a second attempt. A caller that omits it
	// — every client older than receipts, and every caller that has no answer
	// to lose — keeps the behaviour it had: the send is made once, and a
	// retry is a new one.
	RequestID string `json:"requestId,omitempty"`
	// Links are the files the person mentioned in the text. The bridge turns
	// each into a resource_link block named by its base name, with a file: URI
	// made from the session's own working directory, so a containerized
	// agent's path is right. The agent reads nothing behind the link: the
	// model opens the file with its own tools.
	Links []PromptLink `json:"links,omitempty"`
	// Attachments are text files the person attached. Each is sent as a text
	// block that begins "Attached file <name>:" with the contents in a fence,
	// so the turn carries the file itself rather than a path to it.
	Attachments []PromptFile `json:"attachments,omitempty"`
}

// PromptLink is a file the person mentioned, relative to the session's
// directory. An absolute path, or one containing "..", is refused before
// anything is sent.
type PromptLink struct {
	Path string `json:"path"`
}

// PromptFile is a text file the person attached: the name to show, and the
// UTF-8 contents the client decoded and bounded.
type PromptFile struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// SteerRequest is a POST /api/sessions/{id}/steer body: an instruction for
// the turn already running, and the request ID it is recorded under.
type SteerRequest struct {
	Text string `json:"text"`
	// RequestID names this steer; see PromptRequest.RequestID.
	RequestID string `json:"requestId,omitempty"`
}

// SendOperation names the ordinary send a receipt is about. The two are kept
// apart because one request ID may name a prompt and a steer at once, and
// neither receipt may answer for the other.
type SendOperation string

const (
	SendOperationPrompt SendOperation = "prompt"
	SendOperationSteer  SendOperation = "steer"
)

// SendReceiptState is what the bridge can prove about one admitted send. The
// distinctions are the point of the type: accepted and dispatched are
// promises about the bridge, completed and refused are facts about the
// runtime, and unknown says the bridge cannot tell which.
type SendReceiptState string

const (
	// SendAccepted is a send the bridge recorded and has not yet handed to the
	// runtime. It is resumable: the answer was never given out with a
	// dispatch behind it, so a retry under the same ID dispatches it now.
	SendAccepted SendReceiptState = "accepted"
	// SendDispatched is a send the bridge handed to the runtime whose outcome
	// it has not recorded yet — a turn still running. A restart found in this
	// state becomes unknown, because nothing the bridge can read proves
	// whether the runtime took it.
	SendDispatched SendReceiptState = "dispatched"
	// SendCompleted is a send the runtime finished: a prompt whose turn ended,
	// with the stop reason the runtime reported, or a steer it applied.
	SendCompleted SendReceiptState = "completed"
	// SendRefused is a send the runtime answered and declined — a steer into a
	// turn that had already ended, a prompt the agent rejected before running
	// anything. Nothing was applied, and the caller may send it again.
	SendRefused SendReceiptState = "refused"
	// SendUnknown is a send whose dispatch cannot be proved: the bridge
	// recorded it and then lost the process, or the runtime's answer was lost
	// with the connection. It is the one state a retry must not resolve by
	// guessing: the operator reconciles it from the thread, or resubmits the
	// text under a new ID as a new send.
	SendUnknown SendReceiptState = "unknown"
)

// SendReceipt is what the bridge recorded about one ordinary send: the ID the
// caller chose, the fingerprint of the payload it named, how far the send
// got, and what the bridge can prove about it. It is durable — written before
// the send is acknowledged or dispatched and updated as the send proceeds —
// so it answers after a restart as well as within one process.
type SendReceipt struct {
	SessionID string        `json:"sessionId"`
	Operation SendOperation `json:"operation"`
	RequestID string        `json:"requestId"`
	// Fingerprint is a digest of the payload the ID was admitted with, not the
	// payload: it is what tells a retry of the same text from a different
	// text reusing the ID, without keeping the text itself in the record.
	Fingerprint string           `json:"fingerprint"`
	State       SendReceiptState `json:"state"`
	// Runtime is the runtime operation the send became, where the bridge can
	// name one — "session/prompt", "session/steer". Empty while the send has
	// not reached the runtime, and for a runtime that names no per-send
	// operation, which ACP's prompt and queued steer do not.
	Runtime string `json:"runtime,omitempty"`
	// Reason is why a send was refused or is unknown, in the runtime's or the
	// bridge's words.
	Reason string `json:"reason,omitempty"`
	// StopReason is how the turn a prompt started ended, once it has.
	StopReason string `json:"stopReason,omitempty"`
	// AcceptedAt is when the admission was recorded, Unix milliseconds.
	AcceptedAt int64 `json:"acceptedAt,omitempty"`
	// UpdatedAt is when the state last changed, Unix milliseconds.
	UpdatedAt int64 `json:"updatedAt,omitempty"`
	// Actor is who asked for this send (who-did-what D3): the person the
	// operator's proxy named, the socket's owner, or an unidentified caller.
	// It is nil on a receipt written before actors existed, and on a bridge
	// that records none, so those bytes are unchanged.
	Actor *Actor `json:"actor,omitempty"`
}

// SendAnswer is what a prompt or steer that carried a request ID answers: the
// receipt, and whether this answer replayed one the bridge already held.
//
// A send that carries no request ID is answered exactly as it was before
// receipts existed, with no body of this shape at all.
type SendAnswer struct {
	// Replay is true when this answer replays a recorded receipt: the send was
	// not dispatched a second time.
	Replay  bool        `json:"replay,omitempty"`
	Receipt SendReceipt `json:"receipt"`
}

// CapabilitySendReceipts is advertised by a daemon that records ordinary sends
// under their request IDs and answers a receipt lookup for them
// (GET /api/sessions/{id}/receipts). A daemon that keeps no durable state does
// not advertise it, because it cannot answer for a send across a restart, and
// a caller then keeps the behaviour that predates receipts.
const CapabilitySendReceipts = "sendReceipts"

// ModeRequest is a POST /api/sessions/{id}/mode body: the permission mode to
// switch to.
type ModeRequest struct {
	Mode string `json:"mode"`
}

// Roster is GET /api/sessions/{id}/roster's answer: every role's live model
// binding, plus the swarm and SDD budgets.
type Roster struct {
	Roles       []RosterRole `json:"roles"`
	SwarmBudget RosterBudget `json:"swarmBudget"`
	SDDBudget   RosterBudget `json:"sddBudget"`
}

// RosterRole is one role's resolved binding.
type RosterRole struct {
	Role        string `json:"role"`
	Provider    string `json:"provider,omitempty"`
	Model       string `json:"model,omitempty"`
	CustomAgent string `json:"customAgent,omitempty"`
	LocalOnly   bool   `json:"localOnly"`
	Error       string `json:"error,omitempty"`
}

// RosterBudget is one subsystem's token and round budget.
type RosterBudget struct {
	MaxFixRounds   int `json:"maxFixRounds"`
	MaxTotalTokens int `json:"maxTotalTokens"`
}

// SessionIndex is GET /api/sessions/all's answer: every project's sessions,
// sorted by root. Projects is never null.
type SessionIndex struct {
	Projects []ProjectSessions `json:"projects"`
}

// ProjectSessions is one project root's sessions. Sessions is never null.
// Error is why the root's listing failed; its open sessions still list.
type ProjectSessions struct {
	Root     string       `json:"root"`
	Sessions []SessionRow `json:"sessions"`
	Error    string       `json:"error,omitempty"`
}

// SessionRow is one session the index lists (P7 D7).
type SessionRow struct {
	SessionID    string          `json:"sessionId"`
	Title        string          `json:"title,omitempty"`
	UpdatedAt    int64           `json:"updatedAt,omitempty"` // Unix milliseconds
	MessageCount int             `json:"messageCount,omitempty"`
	Open         bool            `json:"open"`    // tracked on its project's live child
	Viewers      int             `json:"viewers"` // terminals attached through the relay
	Busy         bool            `json:"busy"`
	Pending      *PendingRequest `json:"pending,omitempty"` // a turn the bridge started is parked on it
	// ExternalAgent is the title of the external agent the session runs on;
	// "" is Marshal's own.
	ExternalAgent string `json:"externalAgent,omitempty"`
}
