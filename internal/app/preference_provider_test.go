package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/agent"
	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/contextpack"
	"marshal/internal/db"
	"marshal/internal/llm/schema"
	"marshal/internal/preferences"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
	"marshal/internal/trust"
)

// stubAppPreferenceLedger is a preferences.Ledger whose Active call answers
// the scripted records or error.
type stubAppPreferenceLedger struct {
	records []preferences.Record
	err     error
}

var _ preferences.Ledger = (*stubAppPreferenceLedger)(nil)

func (s *stubAppPreferenceLedger) HostID() string { return "host-1" }

func (s *stubAppPreferenceLedger) List(context.Context) ([]preferences.Record, error) {
	return nil, nil
}

func (s *stubAppPreferenceLedger) Active(context.Context) ([]preferences.Record, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.records, nil
}

func (s *stubAppPreferenceLedger) Propose(context.Context, preferences.ProposeInput) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func (s *stubAppPreferenceLedger) ProposalFor(context.Context, int64, string, string, int) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func (s *stubAppPreferenceLedger) CreateManual(context.Context, string) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func (s *stubAppPreferenceLedger) Edit(context.Context, string, int64, string) (preferences.Record, error) {
	return preferences.Record{}, nil
}

func (s *stubAppPreferenceLedger) Approve(context.Context, preferences.ApproveInput) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func (s *stubAppPreferenceLedger) Dismiss(context.Context, string, int64) (preferences.Record, error) {
	return preferences.Record{}, nil
}

func (s *stubAppPreferenceLedger) Forget(context.Context, string, int64) (preferences.Record, error) {
	return preferences.Record{}, nil
}

func (s *stubAppPreferenceLedger) Convert(context.Context, int64, int64, string) (preferences.Record, bool, error) {
	return preferences.Record{}, false, nil
}

func TestLedgerProviderMapsActivePreferences(t *testing.T) {
	ledger := &stubAppPreferenceLedger{records: []preferences.Record{
		{
			ID: "a1", State: preferences.StateActive, Origin: preferences.OriginManual,
			Text: "Prefer terse answers", Rationale: "do not render this",
			Revision: 1, CreatedAt: time.Unix(100, 0).UTC(), UpdatedAt: time.Unix(100, 0).UTC(),
		},
		{
			ID: "a2", State: preferences.StateActive, Origin: preferences.OriginReflection,
			Text: "Prefer package tests first", Rationale: "do not render this either",
			Revision: 2, CreatedAt: time.Unix(101, 0).UTC(), UpdatedAt: time.Unix(101, 0).UTC(),
		},
	}}
	notes, err := newLedgerPreferenceProvider(ledger).Preferences(context.Background())
	if err != nil {
		t.Fatalf("Preferences: %v", err)
	}
	if len(notes) != 2 {
		t.Fatalf("notes = %+v, want 2", notes)
	}
	if notes[0].Text != "Prefer terse answers" || notes[1].Text != "Prefer package tests first" {
		t.Fatalf("notes = %+v, want the active rows in order", notes)
	}
	if strings.Contains(notes[0].Text, "do not render") || strings.Contains(notes[1].Text, "do not render") {
		t.Fatalf("a rationale reached the snapshot notes: %+v", notes)
	}
}

func TestLedgerProviderReturnsTheLedgerError(t *testing.T) {
	sentinel := errors.New("ledger locked")
	ledger := &stubAppPreferenceLedger{err: sentinel}
	notes, err := newLedgerPreferenceProvider(ledger).Preferences(context.Background())
	if !errors.Is(err, sentinel) {
		t.Fatalf("Preferences error = %v, want %v", err, sentinel)
	}
	if len(notes) != 0 {
		t.Fatalf("notes = %+v, want none on error", notes)
	}
	if got := preferenceProviderFor(nil); got != nil {
		t.Fatalf("preferenceProviderFor(nil) = %#v, want a nil provider", got)
	}
}

