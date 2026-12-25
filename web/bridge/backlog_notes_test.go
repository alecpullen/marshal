package bridge

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// backlogNoteEntry builds one review note entry directly, for the pure page
// tests that do not need the journal.
func backlogNoteEntry(id, state, title, notes string, created time.Time) BacklogEntry {
	return BacklogEntry{
		ID: id, ProjectRoot: backlogTestRoot, Title: title, Notes: notes,
		Rank: "m", State: state, Source: BacklogSource{Kind: backlogSourceFactory},
		Version: 1, CreatedAt: created, UpdatedAt: created,
	}
}

// backlogNoteBody renders notes in backlogReviewNotes' shape.
func backlogNoteBody(body, where, severity string) string {
	out := ""
	if body != "" {
		out += body + "\n\n"
	}
	if where != "" {
		out += "- Where: " + where + "\n"
	}
	if severity != "" {
		out += "- Severity: " + severity + "\n"
	}
	out += "- Item: an item (item-1)\n- Round: 1, head abc123"
	return out
}

func TestBacklogNoteReadsWhereAndSeverity(t *testing.T) {
	// The body carries lines that look like the notes' own facts. Only the
	// lines backlogReviewNotes writes count, the last of each.
	entry := backlogNoteEntry("n1", backlogOpen, "A nit", backlogNoteBody(
		"The fix reads:\n- Where: the/body/path.go:99\n- Severity: blocking",
		"web/bridge/backlog_http.go:42", "nit (reported as should-fix)"), backlogTestTime)
	note := backlogNoteOf(entry)
	if note.Path != "web/bridge/backlog_http.go" || note.Line != 42 || note.Severity != "nit" {
		t.Fatalf("note = %+v, want the review's own where and severity", note)
	}
	if note.Area != "web/bridge" {
		t.Fatalf("area = %q, want web/bridge", note.Area)
	}
	if note.Entry.ID != entry.ID {
		t.Fatalf("note entry = %+v, want the entry kept", note.Entry)
	}

	// A where with no line leaves the line zero.
	noLine := backlogNoteOf(backlogNoteEntry("n2", backlogOpen, "Another", backlogNoteBody("", "docs/spec.md", "should-fix"), backlogTestTime))
	if noLine.Path != "docs/spec.md" || noLine.Line != 0 || noLine.Area != "docs" {
		t.Fatalf("note without a line = %+v", noLine)
	}

	// Notes that say no where leave the path empty and the area "(no file)".
	bare := backlogNoteOf(backlogNoteEntry("n3", backlogOpen, "Bare", "- Severity: nit", backlogTestTime))
	if bare.Path != "" || bare.Line != 0 || bare.Severity != "nit" || bare.Area != "(no file)" {
		t.Fatalf("bare note = %+v", bare)
	}
}

