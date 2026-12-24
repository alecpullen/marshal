package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/recall"
)

// recallClock is a frozen clock that ticks on each write so live messages have
// distinct created_at values.
type recallClock struct {
	mu   sync.Mutex
	base time.Time
	step int
}

func (c *recallClock) tick() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.step++
	return c.base.Add(time.Duration(c.step) * time.Second)
}

func (c *recallClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.base.Add(time.Duration(c.step) * time.Second)
}

func newRecallClock() *recallClock {
	return &recallClock{base: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)}
}

// recallSession builds a service session over one project and one session row.
func recallSession(t *testing.T, database *db.DB, projectID int64, sessionID string, clock func() time.Time) (*Session, *session.State) {
	t.Helper()
	if err := database.CreateSession(sessionID, projectID, "recall test", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{
		DB:        database,
		SessionID: sessionID,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, session.WithClock(clock))
	_, sess := New(Deps{State: state, ProjectID: projectID})
	return sess, state
}

func recallArchive(t *testing.T, database *db.DB, generationID, sessionID string, seq int, turns []db.ArchivedTurn) {
	t.Helper()
	if err := database.BeginGeneration(db.Generation{
		ID:        generationID,
		SessionID: sessionID,
		Seq:       seq,
		StartedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}
	if err := database.ArchiveTurns(generationID, turns, 1024, time.Now().UTC()); err != nil {
		t.Fatalf("ArchiveTurns: %v", err)
	}
}

func hitContents(hits []acpwire.RecallHit) []string {
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.Ref.SessionID + ":" + h.Ref.Role + ":" + h.Ref.GenerationID + ":" + fmt.Sprint(h.Ref.MessageID)
	}
	return out
}

func TestRecallSearchesLiveAndArchiveOnce(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, state := recallSession(t, database, projectID, "s1", clock.tick)

	state.AddMessage(session.RoleUser, "The daemon reconnect decision", session.ContentTypePlain)
	state.AddMessage(session.RoleUser, "live only daemon reconnect note", session.ContentTypePlain)

	now := time.Now().UTC()
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "The daemon reconnect decision", CreatedAt: now},
	})
	recallArchive(t, database, "gen-2", "s1", 2, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "archive only daemon reconnect note", CreatedAt: now},
	})

	res, err := sess.Recall(context.Background(), "daemon reconnect", "")
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if len(res.Unavailable) != 0 {
		t.Errorf("Unavailable = %v, want none", res.Unavailable)
	}
	if res.Total != 3 || len(res.Hits) != 3 {
		t.Fatalf("Total = %d, hits = %d, want 3: %v", res.Total, len(res.Hits), hitContents(res.Hits))
	}
	byRole := map[string]acpwire.RecallRef{}
	for _, h := range res.Hits {
		if h.Ref.Live {
			byRole["live-"+fmt.Sprint(h.Ref.MessageID)] = h.Ref
		} else {
			byRole["archived-"+h.Ref.GenerationID] = h.Ref
		}
	}
	if _, ok := byRole["archived-gen-1"]; !ok {
		t.Errorf("paired live/archived turn not returned once with archived identity: %v", hitContents(res.Hits))
	}
	if _, ok := byRole["archived-gen-2"]; !ok {
		t.Errorf("archive-only hit missing: %v", hitContents(res.Hits))
	}
	liveFound := false
	for key := range byRole {
		if strings.HasPrefix(key, "live-") {
			liveFound = true
		}
	}
	if !liveFound {
		t.Errorf("live-only hit missing: %v", hitContents(res.Hits))
	}
}

func TestRecallEligibility(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, state := recallSession(t, database, projectID, "s1", clock.tick)

	state.AddMessage(session.RoleUser, "eligibility target question", session.ContentTypePlain)
	state.AddMessage(session.RoleAssistant, "eligibility target narration", session.ContentTypePlain)
	state.AddMessageFinal(session.RoleAssistant, "eligibility target answer", session.ContentTypePlain)
	if _, err := database.SaveMessage("s1", "tool", "eligibility target tool", "plain", clock.tick(), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage tool: %v", err)
	}
	if _, err := database.SaveMessage("s1", "user", "eligibility target markdown", "markdown", clock.tick(), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage markdown: %v", err)
	}

	now := time.Now().UTC()
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "eligibility target archived question", CreatedAt: now},
		{TurnSeq: 2, Role: "assistant", Content: "eligibility target archived tool call", ToolCalls: `{"name":"shell"}`, CreatedAt: now},
		{TurnSeq: 3, Role: "assistant", Content: "eligibility target archived answer", CreatedAt: now},
		{TurnSeq: 4, Role: "tool", Content: "eligibility target archived tool", CreatedAt: now},
		{TurnSeq: 5, Role: "user", Content: "eligibility target archived second", CreatedAt: now},
	})

	res, err := sess.Recall(context.Background(), "eligibility target", "")
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if res.Total != 5 {
		t.Fatalf("Total = %d, want 5: %v", res.Total, hitContents(res.Hits))
	}
	for _, h := range res.Hits {
		if h.Ref.Role == "tool" {
			t.Errorf("tool role appeared in hits: %+v", h)
		}
	}
	// Opening any hit shows only eligible neighbours.
	foundAnswer := false
	for _, h := range res.Hits {
		if !h.Ref.Live {
			continue
		}
		ctxRes, err := sess.RecallContext(context.Background(), h.Ref, "")
		if err != nil {
			t.Fatalf("RecallContext: %v", err)
		}
		for _, turn := range ctxRes.Turns {
			if strings.Contains(turn.Content, "narration") || turn.Content == "eligibility target tool" || strings.Contains(turn.Content, "markdown") {
				t.Errorf("ineligible turn %q appeared in context", turn.Content)
			}
			if strings.Contains(turn.Content, "eligibility target answer") {
				foundAnswer = true
			}
		}
	}
	if !foundAnswer {
		t.Errorf("live answer context not found: %v", hitContents(res.Hits))
	}

	// Quote only eligible turns.
	refs := make([]acpwire.RecallRef, 0, len(res.Hits))
	for _, h := range res.Hits {
		refs = append(refs, h.Ref)
	}
	quoteRes, err := sess.RecallQuote(context.Background(), refs, "")
	if err != nil {
		t.Fatalf("RecallQuote: %v", err)
	}
	if strings.Contains(quoteRes.Text, "narration") || strings.Contains(quoteRes.Text, "tool call") || strings.Contains(quoteRes.Text, "markdown") {
		t.Errorf("quote included an ineligible turn: %q", quoteRes.Text)
	}
	if strings.Contains(quoteRes.Text, "eligibility target tool") {
		t.Errorf("quote included the tool turn: %q", quoteRes.Text)
	}
}

