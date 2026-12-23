package db

import (
	"strings"
	"testing"
	"time"
)

func TestRecallLiveTurnsEligible(t *testing.T) {
	database := newTestDB(t)
	defer database.Close()

	sessionID := seedSession(t, database)
	projectID, err := database.GetOrCreateProject("/test/repo", "test-repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	now := time.Now().UTC()

	if _, err := database.SaveMessage(sessionID, "user", "user plain turn", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage user: %v", err)
	}
	if _, err := database.SaveMessage(sessionID, "assistant", "assistant final turn", "plain", now.Add(time.Second), "", 0, true, 0); err != nil {
		t.Fatalf("SaveMessage assistant final: %v", err)
	}
	if _, err := database.SaveMessage(sessionID, "assistant", "narration turn", "plain", now.Add(2*time.Second), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage narration: %v", err)
	}
	if _, err := database.SaveMessage(sessionID, "tool", "tool output", "plain", now.Add(3*time.Second), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage tool: %v", err)
	}
	if _, err := database.SaveMessage(sessionID, "user", "   ", "plain", now.Add(4*time.Second), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage blank: %v", err)
	}
	if _, err := database.SaveMessage(sessionID, "assistant", "  ", "plain", now.Add(5*time.Second), "", 0, true, 0); err != nil {
		t.Fatalf("SaveMessage blank assistant: %v", err)
	}

	turns, err := database.RecallLiveTurns(projectID)
	if err != nil {
		t.Fatalf("RecallLiveTurns: %v", err)
	}
	if len(turns) != 2 {
		t.Fatalf("eligible live turns = %d, want 2: %+v", len(turns), turns)
	}
	if turns[0].Content != "user plain turn" || turns[1].Content != "assistant final turn" {
		t.Errorf("unexpected eligible turns: %+v", turns)
	}
	for _, turn := range turns {
		if turn.MessageID == 0 {
			t.Errorf("turn without message id: %+v", turn)
		}
		if turn.CreatedAt.IsZero() {
			t.Errorf("turn without created at: %+v", turn)
		}
	}
}

func TestRecallArchivedPhraseLiteral(t *testing.T) {
	database := newTestDB(t)
	defer database.Close()

	sessionID := seedSession(t, database)
	projectID, err := database.GetOrCreateProject("/test/repo", "test-repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	now := time.Now().UTC()

	if err := database.BeginGeneration(Generation{
		ID: "gen-recall-1", SessionID: sessionID, Seq: 1, StartedAt: now,
	}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}
	bigContent := "blobBackedRecallWord " + strings.Repeat("padding ", 400)
	turns := []ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "literal phrase here", CreatedAt: now},
		{TurnSeq: 2, Role: "user", Content: "alpha AND beta", CreatedAt: now},
		{TurnSeq: 3, Role: "user", Content: "alpha gamma", CreatedAt: now},
		{TurnSeq: 4, Role: "user", Content: bigContent, CreatedAt: now},
	}
	if err := database.ArchiveTurns("gen-recall-1", turns, 128, now); err != nil {
		t.Fatalf("ArchiveTurns: %v", err)
	}

	hits, err := database.RecallArchivedPhrase(projectID, "literal phrase", 50)
	if err != nil {
		t.Fatalf("RecallArchivedPhrase literal: %v", err)
	}
	if len(hits) != 1 || hits[0].Content != "literal phrase here" {
		t.Fatalf("literal phrase hits = %+v, want one", hits)
	}
	if hits[0].GenerationID != "gen-recall-1" || hits[0].SessionID != sessionID {
		t.Errorf("hit generation facts = %+v", hits[0])
	}

	// Operator-shaped text is one literal phrase, not FTS syntax.
	hits, err = database.RecallArchivedPhrase(projectID, "alpha AND beta", 50)
	if err != nil {
		t.Fatalf("RecallArchivedPhrase AND: %v", err)
	}
	if len(hits) != 1 || hits[0].Content != "alpha AND beta" {
		t.Errorf("AND query hits = %+v, want only the literal turn", hits)
	}
	hits, err = database.RecallArchivedPhrase(projectID, "literal AND phrase", 50)
	if err != nil {
		t.Fatalf("RecallArchivedPhrase operator query: %v", err)
	}
	if len(hits) != 0 {
		t.Errorf("literal AND phrase hits = %+v, want none", hits)
	}
	hits, err = database.RecallArchivedPhrase(projectID, "blobBackedRecall*", 50)
	if err != nil {
		t.Fatalf("RecallArchivedPhrase star query: %v", err)
	}
	if len(hits) != 0 {
		t.Errorf("star query hits = %+v, want none (no wildcard syntax)", hits)
	}

	// A blob-backed turn resolves its content.
	hits, err = database.RecallArchivedPhrase(projectID, "blobBackedRecallWord", 50)
	if err != nil {
		t.Fatalf("RecallArchivedPhrase blob: %v", err)
	}
	if len(hits) != 1 || hits[0].Content != bigContent {
		t.Errorf("blob-backed hit = %+v, want resolved content", hits)
	}

	// Generation turns include tool calls for eligibility checks.
	genTurns, err := database.RecallGenerationTurns("gen-recall-1")
	if err != nil {
		t.Fatalf("RecallGenerationTurns: %v", err)
	}
	if len(genTurns) != 4 {
		t.Errorf("generation turns = %d, want 4", len(genTurns))
	}
}

