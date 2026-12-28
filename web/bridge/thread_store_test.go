package bridge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func newThreadStoreFixture(t *testing.T) (*threadStore, string, func() time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	dir := t.TempDir()
	store, err := openThreadStore(dir, clock)
	if err != nil {
		t.Fatalf("openThreadStore: %v", err)
	}
	return store, dir, clock
}

func TestThreadStoreCreateIsRepeatable(t *testing.T) {
	store, dir, now := newThreadStoreFixture(t)
	req := contract.ThreadCreateRequest{
		ProjectID: "project-a",
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "Make the tests pass"},
	}
	rec, created, err := store.Create(req, &contract.Actor{Kind: contract.ActorOwner})
	if err != nil || !created {
		t.Fatalf("Create = (%+v, %v, %v), want created", rec, created, err)
	}
	if rec.ID == "" || rec.Title != "Make the tests pass" {
		t.Fatalf("record = %+v", rec)
	}
	again, created, err := store.Create(req, nil)
	if err != nil || created {
		t.Fatalf("repeat Create = (%+v, %v, %v), want replay", again, created, err)
	}
	if again.ID != rec.ID {
		t.Fatalf("repeat made thread %q, want %q", again.ID, rec.ID)
	}
	changed := req
	changed.Message.Text = "Something else"
	if _, _, err := store.Create(changed, nil); !errors.Is(err, errThreadConflict) {
		t.Fatalf("same request id with other text = %v, want errThreadConflict", err)
	}

	reopened, err := openThreadStore(dir, now)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if got := reopened.List(); len(got) != 1 || got[0].ID != rec.ID {
		t.Fatalf("reopened threads = %+v, want one %q", got, rec.ID)
	}
	again, created, err = reopened.Create(req, nil)
	if err != nil || created || again.ID != rec.ID {
		t.Fatalf("reopen repeat Create = (%+v, %v, %v), want replay of %q", again, created, err, rec.ID)
	}
	if _, _, err := reopened.Create(changed, nil); !errors.Is(err, errThreadConflict) {
		t.Fatalf("reopen conflict = %v, want errThreadConflict", err)
	}
}

func TestThreadStoreHoldsTheFirstMessage(t *testing.T) {
	store, dir, now := newThreadStoreFixture(t)
	req := contract.ThreadCreateRequest{
		Message: contract.PromptRequest{
			RequestID: "req-1",
			Text:      "Look at these files",
			Links:     []contract.PromptLink{{Path: "internal/app/main.go"}},
			Attachments: []contract.PromptFile{
				{Name: "notes.txt", Text: "some notes"},
			},
		},
	}
	rec, _, err := store.Create(req, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	reopened, err := openThreadStore(dir, now)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	msg, ok, err := reopened.Pending(rec.ID)
	if err != nil || !ok {
		t.Fatalf("Pending = (%+v, %v, %v), want the first message", msg, ok, err)
	}
	if msg.RequestID != "req-1" || msg.Text != "Look at these files" {
		t.Fatalf("pending message = %+v", msg)
	}
	if len(msg.Links) != 1 || msg.Links[0].Path != "internal/app/main.go" {
		t.Fatalf("pending links = %+v", msg.Links)
	}
	if len(msg.Attachments) != 1 || msg.Attachments[0].Name != "notes.txt" || msg.Attachments[0].Text != "some notes" {
		t.Fatalf("pending attachments = %+v", msg.Attachments)
	}
}

func TestThreadStoreTakesOneWaitingMessage(t *testing.T) {
	store, _, _ := newThreadStoreFixture(t)
	rec, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-1", Text: "first"},
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.PutPending(rec.ID, contract.PromptRequest{RequestID: "req-1", Text: "first"}); err != nil {
		t.Fatalf("same request id again = %v, want no error", err)
	}
	if err := store.PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); !errors.Is(err, errThreadBusy) {
		t.Fatalf("another request id while one waits = %v, want errThreadBusy", err)
	}
	if err := store.ClearPending(rec.ID, "req-1"); err != nil {
		t.Fatalf("ClearPending: %v", err)
	}
	if err := store.PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending after clear = %v", err)
	}
	if err := store.PutPending(rec.ID, contract.PromptRequest{RequestID: "req-3", Text: "third"}); !errors.Is(err, errThreadBusy) {
		t.Fatalf("second waiting message = %v, want errThreadBusy", err)
	}
}

func TestThreadStoreRejectsAChangedWaitingMessage(t *testing.T) {
	store, _, _ := newThreadStoreFixture(t)
	rec, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-1", Text: "first"},
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.PutPending(rec.ID, contract.PromptRequest{RequestID: "req-1", Text: "edited"}); !errors.Is(err, errThreadConflict) {
		t.Fatalf("same request id with another text = %v, want errThreadConflict", err)
	}
	msg, ok, err := store.Pending(rec.ID)
	if err != nil || !ok || msg.Text != "first" {
		t.Fatalf("pending after the conflict = (%+v, %v, %v), want the original message", msg, ok, err)
	}
}

