package session

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/db"
	"marshal/internal/interaction"
)

func interactionState(t *testing.T) *State {
	t.Helper()
	return New(config.Default(), "/repo", time.Unix(100, 0), Persistence{})
}

func TestInteractionSessionAtomicTransitions(t *testing.T) {
	s := interactionState(t)
	st := s.InteractionState()
	if st.Mode != interaction.ModeAct || st.Auto || st.System || st.Revision != 1 {
		t.Fatalf("fresh state = %+v, want act/false/false/1", st)
	}

	ask := interaction.ModeAsk
	next, err := s.ApplyInteraction(interaction.Patch{Mode: &ask})
	if err != nil {
		t.Fatalf("ApplyInteraction(ask): %v", err)
	}
	if next.Mode != interaction.ModeAsk || next.Auto || next.Revision != 2 {
		t.Fatalf("after ask = %+v, want ask/false/2", next)
	}

	on := true
	next, err = s.ApplyInteraction(interaction.Patch{Auto: &on})
	if err != nil {
		t.Fatalf("ApplyInteraction(auto): %v", err)
	}
	if next.Mode != interaction.ModeAct || !next.Auto || next.Revision != 3 {
		t.Fatalf("after auto = %+v, want act/true/3", next)
	}

	next, err = s.ApplyInteraction(interaction.Patch{System: &on})
	if err != nil {
		t.Fatalf("ApplyInteraction(system): %v", err)
	}
	if !next.System || next.Revision != 3 {
		t.Fatalf("after system = %+v, want system/3", next)
	}

	// A no-op patch does not increment the revision.
	next, err = s.ApplyInteraction(interaction.Patch{System: &on})
	if err != nil {
		t.Fatalf("ApplyInteraction(no-op): %v", err)
	}
	if next.Revision != 3 {
		t.Fatalf("no-op revision = %d, want 3", next.Revision)
	}
}

func TestInteractionRevisionDetectsABA(t *testing.T) {
	s := interactionState(t)
	r1 := s.InteractionState().Revision
	ask := interaction.ModeAsk
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatalf("ask: %v", err)
	}
	act := interaction.ModeAct
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &act}); err != nil {
		t.Fatalf("act: %v", err)
	}
	r2 := s.InteractionState().Revision
	if r2 <= r1 {
		t.Fatalf("ABA revision = %d, want > %d", r2, r1)
	}
}

func TestInteractionOverrideSurvivesUnrelatedRebase(t *testing.T) {
	s := interactionState(t)
	ask := interaction.ModeAsk
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatalf("ask: %v", err)
	}
	cfg := config.Default() // configured pair unchanged (act/false)
	next, err := s.RebaseInteractionConfig(cfg)
	if err != nil {
		t.Fatalf("RebaseInteractionConfig: %v", err)
	}
	if next.Mode != interaction.ModeAsk {
		t.Fatalf("rebased mode = %q, want ask (override survives)", next.Mode)
	}
}

func TestInteractionConfiguredAutoChangeClearsTupleOverride(t *testing.T) {
	s := interactionState(t)
	ask := interaction.ModeAsk
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatalf("ask: %v", err)
	}
	cfg := config.Default()
	cfg.Agent.Auto = true // configured pair changes to act/true
	next, err := s.RebaseInteractionConfig(cfg)
	if err != nil {
		t.Fatalf("RebaseInteractionConfig: %v", err)
	}
	if next.Mode != interaction.ModeAct || !next.Auto {
		t.Fatalf("rebased = %+v, want act/true (override dropped)", next)
	}
}

func TestInteractionInvalidRebasePreservesState(t *testing.T) {
	s := interactionState(t)
	before := s.InteractionState()
	cfg := config.Default()
	cfg.Agent.Mode = "bogus"
	if _, err := s.RebaseInteractionConfig(cfg); err == nil {
		t.Fatal("RebaseInteractionConfig accepted an invalid tuple")
	}
	after := s.InteractionState()
	if after != before {
		t.Fatalf("failed rebase changed state: %+v -> %+v", before, after)
	}
}

func TestInteractionNewAndResumeResetGrants(t *testing.T) {
	s := interactionState(t)
	if s.InteractionState().System {
		t.Fatal("fresh state has System on")
	}
	if s.InteractionState().Revision != 1 {
		t.Fatalf("fresh revision = %d, want 1", s.InteractionState().Revision)
	}
	s.SetSystemAccess(true)
	// A new conversation (resume) starts with no grants.
	s2 := interactionState(t)
	if s2.InteractionState().System {
		t.Fatal("resumed state restored a System grant")
	}
	if s2.InteractionState().Revision != 1 {
		t.Fatalf("resumed revision = %d, want 1", s2.InteractionState().Revision)
	}
}