func TestRecallRankAndPage(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, state := recallSession(t, database, projectID, "s1", clock.tick)

	for i := 1; i <= 24; i++ {
		state.AddMessage(session.RoleUser, fmt.Sprintf("rank page phrase %d", i), session.ContentTypePlain)
	}
	state.AddMessage(session.RoleUser, "rank page phrase twice rank page phrase", session.ContentTypePlain)

	res, err := sess.Recall(context.Background(), "rank page phrase", "")
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if res.Total != 25 {
		t.Fatalf("Total = %d, want 25", res.Total)
	}
	if len(res.Hits) != 10 {
		t.Fatalf("first page hits = %d, want 10", len(res.Hits))
	}
	if res.Hits[0].Score != 2 || !strings.Contains(res.Hits[0].Snippet.Match, "rank page phrase") {
		t.Errorf("two-occurrence turn did not rank first: %+v", res.Hits[0])
	}
	if res.Hits[0].Ref.MessageID == 0 {
		t.Errorf("top hit not live: %+v", res.Hits[0])
	}
	// Equal scores come newest first.
	if !strings.Contains(res.Hits[1].Snippet.After, "24") && !strings.Contains(res.Hits[1].Snippet.Before, "24") {
		t.Errorf("second hit should be the newest one-occurrence turn 24: %+v", res.Hits[1])
	}

	seen := map[int64]bool{}
	cursor := ""
	pages := 0
	remaining := 25
	for {
		pageRes, err := sess.Recall(context.Background(), "rank page phrase", cursor)
		if err != nil {
			t.Fatalf("Recall page %d: %v", pages+1, err)
		}
		pages++
		if len(pageRes.Hits) == 0 {
			t.Fatalf("page %d returned no hits", pages)
		}
		for _, h := range pageRes.Hits {
			if h.Ref.MessageID == 0 {
				t.Fatalf("non-live hit in rank test: %+v", h)
			}
			if seen[h.Ref.MessageID] {
				t.Errorf("hit %d appeared twice", h.Ref.MessageID)
			}
			seen[h.Ref.MessageID] = true
		}
		remaining -= len(pageRes.Hits)
		cursor = pageRes.NextCursor
		if cursor == "" {
			break
		}
	}
	if pages != 3 {
		t.Errorf("pages = %d, want 3 (10/10/5)", pages)
	}
	if len(seen) != 25 || remaining != 0 {
		t.Errorf("pagination covered %d hits, remaining %d, want 25/0", len(seen), remaining)
	}
}

func TestRecallPartialCorpora(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, state := recallSession(t, database, projectID, "s1", clock.tick)

	state.AddMessage(session.RoleUser, "partial corpora phrase live", session.ContentTypePlain)
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "partial corpora phrase archived", CreatedAt: time.Now().UTC()},
	})

	// Make the live corpus unreadable; the archived hits must still return
	// with the live corpus named.
	if _, err := database.SQLDB().Exec(`ALTER TABLE messages RENAME TO messages_recall_off`); err != nil {
		t.Fatalf("rename messages: %v", err)
	}
	res, err := sess.Recall(context.Background(), "partial corpora phrase", "")
	if err != nil {
		t.Fatalf("Recall with live unavailable: %v", err)
	}
	if len(res.Unavailable) != 1 || res.Unavailable[0] != "live" {
		t.Errorf("Unavailable = %v, want [live]", res.Unavailable)
	}
	if res.Total != 1 || len(res.Hits) != 1 || !strings.Contains(res.Hits[0].Snippet.Before+res.Hits[0].Snippet.Match+res.Hits[0].Snippet.After, "archived") {
		t.Errorf("partial result = %+v, want the archived hit", res)
	}

	// Make the archived corpus unreadable too: the call must error.
	if _, err := database.SQLDB().Exec(`DROP TRIGGER IF EXISTS trg_generation_turns_fts_delete`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if _, err := database.SQLDB().Exec(`DROP TABLE generation_turns_fts`); err != nil {
		t.Fatalf("drop fts: %v", err)
	}
	if _, err := sess.Recall(context.Background(), "partial corpora phrase", ""); err == nil {
		t.Fatal("Recall with both corpora unavailable returned no error")
	}
}

