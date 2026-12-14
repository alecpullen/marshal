package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/rollover"
	"marshal/internal/trust"
)

func TestRolloverPolicyFromConfig(t *testing.T) {
	tests := []struct {
		name   string
		policy string
		want   string
	}{
		{
			name:   "empty defaults to context_percent",
			policy: "",
			want:   rollover.PolicyContextPercent,
		},
		{
			name:   "auto defaults to context_percent",
			policy: "auto",
			want:   rollover.PolicyContextPercent,
		},
		{
			name:   "context_percent passed through",
			policy: "context_percent",
			want:   rollover.PolicyContextPercent,
		},
		{
			name:   "turn_count passed through",
			policy: "turn_count",
			want:   rollover.PolicyTurnCount,
		},
		{
			name:   "unknown policy passed through unchanged",
			policy: "custom_policy",
			want:   "custom_policy",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.RolloverConfig{Policy: tt.policy}
			got := rolloverPolicyFromConfig(cfg)
			if got.Mode != tt.want {
				t.Errorf("rolloverPolicyFromConfig(%q).Mode = %q, want %q", tt.policy, got.Mode, tt.want)
			}
		})
	}
}

func TestRolloverPolicyFromConfig_CopiesThresholds(t *testing.T) {
	cfg := config.RolloverConfig{
		Policy:                  "context_percent",
		ContextPercentThreshold: 70,
		TurnCountThreshold:      40,
	}
	got := rolloverPolicyFromConfig(cfg)
	if got.ContextPercent != 70 {
		t.Errorf("ContextPercent = %d, want 70", got.ContextPercent)
	}
	if got.TurnCount != 40 {
		t.Errorf("TurnCount = %d, want 40", got.TurnCount)
	}
}

func TestRolloverPolicyFromConfig_DefaultsUseThresholds(t *testing.T) {
	cfg := config.RolloverConfig{
		Policy:                  "",
		ContextPercentThreshold: 85,
		TurnCountThreshold:      50,
	}
	got := rolloverPolicyFromConfig(cfg)
	if got.Mode != rollover.PolicyContextPercent {
		t.Errorf("Mode = %q, want %q", got.Mode, rollover.PolicyContextPercent)
	}
	if got.ContextPercent != 85 {
		t.Errorf("ContextPercent = %d, want 85", got.ContextPercent)
	}
	if got.TurnCount != 50 {
		t.Errorf("TurnCount = %d, want 50", got.TurnCount)
	}
}

func TestNewRolloverController_Disabled(t *testing.T) {
	cfg := config.RolloverConfig{Enabled: false}
	ctrl, err := NewRolloverController("sess_test", cfg, nil, false, 0, nil, nil)
	if err != nil {
		t.Fatalf("NewRolloverController disabled: %v", err)
	}
	if ctrl != nil {
		t.Fatal("NewRolloverController with disabled config should return nil")
	}
}

func TestNewRolloverController_Enabled(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}

	database, err := db.Open(db.Path(tmp))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	// Create a project and session so the generation can reference them.
	projectID, err := database.GetOrCreateProject(tmp, "test-project")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	now := time.Unix(100, 0)
	if err := database.CreateSession("sess_test", projectID, "", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	cfg := config.RolloverConfig{
		Enabled: true,
		Policy:  "context_percent",
	}
	ctrl, err := NewRolloverController("sess_test", cfg, database, false, 0, nil, nil)
	if err != nil {
		t.Fatalf("NewRolloverController enabled: %v", err)
	}
	if ctrl == nil {
		t.Fatal("NewRolloverController with enabled config should return non-nil")
	}
	if ctrl.SessionID != "sess_test" {
		t.Errorf("ctrl.SessionID = %q, want %q", ctrl.SessionID, "sess_test")
	}
	if ctrl.Store == nil {
		t.Error("ctrl.Store is nil, expected database")
	}
	if ctrl.Counter == nil {
		t.Error("ctrl.Counter is nil, expected a TokenCounter")
	}
	if ctrl.Digest == nil {
		t.Error("ctrl.Digest is nil, expected a DigestProvider")
	}
}