func TestBacklogNoteArea(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"", "(no file)"},
		{"main.go", "(root)"},
		{"docs/spec.md", "docs"},
		{"web/bridge/backlog_http.go", "web/bridge"},
		{"a/b/c/d/file.go", "a/b/c/d"},
		{"a/b/c/d/e/file.go", "a/b/c/d"},
	}
	for _, tc := range cases {
		if got := backlogNoteArea(tc.path); got != tc.want {
			t.Errorf("backlogNoteArea(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestBacklogNotesPageCountsEveryArea(t *testing.T) {
	t0 := backlogTestTime
	entries := []BacklogEntry{
		backlogNoteEntry("a1", backlogOpen, "Should fix the route", backlogNoteBody("", "web/bridge/backlog_http.go:10", "should-fix"), t0),
		backlogNoteEntry("a2", backlogOpen, "A bridge nit", backlogNoteBody("", "web/bridge/backlog_store.go:20", "nit"), t0),
		backlogNoteEntry("a3", backlogOpen, "A docs nit", backlogNoteBody("", "docs/spec.md:1", "nit"), t0),
		// A dropped note is not counted.
		backlogNoteEntry("a4", backlogDropped, "A dropped bridge note", backlogNoteBody("", "web/bridge/backlog_store.go:3", "should-fix"), t0),
		backlogNoteEntry("a5", backlogOpen, "A note with no file", "- Severity: nit", t0),
	}
	// A written entry is not a note and counts nowhere.
	written := backlogNoteEntry("w1", backlogOpen, "A written entry", "notes", t0)
	written.Source = BacklogSource{Kind: backlogSourcePerson}
	entries = append(entries, written)

	page, err := backlogNotesPage(entries, backlogNotesQuery{Area: "docs"})
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if page.Total != 1 || len(page.Notes) != 1 || page.Notes[0].Area != "docs" {
		t.Fatalf("filtered page = %+v, want only the docs note", page)
	}
	// The areas count the whole project's open notes, whatever the filter.
	want := []BacklogNoteArea{
		{Area: "web/bridge", Open: 2, ShouldFix: 1, Files: 2},
		{Area: "(no file)", Open: 1, ShouldFix: 0},
		{Area: "docs", Open: 1, ShouldFix: 0, Files: 1},
	}
	if len(page.Areas) != len(want) {
		t.Fatalf("areas = %+v, want %+v", page.Areas, want)
	}
	for i := range want {
		if page.Areas[i] != want[i] {
			t.Fatalf("areas = %+v, want %+v", page.Areas, want)
		}
	}
}

func TestBacklogNotesPageOrdersSeriousFirst(t *testing.T) {
	base := backlogTestTime
	entries := []BacklogEntry{
		backlogNoteEntry("n-old-nit", backlogOpen, "Old nit", backlogNoteBody("", "a/b.go", "nit"), base),
		backlogNoteEntry("n-new-block", backlogOpen, "New blocking", backlogNoteBody("", "a/b.go", "blocking"), base.Add(2*time.Hour)),
		backlogNoteEntry("n-old-fix", backlogOpen, "Old should-fix", backlogNoteBody("", "a/b.go", "should-fix"), base.Add(time.Hour)),
		backlogNoteEntry("n-new-nit", backlogOpen, "New nit", backlogNoteBody("", "a/b.go", "nit"), base.Add(3*time.Hour)),
		backlogNoteEntry("n-tie-b", backlogOpen, "Tie B", backlogNoteBody("", "a/b.go", "nit"), base.Add(4*time.Hour)),
		backlogNoteEntry("n-tie-a", backlogOpen, "Tie A", backlogNoteBody("", "a/b.go", "nit"), base.Add(4*time.Hour)),
	}
	page, err := backlogNotesPage(entries, backlogNotesQuery{})
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	var ids []string
	for _, note := range page.Notes {
		ids = append(ids, note.Entry.ID)
	}
	// Serious first and newest first, then by id.
	want := []string{"n-new-block", "n-old-fix", "n-tie-a", "n-tie-b", "n-new-nit", "n-old-nit"}
	if len(ids) != len(want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("order = %v, want %v", ids, want)
		}
	}
}

func TestBacklogNotesPagesJoinUp(t *testing.T) {
	entries := make([]BacklogEntry, 0, 5)
	for i := 0; i < 5; i++ {
		id := string(rune('a' + i))
		entries = append(entries, backlogNoteEntry(id, backlogOpen, "Note "+id,
			backlogNoteBody("", "pkg/file.go:1", "nit"), backlogTestTime.Add(time.Duration(i)*time.Hour)))
	}
	var seen []string
	after := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not finish")
		}
		page, err := backlogNotesPage(entries, backlogNotesQuery{After: after, Limit: 2})
		if err != nil {
			t.Fatalf("page: %v", err)
		}
		if page.Total != 5 {
			t.Fatalf("total = %d, want 5 on every page", page.Total)
		}
		for _, note := range page.Notes {
			seen = append(seen, note.Entry.ID)
		}
		if page.Next == "" {
			if len(page.Notes) == 0 {
				t.Fatal("last page was empty")
			}
			break
		}
		after = page.Next
	}
	want := []string{"e", "d", "c", "b", "a"}
	if len(seen) != len(want) {
		t.Fatalf("joined pages = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("joined pages = %v, want %v", seen, want)
		}
	}

	// An after id that no longer matches is refused as invalid input.
	if _, err := backlogNotesPage(entries, backlogNotesQuery{After: "gone"}); !errors.Is(err, errBacklogInput) {
		t.Fatalf("unknown after = %v, want invalid input", err)
	}
	if _, err := backlogNotesPage(entries, backlogNotesQuery{Limit: backlogNotesMaxLimit + 1}); !errors.Is(err, errBacklogInput) {
		t.Fatalf("limit over the maximum = %v, want invalid input", err)
	}
}

func TestBacklogNotesPageSearches(t *testing.T) {
	entries := []BacklogEntry{
		backlogNoteEntry("title", backlogOpen, "Fix the Widget", backlogNoteBody("", "pkg/one.go:1", "nit"), backlogTestTime),
		backlogNoteEntry("body", backlogOpen, "Something else", backlogNoteBody("the widget appears again", "pkg/one.go:2", "nit"), backlogTestTime),
		backlogNoteEntry("path", backlogOpen, "Third", backlogNoteBody("", "web/bridge/widget.go:3", "nit"), backlogTestTime),
		backlogNoteEntry("dropped", backlogDropped, "Widget dropped", backlogNoteBody("", "pkg/one.go:4", "nit"), backlogTestTime),
	}
	page, err := backlogNotesPage(entries, backlogNotesQuery{Text: "WIDGET"})
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("search total = %d, want 3 open matches", page.Total)
	}
	for _, note := range page.Notes {
		if note.Entry.ID == "dropped" {
			t.Fatalf("default state listed a dropped note: %+v", page.Notes)
		}
	}

	// A dropped note is listed only when asked for by state.
	droppedPage, err := backlogNotesPage(entries, backlogNotesQuery{State: backlogDropped, Text: "widget"})
	if err != nil {
		t.Fatalf("dropped page: %v", err)
	}
	if droppedPage.Total != 1 || droppedPage.Notes[0].Entry.ID != "dropped" {
		t.Fatalf("dropped page = %+v", droppedPage)
	}

	// A state outside open and dropped is refused.
	if _, err := backlogNotesPage(entries, backlogNotesQuery{State: backlogStarted}); !errors.Is(err, errBacklogInput) {
		t.Fatalf("started state = %v, want invalid input", err)
	}
}

