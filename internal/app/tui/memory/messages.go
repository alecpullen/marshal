package memory

import "marshal/internal/acpwire"

// ShowMsg is emitted when the user selects a memory entry in the docked
// browser. It carries the entry the browser listed, so the parent model
// formats exactly what the user picked instead of re-reading it.
type ShowMsg struct{ Entry acpwire.MemoryEntry }

// DeletedMsg is emitted after a confirmed delete gesture. Title carries the
// memory text for the receipt; Err is non-nil when persistence failed.
type DeletedMsg struct {
	Title string
	Err   error
}

// ClosedMsg is emitted when the user dismisses the browser with Esc.
type ClosedMsg struct{}

// SuggestionActionMsg is emitted after a suggestion action so the parent model
// can note the receipt. Text is the suggestion's lesson first line.
type SuggestionActionMsg struct {
	Action string
	Text   string
	Err    error
}

// PreferenceTabMsg is emitted when the browser switches to its Preferences
// mode, so the parent model can refresh the viewport.
type PreferenceTabMsg struct{}

// PreferenceActionMsg is emitted after a preference action so the parent model
// can note the receipt. Text is the committed entry's wording when one exists.
type PreferenceActionMsg struct {
	Action   string
	ID       string
	Revision int64
	Text     string
	Err      error
}
