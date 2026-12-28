package acp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/ocr"
	"marshal/web/bridge/contract"
)

// ocrTestHarness is one host with an injected OCR seam: a fake runner, a fake
// secret lookup and the user-global config it reads. Nothing touches an
// installed OCR binary, the host environment or a provider.
type ocrTestHarness struct {
	host   *agentHost
	driver map[string]Handler
	viewer map[string]Handler

	runs     atomic.Int64
	lastReq  ocr.Request
	runMu    sync.Mutex
	runReply ocr.Result
	runErr   error

	lookupCalls atomic.Int64
	secret      string
}

func newOCRTestHarness(t *testing.T, cfg config.Config, project string, restrict bool) *ocrTestHarness {
	t.Helper()
	h := &ocrTestHarness{secret: "sk-test-secret"}
	deps := &ocrDeps{
		load: func() (config.Config, error) { return cfg, nil },
		lookup: func(name string) (string, bool) {
			h.lookupCalls.Add(1)
			if name == "OCR_TEST_KEY" {
				return h.secret, true
			}
			return "", false
		},
		run: func(ctx context.Context, req ocr.Request) (ocr.Result, error) {
			h.runs.Add(1)
			h.runMu.Lock()
			h.lastReq = req
			reply, err := h.runReply, h.runErr
			h.runMu.Unlock()
			return reply, err
		},
	}
	host, err := newAgentHost(runConfig{
		startRuntime: func(ctx context.Context, opts ...app.Option) (*app.Runtime, error) {
			return &app.Runtime{}, nil
		},
		logger:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		dataDir:         t.TempDir(),
		projectRoot:     project,
		restrictViewers: restrict,
		ocr:             deps,
	})
	if err != nil {
		t.Fatalf("newAgentHost: %v", err)
	}
	h.host = host
	h.driver = handlersFor(t, host, false)
	h.viewer = handlersFor(t, host, true)
	return h
}

// startOCRServer serves the OCR host's handlers over a real rpc connection, so a
// test can drive $/cancel_request through the server's dispatch path.
func startOCRServer(t *testing.T, h *ocrTestHarness) *rpc.Conn {
	t.Helper()
	client, agent := rpc.Pipe()
	srv := NewServer(agent, agent, WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))))
	srv.MaxLineBytes = rpc.MaxFrameBytes
	var alive atomic.Bool
	alive.Store(true)
	cleanup := h.host.registerHandlers(srv, &alive, h.host.sink.Notify, false)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		cleanup()
		_ = agent.Close()
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the OCR server did not stop")
		}
	})
	return rpc.NewConn(client, rpc.Handlers{})
}

func handlersFor(t *testing.T, h *agentHost, viewer bool) map[string]Handler {
	t.Helper()
	srv := NewServer(strings.NewReader(""), io.Discard)
	var alive atomic.Bool
	alive.Store(true)
	cleanup := h.registerHandlers(srv, &alive, h.sink.Notify, viewer)
	t.Cleanup(cleanup)
	return srv.handlers
}

