package db

import (
	"testing"
	"time"
)

func TestSaveReflectionMessageAppendsAndTips(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pid, err := d.GetOrCreateProject("/tmp/proj-reflect", "proj-reflect")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	const sid = "reflect-append"
	t0 := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	if err := d.CreateSession(sid, pid, "reflect", t0); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	userID, err := d.SaveMessage(sid, "user", "hello", "plain", t0, "", 0, false, 0)
	if err != nil {
		t.Fatalf("SaveMessage: %v", err)
	}
	candidate := `{"generation":"g1","firstTurn":"Turns 1","lastTurn":"Turns 1","clipped":false,"omitted":false,"lessons":[{"lesson":"check","rationale":"because","turns":["Turns 1"]}]}`
	rid, err := d.SaveReflectionMessage(sid, "Reflection body", t0, userID, candidate)
	if err != nil {
		t.Fatalf("SaveReflectionMessage: %v", err)
	}
	leaf, err := d.GetLeafMessageID(sid)
	if err != nil {
		t.Fatalf("GetLeafMessageID: %v", err)
	}
	if leaf != rid {
		t.Fatalf("leaf = %d, want reflection id %d", leaf, rid)
	}
	msgs, err := d.MessagesOnBranch(sid, rid)
	if err != nil {
		t.Fatalf("MessagesOnBranch: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("len = %d, want 2", len(msgs))
	}
	last := msgs[len(msgs)-1]
	if last.ID != rid {
		t.Fatalf("last id = %d, want %d", last.ID, rid)
	}
	if last.ContentType != "reflection" {
		t.Fatalf("content type = %q, want reflection", last.ContentType)
	}
	if last.ReflectionJSON != candidate {
		t.Fatalf("reflection_json = %q, want %q", last.ReflectionJSON, candidate)
	}
}

func TestLoadReflectionRowsReturnsCandidatesNewestFirst(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pid, err := d.GetOrCreateProject("/tmp/proj-reflect-rows", "proj-reflect-rows")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	const sid = "reflect-rows"
	t0 := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	if err := d.CreateSession(sid, pid, "reflect", t0); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	first := `{"generation":"g1","lessons":[{"lesson":"first","rationale":"because","turns":["1"]}]}`
	second := `{"generation":"g1","lessons":[{"lesson":"second","rationale":"because","turns":["2"]}]}`
	id1, err := d.SaveReflectionMessage(sid, "First", t0, 0, first)
	if err != nil {
		t.Fatalf("SaveReflectionMessage first: %v", err)
	}
	id2, err := d.SaveReflectionMessage(sid, "Second", t0.Add(time.Minute), id1, second)
	if err != nil {
		t.Fatalf("SaveReflectionMessage second: %v", err)
	}
	rows, err := d.LoadReflectionRows(sid)
	if err != nil {
		t.Fatalf("LoadReflectionRows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want 2", rows)
	}
	if rows[0].MessageID != id2 || rows[0].SessionID != sid || rows[0].ReflectionJSON != second || !rows[0].CreatedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("newest row = %+v", rows[0])
	}
	if rows[1].MessageID != id1 || rows[1].SessionID != sid || rows[1].ReflectionJSON != first || !rows[1].CreatedAt.Equal(t0) {
		t.Fatalf("oldest row = %+v", rows[1])
	}
	none, err := d.LoadReflectionRows("other-session")
	if err != nil {
		t.Fatalf("LoadReflectionRows empty: %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("rows for a session with none = %+v, want empty", none)
	}
}

func TestSaveReflectionMessageLeavesNoRowOnTipFailure(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()
	if err := d.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pid, err := d.GetOrCreateProject("/tmp/proj-reflect-fail", "proj-reflect-fail")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	const sid = "reflect-fail"
	t0 := time.Date(2026, 11, 17, 12, 0, 0, 0, time.UTC)
	if err := d.CreateSession(sid, pid, "reflect", t0); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// Drop the session row so neither the tip UPDATE can land on it; the
	// transaction must roll back rather than leave a persisted reflection row.
	if _, err := d.sqlDB.Exec(`DELETE FROM agent_sessions WHERE id = ?`, sid); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, err := d.SaveReflectionMessage(sid, "body", t0, 0, `{}`); err == nil {
		t.Fatalf("SaveReflectionMessage succeeded, want error")
	}
	msgs, err := d.GetMessages(sid)
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	for _, m := range msgs {
		if m.ContentType == "reflection" {
			t.Fatalf("reflection row persisted despite failure: %+v", m)
		}
	}
}
