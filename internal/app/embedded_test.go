package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/trust"
)

func TestNewEmbeddedResolvesOptionsOnce(t *testing.T) {
	// Regression test for F-BUG-154: options must be applied exactly once, by
	// NewEmbedded, not once there and again in each Start.
	applyCount := 0
	customOpt := func(opts *options) {
		applyCount++
	}

	embedded, err := NewEmbedded(context.Background(),
		WithNow(func() time.Time { return time.Unix(100, 0) }),
		WithConfigLoader(func(config.LoadOptions) (config.Config, error) {
			return config.Default(), nil
		}),
		WithWorkingDir(t.TempDir()),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		customOpt,
	)
	if err != nil {
		t.Fatalf("NewEmbedded() error = %v", err)
	}
	defer embedded.Close(context.Background())
	if applyCount != 1 {
		t.Fatalf("option applied %d times, want 1", applyCount)
	}

	ctx := context.Background()
	rt, err := embedded.Start(ctx)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	embedded.Resume(rt.SessionID)
	rt, err = embedded.Start(ctx)
	if err != nil {
		t.Fatalf("Start() after Resume() error = %v", err)
	}
	if err := embedded.Finish(nil); err != nil {
		t.Fatalf("Finish() error = %v", err)
	}
	if applyCount != 1 {
		t.Fatalf("option applied %d times over start/resume/start, want 1", applyCount)
	}
}

// TestEmbeddedKeepsSessionHookDecisionsAcrossReload pins that the runtime a
// trust reload builds adopts the embedded session's session-only hook
// decisions instead of dropping them with the old state.
func TestEmbeddedKeepsSessionHookDecisionsAcrossReload(t *testing.T) {
	embedded, err := NewEmbedded(context.Background(),
		WithNow(func() time.Time { return time.Unix(100, 0) }),
		WithConfigLoader(func(config.LoadOptions) (config.Config, error) {
			cfg := config.Default()
			cfg.Skills.Autoload = nil
			return cfg, nil
		}),
		WithWorkingDir(t.TempDir()),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
	)
	if err != nil {
		t.Fatalf("NewEmbedded: %v", err)
	}
	defer embedded.Close(context.Background())
	ctx := context.Background()
	rt, err := embedded.Start(ctx)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	key := trust.HookKey{Source: "project", ID: "fmt"}
	if err := rt.State.HookSession().Decide(map[trust.HookKey]trust.HookReview{
		key: {Fingerprint: "fp", Approved: true},
	}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	embedded.Resume(rt.SessionID)
	rt, err = embedded.Start(ctx)
	if err != nil {
		t.Fatalf("Start after Resume: %v", err)
	}
	got, ok := rt.State.HookSession().Lookup(key)
	if !ok || !got.Approved || got.Fingerprint != "fp" {
		t.Fatalf("session hook decision lost across runtime replacement: %+v (present %v)", got, ok)
	}

	// Revoking trust on the runtime drops the adopted pointer without closing
	// the embedded set: the next Start still adopts the same live set.
	rt.State.SetTrusted(false)
	if err := embedded.hookSession.Decide(map[trust.HookKey]trust.HookReview{
		key: {Fingerprint: "fp", Approved: true},
	}); err != nil {
		t.Fatalf("trust revocation closed the embedded hook session: %v", err)
	}
	embedded.Resume(rt.SessionID)
	rt, err = embedded.Start(ctx)
	if err != nil {
		t.Fatalf("Start after trust revocation: %v", err)
	}
	if got, ok := rt.State.HookSession().Lookup(key); !ok || !got.Approved {
		t.Fatalf("session hook decision lost across trust revocation: %+v (present %v)", got, ok)
	}

	// Opening a different conversation starts a fresh session-only set, so
	// one conversation's grants cannot authorise hooks in another.
	previous := embedded.hookSession
	embedded.Resume("other-session")
	if embedded.hookSession == previous {
		t.Fatal("Resume of another session kept the previous session's hook decisions")
	}
	if err := previous.Decide(map[trust.HookKey]trust.HookReview{
		key: {Fingerprint: "fp", Approved: true},
	}); !errors.Is(err, trust.ErrHookSessionClosed) {
		t.Fatalf("previous session hook set was not closed: %v", err)
	}
	if got, ok := embedded.hookSession.Lookup(key); ok {
		t.Fatalf("session hook decision leaked into another conversation: %+v", got)
	}

	// A cancelled trust request must not record its selections, matching the
	// runtime path's context guard.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := embedded.applyTrustWithHooks(cancelled, trust.DecisionTrustPermanent, []acpwire.HookSelection{
		{Source: "project", ID: "fmt", Fingerprint: "fp", Decision: "approve"},
	}); err == nil {
		t.Fatal("applyTrustWithHooks with a cancelled context returned nil")
	}
	// A trust decision with no live runtime is an error, not a silent success.
	if err := (&Embedded{}).applyTrustWithHooks(ctx, trust.DecisionTrustPermanent, nil); err == nil {
		t.Fatal("applyTrustWithHooks without a runtime returned nil")
	}
	if err := embedded.Finish(nil); err != nil {
		t.Fatalf("Finish: %v", err)
	}
}