func TestRecallEmptyQueryMakesNoCall(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, _ := recallSession(t, database, projectID, "s1", clock.tick)

	// Make both corpora unreadable: a blank query must still return
	// ErrEmptyQuery, proving it read nothing.
	if _, err := database.SQLDB().Exec(`ALTER TABLE messages RENAME TO messages_recall_off`); err != nil {
		t.Fatalf("rename messages: %v", err)
	}
	if _, err := database.SQLDB().Exec(`DROP TRIGGER IF EXISTS trg_generation_turns_fts_delete`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if _, err := database.SQLDB().Exec(`DROP TABLE generation_turns_fts`); err != nil {
		t.Fatalf("drop fts: %v", err)
	}
	_, err := sess.Recall(context.Background(), "   ", "")
	if !errors.Is(err, recall.ErrEmptyQuery) {
		t.Errorf("blank query err = %v, want ErrEmptyQuery", err)
	}
}

func TestRecallContextBounds(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, _ := recallSession(t, database, projectID, "s1", clock.tick)

	now := time.Now().UTC()
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "ctx question 1", CreatedAt: now},
		{TurnSeq: 2, Role: "assistant", Content: "ctx answer 1", CreatedAt: now},
		{TurnSeq: 3, Role: "user", Content: "ctx question 2", CreatedAt: now},
		{TurnSeq: 4, Role: "assistant", Content: "ctx answer 2", CreatedAt: now},
		{TurnSeq: 5, Role: "user", Content: "ctx question 3", CreatedAt: now},
		{TurnSeq: 6, Role: "assistant", Content: "ctx answer 3", CreatedAt: now},
		{TurnSeq: 7, Role: "user", Content: "ctx question 4", CreatedAt: now},
		{TurnSeq: 8, Role: "assistant", Content: "ctx answer 4", CreatedAt: now},
	})
	recallArchive(t, database, "gen-2", "s1", 2, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "ctx other question", CreatedAt: now},
		{TurnSeq: 2, Role: "assistant", Content: "ctx other answer", CreatedAt: now},
	})

	refOf := func(gen string, genSeq, turnSeq int, role string) acpwire.RecallRef {
		return acpwire.RecallRef{
			SessionID:     "s1",
			GenerationID:  gen,
			GenerationSeq: genSeq,
			TurnSeq:       turnSeq,
			Role:          role,
			CreatedAt:     now.Format(time.RFC3339),
		}
	}

	// Middle of the generation: one before and one after.
	res, err := sess.RecallContext(context.Background(), refOf("gen-1", 1, 3, "user"), "")
	if err != nil {
		t.Fatalf("RecallContext middle: %v", err)
	}
	if len(res.Turns) != 3 {
		t.Fatalf("middle context turns = %d, want 3: %+v", len(res.Turns), res.Turns)
	}
	if res.Turns[0].Content != "ctx answer 1" || res.Turns[1].Content != "ctx question 2" || res.Turns[2].Content != "ctx answer 2" {
		t.Errorf("middle context = %+v", res.Turns)
	}
	if !res.Turns[1].Matched {
		t.Errorf("matched turn not marked: %+v", res.Turns[1])
	}
	if res.Turns[0].Matched || res.Turns[2].Matched {
		t.Errorf("neighbour marked matched: %+v", res.Turns)
	}
	if !res.MoreBefore || !res.MoreAfter {
		t.Errorf("middle flags = before:%v after:%v, want both true", res.MoreBefore, res.MoreAfter)
	}
	for _, turn := range res.Turns {
		if strings.Contains(turn.Content, "ctx other") {
			t.Errorf("context crossed a generation boundary: %+v", turn)
		}
	}

	// First turn of the generation: no before neighbour, never crossing into
	// another generation.
	res, err = sess.RecallContext(context.Background(), refOf("gen-1", 1, 1, "user"), "")
	if err != nil {
		t.Fatalf("RecallContext first: %v", err)
	}
	if len(res.Turns) != 2 || res.MoreBefore || !res.MoreAfter {
		t.Errorf("first context = %+v, want 2 turns, no before, more after", res)
	}
	// Last turn: no after neighbour.
	res, err = sess.RecallContext(context.Background(), refOf("gen-1", 1, 8, "assistant"), "")
	if err != nil {
		t.Fatalf("RecallContext last: %v", err)
	}
	if len(res.Turns) != 2 || !res.MoreBefore || res.MoreAfter {
		t.Errorf("last context = %+v, want 2 turns, more before, no after", res)
	}

	// LoadMore after from the first turn returns five and sets MoreAfter.
	res, err = sess.RecallContext(context.Background(), refOf("gen-1", 1, 1, "user"), "after")
	if err != nil {
		t.Fatalf("RecallContext load more after: %v", err)
	}
	if len(res.Turns) != 5 {
		t.Errorf("load more after turns = %d, want 5", len(res.Turns))
	}
	if !res.MoreAfter {
		t.Errorf("load more after MoreAfter = false, want true")
	}
	if res.Turns[0].Content != "ctx answer 1" {
		t.Errorf("load more after first turn = %q, want ctx answer 1", res.Turns[0].Content)
	}

	// LoadMore before from ctx question 4 returns five and sets MoreBefore.
	res, err = sess.RecallContext(context.Background(), refOf("gen-1", 1, 7, "user"), "before")
	if err != nil {
		t.Fatalf("RecallContext load more before: %v", err)
	}
	if len(res.Turns) != 5 || !res.MoreBefore {
		t.Errorf("load more before = %d turns, moreBefore=%v, want 5 and true", len(res.Turns), res.MoreBefore)
	}
	if res.Turns[len(res.Turns)-1].Content != "ctx answer 3" {
		t.Errorf("load more before last turn = %q, want ctx answer 3", res.Turns[len(res.Turns)-1].Content)
	}

	// The second generation resolves on its own and never includes gen-1.
	res, err = sess.RecallContext(context.Background(), refOf("gen-2", 2, 1, "user"), "")
	if err != nil {
		t.Fatalf("RecallContext gen-2: %v", err)
	}
	if len(res.Turns) != 2 || res.Turns[0].Content != "ctx other question" || res.Turns[1].Content != "ctx other answer" {
		t.Errorf("gen-2 context = %+v", res.Turns)
	}
	for _, turn := range res.Turns {
		if strings.Contains(turn.Content, "ctx question") || strings.Contains(turn.Content, "ctx answer") {
			t.Errorf("gen-2 context crossed a generation boundary: %+v", turn)
		}
	}
}