func TestNewRolloverController_Enabled_SetsModelContextWindow(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}

	database, err := db.Open(db.Path(tmp))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	projectID, err := database.GetOrCreateProject(tmp, "test-project")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	now := time.Unix(100, 0)
	if err := database.CreateSession("sess_test", projectID, "", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	cfg := config.RolloverConfig{
		Enabled: true,
		Policy:  "context_percent",
	}
	// Pass a non-zero model context window and verify it's set on the controller.
	ctrl, err := NewRolloverController("sess_test", cfg, database, false, 128000, nil, nil)
	if err != nil {
		t.Fatalf("NewRolloverController: %v", err)
	}
	if ctrl == nil {
		t.Fatal("expected non-nil controller")
	}
	if ctrl.ModelContextWindow != 128000 {
		t.Errorf("ctrl.ModelContextWindow = %d, want %d", ctrl.ModelContextWindow, 128000)
	}
}

func TestNewRolloverController_StartsGenerationZero(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}

	database, err := db.Open(db.Path(tmp))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	projectID, err := database.GetOrCreateProject(tmp, "test-project")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	now := time.Unix(100, 0)
	if err := database.CreateSession("sess_test", projectID, "", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	cfg := config.RolloverConfig{
		Enabled: true,
		Policy:  "context_percent",
	}
	ctrl, err := NewRolloverController("sess_test", cfg, database, false, 0, nil, nil)
	if err != nil {
		t.Fatalf("NewRolloverController: %v", err)
	}
	if ctrl == nil {
		t.Fatal("expected non-nil controller")
	}

	// Start generation 0.
	ctx := context.Background()
	if err := ctrl.Start(ctx); err != nil {
		t.Fatalf("ctrl.Start: %v", err)
	}

	genID, genSeq, genSeed := ctrl.Current()
	if genID == "" {
		t.Error("generation ID is empty after Start")
	}
	if genSeq != 0 {
		t.Errorf("generation seq = %d, want 0", genSeq)
	}
	if genSeed != "" {
		t.Errorf("generation seed digest = %q, want empty for gen 0", genSeed)
	}

	// Verify the generation was persisted.
	generations, err := database.GenerationsForSession("sess_test")
	if err != nil {
		t.Fatalf("GenerationsForSession: %v", err)
	}
	if len(generations) != 1 {
		t.Fatalf("expected 1 generation, got %d", len(generations))
	}
	if generations[0].Seq != 0 {
		t.Errorf("generation seq = %d, want 0", generations[0].Seq)
	}
	if generations[0].ID != genID {
		t.Errorf("generation ID = %q, want %q", generations[0].ID, genID)
	}
}

func TestNewRolloverController_DisabledNoGenerationRows(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}

	database, err := db.Open(db.Path(tmp))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("migrate db: %v", err)
	}

	projectID, err := database.GetOrCreateProject(tmp, "test-project")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	now := time.Unix(100, 0)
	if err := database.CreateSession("sess_test", projectID, "", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Disabled config: controller is nil, no generation rows created.
	cfg := config.RolloverConfig{Enabled: false}
	ctrl, err := NewRolloverController("sess_test", cfg, database, false, 0, nil, nil)
	if err != nil {
		t.Fatalf("NewRolloverController disabled: %v", err)
	}
	if ctrl != nil {
		t.Fatal("expected nil controller when disabled")
	}

	// Verify no generation rows exist.
	generations, err := database.GenerationsForSession("sess_test")
	if err != nil {
		t.Fatalf("GenerationsForSession: %v", err)
	}
	if len(generations) != 0 {
		t.Fatalf("expected 0 generations when disabled, got %d", len(generations))
	}
}

func TestBuildAgentRunnerWiresRollover(t *testing.T) {
	ctx := context.Background()
	cfg := rolloverTestConfig()
	cfg.Session.Rollover.Enabled = true
	cfg.Session.Rollover.Policy = "context_percent"

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}
	database, err := db.Open(db.Path(tmp))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("migrate db: %v", err)
	}
	projectID, err := database.GetOrCreateProject(tmp, "test")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	now := time.Unix(100, 0)
	if err := database.CreateSession("sess_test", projectID, "", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	state := newTestSessionState(t, cfg)
	// Override the session ID to match the DB session.
	// We need to set it via Persistence since session.New copies it.
	state = session.New(cfg, tmp, time.Unix(100, 0), session.Persistence{DB: database, SessionID: "sess_test"})
	runner, _, _, _, _, _, _, _, _, _, _, _, err := buildAgentRunner(ctx, cfg, state, database, projectID, nil, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("buildAgentRunner: %v", err)
	}
	if runner.Rollover == nil {
		t.Fatal("runner.Rollover is nil, expected non-nil when rollover is enabled")
	}
	if runner.Rollover.Controller == nil {
		t.Fatal("runner.Rollover.Controller is nil")
	}
	if runner.Rollover.State != state {
		t.Fatal("runner.Rollover.State does not match session state")
	}
}

