package contract

import "time"

// IssuePlanState is where an issue stands.
type IssuePlanState string

const (
	IssuePlanNone     IssuePlanState = "none"
	IssuePlanQueued   IssuePlanState = "queued"
	IssuePlanReading  IssuePlanState = "reading"
	IssuePlanAsking   IssuePlanState = "asking"
	IssuePlanReady    IssuePlanState = "ready"    // its drafts wait for the person
	IssuePlanBuilding IssuePlanState = "building" // at least one was approved
	IssuePlanDone     IssuePlanState = "done"
	IssuePlanSkipped  IssuePlanState = "skipped"
	IssuePlanStopped  IssuePlanState = "stopped" // its thread was closed
	IssuePlanFailed   IssuePlanState = "failed"
)

// The values of IssuePlanRow.SkipKind.
const (
	IssueSkipFixed   = "fixed"
	IssueSkipCovered = "covered"
	IssueSkipVague   = "vague"
	IssueSkipClosed  = "closed"
	IssueSkipDropped = "dropped" // a person dropped it
)

// IssuePlanRow is one issue and where it stands.
type IssuePlanRow struct {
	Issue RepoIssue      `json:"issue"`
	State IssuePlanState `json:"state"`
	// Line says in one sentence where it stands, or what it waits for.
	Line     string   `json:"line,omitempty"`
	SkipKind string   `json:"skipKind,omitempty"`
	ThreadID string   `json:"threadId,omitempty"`
	ItemIDs  []string `json:"itemIds,omitempty"`
	// Changed says the issue is not what was planned any more.
	Changed     bool       `json:"changed,omitempty"`
	RequestedBy *Actor     `json:"requestedBy,omitempty"`
	RequestedAt *time.Time `json:"requestedAt,omitempty"`
}

// IssuePlanModel is the model the next issue is planned with.
type IssuePlanModel struct {
	Model    string `json:"model,omitempty"` // "" is the thread model
	Thinking string `json:"thinking,omitempty"`
	// Background says it uses a spare lane of an unlimited provider.
	Background bool `json:"background,omitempty"`
	// Chosen says the project names it.
	Chosen bool `json:"chosen,omitempty"`
}

// IssuePlanList is GET /api/issue-plans?projectId=.
type IssuePlanList struct {
	ProjectID string         `json:"projectId"`
	Rows      []IssuePlanRow `json:"rows"`
	Model     IssuePlanModel `json:"model"`
	// Waiting is how many drafts from issues wait for the person, of MaxDrafts.
	Waiting   int `json:"waiting"`
	MaxDrafts int `json:"maxDrafts"`
	// Problem is why the forge's issues could not be read. Rows then holds only
	// the issues Marshal has a record of.
	Problem string `json:"problem,omitempty"`
}

// IssuePlanRequest is POST /api/issue-plans, and POST /api/issue-plans/drop.
type IssuePlanRequest struct {
	ProjectID string `json:"projectId"`
	Number    int    `json:"number"`
}
