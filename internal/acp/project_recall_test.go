package acp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/db"
)

// seedProjectRecallDB writes one closed conversation (and its archived
// rollover) into root's project database. Nothing is left running.
func seedProjectRecallDB(t *testing.T, root string, seed func(database *db.DB, projectID int64)) {
	t.Helper()
	path := db.Path(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	database, err := db.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	projectID, err := database.GetOrCreateProject(root, filepath.Base(root))
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if seed != nil {
		seed(database, projectID)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func seedClosedRecallConversation(t *testing.T, database *db.DB, projectID int64) {
	t.Helper()
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	if err := database.CreateSession("closed", projectID, "closed", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := database.SaveMessage("closed", "user", "project recall quartz decision", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage user: %v", err)
	}
	if _, err := database.SaveMessage("closed", "assistant", "project recall quartz answer", "plain", now, "", 0, true, 0); err != nil {
		t.Fatalf("SaveMessage assistant: %v", err)
	}
	if err := database.BeginGeneration(db.Generation{
		ID: "gen-closed", SessionID: "closed", Seq: 1, StartedAt: now,
	}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}
	if err := database.ArchiveTurns("gen-closed", []db.ArchivedTurn{
		{TurnSeq: 1, Role: "user", Content: "project recall quartz archived", CreatedAt: now},
		{TurnSeq: 2, Role: "assistant", Content: "project recall quartz archived answer", CreatedAt: now},
	}, 1024, now); err != nil {
		t.Fatalf("ArchiveTurns: %v", err)
	}
}

// startProjectRecallHost serves the host's handlers over a pipe for either a
// driver or a viewer connection, with no runtime ever startable.
func startProjectRecallHost(t *testing.T, root string, viewer bool) (*rpc.Conn, *agentHost, *atomic.Int64) {
	t.Helper()
	var starts atomic.Int64
	h, err := newAgentHost(runConfig{
		startRuntime: func(ctx context.Context, opts ...app.Option) (*app.Runtime, error) {
			starts.Add(1)
			return nil, errors.New("no runtime in project recall tests")
		},
		logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		projectRoot: root,
		dataDir:     t.TempDir(),
	})
	if err != nil {
		t.Fatalf("newAgentHost: %v", err)
	}
	client, agent := rpc.Pipe()
	srv := NewServer(agent, agent, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	srv.MaxLineBytes = rpc.MaxFrameBytes
	var alive atomic.Bool
	alive.Store(true)
	cleanup := h.registerHandlers(srv, &alive, h.sink.Notify, viewer)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ctx)
	}()
	conn := rpc.NewConn(client, rpc.Handlers{})
	t.Cleanup(func() {
		_ = conn.Close()
		cancel()
		cleanup()
		_ = agent.Close()
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the project recall server did not stop")
		}
	})
	return conn, h, &starts
}

func TestProjectRecallDriverNeedsNoSession(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	seedProjectRecallDB(t, root, func(database *db.DB, projectID int64) {
		seedClosedRecallConversation(t, database, projectID)
	})
	conn, host, starts := startProjectRecallHost(t, root, false)
	ctx := context.Background()

	if got := len(host.liveRuntimes()); got != 0 {
		t.Fatalf("live runtimes before search = %d, want 0", got)
	}

	var res acpwire.RecallResult
	if err := conn.Call(ctx, acpwire.MethodProjectRecall, acpwire.ProjectRecallParams{
		Query: "  project recall quartz  ",
	}, &res); err != nil {
		t.Fatalf("project/recall: %v", err)
	}
	if len(res.Unavailable) != 0 {
		t.Errorf("Unavailable = %v, want none", res.Unavailable)
	}
	if res.Total != 4 || len(res.Hits) != 4 {
		t.Fatalf("Total = %d, hits = %d, want 4: %+v", res.Total, len(res.Hits), res.Hits)
	}
	var archived acpwire.RecallHit
	for _, h := range res.Hits {
		if h.Ref.GenerationID == "gen-closed" && h.Ref.TurnSeq == 1 {
			archived = h
		}
	}
	if archived.Ref.SessionID == "" {
		t.Fatalf("archived hit missing: %+v", res.Hits)
	}

	var ctxRes acpwire.RecallContext
	if err := conn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref: archived.Ref,
	}, &ctxRes); err != nil {
		t.Fatalf("project/recall_context: %v", err)
	}
	if len(ctxRes.Turns) < 2 || !ctxRes.Turns[0].Matched {
		t.Fatalf("context = %+v, want the matched turn and its neighbour", ctxRes.Turns)
	}

	// Expanding from that same source keeps the session, corpus and generation.
	edge := ctxRes.Ref
	var more acpwire.RecallContext
	if err := conn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref:      archived.Ref,
		Edge:     &edge,
		LoadMore: "after",
	}, &more); err != nil {
		t.Fatalf("project/recall_context expand: %v", err)
	}
	if len(more.Turns) != 1 || more.Turns[0].Matched {
		t.Errorf("expanded context = %+v, want the following turn", more.Turns)
	}

	if starts.Load() != 0 {
		t.Errorf("startRuntime called %d times, want 0", starts.Load())
	}
	if got := len(host.liveRuntimes()); got != 0 {
		t.Errorf("live runtimes after search = %d, want 0", got)
	}
	if _, ok := host.manager.Get("closed"); ok {
		t.Error("a runtime was selected for the closed conversation")
	}

	// An absent store answers empty and complete rather than an error.
	emptyRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	emptyConn, _, emptyStarts := startProjectRecallHost(t, emptyRoot, false)
	var empty acpwire.RecallResult
	if err := emptyConn.Call(ctx, acpwire.MethodProjectRecall, acpwire.ProjectRecallParams{
		Query: "anything",
	}, &empty); err != nil {
		t.Fatalf("project/recall on absent store: %v", err)
	}
	if empty.Total != 0 || len(empty.Hits) != 0 || len(empty.Unavailable) != 0 {
		t.Errorf("absent store result = %+v, want empty and complete", empty)
	}
	if emptyStarts.Load() != 0 {
		t.Errorf("absent store started %d runtimes", emptyStarts.Load())
	}
}