func ocrFileSHA(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ocrFixture is a configured profile over a trusted project and a Git
// checkout directory, with a pinned binary that still matches its digest.
type ocrFixture struct {
	project     string
	checkout    string
	binary      string
	cfg         config.Config
	spec        ocr.ProfileSpec
	digest      string
	base        string
	head        string
	sessionID   string
	boundWorker string
}

func newOCRFixture(t *testing.T) *ocrFixture {
	t.Helper()
	project := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(project); err == nil {
		project = resolved
	}
	checkout := t.TempDir()
	if err := os.Mkdir(filepath.Join(checkout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	binary := filepath.Join(binDir, "ocr")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	profile := config.OCRProfileConfig{
		Binary:       binary,
		BinarySHA256: ocrFileSHA(t, binary),
		Version:      "1.0.0",
		Provider:     "local",
		Model:        "test-model",
		Endpoint:     "http://127.0.0.1:9/v1",
		SecretEnv:    "OCR_TEST_KEY",
		Projects:     []string{project},
	}
	cfg := config.Default()
	cfg.OCR.Profiles = map[string]config.OCRProfileConfig{"local": profile}
	spec := ocr.ProfileSpec{
		Alias:        "local",
		Binary:       profile.Binary,
		BinarySHA256: profile.BinarySHA256,
		Version:      profile.Version,
		Provider:     profile.Provider,
		Model:        profile.Model,
		Endpoint:     profile.Endpoint,
		SecretEnv:    profile.SecretEnv,
		Rule:         profile.Rule,
		RuleSHA256:   profile.RuleSHA256,
		Projects:     profile.Projects,
	}
	return &ocrFixture{
		project:     project,
		checkout:    checkout,
		binary:      binary,
		cfg:         cfg,
		spec:        spec,
		digest:      spec.Digest(),
		base:        strings.Repeat("a", 40),
		head:        strings.Repeat("b", 40),
		sessionID:   "sess-ocr-1",
		boundWorker: "worker-1",
	}
}

// addSession inserts a live session into the host, with the given mode and
// workspace root, and optionally binds it for OCR review.
func (f *ocrFixture) addSession(t *testing.T, h *ocrTestHarness, id, root string, mode interaction.Mode, bind bool) {
	t.Helper()
	cfg := config.Default()
	cfg.Agent.Mode = mode
	st := session.New(cfg, root, time.Unix(100, 0), session.Persistence{SessionID: id})
	h.host.manager.sessions[id] = &app.Runtime{SessionID: id, State: st}
	if bind {
		h.host.ocr.bind(id, acpwire.OCRWorkerBinding{Project: f.project, Worker: f.boundWorker})
	}
}

func ocrReviewParamsJSON(t *testing.T, p acpwire.OCRReviewParams) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (f *ocrFixture) reviewParams(session string) acpwire.OCRReviewParams {
	return acpwire.OCRReviewParams{
		SessionID:  session,
		EffectID:   "effect-1",
		Profile:    "local",
		Digest:     f.digest,
		Base:       f.base,
		Head:       f.head,
		Background: "Approved requirements and reviewer instructions.",
	}
}

func TestOCRDriver(t *testing.T) {
	t.Run("profile inspection returns safe descriptors and never contacts a provider", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)

		out, err := h.driver[acpwire.MethodHostOCRProfiles](context.Background(), json.RawMessage(`{}`))
		if err != nil {
			t.Fatalf("host/ocr_profiles: %v", err)
		}
		res, ok := out.(acpwire.OCRProfilesResult)
		if !ok {
			t.Fatalf("result = %T, want acpwire.OCRProfilesResult", out)
		}
		if len(res.Profiles) != 1 {
			t.Fatalf("profiles = %+v, want one", res.Profiles)
		}
		d := res.Profiles[0]
		if d.Alias != "local" || d.Digest != f.digest {
			t.Fatalf("descriptor = %+v", d)
		}
		if d.Origin != "http://127.0.0.1:9" {
			t.Fatalf("origin = %q, want the destination origin only", d.Origin)
		}
		if d.Model != "test-model" || d.Version != "1.0.0" || !d.Available {
			t.Fatalf("descriptor = %+v, want available local model", d)
		}
		if h.runs.Load() != 0 {
			t.Fatalf("profile inspection invoked the runner %d times", h.runs.Load())
		}
	})

	t.Run("viewer is refused and the methods stay off the container list", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, true)

		for _, method := range []string{acpwire.MethodHostOCRProfiles, acpwire.MethodSessionOCRReview} {
			handler, ok := h.viewer[method]
			if !ok {
				t.Fatalf("viewer registers no handler for %s: it must refuse it explicitly", method)
			}
			_, err := handler(context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID)))
			if err == nil {
				t.Fatalf("a viewer connection served %s", method)
			}
			for _, m := range contract.ContainerViewerMethods {
				if m == method {
					t.Fatalf("contract.ContainerViewerMethods holds %s", method)
				}
			}
		}
		if h.runs.Load() != 0 {
			t.Fatalf("a viewer invoked the runner %d times", h.runs.Load())
		}
	})

	t.Run("a valid reviewer session mirrors the D3 result", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, true)
		h.runReply = ocr.Result{
			State:         ocr.StateComplete,
			RunID:         "run-1",
			EngineVersion: "1.0.0",
			Provider:      "local",
			Model:         "test-model",
			SessionID:     "ocr-session-1",
			Coverage: ocr.Coverage{
				Selected:       2,
				Completed:      2,
				CompletedPaths: []string{"a.go", "b.go"},
				ExcludedPaths:  []string{"vendor/x.go"},
			},
			ElapsedMS: 1234,
			Usage:     ocr.Usage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15},
			Findings: []ocr.Finding{{
				ID: "f1", Severity: ocr.SeverityHigh, Category: "bug", Path: "a.go",
				StartLine: 1, EndLine: 2, Explanation: "boom",
			}},
		}

		out, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID)))
		if err != nil {
			t.Fatalf("session/ocr_review: %v", err)
		}
		res, ok := out.(acpwire.OCRReviewResult)
		if !ok {
			t.Fatalf("result = %T, want acpwire.OCRReviewResult", out)
		}
		if res.State != string(ocr.StateComplete) || res.ReasonCode != "" {
			t.Fatalf("state/reason = %q/%q", res.State, res.ReasonCode)
		}
		if res.EngineVersion != "1.0.0" || res.Provider != "local" || res.Model != "test-model" || res.OCRSessionID != "ocr-session-1" {
			t.Fatalf("identity fields = %+v", res)
		}
		if res.Coverage.Selected != 2 || res.Coverage.Completed != 2 || len(res.Coverage.CompletedPaths) != 2 {
			t.Fatalf("coverage = %+v", res.Coverage)
		}
		if len(res.Coverage.ExcludedPaths) != 1 || res.Coverage.ExcludedPaths[0] != "vendor/x.go" {
			t.Fatalf("excluded paths = %v", res.Coverage.ExcludedPaths)
		}
		if res.Usage.TotalTokens != 15 || res.ElapsedMS != 1234 {
			t.Fatalf("usage/elapsed = %+v/%d", res.Usage, res.ElapsedMS)
		}
		if len(res.Findings) != 1 || res.Findings[0].ID != "f1" || res.Findings[0].Severity != string(ocr.SeverityHigh) || res.Findings[0].Explanation != "boom" {
			t.Fatalf("findings = %+v", res.Findings)
		}
		if h.runs.Load() != 1 {
			t.Fatalf("runner calls = %d, want 1", h.runs.Load())
		}
		req := h.lastReq
		if req.Root != f.checkout {
			t.Fatalf("runner root = %q, want the live session checkout %q", req.Root, f.checkout)
		}
		if req.Base != f.base || req.Head != f.head || req.Background != "Approved requirements and reviewer instructions." {
			t.Fatalf("runner request = %+v", req)
		}
		if req.Profile.SecretRef != "sk-test-secret" {
			t.Fatalf("runner profile secret = %q, want the resolved secret", req.Profile.SecretRef)
		}
		if req.Profile.BinaryPath != f.binary || req.Profile.BinarySHA256 != f.spec.BinarySHA256 {
			t.Fatalf("runner profile = %+v", req.Profile)
		}
	})

	t.Run("spawn binds project and worker through trusted control metadata", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		cfgAsk := config.Default()
		cfgAsk.Agent.Mode = interaction.ModeAsk
		h.host.manager.start = func(ctx context.Context, opts ...app.Option) (*app.Runtime, error) {
			st := session.New(cfgAsk, f.checkout, time.Unix(100, 0), session.Persistence{SessionID: "sess-spawned"})
			return &app.Runtime{SessionID: "sess-spawned", State: st}, nil
		}
		params, _ := json.Marshal(map[string]any{
			"cwd":        f.checkout,
			"mcpServers": []any{},
			"ocrWorker":  map[string]any{"project": f.project, "worker": f.boundWorker},
		})
		if _, err := h.driver["session/new"](context.Background(), params); err != nil {
			t.Fatalf("session/new with ocrWorker: %v", err)
		}
		if _, ok := h.host.ocr.binding("sess-spawned"); !ok {
			t.Fatal("session/new did not record the OCR worker binding")
		}
		h.runReply = ocr.Result{State: ocr.StateSkipped}
		if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams("sess-spawned"))); err != nil {
			t.Fatalf("review on the bound session: %v", err)
		}
		if h.runs.Load() != 1 {
			t.Fatalf("runner calls = %d, want 1", h.runs.Load())
		}
	})

	t.Run("no invocation on an unknown session", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams("missing"))); err == nil {
			t.Fatal("review on an unknown session succeeded")
		}
		if h.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times on an unknown session", h.runs.Load())
		}
	})

	t.Run("no invocation on an ordinary unbound session", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, false)
		if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID))); err == nil {
			t.Fatal("review on an unbound session succeeded")
		}
		if h.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times on an unbound session", h.runs.Load())
		}
	})

	t.Run("no invocation on an untrusted project", func(t *testing.T) {
		f := newOCRFixture(t)
		untrusted := t.TempDir()
		if resolved, err := filepath.EvalSymlinks(untrusted); err == nil {
			untrusted = resolved
		}
		if err := os.MkdirAll(filepath.Join(untrusted, ".marshal"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(untrusted, ".marshal", "config.toml"), []byte("[project]\nname = \"x\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		profile := f.cfg.OCR.Profiles["local"]
		profile.Projects = []string{untrusted}
		cfg.OCR.Profiles = map[string]config.OCRProfileConfig{"local": profile}
		h := newOCRTestHarness(t, cfg, untrusted, false)
		h.host.manager.sessions[f.sessionID] = &app.Runtime{SessionID: f.sessionID, State: session.New(func() config.Config {
			c := config.Default()
			c.Agent.Mode = interaction.ModeAsk
			return c
		}(), f.checkout, time.Unix(100, 0), session.Persistence{SessionID: f.sessionID})}
		h.host.ocr.bind(f.sessionID, acpwire.OCRWorkerBinding{Project: untrusted, Worker: f.boundWorker})

		if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID))); err == nil {
			t.Fatal("review on an untrusted project succeeded")
		}
		if h.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times on an untrusted project", h.runs.Load())
		}
	})

	t.Run("no invocation on non-Ask mode", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAct, true)
		if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID))); err == nil {
			t.Fatal("review in Act mode succeeded")
		}
		if h.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times outside Ask mode", h.runs.Load())
		}
	})

	t.Run("no invocation on a wrong digest", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, true)
		p := f.reviewParams(f.sessionID)
		p.Digest = strings.Repeat("0", 64)
		if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, p)); err == nil {
			t.Fatal("review with a wrong digest succeeded")
		}
		if h.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times with a wrong digest", h.runs.Load())
		}
	})

	t.Run("no invocation on a revoked grant", func(t *testing.T) {
		f := newOCRFixture(t)
		other := t.TempDir()
		if resolved, err := filepath.EvalSymlinks(other); err == nil {
			other = resolved
		}
		cfg := config.Default()
		profile := f.cfg.OCR.Profiles["local"]
		profile.Projects = []string{other}
		cfg.OCR.Profiles = map[string]config.OCRProfileConfig{"local": profile}
		// The grant's digest changes with the allowed project list; send the
		// current one so only the revoked grant refuses the dispatch.
		spec := f.spec
		spec.Projects = []string{other}
		h := newOCRTestHarness(t, cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, true)
		p := f.reviewParams(f.sessionID)
		p.Digest = spec.Digest()
		if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, p)); err == nil {
			t.Fatal("review with a revoked grant succeeded")
		}
		if h.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times with a revoked grant", h.runs.Load())
		}
	})

	t.Run("no invocation on an unsupported workspace", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		plain := t.TempDir() // no .git: not a Git checkout
		f.addSession(t, h, f.sessionID, plain, interaction.ModeAsk, true)
		if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID))); err == nil {
			t.Fatal("review on an unsupported workspace succeeded")
		}
		if h.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times on an unsupported workspace", h.runs.Load())
		}

		// A containerized agent host is unsupported initially.
		hc := newOCRTestHarness(t, f.cfg, f.project, true)
		f.addSession(t, hc, f.sessionID, f.checkout, interaction.ModeAsk, true)
		if _, err := hc.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID))); err == nil {
			t.Fatal("review on a containerized host succeeded")
		}
		if hc.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times on a containerized host", hc.runs.Load())
		}
	})

	t.Run("rejects extra fields, path inputs and noncanonical SHAs", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, true)

		cases := map[string]json.RawMessage{
			"extra root field": json.RawMessage(`{"sessionId":"` + f.sessionID + `","effectId":"e","profile":"local","digest":"` + f.digest + `","base":"` + f.base + `","head":"` + f.head + `","root":"/tmp"}`),
			"extra path field": json.RawMessage(`{"sessionId":"` + f.sessionID + `","effectId":"e","profile":"local","digest":"` + f.digest + `","base":"` + f.base + `","head":"` + f.head + `","path":"a.go"}`),
			"uppercase sha":    json.RawMessage(`{"sessionId":"` + f.sessionID + `","effectId":"e","profile":"local","digest":"` + f.digest + `","base":"` + strings.ToUpper(f.base) + `","head":"` + f.head + `"}`),
			"short sha":        json.RawMessage(`{"sessionId":"` + f.sessionID + `","effectId":"e","profile":"local","digest":"` + f.digest + `","base":"abcd","head":"` + f.head + `"}`),
			"uppercase digest": json.RawMessage(`{"sessionId":"` + f.sessionID + `","effectId":"e","profile":"local","digest":"` + strings.ToUpper(f.digest) + `","base":"` + f.base + `","head":"` + f.head + `"}`),
		}
		for name, raw := range cases {
			if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), raw); err == nil {
				t.Errorf("%s: review succeeded", name)
			}
		}
		// A profiles call carrying a path is refused the same way.
		if _, err := h.driver[acpwire.MethodHostOCRProfiles](context.Background(), json.RawMessage(`{"path":"/tmp"}`)); err == nil {
			t.Error("host/ocr_profiles with a path input succeeded")
		}
		if h.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times for invalid params", h.runs.Load())
		}
	})
}