func TestRecallStaleSourceRefused(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, state := recallSession(t, database, projectID, "s1", clock.tick)

	state.AddMessage(session.RoleUser, "stale live turn", session.ContentTypePlain)
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "stale archived turn", CreatedAt: time.Now().UTC()},
	})
	now := time.Now().UTC()

	// A guessed turn of our own generation is refused.
	if _, err := sess.RecallContext(context.Background(), acpwire.RecallRef{
		SessionID: "s1", GenerationID: "gen-1", GenerationSeq: 1, TurnSeq: 999, Role: "user",
	}, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("guessed turn err = %v, want ErrSourceUnavailable", err)
	}

	// A ref naming another project's session is refused, even though that
	// session and generation exist.
	otherProject, err := database.GetOrCreateProject("/other-repo", "other-repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject other: %v", err)
	}
	if err := database.CreateSession("s2", otherProject, "other", now); err != nil {
		t.Fatalf("CreateSession other: %v", err)
	}
	otherMsg, err := database.SaveMessage("s2", "user", "other project live", "plain", now, "", 0, false, 0)
	if err != nil {
		t.Fatalf("SaveMessage other: %v", err)
	}
	recallArchive(t, database, "gen-other", "s2", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "other project archived", CreatedAt: now},
	})
	otherRef := acpwire.RecallRef{
		SessionID: "s2", GenerationID: "gen-other", GenerationSeq: 1, TurnSeq: 1, Role: "user",
	}
	if _, err := sess.RecallContext(context.Background(), otherRef, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("other project archived context err = %v, want ErrSourceUnavailable", err)
	}
	if _, err := sess.RecallQuote(context.Background(), []acpwire.RecallRef{otherRef}, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("other project archived quote err = %v, want ErrSourceUnavailable", err)
	}
	otherLiveRef := acpwire.RecallRef{
		SessionID: "s2", MessageID: otherMsg, Role: "user", Live: true,
	}
	if _, err := sess.RecallContext(context.Background(), otherLiveRef, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("other project live context err = %v, want ErrSourceUnavailable", err)
	}
	if _, err := sess.RecallQuote(context.Background(), []acpwire.RecallRef{otherLiveRef}, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("other project live quote err = %v, want ErrSourceUnavailable", err)
	}

	// Deleting the session makes its live and archived refs unavailable.
	if _, err := database.SQLDB().Exec(`DELETE FROM agent_sessions WHERE id = ?`, "s1"); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, err := sess.RecallContext(context.Background(), acpwire.RecallRef{
		SessionID: "s1", MessageID: 1, Role: "user", Live: true,
	}, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("deleted session live context err = %v, want ErrSourceUnavailable", err)
	}
	if _, err := sess.RecallQuote(context.Background(), []acpwire.RecallRef{{
		SessionID: "s1", MessageID: 1, Role: "user", Live: true,
	}}, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("deleted session live quote err = %v, want ErrSourceUnavailable", err)
	}
	if _, err := sess.RecallContext(context.Background(), acpwire.RecallRef{
		SessionID: "s1", GenerationID: "gen-1", GenerationSeq: 1, TurnSeq: 1, Role: "user",
	}, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("deleted session archived context err = %v, want ErrSourceUnavailable", err)
	}
}

func TestRecallQuoteAppendsCitesAndCaps(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, _ := recallSession(t, database, projectID, "s1", clock.tick)

	now := time.Now().UTC()
	big := strings.Repeat("é", 5000) // 10000 bytes, over QuoteMax
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "quote first turn", CreatedAt: now},
		{TurnSeq: 2, Role: "assistant", Content: "quote answer turn", CreatedAt: now},
		{TurnSeq: 3, Role: "user", Content: big, CreatedAt: now},
		{TurnSeq: 4, Role: "user", Content: "quote later selection", CreatedAt: now},
	})

	ref := func(turnSeq int, role string) acpwire.RecallRef {
		return acpwire.RecallRef{
			SessionID: "s1", GenerationID: "gen-1", GenerationSeq: 1,
			TurnSeq: turnSeq, Role: role, CreatedAt: now.Format(time.RFC3339),
		}
	}

	// Existing draft is kept; each selected turn is cited in selection order.
	res, err := sess.RecallQuote(context.Background(), []acpwire.RecallRef{
		ref(1, "user"), ref(2, "assistant"),
	}, "existing draft")
	if err != nil {
		t.Fatalf("RecallQuote: %v", err)
	}
	if !strings.HasPrefix(res.Text, "existing draft\n\n") {
		t.Errorf("existing draft not preserved: %q", res.Text)
	}
	c1 := "[session s1 · generation 1 · turn 1 · user]"
	c2 := "[session s1 · generation 1 · turn 2 · assistant]"
	if !strings.Contains(res.Text, c1) || !strings.Contains(res.Text, c2) {
		t.Errorf("citations missing: %q", res.Text)
	}
	if strings.Index(res.Text, c1) > strings.Index(res.Text, c2) {
		t.Errorf("selection order not preserved: %q", res.Text)
	}
	if !strings.Contains(res.Text, "quote first turn") || !strings.Contains(res.Text, "quote answer turn") {
		t.Errorf("quoted turns missing: %q", res.Text)
	}

	// The cap cuts the crossing turn visibly and counts later selections.
	res, err = sess.RecallQuote(context.Background(), []acpwire.RecallRef{
		ref(3, "user"), ref(4, "user"),
	}, "")
	if err != nil {
		t.Fatalf("RecallQuote cap: %v", err)
	}
	if !res.Truncated {
		t.Errorf("Truncated = false, want true")
	}
	if res.Omitted != 1 {
		t.Errorf("Omitted = %d, want 1", res.Omitted)
	}
	if !strings.Contains(res.Text, recall.QuoteTruncatedMarker) {
		t.Errorf("truncation marker missing: %q", res.Text)
	}
	if strings.ContainsRune(res.Text, '\uFFFD') {
		t.Errorf("truncation split a rune")
	}
	if strings.Contains(res.Text, "quote later selection") {
		t.Errorf("omitted later turn was quoted: %q", res.Text)
	}

	// A full 8 KiB draft leaves no room: the failure leaves the draft alone.
	fullDraft := strings.Repeat("x", recall.QuoteMax)
	if _, err := sess.RecallQuote(context.Background(), []acpwire.RecallRef{ref(1, "user")}, fullDraft); !errors.Is(err, recall.ErrNoRoom) {
		t.Errorf("full draft err = %v, want ErrNoRoom", err)
	}
}