func TestBuildAgentRunnerSkipsRolloverWhenDisabled(t *testing.T) {
	ctx := context.Background()
	cfg := rolloverTestConfig()
	cfg.Session.Rollover.Enabled = false

	state := newTestSessionState(t, cfg)
	runner, _, _, _, _, _, _, _, _, _, _, _, err := buildAgentRunner(ctx, cfg, state, nil, 0, nil, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("buildAgentRunner: %v", err)
	}
	if runner.Rollover != nil {
		t.Fatal("runner.Rollover should be nil when rollover is disabled")
	}
}

// newTestSessionState creates a minimal session.State for testing buildAgentRunner.
func newTestSessionState(t *testing.T, cfg config.Config) *session.State {
	t.Helper()
	return session.New(cfg, t.TempDir(), time.Unix(100, 0), session.Persistence{})
}

// rolloverTestConfig returns a config suitable for buildAgentRunner tests.
// It sets up a mock provider and profile so routing succeeds.
func rolloverTestConfig() config.Config {
	cfg := config.Default()
	cfg.Privacy.RemoteProvidersAllowed = true
	cfg.Providers = map[string]config.ProviderConfig{
		"test-provider": {
			Type:        "openai_compatible",
			BaseURL:     "http://localhost:11434/v1",
			APIKey:      "test-key",
			ToolCalling: true,
		},
	}
	cfg.Models.Default = "test-provider/test-model"
	return cfg
}

func TestBuildAgentRunnerWiresFilesDigestProvider(t *testing.T) {
	ctx := context.Background()
	cfg := rolloverTestConfig()
	cfg.Session.Rollover.Enabled = true
	cfg.Session.Rollover.Policy = "turn_count"
	cfg.Session.Rollover.DigestProvider = "files"

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}
	database, err := db.Open(db.Path(tmp))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	projectID, err := database.GetOrCreateProject(tmp, "test")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := database.CreateSession("sess_test", projectID, "", time.Unix(100, 0)); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	state := session.New(cfg, tmp, time.Unix(100, 0), session.Persistence{DB: database, SessionID: "sess_test"})

	runner, _, _, _, _, _, _, _, _, _, _, _, err := buildAgentRunner(ctx, cfg, state, database, projectID, nil, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("buildAgentRunner: %v", err)
	}
	if runner.Rollover == nil || runner.Rollover.Controller == nil {
		t.Fatal("rollover controller not wired")
	}
	if _, ok := runner.Rollover.Controller.Digest.(*rollover.FilesDigestProvider); !ok {
		t.Fatalf("Digest = %T, want *rollover.FilesDigestProvider", runner.Rollover.Controller.Digest)
	}
}

func TestBuildAgentRunnerDefaultsToLLMSummaryProvider(t *testing.T) {
	ctx := context.Background()
	cfg := rolloverTestConfig()
	cfg.Session.Rollover.Enabled = true
	cfg.Session.Rollover.Policy = "context_percent"
	// DigestProvider unset -> default "llm_summary"

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}
	database, err := db.Open(db.Path(tmp))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	projectID, err := database.GetOrCreateProject(tmp, "test")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := database.CreateSession("sess_test", projectID, "", time.Unix(100, 0)); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	state := session.New(cfg, tmp, time.Unix(100, 0), session.Persistence{DB: database, SessionID: "sess_test"})

	runner, _, _, _, _, _, _, _, _, _, _, _, err := buildAgentRunner(ctx, cfg, state, database, projectID, nil, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("buildAgentRunner: %v", err)
	}
	if runner.Rollover == nil || runner.Rollover.Controller == nil {
		t.Fatal("rollover controller not wired")
	}
	if _, ok := runner.Rollover.Controller.Digest.(*rollover.LLMSummaryProvider); !ok {
		t.Fatalf("Digest = %T, want *rollover.LLMSummaryProvider (default)", runner.Rollover.Controller.Digest)
	}
}

// newRolloverWiringDB opens a migrated project database with one session row,
// which is what the rollover controller archives into.
func newRolloverWiringDB(t *testing.T, sessionID string, now time.Time) (*db.DB, int64, string) {
	t.Helper()
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir .marshal: %v", err)
	}
	database, err := db.Open(db.Path(tmp))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	projectID, err := database.GetOrCreateProject(tmp, "test")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := database.CreateSession(sessionID, projectID, "", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return database, projectID, tmp
}