// TestTwoReviewsRunOneAfterTheOther proves multiple ACP children share one host
// OCR slot through the OS lock: while one agent host runs a review a second
// child sharing the same private state directory waits for the slot, invokes
// no runner, propagates cancellation, and runs as soon as the first releases.
func TestTwoReviewsRunOneAfterTheOther(t *testing.T) {
	probe, perr := ocr.AcquireLease(context.Background(), filepath.Join(t.TempDir(), "probe"), 1)
	if perr != nil {
		if ocr.CodeOf(perr) == ocr.CodeUnsupportedPlatform {
			t.Skip("advisory file locks unsupported on this platform")
		}
		t.Fatalf("lease probe: %v", perr)
	}
	_ = probe.Release()

	f := newOCRFixture(t)
	leaseDir := filepath.Join(t.TempDir(), "ocr")
	first := newOCRTestHarness(t, f.cfg, f.project, false)
	second := newOCRTestHarness(t, f.cfg, f.project, false)
	first.host.ocr.leaseDir = leaseDir
	second.host.ocr.leaseDir = leaseDir
	first.host.ocr.leaseSlots = 1
	second.host.ocr.leaseSlots = 1
	f.addSession(t, first, f.sessionID, f.checkout, interaction.ModeAsk, true)
	f.addSession(t, second, f.sessionID, f.checkout, interaction.ModeAsk, true)

	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	first.host.ocr.run = func(ctx context.Context, req ocr.Request) (ocr.Result, error) {
		first.runs.Add(1)
		once.Do(func() { close(started) })
		<-release
		return ocr.Result{State: ocr.StateComplete}, nil
	}
	second.runReply = ocr.Result{State: ocr.StateComplete}

	done := make(chan error, 1)
	go func() {
		_, err := first.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID)))
		done <- err
	}()
	<-started

	// The second review waits its turn instead of giving up busy.
	secondDone := make(chan error, 1)
	go func() {
		_, err := second.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID)))
		secondDone <- err
	}()
	time.Sleep(150 * time.Millisecond)
	if second.runs.Load() != 0 {
		t.Fatalf("a waiting child invoked the runner %d times", second.runs.Load())
	}

	// Cancellation ends the wait promptly.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := second.driver[acpwire.MethodSessionOCRReview](ctx, ocrReviewParamsJSON(t, f.reviewParams(f.sessionID))); err == nil {
		t.Fatal("a cancelled review succeeded")
	}
	if second.runs.Load() != 0 {
		t.Fatalf("a cancelled review invoked the runner %d times", second.runs.Load())
	}

	// Once the holder finishes and releases, the waiting review runs.
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first review: %v", err)
	}
	if err := <-secondDone; err != nil {
		t.Fatalf("waiting review: %v", err)
	}
	if second.runs.Load() != 1 {
		t.Fatalf("waiting review runner calls = %d, want 1", second.runs.Load())
	}
}

