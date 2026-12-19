package bridge

import (
	"context"
	"testing"
	"time"
)

// recordingFactoryHost is the host seam for a test: every operation records its
// name and answers plain data, so a test can prove the factory reached the host
// for the work it is supposed to do and never touched a fleet directly.
type recordingFactoryHost struct {
	calls []string

	seedHead, seedTree       string
	restackHead, restackTree string
	mergeHead, mergeTree     string
	produced                 factoryHostResult
	reviewCarried            bool
}

func (h *recordingFactoryHost) record(name string) { h.calls = append(h.calls, name) }

func (h *recordingFactoryHost) Spawn(_ context.Context, _ FactoryItem, role, effectID string) (FactoryWorker, error) {
	h.record("Spawn")
	return FactoryWorker{AgentID: "agent-spawn", SessionID: "session-spawn", Role: role, SpawnEffectID: effectID, Host: factoryHostLocal}, nil
}

func (h *recordingFactoryHost) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	h.record("Observe")
	return FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}, nil
}

func (h *recordingFactoryHost) ObserveWorkers(context.Context, FactoryItem) (FactoryObservation, error) {
	h.record("ObserveWorkers")
	return FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}, nil
}

func (h *recordingFactoryHost) ExecuteTurn(_ context.Context, _ FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	h.record("ExecuteTurn")
	return FactoryOutcome{EffectID: effect.ID, Confirmed: true, Report: &FactoryReport{OperationID: effect.ID, Outcome: "complete"}}, nil
}

func (h *recordingFactoryHost) ContinueTurn(_ context.Context, _ FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	h.record("ContinueTurn")
	return FactoryOutcome{EffectID: effect.ID, Confirmed: true, Report: &FactoryReport{OperationID: effect.ID, Outcome: "complete"}}, nil
}

func (h *recordingFactoryHost) CollectTurn(_ context.Context, _ FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	h.record("CollectTurn")
	return FactoryOutcome{EffectID: effect.ID, Confirmed: true, Report: &FactoryReport{OperationID: effect.ID, Outcome: "complete"}}, nil
}

func (h *recordingFactoryHost) ObserveChildren(_ context.Context, _ FactoryItem, delegated FactoryDelegatedTurn) (FactoryChildSession, error) {
	h.record("ObserveChildren")
	return FactoryChildSession{SessionID: delegated.SessionID, Known: true}, nil
}

func (h *recordingFactoryHost) CancelChildren(context.Context, FactoryItem) error {
	h.record("CancelChildren")
	return nil
}

func (h *recordingFactoryHost) ContinuationEvidence(context.Context, FactoryItem, FactoryEffect) (factoryContinuationEvidence, error) {
	h.record("ContinuationEvidence")
	return factoryContinuationEvidence{}, nil
}

func (h *recordingFactoryHost) Park(context.Context, FactoryItem, FactoryWorker) error {
	h.record("Park")
	return nil
}

func (h *recordingFactoryHost) Resume(context.Context, FactoryItem, FactoryWorker) error {
	h.record("Resume")
	return nil
}

func (h *recordingFactoryHost) ResumeFresh(_ context.Context, _ FactoryItem, worker FactoryWorker) (FactoryWorker, error) {
	h.record("ResumeFresh")
	if worker.Host == "" {
		worker.Host = factoryHostLocal
	}
	return worker, nil
}

func (h *recordingFactoryHost) Stop(context.Context, FactoryItem) ([]string, error) {
	h.record("Stop")
	return []string{"stopped"}, nil
}

func (h *recordingFactoryHost) LiveWorkerRuntimes(context.Context, FactoryItem) ([]string, error) {
	h.record("LiveWorkerRuntimes")
	return []string{"live"}, nil
}

func (h *recordingFactoryHost) Cancel(context.Context, FactoryItem) error {
	h.record("Cancel")
	return nil
}

func (h *recordingFactoryHost) SettleLost(context.Context, FactoryItem, FactoryWorker) error {
	h.record("SettleLost")
	return nil
}

