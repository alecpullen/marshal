package contract

import "encoding/json"

// FactoryRouteSet names the routes a bulk model change replaces. Only the
// roles named change: an absent role keeps the route the approval holds.
type FactoryRouteSet struct {
	Implementer      json.RawMessage `json:"implementer,omitempty"`
	Reviewer         json.RawMessage `json:"reviewer,omitempty"`
	FollowUpReviewer json.RawMessage `json:"followUpReviewer,omitempty"`
	// ImplementerDefault and ReviewerDefault give the role back to the default.
	// One of them beside a route for the same role is refused.
	ImplementerDefault bool `json:"implementerDefault,omitempty"`
	ReviewerDefault    bool `json:"reviewerDefault,omitempty"`
}

// FactoryRouteChangeRequest is POST /api/factory/routes's body.
//
// ProjectRoot and ItemIDs are optional filters, intersected when both are
// given. Reason is journaled and never blocks. RequestID is recorded for a
// reader, not used as a dedupe key: the operation is naturally idempotent
// because an item already on the target route is reported unchanged.
type FactoryRouteChangeRequest struct {
	RequestID   string          `json:"requestId,omitempty"`
	Routes      FactoryRouteSet `json:"routes"`
	ProjectRoot string          `json:"projectRoot,omitempty"`
	ItemIDs     []string        `json:"itemIds,omitempty"`
	Reason      string          `json:"reason,omitempty"`
}

// The outcomes one item's route change can have.
const (
	FactoryRouteChanged   = "changed"
	FactoryRouteUnchanged = "unchanged"
	FactoryRouteSkipped   = "skipped"
	FactoryRouteRefused   = "refused"
)

// FactoryRouteRoleChange names one role whose route moved, as labels a person
// reads: a role with no route reads "-".
type FactoryRouteRoleChange struct {
	Role string `json:"role"` // implementer | reviewer | followUpReviewer
	From string `json:"from"`
	To   string `json:"to"`
}

// FactoryRouteChange is one item's outcome. Roles is set for changed and
// unchanged only; error is set for refused only.
type FactoryRouteChange struct {
	ItemID   string                   `json:"itemId"`
	Outcome  string                   `json:"outcome"`
	Roles    []FactoryRouteRoleChange `json:"roles,omitempty"`
	Revision uint64                   `json:"revision,omitempty"`
	Error    string                   `json:"error,omitempty"`
}

// FactoryRouteChangeResult is the whole operation's answer: four counts and
// one entry per in-scope item.
type FactoryRouteChangeResult struct {
	Changed   int                  `json:"changed"`
	Unchanged int                  `json:"unchanged"`
	Skipped   int                  `json:"skipped"`
	Refused   int                  `json:"refused"`
	Results   []FactoryRouteChange `json:"results"`
}