// TestTwoReviewsRunTogether proves two reviews on one host get OCR at the same
// time: with the default slots, two hosts sharing a lease directory both start
// their runner before either is released.
func TestTwoReviewsRunTogether(t *testing.T) {
	probe, perr := ocr.AcquireLease(context.Background(), filepath.Join(t.TempDir(), "probe"), ocr.MaxHostRuns)
	if perr != nil {
		if ocr.CodeOf(perr) == ocr.CodeUnsupportedPlatform {
			t.Skip("advisory file locks unsupported on this platform")
		}
		t.Fatalf("lease probe: %v", perr)
	}
	_ = probe.Release()

	f := newOCRFixture(t)
	leaseDir := filepath.Join(t.TempDir(), "ocr")
	first := newOCRTestHarness(t, f.cfg, f.project, false)
	second := newOCRTestHarness(t, f.cfg, f.project, false)
	first.host.ocr.leaseDir = leaseDir
	second.host.ocr.leaseDir = leaseDir
	f.addSession(t, first, f.sessionID, f.checkout, interaction.ModeAsk, true)
	f.addSession(t, second, f.sessionID, f.checkout, interaction.ModeAsk, true)

	started := make(chan struct{}, 2)
	release := make(chan struct{})
	blockingRun := func(h *ocrTestHarness) func(context.Context, ocr.Request) (ocr.Result, error) {
		return func(ctx context.Context, req ocr.Request) (ocr.Result, error) {
			h.runs.Add(1)
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
				return ocr.Result{State: ocr.StateUnavailable, ReasonCode: ocr.CodeCancelled}, ctx.Err()
			}
			return ocr.Result{State: ocr.StateComplete}, nil
		}
	}
	first.host.ocr.run = blockingRun(first)
	second.host.ocr.run = blockingRun(second)

	errc := make(chan error, 2)
	for _, h := range []*ocrTestHarness{first, second} {
		go func(h *ocrTestHarness) {
			_, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID)))
			errc <- err
		}(h)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			close(release)
			t.Fatalf("only %d of 2 reviews started before either was released", i)
		}
	}
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-errc; err != nil {
			t.Fatalf("review %d: %v", i, err)
		}
	}
	if first.runs.Load() != 1 || second.runs.Load() != 1 {
		t.Fatalf("runner calls = %d and %d, want 1 each", first.runs.Load(), second.runs.Load())
	}
}

