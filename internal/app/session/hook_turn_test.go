package session

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/db"
)

type hookTurnTestStore struct {
	t         *testing.T
	db        *db.DB
	sessionID string
	logger    *slog.Logger
}

func newHookTurnTestStore(t *testing.T, sessionIDs ...string) *hookTurnTestStore {
	t.Helper()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	sessionID := "hook-session"
	if len(sessionIDs) > 0 {
		sessionID = sessionIDs[0]
	}
	projectID, err := conn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := conn.CreateSession(sessionID, projectID, "hooks", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if len(sessionIDs) > 1 {
		for _, other := range sessionIDs[1:] {
			if err := conn.CreateSession(other, projectID, "hooks", time.Now().UTC()); err != nil {
				t.Fatalf("CreateSession(%s): %v", other, err)
			}
		}
	}
	return &hookTurnTestStore{
		t:         t,
		db:        conn,
		sessionID: sessionID,
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func (f *hookTurnTestStore) open(sessionID string) *State {
	f.t.Helper()
	return New(config.Default(), "/repo", time.Unix(100, 0), Persistence{
		DB: f.db, SessionID: sessionID, Logger: f.logger,
	})
}

func testHookTurnRecord(turnID string, userMsgID, revision int64, phase string) (db.HookTurn, HookTurnView) {
	public := json.RawMessage(`{"version":1,"phase":"` + phase + `","evidence":{"summary":"passed"},"activity":[]}`)
	recovery := json.RawMessage(`{"version":1,"phase":"` + phase + `","draft":"DRAFT"}`)
	view := HookTurnView{
		Evidence: json.RawMessage(`{"summary":"passed"}`),
		Activity: json.RawMessage(`[]`),
	}
	if phase == "blocked" {
		public = json.RawMessage(`{"version":1,"phase":"blocked","evidence":{"summary":"failed"},"activity":[],"blocked":{"turnId":"` + turnID + `","draft":"DRAFT","canRetry":true}}`)
		view.Blocked = json.RawMessage(`{"turnId":"` + turnID + `","draft":"DRAFT","canRetry":true}`)
		view.Evidence = json.RawMessage(`{"summary":"failed"}`)
	}
	return db.HookTurn{
		TurnID:        turnID,
		UserMessageID: userMsgID,
		Revision:      revision,
		Public:        public,
		Recovery:      recovery,
	}, view
}

func TestHookTurnsRestore(t *testing.T) {
	store := newHookTurnTestStore(t, "hook-session", "other-session")
	state := store.open(store.sessionID)
	state.AddMessage(RoleUser, "one", ContentTypePlain)
	anchor1, id1, ok := state.LatestHookTurnAnchor()
	if !ok || id1 <= 0 {
		t.Fatalf("anchor for first turn = %q %d %v", anchor1, id1, ok)
	}
	turn1, view1 := testHookTurnRecord(anchor1, id1, 0, "blocked")
	rev1, err := state.StoreHookTurn(turn1, view1)
	if err != nil {
		t.Fatalf("StoreHookTurn: %v", err)
	}
	if rev1 != 1 {
		t.Fatalf("revision = %d, want 1", rev1)
	}

	// A second user turn gets its own stable record.
	state.AddMessage(RoleAssistant, "answer", ContentTypeMarkdown)
	state.AddMessage(RoleUser, "two", ContentTypePlain)
	anchor2, id2, ok := state.LatestHookTurnAnchor()
	if !ok || anchor2 == anchor1 {
		t.Fatalf("second anchor = %q %d %v", anchor2, id2, ok)
	}
	turn2, view2 := testHookTurnRecord(anchor2, id2, 0, "passed")
	if _, err := state.StoreHookTurn(turn2, view2); err != nil {
		t.Fatalf("StoreHookTurn second: %v", err)
	}

	// Reopen: history and private recovery survive.
	reopened := store.open(store.sessionID)
	turns := reopened.HookTurns()
	if len(turns) != 2 {
		t.Fatalf("reopened HookTurns = %d, want 2", len(turns))
	}
	got, err := reopened.RestoreHookTurn(anchor1)
	if err != nil {
		t.Fatalf("RestoreHookTurn: %v", err)
	}
	if got.TurnID != anchor1 || got.UserMessageID != id1 || string(got.Recovery) != string(turn1.Recovery) {
		t.Fatalf("restored = %+v", got)
	}

	// Immutable copies: mutating a returned view or restored record does not
	// change the stored state.
	turns[anchor1].Evidence[0] = 'X'
	turns[anchor1].Blocked[0] = 'X'
	got.Recovery[0] = 'X'
	fresh := reopened.HookTurns()[anchor1]
	if string(fresh.Evidence) != string(view1.Evidence) || string(fresh.Blocked) != string(view1.Blocked) {
		t.Fatalf("HookTurns returned aliased state: %q / %q", fresh.Evidence, fresh.Blocked)
	}
	again, err := reopened.RestoreHookTurn(anchor1)
	if err != nil || string(again.Recovery) != string(turn1.Recovery) {
		t.Fatalf("RestoreHookTurn aliased state: %v %q", err, again.Recovery)
	}

	// Branch rewind drops removed associations and keeps the earlier turn.
	messages := reopened.Messages()
	var secondMsgID int64
	for _, m := range messages {
		if m.Role == RoleUser && m.Content == "two" {
			secondMsgID = m.ID
		}
	}
	reopened.Rewind(secondMsgID)
	afterRewind := reopened.HookTurns()
	if _, ok := afterRewind[anchor2]; ok {
		t.Fatal("rewound turn remains visible")
	}
	if _, ok := afterRewind[anchor1]; !ok {
		t.Fatal("earlier turn dropped by a later rewind")
	}
	if _, err := reopened.RestoreHookTurn(anchor2); !errors.Is(err, ErrHookTurnUnavailable) {
		t.Fatalf("RestoreHookTurn(rewound) err = %v, want unavailable", err)
	}

	// Rewinding past the first turn drops it too.
	var firstMsgID int64
	for _, m := range reopened.Messages() {
		if m.Role == RoleUser && m.Content == "one" {
			firstMsgID = m.ID
		}
	}
	reopened.Rewind(firstMsgID)
	if len(reopened.HookTurns()) != 0 {
		t.Fatalf("hook turns after full rewind = %+v", reopened.HookTurns())
	}

	// An unrelated session in the same database sees none of this session's
	// records and cannot restore them.
	other := store.open("other-session")
	other.AddMessage(RoleUser, "other task", ContentTypePlain)
	otherAnchor, otherID, _ := other.LatestHookTurnAnchor()
	otherTurn, otherView := testHookTurnRecord(otherAnchor, otherID, 0, "blocked")
	if _, err := other.StoreHookTurn(otherTurn, otherView); err != nil {
		t.Fatalf("other StoreHookTurn: %v", err)
	}
	if otherAnchor == anchor1 {
		t.Fatal("test ids collided")
	}
	if _, ok := other.HookTurns()[anchor1]; ok {
		t.Fatal("unrelated session sees this session's turn")
	}
	if _, err := other.RestoreHookTurn(anchor1); !errors.Is(err, ErrHookTurnUnavailable) {
		t.Fatalf("unrelated RestoreHookTurn err = %v, want unavailable", err)
	}
	// Same session ID in a different database is also foreign.
	foreignStore := newHookTurnTestStore(t, store.sessionID)
	foreign := foreignStore.open(store.sessionID)
	if len(foreign.HookTurns()) != 0 {
		t.Fatalf("foreign store HookTurns = %+v", foreign.HookTurns())
	}
}

func TestHookTurnSaveFailure(t *testing.T) {
	store := newHookTurnTestStore(t)
	state := store.open(store.sessionID)
	state.AddMessage(RoleUser, "task", ContentTypePlain)
	anchor, id, _ := state.LatestHookTurnAnchor()

	base, view := testHookTurnRecord(anchor, id, 0, "blocked")
	rev, err := state.StoreHookTurn(base, view)
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	// Stale revision is rejected and leaves memory unchanged.
	stale := base
	stale.Revision = rev + 5
	stale.Public = json.RawMessage(`{"version":1,"phase":"blocked","evidence":{"summary":"changed"}}`)
	if _, err := state.StoreHookTurn(stale, view); !errors.Is(err, db.ErrHookRevision) {
		t.Fatalf("stale save err = %v, want ErrHookRevision", err)
	}
	// A competing initial write is also stale.
	duplicate := base
	duplicate.Public = json.RawMessage(`{"version":1,"phase":"blocked","evidence":{"summary":"changed"}}`)
	if _, err := state.StoreHookTurn(duplicate, view); !errors.Is(err, db.ErrHookRevision) {
		t.Fatalf("duplicate create err = %v, want ErrHookRevision", err)
	}
	stored := state.HookTurns()[anchor]
	if !strings.Contains(string(stored.Evidence), "failed") {
		t.Fatalf("failed save mutated memory: %s", stored.Evidence)
	}

	// Corrupt stored data is signaled unavailable on reopen, never accepted.
	if _, err := store.db.SaveHookTurn(db.HookTurn{
		SessionID:     store.sessionID,
		TurnID:        "turn-corrupt",
		UserMessageID: id,
		Revision:      0,
		Public:        json.RawMessage(`{"version":2,"phase":"blocked"}`),
	}); err != nil {
		t.Fatalf("seed corrupt record: %v", err)
	}
	reopened := store.open(store.sessionID)
	views := reopened.HookTurns()
	corrupt, ok := views["turn-corrupt"]
	if !ok {
		t.Fatal("corrupt record missing from view")
	}
	if !strings.Contains(string(corrupt.Evidence), "unavailable") || !strings.Contains(string(corrupt.Blocked), "unavailable") {
		t.Fatalf("corrupt view not signaled unavailable: %+v", corrupt)
	}
	if _, err := reopened.RestoreHookTurn("turn-corrupt"); !errors.Is(err, ErrHookTurnUnavailable) {
		t.Fatalf("RestoreHookTurn(corrupt) err = %v, want unavailable", err)
	}

	// DB refusal leaves memory untouched and requires no accepted answer.
	closedStore := newHookTurnTestStore(t)
	closedState := closedStore.open(closedStore.sessionID)
	closedState.AddMessage(RoleUser, "task", ContentTypePlain)
	closedAnchor, closedID, _ := closedState.LatestHookTurnAnchor()
	closedTurn, closedView := testHookTurnRecord(closedAnchor, closedID, 0, "blocked")
	_ = closedStore.db.Close()
	if _, err := closedState.StoreHookTurn(closedTurn, closedView); err == nil {
		t.Fatal("StoreHookTurn succeeded with a closed database")
	}
	if len(closedState.HookTurns()) != 0 {
		t.Fatalf("failed durable save left memory state: %+v", closedState.HookTurns())
	}
}