func TestRecallMakesNoModelCall(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	// No provider or runner is wired into Deps: any provider lookup would fail.
	sess, state := recallSession(t, database, projectID, "s1", clock.tick)

	state.AddMessage(session.RoleUser, "no model call live", session.ContentTypePlain)
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "no model call archived", CreatedAt: time.Now().UTC()},
	})

	res, err := sess.Recall(context.Background(), "no model call", "")
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if len(res.Hits) == 0 {
		t.Fatalf("no hits: %+v", res)
	}
	if _, err := sess.RecallContext(context.Background(), res.Hits[0].Ref, ""); err != nil {
		t.Fatalf("RecallContext: %v", err)
	}
	if _, err := sess.RecallQuote(context.Background(), []acpwire.RecallRef{res.Hits[0].Ref}, ""); err != nil {
		t.Fatalf("RecallQuote: %v", err)
	}
}

func TestRecallOneOriginalAcrossCompactionGenerations(t *testing.T) {
	for _, tc := range []struct {
		name           string
		marked         bool
		continueBody   string
		blobBackedBody bool
	}{
		{name: "marked plain", marked: true, continueBody: legacyContinuePlain},
		{name: "marked recall blob", marked: true, continueBody: legacyContinueRecall, blobBackedBody: true},
		{name: "legacy plain", marked: false, continueBody: legacyContinuePlain},
		{name: "legacy recall blob", marked: false, continueBody: legacyContinueRecall, blobBackedBody: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database, projectID := openHistoryTestDB(t)
			clock := newRecallClock()
			sess, state := recallSession(t, database, projectID, "s1", clock.tick)

			goal := "quartz release decision"
			state.AddMessage(session.RoleUser, goal, session.ContentTypePlain)
			now := time.Now().UTC()
			recallArchive(t, database, "gen-0", "s1", 0, []db.ArchivedTurn{
				{TurnSeq: 0, Role: "user", Content: goal, CreatedAt: now},
			})

			summaryBody := "summary unique phrase amber"
			if tc.blobBackedBody {
				summaryBody = "summary unique phrase amber " + strings.Repeat("padding ", 400)
			}
			summary := compactionSummaryPrefix + summaryBody
			for _, g := range []struct {
				id  string
				seq int
			}{{"gen-1", 1}, {"gen-2", 2}} {
				turns := []db.ArchivedTurn{
					{TurnSeq: 0, Role: "system", Content: "system prompt", CreatedAt: now},
					{TurnSeq: 1, Role: "user", Content: goal, CreatedAt: now, CompactionScaffold: tc.marked},
					{TurnSeq: 2, Role: "assistant", Content: summary, CreatedAt: now, CompactionScaffold: tc.marked},
					{TurnSeq: 3, Role: "user", Content: tc.continueBody, CreatedAt: now, CompactionScaffold: tc.marked},
				}
				if g.id == "gen-2" {
					turns = append(turns, db.ArchivedTurn{
						TurnSeq: 4, Role: "assistant", Content: "final answer with uniquephrase opal", CreatedAt: now,
					})
				}
				recallArchive(t, database, g.id, "s1", g.seq, turns)
			}

			// The submitted goal appears once, with its original generation-0
			// reference.
			res, err := sess.Recall(context.Background(), goal, "")
			if err != nil {
				t.Fatalf("Recall goal: %v", err)
			}
			if res.Total != 1 || len(res.Hits) != 1 {
				t.Fatalf("goal hits = %d (total %d), want exactly 1: %v", len(res.Hits), res.Total, hitContents(res.Hits))
			}
			ref := res.Hits[0].Ref
			if ref.GenerationID != "gen-0" || ref.GenerationSeq != 0 || ref.Role != "user" {
				t.Fatalf("goal ref = %+v, want gen-0 sequence 0 user", ref)
			}

			// Inspecting it resolves the original.
			ctxRes, err := sess.RecallContext(context.Background(), ref, "")
			if err != nil {
				t.Fatalf("RecallContext goal: %v", err)
			}
			foundOriginal := false
			for _, turn := range ctxRes.Turns {
				if turn.Content == goal && turn.Matched {
					foundOriginal = true
				}
			}
			if !foundOriginal {
				t.Errorf("original goal not resolved from its reference: %+v", ctxRes.Turns)
			}

			// Quoting it appends it to an existing draft.
			quoteRes, err := sess.RecallQuote(context.Background(), []acpwire.RecallRef{ref}, "existing draft")
			if err != nil {
				t.Fatalf("RecallQuote goal: %v", err)
			}
			if !strings.HasPrefix(quoteRes.Text, "existing draft\n\n") || !strings.Contains(quoteRes.Text, goal) {
				t.Errorf("quote = %q, want existing draft plus the goal", quoteRes.Text)
			}

			// The real answer after the last block is searchable and its
			// context contains none of the synthetic rows.
			answerRes, err := sess.Recall(context.Background(), "uniquephrase opal", "")
			if err != nil {
				t.Fatalf("Recall answer: %v", err)
			}
			if answerRes.Total != 1 || len(answerRes.Hits) != 1 {
				t.Fatalf("answer hits = %d (total %d), want 1: %v", len(answerRes.Hits), answerRes.Total, hitContents(answerRes.Hits))
			}
			answerRef := answerRes.Hits[0].Ref
			if answerRef.GenerationID != "gen-2" || answerRef.TurnSeq != 4 || answerRef.Role != "assistant" {
				t.Fatalf("answer ref = %+v, want gen-2 turn 4 assistant", answerRef)
			}
			answerCtx, err := sess.RecallContext(context.Background(), answerRef, "")
			if err != nil {
				t.Fatalf("RecallContext answer: %v", err)
			}
			for _, turn := range answerCtx.Turns {
				if strings.Contains(turn.Content, goal) ||
					strings.Contains(turn.Content, "summary unique phrase") ||
					strings.Contains(turn.Content, compactionSummaryPrefix) ||
					turn.Content == tc.continueBody {
					t.Errorf("answer context contains synthetic row %q", turn.Content)
				}
			}

			// Explicit references to the copied goal, summary and continuation
			// are unavailable for both inspection and quoting.
			for _, turn := range []struct {
				seq  int
				role string
			}{{1, "user"}, {2, "assistant"}, {3, "user"}} {
				synthetic := acpwire.RecallRef{
					SessionID:     "s1",
					GenerationID:  "gen-1",
					GenerationSeq: 1,
					TurnSeq:       turn.seq,
					Role:          turn.role,
				}
				if _, err := sess.RecallContext(context.Background(), synthetic, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
					t.Errorf("synthetic ctx ref %+v err = %v, want ErrSourceUnavailable", synthetic, err)
				}
				if _, err := sess.RecallQuote(context.Background(), []acpwire.RecallRef{synthetic}, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
					t.Errorf("synthetic quote ref %+v err = %v, want ErrSourceUnavailable", synthetic, err)
				}
			}

			// Unique phrases of the summary and continuation find nothing.
			for _, phrase := range []string{"summary unique phrase amber", "repeat work the summary"} {
				phraseRes, err := sess.Recall(context.Background(), phrase, "")
				if err != nil {
					t.Fatalf("Recall %q: %v", phrase, err)
				}
				if phraseRes.Total != 0 || len(phraseRes.Hits) != 0 {
					t.Errorf("synthetic phrase %q hits = %d, want 0: %v", phrase, phraseRes.Total, hitContents(phraseRes.Hits))
				}
			}
		})
	}
}