func TestProjectRecallDriverRefusesViewerAndForeignRef(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	seedProjectRecallDB(t, root, func(database *db.DB, projectID int64) {
		seedClosedRecallConversation(t, database, projectID)
	})
	otherRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks other: %v", err)
	}
	seedProjectRecallDB(t, otherRoot, func(database *db.DB, projectID int64) {
		now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
		if err := database.CreateSession("s-other", projectID, "other", now); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if _, err := database.SaveMessage("s-other", "user", "other project secret", "plain", now, "", 0, false, 0); err != nil {
			t.Fatalf("SaveMessage: %v", err)
		}
	})

	// A viewer connection is refused both project recall methods.
	viewerConn, _, viewerStarts := startProjectRecallHost(t, root, true)
	ctx := context.Background()
	var viewerRes acpwire.RecallResult
	if err := viewerConn.Call(ctx, acpwire.MethodProjectRecall, acpwire.ProjectRecallParams{
		Query: "project recall quartz",
	}, &viewerRes); err == nil || !strings.Contains(err.Error(), "a viewer connection cannot start or load a session") {
		t.Fatalf("viewer project/recall = %v, want the viewer's lifecycle refusal", err)
	}
	var viewerCtx acpwire.RecallContext
	if err := viewerConn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref: acpwire.RecallRef{SessionID: "closed", MessageID: 1, Role: "user", Live: true},
	}, &viewerCtx); err == nil || !strings.Contains(err.Error(), "a viewer connection cannot start or load a session") {
		t.Fatalf("viewer project/recall_context = %v, want the viewer's lifecycle refusal", err)
	}
	if viewerStarts.Load() != 0 {
		t.Errorf("viewer refusal started %d runtimes", viewerStarts.Load())
	}

	// The driver serves its own project and refuses a foreign reference with
	// the coded unavailable error and no transcript text.
	driverConn, _, _ := startProjectRecallHost(t, root, false)
	foreign := acpwire.RecallRef{SessionID: "s-other", MessageID: 1, Role: "user", Live: true}
	var foreignCtx acpwire.RecallContext
	err = driverConn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref: foreign,
	}, &foreignCtx)
	var coded *acpwire.Error
	if !errors.As(err, &coded) || coded.Code != acpwire.CodeRecallSourceUnavailable {
		t.Fatalf("foreign ref err = %v, want %s", err, acpwire.CodeRecallSourceUnavailable)
	}
	if len(foreignCtx.Turns) != 0 || strings.Contains(coded.Message, "secret") {
		t.Errorf("foreign ref returned content: %+v %q", foreignCtx, coded.Message)
	}
	if err.Error() != "" && strings.Contains(err.Error(), "other project secret") {
		t.Errorf("foreign ref error leaked text: %v", err)
	}

	// A ref from this project opens, and its edge must stay in that same
	// session, corpus and generation.
	var search acpwire.RecallResult
	if err := driverConn.Call(ctx, acpwire.MethodProjectRecall, acpwire.ProjectRecallParams{
		Query: "project recall quartz archived",
	}, &search); err != nil {
		t.Fatalf("project/recall: %v", err)
	}
	if len(search.Hits) == 0 {
		t.Fatal("no archived hit to inspect")
	}
	ref := search.Hits[0].Ref
	var center acpwire.RecallContext
	if err := driverConn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref: ref,
	}, &center); err != nil {
		t.Fatalf("project/recall_context: %v", err)
	}
	// Centered inspection refuses an edge.
	var got acpwire.RecallContext
	if err := driverConn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref:  ref,
		Edge: &center.Ref,
	}, &got); err == nil {
		t.Error("centered inspection with an edge returned no error")
	}
	// Expansion refuses a missing edge and an invalid direction.
	if err := driverConn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref:      ref,
		LoadMore: "after",
	}, &got); err == nil {
		t.Error("expansion without an edge returned no error")
	}
	if err := driverConn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref:      ref,
		Edge:     &center.Ref,
		LoadMore: "sideways",
	}, &got); err == nil {
		t.Error("expansion with an invalid direction returned no error")
	}
	// An edge from another session or another generation is unavailable.
	wrongSession := center.Ref
	wrongSession.SessionID = "s-other"
	err = driverConn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref:      ref,
		Edge:     &wrongSession,
		LoadMore: "after",
	}, &got)
	if !errors.As(err, &coded) || coded.Code != acpwire.CodeRecallSourceUnavailable {
		t.Errorf("cross-session edge err = %v, want %s", err, acpwire.CodeRecallSourceUnavailable)
	}
	wrongGen := center.Ref
	wrongGen.GenerationSeq = 9
	err = driverConn.Call(ctx, acpwire.MethodProjectRecallContext, acpwire.ProjectRecallContextParams{
		Ref:      ref,
		Edge:     &wrongGen,
		LoadMore: "after",
	}, &got)
	if !errors.As(err, &coded) || coded.Code != acpwire.CodeRecallSourceUnavailable {
		t.Errorf("cross-generation edge err = %v, want %s", err, acpwire.CodeRecallSourceUnavailable)
	}
	if len(got.Turns) != 0 {
		t.Errorf("rejected edge returned turns: %+v", got.Turns)
	}
}