func (h *recordingFactoryHost) Reattach(context.Context, FactoryItem, FactoryWorker) error {
	h.record("Reattach")
	return nil
}

func (h *recordingFactoryHost) WorkerLive(context.Context, FactoryItem, FactoryWorker) bool {
	h.record("WorkerLive")
	return true
}

func (h *recordingFactoryHost) Seed(context.Context, FactoryItem, FactoryWorker) (string, string, error) {
	h.record("Seed")
	head, tree := h.seedHead, h.seedTree
	if head == "" {
		head = "seed-head"
	}
	if tree == "" {
		tree = "seed-tree"
	}
	return head, tree, nil
}

func (h *recordingFactoryHost) CommitSession(context.Context, FactoryItem, FactoryWorker, string) error {
	h.record("CommitSession")
	return nil
}

func (h *recordingFactoryHost) CheckoutState(context.Context, FactoryItem, FactoryWorker) (factoryCheckoutState, error) {
	h.record("CheckoutState")
	return factoryCheckoutState{Head: "head", Tree: "tree", Branch: "branch"}, nil
}

func (h *recordingFactoryHost) PrePush(context.Context, FactoryItem, FactoryEffect, FactoryWorker, string, string, string) (factoryPrePushRun, error) {
	h.record("PrePush")
	return factoryPrePushRun{}, nil
}

func (h *recordingFactoryHost) Restack(context.Context, FactoryItem, FactoryWorker, string, string) (string, string, []string, error) {
	h.record("Restack")
	head, tree := h.restackHead, h.restackTree
	if head == "" {
		head = "restack-head"
	}
	if tree == "" {
		tree = "restack-tree"
	}
	return head, tree, nil, nil
}

func (h *recordingFactoryHost) ReviewCarried(context.Context, FactoryItem, FactoryWorker, string, string, string, string) (bool, error) {
	h.record("ReviewCarried")
	return h.reviewCarried, nil
}

func (h *recordingFactoryHost) MergeTarget(context.Context, FactoryItem, FactoryWorker, string, string) (string, string, []string, error) {
	h.record("MergeTarget")
	head, tree := h.mergeHead, h.mergeTree
	if head == "" {
		head = "merged-head"
	}
	if tree == "" {
		tree = "merged-tree"
	}
	return head, tree, nil, nil
}

func (h *recordingFactoryHost) UndoTargetMerge(context.Context, FactoryItem, FactoryWorker, string) error {
	h.record("UndoTargetMerge")
	return nil
}

func (h *recordingFactoryHost) ProduceResult(context.Context, FactoryItem, FactoryWorker, string) (factoryHostResult, error) {
	h.record("ProduceResult")
	if h.produced == (factoryHostResult{}) {
		return factoryHostResult{HeadSHA: "produced-head", TreeSHA: "produced-tree"}, nil
	}
	return h.produced, nil
}

func (h *recordingFactoryHost) MirrorTips(context.Context, FactoryItem) (factoryMirrorTips, error) {
	h.record("MirrorTips")
	return factoryMirrorTips{Refs: map[string]string{}}, nil
}

func (h *recordingFactoryHost) ReceiveBundle(context.Context, FactoryItem, factoryBundleResult) error {
	h.record("ReceiveBundle")
	return nil
}

func (h *recordingFactoryHost) Release(context.Context, FactoryItem, FactoryWorker) error {
	h.record("Release")
	return nil
}

func (h *recordingFactoryHost) Capacity(context.Context, FactoryItem) (FactoryHostCapacity, error) {
	h.record("Capacity")
	return FactoryHostCapacity{
		SlotLimit: 4, FreeSlots: 4, DiskKnown: true, FreeDisk: 100 << 30,
		Projects: []string{"/p"}, ObservedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC),
	}, nil
}

