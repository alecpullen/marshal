package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// ocrShadowRepo initializes one checkout with two commits and answers base and
// head, shared by the OCR-off and OCR-shadow parity fixtures so their prompts
// name the same candidate.
func ocrShadowRepo(t *testing.T) (root, base, head string) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		// git may live elsewhere; gitText reports a skip-worthy failure itself.
		if _, err := os.Stat("/bin/git"); err != nil {
			t.Skip("git not installed")
		}
	}
	root = t.TempDir()
	commit := func(name, message string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitText(t, root, "add", name)
		gitText(t, root, "commit", "-m", message)
		return gitText(t, root, "rev-parse", "HEAD")
	}
	gitText(t, root, "init", "--initial-branch=main")
	gitText(t, root, "config", "user.email", "test@example.com")
	gitText(t, root, "config", "user.name", "Test")
	base = commit("base.txt", "base")
	head = commit("head.txt", "head")
	return root, base, head
}

func ocrShadowConfig() *FactoryOCRConfig {
	return &FactoryOCRConfig{
		Mode:    factoryOCRModeShadow,
		Profile: "local",
		Digest:  factoryOCRTestDigest('a'),
		Origin:  "http://127.0.0.1:11434",
		Model:   "qwen3-coder",
		Version: "0.1.0",
	}
}

func ocrShadowCompleteResult(base, head string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{
		"state": "complete", "runId": "run-1", "engineVersion": "0.1.0",
		"provider": "local", "model": "qwen3-coder",
		"coverage":  map[string]any{"selected": 1, "completed": 1, "completedPaths": []string{"head.txt"}},
		"elapsedMs": 12,
		"usage":     map[string]any{"inputTokens": 1, "outputTokens": 1, "totalTokens": 2},
		"findings":  []any{},
	})
	return raw
}

type factoryOCRShadowFixture struct {
	fleet      *Fleet
	store      *FactoryStore
	controller *FactoryController
	workers    *factoryWorkers
	item       FactoryItem
	effect     FactoryEffect
	worker     FactoryWorker
	tr         *captureTransport
	synth      []factorySynthRequest
	answer     func(factorySynthRequest) (factorySynthResponse, error)
	root       string
	base, head string
}

