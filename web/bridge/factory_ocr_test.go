package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

// TestTheBridgeOutwaitsTheAgent pins the bridge deadline above the longest
// wait for the host slot and the longest profile run together, so a waiting
// review is not cut off by the bridge (C1, C3).
func TestTheBridgeOutwaitsTheAgent(t *testing.T) {
	const maxLeaseWait = 20 * time.Minute
	const maxTimeout = 60 * time.Minute
	if factoryOCRShadowDeadline <= maxLeaseWait+maxTimeout {
		t.Fatalf("factoryOCRShadowDeadline = %s, want more than %s", factoryOCRShadowDeadline, maxLeaseWait+maxTimeout)
	}
	if factoryOCRShadowDeadline != maxLeaseWait+maxTimeout+time.Minute {
		t.Fatalf("factoryOCRShadowDeadline = %s, want %s", factoryOCRShadowDeadline, maxLeaseWait+maxTimeout+time.Minute)
	}
}

// TestFactoryOCREvidenceBound covers the bridge's evidence hardening: finding
// ids stay unique within 64 bytes after deduplication, findings on cache-reused
// files are never dropped by a completed-path sample, and prompt evidence
// widens its fence when an explanation carries backticks.
func TestFactoryOCREvidenceBound(t *testing.T) {
	t.Run("colliding full-length finding ids stay within 64 bytes", func(t *testing.T) {
		run := factoryOCRTestComplete("review-1")
		longID := strings.Repeat("a", factoryOCRMaxIDBytes)
		run.Findings = []FactoryOCRFinding{
			{ID: longID, Severity: "high", Category: "bug", Path: "a.go", Explanation: "first"},
			{ID: longID, Severity: "high", Category: "bug", Path: "a.go", Explanation: "second"},
		}
		findings, _ := factoryOCREvidenceFindings(&run)
		if len(findings) != 2 {
			t.Fatalf("findings = %d, want 2", len(findings))
		}
		if findings[0].ID == findings[1].ID {
			t.Fatalf("ids collided: %q", findings[0].ID)
		}
		for _, f := range findings {
			if len([]byte(f.ID)) > factoryOCRMaxIDBytes {
				t.Fatalf("id = %q (%d bytes), want at most %d", f.ID, len(f.ID), factoryOCRMaxIDBytes)
			}
		}
		if !strings.HasSuffix(findings[1].ID, "-2") || len(findings[1].ID) != factoryOCRMaxIDBytes {
			t.Fatalf("deduplicated id = %q (%d bytes)", findings[1].ID, len(findings[1].ID))
		}
	})

	t.Run("findings on cache-reused files are preserved", func(t *testing.T) {
		base := factoryOCRTestKey("review-1")
		wire := map[string]any{
			"state": "complete",
			"coverage": map[string]any{
				"selected": 2, "completed": 1, "reused": 1,
				"completedPaths": []string{"a.go"},
			},
			"findings": []map[string]any{
				{"id": "f1", "severity": "high", "category": "bug", "path": "a.go", "explanation": "completed file"},
				{"id": "f2", "severity": "high", "category": "bug", "path": "b.go", "explanation": "reused file"},
			},
		}
		raw, _ := json.Marshal(wire)
		run, err := factoryOCRReviewDecode(base, raw)
		if err != nil {
			t.Fatal(err)
		}
		if run.State != factoryOCRStateComplete || run.Truncated {
			t.Fatalf("decoded run state=%s truncated=%v, want complete/clean", run.State, run.Truncated)
		}
		if len(run.Findings) != 2 {
			t.Fatalf("findings = %+v, want both completed and reused files kept", run.Findings)
		}
		paths := map[string]bool{}
		for _, f := range run.Findings {
			paths[f.Path] = true
		}
		if !paths["a.go"] || !paths["b.go"] {
			t.Fatalf("kept paths = %v, want a.go and b.go", paths)
		}
	})

	t.Run("evidence with backticks widens the fence", func(t *testing.T) {
		run := factoryOCRTestComplete("review-1")
		run.Findings[0].Explanation = "replace the ```go fence``` and ```json block```"
		item, effect := factoryOCRPromptItem(factoryOCRModeAssisted, &run)
		section := factoryOCREvidenceSection(item, effect)
		if section == "" {
			t.Fatal("assisted evidence section is empty")
		}
		if !strings.Contains(section, "````json\n") {
			t.Fatalf("evidence block did not widen its fence:\n%s", section)
		}
		if !strings.Contains(section, "\n````\n") {
			t.Fatalf("evidence block did not close its widened fence:\n%s", section)
		}
		if !strings.Contains(section, "```go fence``` and ```json block```") {
			t.Fatalf("the explanation was dropped:\n%s", section)
		}
	})
}