func assertHostCalls(t *testing.T, host *recordingFactoryHost, want ...string) {
	t.Helper()
	got := host.calls
	if len(got) != len(want) {
		t.Fatalf("host calls = %v, want %v", got, want)
	}
	for n := range want {
		if got[n] != want[n] {
			t.Fatalf("host calls = %v, want %v", got, want)
		}
	}
}

// TestEveryEffectDrivesTheFactoryHost runs every effect kind through a
// recording factoryHost installed as the local host. Worker and checkout work
// must arrive at the host, and home-only work (stack, create_pr, set_ready,
// set_draft) must not invent a host call of its own (design H2 decision 5).
func TestEveryEffectDrivesTheFactoryHost(t *testing.T) {
	worker := FactoryWorker{AgentID: "worker-1", SessionID: "session-1", Role: "implementer", SpawnEffectID: "spawn-1", Host: factoryHostLocal}
	reviewer := FactoryWorker{AgentID: "worker-2", SessionID: "session-2", Role: "reviewer", SpawnEffectID: "spawn-2", Host: factoryHostLocal}
	item := func() FactoryItem {
		return FactoryItem{
			ID:      "item-1",
			Title:   "the item",
			Branch:  "marshal/factory/item-1",
			BaseSHA: "base",
			Workers: []FactoryWorker{worker},
			Approvals: []FactoryApproval{{
				Revision: 1,
				Plan:     "plan\n",
				Spec:     "spec\n",
				Config:   FactoryConfig{RepoID: "repo", Native: true, TargetBranch: "main"},
			}},
		}
	}
	newEffects := func(t *testing.T, host *recordingFactoryHost, forge *racingFactoryForge) *factoryEffects {
		t.Helper()
		fx := &factoryEffects{
			fleet: &Fleet{},
			hosts: map[string]factoryHost{factoryHostLocal: host},
			previewSource: func(context.Context, Repo, PreviewFilter) (*PreviewReport, error) {
				return nil, nil
			},
			publishResult: func(_ context.Context, _ FactoryItem, _ FactoryWorker, head, tree, _ string, _ bool) (string, string, error) {
				return head, tree, nil
			},
		}
		if forge != nil {
			fx.openForge = openForgeWith(forge, forge)
		}
		return fx
	}

	t.Run("spawn", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := FactoryItem{ID: "item-1"}
		if _, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "spawn-1", Kind: "spawn", WorkerRole: "implementer"}); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host, "Spawn")
	})

	t.Run("seed", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		out, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "seed-1", Kind: "seed", WorkerRole: "implementer", Worker: &worker})
		if err != nil {
			t.Fatal(err)
		}
		if out.HeadSHA != "seed-head" || out.TreeSHA != "seed-tree" {
			t.Fatalf("seed outcome = %+v", out)
		}
		assertHostCalls(t, host, "Seed")
	})

	t.Run("publish", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		it.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "old"}}
		e := FactoryEffect{ID: "publish-1", Kind: "publish", WorkerRole: "implementer", Worker: &worker, Round: 1, ExpectedBase: "base"}
		out, err := fx.Execute(context.Background(), it, e)
		if err != nil {
			t.Fatal(err)
		}
		if out.HeadSHA != "produced-head" || out.TreeSHA != "produced-tree" {
			t.Fatalf("publish outcome = %+v", out)
		}
		assertHostCalls(t, host, "CommitSession", "PrePush", "ProduceResult")
	})

	t.Run("create_pr", func(t *testing.T) {
		host := &recordingFactoryHost{}
		pr := FactoryPR{Number: 1, NodeID: "node", HeadRef: "marshal/factory/item-1", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}
		forge := newRacingFactoryForge(pr)
		fx := newEffects(t, host, forge)
		it := item()
		out, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "pr-1", Kind: "create_pr"})
		if err != nil {
			t.Fatal(err)
		}
		if out.PR == nil || out.PR.Number != 1 {
			t.Fatalf("create_pr outcome = %+v", out)
		}
		assertHostCalls(t, host)
	})

	t.Run("stack", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		it.Stack = &FactoryStack{Kind: factoryStackNeed, State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: "need-1", HeadSHA: "need-head"}}}
		out, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "stack-1", Kind: "stack"})
		if err != nil {
			t.Fatal(err)
		}
		if out.BaseSHA != "need-head" {
			t.Fatalf("stack outcome = %+v", out)
		}
		assertHostCalls(t, host)
	})

	t.Run("restack", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		it.Stack = &FactoryStack{Kind: factoryStackNeed, State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: "need-1", HeadSHA: "new-base"}}}
		it.Rounds = []FactoryRound{{Number: 1, BaseSHA: "old-base", Review: &FactoryReport{OperationID: "review-1", Outcome: "complete"}}}
		e := FactoryEffect{ID: "restack-1", Kind: "restack", WorkerRole: "implementer", Worker: &worker, ExpectedBase: "old-base", ExpectedHead: "old-head"}
		out, err := fx.Execute(context.Background(), it, e)
		if err != nil {
			t.Fatal(err)
		}
		if out.BaseSHA != "new-base" || out.HeadSHA != "produced-head" {
			t.Fatalf("restack outcome = %+v", out)
		}
		assertHostCalls(t, host, "Restack", "ProduceResult", "ReviewCarried")
	})

	t.Run("update", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		it.Rounds = []FactoryRound{{Number: 1, BaseSHA: "old-base", Review: &FactoryReport{OperationID: "review-1", Outcome: "complete"}}}
		e := FactoryEffect{ID: "update-1", Kind: "update", WorkerRole: "implementer", Worker: &worker, ExpectedHead: "old-head", ExpectedBase: "target-head"}
		out, err := fx.Execute(context.Background(), it, e)
		if err != nil {
			t.Fatal(err)
		}
		if out.BaseSHA != "target-head" || out.HeadSHA != "produced-head" {
			t.Fatalf("update outcome = %+v", out)
		}
		assertHostCalls(t, host, "MergeTarget", "PrePush", "ProduceResult", "ReviewCarried")
	})

	t.Run("implement", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		out, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "implement-1", Kind: "implement", WorkerRole: "implementer", Worker: &worker})
		if err != nil {
			t.Fatal(err)
		}
		if !out.Confirmed || out.Report == nil || out.Report.OperationID != "implement-1" {
			t.Fatalf("implement outcome = %+v", out)
		}
		assertHostCalls(t, host, "ExecuteTurn")
	})

	t.Run("review", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		it.Workers = []FactoryWorker{reviewer}
		out, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "review-1", Kind: "review", WorkerRole: "reviewer", Worker: &reviewer})
		if err != nil {
			t.Fatal(err)
		}
		if !out.Confirmed || out.Report == nil {
			t.Fatalf("review outcome = %+v", out)
		}
		assertHostCalls(t, host, "ExecuteTurn")
	})

	t.Run("retire", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		if _, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "retire-1", Kind: factoryRetireKind, WorkerRole: "implementer", Worker: &worker}); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host, "Release")
	})

	t.Run("park", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		if _, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "park-1", Kind: "park", WorkerRole: "implementer", Worker: &worker}); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host, "Park")
	})

	t.Run("resume", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		if _, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "resume-1", Kind: "resume", WorkerRole: "implementer", Worker: &worker}); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host, "Resume")
	})

	t.Run("fresh resume", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(t, host, nil)
		it := item()
		it.Effects = []FactoryEffect{
			{ID: "attest-1", Kind: "implement", Status: "completed", Outcome: &FactoryOutcome{EffectID: "attest-1", Error: "operator attested previous worker stopped: a1"}},
			{ID: "resume-2", Kind: "resume"},
		}
		it.History = []FactoryEvent{{Kind: "operator_attestation", EffectID: "attest-1"}}
		out, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "resume-2", Kind: "resume", WorkerRole: "implementer", Worker: &worker})
		if err != nil {
			t.Fatal(err)
		}
		if out.Worker == nil {
			t.Fatalf("fresh resume outcome = %+v, want a worker", out)
		}
		assertHostCalls(t, host, "ResumeFresh")
	})

	t.Run("set_ready", func(t *testing.T) {
		host := &recordingFactoryHost{}
		it := narratedItem("the issue")
		forge := newRacingFactoryForge(it.PRs[0])
		fx := newEffects(t, host, forge)
		out, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "ready-1", Kind: "set_ready", ExpectedHead: "old", ExpectedBase: "base"})
		if err != nil || !out.Confirmed {
			t.Fatalf("set_ready: %+v %v", out, err)
		}
		assertHostCalls(t, host)
	})

	t.Run("set_draft", func(t *testing.T) {
		host := &recordingFactoryHost{}
		it := narratedItem("the issue")
		it.PRs[0].Draft = false
		forge := newRacingFactoryForge(it.PRs[0])
		fx := newEffects(t, host, forge)
		if _, err := fx.Execute(context.Background(), it, FactoryEffect{ID: "draft-1", Kind: "set_draft"}); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host)
	})
}