func TestNoLedgerLeavesEveryTurnRunning(t *testing.T) {
	tmp := t.TempDir()
	// Make the host-local ledger path impossible to open: the preferences
	// directory name is a regular file, so MkdirAll fails and Open returns an
	// error. The data dir itself still serves trust and images.
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dataDir, "preferences"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MARSHAL_DATA_DIR", dataDir)

	ctx := context.Background()
	rt, err := StartRuntime(ctx,
		WithWorkingDir(tmp),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithConfigLoader(func(config.LoadOptions) (config.Config, error) {
			return nativeToolAgentConfig("mock"), nil
		}),
	)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	defer rt.Close(ctx)
	if rt.preferencesLedger != nil {
		t.Fatalf("preferencesLedger = %#v, want nil when opening failed", rt.preferencesLedger)
	}
	if rt.Runner == nil {
		t.Fatal("rt.Runner = nil")
	}
	if rt.Runner.PreferenceProvider != nil {
		t.Fatalf("runner PreferenceProvider = %#v, want nil with no ledger", rt.Runner.PreferenceProvider)
	}

	scripted := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"done","action":{"type":"final","content":"Done."}}`,
	}}
	route, _, rerr := rt.Runner.RouteResolver.Resolve("question")
	if rerr != nil {
		t.Fatalf("resolve route: %v", rerr)
	}
	route.Preset.Model = "test-model"
	rt.Runner.Provider = scripted
	rt.Runner.Model = "test-model"
	rt.Runner.RouteResolver = &staticRouteResolver{route: route, provider: scripted}
	rt.Runner.SetForceClass(string(agent.ClassQuestion))

	if _, err := rt.Runner.RunTask(ctx, "do the work"); err != nil {
		t.Fatalf("RunTask with no preference ledger failed: %v", err)
	}
	if len(scripted.Requests) == 0 {
		t.Fatal("the turn made no model request")
	}
	for _, req := range scripted.Requests {
		for _, msg := range req.Messages {
			if strings.Contains(msg.Content, "Personal preferences") {
				t.Fatalf("a preferences section reached a request with no ledger:\n%s", msg.Content)
			}
		}
	}
	for _, s := range rt.State.ContextPack().Sections {
		if s.Kind == contextpack.SectionPreferences {
			t.Fatalf("a preferences section entered the pack with no ledger: %+v", s)
		}
	}
	if err := rt.State.PreferenceSnapshotError(); err != nil {
		t.Fatalf("PreferenceSnapshotError = %v, want nil", err)
	}
}

func TestPreferenceInferenceSettingReachesReflect(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "enabled", false: "disabled"}[enabled], func(t *testing.T) {
			database, err := db.Open(":memory:")
			if err != nil {
				t.Fatalf("open db: %v", err)
			}
			t.Cleanup(func() { _ = database.Close() })
			if err := database.Migrate(); err != nil {
				t.Fatalf("migrate: %v", err)
			}
			projectID, err := database.GetOrCreateProject("/repo", "repo")
			if err != nil {
				t.Fatalf("project: %v", err)
			}
			const sessionID = "s1"
			if err := database.CreateSession(sessionID, projectID, "reflect", time.Unix(100, 0)); err != nil {
				t.Fatalf("create session: %v", err)
			}
			logger := slog.New(slog.NewTextHandler(io.Discard, nil))
			state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{DB: database, SessionID: sessionID, Logger: logger})
			state.SetActiveRoute(session.RouteInfo{Provider: "test", Model: "reflection-model"})
			state.AddMessage(session.RoleUser, "q", session.ContentTypePlain)
			state.AddMessageFinal(session.RoleAssistant, "a", session.ContentTypeMarkdown)

			var captured schema.ChatRequest
			providerStub := &agenttest.ScriptedProvider{
				Responses: []string{`{"lessons":[]}`},
				OnChat: func(_ int, req schema.ChatRequest) {
					captured = req
				},
			}
			runner := agent.NewRunner(providerStub, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "reflection-model")
			cfg := config.Default()
			cfg.Learning.PreferenceInference = enabled
			rt := &Runtime{Config: cfg, State: state, Runner: runner}
			deps := service.Deps{State: state, ProjectID: projectID}
			bindTurnDeps(&deps, rt)
			_, sess := service.New(deps)
			if _, err := sess.Reflect(context.Background()); err != nil {
				t.Fatalf("Reflect: %v", err)
			}
			if providerStub.Calls != 1 {
				t.Fatalf("provider calls = %d, want 1", providerStub.Calls)
			}
			var system string
			if len(captured.Messages) > 0 {
				system = captured.Messages[0].Content
			}
			mentions := strings.Contains(system, "possible_preferences")
			if mentions != enabled {
				t.Fatalf("setting %v: request mentions possible_preferences = %v:\n%s", enabled, mentions, system)
			}
			raw, err := json.Marshal(captured)
			if err != nil {
				t.Fatalf("marshal request: %v", err)
			}
			if strings.Contains(string(raw), "possible_preferences") != enabled {
				t.Fatalf("setting %v: captured request preference guidance mismatch: %s", enabled, raw)
			}
		})
	}
}