func TestThreadStoreDropsOnlyItsOwnMessage(t *testing.T) {
	store, _, _ := newThreadStoreFixture(t)
	rec, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-1", Text: "the first message"},
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.DropPending(rec.ID, "someone-else"); err != nil {
		t.Fatalf("DropPending with another id: %v", err)
	}
	if msg, ok, err := store.Pending(rec.ID); err != nil || !ok || msg.RequestID != "req-1" {
		t.Fatalf("pending after foreign drop = (%+v, %v, %v), want it still waiting", msg, ok, err)
	}
	if err := store.DropPending(rec.ID, "req-1"); err != nil {
		t.Fatalf("DropPending: %v", err)
	}
	if _, ok, err := store.Pending(rec.ID); err != nil || ok {
		t.Fatalf("pending after its own drop = (%v, %v), want none", ok, err)
	}
	recent, err := store.Recent(rec.ID)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(recent) != 0 {
		t.Fatalf("recent after drop = %+v, want none", recent)
	}
	if err := store.DropPending(rec.ID, "req-1"); err != nil {
		t.Fatalf("DropPending with no waiting message: %v", err)
	}
}

// TestThreadStoreResolvesADeliveredPending pins that a proven delivery removes
// the waiting message, records its text once even across a repeat, and ignores
// a foreign request ID.
func TestThreadStoreResolvesADeliveredPending(t *testing.T) {
	store, _, _ := newThreadStoreFixture(t)
	rec, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-1", Text: "the first message"},
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.ResolveDeliveredPending(rec.ID, "someone-else"); err != nil {
		t.Fatalf("ResolveDeliveredPending with another id: %v", err)
	}
	if msg, ok, err := store.Pending(rec.ID); err != nil || !ok || msg.RequestID != "req-1" {
		t.Fatalf("pending after foreign resolve = (%+v, %v, %v), want it still waiting", msg, ok, err)
	}
	if recent, err := store.Recent(rec.ID); err != nil || len(recent) != 0 {
		t.Fatalf("recent after foreign resolve = (%+v, %v), want none", recent, err)
	}
	if err := store.ResolveDeliveredPending(rec.ID, "req-1"); err != nil {
		t.Fatalf("ResolveDeliveredPending: %v", err)
	}
	if _, ok, err := store.Pending(rec.ID); err != nil || ok {
		t.Fatalf("pending after resolve = (%v, %v), want none", ok, err)
	}
	recent, err := store.Recent(rec.ID)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(recent) != 1 || recent[0] != "the first message" {
		t.Fatalf("recent after resolve = %+v, want the message once", recent)
	}
	// A retry that put the same message back resolves without a second entry.
	if err := store.PutPending(rec.ID, contract.PromptRequest{RequestID: "req-1", Text: "the first message"}); err != nil {
		t.Fatalf("PutPending again: %v", err)
	}
	if err := store.ResolveDeliveredPending(rec.ID, "req-1"); err != nil {
		t.Fatalf("ResolveDeliveredPending again: %v", err)
	}
	if recent, err := store.Recent(rec.ID); err != nil || len(recent) != 1 {
		t.Fatalf("recent after repeat resolve = (%+v, %v), want one entry", recent, err)
	}
}

func TestThreadStoreClearsOnlyItsOwnMessage(t *testing.T) {
	store, _, _ := newThreadStoreFixture(t)
	rec, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-1", Text: "the first message"},
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.ClearPending(rec.ID, "someone-else"); err != nil {
		t.Fatalf("ClearPending with another id: %v", err)
	}
	if msg, ok, err := store.Pending(rec.ID); err != nil || !ok || msg.RequestID != "req-1" {
		t.Fatalf("pending after foreign clear = (%+v, %v, %v), want it still waiting", msg, ok, err)
	}
	if err := store.ClearPending(rec.ID, "req-1"); err != nil {
		t.Fatalf("ClearPending: %v", err)
	}
	if _, ok, err := store.Pending(rec.ID); err != nil || ok {
		t.Fatalf("pending after its own clear = (%v, %v), want none", ok, err)
	}
	recent, err := store.Recent(rec.ID)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(recent) != 1 || recent[len(recent)-1] != "the first message" {
		t.Fatalf("recent = %+v, want the cleared text", recent)
	}
}