// TestReloadPreservesHistoryAndGenerationWithRolloverEnabled pins the invariant
// that a config reload is not a new conversation: the live rollover generation
// keeps its row and its boundary, and the transcript the user can see survives.
//
// Before this, every reload built a fresh controller, called Start (inserting a
// second seq=0 row beside the live one) and recorded the newest message as the
// generation boundary — so the very next turn replayed an empty history.
func TestReloadPreservesHistoryAndGenerationWithRolloverEnabled(t *testing.T) {
	ctx := context.Background()
	cfg := rolloverTestConfig()
	cfg.Session.Rollover.Enabled = true
	cfg.Session.Rollover.Policy = "context_percent"

	now := time.Unix(100, 0)
	database, projectID, tmp := newRolloverWiringDB(t, "sess_test", now)

	state := session.New(cfg, tmp, now, session.Persistence{DB: database, SessionID: "sess_test"})
	// Messages the user can already see. They are written before the runner is
	// built, so generation 0 must span all of them.
	state.AddMessage(session.RoleUser, "first question", session.ContentTypePlain)
	state.AddMessage(session.RoleAssistant, "first answer", session.ContentTypeMarkdown)

	runner, reg, swarmRunner, _, _, jobMgr, _, _, _, _, _, _, err := buildAgentRunner(ctx, cfg, state, database, projectID, nil, "", nil, nil, nil, "")
	if err != nil {
		t.Fatalf("buildAgentRunner: %v", err)
	}
	if runner.Rollover == nil || runner.Rollover.Controller == nil {
		t.Fatal("rollover controller not wired")
	}
	t.Cleanup(func() { _ = jobMgr.Shutdown(context.Background()) })

	before := state.Generation()
	if before.ID == "" {
		t.Fatal("generation was not recorded on session state")
	}
	if before.StartMsgID != 0 {
		t.Fatalf("fresh generation StartMsgID = %d, want 0 so existing history replays", before.StartMsgID)
	}
	msgsBefore := len(state.Messages())

	rt := &Runtime{
		Runner:       runner,
		ToolRegistry: reg,
		SwarmRunner:  swarmRunner,
		JobManager:   jobMgr,
		State:        state,
		DB:           database,
		ProjectID:    projectID,
		workCtx:      ctx,
	}

	if err := reloadAgentRuntime(ctx, cfg, rt); err != nil {
		t.Fatalf("reloadAgentRuntime: %v", err)
	}

	after := rt.State.Generation()
	if after != before {
		t.Fatalf("generation after reload = %+v, want the live one %+v", after, before)
	}
	if got := len(rt.State.Messages()); got != msgsBefore {
		t.Fatalf("messages after reload = %d, want %d (a reload must not drop the transcript)", got, msgsBefore)
	}
	if got := rt.State.Generation().StartMsgID; got != 0 {
		t.Fatalf("StartMsgID after reload = %d, want 0 so prior messages stay in history", got)
	}

	// The rebuilt runner must be attached to the same generation, not a new one.
	if rt.Runner.Rollover == nil || rt.Runner.Rollover.Controller == nil {
		t.Fatal("rolled-over runner lost its controller across the reload")
	}
	genID, genSeq, genSeed := rt.Runner.Rollover.Controller.Current()
	if genID != before.ID || genSeq != before.Seq || genSeed != before.SeedDigest {
		t.Fatalf("live controller generation = (%q, %d, %q), want (%q, %d, %q)",
			genID, genSeq, genSeed, before.ID, before.Seq, before.SeedDigest)
	}

	// A reload must never insert a second seq=0 row beside the live one.
	generations, err := database.GenerationsForSession("sess_test")
	if err != nil {
		t.Fatalf("GenerationsForSession: %v", err)
	}
	if len(generations) != 1 {
		t.Fatalf("session has %d generation rows after one reload, want 1", len(generations))
	}
	if generations[0].ID != before.ID || generations[0].Seq != 0 {
		t.Fatalf("persisted generation = (%q, seq %d), want (%q, seq 0)", generations[0].ID, generations[0].Seq, before.ID)
	}
}