func newOCRShadowFixture(t *testing.T, root, base, head string, ocr *FactoryOCRConfig) *factoryOCRShadowFixture {
	t.Helper()
	now := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	req := factoryReq()
	req.Title = "Review the change"
	req.Config = FactoryConfig{
		RepoID:                   "repo",
		ProjectRoot:              "/p",
		TargetBranch:             "main",
		Native:                   true,
		ImplementerRouting:       json.RawMessage(`{"model":"test/model"}`),
		ReviewerRouting:          json.RawMessage(`{"model":"test/model"}`),
		NoRequiredCIAcknowledged: true,
		OCR:                      ocr,
	}
	created, err := store.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	worker := FactoryWorker{AgentID: "agent-s1", SessionID: "s1", Role: "reviewer", SpawnEffectID: "spawn-s1", ApprovalRevision: 1}
	if err := ws.PutAgent(Agent{
		ID: worker.AgentID, Project: root, SessionID: worker.SessionID,
		FactoryItemID: created.ID, FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID,
		OwnerID: DefaultOwnerID, Origin: OriginUI, SourceKind: "git",
	}); err != nil {
		t.Fatal(err)
	}
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/end_work":   json.RawMessage(`{"items":[]}`),
		"session/prompt":     json.RawMessage(`{"stopReason":"end_turn"}`),
		"session/ocr_review": ocrShadowCompleteResult(base, head),
	}}
	child := &Child{Transport: tr}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(child.Stop)
	reg := NewRegistry(child)
	reg.track(worker.SessionID, AgentPath(root))
	fleet.runtimes[worker.AgentID] = &agentRuntime{id: worker.AgentID, root: root, sessionID: worker.SessionID, child: child, reg: reg}
	fleet.sessionAgent[worker.SessionID] = worker.AgentID
	if err := fleet.slots.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	controller := NewFactoryController(store, nil, func() time.Time { return now })
	fleet.factory = controller
	fx := &factoryOCRShadowFixture{
		fleet: fleet, store: store, controller: controller, tr: tr,
		root: root, base: base, head: head, worker: worker,
	}
	fx.workers = newFactoryWorkers(fleet)
	fx.workers.synthesize = func(_ context.Context, sreq factorySynthRequest) (factorySynthResponse, error) {
		fx.synth = append(fx.synth, sreq)
		if fx.answer != nil {
			return fx.answer(sreq)
		}
		accessible := true
		return factorySynthResponse{
			Outcome: "complete", Summary: "reviewed",
			InputsAccessible: &accessible, Findings: []factorySynthFinding{},
		}, nil
	}
	item, err := store.Update(created.ID, "seed-review", created.Version, json.RawMessage(`{"seed":"review"}`), func(dst *FactoryItem) error {
		dst.State = "reviewing"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = base
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: req.Plan, Spec: req.Spec,
			PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now,
		}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: head}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = []FactoryEffect{{
			ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
			Round: 1, ApprovalRevision: 1, ExpectedBase: base, ExpectedHead: head, Worker: &worker,
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	fx.item = item
	fx.effect = item.Effects[0]
	return fx
}

// scriptReview scripts one completed review turn over an optional pre/post
// stack pair; the OCR answer the transport already holds is kept.
func (fx *factoryOCRShadowFixture) scriptReview(t *testing.T, before, after, children json.RawMessage) {
	t.Helper()
	tr := fx.tr
	tr.stackResult = before
	tr.results["session/prompt"] = json.RawMessage(`{"stopReason":"end_turn"}`)
	tr.results["session/end_work"] = json.RawMessage(`{"items":[]}`)
	tr.results["session/ocr_review"] = ocrShadowCompleteResult(fx.base, fx.head)
	if children != nil {
		tr.results["session/status"] = children
	}
	tr.onRequest = func(method string) error {
		if method == "session/prompt" {
			tr.stackResult = after
		}
		return nil
	}
}

func (fx *factoryOCRShadowFixture) defaultReviewScript(t *testing.T) {
	t.Helper()
	fx.scriptReview(t,
		synthTurnStack(t, "turn:1", "", nil, ""),
		synthTurnStack(t, "turn:2", "", nil, "reviewed"),
		nil)
}

func (fx *factoryOCRShadowFixture) run(ctx context.Context) (FactoryOutcome, error) {
	return fx.workers.Execute(ctx, fx.item, fx.effect)
}

func (fx *factoryOCRShadowFixture) calls(method string) int {
	fx.tr.mu.Lock()
	defer fx.tr.mu.Unlock()
	n := 0
	for _, f := range fx.tr.seen {
		if f.method == method {
			n++
		}
	}
	return n
}

func (fx *factoryOCRShadowFixture) latest(t *testing.T) FactoryItem {
	t.Helper()
	item, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func (fx *factoryOCRShadowFixture) ocrRun(t *testing.T) *FactoryOCRRun {
	t.Helper()
	item := fx.latest(t)
	if len(item.Rounds) == 0 {
		t.Fatal("item has no round")
	}
	return item.Rounds[len(item.Rounds)-1].OCRRun
}

func (fx *factoryOCRShadowFixture) sentPrompt(t *testing.T) string {
	t.Helper()
	fx.tr.mu.Lock()
	defer fx.tr.mu.Unlock()
	for i := len(fx.tr.seen) - 1; i >= 0; i-- {
		if fx.tr.seen[i].method != "session/prompt" {
			continue
		}
		var params struct {
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		if err := json.Unmarshal([]byte(fx.tr.seen[i].params), &params); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, part := range params.Prompt {
			b.WriteString(part.Text)
		}
		return b.String()
	}
	t.Fatal("the reviewer was never prompted")
	return ""
}

// TestFactoryOCRShadow covers the shadow pass: failed CI, resume (evidence
// reuse), child continuation, needs_input answer, unsupported OCR call,
// deadline, busy, cancellation, replaced checkout and a successful empty
// review, plus D4 parity with OCR off and shadow exclusion from prompt/synthesis
// serialization.
func TestFactoryOCRShadow(t *testing.T) {
	root, base, head := ocrShadowRepo(t)
	shadow := ocrShadowConfig()

	t.Run("successful empty review", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		out, err := fx.run(context.Background())
		if err != nil {
			t.Fatalf("review: %v", err)
		}
		if !out.Confirmed || out.Report == nil || out.Report.Outcome != "complete" || !out.Report.InputsAccessible {
			t.Fatalf("review outcome = %+v", out)
		}
		if n := fx.calls("session/ocr_review"); n != 1 {
			t.Fatalf("ocr invocations = %d, want 1", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateComplete || len(run.Findings) != 0 || run.Coverage == nil || run.Coverage.Selected != 1 {
			t.Fatalf("persisted ocr run = %+v", run)
		}
	})

	t.Run("busy reports unavailable and never blocks review", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		fx.tr.results["session/ocr_review"] = json.RawMessage(`{"state":"unavailable","reasonCode":"busy","coverage":{"selected":0}}`)
		out, err := fx.run(context.Background())
		if err != nil || !out.Confirmed || out.Report == nil || out.Report.Outcome != "complete" {
			t.Fatalf("review with busy ocr = %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 1 {
			t.Fatalf("ocr invocations = %d, want 1", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateUnavailable || run.ReasonCode != "busy" {
			t.Fatalf("busy run = %+v", run)
		}
	})

	t.Run("unsupported ocr call leaves review unchanged", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		fx.tr.rawErrs = map[string]json.RawMessage{"session/ocr_review": json.RawMessage(`{"code":-32601,"message":"method not found"}`)}
		out, err := fx.run(context.Background())
		if err != nil || !out.Confirmed || out.Report == nil || out.Report.Outcome != "complete" {
			t.Fatalf("review with unsupported ocr = %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 1 {
			t.Fatalf("ocr invocations = %d, want 1", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateUnavailable || run.ReasonCode != "unsupported" {
			t.Fatalf("unsupported run = %+v", run)
		}
	})

	t.Run("deadline bounds the shadow pass and review continues", func(t *testing.T) {
		old := factoryOCRShadowDeadline
		factoryOCRShadowDeadline = 20 * time.Millisecond
		t.Cleanup(func() { factoryOCRShadowDeadline = old })
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		prev := fx.tr.onRequest
		fx.tr.onRequest = func(method string) error {
			if method == "session/ocr_review" {
				time.Sleep(80 * time.Millisecond)
			}
			if prev != nil {
				return prev(method)
			}
			return nil
		}
		out, err := fx.run(context.Background())
		if err != nil || !out.Confirmed || out.Report == nil || out.Report.Outcome != "complete" {
			t.Fatalf("review with deadline ocr = %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 1 {
			t.Fatalf("ocr invocations = %d, want 1", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateUnavailable || run.ReasonCode != "deadline" {
			t.Fatalf("deadline run = %+v", run)
		}
	})

	t.Run("cancellation stops the pass and the review", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		prev := fx.tr.onRequest
		fx.tr.onRequest = func(method string) error {
			if method == "session/ocr_review" {
				cancel()
			}
			if prev != nil {
				return prev(method)
			}
			return nil
		}
		_, err := fx.run(ctx)
		if err == nil {
			t.Fatal("a cancelled review succeeded")
		}
		if !errors.Is(err, ErrFactoryNotStarted) {
			t.Fatalf("cancelled review error = %v, want ErrFactoryNotStarted", err)
		}
		if errors.Is(err, ErrFactoryRefused) {
			t.Fatalf("cancelled review error = %v, must not be ErrFactoryRefused", err)
		}
		if n := fx.calls("session/prompt"); n != 0 {
			t.Fatalf("review was prompted %d times after cancellation", n)
		}
		if n := fx.calls("session/ocr_review"); n != 1 {
			t.Fatalf("ocr invocations = %d, want 1", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateUnavailable || run.ReasonCode != "cancelled" {
			t.Fatalf("cancelled run = %+v", run)
		}
	})

	t.Run("a review sent again after a cancellation runs OCR again", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		prev := fx.tr.onRequest
		var cancelOnce sync.Once
		// The hook stays installed but cancels only the first pass, so the test
		// never writes the transport's hook while its serve goroutine reads it.
		fx.tr.onRequest = func(method string) error {
			if method == "session/ocr_review" {
				cancelOnce.Do(cancel)
			}
			if prev != nil {
				return prev(method)
			}
			return nil
		}
		if _, err := fx.run(ctx); err == nil {
			t.Fatal("a cancelled review succeeded")
		}
		if run := fx.ocrRun(t); run == nil || run.State != factoryOCRStateUnavailable || run.ReasonCode != "cancelled" {
			t.Fatalf("cancelled run = %+v", run)
		}
		// The next daemon sends the same step again with a live context and no
		// cancellation: the cancelled run holds no evidence, so OCR runs
		// again and the reviewer is prompted once.
		out, err := fx.run(context.Background())
		if err != nil || !out.Confirmed || out.Report == nil {
			t.Fatalf("review sent again after a cancellation = %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 2 {
			t.Fatalf("ocr invocations = %d, want 2", n)
		}
		if run := fx.ocrRun(t); run == nil || run.State != factoryOCRStateComplete {
			t.Fatalf("run after the review was sent again = %+v", run)
		}
		if n := fx.calls("session/prompt"); n != 1 {
			t.Fatalf("review prompts = %d, want 1", n)
		}
	})

	t.Run("a failure without a cancellation is still refused", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		prev := fx.tr.onRequest
		fx.tr.onRequest = func(method string) error {
			if method == "session/ocr_review" {
				a, ok := fx.fleet.ws.Agent(fx.worker.AgentID)
				if ok {
					a.Project = t.TempDir()
					_ = fx.fleet.ws.PutAgent(a)
				}
			}
			if prev != nil {
				return prev(method)
			}
			return nil
		}
		_, err := fx.run(context.Background())
		if err == nil {
			t.Fatal("a replaced checkout was not rejected")
		}
		if !errors.Is(err, ErrFactoryRefused) {
			t.Fatalf("replaced checkout error = %v, want ErrFactoryRefused", err)
		}
		if errors.Is(err, ErrFactoryNotStarted) {
			t.Fatalf("replaced checkout error = %v, must not be ErrFactoryNotStarted", err)
		}
		if n := fx.calls("session/prompt"); n != 0 {
			t.Fatalf("review was prompted %d times after checkout drift", n)
		}
	})

	t.Run("replaced checkout follows the integrity path", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		prev := fx.tr.onRequest
		fx.tr.onRequest = func(method string) error {
			if method == "session/ocr_review" {
				a, ok := fx.fleet.ws.Agent(fx.worker.AgentID)
				if ok {
					a.Project = t.TempDir()
					_ = fx.fleet.ws.PutAgent(a)
				}
			}
			if prev != nil {
				return prev(method)
			}
			return nil
		}
		_, err := fx.run(context.Background())
		if err == nil {
			t.Fatal("a replaced checkout was not rejected")
		}
		if n := fx.calls("session/prompt"); n != 0 {
			t.Fatalf("review was prompted %d times after checkout drift", n)
		}
		if n := fx.calls("session/ocr_review"); n != 1 {
			t.Fatalf("ocr invocations = %d, want 1", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateUnavailable || run.ReasonCode != "checkout_drift" {
			t.Fatalf("drift run = %+v", run)
		}
	})

	t.Run("resume reuses matching evidence", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		seeded := factoryOCRTestComplete("review-1")
		seeded.BaseSHA, seeded.HeadSHA = base, head
		seeded.Profile, seeded.Digest = shadow.Profile, shadow.Digest
		current := fx.latest(t)
		updated, err := fx.store.Update(current.ID, "seed-ocr-evidence", current.Version, json.RawMessage(`{"seed":"ocr-evidence"}`), func(dst *FactoryItem) error {
			dst.Rounds[len(dst.Rounds)-1].OCRRun = &seeded
			return nil
		}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		fx.item = updated
		fx.effect = updated.Effects[0]
		out, err := fx.run(context.Background())
		if err != nil || !out.Confirmed || out.Report == nil {
			t.Fatalf("review with reused evidence = %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 0 {
			t.Fatalf("ocr invocations = %d, want 0 for reused evidence", n)
		}
		if got := fx.ocrRun(t); got == nil || got.State != factoryOCRStateComplete || got.RunID != seeded.RunID {
			t.Fatalf("reused evidence changed: %+v", got)
		}
	})

	t.Run("child continuation keeps the shadow evidence and review path", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.scriptReview(t,
			delegatedTurnStack(t, "turn:1", nil, ""),
			delegatedTurnStack(t, "turn:2", []int64{7}, delegatedReport("review-1")),
			delegatedStatus(t, true, delegatedChild(7, "running")))
		out, err := fx.run(context.Background())
		if err != nil {
			t.Fatalf("review with child continuation: %v", err)
		}
		if out.Delegated == nil || out.Delegated.State != factoryDelegatedWaiting {
			t.Fatalf("child continuation did not wait: %+v", out)
		}
		if n := fx.calls("session/ocr_review"); n != 1 {
			t.Fatalf("ocr invocations = %d, want 1", n)
		}
		if run := fx.ocrRun(t); run == nil || run.State != factoryOCRStateComplete {
			t.Fatalf("ocr run = %+v", run)
		}
	})

	t.Run("needs_input answer keeps the review path", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			accessible := true
			return factorySynthResponse{Outcome: "needs_input", Question: "which branch?", Reason: "two branches", InputsAccessible: &accessible}, nil
		}
		out, err := fx.run(context.Background())
		if err != nil || !out.Confirmed || out.Report == nil || out.Report.Outcome != "needs_input" {
			t.Fatalf("needs_input review = %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 1 {
			t.Fatalf("ocr invocations = %d, want 1", n)
		}
		if run := fx.ocrRun(t); run == nil || run.State != factoryOCRStateComplete {
			t.Fatalf("ocr run = %+v", run)
		}
	})

	t.Run("failed CI does not change the shadow pass", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		current := fx.latest(t)
		updated, err := fx.store.Update(current.ID, "seed-ci", current.Version, json.RawMessage(`{"seed":"ci"}`), func(dst *FactoryItem) error {
			dst.Rounds[0].CI = &FactoryCI{
				HeadSHA: head, Complete: true,
				Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, SHA: head, Status: "completed", Conclusion: "failure"}},
			}
			return nil
		}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		fx.item = updated
		fx.effect = updated.Effects[0]
		fx.defaultReviewScript(t)
		out, err := fx.run(context.Background())
		if err != nil || !out.Confirmed || out.Report == nil || out.Report.Outcome != "complete" {
			t.Fatalf("review beside failed CI = %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 1 {
			t.Fatalf("ocr invocations = %d, want 1", n)
		}
	})

	t.Run("shadow is absent from prompt and synthesis serialization", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, shadow)
		fx.defaultReviewScript(t)
		marker := "SHADOW_ONLY_MARKER"
		raw := []byte(`{"state":"complete","runId":"run-1","engineVersion":"0.1.0","provider":"local","model":"qwen3-coder","coverage":{"selected":1,"completed":1,"completedPaths":["head.txt"]},"findings":[{"id":"f1","severity":"high","category":"bug","path":"head.txt","explanation":"` + marker + `"}]}`)
		fx.tr.results["session/ocr_review"] = raw
		if _, err := fx.run(context.Background()); err != nil {
			t.Fatal(err)
		}
		if prompt := fx.sentPrompt(t); strings.Contains(prompt, marker) {
			t.Fatalf("shadow finding leaked into the reviewer prompt")
		}
		if len(fx.synth) == 0 {
			t.Fatal("no synthesis request was sent")
		}
		synth, _ := json.Marshal(fx.synth[0])
		if strings.Contains(string(synth), marker) || strings.Contains(string(synth), "ocrRun") {
			t.Fatalf("shadow evidence leaked into synthesis request: %s", synth)
		}
	})

	t.Run("D4 parity with OCR off", func(t *testing.T) {
		off := newOCRShadowFixture(t, root, base, head, &FactoryOCRConfig{Mode: factoryOCRModeOff})
		on := newOCRShadowFixture(t, root, base, head, shadow)
		off.defaultReviewScript(t)
		on.defaultReviewScript(t)
		offOut, err := off.run(context.Background())
		if err != nil {
			t.Fatalf("off review: %v", err)
		}
		onOut, err := on.run(context.Background())
		if err != nil {
			t.Fatalf("shadow review: %v", err)
		}
		if off.calls("session/ocr_review") != 0 || on.calls("session/ocr_review") != 1 {
			t.Fatalf("ocr invocations off=%d shadow=%d, want 0 and 1", off.calls("session/ocr_review"), on.calls("session/ocr_review"))
		}
		// The two fixtures are separate items with their own ids, and the
		// reviewer prompt names the item's factory folder, so each prompt is
		// compared with its own item id stood in for by the same placeholder.
		offPrompt := strings.ReplaceAll(off.sentPrompt(t), off.item.ID, "<item>")
		onPrompt := strings.ReplaceAll(on.sentPrompt(t), on.item.ID, "<item>")
		if offPrompt != onPrompt {
			t.Fatalf("reviewer prompt changed under shadow:\noff: %s\non: %s", offPrompt, onPrompt)
		}
		offReport, _ := json.Marshal(offOut.Report)
		onReport, _ := json.Marshal(onOut.Report)
		if string(offReport) != string(onReport) {
			t.Fatalf("review report changed under shadow:\noff: %s\non: %s", offReport, onReport)
		}
		// The two fixtures are separate items with their own ids, and the
		// synthesis request carries the item's attribution (driver.itemId), so
		// each request is compared with its own item id stood in for by the
		// same placeholder: shadow must not change anything else it sends.
		offSynth, _ := json.Marshal(off.synth)
		onSynth, _ := json.Marshal(on.synth)
		offNorm := strings.ReplaceAll(string(offSynth), off.item.ID, "<item>")
		onNorm := strings.ReplaceAll(string(onSynth), on.item.ID, "<item>")
		if offNorm != onNorm {
			t.Fatalf("synthesis request changed under shadow:\noff: %s\non: %s", offSynth, onSynth)
		}
		offDone, err := CompleteFactoryEffect(off.item, "review-1", offOut, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		onDone, err := CompleteFactoryEffect(on.item, "review-1", onOut, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if offDone.State != onDone.State || offDone.Stage != onDone.Stage ||
			(offDone.Decision == nil) != (onDone.Decision == nil) {
			t.Fatalf("readiness changed under shadow: off=%s/%s on=%s/%s", offDone.State, offDone.Stage, onDone.State, onDone.Stage)
		}
		// The review path leaves the backlog link and any backlog store it
		// shares identical: shadow adds no backlog entry or change.
		if offDone.BacklogEntryID != onDone.BacklogEntryID {
			t.Fatalf("backlog link changed under shadow: off=%q on=%q", offDone.BacklogEntryID, onDone.BacklogEntryID)
		}
		if (off.fleet.backlogStore() == nil) != (on.fleet.backlogStore() == nil) {
			t.Fatal("a shadow review touched a backlog store")
		}
		// The PR body renders the round and ignores OCRRun.
		rOff := prBodyRound(fullNarration())
		rOff.Number = 1
		rOn := rOff
		rOn.OCRRun = on.ocrRun(t)
		bodyOff, err := composeFactoryPRBody([]FactoryRound{rOff}, nil, head)
		if err != nil {
			t.Fatal(err)
		}
		bodyOn, err := composeFactoryPRBody([]FactoryRound{rOn}, nil, head)
		if err != nil {
			t.Fatal(err)
		}
		if bodyOff != bodyOn {
			t.Fatalf("PR body changed under shadow:\noff: %s\non: %s", bodyOff, bodyOn)
		}
	})
}

// TestFactoryOCRAssistedTransition exercises the assisted review to the end:
// the merged should-fix is the one repair finding, the dismissed high and the
// unresolved minor concern never send the item back, the completed review and
// its park derive the repair, and the final acceptance files only the final
// finding with its backlog reference stable whatever the attribution says.
func TestFactoryOCRAssistedTransition(t *testing.T) {
	root, base, head := ocrShadowRepo(t)
	fx := newOCRShadowFixture(t, root, base, head, ocrAttribAssistedConfig())
	fx.defaultReviewScript(t)
	fx.tr.results["session/ocr_review"] = ocrAttribResult(base, head,
		ocrAttribFinding("f1", "critical", "a.go", "one"),
		ocrAttribFinding("f2", "high", "a.go", "two"),
		ocrAttribFinding("f3", "high", "b.go", "dismissed high"),
		ocrAttribFinding("f4", "low", "c.go", "unresolved minor"),
	)
	fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
		return ocrAttribSynth(
			[]factorySynthFinding{{
				Severity: "should-fix", Title: "Check the token before use",
				Path: "a.go", Line: 12,
			}},
			[]FactoryOCRDisposition{
				{RunID: "run-1", EvidenceID: "f1", Status: "confirmed", Reason: "both comments name the same read", Finding: 1},
				{RunID: "run-1", EvidenceID: "f2", Status: "duplicate", Reason: "same read as f1", Finding: 1},
				{RunID: "run-1", EvidenceID: "f3", Status: "dismissed", Reason: "the guard already checks it"},
				{RunID: "run-1", EvidenceID: "f4", Status: "unverified", Reason: "no disposition was recorded"},
			}), nil
	}
	out, err := fx.run(context.Background())
	if err != nil || out.Report == nil || !out.Confirmed {
		t.Fatalf("assisted review: %+v, %v", out, err)
	}
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	latest := fx.latest(t)
	reviewed, err := CompleteFactoryEffect(latest, fx.effect.ID, out, now)
	if err != nil {
		t.Fatalf("complete review: %v", err)
	}
	if len(reviewed.Rounds) == 0 || reviewed.Rounds[0].Review == nil {
		t.Fatal("the completed review was not recorded on the round")
	}
	review := reviewed.Rounds[0].Review
	if len(review.Findings) != 1 ||
		review.Findings[0].Title != "Check the token before use" ||
		review.Findings[0].Severity != "should-fix" {
		t.Fatalf("review findings = %+v, want the one merged should-fix", review.Findings)
	}
	if len(review.OCRDispositions) != 4 {
		t.Fatalf("dispositions = %+v, want all four preserved", review.OCRDispositions)
	}
	for _, d := range review.OCRDispositions {
		switch d.EvidenceID {
		case "f3":
			if d.Status != "dismissed" || d.Finding != 0 {
				t.Fatalf("dismissed high = %+v, want no repair", d)
			}
		case "f4":
			if d.Status != "unverified" || d.Finding != 0 {
				t.Fatalf("unresolved minor = %+v, want no repair", d)
			}
		}
	}
	if !factoryRoundReviewSendsBack(reviewed, reviewed.Rounds[0]) {
		t.Fatal("the merged should-fix did not send the item back")
	}
	if n := factoryRoundReviewSendBackCount(reviewed, reviewed.Rounds[0]); n != 1 {
		t.Fatalf("repair findings = %d, want the one merged should-fix", n)
	}
	// Nothing the OCR second reviewer reported files itself to the backlog.
	if got := backlogReviewCandidates(reviewed); len(got) != 0 {
		t.Fatalf("backlog candidates before acceptance = %+v, want none", got)
	}

	// The completed review derives the reviewer's park; the park's join on
	// passed CI then derives the repair the one should-fix sends back.
	pr := FactoryPR{
		Number: 1, HeadRef: reviewed.Branch, BaseRef: "main",
		HeadSHA: head, BaseSHA: base, State: "open",
	}
	reviewed.PRs = []FactoryPR{pr}
	observed := FactoryObservation{PR: &pr, CI: &FactoryCI{HeadSHA: head, Complete: true}}
	afterPark, parkEffect, err := AdvanceFactory(reviewed, observed, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("advance after review: %v", err)
	}
	if parkEffect == nil || parkEffect.Kind != "park" || parkEffect.WorkerRole != "reviewer" {
		t.Fatalf("effect after review = %+v, want the reviewer's park", parkEffect)
	}
	parked, err := CompleteFactoryEffect(afterPark, parkEffect.ID, FactoryOutcome{EffectID: parkEffect.ID, Confirmed: true}, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("complete park: %v", err)
	}
	repairing, repairEffect, err := AdvanceFactory(parked, observed, now.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("advance after park: %v", err)
	}
	if repairEffect == nil || repairEffect.Kind == "set_ready" {
		t.Fatalf("one should-fix derived %+v, want a repair, not ready", repairEffect)
	}
	if len(repairing.Rounds) != 1 || repairing.Rounds[0].Review == nil {
		t.Fatal("the repair derivation lost the round's review")
	}
	if len(repairing.Rounds[0].Review.OCRDispositions) != 4 {
		t.Fatal("the repair derivation lost the OCR attribution")
	}

	// Final acceptance copies only the final finding and keeps the backlog
	// reference stable, whatever the OCR attribution records.
	accepted := acceptanceItem("exhausted", FactoryEffect{
		ID: "resume", Kind: "resume", Status: "completed", ApprovalRevision: 1,
	}, review.Findings)
	accepted.Rounds[0].Review.OCRDispositions = review.OCRDispositions
	if err := factoryApplyCommand(&accepted,
		FactoryCommand{Kind: "accept", DecisionID: "decision-1", Reason: "ship the known finding"}, now); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if accepted.Rounds[0].Acceptance == nil || len(accepted.Rounds[0].Acceptance.Findings) != 1 {
		t.Fatalf("acceptance = %+v, want one final finding", accepted.Rounds[0].Acceptance)
	}
	if len(accepted.Rounds[0].Review.OCRDispositions) != 4 {
		t.Fatal("acceptance erased the OCR attribution")
	}
	candidates := backlogReviewCandidates(accepted)
	if len(candidates) != 1 || !candidates[0].Accepted {
		t.Fatalf("accepted candidates = %+v, want the one accepted final finding", candidates)
	}
	if candidates[0].Finding.Title != "Check the token before use" {
		t.Fatalf("accepted candidate = %+v", candidates[0])
	}
	ref := backlogFindingRef(accepted.ID, candidates[0].Round.Number, candidates[0].Index)
	if want := accepted.ID + "/1/0"; ref != want {
		t.Fatalf("backlog reference = %q, want %q", ref, want)
	}
	plain := accepted
	plain.Rounds = append([]FactoryRound(nil), accepted.Rounds...)
	round := plain.Rounds[0]
	if round.Review != nil {
		copied := *round.Review
		copied.OCRDispositions = nil
		round.Review = &copied
	}
	plain.Rounds[0] = round
	plainCandidates := backlogReviewCandidates(plain)
	if len(plainCandidates) != len(candidates) {
		t.Fatalf("attribution changed the backlog candidates: %+v vs %+v", plainCandidates, candidates)
	}
	for n := range candidates {
		got := backlogFindingRef(plain.ID, plainCandidates[n].Round.Number, plainCandidates[n].Index)
		want := backlogFindingRef(accepted.ID, candidates[n].Round.Number, candidates[n].Index)
		if got != want {
			t.Fatalf("backlog reference %d = %q, want %q", n, got, want)
		}
	}
}

func ocrComparisonFinding(path, content string, line int) map[string]any {
	return map[string]any{
		"path": path, "explanation": content, "severity": "high", "category": "bug",
		"startLine": line, "endLine": line,
	}
}

func ocrComparisonResult(state string, coverage map[string]any, comparison map[string]any) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{
		"state": state, "runId": "run-2", "engineVersion": "0.1.0",
		"provider": "local", "model": "qwen3-coder", "ocrSessionId": "ocr-session-2",
		"coverage": coverage, "elapsedMs": 12, "findings": []any{},
		"usage":      map[string]any{"inputTokens": 1, "outputTokens": 1, "totalTokens": 2},
		"comparison": comparison,
	})
	return raw
}

// TestFactoryOCRComparison covers the bounded repair comparison (factory OCR
// D6): all four buckets with both run identities, a partial run never showing
// resolved, an unavailable comparison, invalid identities, a persisting finding
// whose line moved, the comparison only in assisted prompts, earlier unresolved
// findings still reaching Marshal, and no change to convergence or acceptance.
func TestFactoryOCRComparison(t *testing.T) {
	root, base, head := ocrShadowRepo(t)
	fullCoverage := map[string]any{"selected": 2, "completed": 2, "completedPaths": []string{"a.go", "unrelated.go"}}
	available := func() map[string]any {
		return map[string]any{
			"state": "available", "beforeSessionId": "ocr-session-1", "afterSessionId": "ocr-session-2",
			"new":         []any{ocrComparisonFinding("a.go", "new one", 1)},
			"persisting":  []any{ocrComparisonFinding("a.go", "MOVED_MARKER", 12)},
			"resolved":    []any{ocrComparisonFinding("a.go", "fixed one", 3)},
			"notReviewed": []any{ocrComparisonFinding("unrelated.go", "unrelated one", 4)},
		}
	}

	t.Run("all four buckets persist with both run identities and stay out of shadow prompts", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		fx.defaultReviewScript(t)
		fx.tr.results["session/ocr_review"] = ocrComparisonResult("complete", fullCoverage, available())
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil || out.Report.Outcome != "complete" {
			t.Fatalf("review = %+v, %v", out, err)
		}
		c := fx.ocrRun(t).Comparison
		if c == nil || c.State != "available" || c.BeforeSessionID != "ocr-session-1" || c.AfterSessionID != "ocr-session-2" {
			t.Fatalf("comparison = %+v", c)
		}
		if len(c.New) != 1 || len(c.Persisting) != 1 || len(c.Resolved) != 1 || len(c.NotReviewed) != 1 {
			t.Fatalf("buckets = %+v", c)
		}
		if c.Persisting[0].StartLine != 12 || c.Persisting[0].Explanation != "MOVED_MARKER" {
			t.Fatalf("moved persisting finding = %+v", c.Persisting[0])
		}
		if c.NotReviewed[0].Path != "unrelated.go" {
			t.Fatalf("unrelated change = %+v, want not reviewed", c.NotReviewed[0])
		}
		if prompt := fx.sentPrompt(t); strings.Contains(prompt, "MOVED_MARKER") {
			t.Fatal("shadow prompt carried the comparison evidence")
		}
	})

	t.Run("assisted prompt carries the comparison as evidence only", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrAttribAssistedConfig())
		fx.defaultReviewScript(t)
		fx.tr.results["session/ocr_review"] = ocrComparisonResult("complete", fullCoverage, available())
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("assisted review = %+v, %v", out, err)
		}
		prompt := fx.sentPrompt(t)
		if !strings.Contains(prompt, "MOVED_MARKER") || !strings.Contains(prompt, "advisory evidence only") {
			t.Fatalf("assisted prompt did not render the comparison as quoted evidence")
		}
	})

	t.Run("a partial run reports resolved findings unreviewed", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		fx.defaultReviewScript(t)
		partial := map[string]any{"selected": 2, "completed": 1, "failed": 1, "completedPaths": []string{"a.go"}}
		fx.tr.results["session/ocr_review"] = ocrComparisonResult("partial", partial, available())
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("partial review = %+v, %v", out, err)
		}
		c := fx.ocrRun(t).Comparison
		if c == nil || c.State != "available" || len(c.Resolved) != 0 || len(c.NotReviewed) != 2 {
			t.Fatalf("partial comparison = %+v, want resolved moved to unreviewed", c)
		}
	})

	t.Run("no session leaves the comparison unavailable", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		fx.defaultReviewScript(t)
		fx.tr.results["session/ocr_review"] = ocrComparisonResult("complete", fullCoverage, map[string]any{
			"state": "unavailable", "reasonCode": "no_session", "afterSessionId": "ocr-session-2",
		})
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil || out.Report.Outcome != "complete" {
			t.Fatalf("review without a previous session = %+v, %v", out, err)
		}
		c := fx.ocrRun(t).Comparison
		if c == nil || c.State != "unavailable" || c.ReasonCode != "no_session" ||
			len(c.New) != 0 || len(c.Persisting) != 0 || len(c.Resolved) != 0 || len(c.NotReviewed) != 0 {
			t.Fatalf("unavailable comparison = %+v", c)
		}
	})

	t.Run("invalid comparison identities stay unavailable", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		fx.defaultReviewScript(t)
		bad := available()
		bad["afterSessionId"] = "another-session"
		fx.tr.results["session/ocr_review"] = ocrComparisonResult("complete", fullCoverage, bad)
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review with invalid comparison ids = %+v, %v", out, err)
		}
		c := fx.ocrRun(t).Comparison
		if c == nil || c.State != "unavailable" || c.ReasonCode != "identity_mismatch" ||
			len(c.New) != 0 || len(c.Persisting) != 0 || len(c.Resolved) != 0 || len(c.NotReviewed) != 0 {
			t.Fatalf("invalid comparison = %+v", c)
		}
	})

	t.Run("earlier unresolved findings still reach Marshal", func(t *testing.T) {
		root, shas := ocrRangeRepo(t, "base", "previous", "head")
		base, previous, head := shas[0], shas[1], shas[2]
		round1 := ocrRangeRound(1, 1, base, previous)
		round1.Review = &FactoryReport{
			Outcome: "complete", HeadSHA: previous, BaseSHA: base, InputsAccessible: true,
			Findings: []ReviewFinding{{Title: "Earlier unresolved defect", Severity: "should-fix", Path: "a.go", Line: 1}},
		}
		round2 := ocrRangeRound(2, 1, base, head)
		fx := ocrRangeFixture(t, root, base, head,
			[]FactoryRound{round1, round2}, ocrRangeReview(2, 1, base, head), nil)
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			accessible := true
			return factorySynthResponse{
				Outcome: "complete", Summary: "reviewed",
				InputsAccessible: &accessible,
				Findings:         []factorySynthFinding{},
				FindingAnswers:   []FindingAnswer{{ID: "1/0", Fixed: true}},
			}, nil
		}
		fx.tr.results["session/ocr_review"] = ocrComparisonResult("complete", map[string]any{"selected": 1, "completed": 1, "completedPaths": []string{"a.go"}}, available())
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil || out.Report.Outcome != "complete" {
			t.Fatalf("repair review = %+v, %v", out, err)
		}
		if len(fx.synth) == 0 {
			t.Fatal("no synthesis request was sent to Marshal")
		}
		synth, _ := json.Marshal(fx.synth[0])
		if !strings.Contains(string(synth), "Earlier unresolved defect") {
			t.Fatalf("earlier unresolved findings never reached Marshal: %s", synth)
		}
		if c := fx.ocrRun(t).Comparison; c == nil || c.State != "available" {
			t.Fatalf("comparison = %+v", c)
		}
	})

	t.Run("the comparison leaves convergence and acceptance unchanged", func(t *testing.T) {
		off := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		on := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		off.defaultReviewScript(t)
		on.defaultReviewScript(t)
		on.tr.results["session/ocr_review"] = ocrComparisonResult("complete", fullCoverage, available())
		offOut, err := off.run(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		onOut, err := on.run(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		offReport, _ := json.Marshal(offOut.Report)
		onReport, _ := json.Marshal(onOut.Report)
		norm := func(s string, item FactoryItem) string { return strings.ReplaceAll(s, item.ID, "<item>") }
		if norm(string(offReport), off.item) != norm(string(onReport), on.item) {
			t.Fatalf("review report changed under a comparison:\noff: %s\non: %s", offReport, onReport)
		}
		now := time.Date(2026, 12, 16, 12, 30, 0, 0, time.UTC)
		offDone, err := CompleteFactoryEffect(off.item, "review-1", offOut, now)
		if err != nil {
			t.Fatal(err)
		}
		onDone, err := CompleteFactoryEffect(on.item, "review-1", onOut, now)
		if err != nil {
			t.Fatal(err)
		}
		if offDone.State != onDone.State || offDone.Stage != onDone.Stage ||
			(offDone.Decision == nil) != (onDone.Decision == nil) ||
			offDone.BacklogEntryID != onDone.BacklogEntryID {
			t.Fatalf("gate changed under a comparison: off=%s/%s/%q on=%s/%s/%q",
				offDone.State, offDone.Stage, offDone.BacklogEntryID, onDone.State, onDone.Stage, onDone.BacklogEntryID)
		}
	})

	t.Run("a truncated comparison keeps resolved unreviewed and finishes the run", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		fx.defaultReviewScript(t)
		truncated := available()
		long := ocrComparisonFinding("a.go", "fixed one", 3)
		long["category"] = strings.Repeat("c", factoryOCRMaxCategoryBytes+16)
		truncated["resolved"] = []any{long}
		fx.tr.results["session/ocr_review"] = ocrComparisonResult("complete", fullCoverage, truncated)
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil || out.Report.Outcome != "complete" {
			t.Fatalf("review with a truncated comparison = %+v, %v", out, err)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStatePartial || !run.Truncated {
			t.Fatalf("truncated comparison run = %+v, want partial and truncated", run)
		}
		c := run.Comparison
		if c == nil || c.State != "available" || len(c.Resolved) != 0 || len(c.NotReviewed) != 2 {
			t.Fatalf("truncated comparison = %+v, want resolved moved to unreviewed", c)
		}
	})

	t.Run("a failed, skipped or unavailable run keeps no available comparison evidence", func(t *testing.T) {
		for _, state := range []string{factoryOCRStateFailed, factoryOCRStateSkipped, factoryOCRStateUnavailable} {
			fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
			fx.defaultReviewScript(t)
			fx.tr.results["session/ocr_review"] = ocrComparisonResult(state, fullCoverage, available())
			out, err := fx.run(context.Background())
			if err != nil || out.Report == nil || out.Report.Outcome != "complete" {
				t.Fatalf("review with a %s ocr run = %+v, %v", state, out, err)
			}
			run := fx.ocrRun(t)
			if run == nil || run.State != state {
				t.Fatalf("%s run = %+v", state, run)
			}
			c := run.Comparison
			if c != nil && (c.State != "unavailable" || len(c.New) != 0 || len(c.Persisting) != 0 ||
				len(c.Resolved) != 0 || len(c.NotReviewed) != 0) {
				t.Fatalf("%s run comparison = %+v, want unavailable with no findings", state, c)
			}
		}
	})

	t.Run("a rejected finish is surfaced instead of leaving the run running", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		fx.defaultReviewScript(t)
		prev := fx.tr.onRequest
		stopErr := make(chan error, 1)
		fx.tr.onRequest = func(method string) error {
			if method == "session/ocr_review" {
				current, err := fx.store.Get(fx.item.ID)
				if err == nil {
					_, err = fx.store.Update(current.ID, "stop-during-ocr", current.Version, json.RawMessage(`{"seed":"stop"}`), func(dst *FactoryItem) error {
						dst.State = "stopped"
						return nil
					}, time.Now().UTC())
				}
				stopErr <- err
			}
			if prev != nil {
				return prev(method)
			}
			return nil
		}
		_, runErr := fx.run(context.Background())
		if err := <-stopErr; err != nil {
			t.Fatalf("stop item during ocr: %v", err)
		}
		if runErr == nil {
			t.Fatal("a rejected finish was silently ignored")
		}
	})
}