func TestThreadStoreKeepsTheLastMessages(t *testing.T) {
	store, _, _ := newThreadStoreFixture(t)
	rec, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-0", Text: "start"},
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.ClearPending(rec.ID, "req-0"); err != nil {
		t.Fatalf("ClearPending: %v", err)
	}
	for i := 1; i <= 25; i++ {
		reqID := fmt.Sprintf("req-%d", i)
		text := "message " + reqID
		if err := store.PutPending(rec.ID, contract.PromptRequest{RequestID: reqID, Text: text}); err != nil {
			t.Fatalf("PutPending %d: %v", i, err)
		}
		if err := store.ClearPending(rec.ID, reqID); err != nil {
			t.Fatalf("ClearPending %d: %v", i, err)
		}
	}
	recent, err := store.Recent(rec.ID)
	if err != nil {
		t.Fatalf("Recent: %v", err)
	}
	if len(recent) != threadRecentCount {
		t.Fatalf("recent has %d messages, want %d", len(recent), threadRecentCount)
	}
	if recent[len(recent)-1] != "message req-25" {
		t.Fatalf("recent last = %q, want the newest message", recent[len(recent)-1])
	}

	long := strings.Repeat("x", threadRecentLimit*2)
	if err := store.PutPending(rec.ID, contract.PromptRequest{RequestID: "req-big", Text: long}); err != nil {
		t.Fatalf("PutPending long: %v", err)
	}
	if err := store.ClearPending(rec.ID, "req-big"); err != nil {
		t.Fatalf("ClearPending long: %v", err)
	}
	recent, err = store.Recent(rec.ID)
	if err != nil {
		t.Fatalf("Recent after long: %v", err)
	}
	last := recent[len(recent)-1]
	if len(last) > threadRecentLimit {
		t.Fatalf("kept message is %d bytes, want at most %d", len(last), threadRecentLimit)
	}
	if last != long[:threadRecentLimit] {
		t.Fatalf("kept message = %q..., want the text cut to the limit", last[:16])
	}
}

func TestThreadStoreSurvivesOneBadRecord(t *testing.T) {
	store, dir, now := newThreadStoreFixture(t)
	good, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-good", Text: "good"},
	}, nil)
	if err != nil {
		t.Fatalf("Create good: %v", err)
	}
	bad, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-bad", Text: "bad"},
	}, nil)
	if err != nil {
		t.Fatalf("Create bad: %v", err)
	}
	badPath := filepath.Join(dir, threadStateSubpath, bad.ID, threadRecordName)
	if err := os.WriteFile(badPath, []byte("{not json"), 0o600); err != nil {
		t.Fatalf("damage record: %v", err)
	}
	reopened, err := openThreadStore(dir, now)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got := reopened.List()
	if len(got) != 1 || got[0].ID != good.ID {
		t.Fatalf("reopened threads = %+v, want only %q", got, good.ID)
	}
	if _, err := os.Stat(filepath.Join(dir, threadStateSubpath, bad.ID)); err != nil {
		t.Fatalf("damaged folder is gone: %v", err)
	}
}

func TestThreadStoreFirstTitle(t *testing.T) {
	store, _, _ := newThreadStoreFixture(t)
	blank, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-blank", Text: "\n\n   hello world  \nsecond line"},
	}, nil)
	if err != nil {
		t.Fatalf("Create blank: %v", err)
	}
	if blank.Title != "hello world" {
		t.Fatalf("title = %q, want %q", blank.Title, "hello world")
	}
	long := strings.Repeat("é", threadFirstTitleLen+10)
	cut, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-long", Text: long},
	}, nil)
	if err != nil {
		t.Fatalf("Create long: %v", err)
	}
	if !strings.HasSuffix(cut.Title, "…") {
		t.Fatalf("title = %q, want an ellipsis", cut.Title)
	}
	want := string([]rune(long)[:threadFirstTitleLen]) + "…"
	if cut.Title != want {
		t.Fatalf("title = %q, want %q", cut.Title, want)
	}
	if got := len([]rune(cut.Title)); got != threadFirstTitleLen+1 {
		t.Fatalf("title is %d runes, want %d", got, threadFirstTitleLen+1)
	}
}

