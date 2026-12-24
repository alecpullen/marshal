package contract

import "time"

// What happened to each work item, in the bridge's words (docs/studio-transcripts
// M1 to M4, M7 and M14 to M16).

// MarshalStoryLine is one thing that happened to a story's work, in the bridge's
// words.
type MarshalStoryLine struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // one of the MarshalStory* kinds; draw an unknown one as text
	Text string    `json:"text"`
	By   string    `json:"by"` // "factory", "marshal", "person" or "agent"
}

// MarshalStory is what happened to one work item, oldest line first.
type MarshalStory struct {
	ID    string `json:"id"`    // the item's id, or the update's for a story about no item
	Title string `json:"title"` // the item's title
	// ItemID is empty for a story about the factory itself.
	ItemID    string             `json:"itemId,omitempty"`
	OpenedAt  time.Time          `json:"openedAt"`            // the first line's time
	UpdatedAt time.Time          `json:"updatedAt"`           // the last line's time
	SettledAt *time.Time         `json:"settledAt,omitempty"` // when the item closed
	Repairs   int                `json:"repairs,omitempty"`   // rounds sent back by a review, a check or a conflict
	Lines     []MarshalStoryLine `json:"lines"`
}

// MarshalStories is GET /api/marshal/stories, the newest story first.
type MarshalStories struct {
	Since   time.Time      `json:"since"`
	Stories []MarshalStory `json:"stories"`
}

// The kinds a line can be.
const (
	MarshalStoryApproved  = "approved"
	MarshalStoryStarted   = "started"
	MarshalStoryReview    = "review"
	MarshalStorySentBack  = "sent_back"
	MarshalStoryChecks    = "checks_failed"
	MarshalStoryConflict  = "conflict"
	MarshalStoryNeedsYou  = "needs_you"
	MarshalStoryAnswered  = "answered"
	MarshalStoryRetried   = "retried"
	MarshalStoryPaused    = "paused"
	MarshalStoryReady     = "ready"
	MarshalStoryMerged    = "merged"
	MarshalStoryClosed    = "closed"
	MarshalStoryMarshal   = "marshal"
	MarshalStoryScheduler = "scheduler"
	// A started plan's change, as the person answered it: approved or declined.
	MarshalStoryPlanChangeApproved = "plan_change_approved"
	MarshalStoryPlanChangeDeclined = "plan_change_declined"
)

// Who a line was by.
const (
	MarshalStoryByFactory = "factory"
	MarshalStoryByMarshal = "marshal"
	MarshalStoryByPerson  = "person"
	MarshalStoryByAgent   = "agent"
)
