package contract

import "time"

// FactoryBrief is a draft in plain words, for the person who approves it. Every
// field may be empty.
type FactoryBrief struct {
	// Problem is what is wrong or missing now.
	Problem string `json:"problem,omitempty"`
	// Changes is what will be different, one entry each.
	Changes []string `json:"changes,omitempty"`
	// Notice is what a person using the product will see or notice.
	Notice string `json:"notice,omitempty"`
	// LeftOut is what the work does not do, one entry each.
	LeftOut []string `json:"leftOut,omitempty"`
	// Risk is the main thing that could go wrong.
	Risk      string                 `json:"risk,omitempty"`
	Decisions []FactoryBriefDecision `json:"decisions,omitempty"`
}

// The values of FactoryBriefDecision.Source.
const (
	FactoryBriefAssumed  = "assumed"  // the author chose it
	FactoryBriefAnswered = "answered" // a person chose it
)

// FactoryBriefDecision is one choice the plan rests on.
type FactoryBriefDecision struct {
	// ID is short and stays the same when the draft is rewritten.
	ID       string `json:"id"`
	Question string `json:"question"`
	Answer   string `json:"answer"`
	// Why is the reason for the answer.
	Why string `json:"why,omitempty"`
	// Options are other answers that would work, without Answer.
	Options []string `json:"options,omitempty"`
	// Source is assumed or answered. The daemon sets it; a request's own value
	// is ignored.
	Source string `json:"source,omitempty"`
	// Change is a person's new answer that the plan does not follow yet.
	Change *FactoryBriefChange `json:"change,omitempty"`
}

// FactoryBriefChange is a person's new answer to a decision.
type FactoryBriefChange struct {
	Answer string    `json:"answer"`
	By     *Actor    `json:"by,omitempty"`
	At     time.Time `json:"at"`
}

// FactoryDecisionChange is the payload of a person's `change_decision` command.
type FactoryDecisionChange struct {
	ID     string `json:"id"`
	Answer string `json:"answer"`
}