func TestInteractionWorkspaceInvalidatesRevision(t *testing.T) {
	s := interactionState(t)
	r1 := s.InteractionState().Revision
	s.SetWorkspace(Workspace{ProjectRoot: "/repo", ActiveRoot: "/repo/wt"})
	r2 := s.InteractionState().Revision
	if r2 <= r1 {
		t.Fatalf("workspace change revision = %d, want > %d", r2, r1)
	}
	// Re-setting the same active root does not invalidate.
	s.SetWorkspace(Workspace{ProjectRoot: "/repo", ActiveRoot: "/repo/wt"})
	if got := s.InteractionState().Revision; got != r2 {
		t.Fatalf("unchanged workspace revision = %d, want %d", got, r2)
	}
}

// interactionStore is a temporary database with one session row. Opening it
// again calls New on the same row, standing in for a restart.
type interactionStore struct {
	t         *testing.T
	db        *db.DB
	sessionID string
	logger    *slog.Logger
}

func newInteractionStore(t *testing.T) *interactionStore {
	t.Helper()
	conn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	projectID, err := conn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	sessionID := "interaction-session"
	if err := conn.CreateSession(sessionID, projectID, "test", time.Now().UTC()); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	return &interactionStore{
		t:         t,
		db:        conn,
		sessionID: sessionID,
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func (f *interactionStore) open(cfg config.Config) *State {
	f.t.Helper()
	return New(cfg, "/repo", time.Unix(100, 0), Persistence{DB: f.db, SessionID: f.sessionID, Logger: f.logger})
}

func actDefaults() config.Config { return config.Default() }

func askDefaults() config.Config {
	cfg := config.Default()
	cfg.Agent.Mode = interaction.ModeAsk
	cfg.Agent.Auto = false
	return cfg
}

func autoDefaults() config.Config {
	cfg := config.Default()
	cfg.Agent.Mode = interaction.ModeAct
	cfg.Agent.Auto = true
	return cfg
}

func TestInteractionRestoresAsk(t *testing.T) {
	store := newInteractionStore(t)
	s := store.open(actDefaults())
	ask := interaction.ModeAsk
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatal(err)
	}
	re := store.open(actDefaults())
	if got := re.InteractionState(); got.Mode != interaction.ModeAsk || got.Auto || got.Verify || got.System {
		t.Fatalf("reopened state = %+v, want ask with no modifiers", got)
	}
}

func TestInteractionRestoresAct(t *testing.T) {
	store := newInteractionStore(t)
	s := store.open(askDefaults())
	act := interaction.ModeAct
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &act}); err != nil {
		t.Fatal(err)
	}
	re := store.open(askDefaults())
	if got := re.InteractionState(); got.Mode != interaction.ModeAct || got.Auto || got.System {
		t.Fatalf("reopened state = %+v, want act with Auto and System off", got)
	}
}

func TestInteractionRestoreKeepsAChosenDefault(t *testing.T) {
	store := newInteractionStore(t)
	s := store.open(actDefaults())
	act := interaction.ModeAct
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &act}); err != nil {
		t.Fatal(err)
	}
	re := store.open(askDefaults())
	if got := re.InteractionState(); got.Mode != interaction.ModeAct {
		t.Fatalf("reopened state = %+v, want act kept over the new Ask default", got)
	}
}

func TestInteractionRestoreNeverAddsAuto(t *testing.T) {
	t.Run("act with auto on restores auto off", func(t *testing.T) {
		store := newInteractionStore(t)
		s := store.open(actDefaults())
		on := true
		if _, err := s.ApplyInteraction(interaction.Patch{Auto: &on}); err != nil {
			t.Fatal(err)
		}
		re := store.open(actDefaults())
		if got := re.InteractionState(); got.Mode != interaction.ModeAct || got.Auto || got.System {
			t.Fatalf("reopened state = %+v, want act with Auto off", got)
		}
	})
	t.Run("chosen auto off stays off under auto default", func(t *testing.T) {
		store := newInteractionStore(t)
		s := store.open(autoDefaults())
		off := false
		if _, err := s.ApplyInteraction(interaction.Patch{Auto: &off}); err != nil {
			t.Fatal(err)
		}
		re := store.open(autoDefaults())
		if got := re.InteractionState(); got.Mode != interaction.ModeAct || got.Auto || got.System {
			t.Fatalf("reopened state = %+v, want Auto off", got)
		}
	})
	t.Run("auto on and default on restores on", func(t *testing.T) {
		store := newInteractionStore(t)
		s := store.open(autoDefaults())
		on := true
		if _, err := s.ApplyInteraction(interaction.Patch{Auto: &on}); err != nil {
			t.Fatal(err)
		}
		re := store.open(autoDefaults())
		if got := re.InteractionState(); got.Mode != interaction.ModeAct || !got.Auto || !got.System {
			t.Fatalf("reopened state = %+v, want act with Auto and System on", got)
		}
	})
}

