package bridge

import (
	"net/http"
	"testing"
)

func recordCheckTestNote(t *testing.T, s *BacklogStore, requestID, title string) BacklogEntry {
	t.Helper()
	entry, err := s.Create(BacklogEntryCreate{
		RequestID: requestID, ProjectRoot: backlogTestRoot, Title: title,
		Notes: backlogNoteBody("a finding", "web/bridge/backlog_http.go:10", "nit"),
	}, BacklogSource{Kind: backlogSourceFactory})
	if err != nil {
		t.Fatalf("create note: %v", err)
	}
	return entry
}

func TestRecordCheckSurvivesReplay(t *testing.T) {
	s, dir := openBacklogStore(t)
	note := recordCheckTestNote(t, s, "note-1", "A bridge nit")
	check := BacklogCheck{
		Answer: backlogCheckAnswerStill, Reason: "The code still does it.",
		Commit: "abc123", Model: "spare/model", At: backlogTestTime,
	}
	recorded, err := s.RecordCheck(note.ID, note.Version, check, false)
	if err != nil {
		t.Fatalf("RecordCheck: %v", err)
	}
	if recorded.Check == nil || recorded.Check.Answer != check.Answer || recorded.Check.Commit != "abc123" {
		t.Fatalf("recorded check = %+v, want the answer stored", recorded.Check)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := OpenBacklogStore(dir, backlogTestClock())
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	got, err := reopened.Get(note.ID)
	if err != nil || got.Check == nil || *got.Check != check || got.Version != recorded.Version {
		t.Fatalf("after replay = %+v, %v", got, err)
	}
}

func TestRecordCheckClosesWithItsReason(t *testing.T) {
	s, _ := openBacklogStore(t)
	note := recordCheckTestNote(t, s, "note-1", "A bridge nit")
	closed, err := s.RecordCheck(note.ID, note.Version, BacklogCheck{
		Answer: backlogCheckAnswerFixed, Reason: "the guard is there now",
		Commit: "abc123", Model: "spare/model", At: backlogTestTime,
	}, true)
	if err != nil {
		t.Fatalf("RecordCheck close: %v", err)
	}
	if closed.State != backlogDropped || closed.Note != "Fixed: the guard is there now" {
		t.Fatalf("closed entry = %+v, want dropped with the reason", closed)
	}
}

func TestRecordCheckRefusesAWrittenEntry(t *testing.T) {
	s, _ := openBacklogStore(t)
	written, err := s.Create(backlogTestCreate("written-1", "My own item"), backlogTestPerson)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.RecordCheck(written.ID, written.Version, BacklogCheck{
		Answer: backlogCheckAnswerStill, Reason: "still here", Commit: "abc",
	}, false); err == nil {
		t.Fatal("RecordCheck accepted a written entry")
	}
}

func TestDroppingASuggestedNoteAgrees(t *testing.T) {
	s, _ := openBacklogStore(t)
	note := recordCheckTestNote(t, s, "note-1", "A bridge nit")
	checked, err := s.RecordCheck(note.ID, note.Version, BacklogCheck{
		Answer: backlogCheckAnswerFixed, Reason: "gone now", Commit: "abc",
	}, false)
	if err != nil {
		t.Fatalf("RecordCheck: %v", err)
	}
	reason := "done by hand"
	dropped, err := s.Update(note.ID, BacklogEntryUpdate{
		RequestID: "drop-1", ExpectedVersion: checked.Version, State: backlogDropped, Note: &reason,
	})
	if err != nil {
		t.Fatalf("drop: %v", err)
	}
	if dropped.Check == nil || dropped.Check.Judged != backlogCheckJudgedAgreed {
		t.Fatalf("check after drop = %+v, want agreed", dropped.Check)
	}
}

func TestReopeningAClosedNoteRefuses(t *testing.T) {
	s, _ := openBacklogStore(t)
	note := recordCheckTestNote(t, s, "note-1", "A bridge nit")
	closed, err := s.RecordCheck(note.ID, note.Version, BacklogCheck{
		Answer: backlogCheckAnswerFixed, Reason: "gone now", Commit: "abc",
	}, true)
	if err != nil {
		t.Fatalf("RecordCheck: %v", err)
	}
	reopened, err := s.Update(note.ID, BacklogEntryUpdate{
		RequestID: "reopen-1", ExpectedVersion: closed.Version, State: backlogOpen,
	})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.Check == nil || reopened.Check.Judged != backlogCheckJudgedRefused {
		t.Fatalf("check after reopen = %+v, want refused", reopened.Check)
	}
}

func TestKeepingANoteRefusesItsSuggestion(t *testing.T) {
	env := newBacklogHTTPEnv(t)
	note, err := env.store.Create(BacklogEntryCreate{
		RequestID: "note-1", ProjectRoot: env.root, Title: "A bridge nit",
		Notes: backlogNoteBody("a finding", "web/bridge/backlog_http.go:10", "nit"),
	}, BacklogSource{Kind: backlogSourceFactory})
	if err != nil {
		t.Fatalf("create note: %v", err)
	}
	if _, err := env.store.RecordCheck(note.ID, note.Version, BacklogCheck{
		Answer: backlogCheckAnswerFixed, Reason: "gone now", Commit: "abc",
	}, false); err != nil {
		t.Fatalf("RecordCheck: %v", err)
	}
	rec := env.do(http.MethodPost, "/api/factory/backlog/notes/keep", BacklogNotesClose{
		RequestID: "keep-1", ProjectRoot: env.root, IDs: []string{note.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("keep = %d: %s", rec.Code, rec.Body.String())
	}
	var answer BacklogNotesClosed
	decodeBody(t, rec, &answer)
	if len(answer.Closed) != 1 || answer.Closed[0] != note.ID {
		t.Fatalf("answer = %+v, want the note kept", answer)
	}
	got, err := env.store.Get(note.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.State != backlogOpen {
		t.Fatalf("state = %q, want open", got.State)
	}
	if got.Check == nil || got.Check.Judged != backlogCheckJudgedRefused {
		t.Fatalf("check = %+v, want refused", got.Check)
	}
}
