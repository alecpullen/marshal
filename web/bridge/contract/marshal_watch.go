package contract

import "time"

// What Marshal is watching, asking and has done (docs/marshal-always-on).

// MarshalCommitmentStatus is where a commitment stands.
type MarshalCommitmentStatus string // "watching", "done", "dropped"

// MarshalCommitment is something Marshal watches until it is done.
type MarshalCommitment struct {
	ID        string                  `json:"id"`
	Title     string                  `json:"title"`               // at most 80 characters
	Goal      string                  `json:"goal"`                // at most 500
	WaitingOn string                  `json:"waitingOn,omitempty"` // one sentence, at most 160
	Next      string                  `json:"next,omitempty"`      // at most 160
	ItemIDs   []string                `json:"itemIds,omitempty"`   // at most 30
	Status    MarshalCommitmentStatus `json:"status"`
	Outcome   string                  `json:"outcome,omitempty"`
	CreatedAt time.Time               `json:"createdAt"`
	UpdatedAt time.Time               `json:"updatedAt"`
}

// MarshalDecisionStatus is where a decision stands.
type MarshalDecisionStatus string // "open", "answered", "superseded"

// MarshalDecisionBasis is one fact a decision rests on. When it stops being
// true, the decision lapses.
type MarshalDecisionBasis struct { // a fact the decision rests on
	ItemID string `json:"itemId"`
	State  string `json:"state"`
}

// MarshalDecisionOption is one way to answer a decision.
type MarshalDecisionOption struct {
	ID    string `json:"id"`
	Label string `json:"label"` // a verb and an object, at most 32 characters
	// Exactly one of the three. Command runs as the person who presses it.
	Command  *MarshalDecisionCommand `json:"command,omitempty"`
	OpenItem string                  `json:"openItem,omitempty"`
	Reply    string                  `json:"reply,omitempty"`
}

// MarshalDecisionCommand is a factory command an option runs as the person.
type MarshalDecisionCommand struct {
	Kind   string `json:"kind"` // approve, retry, reconcile, stop, merge_pr
	ItemID string `json:"itemId"`
	Reason string `json:"reason"`
}

// MarshalDecision is one question Marshal asks, with its recommendation.
type MarshalDecision struct {
	ID          string                  `json:"id"`
	Question    string                  `json:"question"`    // at most 120
	Why         string                  `json:"why"`         // at most 400
	Recommended string                  `json:"recommended"` // an option id
	Options     []MarshalDecisionOption `json:"options"`     // 2 or 3
	Basis       []MarshalDecisionBasis  `json:"basis"`
	Status      MarshalDecisionStatus   `json:"status"`
	Answer      string                  `json:"answer,omitempty"` // the option pressed
	Detail      string                  `json:"detail,omitempty"` // why it was superseded
	CreatedAt   time.Time               `json:"createdAt"`
	SettledAt   *time.Time              `json:"settledAt,omitempty"`
}

// MarshalAction is something Marshal did without being asked, as the bridge
// recorded it.
type MarshalAction struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Kind   string    `json:"kind"` // the factory command kind, or create_draft
	ItemID string    `json:"itemId"`
	Title  string    `json:"title"`
	Reason string    `json:"reason"`
}

// MarshalWatch is GET /api/marshal/watch.
type MarshalWatch struct {
	Commitments []MarshalCommitment `json:"commitments"`
	Decisions   []MarshalDecision   `json:"decisions"`
	Actions     []MarshalAction     `json:"actions"` // newest first, at most 50
	Watching    MarshalWatching     `json:"watching"`
}

// MarshalUpdatePrefix opens the first line of a prompt the bridge sent:
// "[marshal-update <id>]". A client draws that turn as an update, and only when
// the id is one the watch state lists.
const MarshalUpdatePrefix = "[marshal-update "

// MarshalUpdate is one turn the bridge started because something changed.
type MarshalUpdate struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Items []string  `json:"items,omitempty"`
	Cause string    `json:"cause"` // "changes", "factory_stopped"
	// Text is what Marshal wrote about it, at most 240 characters — or 241 with
	// a closing "…" when cut at a word — and one paragraph. "" while the turn
	// runs, when it failed, and for an update from before this field.
	Text string `json:"text,omitempty"`
}

// MarshalReply is the end of one turn a person's message started.
type MarshalReply struct {
	RequestID string    `json:"requestId"` // of the message
	Text      string    `json:"text"`      // at most 600 characters, plus "…" when cut
	At        time.Time `json:"at"`
}

// MarshalWatching is the state of the watch itself.
type MarshalWatching struct {
	Paused      bool            `json:"paused"`
	LastCheckAt time.Time       `json:"lastCheckAt"`
	QuietSince  *time.Time      `json:"quietSince,omitempty"`
	QuietChecks int             `json:"quietChecks"`
	Held        int             `json:"held"`    // changes waiting to be told
	Updates     []MarshalUpdate `json:"updates"` // newest 100
	// Reply is Marshal's answer to the person's newest message, nil before the
	// first.
	Reply *MarshalReply `json:"reply,omitempty"`
}

// DeltaMarshalWatch is the fleet delta that says Marshal's watch changed.
const DeltaMarshalWatch DeltaKind = "marshal_watch"

// MarshalWatchDelta says the watch changed and should be read again.
type MarshalWatchDelta struct { // says to read again; carries no rows
	Kind DeltaKind `json:"kind"`
}

// The commitment, decision and update values.
const (
	MarshalCommitmentWatching MarshalCommitmentStatus = "watching"
	MarshalCommitmentDone     MarshalCommitmentStatus = "done"
	MarshalCommitmentDropped  MarshalCommitmentStatus = "dropped"

	MarshalDecisionOpen       MarshalDecisionStatus = "open"
	MarshalDecisionAnswered   MarshalDecisionStatus = "answered"
	MarshalDecisionSuperseded MarshalDecisionStatus = "superseded"

	MarshalUpdateChanges        = "changes"
	MarshalUpdateFactoryStopped = "factory_stopped"
)

// MarshalAnswerRequest is POST /api/marshal/decisions/{id}/answer.
type MarshalAnswerRequest struct {
	OptionID string `json:"optionId"`
}

// MarshalWatchingRequest is POST /api/marshal/watching.
type MarshalWatchingRequest struct {
	Paused bool `json:"paused"`
}