// TestEmbeddedNewSessionRotatesSessionHooks pins that an in-place /new starts
// a fresh session-only hook set: grants from the previous conversation do not
// leak into the new one, and approvals recorded on the replacement state
// survive the trust reload that follows (the reload adopts the same set).
func TestEmbeddedNewSessionRotatesSessionHooks(t *testing.T) {
	cfg := nativeToolAgentConfig("fixture")
	cfg.Skills.Autoload = nil
	embedded, err := NewEmbedded(context.Background(),
		WithNow(func() time.Time { return time.Unix(100, 0) }),
		WithConfigLoader(func(config.LoadOptions) (config.Config, error) {
			return cfg, nil
		}),
		WithWorkingDir(t.TempDir()),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
	)
	if err != nil {
		t.Fatalf("NewEmbedded: %v", err)
	}
	defer embedded.Close(context.Background())
	ctx := context.Background()
	rt, err := embedded.Start(ctx)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	oldKey := trust.HookKey{Source: "project", ID: "old"}
	if err := rt.State.HookSession().Decide(map[trust.HookKey]trust.HookReview{
		oldKey: {Fingerprint: "fp-old", Approved: true},
	}); err != nil {
		t.Fatalf("Decide old: %v", err)
	}
	previous := embedded.hookSession

	// /new replaces the conversation in place through the seam's NewSession.
	deps := embedded.SessionDeps(ctx)
	newState, err := deps.NewSession("")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if embedded.hookSession == previous {
		t.Fatal("/new kept the previous conversation's session hook set")
	}
	if err := previous.Decide(map[trust.HookKey]trust.HookReview{
		oldKey: {Fingerprint: "fp-old", Approved: true},
	}); !errors.Is(err, trust.ErrHookSessionClosed) {
		t.Fatalf("previous session hook set was not closed: %v", err)
	}
	if _, ok := newState.HookSession().Lookup(oldKey); ok {
		t.Fatal("a session-only grant leaked into the new conversation")
	}

	// A session-only approval recorded on the replacement state (as the trust
	// screen's ApplyTrustWithHooks does after /new) is the embedded set, so
	// the trust reload's Start adopts it rather than overwriting it.
	newKey := trust.HookKey{Source: "project", ID: "new"}
	if err := newState.HookSession().Decide(map[trust.HookKey]trust.HookReview{
		newKey: {Fingerprint: "fp-new", Approved: true},
	}); err != nil {
		t.Fatalf("Decide new: %v", err)
	}
	embedded.Resume(rt.SessionID)
	rt, err = embedded.Start(ctx)
	if err != nil {
		t.Fatalf("Start after Resume: %v", err)
	}
	if got, ok := rt.State.HookSession().Lookup(newKey); !ok || !got.Approved {
		t.Fatalf("session approval recorded after /new was lost on reload: %+v (present %v)", got, ok)
	}
	if _, ok := rt.State.HookSession().Lookup(oldKey); ok {
		t.Fatal("a grant from the previous conversation survived the /new reload")
	}
	if err := embedded.Finish(nil); err != nil {
		t.Fatalf("Finish: %v", err)
	}
}