// TestOCRCancelRequest proves $/cancel_request ends an in-flight OCR review:
// the runner's context ends, the review returns, and the host lease is
// released so the next item's review is not refused busy.
func TestOCRCancelRequest(t *testing.T) {
	f := newOCRFixture(t)
	h := newOCRTestHarness(t, f.cfg, f.project, false)
	f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, true)

	started := make(chan struct{})
	ended := make(chan struct{})
	var once sync.Once
	h.host.ocr.run = func(ctx context.Context, req ocr.Request) (ocr.Result, error) {
		h.runs.Add(1)
		blocked := false
		once.Do(func() {
			blocked = true
			close(started)
		})
		if !blocked {
			return ocr.Result{State: ocr.StateComplete}, nil
		}
		<-ctx.Done()
		close(ended)
		return ocr.Result{State: ocr.StateUnavailable, ReasonCode: ocr.CodeCancelled}, context.Canceled
	}
	conn := startOCRServer(t, h)
	defer conn.Close()

	raw, err := json.Marshal(f.reviewParams(f.sessionID))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	callDone := make(chan error, 1)
	go func() {
		callDone <- conn.Call(ctx, acpwire.MethodSessionOCRReview, json.RawMessage(raw), nil)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the review never reached the OCR runner")
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("$/cancel_request did not cancel the in-flight OCR runner")
	}
	select {
	case err := <-callDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Call = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the cancelled review call did not return")
	}

	// The cancelled review releases the host lease, so a fresh review is
	// served rather than refused busy while the cancelled runner unwinds.
	deadline := time.Now().Add(2 * time.Second)
	for {
		out, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, f.reviewParams(f.sessionID)))
		if err == nil {
			res, ok := out.(acpwire.OCRReviewResult)
			if !ok {
				t.Fatalf("result = %T, want acpwire.OCRReviewResult", out)
			}
			if res.State == string(ocr.StateComplete) {
				break
			}
			if res.State != string(ocr.StateUnavailable) || res.ReasonCode != string(ocr.CodeBusy) {
				t.Fatalf("fresh review result = %+v", res)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("fresh review after cancellation: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestOCRHistory covers the agent side of the private session history (factory
// OCR D6): the review request carries the trusted scope and private history,
// the bounded comparison is mirrored to the bridge with both run identities, and
// a request with half a scope or an ordinary session never invokes the runner.
func TestOCRHistory(t *testing.T) {
	t.Run("the review carries the trusted scope and mirrors the comparison", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, true)
		h.runReply = ocr.Result{
			State:     ocr.StateComplete,
			RunID:     "run-2",
			SessionID: "ocr-session-2",
			Coverage:  ocr.Coverage{Selected: 1, Completed: 1, CompletedPaths: []string{"a.go"}},
			Comparison: &ocr.Comparison{
				State:           "available",
				BeforeSessionID: "ocr-session-1",
				AfterSessionID:  "ocr-session-2",
				Persisting: []ocr.ComparisonFinding{{
					Path: "a.go", Category: "bug", Severity: "high",
					StartLine: 4, EndLine: 4, Explanation: "still open",
				}},
			},
		}
		p := f.reviewParams(f.sessionID)
		p.ItemID = "item-1"
		p.ApprovalRevision = 1
		out, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, p))
		if err != nil {
			t.Fatalf("session/ocr_review: %v", err)
		}
		res, ok := out.(acpwire.OCRReviewResult)
		if !ok {
			t.Fatalf("result = %T, want acpwire.OCRReviewResult", out)
		}
		if res.Comparison == nil || res.Comparison.State != "available" ||
			res.Comparison.BeforeSessionID != "ocr-session-1" || res.Comparison.AfterSessionID != "ocr-session-2" {
			t.Fatalf("comparison = %+v", res.Comparison)
		}
		if len(res.Comparison.Persisting) != 1 || res.Comparison.Persisting[0].Path != "a.go" ||
			res.Comparison.Persisting[0].Explanation != "still open" {
			t.Fatalf("persisting = %+v", res.Comparison.Persisting)
		}
		req := h.lastReq
		if req.History == nil {
			t.Fatal("the runner received no private history")
		}
		if req.Scope.Project != f.checkout || req.Scope.Project == f.project ||
			req.Scope.Item != "item-1" ||
			req.Scope.Approval != 1 || req.Scope.Digest != f.digest {
			t.Fatalf("history scope = %+v, want the reviewer's worktree checkout %q, item, approval and digest", req.Scope, f.checkout)
		}
		if req.MergeBase != f.base {
			t.Fatalf("runner merge base = %q, want the requested base %q", req.MergeBase, f.base)
		}
	})

	t.Run("a request without a full scope retains nothing", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, true)
		h.runReply = ocr.Result{State: ocr.StateComplete, SessionID: "ocr-session-2"}
		p := f.reviewParams(f.sessionID)
		p.ItemID = "item-1"
		if _, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, p)); err == nil {
			t.Fatal("a half history scope was accepted")
		}
		if h.runs.Load() != 0 {
			t.Fatalf("runner invoked %d times for a half scope", h.runs.Load())
		}
		if h.lastReq.History != nil {
			// The previous valid request left a zero request here; nothing ran.
			t.Fatal("a half scope produced a history")
		}
	})

	t.Run("an unavailable comparison stays unavailable", func(t *testing.T) {
		f := newOCRFixture(t)
		h := newOCRTestHarness(t, f.cfg, f.project, false)
		f.addSession(t, h, f.sessionID, f.checkout, interaction.ModeAsk, true)
		h.runReply = ocr.Result{
			State:     ocr.StateComplete,
			SessionID: "ocr-session-2",
			Coverage:  ocr.Coverage{Selected: 1, Completed: 1},
			Comparison: &ocr.Comparison{
				State: "unavailable", ReasonCode: "no_session", AfterSessionID: "ocr-session-2",
			},
		}
		p := f.reviewParams(f.sessionID)
		p.ItemID = "item-1"
		p.ApprovalRevision = 1
		out, err := h.driver[acpwire.MethodSessionOCRReview](context.Background(), ocrReviewParamsJSON(t, p))
		if err != nil {
			t.Fatalf("session/ocr_review: %v", err)
		}
		res := out.(acpwire.OCRReviewResult)
		if res.Comparison == nil || res.Comparison.State != "unavailable" ||
			res.Comparison.ReasonCode != "no_session" || len(res.Comparison.Resolved) != 0 {
			t.Fatalf("unavailable comparison = %+v", res.Comparison)
		}
	})
}

