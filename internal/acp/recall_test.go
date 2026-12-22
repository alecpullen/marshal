package acp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
)

const recallSessionID = "s-recall"

// startRecallAgent seeds a project DB with live and archived turns, serves the
// recall handlers over a test pipe, and returns the client connection.
func startRecallAgent(t *testing.T, seed func(t *testing.T, database *db.DB, projectID int64, state *session.State)) *rpc.Conn {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "recall.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	projectID, err := database.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := database.CreateSession(recallSessionID, projectID, "recall", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{
		DB:        database,
		SessionID: recallSessionID,
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	_, sess := service.New(service.Deps{State: state, ProjectID: projectID})
	if seed != nil {
		seed(t, database, projectID, state)
	}
	lookup := func(id string) (*service.Session, bool) {
		if id != recallSessionID {
			return nil, false
		}
		return sess, true
	}
	client := startTestAgent(t, func(srv *Server) {
		registerRecall(srv, lookup)
	})
	conn := rpc.NewConn(client, rpc.Handlers{})
	t.Cleanup(func() {
		_ = conn.Close()
		_ = client.Close()
		sess.Release()
	})
	return conn
}

func seedRecallTurns(t *testing.T, database *db.DB, state *session.State) {
	t.Helper()
	now := time.Now().UTC()
	state.AddMessage(session.RoleUser, "recall wire phrase live", session.ContentTypePlain)
	if err := database.BeginGeneration(db.Generation{
		ID: "gen-wire", SessionID: recallSessionID, Seq: 1, StartedAt: now,
	}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}
	if err := database.ArchiveTurns("gen-wire", []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "recall wire phrase first", CreatedAt: now},
		{TurnSeq: 2, Role: "assistant", Content: "recall wire phrase answer", CreatedAt: now},
		{TurnSeq: 3, Role: "user", Content: "recall wire phrase third", CreatedAt: now},
	}, 1024, now); err != nil {
		t.Fatalf("ArchiveTurns: %v", err)
	}
}

func TestRecallRoundTrip(t *testing.T) {
	conn := startRecallAgent(t, func(t *testing.T, database *db.DB, projectID int64, state *session.State) {
		seedRecallTurns(t, database, state)
	})
	ctx := context.Background()

	var res acpwire.RecallResult
	if err := conn.Call(ctx, acpwire.MethodRecall, acpwire.RecallParams{
		SessionID: recallSessionID,
		Query:     "recall wire phrase",
	}, &res); err != nil {
		t.Fatalf("session/recall: %v", err)
	}
	if len(res.Hits) == 0 {
		t.Fatalf("session/recall returned no hits: %+v", res)
	}
	var archived acpwire.RecallHit
	for _, h := range res.Hits {
		if !h.Ref.Live && h.Ref.GenerationID == "gen-wire" {
			archived = h
			break
		}
	}
	if archived.Ref.Role == "" {
		t.Fatalf("no archived hit with a ref: %+v", res.Hits)
	}

	var ctxRes acpwire.RecallContext
	if err := conn.Call(ctx, acpwire.MethodRecallContext, acpwire.RecallContextParams{
		SessionID: recallSessionID,
		Ref:       archived.Ref,
	}, &ctxRes); err != nil {
		t.Fatalf("session/recall_context: %v", err)
	}
	if len(ctxRes.Turns) < 2 {
		t.Fatalf("session/recall_context returned %d turns, want the match and neighbours: %+v", len(ctxRes.Turns), ctxRes.Turns)
	}
	matched := false
	for _, turn := range ctxRes.Turns {
		if turn.Matched && turn.Ref.GenerationID == archived.Ref.GenerationID && turn.Ref.TurnSeq == archived.Ref.TurnSeq {
			matched = true
		}
		if !strings.Contains(turn.Content, "recall wire phrase") {
			t.Errorf("context turn %q does not contain the query phrase", turn.Content)
		}
	}
	if !matched {
		t.Errorf("context does not mark the matched turn: %+v", ctxRes.Turns)
	}

	var quoteRes acpwire.RecallQuoteResult
	if err := conn.Call(ctx, acpwire.MethodRecallQuote, acpwire.RecallQuoteParams{
		SessionID:     recallSessionID,
		Refs:          []acpwire.RecallRef{archived.Ref},
		ExistingDraft: "draft text",
	}, &quoteRes); err != nil {
		t.Fatalf("session/recall_quote: %v", err)
	}
	if !strings.HasPrefix(quoteRes.Text, "draft text") {
		t.Errorf("quote did not keep the draft: %q", quoteRes.Text)
	}
	if !strings.Contains(quoteRes.Text, "[session s-recall · generation 1 · turn ") {
		t.Errorf("quote is missing its citation: %q", quoteRes.Text)
	}
}

func TestRecallUnknownSession(t *testing.T) {
	conn := startRecallAgent(t, nil)
	ctx := context.Background()
	ref := acpwire.RecallRef{SessionID: "nope", Live: true}

	cases := []struct {
		name   string
		method string
		params any
	}{
		{"recall", acpwire.MethodRecall, acpwire.RecallParams{SessionID: "nope", Query: "phrase"}},
		{"context", acpwire.MethodRecallContext, acpwire.RecallContextParams{SessionID: "nope", Ref: ref}},
		{"quote", acpwire.MethodRecallQuote, acpwire.RecallQuoteParams{SessionID: "nope", Refs: []acpwire.RecallRef{ref}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var raw json.RawMessage
			err := conn.Call(ctx, tc.method, tc.params, &raw)
			var jsonErr *rpc.Error
			if !errors.As(err, &jsonErr) || jsonErr.Code != serverError {
				t.Fatalf("%s for unknown session = %v, want a server error", tc.method, err)
			}
		})
	}
}

func TestRecallBlankQueryError(t *testing.T) {
	conn := startRecallAgent(t, nil)
	var raw json.RawMessage
	err := conn.Call(context.Background(), acpwire.MethodRecall, acpwire.RecallParams{
		SessionID: recallSessionID,
		Query:     "   ",
	}, &raw)
	if err == nil {
		t.Fatal("session/recall with a blank query returned no error")
	}
	if len(raw) != 0 {
		t.Errorf("session/recall with a blank query returned %s, want no hits", raw)
	}
}
