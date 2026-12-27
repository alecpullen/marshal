package contract

import "time"

// The kinds of FactoryOverviewNow.Kind.
const (
	FactoryOverviewNowPerson  = "person"
	FactoryOverviewNowReady   = "ready"
	FactoryOverviewNowWorking = "working"
	FactoryOverviewNowWaiting = "waiting"
	FactoryOverviewNowOver    = "over"
)

// The states of FactoryOverviewStep.State.
const (
	FactoryOverviewStepDone        = "done"
	FactoryOverviewStepDoing       = "doing"
	FactoryOverviewStepPending     = "pending"
	FactoryOverviewStepLeft        = "left"
	FactoryOverviewStepUnconfirmed = "unconfirmed"
)

// The phases of FactoryOverviewRound.Phase.
const (
	FactoryOverviewPhaseBuild  = "build"
	FactoryOverviewPhaseChecks = "checks"
	FactoryOverviewPhaseReview = "review"
	FactoryOverviewPhasePerson = "person"
)

// The states of FactoryOverviewWorker.State.
const (
	FactoryOverviewWorkerWorking  = "working"
	FactoryOverviewWorkerWaiting  = "waiting"
	FactoryOverviewWorkerFinished = "finished"
)

// FactoryItemOverview is GET /api/factory/items/{id}/overview: what a work item is for, what is
// happening now and how far it has got, in the daemon's words. It is worked out on each read.
type FactoryItemOverview struct {
	ItemID string `json:"itemId"`
	// Goal is the plan's own goal as Markdown, at most 400 characters, or empty.
	Goal    string                  `json:"goal,omitempty"`
	Now     FactoryOverviewNow      `json:"now"`
	Changed *FactoryOverviewChanged `json:"changed,omitempty"`
	// Steps is in plan order, Rounds and Workers newest first.
	Steps   []FactoryOverviewStep   `json:"steps"`
	Rounds  []FactoryOverviewRound  `json:"rounds"`
	Workers []FactoryOverviewWorker `json:"workers"`
	// Review is the item's Review part. It is absent once the item is over.
	Review *FactoryOverviewReview `json:"review,omitempty"`
}

// FactoryOverviewReview is the item's Review part. It is absent once the item is over.
type FactoryOverviewReview struct {
	SkipIfClean bool `json:"skipIfClean"`
	// Suggested says the plan asks for it.
	Suggested bool `json:"suggested,omitempty"`
	// CanChange is false once the item is ready. It has no omitempty, so a
	// ready item's false reaches the Studio instead of being read as absent.
	CanChange bool `json:"canChange"`
	// Commands is what the factory will run itself; Unrunnable is what it cannot.
	Commands   []string `json:"commands,omitempty"`
	Unrunnable []string `json:"unrunnable,omitempty"`
	// Line is what happened: skipped, or why a review runs anyway.
	Line string `json:"line,omitempty"`
}

// FactoryOverviewNow is the one thing happening now.
type FactoryOverviewNow struct {
	// Kind is person, ready, working, waiting or over.
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	// Since is when it began, or zero when the records do not say.
	Since time.Time `json:"since"`
}

// FactoryOverviewChanged is the newest report's account of the change, and its round.
type FactoryOverviewChanged struct {
	Text  string `json:"text"`
	Round int    `json:"round"`
}

// FactoryOverviewStep is one plan step.
type FactoryOverviewStep struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	// State is done, doing, pending, left or unconfirmed.
	State string `json:"state"`
	// Seconds is how long the step took, or 0 when that is not known.
	Seconds int64 `json:"seconds,omitempty"`
}

// FactoryOverviewRound is one round's time and what came of it.
type FactoryOverviewRound struct {
	Number    int       `json:"number"`
	StartedAt time.Time `json:"startedAt"`
	// EndedAt is zero while the round runs.
	EndedAt time.Time `json:"endedAt"`
	// Phase is build, checks, review or person while the round runs, else empty.
	Phase         string `json:"phase,omitempty"`
	BuildSeconds  int64  `json:"buildSeconds"`
	ChecksSeconds int64  `json:"checksSeconds"`
	ReviewSeconds int64  `json:"reviewSeconds"`
	PersonSeconds int64  `json:"personSeconds"`
	Line          string `json:"line,omitempty"`
}

// FactoryOverviewWorker is one worker's part. A worker that did several rounds is one row.
type FactoryOverviewWorker struct {
	AgentID   string `json:"agentId"`
	SessionID string `json:"sessionId,omitempty"`
	Role      string `json:"role"`
	// Round is the newest round it took part in, or 0 before its first turn.
	Round int `json:"round,omitempty"`
	// State is working, waiting or finished.
	State   string `json:"state"`
	Line    string `json:"line"`
	Seconds int64  `json:"seconds"`
}
