package viewmodel

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
)

func hookTurnState(t *testing.T, d *db.DB, sessionID string) *session.State {
	t.Helper()
	var persistence session.Persistence
	if d != nil {
		persistence = session.Persistence{DB: d, SessionID: sessionID, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	}
	return session.New(config.Default(), "/repo", time.Unix(100, 0), persistence)
}

func hookTestDB(t *testing.T, sessionIDs ...string) *db.DB {
	t.Helper()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Migrate(); err != nil {
		t.Fatal(err)
	}
	projectID, err := conn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range sessionIDs {
		if err := conn.CreateSession(id, projectID, "hooks", time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	return conn
}

func storeHookView(t *testing.T, st *session.State, turnID string, userMsgID int64, revision int64, view session.HookTurnView) int64 {
	t.Helper()
	public, err := json.Marshal(struct {
		Version  int             `json:"version"`
		Phase    string          `json:"phase"`
		Evidence json.RawMessage `json:"evidence"`
		Activity json.RawMessage `json:"activity"`
		Blocked  json.RawMessage `json:"blocked,omitempty"`
	}{1, "test", view.Evidence, view.Activity, view.Blocked})
	if err != nil {
		t.Fatal(err)
	}
	rev, err := st.StoreHookTurn(db.HookTurn{
		TurnID: turnID, UserMessageID: userMsgID, Revision: revision,
		Public: public, Recovery: json.RawMessage(`{"version":1}`),
	}, view)
	if err != nil {
		t.Fatal(err)
	}
	return rev
}

func turnNodeByKey(t *testing.T, tree acpwire.WireTree, key string) acpwire.WireNode {
	t.Helper()
	for _, n := range tree.Nodes {
		if n.ID == key {
			return n
		}
	}
	t.Fatalf("node %q missing", key)
	return acpwire.WireNode{}
}

func turnNodeWithEvidence(t *testing.T, tree acpwire.WireTree) acpwire.WireNode {
	t.Helper()
	for _, n := range tree.Nodes {
		if n.HookEvidence != nil {
			return n
		}
	}
	t.Fatalf("no turn node carried hook evidence: %+v", tree.Nodes)
	return acpwire.WireNode{}
}

func TestHookTurnMemo(t *testing.T) {
	st := hookTurnState(t, nil, "")
	st.AddMessage(session.RoleUser, "fix it", session.ContentTypePlain)
	turnID, userMsgID, ok := st.LatestHookTurnAnchor()
	if !ok {
		t.Fatal("no hook anchor")
	}
	evidence := json.RawMessage(`{"summary":"failed","freshness":"fresh","changesKnown":true,"checks":[{"displayCommand":"go test","outcome":"failed","exitCode":1,"step":2,"identity":"check-1"}]}`)
	blocked := json.RawMessage(`{"turnId":"` + turnID + `","cause":"failed","draft":"DRAFT ONE","freshness":"fresh","changesKnown":true,"canRetry":true,"failed":[{"source":"project","id":"check"}]}`)
	rev := storeHookView(t, st, turnID, userMsgID, 0, session.HookTurnView{
		Evidence: evidence, Activity: json.RawMessage(`[]`), Blocked: blocked,
	})
	var memo WireMemo
	first := memo.ProjectState(st, false, at(1))
	key := "turn:" + jsonInt(userMsgID)
	was := turnNodeByKey(t, first.Tree, key)
	if was.Version == "" || was.BlockedCompletion == nil || was.BlockedCompletion.Draft != "DRAFT ONE" {
		t.Fatalf("first turn node = %+v", was)
	}
	if was.HookEvidence == nil || len(was.HookEvidence.Checks) != 1 {
		t.Fatalf("evidence missing: %+v", was.HookEvidence)
	}

	// Change only the blocked state: the version must move and the memo must
	// project the new payload.
	blocked2 := json.RawMessage(`{"turnId":"` + turnID + `","cause":"changed","draft":"DRAFT TWO","freshness":"fresh","changesKnown":true,"canRetry":true}`)
	storeHookView(t, st, turnID, userMsgID, rev, session.HookTurnView{
		Evidence: evidence, Activity: json.RawMessage(`[]`), Blocked: blocked2,
	})
	second := memo.ProjectState(st, false, at(1))
	is := turnNodeByKey(t, second.Tree, key)
	if is.Version == was.Version || is.Version == "" {
		t.Fatalf("version did not move: %q -> %q", was.Version, is.Version)
	}
	if is.BlockedCompletion == nil || is.BlockedCompletion.Draft != "DRAFT TWO" {
		t.Fatalf("new blocked state not projected: %+v", is.BlockedCompletion)
	}
	// The earlier snapshot stays what it was.
	if was.BlockedCompletion.Draft != "DRAFT ONE" {
		t.Fatalf("old snapshot mutated: %+v", was.BlockedCompletion)
	}

	// Clear the blocked state: the version moves again and the block is gone.
	storeHookView(t, st, turnID, userMsgID, rev+1, session.HookTurnView{
		Evidence: evidence, Activity: json.RawMessage(`[]`),
	})
	third := memo.ProjectState(st, false, at(1))
	cleared := turnNodeByKey(t, third.Tree, key)
	if cleared.BlockedCompletion != nil {
		t.Fatalf("cleared block still projected: %+v", cleared.BlockedCompletion)
	}
	if cleared.Version == is.Version || cleared.Version == "" {
		t.Fatalf("cleared version did not move: %q -> %q", is.Version, cleared.Version)
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestHookTurnRestore(t *testing.T) {
	conn := hookTestDB(t, "s1", "s2")
	// Make the user message's durable rowid differ from the in-memory id a
	// restore allocates, exercising the binding-id lookup.
	other := hookTurnState(t, conn, "s2")
	other.AddMessage(session.RoleUser, "earlier", session.ContentTypePlain)
	st := hookTurnState(t, conn, "s1")
	st.AddMessage(session.RoleUser, "fix it", session.ContentTypePlain)
	turnID, userMsgID, ok := st.LatestHookTurnAnchor()
	if !ok {
		t.Fatal("no hook anchor")
	}
	if userMsgID < 2 {
		t.Fatalf("fixture user message DBID = %d, want > 1", userMsgID)
	}
	evidence := json.RawMessage(`{"summary":"failed","freshness":"stale","changesKnown":true,"checks":[` +
		`{"displayCommand":"go test ./a","outcome":"failed","exitCode":1,"step":3,"identity":"check-1","superseded":false,"pathsKnown":true},` +
		`{"displayCommand":"go vet ./a","outcome":"passed","step":2,"identity":"check-2","superseded":true,"pathsKnown":true}],` +
		`"changesSince":["a.go"]}`)
	blocked := json.RawMessage(`{"turnId":"` + turnID + `","cause":"checks failed","draft":"DRAFT","freshness":"stale","changesKnown":true,"canRetry":true,` +
		`"failed":[{"source":"project","id":"check-contract"}],"preservedChanges":["a.go"]}`)
	storeHookView(t, st, turnID, userMsgID, 0, session.HookTurnView{
		Evidence: evidence, Activity: json.RawMessage(`[{"turnId":"` + turnID + `","id":"check-contract","source":"project","event":"turn_end","time":"2026-01-02T03:04:05.123456789Z","category":"block","reason":"failed","intervention":true,"step":4,"durationMs":12,"used":1,"limit":1}]`), Blocked: blocked,
	})

	// A restored session projects the same failed/superseded history and
	// pending draft as a fresh state does.
	restored := hookTurnState(t, conn, "s1")
	if msgs := restored.Messages(); len(msgs) != 1 || msgs[0].DBID != userMsgID || msgs[0].ID == msgs[0].DBID {
		t.Fatalf("restored messages = %+v, want in-memory id distinct from DBID %d", msgs, userMsgID)
	}
	got := ProjectState(restored, false, at(2))
	node := turnNodeWithEvidence(t, got.Tree)
	if node.HookEvidence == nil || len(node.HookEvidence.Checks) != 2 {
		t.Fatalf("restored evidence = %+v", node.HookEvidence)
	}
	if node.HookEvidence.Checks[0].Outcome != "failed" || node.HookEvidence.Checks[0].Superseded {
		t.Fatalf("failed history lost: %+v", node.HookEvidence.Checks[0])
	}
	if !node.HookEvidence.Checks[1].Superseded || node.HookEvidence.Checks[1].Outcome != "passed" {
		t.Fatalf("superseded history lost: %+v", node.HookEvidence.Checks[1])
	}
	if node.HookEvidence.Summary != "failed" {
		t.Fatalf("summary = %q, want failed", node.HookEvidence.Summary)
	}
	if node.BlockedCompletion == nil || node.BlockedCompletion.Draft != "DRAFT" {
		t.Fatalf("pending draft lost: %+v", node.BlockedCompletion)
	}
	if len(node.BlockedCompletion.Failed) != 1 || node.BlockedCompletion.Failed[0].ID != "check-contract" || node.BlockedCompletion.Failed[0].Decision != "" {
		t.Fatalf("failed refs = %+v", node.BlockedCompletion.Failed)
	}
	if len(node.HookActivity) != 1 || node.HookActivity[0].Time != "2026-01-02T03:04:05.123456789Z" {
		t.Fatalf("activity = %+v", node.HookActivity)
	}

	// The direct snapshot projection matches the restored one.
	freshSnap := SnapshotOf(restored, false, at(2))
	fresh := Project(Build(freshSnap), "/repo")
	freshNode := turnNodeWithEvidence(t, fresh)
	if freshNode.Version != node.Version || freshNode.BlockedCompletion.Draft != node.BlockedCompletion.Draft {
		t.Fatalf("fresh projection differs: %+v vs %+v", freshNode.BlockedCompletion, node.BlockedCompletion)
	}

	// A second session sees none of the first's hook state.
	empty := ProjectState(other, false, at(2))
	for _, n := range empty.Tree.Nodes {
		if n.HookEvidence != nil || n.BlockedCompletion != nil || len(n.HookActivity) > 0 {
			t.Fatalf("second session saw hook data: %+v", n)
		}
	}
}
