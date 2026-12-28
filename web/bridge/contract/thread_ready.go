package contract

import "time"

// ThreadReadyState is where a card stands.
type ThreadReadyState string

const (
	ThreadReadyOpen    ThreadReadyState = "open"    // waits for the person
	ThreadReadyChanged ThreadReadyState = "changed" // a document or the settings moved; it cannot be pressed
	ThreadReadyPartial ThreadReadyState = "partial" // pressed, and something is left
	ThreadReadyDone    ThreadReadyState = "done"    // pressed, and nothing is left
	ThreadReadyClosed  ThreadReadyState = "closed"  // the person kept talking, or the thread closed
)

// ThreadReadyPress is what the person chose.
type ThreadReadyPress string

const (
	ThreadPressStart  ThreadReadyPress = "start"  // create the drafts and approve them
	ThreadPressDrafts ThreadReadyPress = "drafts" // create the drafts only
)

// ThreadReadyPlan is one plan on the card, in build order.
type ThreadReadyPlan struct {
	Key        string        `json:"key"` // names it in Needs of a later plan
	DocumentID string        `json:"documentId"`
	Version    int           `json:"version"`
	SHA256     string        `json:"sha256"`
	Title      string        `json:"title"`
	ProjectID  string        `json:"projectId"`
	Config     FactoryConfig `json:"config"` // as it was resolved for the card
	// Crew is who builds and reviews this plan, worked out when the card is read.
	Crew *FactoryOverviewCrew `json:"crew,omitempty"`
	// Brief is the plan in plain words, with the decisions behind it.
	Brief *FactoryBrief `json:"brief,omitempty"`
	// Needs are the earlier plans ("key:<key>") and items it waits for.
	Needs        []string `json:"needs,omitempty"`
	NotAlongside []string `json:"notAlongside,omitempty"`
	// Missing are the names the plan uses that its target branch does not have, without the
	// ones a plan it waits for mentions.
	Missing []FactoryPlanCheckName `json:"missing,omitempty"`
	// Unchecked says the names could not be looked up.
	Unchecked bool   `json:"unchecked,omitempty"`
	ItemID    string `json:"itemId,omitempty"`
	// Started is true once the item is approved.
	Started bool `json:"started,omitempty"`
	// Problem is why the press left this plan, "" when it did not.
	Problem string `json:"problem,omitempty"`
}

// ThreadReady is a thread's one card.
type ThreadReady struct {
	ID    string           `json:"id"`
	State ThreadReadyState `json:"state"`
	Title string           `json:"title"`
	// Spec is the spec document every plan carries, nil when the thread has none.
	Spec  *ThreadDocument   `json:"spec,omitempty"`
	Plans []ThreadReadyPlan `json:"plans"`
	// Changed names the documents that moved since the card was made, and "settings".
	Changed []string `json:"changed,omitempty"`
	// Fingerprint covers everything a press acts on. A press sends it back.
	Fingerprint string           `json:"fingerprint"`
	Press       ThreadReadyPress `json:"press,omitempty"`
	PressedBy   *Actor           `json:"pressedBy,omitempty"`
	PressedAt   *time.Time       `json:"pressedAt,omitempty"`
	CreatedAt   time.Time        `json:"createdAt"`
}

// ThreadPressRequest is POST /api/threads/{id}/ready/{card}/press.
type ThreadPressRequest struct {
	Press       ThreadReadyPress `json:"press"`
	Fingerprint string           `json:"fingerprint"`
}

// ThreadCrewRequest is POST /api/threads/{id}/ready/{card}/crew: who builds and
// reviews one plan of a card that was not pressed.
type ThreadCrewRequest struct {
	// Key names the plan on the card.
	Key         string             `json:"key"`
	Fingerprint string             `json:"fingerprint"`
	Crew        FactoryCrewCommand `json:"crew"`
}
