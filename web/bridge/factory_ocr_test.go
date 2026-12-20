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

	"marshal/web/bridge/contract"
)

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
}