func TestUnsentIsKeptAndCleared(t *testing.T) {
	store, dir, now := newThreadStoreFixture(t)
	rec, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-1", Text: "first"},
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	first := contract.PromptRequest{
		RequestID: "req-a",
		Text:      "the failed message",
		Links:     []contract.PromptLink{{Path: "a.go"}},
		Attachments: []contract.PromptFile{
			{Name: "a.txt", Text: "a"},
		},
	}
	if err := store.PutUnsent(rec.ID, first); err != nil {
		t.Fatalf("PutUnsent: %v", err)
	}
	got, ok, err := store.Unsent(rec.ID)
	if err != nil || !ok || got.Text != "the failed message" || got.RequestID != "req-a" {
		t.Fatalf("Unsent = (%+v, %v, %v), want the kept message", got, ok, err)
	}
	if len(got.Links) != 1 || len(got.Attachments) != 1 || got.Attachments[0].Name != "a.txt" {
		t.Fatalf("Unsent kept = %+v, want links and attachments", got)
	}
	second := contract.PromptRequest{RequestID: "req-b", Text: "the second failure"}
	if err := store.PutUnsent(rec.ID, second); err != nil {
		t.Fatalf("PutUnsent replace: %v", err)
	}
	got, ok, err = store.Unsent(rec.ID)
	if err != nil || !ok || got.RequestID != "req-b" || got.Text != "the second failure" {
		t.Fatalf("Unsent after replace = (%+v, %v, %v), want the second message", got, ok, err)
	}
	reopened, err := openThreadStore(dir, now)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, ok, err = reopened.Unsent(rec.ID)
	if err != nil || !ok || got.RequestID != "req-b" {
		t.Fatalf("reopened Unsent = (%+v, %v, %v), want the kept message", got, ok, err)
	}
	if err := reopened.ClearUnsent(rec.ID); err != nil {
		t.Fatalf("ClearUnsent: %v", err)
	}
	if _, ok, err := reopened.Unsent(rec.ID); err != nil || ok {
		t.Fatalf("Unsent after clear = (%v, %v), want none", ok, err)
	}
	if err := reopened.ClearUnsent(rec.ID); err != nil {
		t.Fatalf("ClearUnsent with none: %v", err)
	}
}

func TestAnUpdateIsNotKeptAsUnsent(t *testing.T) {
	store, _, _ := newThreadStoreFixture(t)
	rec, _, err := store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: "req-1", Text: "first"},
	}, nil)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.PutUnsent(rec.ID, contract.PromptRequest{
		RequestID: threadUpdateIDPrefix + "abc",
		Text:      "an update",
	}); err != nil {
		t.Fatalf("PutUnsent update: %v", err)
	}
	if msg, ok, err := store.Unsent(rec.ID); err != nil || ok {
		t.Fatalf("Unsent = (%+v, %v, %v), want no update kept", msg, ok, err)
	}
}

// TestThreadForAnIssue pins that a thread made for an issue keeps the title it
// was given, and that a repeat of the same create request finds the same
// thread.
func TestThreadForAnIssue(t *testing.T) {
	store, dir, now := newThreadStoreFixture(t)
	req := contract.ThreadCreateRequest{
		ProjectID: "project-a",
		Message:   contract.PromptRequest{RequestID: "issue-plan-project-a-7-1", Text: "Plan issue #7"},
	}
	issue := FactoryIssueRef{RepoID: "repo-a", Number: 7, Title: "Fix the bug", URL: "https://example.test/issues/7"}
	rec, err := store.CreateForIssue(req, &contract.Actor{Kind: contract.ActorOwner}, issue, "#7 Fix the bug")
	if err != nil {
		t.Fatalf("CreateForIssue: %v", err)
	}
	if rec.Title != "#7 Fix the bug" || !rec.TitleByUser {
		t.Fatalf("title = %q byUser=%v, want the issue's title owned by the caller", rec.Title, rec.TitleByUser)
	}
	if rec.Issue == nil || rec.Issue.Number != 7 || rec.Issue.RepoID != "repo-a" {
		t.Fatalf("issue = %+v", rec.Issue)
	}
	// A generated title never replaces the issue's own.
	svc := &threadService{store: store, now: now}
	svc.store.Update(rec.ID, func(r *threadRecord) bool {
		if r.TitleByUser {
			return false
		}
		r.Title = "generated"
		return true
	})
	if got, _ := store.Get(rec.ID); got.Title != "#7 Fix the bug" {
		t.Fatalf("title changed to %q", got.Title)
	}
	// A repeat of the request finds the same thread.
	again, err := store.CreateForIssue(req, nil, issue, "#7 Fix the bug")
	if err != nil || again.ID != rec.ID {
		t.Fatalf("repeat = (%+v, %v), want %q", again, err, rec.ID)
	}
	if found, ok := store.ByRequest(req.Message.RequestID); !ok || found.ID != rec.ID {
		t.Fatalf("ByRequest = (%+v, %v), want %q", found, ok, rec.ID)
	}
	// Update preserves the issue reference.
	updated, err := store.Update(rec.ID, func(r *threadRecord) bool {
		r.Title = "Renamed"
		return true
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Issue == nil || updated.Issue.Number != 7 {
		t.Fatalf("issue lost on update: %+v", updated.Issue)
	}
	// It survives a restart.
	reopened, err := openThreadStore(dir, now)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	restarted, err := reopened.Get(rec.ID)
	if err != nil || restarted.Issue == nil || restarted.Issue.Number != 7 {
		t.Fatalf("reopened thread = (%+v, %v)", restarted, err)
	}
}