func TestBacklogNotesPageLeavesOutWrittenEntries(t *testing.T) {
	written := backlogNoteEntry("w1", backlogOpen, "Written by a person", "- Where: pkg/file.go:1\n- Severity: should-fix", backlogTestTime)
	written.Source = BacklogSource{Kind: backlogSourcePerson}
	deleted := backlogNoteEntry("d1", backlogDeleted, "Deleted note", backlogNoteBody("", "pkg/file.go:1", "nit"), backlogTestTime)
	note := backlogNoteEntry("n1", backlogOpen, "A note", backlogNoteBody("", "pkg/file.go:1", "nit"), backlogTestTime)

	page, err := backlogNotesPage([]BacklogEntry{written, deleted, note}, backlogNotesQuery{})
	if err != nil {
		t.Fatalf("page: %v", err)
	}
	if page.Total != 1 || len(page.Notes) != 1 || page.Notes[0].Entry.ID != "n1" {
		t.Fatalf("page = %+v, want only the review note", page)
	}
	if len(page.Areas) != 1 || page.Areas[0].Area != "pkg" || page.Areas[0].Open != 1 || page.Areas[0].ShouldFix != 0 {
		t.Fatalf("areas = %+v, want only the review note counted", page.Areas)
	}
}

// sameNotes is three notes saying the same about one file, one saying
// something else there, and one in another file.
func sameNotes() []BacklogEntry {
	at := func(n int) time.Time { return backlogTestTime.Add(time.Duration(n) * time.Minute) }
	nit := func(id, title, where string, n int) BacklogEntry {
		return backlogNoteEntry(id, backlogOpen, title, backlogNoteBody("", where, "nit"), at(n))
	}
	return []BacklogEntry{
		nit("a1", "The timeout is hard coded", "web/bridge/attach.go:5", 5),
		nit("b1", "Name the constant", "web/bridge/watch.go:1", 4),
		nit("a2", "The timeout is hard coded here", "web/bridge/attach.go:52", 3),
		nit("a3", "Timeout is hard coded", "web/bridge/attach.go:9", 2),
		nit("a4", "A dial has no deadline at all", "web/bridge/attach.go:80", 1),
	}
}

func TestBacklogNotesPageCollapsesWhatSaysTheSame(t *testing.T) {
	page, err := backlogNotesPage(sameNotes(), backlogNotesQuery{Collapse: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, note := range page.Notes {
		got = append(got, note.Entry.ID+":"+strings.Join(note.Also, "+"))
	}
	if want := []string{"a1:a2+a3", "b1:", "a4:"}; !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	if page.Total != 3 {
		t.Fatalf("total = %d, want the rows", page.Total)
	}
	// The area still counts every note, and each file once.
	if len(page.Areas) != 1 || page.Areas[0].Open != 5 || page.Areas[0].Files != 2 {
		t.Fatalf("areas = %+v", page.Areas)
	}
	// A search that only a collapsed note matches keeps the whole row.
	found, err := backlogNotesPage(sameNotes(), backlogNotesQuery{Collapse: true, Text: "coded here"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Notes) != 1 || found.Notes[0].Entry.ID != "a1" || len(found.Notes[0].Also) != 2 {
		t.Fatalf("search = %+v", found.Notes)
	}
	// Without collapse every note is a row, as before.
	plain, err := backlogNotesPage(sameNotes(), backlogNotesQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if plain.Total != 5 || plain.Notes[0].Also != nil || plain.Files != nil {
		t.Fatalf("plain = %+v", plain)
	}
}

func TestBacklogNotesPageGroupsByFile(t *testing.T) {
	q := backlogNotesQuery{Collapse: true, ByFile: true, Limit: 2}
	first, err := backlogNotesPage(sameNotes(), q)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(page BacklogNotes) (out []string) {
		for _, note := range page.Notes {
			out = append(out, note.Entry.ID)
		}
		return out
	}
	if got := ids(first); !slices.Equal(got, []string{"a1", "a4"}) {
		t.Fatalf("first page = %v, want attach.go together", got)
	}
	if !slices.Equal(first.Files, []BacklogNoteFile{{Path: "web/bridge/attach.go", Rows: 2}}) {
		t.Fatalf("files = %+v", first.Files)
	}
	q.After = first.Next
	second, err := backlogNotesPage(sameNotes(), q)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(second); !slices.Equal(got, []string{"b1"}) || second.Next != "" {
		t.Fatalf("second page = %v next %q", got, second.Next)
	}
	only, err := backlogNotesPage(sameNotes(), backlogNotesQuery{Path: "web/bridge/watch.go"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(only); !slices.Equal(got, []string{"b1"}) {
		t.Fatalf("one file = %v", got)
	}
}
