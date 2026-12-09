package contract

import "time"

// The operator's own state (remote Studio, plan 3 task 2): the ordinary
// composer drafts a person was typing, the asks they dismissed, and where they
// were working last.
//
// It is deliberately not the factory handoff draft (drafts.go): that is a
// reviewable plan a conversion turns into factory work, and it keeps its own
// journal. It is not a send receipt either (session.go): a receipt proves what
// the agent was given. This is what a person had typed and not yet sent, so it
// is only ever ordinary text and never a secret.

// The kinds of work a composer draft can belong to. A draft names the daemon
// it belongs to as well, because one browser reaches several.
const (
	// OperatorWorkSession is a reply in a thread.
	OperatorWorkSession = "session"
	// OperatorWorkPlanner is a turn in a planning thread.
	OperatorWorkPlanner = "planner"
	// OperatorWorkAgent is a note against an agent that has no session yet.
	OperatorWorkAgent = "agent"
)

// OperatorDraft is one ordinary composer draft. It belongs to the daemon that
// serves the work and to the work itself, so two devices on the same daemon
// share it and a draft never lands on another host's work by a matching id.
//
// Revision is the version a save is conditional on. Deleted is a tombstone: a
// draft that was sent or thrown away keeps its revision, so a device that still
// shows the text learns what happened instead of saving it back.
type OperatorDraft struct {
	Daemon   string `json:"daemon"`
	WorkKind string `json:"workKind"`
	WorkID   string `json:"workId"`
	// Text is the operator's own typing. It is empty on a tombstone.
	Text      string    `json:"text"`
	Revision  uint64    `json:"revision"`
	Deleted   bool      `json:"deleted,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// OperatorDraftSaveRequest is the PUT /api/operator/drafts body: one draft's
// text, saved only if the stored copy is still the revision the editor read.
//
// ExpectedRevision 0 is "the daemon holds no draft for this work yet".
type OperatorDraftSaveRequest struct {
	Daemon           string `json:"daemon"`
	WorkKind         string `json:"workKind"`
	WorkID           string `json:"workId"`
	RequestID        string `json:"requestId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	Text             string `json:"text"`
	// Secret marks a field whose value must never be kept anywhere: the daemon
	// refuses it instead of storing it, so a password box wired here by mistake
	// cannot start a copy of the operator's secret.
	Secret bool `json:"secret,omitempty"`
	// SentRequestID names the send this text was already posted under. When the
	// daemon holds a receipt for it, the text is not stored at all: it is the
	// agent's now, and a second durable copy of a sent prompt is exactly what
	// this store must not keep.
	SentRequestID string `json:"sentRequestId,omitempty"`
}

// OperatorDraftDeleteRequest is the DELETE /api/operator/drafts body: a
// tombstone is a versioned write like any other, so a clear made against a
// draft that moved is refused rather than dropping a newer text.
type OperatorDraftDeleteRequest struct {
	Daemon           string `json:"daemon"`
	WorkKind         string `json:"workKind"`
	WorkID           string `json:"workId"`
	RequestID        string `json:"requestId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// OperatorDismissal is one ask a person closed here, by the occurrence the
// person was shown: the same pull request raising a new ask writes a new
// occurrence, so a dismissal follows the operator without hiding what came
// after it.
type OperatorDismissal struct {
	Daemon string `json:"daemon"`
	// Occurrence identifies what was dismissed — the host, the pull request and
	// the time the bridge wrote the ask at (InboxModel's own key).
	Occurrence string    `json:"occurrence"`
	Dismissed  bool      `json:"dismissed"`
	Revision   uint64    `json:"revision"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// OperatorDismissalSaveRequest is the PUT /api/operator/dismissals body.
// Dismissed false clears the record, which is what undoing a dismissal does.
type OperatorDismissalSaveRequest struct {
	Daemon           string `json:"daemon"`
	Occurrence       string `json:"occurrence"`
	RequestID        string `json:"requestId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
	Dismissed        bool   `json:"dismissed"`
}

// OperatorDestination is one place the operator was working, kept on the
// daemon so a device that has never opened this Studio can offer it. It names
// a place, never its content: opening it re-reads the work.
type OperatorDestination struct {
	Daemon  string    `json:"daemon"`
	Kind    string    `json:"kind"`
	ID      string    `json:"id"`
	Project string    `json:"project"`
	Title   string    `json:"title"`
	At      time.Time `json:"at"`
}

// OperatorDestinationSaveRequest is the PUT /api/operator/destinations body:
// the place the operator just opened, which the daemon keeps as the most
// recent one and answers with the bounded list it now holds.
type OperatorDestinationSaveRequest struct {
	Daemon  string `json:"daemon"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Project string `json:"project"`
	Title   string `json:"title"`
}

// OperatorState is what GET /api/operator/state answers: everything the daemon
// keeps for this operator, so a fresh device opens with the text, the
// dismissals and the last place the person had on another device.
//
// Appearance and transcript density are absent on purpose: those are a
// device's own (GeneralPreferences' store), and syncing them would make one
// machine's screen choice follow the person onto a phone.
type OperatorState struct {
	// Daemon is the daemon whose state this is.
	Daemon       string                `json:"daemon"`
	Drafts       []OperatorDraft       `json:"drafts"`
	Dismissals   []OperatorDismissal   `json:"dismissals"`
	Destinations []OperatorDestination `json:"destinations"`
}