// factoryOCRRunFixture is one item with a dispatched review effect and one
// round, the world a shadow OCR run is persisted against.
func factoryOCRRunFixture(t *testing.T) (*FactoryStore, FactoryItem, *FactoryController, time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	created, err := store.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	req := factoryReq()
	item, err := store.Update(created.ID, "seed-review", created.Version, json.RawMessage(`{"seed":"review"}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: req.Plan, Spec: req.Spec,
			PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now,
		}}
		dst.State = "reviewing"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.BaseSHA = "base"
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head"}}
		dst.Effects = []FactoryEffect{{
			ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
			Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head",
		}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	controller := NewFactoryController(store, nil, func() time.Time { return now })
	return store, item, controller, now
}

// factoryOCRTestKey is the key every run in this file is built from.
func factoryOCRTestKey(effectID string) FactoryOCRRun {
	return FactoryOCRRun{
		EffectID: effectID, ApprovalRevision: 1,
		BaseSHA: "base", HeadSHA: "head",
		Profile: "local", Digest: factoryOCRTestDigest('a'),
	}
}

func factoryOCRTestComplete(effectID string) FactoryOCRRun {
	run := factoryOCRTestKey(effectID)
	run.State = factoryOCRStateComplete
	run.RunID = "run-1"
	run.EngineVersion = "0.1.0"
	run.Provider = "local"
	run.Model = "qwen3-coder"
	run.SessionID = "ocr-session-1"
	run.ElapsedMS = 1234
	run.Coverage = &FactoryOCRCoverage{Selected: 1, Completed: 1, CompletedPaths: []string{"a.go"}}
	run.Usage = &FactoryOCRUsage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15}
	run.Findings = []FactoryOCRFinding{{
		ID: "f1", Severity: "high", Category: "bug", Path: "a.go",
		StartLine: 1, EndLine: 2, Explanation: "a defect",
	}}
	return run
}

func roundOCRRun(t *testing.T, store *FactoryStore, itemID string) *FactoryOCRRun {
	t.Helper()
	item, err := store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if len(item.Rounds) == 0 {
		t.Fatal("item has no round")
	}
	return item.Rounds[len(item.Rounds)-1].OCRRun
}

// factoryOCRRecoveryEffects is the minimal effects seam Recover needs: it
// observes an idle worker and runs no effect.
type factoryOCRRecoveryEffects struct{}

func (factoryOCRRecoveryEffects) Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{}, nil
}
func (factoryOCRRecoveryEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: "head", BaseSHA: "base", ObservedAt: time.Now().UTC(),
	}, nil
}

// TestFactoryOCRRun covers the bounded persisted run: matching reuse, guarded
// start and terminal mutations (stale events), restart between start and
// result, completed replay, oversized payload, invalid paths, carried review
// and zero change to legacy round bytes.
func TestFactoryOCRRun(t *testing.T) {
	t.Run("matching reuse is keyed to the approved range and digest", func(t *testing.T) {
		key := factoryOCRTestKey("review-1")
		complete := factoryOCRTestComplete("review-1")
		if !factoryOCRRunReusable(&complete, key) {
			t.Fatal("a matching complete run was not reusable")
		}
		unavailable := key
		unavailable.State = factoryOCRStateUnavailable
		unavailable.ReasonCode = "interrupted"
		if !factoryOCRRunReusable(&unavailable, key) {
			t.Fatal("a settled unavailable run was not reusable on resume")
		}
		cancelledRun := key
		cancelledRun.State = factoryOCRStateUnavailable
		cancelledRun.ReasonCode = "cancelled"
		if factoryOCRRunReusable(&cancelledRun, key) {
			t.Fatal("a cancelled run was offered as reusable evidence")
		}
		running := key
		running.State = factoryOCRStateRunning
		if factoryOCRRunReusable(&running, key) {
			t.Fatal("a running run was offered as terminal reuse")
		}
		for name, mutate := range map[string]func(*FactoryOCRRun){
			"effect":   func(r *FactoryOCRRun) { r.EffectID = "review-2" },
			"approval": func(r *FactoryOCRRun) { r.ApprovalRevision = 2 },
			"base":     func(r *FactoryOCRRun) { r.BaseSHA = "other" },
			"head":     func(r *FactoryOCRRun) { r.HeadSHA = "other" },
			"profile":  func(r *FactoryOCRRun) { r.Profile = "other" },
			"digest":   func(r *FactoryOCRRun) { r.Digest = factoryOCRTestDigest('b') },
		} {
			other := complete
			mutate(&other)
			if factoryOCRRunReusable(&other, key) {
				t.Fatalf("a run differing in %s was reused", name)
			}
		}
	})

	t.Run("guarded start and finish persist and replay", func(t *testing.T) {
		store, item, controller, _ := factoryOCRRunFixture(t)
		start := factoryOCRTestKey("review-1")
		if _, err := controller.factoryOCRRunStart(item.ID, "review-1", start); err != nil {
			t.Fatalf("start: %v", err)
		}
		got := roundOCRRun(t, store, item.ID)
		if got == nil || got.State != factoryOCRStateRunning || got.EffectID != "review-1" || got.Digest != start.Digest {
			t.Fatalf("running run = %+v", got)
		}
		complete := factoryOCRTestComplete("review-1")
		if _, err := controller.factoryOCRRunFinish(item.ID, "review-1", complete); err != nil {
			t.Fatalf("finish: %v", err)
		}
		got = roundOCRRun(t, store, item.ID)
		if got == nil || got.State != factoryOCRStateComplete || got.RunID != "run-1" || len(got.Findings) != 1 {
			t.Fatalf("completed run = %+v", got)
		}
		// A completed result replays identically through a reopened journal.
		dir := t.TempDir()
		replayStore, err := OpenFactoryStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		replayed, err := replayStore.Create(factoryReq(), time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		req := factoryReq()
		seeded, err := replayStore.Update(replayed.ID, "seed-replay", replayed.Version, json.RawMessage(`{"seed":"replay"}`), func(dst *FactoryItem) error {
			now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
			dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
			dst.State = "reviewing"
			dst.Branch = "marshal/factory/" + dst.ID
			dst.BaseSHA = "base"
			dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", OCRRun: &complete}}
			dst.Effects = []FactoryEffect{{ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head"}}
			return nil
		}, time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatalf("seed replay item: %v", err)
		}
		if err := replayStore.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := OpenFactoryStore(dir)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		defer reopened.Close()
		again, err := reopened.Get(seeded.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := again.Rounds[0].OCRRun; got == nil || got.State != factoryOCRStateComplete || got.RunID != "run-1" || len(got.Findings) != 1 || got.Findings[0].Path != "a.go" {
			t.Fatalf("replayed run = %+v", got)
		}
	})

	t.Run("stale events cannot overwrite evidence", func(t *testing.T) {
		store, item, controller, now := factoryOCRRunFixture(t)
		if _, err := controller.factoryOCRRunStart(item.ID, "review-1", factoryOCRTestKey("review-1")); err != nil {
			t.Fatal(err)
		}
		// A completion for a different effect, base, head, digest or approval
		// revision is refused and leaves the running record.
		for name, mutate := range map[string]func(*FactoryOCRRun){
			"approval": func(r *FactoryOCRRun) { r.ApprovalRevision = 2 },
			"base":     func(r *FactoryOCRRun) { r.BaseSHA = "other" },
			"head":     func(r *FactoryOCRRun) { r.HeadSHA = "other" },
			"digest":   func(r *FactoryOCRRun) { r.Digest = factoryOCRTestDigest('b') },
		} {
			bad := factoryOCRTestComplete("review-1")
			mutate(&bad)
			if _, err := controller.factoryOCRRunFinish(item.ID, "review-1", bad); !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("stale %s completion: %v, want conflict", name, err)
			}
		}
		if got := roundOCRRun(t, store, item.ID); got == nil || got.State != factoryOCRStateRunning {
			t.Fatalf("stale completion changed evidence: %+v", got)
		}
		// An approval change (a new revision) makes an old completion stale.
		current, err := store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		req := factoryReq()
		_, err = store.Update(item.ID, "approval-change", current.Version, json.RawMessage(`{"approval":2}`), func(dst *FactoryItem) error {
			dst.Approvals = append(dst.Approvals, FactoryApproval{
				Revision: 2, Plan: req.Plan, Spec: req.Spec,
				PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now,
			})
			dst.Effects[len(dst.Effects)-1].ApprovalRevision = 2
			if len(dst.Rounds) > 0 {
				dst.Rounds[len(dst.Rounds)-1].ApprovalRevision = 2
			}
			return nil
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := controller.factoryOCRRunFinish(item.ID, "review-1", factoryOCRTestComplete("review-1")); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("completion after approval change = %v, want conflict", err)
		}
		if got := roundOCRRun(t, store, item.ID); got == nil || got.State != factoryOCRStateRunning {
			t.Fatalf("evidence overwritten after approval change: %+v", got)
		}

		// A stop rejects a late completion too, and cannot overwrite.
		store2, item2, controller2, now2 := factoryOCRRunFixture(t)
		if _, err := controller2.factoryOCRRunStart(item2.ID, "review-1", factoryOCRTestKey("review-1")); err != nil {
			t.Fatal(err)
		}
		current2, err := store2.Get(item2.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store2.Update(item2.ID, "stop", current2.Version, json.RawMessage(`{"kind":"stop"}`), func(dst *FactoryItem) error {
			dst.State = "stopping"
			return nil
		}, now2); err != nil {
			t.Fatal(err)
		}
		if _, err := controller2.factoryOCRRunFinish(item2.ID, "review-1", factoryOCRTestComplete("review-1")); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("completion after stop = %v, want conflict", err)
		}
		if got := roundOCRRun(t, store2, item2.ID); got == nil || got.State != factoryOCRStateRunning {
			t.Fatalf("evidence overwritten after stop: %+v", got)
		}
	})

	t.Run("restart between start and result recovers unavailable", func(t *testing.T) {
		store, item, controller, now := factoryOCRRunFixture(t)
		if _, err := controller.factoryOCRRunStart(item.ID, "review-1", factoryOCRTestKey("review-1")); err != nil {
			t.Fatal(err)
		}
		// A fresh controller over the same journal is the restart.
		recovered := NewFactoryController(store, factoryOCRRecoveryEffects{}, func() time.Time { return now })
		if err := recovered.Recover(context.Background()); err != nil {
			t.Fatalf("recover: %v", err)
		}
		got := roundOCRRun(t, store, item.ID)
		if got == nil || got.State != factoryOCRStateUnavailable || got.ReasonCode == "" {
			t.Fatalf("recovered run = %+v, want unavailable with a reason", got)
		}
		if got.State == factoryOCRStateComplete || len(got.Findings) != 0 || got.Coverage != nil {
			t.Fatalf("an interrupted run fabricated a clean result: %+v", got)
		}
		if !factoryOCRRunReusable(got, factoryOCRTestKey("review-1")) {
			t.Fatal("an interrupted run should be reused without repeating paid work")
		}
	})

	t.Run("oversized payload is bounded and never looks complete", func(t *testing.T) {
		base := factoryOCRTestKey("review-1")
		findings := make([]FactoryOCRFinding, 0, 60)
		for n := 0; n < 60; n++ {
			findings = append(findings, FactoryOCRFinding{
				ID: fmt.Sprintf("f%d", n), Severity: "high", Category: "bug",
				Path: "a.go", StartLine: 1, EndLine: 1,
				Explanation: strings.Repeat("x", 4096),
			})
		}
		wire := map[string]any{
			"state": "complete", "runId": "run-1", "engineVersion": "0.1.0",
			"provider": "local", "model": "qwen3-coder",
			"coverage": map[string]any{"selected": 1, "completed": 1, "completedPaths": []string{"a.go"}},
			"findings": findings,
		}
		raw, _ := json.Marshal(wire)
		run, err := factoryOCRReviewDecode(base, raw)
		if err != nil {
			t.Fatalf("decode oversized: %v", err)
		}
		if len(run.Findings) > factoryOCRMaxFindings {
			t.Fatalf("findings = %d, want at most %d", len(run.Findings), factoryOCRMaxFindings)
		}
		evidence := 0
		for _, f := range run.Findings {
			evidence += len(f.Explanation)
		}
		if evidence > factoryOCRMaxEvidenceBytes {
			t.Fatalf("evidence = %d bytes, want at most %d", evidence, factoryOCRMaxEvidenceBytes)
		}
		if !run.Truncated || run.State != factoryOCRStatePartial {
			t.Fatalf("bounded run state=%s truncated=%v, want partial/truncated", run.State, run.Truncated)
		}
		// A raw answer over the wire bound is not decoded into anything clean.
		huge := bytes.Repeat([]byte("x"), factoryOCRMaxWireBytes+1)
		over, err := factoryOCRReviewDecode(base, huge)
		if err != nil {
			t.Fatalf("decode huge: %v", err)
		}
		if over.State != factoryOCRStateUnavailable || !over.Truncated || len(over.Findings) != 0 {
			t.Fatalf("oversized raw answer = %+v", over)
		}
		// Missing coverage and failed coverage cannot look complete either.
		missing, _ := factoryOCRReviewDecode(base, []byte(`{"state":"complete","findings":[]}`))
		if missing.State != factoryOCRStateUnavailable {
			t.Fatalf("complete without coverage = %+v, want unavailable", missing)
		}
		failed, _ := factoryOCRReviewDecode(base, []byte(`{"state":"complete","coverage":{"selected":2,"completed":1,"failed":1},"findings":[]}`))
		if failed.State != factoryOCRStatePartial {
			t.Fatalf("complete with failed coverage = %+v, want partial", failed)
		}
	})

	t.Run("invalid paths and unknown severity are handled independently", func(t *testing.T) {
		base := factoryOCRTestKey("review-1")
		wire := map[string]any{
			"state": "complete",
			"coverage": map[string]any{
				"selected": 1, "completed": 1,
				"completedPaths": []string{"src/main.go"},
				"excludedPaths":  []string{"vendor/x.go"},
			},
			"findings": []map[string]any{
				{"id": "f1", "severity": "weird", "path": "src/main.go", "explanation": "kept"},
				{"id": "f2", "severity": "high", "path": "/etc/passwd"},
				{"id": "f3", "severity": "high", "path": "../escape.go"},
				{"id": "f4", "severity": "high", "path": `a\b.go`},
				{"id": "f5", "severity": "high", "path": ".git/config"},
				{"id": "f6", "severity": "high", "path": ""},
				{"id": "f7", "severity": "high", "path": "other/file.go"},
			},
		}
		raw, _ := json.Marshal(wire)
		run, err := factoryOCRReviewDecode(base, raw)
		if err != nil {
			t.Fatal(err)
		}
		if run.State != factoryOCRStateComplete || len(run.Findings) != 1 {
			t.Fatalf("decoded run = %+v", run)
		}
		if run.Findings[0].Path != "src/main.go" || run.Findings[0].Severity != "unknown" {
			t.Fatalf("kept finding = %+v, want src/main.go with explicit unknown severity", run.Findings[0])
		}
		if run.Coverage == nil || len(run.Coverage.ExcludedPaths) != 1 || run.Coverage.ExcludedPaths[0] != "vendor/x.go" {
			t.Fatalf("coverage = %+v", run.Coverage)
		}
	})

	t.Run("carried review keeps provenance and drops old evidence on a new head", func(t *testing.T) {
		run := factoryOCRTestComplete("review-1")
		r := FactoryRound{
			HeadSHA:           "old-head",
			CarriedReviewFrom: "old-head",
			Review:            &FactoryReport{HeadSHA: "old-head", Outcome: "complete"},
			Acceptance:        &contract.FactoryAcceptance{DecisionID: "d1", HeadSHA: "old-head", Reason: "ok"},
			OCRRun:            &run,
		}
		factoryRoundMovesTo(&r, "new-head")
		if r.HeadSHA != "new-head" {
			t.Fatalf("head = %q, want new-head", r.HeadSHA)
		}
		if r.OCRRun != nil {
			t.Fatalf("old evidence stayed on a new candidate: %+v", r.OCRRun)
		}
		if r.Acceptance != nil {
			t.Fatal("acceptance stayed on a new head")
		}
		if r.CarriedReviewFrom != "old-head" || r.Review == nil || r.Review.HeadSHA != "old-head" {
			t.Fatalf("carried review lost its provenance: carried=%q review=%+v", r.CarriedReviewFrom, r.Review)
		}
	})

	t.Run("zero legacy changes", func(t *testing.T) {
		legacy := `{"number":1,"approvalRevision":1,"implementEffectId":"e-1","baseSha":"base","headSha":"head","treeSha":"tree","ci":null,"implementation":null,"review":null,"startedAt":"2026-11-17T09:10:00Z","finishedAt":"2026-11-17T10:05:00Z"}`
		var round FactoryRound
		if err := json.Unmarshal([]byte(legacy), &round); err != nil {
			t.Fatal(err)
		}
		if round.OCRRun != nil {
			t.Fatalf("legacy round decoded an ocr run: %+v", round.OCRRun)
		}
		raw, err := json.Marshal(round)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != legacy {
			t.Fatalf("legacy round replay changed bytes:\n got %s\nwant %s", raw, legacy)
		}
	})

	t.Run("a start and a set-aside replace a cancelled run of the same key", func(t *testing.T) {
		seed := func(t *testing.T, run *FactoryOCRRun) (*FactoryStore, FactoryItem, *FactoryController) {
			t.Helper()
			store, item, controller, now := factoryOCRRunFixture(t)
			current, err := store.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			copied := *run
			updated, err := store.Update(item.ID, "seed-ocr-run", current.Version, json.RawMessage(`{"seed":"ocr-run"}`), func(dst *FactoryItem) error {
				dst.Rounds[0].OCRRun = &copied
				return nil
			}, now)
			if err != nil {
				t.Fatal(err)
			}
			return store, updated, controller
		}
		cancelled := factoryOCRTestKey("review-1")
		cancelled.State = factoryOCRStateUnavailable
		cancelled.ReasonCode = "cancelled"

		store, item, controller := seed(t, &cancelled)
		if _, err := controller.factoryOCRRunStart(item.ID, "review-1", factoryOCRTestKey("review-1")); err != nil {
			t.Fatalf("start over a cancelled run: %v", err)
		}
		if got := roundOCRRun(t, store, item.ID); got == nil || got.State != factoryOCRStateRunning || got.ReasonCode != factoryOCRWaitingReason {
			t.Fatalf("run started over a cancelled one = %+v", got)
		}

		complete := factoryOCRTestComplete("review-1")
		store2, item2, controller2 := seed(t, &complete)
		if _, err := controller2.factoryOCRRunStart(item2.ID, "review-1", factoryOCRTestKey("review-1")); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("start over a complete run = %v, want ErrFactoryConflict", err)
		}
		if got := roundOCRRun(t, store2, item2.ID); got == nil || got.State != factoryOCRStateComplete || got.RunID != complete.RunID {
			t.Fatalf("a refused start changed the complete run: %+v", got)
		}

		store3, item3, controller3 := seed(t, &cancelled)
		if err := controller3.factoryOCRSetAside(item3.ID, "review-1", factoryOCRTestKey("review-1"), factoryOCRStateSkipped, "empty_delta"); err != nil {
			t.Fatalf("set-aside over a cancelled run: %v", err)
		}
		if got := roundOCRRun(t, store3, item3.ID); got == nil || got.State != factoryOCRStateSkipped || got.ReasonCode != "empty_delta" {
			t.Fatalf("set-aside run over a cancelled one = %+v", got)
		}
	})
}

// factoryOCRCapturedParams returns the newest captured frame's params for
// method, decoded into a map.
func factoryOCRCapturedParams(t *testing.T, tr *captureTransport, method string) map[string]any {
	t.Helper()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for n := len(tr.seen) - 1; n >= 0; n-- {
		if tr.seen[n].method != method {
			continue
		}
		var params map[string]any
		if err := json.Unmarshal([]byte(tr.seen[n].params), &params); err != nil {
			t.Fatalf("decode %s params: %v", method, err)
		}
		return params
	}
	t.Fatalf("no %s frame captured; got %v", method, tr.seen)
	return nil
}

// factoryOCRWorkerParam asserts a lifecycle frame carries the trusted reviewer
// ocrWorker binding for project and worker.
func factoryOCRWorkerParam(t *testing.T, method string, params map[string]any, project, worker string) {
	t.Helper()
	got, _ := params["ocrWorker"].(map[string]any)
	if got == nil || got["project"] != project || got["worker"] != worker {
		t.Fatalf("%s ocrWorker = %v, want project %q and worker %q", method, params["ocrWorker"], project, worker)
	}
}

// TestFactoryOCRWorkerRebind proves a reviewer session whose process, connection
// or session was restored or recreated keeps its trusted ocrWorker binding, so
// session/ocr_review keeps working after a restart (factory OCR D2).
func TestFactoryOCRWorkerRebind(t *testing.T) {
	ctx := context.Background()

	t.Run("a restored reviewer session keeps ocrWorker on session/load", func(t *testing.T) {
		root, base, head := ocrShadowRepo(t)
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		agent, ok := fx.fleet.ws.Agent(fx.worker.AgentID)
		if !ok {
			t.Fatal("the fixture recorded no agent")
		}
		rt := fx.fleet.runtimes[fx.worker.AgentID]
		if err := fx.fleet.restoreSession(ctx, rt, agent); err != nil {
			t.Fatalf("restore session: %v", err)
		}
		params := factoryOCRCapturedParams(t, fx.tr, "session/load")
		factoryOCRWorkerParam(t, "session/load", params, "/p", "reviewer:spawn-s1")
	})

	t.Run("a resumed reviewer session keeps ocrWorker on session/resume", func(t *testing.T) {
		tr := &captureTransport{results: map[string]json.RawMessage{"session/load": json.RawMessage(`{}`)}}
		child := &Child{Transport: tr}
		if err := child.Start(); err != nil {
			t.Fatalf("start: %v", err)
		}
		t.Cleanup(child.Stop)
		reg := NewRegistry(child)
		ctx, cancel := testContext(t)
		defer cancel()
		if err := reg.LoadFleetRoutedOCR(ctx, AgentPath("/w"), "s1", nil,
			&factoryOCRWorkerBinding{Project: "/p", Worker: "reviewer:spawn-s1"}, nil); err != nil {
			t.Fatalf("load: %v", err)
		}
		reg.resumeAll()
		params := factoryOCRCapturedParams(t, tr, "session/resume")
		factoryOCRWorkerParam(t, "session/resume", params, "/p", "reviewer:spawn-s1")
	})

	t.Run("a freshly recovered reviewer session binds ocrWorker on session/new", func(t *testing.T) {
		fx := newFactorySubagentWorkerFixture(t)
		approval := fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{})
		approval.Config.OCR = ocrShadowConfig()
		item := fx.item("i-1", approval)
		previous := fx.recoverableWorker(t, item, "reviewer", FactoryWorker{ApprovalRevision: 1})
		worker, err := fx.f.ResumeFactoryWorkerFresh(ctx, item, previous)
		if err != nil {
			t.Fatalf("fresh resume: %v", err)
		}
		fx.mu.Lock()
		tr := fx.runtimes[worker.AgentID]
		fx.mu.Unlock()
		if tr == nil {
			t.Fatal("the fresh resume recorded no runtime")
		}
		params := factoryOCRCapturedParams(t, tr, "session/new")
		factoryOCRWorkerParam(t, "session/new", params, fx.root, "reviewer:spawn-1")
		saved, ok := fx.f.ws.Agent(worker.AgentID)
		if !ok || saved.OCRWorker == nil || saved.OCRWorker.Project != fx.root || saved.OCRWorker.Worker != "reviewer:spawn-1" {
			t.Fatalf("saved agent ocrWorker = %+v", saved.OCRWorker)
		}
	})
}

// TestFactoryOCRCommandParity proves the MCP authorized command path and the
// follow-up confirmation enforce the same OCR verification and resolution as the
// Studio paths: a drifted descriptor conflicts, and an unresolved selection
// resolves against the host before it is stored.
func TestFactoryOCRCommandParity(t *testing.T) {
	ctx := context.Background()
	d1, d2 := factoryOCRTestDigest('a'), factoryOCRTestDigest('b')
	principal := func(f *factoryDefaultsFixture) factoryPrincipal {
		return factoryPrincipal{ClientID: "c1", ProjectID: f.root, Action: factoryCapabilityApproveAndQueue}
	}

	t.Run("authorized approve refuses a drifted ocr digest", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d1, true))
		req := factoryOCRHandoff(f, "mcp-approve-stale")
		req.Config.OCR = factoryOCRShadowConfig("local")
		item := f.created(t, req)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d2, true))
		_, err := f.api.CommandAuthorized(ctx, item.ID, FactoryCommand{
			RequestID: "mcp-approve-stale-cmd", Kind: "approve", ExpectedVersion: item.Version,
		}, principal(f))
		if !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("authorized approve error = %v, want ErrFactoryConflict", err)
		}
		stored, err := f.store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.State != "draft" || len(stored.Approvals) != 0 {
			t.Fatalf("a drifted approval changed the item: state=%s approvals=%d", stored.State, len(stored.Approvals))
		}
	})

	t.Run("authorized retry refuses a drifted ocr replacement", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d1, true))
		req := factoryOCRHandoff(f, "mcp-retry-stale")
		req.Config.OCR = factoryOCRShadowConfig("local")
		item := f.created(t, req)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d2, true))
		replacement := factoryOCRHandoff(f, "mcp-retry-stale")
		replacement.Config.OCR = &FactoryOCRConfig{
			Mode: "shadow", Profile: "local", Digest: d1,
			Origin: "http://127.0.0.1:11434", Model: "qwen3-coder", Version: "0.1.0",
		}
		_, err := f.api.CommandAuthorized(ctx, item.ID, FactoryCommand{
			RequestID: "mcp-retry-stale-cmd", Kind: "retry", ExpectedVersion: item.Version,
			DecisionID: "decision-1", Reason: "continue with ocr", AdditionalRounds: 5,
			Replacement: &replacement,
		}, principal(f))
		if !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("authorized retry with a drifted replacement = %v, want ErrFactoryConflict", err)
		}
	})

	t.Run("authorized retry resolves an unresolved ocr selection", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d1, true))
		req := factoryOCRHandoff(f, "mcp-retry-resolve")
		req.Config.OCR = factoryOCRShadowConfig("local")
		item := f.created(t, req)
		// A retry is answered only on an item stopped for a decision.
		var err error
		item, err = f.store.Update(item.ID, "stopped-decision", item.Version, json.RawMessage(`{"decision":true}`), func(dst *FactoryItem) error {
			dst.State = "needs_input"
			dst.Decision = &FactoryDecision{ID: "decision-1", Kind: "worker_failed"}
			return nil
		}, time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		replacement := factoryOCRHandoff(f, "mcp-retry-resolve")
		replacement.Config.OCR = &FactoryOCRConfig{Mode: "shadow", Profile: "local"}
		retried, err := f.api.CommandAuthorized(ctx, item.ID, FactoryCommand{
			RequestID: "mcp-retry-resolve-cmd", Kind: "retry", ExpectedVersion: item.Version,
			DecisionID: "decision-1", Reason: "continue with ocr", AdditionalRounds: 5, AdditionalMerges: 5,
			Replacement: &replacement,
		}, principal(f))
		if err != nil {
			t.Fatalf("authorized retry: %v", err)
		}
		if len(retried.Approvals) == 0 {
			t.Fatal("the retry recorded no approval")
		}
		ocr := retried.Approvals[len(retried.Approvals)-1].Config.OCR
		if ocr == nil || ocr.Mode != "shadow" || ocr.Profile != "local" || ocr.Digest != d1 ||
			ocr.Origin != "http://127.0.0.1:11434" || ocr.Model != "qwen3-coder" || ocr.Version != "0.1.0" {
			t.Fatalf("retry approval ocr = %+v, want the resolved host descriptor", ocr)
		}
	})

	t.Run("follow-up confirm resolves and verifies the ocr selection", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d1, true))
		req := factoryOCRHandoff(f, "follow-up-source")
		req.Config.OCR = factoryOCRShadowConfig("local")
		item := f.created(t, req)
		item, err := f.api.Command(ctx, item.ID, FactoryCommand{
			RequestID: "approve-source", Kind: "approve", ExpectedVersion: item.Version,
		})
		if err != nil {
			t.Fatalf("approve source: %v", err)
		}
		active := item.Approvals[len(item.Approvals)-1]
		plan, spec := "revised plan\n", "revised spec"
		item, err = f.api.Command(ctx, item.ID, FactoryCommand{
			RequestID: "propose-follow-up", Kind: "revision_propose", ExpectedVersion: item.Version,
			Revision: &FactoryRevisionCommand{
				BaseRevision: active.Revision, BaseHash: active.PlanHash,
				Plan: plan, Spec: spec, CandidateHash: FactoryPlanHash(plan, spec),
			},
		})
		if err != nil {
			t.Fatalf("propose: %v", err)
		}
		p := item.Proposals[len(item.Proposals)-1]
		item, err = f.api.Command(ctx, item.ID, FactoryCommand{
			RequestID: "authorize-follow-up", Kind: "revision_authorize", ExpectedVersion: item.Version,
			Revision: &FactoryRevisionCommand{
				ProposalID: p.ID, ProposalVersion: p.Version,
				BaseRevision: p.BaseRevision, BaseHash: p.BaseHash, CandidateHash: p.CandidateHash,
				Routing: "follow_up", Strategy: "hold",
			},
		})
		if err != nil {
			t.Fatalf("authorize: %v", err)
		}
		p = item.Proposals[len(item.Proposals)-1]
		if p.Status != "follow_up_pending" {
			t.Fatalf("proposal status = %q, want follow_up_pending", p.Status)
		}
		confirm := func(requestID string, ocr *FactoryOCRConfig) (FactoryItem, error) {
			followUp := factoryOCRHandoff(f, "follow-up-"+requestID)
			followUp.Config.OCR = ocr
			return f.api.Command(ctx, item.ID, FactoryCommand{
				RequestID: requestID, Kind: "revision_follow_up_confirm", ExpectedVersion: item.Version,
				Revision: &FactoryRevisionCommand{
					ProposalID: p.ID, ProposalVersion: p.Version,
					CandidateHash: p.CandidateHash, FollowUp: &followUp,
				},
			})
		}
		// A forged descriptor is refused before the follow-up is stored.
		forged := &FactoryOCRConfig{
			Mode: "shadow", Profile: "local", Digest: d2,
			Origin: "http://127.0.0.1:11434", Model: "qwen3-coder", Version: "0.1.0",
		}
		if _, err := confirm("confirm-forged", forged); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("follow-up with a forged descriptor = %v, want ErrFactoryConflict", err)
		}
		if len(f.store.List()) != 1 {
			t.Fatalf("the refused follow-up created a draft: %d items", len(f.store.List()))
		}
		// A selection that carries only mode and profile resolves against the
		// host and is stored on the new draft.
		if _, err := confirm("confirm-resolved", &FactoryOCRConfig{Mode: "shadow", Profile: "local"}); err != nil {
			t.Fatalf("follow-up resolution: %v", err)
		}
		items := f.store.List()
		if len(items) != 2 {
			t.Fatalf("items = %d, want the source and one follow-up", len(items))
		}
		var created FactoryItem
		for _, it := range items {
			if it.ID != item.ID {
				created = it
			}
		}
		ocr := created.Draft.Config.OCR
		if ocr == nil || ocr.Mode != "shadow" || ocr.Profile != "local" || ocr.Digest != d1 ||
			ocr.Origin != "http://127.0.0.1:11434" || ocr.Model != "qwen3-coder" || ocr.Version != "0.1.0" {
			t.Fatalf("follow-up draft ocr = %+v, want the resolved host descriptor", ocr)
		}
	})
}

// TestFactoryOCREvidenceHardening covers the bridge's evidence hardening:
// single-line fields collapse line breaks and flag invalid UTF-8, the bridge
// bounds align with the host's, overlong paths are dropped rather than
// fabricated, unavailable comparisons skip their buckets, identical run
// identities are refused, set-aside lands atomically, and the shadow pass
// cancels, dedupes and surfaces start refusals.
func TestFactoryOCREvidenceHardening(t *testing.T) {
	t.Run("single-line fields collapse line breaks and flag invalid UTF-8", func(t *testing.T) {
		got, changed := factoryOCRClipString("a\nb\tc", 100, false)
		if got != "a b c" || !changed {
			t.Fatalf("single-line clip = %q changed=%v, want spaces and changed", got, changed)
		}
		got, changed = factoryOCRClipString("a\nb\tc", 100, true)
		if got != "a\nb\tc" || changed {
			t.Fatalf("multiline clip = %q changed=%v, want newlines kept", got, changed)
		}
		got, changed = factoryOCRClipString("bad\xffutf8", 100, false)
		if got != "badutf8" || !changed {
			t.Fatalf("invalid UTF-8 clip = %q changed=%v, want stripped and marked", got, changed)
		}
	})

	t.Run("host-length outputs align with the bridge bounds", func(t *testing.T) {
		base := factoryOCRTestKey("review-1")
		// Use exactly the host's bounds (128 engine version, 64 provider,
		// 256 model, 256 run id, 128 category): a host result at its bound
		// must never be clipped by the bridge.
		model := strings.Repeat("m", factoryOCRMaxModelBytes)
		version := strings.Repeat("v", factoryOCRMaxVersionBytes)
		provider := strings.Repeat("p", factoryOCRMaxProviderBytes)
		runID := strings.Repeat("r", factoryOCRMaxRunIDBytes)
		category := strings.Repeat("c", factoryOCRMaxCategoryBytes)
		wire := map[string]any{
			"state": "complete", "runId": runID,
			"engineVersion": version, "provider": provider, "model": model,
			"coverage": map[string]any{"selected": 1, "completed": 1, "completedPaths": []string{"a.go"}},
			"findings": []map[string]any{
				{"id": "f1", "severity": "high", "category": category, "path": "a.go", "explanation": "a defect"},
			},
		}
		raw, _ := json.Marshal(wire)
		run, err := factoryOCRReviewDecode(base, raw)
		if err != nil {
			t.Fatal(err)
		}
		if run.State != factoryOCRStateComplete || run.Truncated {
			t.Fatalf("decoded run state=%s truncated=%v, want complete and clean", run.State, run.Truncated)
		}
		if run.Model != model || run.EngineVersion != version || run.Provider != provider || run.RunID != runID {
			t.Fatalf("host-length identity was clipped: %+v", run)
		}
		if len(run.Findings) != 1 || run.Findings[0].Category != category {
			t.Fatalf("host-length category was clipped: %+v", run.Findings)
		}
	})

	t.Run("an overlong path is dropped and marked truncated", func(t *testing.T) {
		base := factoryOCRTestKey("review-1")
		longPath := "a/" + strings.Repeat("x", factoryOCRMaxPathBytes) + ".go"
		wire := map[string]any{
			"state": "complete",
			"coverage": map[string]any{
				"selected": 1, "completed": 1,
				"completedPaths": []string{longPath, "a.go"},
			},
			"findings": []map[string]any{
				{"id": "f1", "severity": "high", "category": "bug", "path": longPath, "explanation": "dropped"},
				{"id": "f2", "severity": "high", "category": "bug", "path": "a.go", "explanation": "kept"},
			},
		}
		raw, _ := json.Marshal(wire)
		run, err := factoryOCRReviewDecode(base, raw)
		if err != nil {
			t.Fatal(err)
		}
		if run.State != factoryOCRStatePartial || !run.Truncated {
			t.Fatalf("decoded run state=%s truncated=%v, want partial and truncated", run.State, run.Truncated)
		}
		if run.Coverage == nil || len(run.Coverage.CompletedPaths) != 1 || run.Coverage.CompletedPaths[0] != "a.go" {
			t.Fatalf("coverage paths = %+v, want only the real path", run.Coverage)
		}
		if len(run.Findings) != 1 || run.Findings[0].Path != "a.go" {
			t.Fatalf("findings = %+v, want only the real path", run.Findings)
		}
	})

	t.Run("unavailable comparisons skip buckets and reject identical identities", func(t *testing.T) {
		unavailable := &FactoryOCRComparison{
			State: "unavailable", ReasonCode: "no_session", AfterSessionID: "ocr-session-2",
			New: []FactoryOCRComparisonFinding{{
				Path: "a.go", Category: strings.Repeat("c", factoryOCRMaxCategoryBytes+16),
				Explanation: "never decoded",
			}},
		}
		out, truncated := factoryOCRComparisonSanitize(unavailable, true)
		if truncated {
			t.Fatal("an unavailable comparison was marked truncated by its buckets")
		}
		if out == nil || out.State != factoryOCRStateUnavailable || len(out.New) != 0 {
			t.Fatalf("unavailable comparison = %+v", out)
		}
		same := &FactoryOCRComparison{
			State: "available", BeforeSessionID: "ocr-session-2", AfterSessionID: "ocr-session-2",
			New: []FactoryOCRComparisonFinding{{Path: "a.go", Category: "bug", Explanation: "x"}},
		}
		identity := factoryOCRComparisonIdentity(same, "ocr-session-2")
		if identity == nil || identity.State != factoryOCRStateUnavailable ||
			identity.ReasonCode != "identity_mismatch" || len(identity.New) != 0 {
			t.Fatalf("same before/after session identity = %+v, want unavailable", identity)
		}
		longPath := "a/" + strings.Repeat("x", factoryOCRMaxPathBytes) + ".go"
		comparison := &FactoryOCRComparison{
			State: "available", BeforeSessionID: "ocr-session-1", AfterSessionID: "ocr-session-2",
			New: []FactoryOCRComparisonFinding{
				{Path: longPath, Category: "bug", Explanation: "dropped"},
				{Path: "a.go", Category: "bug", Explanation: "kept"},
			},
		}
		comp, cut := factoryOCRComparisonSanitize(comparison, true)
		if !cut || len(comp.New) != 1 || comp.New[0].Path != "a.go" {
			t.Fatalf("overlong comparison path = %+v truncated=%v, want dropped and marked", comp, cut)
		}
	})

	t.Run("set-aside lands in one guarded mutation and leaves no running entry", func(t *testing.T) {
		store, item, controller, _ := factoryOCRRunFixture(t)
		key := factoryOCRTestKey("review-1")
		if err := controller.factoryOCRSetAside(item.ID, "review-1", key, factoryOCRStateSkipped, "empty_delta"); err != nil {
			t.Fatalf("set aside: %v", err)
		}
		after, err := store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if after.Version != item.Version+1 {
			t.Fatalf("set-aside journal version = %d, want one mutation from %d", after.Version, item.Version)
		}
		got := after.Rounds[0].OCRRun
		if got == nil || got.State != factoryOCRStateSkipped || got.ReasonCode != "empty_delta" ||
			got.Coverage != nil || len(got.Findings) != 0 || got.Truncated {
			t.Fatalf("set-aside run = %+v", got)
		}

		// A refused set-aside leaves the round untouched, never running.
		store2, item2, controller2, now2 := factoryOCRRunFixture(t)
		current, err := store2.Get(item2.ID)
		if err != nil {
			t.Fatal(err)
		}
		stopped, err := store2.Update(item2.ID, "stop-item", current.Version, json.RawMessage(`{"seed":"stop"}`), func(dst *FactoryItem) error {
			dst.State = "stopping"
			return nil
		}, now2)
		if err != nil {
			t.Fatal(err)
		}
		if err := controller2.factoryOCRSetAside(stopped.ID, "review-1", factoryOCRTestKey("review-1"), factoryOCRStateSkipped, "empty_delta"); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("set aside on a stopping item = %v, want ErrFactoryConflict", err)
		}
		unchanged, err := store2.Get(item2.ID)
		if err != nil {
			t.Fatal(err)
		}
		if unchanged.Version != stopped.Version || unchanged.Rounds[0].OCRRun != nil {
			t.Fatalf("a refused set-aside changed the round: version=%d run=%+v", unchanged.Version, unchanged.Rounds[0].OCRRun)
		}
	})

	t.Run("the shadow pass cancels during ancestry and never journals base_unavailable", func(t *testing.T) {
		root, base, head := ocrShadowRepo(t)
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		now := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
		current, err := fx.store.Get(fx.item.ID)
		if err != nil {
			t.Fatal(err)
		}
		updated, err := fx.store.Update(fx.item.ID, "seed-repair", current.Version, json.RawMessage(`{"seed":"repair"}`), func(dst *FactoryItem) error {
			dst.Rounds = []FactoryRound{
				{Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: base,
					Review: &FactoryReport{Outcome: "complete", HeadSHA: base, BaseSHA: base}},
				{Number: 2, ApprovalRevision: 1, BaseSHA: base, HeadSHA: head},
			}
			dst.Effects[0].Round = 2
			dst.Effects[0].ExpectedBase = base
			dst.Effects[0].ExpectedHead = head
			return nil
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		fx.fleet.git = &gitRunner{exec: func(string, []string, ...string) ([]byte, error) {
			cancel()
			return nil, errors.New("git interrupted")
		}}
		rt := fx.fleet.runtimes[fx.worker.AgentID]
		err = fx.workers.factoryOCRShadowPass(ctx, updated, updated.Effects[0], fx.worker, rt)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled ancestry shadow pass = %v, want context.Canceled", err)
		}
		after, err := fx.store.Get(fx.item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := after.Rounds[1].OCRRun; got != nil {
			t.Fatalf("a cancelled ancestry check journaled %+v, want nothing", got)
		}
	})

	t.Run("the shadow pass never launches a duplicate RPC or hides a refused start", func(t *testing.T) {
		root, base, head := ocrShadowRepo(t)
		ctx := context.Background()

		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		want := FactoryOCRRun{
			EffectID: "review-1", ApprovalRevision: 1, BaseSHA: base, HeadSHA: head,
			Profile: "local", Digest: factoryOCRTestDigest('a'),
		}
		if _, err := fx.controller.factoryOCRRunStart(fx.item.ID, "review-1", want); err != nil {
			t.Fatalf("seed running run: %v", err)
		}
		rt := fx.fleet.runtimes[fx.worker.AgentID]
		if err := fx.workers.factoryOCRShadowPass(ctx, fx.item, fx.effect, fx.worker, rt); err != nil {
			t.Fatalf("already recorded shadow pass = %v, want nil", err)
		}
		if n := fx.calls("session/ocr_review"); n != 0 {
			t.Fatalf("an already recorded run launched %d duplicate OCR RPCs", n)
		}

		// A start refused for another range or state is surfaced, never hidden.
		fx2 := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		current, err := fx2.store.Get(fx2.item.ID)
		if err != nil {
			t.Fatal(err)
		}
		other := want
		other.Digest = factoryOCRTestDigest('b')
		other.State = factoryOCRStateSkipped
		other.ReasonCode = "empty_delta"
		seeded, err := fx2.store.Update(fx2.item.ID, "seed-other", current.Version, json.RawMessage(`{"seed":"other"}`), func(dst *FactoryItem) error {
			dst.Rounds[0].OCRRun = &other
			return nil
		}, time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		rt2 := fx2.fleet.runtimes[fx2.worker.AgentID]
		if err := fx2.workers.factoryOCRShadowPass(ctx, seeded, seeded.Effects[0], fx2.worker, rt2); err == nil {
			t.Fatal("a refused start was silently discarded")
		}
		if n := fx2.calls("session/ocr_review"); n != 0 {
			t.Fatalf("a refused start still launched %d OCR RPCs", n)
		}
	})
}

// factoryOCRSecondReviewFixture adds a second dispatched review effect to the
// round-1 fixture, optionally seeding the round's OCR run.
func factoryOCRSecondReviewFixture(t *testing.T, run *FactoryOCRRun) (*FactoryStore, FactoryItem, *FactoryController, time.Time) {
	t.Helper()
	store, item, controller, now := factoryOCRRunFixture(t)
	current, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := store.Update(item.ID, "seed-review-2", current.Version, json.RawMessage(`{"seed":"review-2"}`), func(dst *FactoryItem) error {
		if run != nil {
			copied := *run
			dst.Rounds[0].OCRRun = &copied
		}
		dst.Effects[0].Status = "completed"
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "review-2", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
			Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head",
		})
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return store, updated, controller, now
}

// TestFactoryOCRRunAdopt proves a later review effect adopts the round's
// settled run for the same range, unchanged, and refuses every run it may not
// adopt without writing to the journal.
func TestFactoryOCRRunAdopt(t *testing.T) {
	t.Run("complete and unavailable runs move with their evidence", func(t *testing.T) {
		complete := factoryOCRTestComplete("review-1")
		store, item, controller, _ := factoryOCRSecondReviewFixture(t, &complete)
		want := factoryOCRTestKey("review-2")
		adopted, err := controller.factoryOCRRunAdopt(item.ID, "review-2", want)
		if err != nil || !adopted {
			t.Fatalf("adopt complete = %v, %v, want true, nil", adopted, err)
		}
		got := roundOCRRun(t, store, item.ID)
		if got == nil || got.EffectID != "review-2" || got.State != factoryOCRStateComplete ||
			got.RunID != "run-1" || len(got.Findings) != 1 || got.Findings[0].ID != "f1" {
			t.Fatalf("adopted complete run = %+v", got)
		}

		unavailable := factoryOCRTestKey("review-1")
		unavailable.State = factoryOCRStateUnavailable
		unavailable.ReasonCode = "busy"
		store2, item2, controller2, _ := factoryOCRSecondReviewFixture(t, &unavailable)
		adopted, err = controller2.factoryOCRRunAdopt(item2.ID, "review-2", factoryOCRTestKey("review-2"))
		if err != nil || !adopted {
			t.Fatalf("adopt unavailable = %v, %v, want true, nil", adopted, err)
		}
		got = roundOCRRun(t, store2, item2.ID)
		if got == nil || got.EffectID != "review-2" || got.State != factoryOCRStateUnavailable || got.ReasonCode != "busy" {
			t.Fatalf("adopted unavailable run = %+v", got)
		}
	})

	t.Run("a run that may not move changes nothing", func(t *testing.T) {
		running := factoryOCRTestKey("review-1")
		running.State = factoryOCRStateRunning
		cancelled := factoryOCRTestKey("review-1")
		cancelled.State = factoryOCRStateUnavailable
		cancelled.ReasonCode = "cancelled"
		otherHead := factoryOCRTestComplete("review-1")
		otherHead.HeadSHA = "other"
		otherDigest := factoryOCRTestComplete("review-1")
		otherDigest.Digest = factoryOCRTestDigest('b')
		sameEffect := factoryOCRTestComplete("review-2")
		for name, tc := range map[string]struct {
			run  *FactoryOCRRun
			want FactoryOCRRun
		}{
			"no run":       {nil, factoryOCRTestKey("review-2")},
			"running":      {&running, factoryOCRTestKey("review-2")},
			"cancelled":    {&cancelled, factoryOCRTestKey("review-2")},
			"other head":   {&otherHead, factoryOCRTestKey("review-2")},
			"other digest": {&otherDigest, factoryOCRTestKey("review-2")},
			"same effect":  {&sameEffect, factoryOCRTestKey("review-2")},
		} {
			t.Run(name, func(t *testing.T) {
				store, item, controller, _ := factoryOCRSecondReviewFixture(t, tc.run)
				before, err := store.Get(item.ID)
				if err != nil {
					t.Fatal(err)
				}
				adopted, err := controller.factoryOCRRunAdopt(item.ID, "review-2", tc.want)
				if err != nil || adopted {
					t.Fatalf("adopt = %v, %v, want false, nil", adopted, err)
				}
				after, err := store.Get(item.ID)
				if err != nil {
					t.Fatal(err)
				}
				if after.Version != before.Version {
					t.Fatalf("refused adopt wrote to the journal: version %d -> %d", before.Version, after.Version)
				}
				got := after.Rounds[0].OCRRun
				if tc.run == nil {
					if got != nil {
						t.Fatalf("adopt created a run: %+v", got)
					}
					return
				}
				if got == nil || got.EffectID != tc.run.EffectID {
					t.Fatalf("refused adopt changed the run: %+v", got)
				}
			})
		}
	})
}

// TestFactoryOCRStartReplacesAnEarlierEffect proves a start for a new review
// effect replaces a run left by an earlier effect, while a repeat start for the
// same effect still answers ErrFactoryOCRAlreadyRecorded.
func TestFactoryOCRStartReplacesAnEarlierEffect(t *testing.T) {
	earlier := factoryOCRTestComplete("review-1")
	earlier.Digest = factoryOCRTestDigest('b')
	store, item, controller, _ := factoryOCRSecondReviewFixture(t, &earlier)
	want := factoryOCRTestKey("review-2")
	if _, err := controller.factoryOCRRunStart(item.ID, "review-2", want); err != nil {
		t.Fatalf("start for the second effect: %v", err)
	}
	got := roundOCRRun(t, store, item.ID)
	if got == nil || got.EffectID != "review-2" || got.State != factoryOCRStateRunning || got.Digest != want.Digest {
		t.Fatalf("started run = %+v", got)
	}
	if _, err := controller.factoryOCRRunStart(item.ID, "review-2", want); !errors.Is(err, ErrFactoryOCRAlreadyRecorded) {
		t.Fatalf("repeat start = %v, want ErrFactoryOCRAlreadyRecorded", err)
	}
}

// TestFactoryOCRBackgroundFits proves the background sent to the engine fits
// its 8,000-byte limit while keeping the commits, instructions, findings and
// the starts of the spec and plan.
func TestFactoryOCRBackgroundFits(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	req := factoryReq()
	req.Config.ReviewerInstructions = "INSTRUCTION-MARKER: check every error path."
	approval := FactoryApproval{
		Revision: 1, Plan: "PLANSTART:" + strings.Repeat("é", 10000),
		Spec:     "SPECSTART:" + strings.Repeat("ü", 5000),
		PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now,
	}
	item := FactoryItem{
		ID: "item-1", Approvals: []FactoryApproval{approval},
		Rounds: []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head",
				Review: &FactoryReport{Outcome: "complete", Findings: []contract.ReviewFinding{{
					Severity: "high", Path: "a.go", Title: "Earlier title", Body: "earlier body",
				}}}},
			{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head"},
		},
	}
	effect := FactoryEffect{
		ID: "review-2", Kind: "review", Round: 2, ApprovalRevision: 1,
		ExpectedBase: "base", ExpectedHead: "head",
	}
	got := factoryOCRBackground(item, effect, approval)
	if len(got) > factoryOCRMaxBackgroundBytes {
		t.Fatalf("background = %d bytes, cap %d", len(got), factoryOCRMaxBackgroundBytes)
	}
	if !utf8.ValidString(got) {
		t.Fatal("background is not valid UTF-8")
	}
	for _, want := range []string{
		"Review base SHA: base", "Candidate head SHA: head",
		"Reviewer instructions:", "INSTRUCTION-MARKER",
		"Earlier findings on this approval:", "- round 1 [high] Earlier title (a.go): earlier body",
		"Approved spec:", "SPECSTART:",
		"Approved plan:", "PLANSTART:",
		"(shortened)",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("background is missing %q:\n%s", want, got)
		}
	}
}

// TestFactoryOCRBackgroundShortIsWhole proves a short plan and spec appear
// whole, with no shortened mark.
func TestFactoryOCRBackgroundShortIsWhole(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	req := factoryReq()
	req.Config.ReviewerInstructions = "short instructions"
	approval := FactoryApproval{
		Revision: 1, Plan: "the whole short plan\n", Spec: "the whole short spec\n",
		PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now,
	}
	item := FactoryItem{ID: "item-1", Approvals: []FactoryApproval{approval},
		Rounds: []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head"}}}
	effect := FactoryEffect{
		ID: "review-1", Kind: "review", Round: 1, ApprovalRevision: 1,
		ExpectedBase: "base", ExpectedHead: "head",
	}
	got := factoryOCRBackground(item, effect, approval)
	for _, want := range []string{
		"Approved plan:\nthe whole short plan\n",
		"Approved spec:\nthe whole short spec\n",
		"Reviewer instructions:\nshort instructions\n",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("background is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "(shortened)") {
		t.Fatalf("a short background was marked shortened:\n%s", got)
	}
}

// TestAWaitingRunSaysSo pins C1 on the item: a run starts saying it is waiting
// for the host slot, the journal write that follows records that it began, and
// a restart during the wait recovers as a restart during a run does.
func TestAWaitingRunSaysSo(t *testing.T) {
	store, item, controller, _ := factoryOCRRunFixture(t)
	key := factoryOCRTestKey("review-1")
	if _, err := controller.factoryOCRRunStart(item.ID, "review-1", key); err != nil {
		t.Fatalf("start: %v", err)
	}
	got := roundOCRRun(t, store, item.ID)
	if got == nil || got.State != factoryOCRStateRunning || got.ReasonCode != factoryOCRWaitingReason {
		t.Fatalf("started run = %+v, want running with reason %q", got, factoryOCRWaitingReason)
	}
	if err := controller.factoryOCRRunBegan(item.ID, "review-1", key); err != nil {
		t.Fatalf("began: %v", err)
	}
	got = roundOCRRun(t, store, item.ID)
	if got == nil || got.State != factoryOCRStateRunning || got.ReasonCode != "" {
		t.Fatalf("begun run = %+v, want running with no reason", got)
	}
	// A second began changes nothing and leaves the run running.
	before, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.factoryOCRRunBegan(item.ID, "review-1", key); err != nil {
		t.Fatalf("second began: %v", err)
	}
	after, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != before.Version {
		t.Fatalf("a second began wrote to the journal: %d -> %d", before.Version, after.Version)
	}

	// A restart during the wait recovers as a restart during a run does:
	// unavailable, interrupted, and never fabricated as clean.
	store2, item2, controller2, now2 := factoryOCRRunFixture(t)
	if _, err := controller2.factoryOCRRunStart(item2.ID, "review-1", key); err != nil {
		t.Fatalf("start waiting: %v", err)
	}
	recoveredWaiting := NewFactoryController(store2, factoryOCRRecoveryEffects{}, func() time.Time { return now2 })
	if err := recoveredWaiting.Recover(context.Background()); err != nil {
		t.Fatalf("recover waiting: %v", err)
	}
	waiting := roundOCRRun(t, store2, item2.ID)

	store3, item3, controller3, now3 := factoryOCRRunFixture(t)
	if _, err := controller3.factoryOCRRunStart(item3.ID, "review-1", key); err != nil {
		t.Fatalf("start running: %v", err)
	}
	if err := controller3.factoryOCRRunBegan(item3.ID, "review-1", key); err != nil {
		t.Fatalf("began running: %v", err)
	}
	recoveredRunning := NewFactoryController(store3, factoryOCRRecoveryEffects{}, func() time.Time { return now3 })
	if err := recoveredRunning.Recover(context.Background()); err != nil {
		t.Fatalf("recover running: %v", err)
	}
	running := roundOCRRun(t, store3, item3.ID)

	if waiting == nil || running == nil {
		t.Fatalf("recovered runs = %+v / %+v", waiting, running)
	}
	if waiting.State != factoryOCRStateUnavailable || waiting.ReasonCode != "interrupted" {
		t.Fatalf("recovered waiting run = %+v, want unavailable interrupted", waiting)
	}
	if waiting.State != running.State || waiting.ReasonCode != running.ReasonCode {
		t.Fatalf("waiting recovery = %+v, running recovery = %+v, want the same", waiting, running)
	}

	t.Run("the agent's progress that it began clears the waiting reason", func(t *testing.T) {
		root, base, head := ocrShadowRepo(t)
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		fx.defaultReviewScript(t)
		fx.tr.progressValues = map[string]json.RawMessage{
			"session/ocr_review": json.RawMessage(`{"ocr":"running"}`),
		}
		release := make(chan struct{})
		fx.tr.afterProgress = func(method string) {
			if method == "session/ocr_review" {
				<-release
			}
		}
		done := make(chan error, 1)
		go func() {
			_, err := fx.run(context.Background())
			done <- err
		}()
		deadline := time.Now().Add(2 * time.Second)
		for {
			item, err := fx.store.Get(fx.item.ID)
			if err != nil {
				close(release)
				t.Fatal(err)
			}
			run := item.Rounds[0].OCRRun
			if run != nil && run.State == factoryOCRStateRunning && run.ReasonCode == "" {
				break
			}
			if time.Now().After(deadline) {
				close(release)
				t.Fatalf("the run stayed waiting: %+v", run)
			}
			time.Sleep(5 * time.Millisecond)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("review: %v", err)
		}
	})
}

// TestALostStartingPointReadsTheWholeChange pins C2: when the previous review
// head is no longer in the branch's history, the item's whole own change is
// read instead of the run being marked unavailable. Only a failure to read the
// item's own base itself still records unavailable.
func TestALostStartingPointReadsTheWholeChange(t *testing.T) {
	ctx := context.Background()
	t.Run("a diverged previous head reads the whole own change", func(t *testing.T) {
		root, base, previous, head := ocrRangeDivergedRepo(t)
		round1 := ocrRangeRound(1, 1, base, previous)
		round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: previous, BaseSHA: base, InputsAccessible: true}
		round2 := ocrRangeRound(2, 1, base, head)
		fx := ocrRangeFixture(t, root, base, head,
			[]FactoryRound{round1, round2},
			ocrRangeReview(2, 1, base, head), nil)
		out, err := fx.run(ctx)
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if p := ocrRangeLastRequest(t, fx); p.Base != base || p.Head != head {
			t.Fatalf("ocr range = %s..%s, want the whole own change %s..%s", p.Base, p.Head, base, head)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateComplete || run.OCRBaseSHA != "" || run.OCRHeadSHA != "" {
			t.Fatalf("ocr run = %+v, want the whole own change read", run)
		}
	})

	t.Run("a failure to read own is still unavailable", func(t *testing.T) {
		root, _, head := ocrShadowRepo(t)
		missing := strings.Repeat("c", 40)
		round1 := ocrRangeRound(1, 1, missing, missing)
		round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: missing, BaseSHA: missing, InputsAccessible: true}
		round2 := ocrRangeRound(2, 1, missing, head)
		fx := ocrRangeFixture(t, root, missing, head,
			[]FactoryRound{round1, round2},
			ocrRangeReview(2, 1, missing, head), nil)
		if _, err := fx.run(ctx); err != nil {
			t.Fatalf("review: %v", err)
		}
		if n := fx.calls("session/ocr_review"); n != 0 {
			t.Fatalf("ocr invocations = %d, want 0 when own is unreadable", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateUnavailable || run.ReasonCode != "base_unavailable" {
			t.Fatalf("ocr run = %+v, want unavailable base_unavailable", run)
		}
	})
}

// TestACancelledAncestryCheckIsNotALostStartingPoint pins that a stop or
// shutdown during the ancestry check leaves the run to recovery instead of
// journaling a lost starting point.
func TestACancelledAncestryCheckIsNotALostStartingPoint(t *testing.T) {
	root, base, head := ocrShadowRepo(t)
	fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
	now := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
	current, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := fx.store.Update(fx.item.ID, "seed-repair", current.Version, json.RawMessage(`{"seed":"repair"}`), func(dst *FactoryItem) error {
		dst.Rounds = []FactoryRound{
			{Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: base,
				Review: &FactoryReport{Outcome: "complete", HeadSHA: base, BaseSHA: base}},
			{Number: 2, ApprovalRevision: 1, BaseSHA: base, HeadSHA: head},
		}
		dst.Effects[0].Round = 2
		dst.Effects[0].ExpectedBase = base
		dst.Effects[0].ExpectedHead = head
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	fx.fleet.git = &gitRunner{exec: func(string, []string, ...string) ([]byte, error) {
		cancel()
		return nil, errors.New("git interrupted")
	}}
	rt := fx.fleet.runtimes[fx.worker.AgentID]
	err = fx.workers.factoryOCRShadowPass(ctx, updated, updated.Effects[0], fx.worker, rt)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ancestry shadow pass = %v, want context.Canceled", err)
	}
	after, err := fx.store.Get(fx.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := after.Rounds[1].OCRRun; got != nil {
		t.Fatalf("a cancelled ancestry check journaled %+v, want nothing", got)
	}
}

// TestUnreadFilesWidenTheNextReview pins C4: files left unread for want of
// budget in the previous automated review make the next one read the whole own
// change, not only the repair.
func TestUnreadFilesWidenTheNextReview(t *testing.T) {
	root, shas := ocrRangeRepo(t, "base", "previous", "head")
	base, previous, head := shas[0], shas[1], shas[2]
	round1 := ocrRangeRound(1, 1, base, previous)
	round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: previous, BaseSHA: base, InputsAccessible: true}
	prior := factoryOCRTestKey("review-1")
	prior.BaseSHA = base
	prior.HeadSHA = previous
	prior.State = factoryOCRStatePartial
	prior.ReasonCode = "incomplete_coverage"
	prior.Coverage = &FactoryOCRCoverage{
		Selected: 2, Completed: 1, Failed: 1,
		CompletedPaths: []string{"previous.txt"},
		FailedItems:    []FactoryOCRFailedItem{{Path: "unread.go", Classification: "budget"}},
	}
	round1.OCRRun = &prior
	round2 := ocrRangeRound(2, 1, base, head)
	fx := ocrRangeFixture(t, root, base, head,
		[]FactoryRound{round1, round2},
		ocrRangeReview(2, 1, base, head), nil)
	out, err := fx.run(context.Background())
	if err != nil || out.Report == nil {
		t.Fatalf("review: %+v, %v", out, err)
	}
	if p := ocrRangeLastRequest(t, fx); p.Base != base || p.Head != head {
		t.Fatalf("ocr range = %s..%s, want the whole own change %s..%s", p.Base, p.Head, base, head)
	}
	run := fx.ocrRun(t)
	if run == nil || run.State != factoryOCRStateComplete || run.OCRBaseSHA != "" || run.OCRHeadSHA != "" {
		t.Fatalf("ocr run = %+v, want the whole own change read", run)
	}
}

// TestUnreadFilesSurviveAnUnavailableRound pins that an unavailable run after
// an unread review (no coverage recorded) does not lose the unread files: the
// next review still widens to the whole own change.
func TestUnreadFilesSurviveAnUnavailableRound(t *testing.T) {
	item := FactoryItem{Rounds: []FactoryRound{
		{ApprovalRevision: 1, OCRRun: &FactoryOCRRun{
			ApprovalRevision: 1,
			State:            factoryOCRStatePartial,
			Coverage: &FactoryOCRCoverage{
				Selected: 2, Completed: 1, Failed: 1,
				FailedItems: []FactoryOCRFailedItem{{Path: "unread.go", Classification: "budget"}},
			},
		}},
		{ApprovalRevision: 1, OCRRun: &FactoryOCRRun{
			ApprovalRevision: 1,
			State:            factoryOCRStateUnavailable,
			ReasonCode:       "interrupted",
		}},
	}}
	effect := FactoryEffect{ApprovalRevision: 1}
	got := factoryOCRUnread(item, effect)
	if len(got) != 1 || got[0] != "unread.go" {
		t.Fatalf("factoryOCRUnread = %v, want the unread file from the partial run", got)
	}
}

// TestACompleteReviewIsStillFollowedByTheRepairOnly pins that an unread-free
// complete review still narrows the next automated review to the repair.
func TestACompleteReviewIsStillFollowedByTheRepairOnly(t *testing.T) {
	root, shas := ocrRangeRepo(t, "base", "previous", "head")
	base, previous, head := shas[0], shas[1], shas[2]
	round1 := ocrRangeRound(1, 1, base, previous)
	round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: previous, BaseSHA: base, InputsAccessible: true}
	prior := factoryOCRTestComplete("review-1")
	prior.BaseSHA = base
	prior.HeadSHA = previous
	prior.Coverage = &FactoryOCRCoverage{Selected: 1, Completed: 1, CompletedPaths: []string{"previous.txt"}}
	round1.OCRRun = &prior
	round2 := ocrRangeRound(2, 1, base, head)
	fx := ocrRangeFixture(t, root, base, head,
		[]FactoryRound{round1, round2},
		ocrRangeReview(2, 1, base, head), nil)
	out, err := fx.run(context.Background())
	if err != nil || out.Report == nil {
		t.Fatalf("review: %+v, %v", out, err)
	}
	if p := ocrRangeLastRequest(t, fx); p.Base != previous || p.Head != head {
		t.Fatalf("ocr range = %s..%s, want the repair %s..%s", p.Base, p.Head, previous, head)
	}
	run := fx.ocrRun(t)
	if run == nil || run.State != factoryOCRStateComplete {
		t.Fatalf("ocr run = %+v", run)
	}
	if run.OCRBaseSHA != previous || run.OCRHeadSHA != head {
		t.Fatalf("ocr range = %s..%s, want the repair %s..%s", run.OCRBaseSHA, run.OCRHeadSHA, previous, head)
	}
}

// TestAnUnreadReviewIsNotRepeatedOnTheSameHead pins that widening after an
// unread review is recorded once per head: a second review effect on the same
// head adopts the widened record instead of launching a second paid run.
func TestAnUnreadReviewIsNotRepeatedOnTheSameHead(t *testing.T) {
	root, shas := ocrRangeRepo(t, "base", "previous", "head")
	base, previous, head := shas[0], shas[1], shas[2]
	round1 := ocrRangeRound(1, 1, base, head)
	round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: head, BaseSHA: base, InputsAccessible: true}
	prior := factoryOCRTestKey("review-0")
	prior.BaseSHA = base
	prior.HeadSHA = head
	prior.OCRBaseSHA = previous
	prior.OCRHeadSHA = head
	prior.State = factoryOCRStatePartial
	prior.Coverage = &FactoryOCRCoverage{
		Selected: 2, Completed: 1, Failed: 1,
		CompletedPaths: []string{"a.go"},
		FailedItems:    []FactoryOCRFailedItem{{Path: "unread.go", Classification: "budget"}},
	}
	round1.OCRRun = &prior
	fx := ocrRangeFixture(t, root, base, head,
		[]FactoryRound{round1},
		ocrRangeReview(1, 1, base, head), nil)
	fx.tr.results["session/ocr_review"] = json.RawMessage(`{"state":"partial","runId":"run-2","engineVersion":"0.1.0","provider":"local","model":"qwen3-coder","coverage":{"selected":1,"completed":0,"failed":1,"failedItems":[{"path":"unread.go","classification":"budget","reason":"token budget reached"}]},"findings":[]}`)
	out, err := fx.run(context.Background())
	if err != nil || out.Report == nil {
		t.Fatalf("review: %+v, %v", out, err)
	}
	if p := ocrRangeLastRequest(t, fx); p.Base != base || p.Head != head {
		t.Fatalf("ocr range = %s..%s, want the whole own change %s..%s", p.Base, p.Head, base, head)
	}
	if n := fx.calls("session/ocr_review"); n != 1 {
		t.Fatalf("ocr invocations = %d, want 1", n)
	}
	current := fx.latest(t)
	w := fx.worker
	updated, err := fx.store.Update(fx.item.ID, "seed-review-2", current.Version, json.RawMessage(`{"seed":"review-2"}`), func(dst *FactoryItem) error {
		dst.Effects[0].Status = "completed"
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "review-2", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
			Round: 1, ApprovalRevision: 1, ExpectedBase: base, ExpectedHead: head, Worker: &w,
		})
		return nil
	}, time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	rt := fx.fleet.runtimes[fx.worker.AgentID]
	if err := fx.workers.factoryOCRShadowPass(context.Background(), updated, updated.Effects[len(updated.Effects)-1], fx.worker, rt); err != nil {
		t.Fatalf("second shadow pass: %v", err)
	}
	if n := fx.calls("session/ocr_review"); n != 1 {
		t.Fatalf("ocr invocations = %d, want 1: the same head reuses the widened record", n)
	}
}

// TestFactoryOCRRunsAcrossARouteChange proves the automated review starts,
// finishes and is set aside when only a route moved since its round or its
// review was made, and is refused when the approved plan changed.
func TestFactoryOCRRunsAcrossARouteChange(t *testing.T) {
	for _, tc := range []struct {
		name          string
		round, effect uint64
		routeOnly     bool
		refused       bool
	}{
		{name: "the route moved before the review", round: 1, effect: 2, routeOnly: true},
		{name: "the route moved during the review", round: 1, effect: 1, routeOnly: true},
		{name: "the plan changed before the review", round: 1, effect: 2, refused: true},
		{name: "the plan changed during the review", round: 1, effect: 1, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := func() *FactoryItem {
				i := setRouteItem("reviewing")
				next := i.Approvals[0]
				next.Revision, next.RouteOnly = 2, tc.routeOnly
				next.Config.ReviewerRouting = json.RawMessage(setRouteNewReviewer)
				if !tc.routeOnly {
					next.Plan = "another plan"
				}
				i.Approvals = append(i.Approvals, next)
				i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: tc.round, BaseSHA: "base", HeadSHA: "head"}}
				i.Effects = []FactoryEffect{{
					ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
					Round: 1, ApprovalRevision: tc.effect, ExpectedBase: "base", ExpectedHead: "head",
				}}
				return &i
			}
			start, complete := factoryOCRTestKey("review-1"), factoryOCRTestComplete("review-1")
			start.ApprovalRevision, complete.ApprovalRevision = tc.effect, tc.effect
			start.State = factoryOCRStateRunning
			aside := start
			aside.State, aside.ReasonCode = factoryOCRStateUnavailable, "interrupted"

			ran := item()
			check := func(step string, err error) {
				t.Helper()
				if tc.refused != errors.Is(err, ErrFactoryConflict) || (!tc.refused && err != nil) {
					t.Fatalf("%s = %v, want refused %v", step, err, tc.refused)
				}
			}
			check("start", factoryOCRStartGuard(ran, "review-1", start))
			if tc.refused {
				ran.Rounds[0].OCRRun = &start
			}
			check("finish", factoryOCRFinishGuard(ran, "review-1", complete))
			check("set aside", factoryOCRSetAsideGuard(item(), "review-1", aside))
		})
	}
}
