package contract

import (
	"encoding/json"
	"time"
)

// FactoryCrewPick is who one role of a draft is given to. Exactly one of its
// fields is set.
type FactoryCrewPick struct {
	// Default gives the role back to the project's own defaults.
	Default bool `json:"default,omitempty"`
	// Pool names a host provider pool.
	Pool string `json:"pool,omitempty"`
	// Route is a model route or an external agent's route.
	Route json.RawMessage `json:"route,omitempty"`
}

// FactoryCrewCommand is the payload of a person's `set_crew` command. A role
// left nil stays as it is. Naming a reviewer without a follow-up reviewer gives
// them every review.
type FactoryCrewCommand struct {
	Implementer      *FactoryCrewPick `json:"implementer,omitempty"`
	Reviewer         *FactoryCrewPick `json:"reviewer,omitempty"`
	FollowUpReviewer *FactoryCrewPick `json:"followUpReviewer,omitempty"`
}

// FactoryCrewChoice records which roles of a draft a person chose, so a later
// rewrite of the draft keeps them.
type FactoryCrewChoice struct {
	Implementer bool `json:"implementer,omitempty"`
	// Reviewer covers both reviewer roles: choosing a follow-up reviewer sets
	// it, so a rewrite protects the reviewer's route too.
	Reviewer bool      `json:"reviewer,omitempty"`
	By       *Actor    `json:"by,omitempty"`
	At       time.Time `json:"at"`
}