// TestServiceDepsServesTheRuntime pins what the runtime hands the client
// seam's service: the runtime's state, tools, reload path and work, and no
// trust prompt of its own (P3 R1).
func TestServiceDepsServesTheRuntime(t *testing.T) {
	ctx := context.Background()
	cfg := nativeToolAgentConfig("service-deps")
	// The default autoload injects a skill body into a fresh session; opt out
	// so the fixture stays about the service's deps.
	cfg.Skills.Autoload = nil
	work := t.TempDir()

	rt, err := StartRuntime(ctx,
		WithWorkingDir(work),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithConfigLoader(func(config.LoadOptions) (config.Config, error) { return cfg, nil }),
	)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	defer rt.Close(ctx)
	if rt.Runner == nil {
		t.Fatal("the fixture provider was not built")
	}

	deps := rt.ServiceDeps(ctx)
	if deps.State != rt.State {
		t.Fatal("the deps do not serve the runtime's state")
	}
	if names, ok := deps.Tools(); !ok || len(names) == 0 {
		t.Fatalf("Tools() = %v, %v, want the runtime's tool names", names, ok)
	}
	if deps.ReloadConfig == nil || deps.ReloadLayers == nil {
		t.Fatal("the deps carry no reload path")
	}
	if deps.TrustRefresh == nil {
		t.Fatal("the deps carry no trust refresh")
	}
	if deps.Work == nil {
		t.Fatal("the deps serve no work for a running provider")
	}
	// The startup trust prompt and its decision belong to the embedding.
	if deps.TrustPrompt != "" {
		t.Fatalf("ServiceDeps set the trust prompt to %q", deps.TrustPrompt)
	}
	if deps.DecideTrust != nil {
		t.Fatal("ServiceDeps set the trust decision")
	}
	host, sess := service.New(deps)
	if host == nil || sess == nil || sess.State() != rt.State {
		t.Fatal("the service over the runtime's deps does not serve its state")
	}

	// The bounded read-only repository view /learn inspects is wired over the
	// runtime's workspace root, through the native tools' own path resolution.
	if deps.LearnLearner == nil {
		t.Fatal("the deps serve no /learn repository view")
	}
	if err := os.WriteFile(filepath.Join(work, "learn-note.md"), []byte("a learned line\n"), 0o644); err != nil {
		t.Fatalf("write workspace file: %v", err)
	}
	learner := deps.LearnLearner()
	if learner == nil {
		t.Fatal("LearnLearner returned nil for a configured workspace root")
	}
	excerpt, err := learner.ReadFile("learn-note.md", 1, 1)
	if err != nil {
		t.Fatalf("ReadFile over the learned workspace: %v", err)
	}
	if !strings.Contains(excerpt.Text, "a learned line") {
		t.Fatalf("excerpt = %q, want the workspace file's line", excerpt.Text)
	}

	// A runtime whose provider build failed serves no work, as providerReady
	// decides.
	deadRT, err := StartRuntime(ctx,
		WithWorkingDir(t.TempDir()),
		WithHomeDir(t.TempDir()),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithConfigLoader(func(config.LoadOptions) (config.Config, error) { return config.Default(), nil }),
	)
	if err != nil {
		t.Fatalf("StartRuntime without a provider: %v", err)
	}
	defer deadRT.Close(ctx)
	if n, ok := deadRT.State.Notice(); !ok || n.Category != session.NoticeProvider {
		t.Fatalf("the provider-less runtime recorded notice %+v, want a provider notice", n)
	}
	if deadDeps := deadRT.ServiceDeps(ctx); deadDeps.Work != nil {
		t.Fatal("the deps serve work without a provider")
	}
}