func TestRecallProjectSessions(t *testing.T) {
	database := newTestDB(t)
	defer database.Close()

	sessionID := seedSession(t, database)
	projectID, err := database.GetOrCreateProject("/test/repo", "test-repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	otherProjectID, err := database.GetOrCreateProject("/test/other", "other")
	if err != nil {
		t.Fatalf("GetOrCreateProject other: %v", err)
	}
	now := time.Now().UTC()
	if err := database.CreateSession("other-session", otherProjectID, "other", now); err != nil {
		t.Fatalf("CreateSession other: %v", err)
	}

	if _, err := database.SaveMessage(sessionID, "user", "crossProjectWord in ours", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage ours: %v", err)
	}
	if _, err := database.SaveMessage("other-session", "user", "crossProjectWord in theirs", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage theirs: %v", err)
	}

	if err := database.BeginGeneration(Generation{
		ID: "gen-ours", SessionID: sessionID, Seq: 1, StartedAt: now,
	}); err != nil {
		t.Fatalf("BeginGeneration ours: %v", err)
	}
	if err := database.BeginGeneration(Generation{
		ID: "gen-others", SessionID: "other-session", Seq: 1, StartedAt: now,
	}); err != nil {
		t.Fatalf("BeginGeneration theirs: %v", err)
	}
	if err := database.ArchiveTurns("gen-ours", []ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "crossProjectWord archived ours", CreatedAt: now},
	}, 1024, now); err != nil {
		t.Fatalf("ArchiveTurns ours: %v", err)
	}
	if err := database.ArchiveTurns("gen-others", []ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "crossProjectWord archived theirs", CreatedAt: now},
	}, 1024, now); err != nil {
		t.Fatalf("ArchiveTurns theirs: %v", err)
	}

	live, err := database.RecallLiveTurns(projectID)
	if err != nil {
		t.Fatalf("RecallLiveTurns: %v", err)
	}
	for _, turn := range live {
		if turn.SessionID == "other-session" || strings.Contains(turn.Content, "theirs") {
			t.Errorf("live recall leaked another project's turn: %+v", turn)
		}
	}
	if len(live) != 1 {
		t.Errorf("live recall len = %d, want 1", len(live))
	}

	archived, err := database.RecallArchivedPhrase(projectID, "crossProjectWord", 50)
	if err != nil {
		t.Fatalf("RecallArchivedPhrase: %v", err)
	}
	if len(archived) != 1 || archived[0].SessionID == "other-session" {
		t.Errorf("archived recall leaked another project's turn: %+v", archived)
	}

	ids, err := database.RecallProjectSessionIDs(projectID)
	if err != nil {
		t.Fatalf("RecallProjectSessionIDs: %v", err)
	}
	for _, id := range ids {
		if id == "other-session" {
			t.Errorf("project session ids include another project's session: %v", ids)
		}
	}
}