func TestOCRSpecCarriesLimits(t *testing.T) {
	p := config.OCRProfileConfig{
		Binary:         "/opt/ocr/bin/ocr",
		BinarySHA256:   strings.Repeat("a", 64),
		Version:        "1.0.0",
		Provider:       "local",
		Model:          "qwen3-coder",
		Endpoint:       "http://127.0.0.1:11434/v1",
		Projects:       []string{"/home/user/src/app"},
		MaxTokens:      4000000,
		Concurrency:    5,
		TimeoutMinutes: 20,
	}
	spec := ocrSpecFromConfig("local", p)
	want := ocr.Limits{MaxTokens: 4000000, Concurrency: 5, Timeout: 20 * time.Minute}
	if spec.Limits != want {
		t.Fatalf("spec.Limits = %+v, want %+v", spec.Limits, want)
	}
	// A profile that sets none keeps zero limits (resolved to the defaults) and
	// therefore the digest it had before limits existed.
	zero := ocrSpecFromConfig("local", config.OCRProfileConfig{Binary: p.Binary, BinarySHA256: p.BinarySHA256,
		Version: p.Version, Provider: p.Provider, Model: p.Model, Endpoint: p.Endpoint, Projects: p.Projects})
	if zero.Limits != (ocr.Limits{}) {
		t.Fatalf("spec.Limits with no limits set = %+v, want zero", zero.Limits)
	}
}
