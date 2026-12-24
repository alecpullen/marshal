package bridge

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"marshal/web/bridge/contract"
)

// Review notes are the backlog entries the factory filed from a review finding
// (docs/backlog-care/feature-spec.md B1 to B5). They live in the same store as
// the entries a person wrote, and the entry's source tells them apart: one the
// bridge filed has source kind factory. Review notes are read grouped by area
// of the code and in pages, and dropped with a reason that is kept.

// The wire shapes are contract/backlog.go's, aliased here so the store and the
// routes speak the same names the API does.
type (
	// BacklogNote is one review note with what its notes say about it.
	BacklogNote = contract.BacklogNote
	// BacklogNoteArea is one area of the code and how many open notes it has.
	BacklogNoteArea = contract.BacklogNoteArea
	// BacklogNoteFile is one file of a request grouped by file.
	BacklogNoteFile = contract.BacklogNoteFile
	// BacklogNotes is one page of matching review notes and every area's count.
	BacklogNotes = contract.BacklogNotes
	// BacklogNotesClose is a request to drop several review notes for one reason.
	BacklogNotesClose = contract.BacklogNotesClose
	// BacklogNotesClosed is what that request closed and what it skipped.
	BacklogNotesClosed = contract.BacklogNotesClosed
	// BacklogCheck is the background check's answer about a review note.
	BacklogCheck = contract.BacklogCheck
	// BacklogCheckStatus is the background check's status.
	BacklogCheckStatus = contract.BacklogCheckStatus
)

const (
	// backlogClosedNotWorth starts the reason of a note closed as not worth
	// doing. The filing pass reads it (B5), so its words are part of the
	// contract.
	backlogClosedNotWorth = "Not worth doing"
	// backlogNotesCloseLimit is how many notes one close request may name.
	backlogNotesCloseLimit = 500
	// backlogNotesDefaultLimit is the page size a request that names none gets.
	backlogNotesDefaultLimit = 50
	// backlogNotesMaxLimit is the largest page a request may ask for.
	backlogNotesMaxLimit = 200
)

// backlogIsNote reports whether the factory filed the entry from a review.
func backlogIsNote(e BacklogEntry) bool {
	return e.Source.Kind == backlogSourceFactory
}

// backlogNoteOf reads an entry's path, line and severity from its own notes.
// It reads only the lines backlogReviewNotes writes, the last of each, because
// a finding's body may contain a line that looks the same.
func backlogNoteOf(e BacklogEntry) BacklogNote {
	note := BacklogNote{Entry: factoryCopy(e)}
	var where, severity string
	for _, line := range strings.Split(e.Notes, "\n") {
		if rest, ok := strings.CutPrefix(line, "- Where: "); ok {
			where = strings.TrimSpace(rest)
		}
		if rest, ok := strings.CutPrefix(line, "- Severity: "); ok {
			severity = strings.TrimSpace(rest)
		}
	}
	path, line := where, 0
	if i := strings.LastIndex(where, ":"); i > 0 {
		if n, err := strconv.Atoi(where[i+1:]); err == nil && n > 0 {
			path, line = where[:i], n
		}
	}
	// backlogReviewNotes writes the severity, and then the severity the
	// reviewer reported when the two differ, in parentheses.
	if i := strings.Index(severity, " ("); i >= 0 {
		severity = strings.TrimSpace(severity[:i])
	}
	note.Path, note.Line, note.Severity = path, line, severity
	note.Area = backlogNoteArea(path)
	return note
}

// backlogNoteArea is the area a path belongs to: at most its first four
// directories, without the file's name. A file at the root is "(root)", and no
// path is "(no file)".
func backlogNoteArea(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return "(no file)"
	}
	parts := strings.Split(strings.ReplaceAll(path, "\\", "/"), "/")
	dirs := make([]string, 0, len(parts))
	for i, part := range parts {
		if part == "" || part == "." {
			continue
		}
		// The last segment is the file's name, which is not part of the area.
		if i == len(parts)-1 {
			break
		}
		dirs = append(dirs, part)
	}
	if len(dirs) == 0 {
		return "(root)"
	}
	if len(dirs) > 4 {
		dirs = dirs[:4]
	}
	return strings.Join(dirs, "/")
}

