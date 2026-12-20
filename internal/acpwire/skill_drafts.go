package acpwire

// SkillTypeParams sets, changes or undoes the optional type of a
// Marshal-managed copy of a skill. Scope is the copy's store (project or
// global) and Source names the copy inside it. Type is a recognized stored
// value, or "" to remove the type.
type SkillTypeParams struct {
	SessionID string `json:"sessionId"`
	Scope     string `json:"scope"`
	Source    string `json:"source"`
	Type      string `json:"type"`
}

// SkillTypeResult is the copy's type after a set or undo, with its display
// label and whether an undo is available now.
type SkillTypeResult struct {
	Scope     string `json:"scope"`
	Source    string `json:"source"`
	Type      string `json:"type"`
	TypeLabel string `json:"typeLabel"`
	CanUndo   bool   `json:"canUndo,omitempty"`
}
