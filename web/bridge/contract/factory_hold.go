package contract

import "time"

// FactoryHoldState is where a hold stands.
type FactoryHoldState string

const (
	// FactoryHoldTaking is a hold recorded while a step still runs. Nothing new
	// starts, and the owner must not push yet.
	FactoryHoldTaking FactoryHoldState = "taking"
	// FactoryHoldInForce is a hold whose workers are parked.
	FactoryHoldInForce FactoryHoldState = "in_force"
)

// FactoryItemHold says that one person or agent has this item. While it stands
// the factory starts nothing on the item, and only its owner may change it.
// It is named FactoryItemHold to sit beside the derived FactoryHold reason
// in factory_status.go, which is a different thing: why a step waits.
type FactoryItemHold struct {
	ID    string           `json:"id"`
	State FactoryHoldState `json:"state"`
	Owner Actor            `json:"owner"`
	// For is the person an agent's hold acts for, when that is known.
	For    string    `json:"for,omitempty"`
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
	// Until is when the owner is asked about it. Nil asks nothing.
	Until *time.Time `json:"until,omitempty"`
	// Head is the branch's commit when the hold was taken. Empty before the
	// item has a branch.
	Head string `json:"head,omitempty"`
	// PushedAt is when the branch was last seen to move under this hold.
	PushedAt *time.Time `json:"pushedAt,omitempty"`
	// PushedHead is the head last recorded in PushedAt, so one moved head is
	// journalled once rather than on every observation tick.
	PushedHead string `json:"pushedHead,omitempty"`
	// AskedAt is when the owner was asked about an end time that passed.
	AskedAt *time.Time `json:"askedAt,omitempty"`
}

// FactoryReleaseMode is what the owner says when handing an item back.
type FactoryReleaseMode string

const (
	// FactoryReleaseContinue has the factory carry on from the branch.
	FactoryReleaseContinue FactoryReleaseMode = "continue"
	// FactoryReleaseFinished has the factory check and review finished work.
	FactoryReleaseFinished FactoryReleaseMode = "finished"
)

// FactoryHoldHandover is what a hold's owner needs to work on the branch.
type FactoryHoldHandover struct {
	// Ready is false while a step still runs: the owner must not push yet.
	Ready    bool   `json:"ready"`
	Wait     string `json:"wait,omitempty"` // why it is not ready, in words
	Branch   string `json:"branch,omitempty"`
	Head     string `json:"head,omitempty"`
	Base     string `json:"base,omitempty"`
	PRNumber int    `json:"prNumber,omitempty"`
	PRURL    string `json:"prUrl,omitempty"`
	Checkout string `json:"checkout,omitempty"`
}

// FactoryHoldCommand is the argument of the hold commands.
type FactoryHoldCommand struct {
	// HoldID names the hold the caller read. Release, extend and take over
	// require it, so a hold that changed hands is never changed by mistake.
	HoldID string             `json:"holdId,omitempty"`
	Until  *time.Time         `json:"until,omitempty"`
	For    string             `json:"for,omitempty"`
	Mode   FactoryReleaseMode `json:"mode,omitempty"`
	// StopStep ends the running step now instead of waiting for it.
	StopStep bool `json:"stopStep,omitempty"`
}
