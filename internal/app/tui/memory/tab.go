package memory

import (
	"strings"

	"marshal/internal/acpwire"
	"marshal/internal/app/tui/chrome"
	"marshal/internal/app/tui/theme"
)

// PreferenceSource is what the browser's Preferences mode calls on the session
// seam. A nil List means the mode is unavailable.
type PreferenceSource struct {
	List    func() (acpwire.PreferencesResult, error)
	Create  func(text string) (acpwire.PreferenceMutationResult, error)
	Edit    func(id string, revision int64, text string) (acpwire.PreferenceMutationResult, error)
	Approve func(id string, revision int64, text string) (acpwire.PreferenceMutationResult, error)
	Dismiss func(id string, revision int64) (acpwire.PreferenceMutationResult, error)
	Forget  func(id string, revision int64) (acpwire.PreferenceMutationResult, error)
	Convert func(suggestionID int64) (acpwire.PreferenceMutationResult, error)
}

// Phase groups a record for the browser: pending proposals, active
// preferences, and resolved history.
func Phase(m acpwire.PreferenceEntry) string {
	switch m.State {
	case "pending":
		return "pending"
	case "active":
		return "active"
	}
	return "resolved"
}

// EntryLine renders one preference row inside width columns through
// chrome.Row, as the memory rows are. A pending entry shows its state, its
// tentative label, its editable wording, its rationale and cited turns; a
// manual entry shows its wording and "author: you" with no evidence line; a
// forgotten tombstone shows "forgotten · no wording kept" with no rationale
// or citations.
func EntryLine(e acpwire.PreferenceEntry, width int) string {
	return preferenceRow(e, chrome.BlankMarker, width)
}

func preferenceRow(e acpwire.PreferenceEntry, marker string, width int) string {
	if e.State == "forgotten" || strings.TrimSpace(e.Text) == "" && e.State == "forgotten" {
		return chrome.Row(marker, "forgotten · no wording kept", "", "", width)
	}
	title := memoryTitle(e.Text)
	detail := e.State
	if e.State == "pending" {
		detail += " · tentative"
	}
	if e.Origin == "manual" {
		detail += " · author: you"
	}
	rows := []string{chrome.Row(marker, title, detail, "", width)}
	if e.Origin != "manual" {
		if rationale := strings.TrimSpace(e.Rationale); rationale != "" {
			rows = append(rows, theme.MutedStyle().Render(rationale))
		}
		var cited []string
		for _, src := range e.Sources {
			for _, c := range src.Citations {
				cited = append(cited, strings.TrimSpace(c.Turn))
			}
		}
		if len(cited) > 0 {
			rows = append(rows, theme.MutedStyle().Render("cited: "+strings.Join(cited, ", ")))
		}
	}
	return strings.Join(rows, "\n")
}