// TestFactoryHostControlsGoThroughTheSeam covers the non-effect entry points
// the controller uses: observation, turn cancellation and the worker stop.
func TestFactoryHostControlsGoThroughTheSeam(t *testing.T) {
	newEffects := func(host *recordingFactoryHost) *factoryEffects {
		pr := FactoryPR{Number: 1, NodeID: "node", HeadRef: "marshal/factory/item-1", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}
		forge := newRacingFactoryForge(pr)
		return &factoryEffects{
			fleet:     &Fleet{},
			hosts:     map[string]factoryHost{factoryHostLocal: host},
			openForge: openForgeWith(forge, forge),
		}
	}

	t.Run("observe", func(t *testing.T) {
		host := &recordingFactoryHost{}
		if _, err := newEffects(host).Observe(context.Background(), FactoryItem{ID: "item-1"}); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host, "Observe")
	})

	t.Run("observe workers", func(t *testing.T) {
		host := &recordingFactoryHost{}
		if _, err := newEffects(host).ObserveWorkers(context.Background(), FactoryItem{ID: "item-1"}); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host, "ObserveWorkers")
	})

	t.Run("cancel", func(t *testing.T) {
		host := &recordingFactoryHost{}
		if err := newEffects(host).Cancel(context.Background(), FactoryItem{ID: "item-1"}); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host, "Cancel")
	})

	t.Run("stop worker", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(host)
		if _, err := fx.LiveWorkerRuntimes(context.Background(), FactoryItem{ID: "item-1"}); err != nil {
			t.Fatal(err)
		}
		if _, err := fx.StopWorkerRuntimes(context.Background(), FactoryItem{ID: "item-1"}); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host, "LiveWorkerRuntimes", "Stop")
	})

	t.Run("delegated continuation seam", func(t *testing.T) {
		host := &recordingFactoryHost{}
		fx := newEffects(host)
		worker := FactoryWorker{AgentID: "worker-1", SessionID: "session-1", Role: "implementer", SpawnEffectID: "spawn-1", Host: factoryHostLocal}
		it := FactoryItem{ID: "item-1", Workers: []FactoryWorker{worker}}
		delegated := FactoryDelegatedTurn{EffectID: "implement-1", WorkerID: worker.AgentID, SessionID: worker.SessionID}
		effect := FactoryEffect{ID: "implement-1", Kind: "implement", WorkerRole: "implementer", Worker: &worker, Delegated: &delegated}
		if _, err := fx.Continue(context.Background(), it, effect); err != nil {
			t.Fatal(err)
		}
		if _, err := fx.ObserveChildren(context.Background(), it, delegated); err != nil {
			t.Fatal(err)
		}
		if err := fx.CancelChildren(context.Background(), it); err != nil {
			t.Fatal(err)
		}
		if _, err := fx.ContinuationEvidence(context.Background(), it, effect); err != nil {
			t.Fatal(err)
		}
		assertHostCalls(t, host, "ContinueTurn", "ObserveChildren", "CancelChildren", "ContinuationEvidence")
	})
}
