package bridge

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func checkTestNote(id, title, severity string, line int) BacklogNote {
	entry := backlogNoteEntry(id, backlogOpen, title, backlogNoteBody("a finding", fmt.Sprintf("web/bridge/backlog_http.go:%d", line), severity), backlogTestTime)
	return backlogNoteOf(entry)
}

func TestBacklogCheckNextPutsSeriousNotesFirst(t *testing.T) {
	notes := []BacklogNote{
		checkTestNote("n1", "Nit one", "nit", 10),
		checkTestNote("n2", "A should fix", "should-fix", 20),
		checkTestNote("n3", "Nit two", "nit", 30),
		checkTestNote("n4", "Nit three", "nit", 40),
		BacklogNote{Path: "other.go", Severity: "should-fix", Entry: backlogNoteEntry("o1", backlogOpen, "Other", "", backlogTestTime)},
	}
	batch, ok := backlogCheckNext(notes, func(string, string) bool { return false }, backlogTestTime)
	if !ok {
		t.Fatal("backlogCheckNext found nothing")
	}
	if batch.Path != "web/bridge/backlog_http.go" {
		t.Fatalf("path = %q, want the file with most notes", batch.Path)
	}
	if len(batch.Notes) != 4 {
		t.Fatalf("notes = %d, want 4", len(batch.Notes))
	}
	if batch.Notes[0].Entry.ID != "n2" {
		t.Fatalf("first note = %q, want the should-fix note", batch.Notes[0].Entry.ID)
	}
}

func TestBacklogCheckNextWaitsForAChange(t *testing.T) {
	entry := backlogNoteEntry("n1", backlogOpen, "Nit", backlogNoteBody("", "web/bridge/a.go:1", "nit"), backlogTestTime)
	entry.Check = &BacklogCheck{Answer: backlogCheckAnswerStill, Commit: "abc", At: backlogTestTime}
	note := backlogNoteOf(entry)
	now := backlogTestTime.Add(15 * 24 * time.Hour)

	var gotPath, gotCommit string
	changed := func(path, commit string) bool { gotPath, gotCommit = path, commit; return true }

	// Not 14 days yet.
	if _, ok := backlogCheckNext([]BacklogNote{note}, changed, backlogTestTime.Add(10*24*time.Hour)); ok {
		t.Fatal("rechecked before 14 days passed")
	}
	// The file has not changed.
	if _, ok := backlogCheckNext([]BacklogNote{note}, func(string, string) bool { return false }, now); ok {
		t.Fatal("rechecked a file that did not change")
	}
	// Old enough and changed.
	if _, ok := backlogCheckNext([]BacklogNote{note}, changed, now); !ok {
		t.Fatal("did not recheck a changed file after 14 days")
	}
	if gotPath != "web/bridge/a.go" || gotCommit != "abc" {
		t.Fatalf("changedSince(%q, %q)", gotPath, gotCommit)
	}
}

func TestBacklogCheckNextSkipsARefusedSuggestion(t *testing.T) {
	entry := backlogNoteEntry("n1", backlogOpen, "Nit", backlogNoteBody("", "web/bridge/a.go:1", "nit"), backlogTestTime)
	entry.Check = &BacklogCheck{Answer: backlogCheckAnswerFixed, Judged: backlogCheckJudgedRefused, At: backlogTestTime}
	if _, ok := backlogCheckNext([]BacklogNote{backlogNoteOf(entry)}, nil, backlogTestTime); ok {
		t.Fatal("a refused suggestion was made again")
	}
}

func TestBacklogCheckExcerptOfALargeFile(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 5000; i++ {
		if i == 3000 {
			fmt.Fprintf(&b, "line %d has the specialName marker\n", i)
			continue
		}
		fmt.Fprintf(&b, "line %d of padding text with enough words to grow the file\n", i)
	}
	file := b.String()
	if len(file) <= backlogCheckExcerptLimit {
		t.Fatalf("test file is only %d bytes", len(file))
	}
	note := BacklogNote{Path: "big.go", Line: 1500, Entry: backlogNoteEntry("n1", backlogOpen, "About `specialName`", "", backlogTestTime)}
	excerpt := backlogCheckExcerpt(file, []BacklogNote{note})
	if len(excerpt) > backlogCheckExcerptLimit {
		t.Fatalf("excerpt is %d bytes, want at most %d", len(excerpt), backlogCheckExcerptLimit)
	}
	for _, want := range []string{"1: line 1 ", "1500: line 1500 ", "3000: line 3000 has the specialName marker"} {
		if !strings.Contains(excerpt, want) {
			t.Fatalf("excerpt is missing %q", want)
		}
	}
	if strings.Contains(excerpt, "\n2500: line 2500 ") {
		t.Fatal("excerpt included a line far from the note")
	}
}