// backlogTitleWords splits a title into its words: folded to lower case and
// separated by anything that is not a letter or a digit.
func backlogTitleWords(title string) []string {
	return strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// backlogSameNote reports whether two notes say the same about one file: the
// paths are equal, and at least 60% of the words of both titles together are in
// each. Words are compared without case or punctuation. Titles of fewer than
// three words must be equal.
func backlogSameNote(a, b BacklogNote) bool {
	if a.Path != b.Path {
		return false
	}
	wa := backlogTitleWords(a.Entry.Title)
	wb := backlogTitleWords(b.Entry.Title)
	if len(wa) < 3 || len(wb) < 3 {
		return strings.Join(wa, " ") == strings.Join(wb, " ")
	}
	inA, inB := map[string]bool{}, map[string]bool{}
	for _, w := range wa {
		inA[w] = true
	}
	for _, w := range wb {
		inB[w] = true
	}
	union := make([]string, 0, len(inA)+len(inB))
	seen := map[string]bool{}
	for w := range inA {
		if !seen[w] {
			seen[w] = true
			union = append(union, w)
		}
	}
	for w := range inB {
		if !seen[w] {
			seen[w] = true
			union = append(union, w)
		}
	}
	if len(union) == 0 {
		return true
	}
	// Each title holds all the words it has from the union; both must hold at
	// least 60% of it.
	return len(inA)*5 >= len(union)*3 && len(inB)*5 >= len(union)*3
}

// backlogNotesQuery is one request for notes. Limit is 1 to 200, 50 when
// absent.
type backlogNotesQuery struct {
	Area     string
	Severity string
	Text     string
	State    string // open when empty; open or dropped
	After    string
	Limit    int
	Path     string // one file's notes only
	// Collapse makes notes that say the same about one file one row.
	Collapse bool
	// ByFile keeps each file's rows together.
	ByFile bool
}

// backlogSeverityRank orders the serious notes first: should-fix and blocking
// before the rest.
func backlogSeverityRank(severity string) int {
	switch severity {
	case backlogTagShouldFix, "blocking":
		return 0
	default:
		return 1
	}
}

// backlogNoteMatches reports whether one note mentions text, without case, in
// its title, its notes or its path.
func backlogNoteMatches(note BacklogNote, lowerText string) bool {
	if strings.Contains(strings.ToLower(note.Entry.Title), lowerText) {
		return true
	}
	if strings.Contains(strings.ToLower(note.Entry.Notes), lowerText) {
		return true
	}
	return strings.Contains(strings.ToLower(note.Path), lowerText)
}

// backlogNoteRows splits sorted notes into rows. Without collapse every note
// is its own row. With it, a note joins the first earlier row whose first note
// says the same about the same file.
func backlogNoteRows(notes []BacklogNote, collapse bool) [][]BacklogNote {
	rows := make([][]BacklogNote, 0, len(notes))
	byPath := map[string][]int{}
	for _, note := range notes {
		joined := false
		if collapse {
			for _, i := range byPath[note.Path] {
				if backlogSameNote(rows[i][0], note) {
					rows[i] = append(rows[i], note)
					joined = true
					break
				}
			}
		}
		if !joined {
			byPath[note.Path] = append(byPath[note.Path], len(rows))
			rows = append(rows, []BacklogNote{note})
		}
	}
	return rows
}

// backlogNotesPage builds the answer from a project's entries. It is pure.
func backlogNotesPage(entries []BacklogEntry, q backlogNotesQuery) (BacklogNotes, error) {
	state := q.State
	if state == "" {
		state = backlogOpen
	}
	if state != backlogOpen && state != backlogDropped {
		return BacklogNotes{}, fmt.Errorf("%w: state %q is not one of open, dropped", errBacklogInput, q.State)
	}
	limit := q.Limit
	if limit == 0 {
		limit = backlogNotesDefaultLimit
	}
	if limit < 1 || limit > backlogNotesMaxLimit {
		return BacklogNotes{}, fmt.Errorf("%w: limit %d is not between 1 and %d", errBacklogInput, q.Limit, backlogNotesMaxLimit)
	}

	// Areas always count the whole project's open review notes, whatever the
	// filter and the page say.
	areas := map[string]*BacklogNoteArea{}
	files := map[string]bool{}
	held := make([]BacklogNote, 0, len(entries))
	for _, e := range entries {
		if e.State == backlogDeleted || !backlogIsNote(e) {
			continue
		}
		note := backlogNoteOf(e)
		if e.State == backlogOpen {
			area := areas[note.Area]
			if area == nil {
				area = &BacklogNoteArea{Area: note.Area}
				areas[note.Area] = area
			}
			area.Open++
			if note.Severity == backlogTagShouldFix {
				area.ShouldFix++
			}
			if note.Path != "" && !files[note.Path] {
				files[note.Path] = true
				area.Files++
			}
		}
		if e.State == state {
			held = append(held, note)
		}
	}
	sort.Slice(held, func(i, j int) bool {
		if si, sj := backlogSeverityRank(held[i].Severity), backlogSeverityRank(held[j].Severity); si != sj {
			return si < sj
		}
		if !held[i].Entry.CreatedAt.Equal(held[j].Entry.CreatedAt) {
			return held[i].Entry.CreatedAt.After(held[j].Entry.CreatedAt)
		}
		return held[i].Entry.ID < held[j].Entry.ID
	})

	// A row is one note, or with Collapse every note that says the same about
	// one file, shown as the first of them. It matches when any of them does.
	rows := backlogNoteRows(held, q.Collapse)
	text := strings.ToLower(strings.TrimSpace(q.Text))
	notes := make([]BacklogNote, 0, len(rows))
	for _, row := range rows {
		first := row[0]
		if q.Area != "" && first.Area != q.Area {
			continue
		}
		if q.Path != "" && first.Path != q.Path {
			continue
		}
		if q.Severity != "" && !slices.ContainsFunc(row, func(n BacklogNote) bool { return n.Severity == q.Severity }) {
			continue
		}
		if text != "" && !slices.ContainsFunc(row, func(n BacklogNote) bool { return backlogNoteMatches(n, text) }) {
			continue
		}
		for _, other := range row[1:] {
			first.Also = append(first.Also, other.Entry.ID)
		}
		notes = append(notes, first)
	}
	fileRows := map[string]int{}
	if q.ByFile {
		// Files come in the order their first row does, so the file with the
		// most serious, newest note leads.
		order := map[string]int{}
		for _, note := range notes {
			if _, ok := order[note.Path]; !ok {
				order[note.Path] = len(order)
			}
			fileRows[note.Path]++
		}
		sort.SliceStable(notes, func(i, j int) bool { return order[notes[i].Path] < order[notes[j].Path] })
	}

	total := len(notes)
	start := 0
	if q.After != "" {
		start = -1
		for i, note := range notes {
			if note.Entry.ID == q.After {
				start = i + 1
				break
			}
		}
		if start < 0 {
			return BacklogNotes{}, fmt.Errorf("%w: after %q is not a note this request matches", errBacklogInput, q.After)
		}
	}
	end := start + limit
	if end > total {
		end = total
	}
	page := notes[start:end]

	answer := BacklogNotes{
		Areas: make([]BacklogNoteArea, 0, len(areas)),
		Notes: page,
		Total: total,
	}
	for _, area := range areas {
		answer.Areas = append(answer.Areas, *area)
	}
	sort.Slice(answer.Areas, func(i, j int) bool {
		if answer.Areas[i].Open != answer.Areas[j].Open {
			return answer.Areas[i].Open > answer.Areas[j].Open
		}
		return answer.Areas[i].Area < answer.Areas[j].Area
	})
	if end < total && len(page) > 0 {
		answer.Next = page[len(page)-1].Entry.ID
	}
	if answer.Notes == nil {
		answer.Notes = []BacklogNote{}
	}
	if q.ByFile {
		for i, note := range page {
			if i == 0 || page[i-1].Path != note.Path {
				answer.Files = append(answer.Files, BacklogNoteFile{Path: note.Path, Rows: fileRows[note.Path]})
			}
		}
	}
	return answer, nil
}

// requestedFor reports whether requestID was recorded for entry id. A close
// request derives each update's request ID from its own and the entry's id, so
// a repeat can tell a note it already dropped from one someone else did.
func (s *BacklogStore) requestedFor(requestID, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.requests[requestID]
	return ok && p.EntryID == id
}
