package acp

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/verification"
)

// verificationTestCommit is a syntactically full commit id for handler tests
// that never reach git.
const verificationTestCommit = "1111111111111111111111111111111111111111"

// verificationTestConfig is a user config with one profile allowed on root.
func verificationTestConfig(root string) config.Config {
	cfg := config.Default()
	cfg.Verification = config.VerificationConfig{Profiles: []config.VerificationProfileConfig{{
		Name:           "test-profile",
		Command:        []string{"check"},
		Projects:       []string{root},
		TimeoutSeconds: 30,
		Capability:     verification.CapabilityIsolatedCheckout,
	}}}
	return cfg
}

// recordingExecutor answers a fixed evidence without running anything, so the
// handler's refusals and identity binding are what the test observes.
type recordingExecutor struct {
	calls atomic.Int32
	last  verification.RunRequest
}

func (e *recordingExecutor) Capability() verification.Capability {
	return verification.Capability{Name: verification.CapabilityIsolatedCheckout, Available: true, Backend: "restricted"}
}

func (e *recordingExecutor) Run(_ context.Context, req verification.RunRequest) verification.Evidence {
	e.calls.Add(1)
	e.last = req
	return verification.Evidence{
		Verdict:    verification.VerdictPassed,
		ExitReason: verification.ExitReasonPassed,
	}
}

// TestVerificationRunnerSessionRefusals covers the ACP boundary of the runner:
// a viewer connection is refused the method, a request naming a session this
// agent does not own is refused, an untrusted project is refused without
// running anything, and a request supplying an override field is rejected
// strictly. A valid request derives its checkout and project identity from the
// owned session and resolves the profile by digest only.
func TestVerificationRunnerSessionRefusals(t *testing.T) {
	root := t.TempDir()
	cfg := verificationTestConfig(root)
	script := filepath.Join(t.TempDir(), "check.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	lookup := func(string) (string, string, error) { return script, "sha256:exe", nil }
	desc, err := verification.Describe(verification.Profile{
		Name: "test-profile", Argv: []string{"check"}, Projects: []string{root},
		TimeoutSeconds: 30, Capability: verification.CapabilityIsolatedCheckout,
	}, lookup)
	if err != nil {
		t.Fatal(err)
	}

	// A viewer connection is refused session/verification_run and
	// host/verification_profiles.
	h, err := newAgentHost(runConfig{
		startRuntime: func(ctx context.Context, opts ...app.Option) (*app.Runtime, error) {
			return nil, io.EOF
		},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(strings.NewReader(""), io.Discard)
	var alive atomic.Bool
	alive.Store(true)
	cleanup := h.registerHandlers(srv, &alive, h.sink.Notify, true)
	defer cleanup()
	runParams := acpwire.VerificationRunParams{
		SessionID: "sess-1", ItemID: "item-1", EffectID: "publish-1", ApprovalRevision: 1,
		ProfileDigest: desc.Digest, BaseSHA: verificationTestCommit, HeadSHA: verificationTestCommit, TreeSHA: verificationTestCommit,
	}
	raw, _ := json.Marshal(runParams)
	if _, err := srv.handlers[acpwire.MethodSessionVerificationRun](context.Background(), raw); err == nil {
		t.Fatal("a viewer was served session/verification_run")
	}
	if _, err := srv.handlers[acpwire.MethodHostVerificationProfiles](context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Fatal("a viewer was served host/verification_profiles")
	}

	// A request naming a session this agent does not own is refused.
	manager := NewSessionManager(SessionManagerConfig{})
	handler := &VerificationRunHandler{
		manager:        manager,
		lookup:         lookup,
		executor:       func(config.Config) verification.Executor { return &recordingExecutor{} },
		projectTrusted: func(string) (bool, error) { return true, nil },
	}
	other := runParams
	other.SessionID = "not-this-agent"
	raw, _ = json.Marshal(other)
	if _, err := handler.Run(context.Background(), raw); err == nil || !strings.Contains(err.Error(), "sessionId") {
		t.Fatalf("unknown session error = %v", err)
	}

	// A bound session with an untrusted project is refused before any run.
	state := session.New(cfg, root, time.Unix(100, 0), session.Persistence{SessionID: "sess-1"})
	manager.sessions["sess-1"] = &app.Runtime{State: state, WorkingDir: root, Config: cfg}
	untrusted := &VerificationRunHandler{
		manager:        manager,
		lookup:         lookup,
		executor:       func(config.Config) verification.Executor { return &recordingExecutor{} },
		projectTrusted: func(string) (bool, error) { return false, nil },
	}
	raw, _ = json.Marshal(runParams)
	if _, err := untrusted.Run(context.Background(), raw); err == nil || !strings.Contains(err.Error(), "trusted") {
		t.Fatalf("untrusted project error = %v", err)
	}

	// A request that supplies an override field is rejected strictly.
	override := map[string]any{
		"sessionId": "sess-1", "itemId": "item-1", "effectId": "publish-1", "approvalRevision": 1,
		"profileDigest": desc.Digest, "baseSha": verificationTestCommit, "headSha": verificationTestCommit,
		"treeSha": verificationTestCommit, "command": []string{"/bin/sh"},
	}
	raw, _ = json.Marshal(override)
	handler2 := &VerificationRunHandler{
		manager: manager, lookup: lookup,
		executor:       func(config.Config) verification.Executor { return &recordingExecutor{} },
		projectTrusted: func(string) (bool, error) { return true, nil },
	}
	if _, err := handler2.Run(context.Background(), raw); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("override field error = %v", err)
	}

	// A valid request derives the checkout from the owned session and the
	// profile by digest, stamps the identity and returns typed evidence.
	ex := &recordingExecutor{}
	okHandler := &VerificationRunHandler{
		manager:        manager,
		lookup:         lookup,
		executor:       func(config.Config) verification.Executor { return ex },
		projectTrusted: func(string) (bool, error) { return true, nil },
	}
	raw, _ = json.Marshal(runParams)
	out, err := okHandler.Run(context.Background(), raw)
	if err != nil {
		t.Fatalf("valid run: %v", err)
	}
	res, ok := out.(acpwire.VerificationRunResult)
	if !ok {
		t.Fatalf("result = %T", out)
	}
	if res.Evidence.Verdict != verification.VerdictPassed || res.Evidence.ItemID != "item-1" ||
		res.Evidence.EffectID != "publish-1" || res.Evidence.Profile != "test-profile" ||
		res.Evidence.ProfileDigest != desc.Digest || res.Evidence.Phase != "prepublish" {
		t.Fatalf("evidence = %+v", res.Evidence)
	}
	if ex.calls.Load() != 1 {
		t.Fatalf("executor calls = %d, want 1", ex.calls.Load())
	}
	if ex.last.ProjectRoot != root || ex.last.BaseSHA != verificationTestCommit || ex.last.HeadSHA != verificationTestCommit || ex.last.TreeSHA != verificationTestCommit {
		t.Fatalf("executor request = %+v", ex.last)
	}
}