func TestInteractionRestoreDropsSystem(t *testing.T) {
	store := newInteractionStore(t)
	s := store.open(actDefaults())
	ask := interaction.ModeAsk
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatal(err)
	}
	on := true
	if _, err := s.ApplyInteraction(interaction.Patch{System: &on}); err != nil {
		t.Fatal(err)
	}
	re := store.open(actDefaults())
	if got := re.InteractionState(); got.Mode != interaction.ModeAsk || got.System {
		t.Fatalf("reopened state = %+v, want ask with System off", got)
	}
}

func TestInteractionRestoresVerifyWithAsk(t *testing.T) {
	store := newInteractionStore(t)
	s := store.open(actDefaults())
	ask := interaction.ModeAsk
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatal(err)
	}
	on := true
	if _, err := s.ApplyInteraction(interaction.Patch{Verify: &on}); err != nil {
		t.Fatal(err)
	}
	re := store.open(actDefaults())
	if got := re.InteractionState(); got.Mode != interaction.ModeAsk || !got.Verify {
		t.Fatalf("reopened state = %+v, want ask with Verify on", got)
	}
	act := interaction.ModeAct
	if _, err := re.ApplyInteraction(interaction.Patch{Mode: &act}); err != nil {
		t.Fatal(err)
	}
	re2 := store.open(actDefaults())
	if got := re2.InteractionState(); got.Mode != interaction.ModeAct || got.Verify {
		t.Fatalf("reopened state after Act = %+v, want act with Verify off", got)
	}
}

func TestInteractionRestoreUnset(t *testing.T) {
	store := newInteractionStore(t)
	_ = store.open(actDefaults())
	re := store.open(askDefaults())
	if got := re.InteractionState(); got.Mode != interaction.ModeAsk || got.Auto || got.Verify || got.System {
		t.Fatalf("unset reopened state = %+v, want the Ask default", got)
	}
}

func TestInteractionConfigChangeForgetsTheStoredMode(t *testing.T) {
	store := newInteractionStore(t)
	s := store.open(actDefaults())
	ask := interaction.ModeAsk
	if _, err := s.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatal(err)
	}
	changed := autoDefaults() // act/true differs from the act/false baseline
	if _, err := s.RebaseInteractionConfig(changed); err != nil {
		t.Fatal(err)
	}
	re := store.open(changed)
	if got := re.InteractionState(); got.Mode != interaction.ModeAct || !got.Auto {
		t.Fatalf("reopened state = %+v, want the configured act/true", got)
	}
}

func TestInteractionDamagedStoredModeOpensInAsk(t *testing.T) {
	t.Run("not json", func(t *testing.T) {
		store := newInteractionStore(t)
		if _, err := store.db.SQLDB().Exec(
			`INSERT INTO session_state (session_id, key, value) VALUES (?, 'session_interaction', ?)`,
			store.sessionID, "not json",
		); err != nil {
			t.Fatal(err)
		}
		re := store.open(actDefaults())
		if got := re.InteractionState(); got.Mode != interaction.ModeAsk || got.Auto || got.Verify || got.System {
			t.Fatalf("reopened state = %+v, want ask with no modifiers", got)
		}
	})
	t.Run("unknown mode", func(t *testing.T) {
		store := newInteractionStore(t)
		if err := store.db.SaveSessionInteraction(store.sessionID, db.SessionInteraction{Mode: "banana", Auto: true, Verify: true}); err != nil {
			t.Fatal(err)
		}
		re := store.open(actDefaults())
		if got := re.InteractionState(); got.Mode != interaction.ModeAsk || got.Auto || got.Verify || got.System {
			t.Fatalf("reopened state = %+v, want ask with no modifiers", got)
		}
	})
}

func TestSessionRuleChangeInvalidatesAccessRevision(t *testing.T) {
	s := interactionState(t)
	r1 := s.InteractionState().Revision
	s.AddSessionRule("git status")
	r2 := s.InteractionState().Revision
	if r2 <= r1 {
		t.Fatalf("session-rule revision = %d, want > %d", r2, r1)
	}
}