func TestRecallPreservesIndependentlyRepeatedGoals(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, _ := recallSession(t, database, projectID, "s1", clock.tick)

	goal := "repeated genuine goal phrase"
	ts := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	recallArchive(t, database, "gen-0", "s1", 0, []db.ArchivedTurn{
		{TurnSeq: 0, Role: "user", Content: goal, CreatedAt: ts},
	})
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 0, Role: "system", Content: "system prompt", CreatedAt: ts},
		{TurnSeq: 1, Role: "user", Content: goal, CreatedAt: ts},
		{TurnSeq: 2, Role: "assistant", Content: compactionSummaryPrefix + "prior progress", CreatedAt: ts},
		{TurnSeq: 3, Role: "user", Content: legacyContinuePlain, CreatedAt: ts},
		{TurnSeq: 4, Role: "user", Content: goal, CreatedAt: ts},
		{TurnSeq: 5, Role: "assistant", Content: "answer to the second genuine goal", CreatedAt: ts},
	})

	res, err := sess.Recall(context.Background(), goal, "")
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if res.Total != 2 || len(res.Hits) != 2 {
		t.Fatalf("goal hits = %d (total %d), want 2: %v", len(res.Hits), res.Total, hitContents(res.Hits))
	}
	seen := map[string]bool{}
	for _, hit := range res.Hits {
		if hit.Ref.GenerationID == "gen-1" && hit.Ref.TurnSeq == 1 {
			t.Errorf("legacy replay was returned as a hit: %+v", hit.Ref)
		}
		seen[hit.Ref.GenerationID+":"+fmt.Sprint(hit.Ref.TurnSeq)] = true
	}
	if !seen["gen-0:0"] || !seen["gen-1:4"] {
		t.Errorf("distinct genuine refs = %v, want gen-0:0 and gen-1:4", seen)
	}

	// A later generation whose leading trio is not the complete historical
	// block keeps its existing eligibility.
	recallArchive(t, database, "gen-2", "s1", 2, []db.ArchivedTurn{
		{TurnSeq: 0, Role: "system", Content: "system prompt", CreatedAt: ts},
		{TurnSeq: 1, Role: "user", Content: goal, CreatedAt: ts},
		{TurnSeq: 2, Role: "assistant", Content: compactionSummaryPrefix + "near match progress", CreatedAt: ts},
		{TurnSeq: 3, Role: "user", Content: "Continue the task from that summary. Different wording.", CreatedAt: ts},
		{TurnSeq: 4, Role: "assistant", Content: "near match answer", CreatedAt: ts},
	})
	res, err = sess.Recall(context.Background(), goal, "")
	if err != nil {
		t.Fatalf("Recall after near match: %v", err)
	}
	if res.Total != 3 || len(res.Hits) != 3 {
		t.Fatalf("goal hits after near match = %d (total %d), want 3: %v", len(res.Hits), res.Total, hitContents(res.Hits))
	}
	foundNearMatch := false
	for _, hit := range res.Hits {
		if hit.Ref.GenerationID == "gen-2" && hit.Ref.TurnSeq == 1 {
			foundNearMatch = true
		}
	}
	if !foundNearMatch {
		t.Errorf("near-match generation goal is not searchable: %v", hitContents(res.Hits))
	}
}