// TestFactoryOCRReviewContinuesAfterAnAnswer proves a review effect that
// continues a round after a person answered adopts the round's settled OCR run
// instead of being refused or re-running OCR.
func TestFactoryOCRReviewContinuesAfterAnAnswer(t *testing.T) {
	root, base, head := ocrShadowRepo(t)
	fx := newOCRShadowFixture(t, root, base, head, ocrAttribAssistedConfig())
	fx.defaultReviewScript(t)
	now := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	current, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	run := FactoryOCRRun{
		EffectID: "review-1", ApprovalRevision: 1, BaseSHA: base, HeadSHA: head,
		Profile: "local", Digest: factoryOCRTestDigest('a'),
		State: factoryOCRStateUnavailable, ReasonCode: "busy",
	}
	updated, err := fx.store.Update(fx.item.ID, "seed-answered", current.Version, json.RawMessage(`{"seed":"answered"}`), func(dst *FactoryItem) error {
		dst.Rounds[0].OCRRun = &run
		dst.Effects[0].Status = "completed"
		next := fx.effect
		next.ID = "review-2"
		dst.Effects = append(dst.Effects, next)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	fx.item = updated
	fx.effect = updated.Effects[len(updated.Effects)-1]
	out, err := fx.run(context.Background())
	if err != nil || out.Report == nil || !out.Confirmed {
		t.Fatalf("continued review: %+v, %v", out, err)
	}
	if n := fx.calls("session/ocr_review"); n != 0 {
		t.Fatalf("a continued review called session/ocr_review %d times, want 0", n)
	}
	got := fx.ocrRun(t)
	if got == nil || got.EffectID != "review-2" || got.State != factoryOCRStateUnavailable || got.ReasonCode != "busy" {
		t.Fatalf("round run = %+v, want review-2's adopted unavailable run", got)
	}
	prompt := fx.sentPrompt(t)
	if !strings.Contains(prompt, "OCR evidence was unavailable (busy)") {
		t.Fatalf("prompt does not name the recorded reason:\n%s", prompt)
	}
	if strings.Contains(prompt, "no matching run was recorded") {
		t.Fatalf("prompt read the adopted run as missing:\n%s", prompt)
	}
}
