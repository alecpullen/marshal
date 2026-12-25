package contract

import "time"

// The backlog's wire types (queue specification §6): work a project has not
// planned yet, ranked by hand, from which a working draft or a factory draft is
// started.
//
// The declarations live here so both clients are generated from one source; the
// bridge's store (web/bridge/backlog_store.go) aliases each name. An entry is
// small: a title, markdown notes, tags, links and a rank. It is not a work item
// and carries none of an item's history.

// BacklogEntry is one ranked item of work that is not yet planned.
type BacklogEntry struct {
	ID          string        `json:"id"`
	ProjectRoot string        `json:"projectRoot"`
	Title       string        `json:"title"`
	Notes       string        `json:"notes,omitempty"`
	Tags        []string      `json:"tags,omitempty"`
	Links       []BacklogLink `json:"links,omitempty"`
	Rank        string        `json:"rank"`
	// Priority is the optional tier a created work item starts at, with the
	// queue's own vocabulary and normalisation: normal stores as empty, so an
	// entry written before priorities existed keeps its bytes. It never
	// reorders the backlog, which stays ranked by hand.
	Priority string        `json:"priority,omitempty"`
	State    string        `json:"state"` // open | started | done | dropped
	Source   BacklogSource `json:"source"`
	Started  *BacklogStart `json:"started,omitempty"`
	Note     string        `json:"note,omitempty"`
	// Check is the background check's latest answer about a review note.
	Check     *BacklogCheck `json:"check,omitempty"`
	Version   uint64        `json:"version"`
	CreatedAt time.Time     `json:"createdAt"`
	UpdatedAt time.Time     `json:"updatedAt"`
}

// BacklogCheck is what the background check found about a review note.
type BacklogCheck struct {
	// Answer is fixed, outdated, duplicate, not_worth, still or unsure.
	Answer string `json:"answer"`
	Reason string `json:"reason"`
	// Of is the entry this one repeats, for duplicate.
	Of     string    `json:"of,omitempty"`
	Commit string    `json:"commit"`
	Model  string    `json:"model"`
	At     time.Time `json:"at"`
	// Judged is agreed when the note was closed on this answer by a person,
	// and refused when a person kept or reopened it. Empty is not judged.
	Judged string `json:"judged,omitempty"`
}

// BacklogLink is one reference an entry carries. A finding's reference is its
// item id, round number and finding index; a url's reference is an https URL.
type BacklogLink struct {
	Kind  string `json:"kind"` // issue | pr | item | finding | entry | url
	Ref   string `json:"ref"`
	Title string `json:"title,omitempty"`
}

// BacklogSource is who asked for an entry: the person, an MCP client by its
// id, or the bridge itself for an entry it filed from a review finding.
type BacklogSource struct {
	Kind     string `json:"kind"` // person | client | factory
	ClientID string `json:"clientId,omitempty"`
}

// BacklogStart is what a started entry became: a working draft id, a factory
// item id, or both while a converted draft is being followed.
type BacklogStart struct {
	DraftID string `json:"draftId,omitempty"`
	ItemID  string `json:"itemId,omitempty"`
}

// BacklogEntryCreate is the body that adds one entry. The project root is the
// store's identity for the entry's project; the source is the caller's, never
// the body's.
type BacklogEntryCreate struct {
	RequestID   string        `json:"requestId"`
	ProjectRoot string        `json:"projectRoot"`
	Title       string        `json:"title"`
	Notes       string        `json:"notes,omitempty"`
	Tags        []string      `json:"tags,omitempty"`
	Links       []BacklogLink `json:"links,omitempty"`
	// Priority is the optional tier a created work item starts at, from the
	// queue's vocabulary: urgent, high, normal or low. An empty or absent one
	// means normal.
	Priority string `json:"priority,omitempty"`
}

// BacklogEntryUpdate is one conditional edit: the fields that are present are
// applied, the state changes only between open and dropped, and Before or After
// names a neighbour the entry moves beside.
type BacklogEntryUpdate struct {
	RequestID       string         `json:"requestId"`
	ExpectedVersion uint64         `json:"expectedVersion"`
	Title           *string        `json:"title,omitempty"`
	Notes           *string        `json:"notes,omitempty"`
	Tags            *[]string      `json:"tags,omitempty"`
	Links           *[]BacklogLink `json:"links,omitempty"`
	// Priority sets the entry's tier, with the queue's vocabulary: normal is
	// stored as empty. A pointer because absent and set to normal are different
	// edits.
	Priority *string `json:"priority,omitempty"`
	// Note says why the entry is dropped. It is accepted only with State
	// dropped, at most 500 characters. Reopening an entry clears it.
	Note   *string `json:"note,omitempty"`
	State  string  `json:"state,omitempty"` // open | dropped
	Before string  `json:"before,omitempty"`
	After  string  `json:"after,omitempty"`
}

// BacklogNote is one review note: the entry, with what its notes say about
// where it is and how serious it was. Path and Severity are empty when the
// notes do not say.
type BacklogNote struct {
	Entry    BacklogEntry `json:"entry"`
	Area     string       `json:"area"`
	Path     string       `json:"path,omitempty"`
	Line     int          `json:"line,omitempty"`
	Severity string       `json:"severity,omitempty"` // nit | should-fix | blocking
	// Also names the other notes that say the same about the same file, when
	// the request asked for them to be collapsed into this one.
	Also []string `json:"also,omitempty"`
}

// BacklogNoteArea is one area of the code and how many open notes it has.
type BacklogNoteArea struct {
	Area      string `json:"area"`
	Open      int    `json:"open"`
	ShouldFix int    `json:"shouldFix"`
	// Files is how many files the open notes are about. A note that names no
	// file counts as none.
	Files int `json:"files,omitempty"`
}

// BacklogNoteFile is one file of a request grouped by file, and how many of
// its rows match the request across every page.
type BacklogNoteFile struct {
	Path string `json:"path,omitempty"`
	Rows int    `json:"rows"`
}

// BacklogNotes is GET /api/factory/backlog/notes: every area with an open note,
// most notes first and then by name, and one page of the notes that match the
// request. Total counts the matches on every page. Next is empty on the last.
type BacklogNotes struct {
	Areas []BacklogNoteArea `json:"areas"`
	Notes []BacklogNote     `json:"notes"`
	Total int               `json:"total"`
	Next  string            `json:"next,omitempty"`
	// Files is filled when the request groups by file: one entry for each file
	// that has a row on this page.
	Files []BacklogNoteFile `json:"files,omitempty"`
}

// BacklogNotesClose is POST /api/factory/backlog/notes/close: up to 500 open
// review notes to drop for one reason.
type BacklogNotesClose struct {
	RequestID   string   `json:"requestId"`
	ProjectRoot string   `json:"projectRoot"`
	IDs         []string `json:"ids"`
	Reason      string   `json:"reason"`
}

// BacklogNotesClosed answers it: the notes now dropped, and those left alone
// because they were not open review notes of the project.
type BacklogNotesClosed struct {
	Closed  []string `json:"closed"`
	Skipped []string `json:"skipped"`
}

// BacklogCheckStatus is GET /api/factory/backlog/check: whether the check is on
// and why it is not running, what it did in the last 24 hours, and its open
// suggestions by answer.
type BacklogCheckStatus struct {
	On        bool           `json:"on"`
	Closes    bool           `json:"closes"`
	Waiting   string         `json:"waiting,omitempty"`
	Checked   int            `json:"checked"`
	Closed    int            `json:"closed"`
	Unchecked int            `json:"unchecked"`
	Suggested map[string]int `json:"suggested"`
}