func TestProjectRecallReadsClosedSessions(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	otherProject, err := database.GetOrCreateProject("/other-repo", "other-repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject other: %v", err)
	}
	now := time.Now().UTC()
	// A closed conversation: a session row and stored messages, with no
	// runtime or live state in this process.
	if err := database.CreateSession("closed", projectID, "closed session", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := database.CreateSession("other-closed", otherProject, "other session", now); err != nil {
		t.Fatalf("CreateSession other: %v", err)
	}
	if _, err := database.SaveMessage("closed", "user", "closed decision ruby", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage: %v", err)
	}
	if _, err := database.SaveMessage("closed", "assistant", "closed answer ruby", "plain", now, "", 0, true, 0); err != nil {
		t.Fatalf("SaveMessage answer: %v", err)
	}
	if _, err := database.SaveMessage("other-closed", "user", "other decision ruby", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage other: %v", err)
	}
	// Rollover duplicate: the same submitted turn replayed into generation 1.
	recallArchive(t, database, "gen-closed-0", "closed", 0, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "closed decision ruby", CreatedAt: now},
	})
	recallArchive(t, database, "gen-closed-1", "closed", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "system", Content: "system prompt", CreatedAt: now},
		{TurnSeq: 2, Role: "user", Content: "closed decision ruby", CreatedAt: now, CompactionScaffold: true},
		{TurnSeq: 3, Role: "assistant", Content: compactionSummaryPrefix + "progress", CreatedAt: now, CompactionScaffold: true},
		{TurnSeq: 4, Role: "user", Content: legacyContinuePlain, CreatedAt: now, CompactionScaffold: true},
		{TurnSeq: 5, Role: "assistant", Content: "fresh answer after rollover", CreatedAt: now},
	})
	// The archived copy dedupes with the live message into one hit.
	if _, err := database.SQLDB().Exec(`DELETE FROM messages WHERE session_id = 'closed' AND role = 'user'`); err != nil {
		t.Fatalf("delete live duplicate: %v", err)
	}
	if _, err := database.SaveMessage("closed", "user", "closed decision ruby", "plain", now.Add(time.Second), "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage duplicate: %v", err)
	}

	res, err := SearchProjectRecall(context.Background(), database, projectID, "  closed decision ruby  ", "")
	if err != nil {
		t.Fatalf("SearchProjectRecall: %v", err)
	}
	if len(res.Unavailable) != 0 {
		t.Errorf("Unavailable = %v, want none", res.Unavailable)
	}
	// One submitted turn (live + generation 0 replay) and the distinct answer
	// containing the phrase? Only user/assistant rows containing the phrase:
	// the live user message and its archived copy are one turn.
	if res.Total != 1 || len(res.Hits) != 1 {
		t.Fatalf("Total = %d, hits = %d, want 1: %v", res.Total, len(res.Hits), hitContents(res.Hits))
	}
	hit := res.Hits[0]
	if hit.Ref.SessionID != "closed" {
		t.Errorf("hit session = %q, want closed", hit.Ref.SessionID)
	}
	if hit.Ref.GenerationID != "gen-closed-0" {
		t.Errorf("rolled-over duplicate hit = %+v, want the original gen-closed-0 identity", hit.Ref)
	}
	if !strings.Contains(hit.Snippet.Match, "closed decision ruby") {
		t.Errorf("snippet match = %q", hit.Snippet.Match)
	}

	// Project isolation: the other project's matching turn never appears.
	otherRes, err := SearchProjectRecall(context.Background(), database, otherProject, "closed decision ruby", "")
	if err != nil {
		t.Fatalf("SearchProjectRecall other: %v", err)
	}
	if len(otherRes.Hits) != 0 || otherRes.Total != 0 {
		t.Errorf("other project returned hits: %+v", otherRes)
	}

	// Exact context resolves the closed source and its bounded neighbours.
	ctxRes, err := ReadProjectRecallContext(context.Background(), database, projectID, hit.Ref, "")
	if err != nil {
		t.Fatalf("ReadProjectRecallContext: %v", err)
	}
	if len(ctxRes.Turns) == 0 || !ctxRes.Turns[0].Matched && (len(ctxRes.Turns) < 2 || !ctxRes.Turns[1].Matched) {
		found := false
		for _, turn := range ctxRes.Turns {
			if turn.Matched && turn.Content == "closed decision ruby" {
				found = true
			}
		}
		if !found {
			t.Errorf("context did not resolve the closed matched turn: %+v", ctxRes.Turns)
		}
	}

	// A blank phrase makes no read at all.
	if _, err := SearchProjectRecall(context.Background(), database, projectID, "   ", ""); !errors.Is(err, recall.ErrEmptyQuery) {
		t.Errorf("blank query err = %v, want ErrEmptyQuery", err)
	}
}