func TestRecallArchiveCompactionScaffold(t *testing.T) {
	database := newTestDB(t)
	defer database.Close()

	sessionID := seedSession(t, database)
	projectID, err := database.GetOrCreateProject("/test/repo", "test-repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	now := time.Now().UTC()

	if err := database.BeginGeneration(Generation{
		ID: "gen-scaffold", SessionID: sessionID, Seq: 1, StartedAt: now,
	}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}
	blobBacked := "scaffoldPhrase blob " + strings.Repeat("padding ", 400)
	turns := []ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "scaffoldPhrase inline marked", CreatedAt: now, CompactionScaffold: true},
		{TurnSeq: 2, Role: "assistant", Content: blobBacked, CreatedAt: now, CompactionScaffold: true},
		{TurnSeq: 3, Role: "user", Content: "scaffoldPhrase real unmarked", CreatedAt: now},
	}
	if err := database.ArchiveTurns("gen-scaffold", turns, 128, now); err != nil {
		t.Fatalf("ArchiveTurns: %v", err)
	}

	got, err := database.TurnsForGeneration("gen-scaffold")
	if err != nil {
		t.Fatalf("TurnsForGeneration: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("TurnsForGeneration rows = %d, want 3", len(got))
	}
	for i, want := range turns {
		if got[i].TurnSeq != want.TurnSeq || got[i].Role != want.Role ||
			got[i].Content != want.Content || got[i].CompactionScaffold != want.CompactionScaffold {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want)
		}
	}

	// Limit 1: the unmarked match at seq 3 must fill the slot even though the
	// two marked matches sort ahead of it.
	hits, err := database.RecallArchivedPhrase(projectID, "scaffoldPhrase", 1)
	if err != nil {
		t.Fatalf("RecallArchivedPhrase: %v", err)
	}
	if len(hits) != 1 || hits[0].Content != "scaffoldPhrase real unmarked" || hits[0].TurnSeq != 3 {
		t.Fatalf("scaffold-filtered hits = %+v, want the unmarked seq 3 turn", hits)
	}
}

func TestRecallArchiveMigratesWithoutScaffold(t *testing.T) {
	database := newTestDB(t)
	defer database.Close()

	sessionID := seedSession(t, database)
	now := time.Now().UTC()
	if err := database.BeginGeneration(Generation{
		ID: "gen-legacy-schema", SessionID: sessionID, Seq: 1, StartedAt: now,
	}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}

	if _, err := database.sqlDB.Exec(`ALTER TABLE generation_turns DROP COLUMN compaction_scaffold`); err != nil {
		t.Fatalf("drop column: %v", err)
	}
	if _, err := database.sqlDB.Exec(
		`INSERT INTO generation_turns
		 (generation_id, turn_seq, role, content, content_blob_hash, tool_calls, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"gen-legacy-schema", 7, "user", "legacy body kept", nil, nil, now.UTC().Format(time.RFC3339),
	); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}

	if err := database.Migrate(); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if err := database.Migrate(); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}

	got, err := database.TurnsForGeneration("gen-legacy-schema")
	if err != nil {
		t.Fatalf("TurnsForGeneration: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("legacy rows = %d, want 1", len(got))
	}
	if got[0].Role != "user" || got[0].Content != "legacy body kept" || got[0].TurnSeq != 7 {
		t.Errorf("legacy row = %+v", got[0])
	}
	if got[0].CompactionScaffold {
		t.Errorf("legacy row scaffold flag = true, want false")
	}
}