// TestResumeExistingSessionRestoresGenerationAndHistory pins the resume path: a
// session reopened from SQLite must come back under the generation its
// transcript was written in, with the generation's own boundary rather than one
// advanced past the loaded messages.
func TestResumeExistingSessionRestoresGenerationAndHistory(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(100, 0)
	const sessionID = "sess_resume"
	database, _, tmp := newRolloverWiringDB(t, sessionID, now)

	// Two persisted messages, then a generation row that opened after them.
	firstID, err := database.SaveMessageWithImages(sessionID, string(session.RoleUser), "first question", string(session.ContentTypePlain), time.Unix(100, 0), "", 0, false, 0, 0, "")
	if err != nil {
		t.Fatalf("SaveMessageWithImages(first): %v", err)
	}
	secondID, err := database.SaveMessageWithImages(sessionID, string(session.RoleAssistant), "first answer", string(session.ContentTypeMarkdown), time.Unix(200, 0), "", 0, true, firstID, 0, "")
	if err != nil {
		t.Fatalf("SaveMessageWithImages(second): %v", err)
	}
	if err := database.SetBranchLeaf(sessionID, secondID); err != nil {
		t.Fatalf("SetBranchLeaf: %v", err)
	}
	const genID = "gen-row-1"
	if err := database.BeginGeneration(db.Generation{
		ID:           genID,
		SessionID:    sessionID,
		Seq:          1,
		StartedAt:    time.Unix(300, 0),
		SeedDigest:   "seed-1",
		DigestSource: "minimal",
	}); err != nil {
		t.Fatalf("BeginGeneration: %v", err)
	}
	_ = database.Close()

	cfg := rolloverTestConfig()
	cfg.Session.Rollover.Enabled = true
	cfg.Session.Rollover.Policy = "context_percent"

	rt, err := StartRuntime(ctx,
		WithWorkingDir(tmp),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithConfigLoader(func(config.LoadOptions) (config.Config, error) { return cfg, nil }),
		WithExistingSession(sessionID),
	)
	if err != nil {
		t.Fatalf("StartRuntime with WithExistingSession: %v", err)
	}
	defer rt.Close(ctx)

	// The loaded transcript is intact. autoloadSkills appends a system message
	// carrying the active skill body after the restore, so the conversation
	// messages are identified by role rather than by total count.
	var conversation []session.Message
	for _, m := range rt.State.Messages() {
		if m.Role == session.RoleUser || m.Role == session.RoleAssistant {
			conversation = append(conversation, m)
		}
	}
	if len(conversation) != 2 {
		t.Fatalf("resumed conversation messages = %d, want 2", len(conversation))
	}
	if conversation[0].Content != "first question" || conversation[1].Content != "first answer" {
		t.Fatalf("resumed conversation = %q / %q, want the persisted pair", conversation[0].Content, conversation[1].Content)
	}

	gen := rt.State.Generation()
	if gen.ID != genID {
		t.Fatalf("resumed generation ID = %q, want %q (the persisted row)", gen.ID, genID)
	}
	if gen.Seq != 1 {
		t.Fatalf("resumed generation Seq = %d, want 1", gen.Seq)
	}
	if gen.SeedDigest != "seed-1" {
		t.Fatalf("resumed generation SeedDigest = %q, want %q", gen.SeedDigest, "seed-1")
	}
	// Both messages predate the generation row, so the boundary is the newest
	// message that the row's digest summarises — not 0 (which would replay
	// archived turns) and not a value past the loaded messages. The boundary is
	// computed before skill autoload appends its system message, so it must be
	// the last conversation message, not the tail of the whole transcript.
	if want := conversation[len(conversation)-1].ID; gen.StartMsgID != want {
		t.Fatalf("resumed StartMsgID = %d, want %d (last message before the generation)", gen.StartMsgID, want)
	}

	// The controller must be attached to the persisted row, not a fresh one.
	if rt.Runner == nil || rt.Runner.Rollover == nil || rt.Runner.Rollover.Controller == nil {
		t.Fatal("resumed session has no rollover controller")
	}
	if gotID, gotSeq, gotSeed := rt.Runner.Rollover.Controller.Current(); gotID != genID || gotSeq != 1 || gotSeed != "seed-1" {
		t.Fatalf("controller generation = (%q, %d, %q), want (%q, 1, %q)", gotID, gotSeq, gotSeed, genID, "seed-1")
	}

	// Resuming must not append a duplicate generation row beside the restored one.
	countDB, err := db.Open(db.Path(tmp))
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer countDB.Close()
	generations, err := countDB.GenerationsForSession(sessionID)
	if err != nil {
		t.Fatalf("GenerationsForSession: %v", err)
	}
	if len(generations) != 1 {
		t.Fatalf("session has %d generation rows after resume, want 1", len(generations))
	}
	if generations[0].ID != genID {
		t.Fatalf("persisted generation = %q, want %q", generations[0].ID, genID)
	}
}