func TestProjectRecallContextSeparatesMissingFromReadError(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	now := time.Now().UTC()
	if err := database.CreateSession("s1", projectID, "recall", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	msg, err := database.SaveMessage("s1", "user", "context source phrase", "plain", now, "", 0, false, 0)
	if err != nil {
		t.Fatalf("SaveMessage: %v", err)
	}
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "archived source phrase", CreatedAt: now},
	})

	otherProject, err := database.GetOrCreateProject("/other-repo", "other-repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject other: %v", err)
	}
	if err := database.CreateSession("s2", otherProject, "other", now); err != nil {
		t.Fatalf("CreateSession other: %v", err)
	}
	otherMsg, err := database.SaveMessage("s2", "user", "other live", "plain", now, "", 0, false, 0)
	if err != nil {
		t.Fatalf("SaveMessage other: %v", err)
	}
	recallArchive(t, database, "gen-other", "s2", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "other archived", CreatedAt: now},
	})

	// Missing identities: cross-project, wrong generation, deleted, guessed.
	missing := []acpwire.RecallRef{
		{SessionID: "s2", MessageID: otherMsg, Role: "user", Live: true},
		{SessionID: "s2", GenerationID: "gen-other", GenerationSeq: 1, TurnSeq: 1, Role: "user"},
		{SessionID: "s1", GenerationID: "gen-1", GenerationSeq: 2, TurnSeq: 1, Role: "user"},
		{SessionID: "s1", GenerationID: "gen-1", GenerationSeq: 1, TurnSeq: 99, Role: "user"},
		{SessionID: "s1", MessageID: msg + 999, Role: "user", Live: true},
	}
	for _, ref := range missing {
		if _, err := ReadProjectRecallContext(context.Background(), database, projectID, ref, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
			t.Errorf("ref %+v err = %v, want ErrSourceUnavailable", ref, err)
		}
	}

	// A deleted session's ref is unavailable too.
	if _, err := database.SQLDB().Exec(`DELETE FROM agent_sessions WHERE id = ?`, "s1"); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, err := ReadProjectRecallContext(context.Background(), database, projectID, acpwire.RecallRef{
		SessionID: "s1", MessageID: msg, Role: "user", Live: true,
	}, ""); !errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("deleted session err = %v, want ErrSourceUnavailable", err)
	}

	// Storage failure: a read error travels as an error, never as a missing
	// source. Rename the messages table so the live corpus read fails.
	if err := database.CreateSession("s3", projectID, "recall", now); err != nil {
		t.Fatalf("CreateSession s3: %v", err)
	}
	msg3, err := database.SaveMessage("s3", "user", "storage failure phrase", "plain", now, "", 0, false, 0)
	if err != nil {
		t.Fatalf("SaveMessage s3: %v", err)
	}
	if _, err := database.SQLDB().Exec(`ALTER TABLE messages RENAME TO messages_recall_off`); err != nil {
		t.Fatalf("rename messages: %v", err)
	}
	_, err = ReadProjectRecallContext(context.Background(), database, projectID, acpwire.RecallRef{
		SessionID: "s3", MessageID: msg3, Role: "user", Live: true,
	}, "")
	if err == nil {
		t.Fatal("storage failure returned no error")
	}
	if errors.Is(err, recall.ErrSourceUnavailable) {
		t.Errorf("storage failure = %v, must not read as ErrSourceUnavailable", err)
	}
}

func TestRecallHitsCarryTheTitle(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, state := recallSession(t, database, projectID, "s1", clock.tick)
	if err := database.UpdateSessionTitle("s1", "Daemon reconnect decision", false); err != nil {
		t.Fatalf("UpdateSessionTitle: %v", err)
	}
	state.AddMessage(session.RoleUser, "the daemon reconnect decision", session.ContentTypePlain)
	now := time.Now().UTC()
	recallArchive(t, database, "gen-1", "s1", 1, []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "archived daemon reconnect decision", CreatedAt: now},
	})

	res, err := sess.Recall(context.Background(), "daemon reconnect", "")
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if len(res.Hits) < 2 {
		t.Fatalf("hits = %d, want live and archived: %v", len(res.Hits), hitContents(res.Hits))
	}
	for _, h := range res.Hits {
		if h.Ref.Title != "Daemon reconnect decision" {
			t.Errorf("hit %v title = %q, want %q", hitContents([]acpwire.RecallHit{h}), h.Ref.Title, "Daemon reconnect decision")
		}
	}

	// A context answer carries the title on its own ref and every turn's ref.
	ctxRes, err := sess.RecallContext(context.Background(), res.Hits[0].Ref, "")
	if err != nil {
		t.Fatalf("RecallContext: %v", err)
	}
	if ctxRes.Ref.Title != "Daemon reconnect decision" {
		t.Errorf("context ref title = %q", ctxRes.Ref.Title)
	}
	for _, turn := range ctxRes.Turns {
		if turn.Ref.Title != "Daemon reconnect decision" {
			t.Errorf("context turn title = %q, want %q", turn.Ref.Title, "Daemon reconnect decision")
		}
	}
}

func TestARecallRefWithAnOldTitleStillOpens(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, state := recallSession(t, database, projectID, "s1", clock.tick)
	if err := database.UpdateSessionTitle("s1", "Current title", false); err != nil {
		t.Fatalf("UpdateSessionTitle: %v", err)
	}
	state.AddMessage(session.RoleUser, "the daemon reconnect decision", session.ContentTypePlain)

	res, err := sess.Recall(context.Background(), "daemon reconnect", "")
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if len(res.Hits) != 1 {
		t.Fatalf("hits = %d, want 1", len(res.Hits))
	}
	ref := res.Hits[0].Ref
	ref.Title = "An older title"

	ctxRes, err := sess.RecallContext(context.Background(), ref, "")
	if err != nil {
		t.Fatalf("RecallContext with an old title: %v", err)
	}
	if ctxRes.Ref.Title != "Current title" {
		t.Errorf("context ref title = %q, want the current title", ctxRes.Ref.Title)
	}
	if _, err := sess.RecallQuote(context.Background(), []acpwire.RecallRef{ref}, ""); err != nil {
		t.Fatalf("RecallQuote with an old title: %v", err)
	}
}

func TestRecallWithoutTitlesStillAnswers(t *testing.T) {
	database, projectID := openHistoryTestDB(t)
	clock := newRecallClock()
	sess, state := recallSession(t, database, projectID, "s1", clock.tick)
	if err := database.UpdateSessionTitle("s1", "", false); err != nil {
		t.Fatalf("UpdateSessionTitle: %v", err)
	}
	state.AddMessage(session.RoleUser, "an untitled daemon reconnect note", session.ContentTypePlain)

	res, err := sess.Recall(context.Background(), "daemon reconnect", "")
	if err != nil {
		t.Fatalf("Recall: %v", err)
	}
	if len(res.Hits) != 1 {
		t.Fatalf("hits = %d, want 1", len(res.Hits))
	}
	if res.Hits[0].Ref.Title != "" {
		t.Errorf("title = %q, want empty", res.Hits[0].Ref.Title)
	}
	ctxRes, err := sess.RecallContext(context.Background(), res.Hits[0].Ref, "")
	if err != nil {
		t.Fatalf("RecallContext: %v", err)
	}
	if ctxRes.Ref.Title != "" {
		t.Errorf("context title = %q, want empty", ctxRes.Ref.Title)
	}
}