func TestBacklogCheckAnswerNeedsARealQuote(t *testing.T) {
	batch := backlogCheckBatch{Path: "a.go", Notes: []BacklogNote{checkTestNote("n1", "Nit", "nit", 1)}}
	file := "func main() {\n    value := compute()\n}\n"

	got, err := backlogCheckAnswers(`{"answers":[{"id":"n1","answer":"fixed","quote":"computed()","reason":"r"}]}`, file, batch)
	if err != nil {
		t.Fatalf("answers: %v", err)
	}
	if got["n1"].Answer != backlogCheckAnswerUnsure {
		t.Fatalf("short quote answer = %q, want unsure", got["n1"].Answer)
	}

	got, err = backlogCheckAnswers(`{"answers":[{"id":"n1","answer":"fixed","quote":"value := compute()","reason":"r"}]}`, file, batch)
	if err != nil {
		t.Fatalf("answers: %v", err)
	}
	if got["n1"].Answer != backlogCheckAnswerFixed {
		t.Fatalf("real quote answer = %q, want fixed", got["n1"].Answer)
	}

	// Runs of spaces are folded.
	got, err = backlogCheckAnswers(`{"answers":[{"id":"n1","answer":"outdated","quote":"value   :=    compute()","reason":"r"}]}`, file, batch)
	if err != nil {
		t.Fatalf("answers: %v", err)
	}
	if got["n1"].Answer != backlogCheckAnswerOutdated {
		t.Fatalf("folded quote answer = %q, want outdated", got["n1"].Answer)
	}

	got, err = backlogCheckAnswers(`{"answers":[{"id":"n1","answer":"fixed","quote":"no such line here","reason":"r"}]}`, file, batch)
	if err != nil {
		t.Fatalf("answers: %v", err)
	}
	if got["n1"].Answer != backlogCheckAnswerUnsure {
		t.Fatalf("missing quote answer = %q, want unsure", got["n1"].Answer)
	}
}

func TestBacklogCheckAnswerForAMissingNoteIsUnsure(t *testing.T) {
	batch := backlogCheckBatch{Path: "a.go", Notes: []BacklogNote{
		checkTestNote("n1", "One", "nit", 1),
		checkTestNote("n2", "Two", "nit", 2),
	}}
	got, err := backlogCheckAnswers(`{"answers":[{"id":"n1","answer":"still","reason":"yes"}]}`, "file", batch)
	if err != nil {
		t.Fatalf("answers: %v", err)
	}
	if got["n1"].Answer != backlogCheckAnswerStill {
		t.Fatalf("n1 = %q, want still", got["n1"].Answer)
	}
	if got["n2"].Answer != backlogCheckAnswerUnsure {
		t.Fatalf("missing note = %q, want unsure", got["n2"].Answer)
	}
}

func TestBacklogCheckRefusesAReplyThatIsNotJSON(t *testing.T) {
	batch := backlogCheckBatch{Path: "a.go", Notes: []BacklogNote{checkTestNote("n1", "One", "nit", 1)}}
	for _, reply := range []string{"not json at all", `{"other":[]}`, `{"answers":"no"}`} {
		if _, err := backlogCheckAnswers(reply, "file", batch); err == nil {
			t.Fatalf("reply %q was accepted", reply)
		}
	}
}

func TestBacklogCheckNeverDismissesShouldFix(t *testing.T) {
	batch := backlogCheckBatch{Path: "a.go", Notes: []BacklogNote{
		checkTestNote("n1", "Serious", "should-fix", 1),
		checkTestNote("n2", "Nit", "nit", 2),
	}}
	reply := `{"answers":[{"id":"n1","answer":"not_worth","reason":"r"},{"id":"n2","answer":"not_worth","reason":"r"}]}`
	got, err := backlogCheckAnswers(reply, "file", batch)
	if err != nil {
		t.Fatalf("answers: %v", err)
	}
	if got["n1"].Answer != backlogCheckAnswerUnsure {
		t.Fatalf("should-fix not_worth = %q, want unsure", got["n1"].Answer)
	}
	if got["n2"].Answer != backlogCheckAnswerNotWorth {
		t.Fatalf("nit not_worth = %q, want not_worth", got["n2"].Answer)
	}
}

func TestBacklogCheckTrust(t *testing.T) {
	mk := func(n, refused int, start time.Time) []BacklogEntry {
		out := make([]BacklogEntry, n)
		for i := range out {
			judged := backlogCheckJudgedAgreed
			if i >= n-refused {
				judged = backlogCheckJudgedRefused
			}
			out[i] = BacklogEntry{ID: fmt.Sprintf("e%d", i), Check: &BacklogCheck{
				Answer: backlogCheckAnswerFixed, Judged: judged, At: start.Add(time.Duration(i) * time.Minute),
			}}
		}
		return out
	}
	base := backlogTestTime
	cases := []struct {
		name    string
		entries []BacklogEntry
		want    bool
	}{
		{"fewer than 20", mk(19, 0, base), false},
		{"20 all agreed", mk(20, 0, base), true},
		{"20 with 5 refused", mk(20, 5, base), true},
		{"20 with 6 refused", mk(20, 6, base), false},
		{"last 20 only count", append(mk(5, 5, base), mk(20, 0, base.Add(time.Hour))...), true},
	}
	for _, tc := range cases {
		if got := backlogCheckTrusted(tc.entries); got != tc.want {
			t.Errorf("%s: backlogCheckTrusted = %v, want %v", tc.name, got, tc.want)
		}
	}
}
