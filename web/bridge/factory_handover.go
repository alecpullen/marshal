package bridge

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
)

// Factory provider lists, L8: when an agent runs out and a new implementer takes
// its round, the first worker's commits and uncommitted changes are carried
// into the new worker's checkout before its first turn.

// factoryHandoverRef names the ref a worker's unfinished work is kept under in
// its own checkout while a new worker takes it.
func factoryHandoverRef(itemID, effectID string) string {
	return "refs/marshal/factory-handover/" + itemID + "/" + effectID
}

// factoryHandoverFrom is the implementer whose unfinished work a new
// implementer takes: the item's newest one, when it is parked, it is not the
// worker effectID starts, and either a pool started it on an agent or its route
// was changed while its round was unfinished. nil otherwise.
func factoryHandoverFrom(i FactoryItem, effectID string) *FactoryWorker {
	// The worker effectID starts is itself recorded once it has spawned, so the
	// newest implementer other than it is the one whose work it takes.
	for n := len(i.Workers) - 1; n >= 0; n-- {
		w := i.Workers[n]
		if w.Role != "implementer" || w.SpawnEffectID == effectID || factoryWorkerRetired(i, w.AgentID) {
			continue
		}
		if !w.Parked {
			return nil
		}
		if _, onAgent := factoryWorkerSeat(i, &w); !onAgent && !factoryMovedMidRound(i, w) {
			return nil
		}
		return &w
	}
	return nil
}

// factoryMovedMidRound reports whether w's last turn ended without finishing its
// round, and the latest approval names another implementer route than the one w
// was started under. A worker whose round was published has nothing to hand on.
func factoryMovedMidRound(i FactoryItem, w FactoryWorker) bool {
	if len(i.Approvals) == 0 || w.ApprovalRevision == 0 {
		return false
	}
	started, ok := factoryApprovalConfigForRevision(i, w.ApprovalRevision)
	if !ok || bytes.Equal(started.ImplementerRouting, i.Approvals[len(i.Approvals)-1].Config.ImplementerRouting) {
		return false
	}
	for n := len(i.Effects) - 1; n >= 0; n-- {
		e := i.Effects[n]
		if e.Kind == "implement" && e.Worker != nil && e.Worker.AgentID == w.AgentID {
			return e.Status == "completed" && e.Outcome != nil && e.Outcome.Error != ""
		}
	}
	return false
}

// parkedCheckout is ownedCheckout for a worker that is parked: its checkout is
// the item's and still holds the unfinished work a new worker takes over.
func (g *factoryGit) parkedCheckout(item FactoryItem, worker FactoryWorker) (Agent, error) {
	if !factoryGitBranchOwned(item) {
		return Agent{}, fmt.Errorf("factory: unsafe item ID or branch")
	}
	a, ok := g.fleet.ws.Agent(worker.AgentID)
	if !ok || a.FactoryItemID != item.ID || a.FactoryRole != worker.Role || a.FactorySpawnEffectID != worker.SpawnEffectID || a.SessionID != worker.SessionID || a.SourceKind != "git" || a.SourceRef != item.RepoID {
		return Agent{}, fmt.Errorf("factory: checkout ownership mismatch")
	}
	return a, nil
}

// carryUnfinishedWork puts the commits and uncommitted changes of from's
// checkout into to's, leaving the uncommitted ones uncommitted. It reports
// whether anything was carried. from's branch, index and files are left as
// they were. It refuses, changing nothing in to's checkout, when from's head
// does not descend from to's head.
func (g *factoryGit) carryUnfinishedWork(ctx context.Context, item FactoryItem, from, to FactoryWorker, effectID string) (bool, error) {
	if !factorySafeID.MatchString(item.ID) || !factorySafeID.MatchString(effectID) {
		return false, fmt.Errorf("factory: unsafe item or effect ID for a handover")
	}
	src, err := g.parkedCheckout(item, from)
	if err != nil {
		return false, err
	}
	dst, err := g.ownedCheckout(item, to)
	if err != nil {
		return false, err
	}
	fromDir, toDir := src.Project, dst.Project
	ref := factoryHandoverRef(item.ID, effectID)
	toHead, err := g.git(ctx, toDir, "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	head, err := g.git(ctx, fromDir, "rev-parse", "HEAD")
	if err != nil {
		return false, err
	}
	if _, err := g.git(ctx, fromDir, "merge-base", "--is-ancestor", toHead, head); err != nil {
		if isGitExit(err, 1) {
			return false, fmt.Errorf("factory: the first worker's head %s does not descend from the new worker's head %s", head, toHead)
		}
		return false, fmt.Errorf("factory: checking the first worker's head: %w", err)
	}
	status, err := g.git(ctx, fromDir, "-c", "core.quotePath=false", "status", "--porcelain", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return false, err
	}
	if head == toHead && status == "" {
		return false, nil
	}
	// The unfinished work is snapshotted on the first worker's head, under a
	// ref of its own. The index is restored and the ref removed on every path.
	// Cleanup runs on a bounded context detached from the caller's cancellation
	// (factoryGitAbortCtx), so a cancelled spawn still restores the parked
	// worker's index and ref, and a wedged git cannot hold the spawn forever.
	// landed is the new checkout's branch moved onto the snapshot; settled is
	// it standing on the first worker's head with the work carried. A branch
	// that landed and never settled is put back on its own head.
	staged, kept, landed, settled := false, false, false, false
	defer func() {
		cctx, cancel := factoryGitAbortCtx(ctx)
		defer cancel()
		if landed && !settled {
			if _, rerr := g.git(cctx, toDir, "reset", "--hard", toHead); rerr != nil {
				slog.Default().Warn("webbridge: a handover could not put the new worker's branch back after a failed carry", "item", item.ID, "head", toHead, "err", rerr)
			}
		}
		if staged {
			if _, rerr := g.git(cctx, fromDir, "reset", "--quiet", "HEAD"); rerr != nil {
				slog.Default().Warn("webbridge: a handover could not restore the first worker's index", "item", item.ID, "err", rerr)
			}
		}
		if kept {
			if _, rerr := g.git(cctx, fromDir, "update-ref", "-d", ref); rerr != nil {
				slog.Default().Warn("webbridge: a handover could not remove its ref", "item", item.ID, "ref", ref, "err", rerr)
			}
		}
	}()
	if _, err := g.git(ctx, fromDir, "add", "-A"); err != nil {
		return false, err
	}
	staged = true
	tree, err := g.git(ctx, fromDir, "write-tree")
	if err != nil {
		return false, err
	}
	message := "Factory handover of the first worker's unfinished work for " + item.ID + " (" + effectID + ")"
	snap, err := g.git(ctx, fromDir, factoryGitArgs("commit-tree", tree, "-p", head, "-m", message)...)
	if err != nil {
		return false, err
	}
	if _, err := g.git(ctx, fromDir, "update-ref", ref, snap); err != nil {
		return false, err
	}
	kept = true
	if _, err := g.git(ctx, fromDir, "reset", "--quiet", "HEAD"); err != nil {
		return false, err
	}
	staged = false
	// The new worker's checkout takes the snapshot, then stands on the first
	// worker's commits with the rest left uncommitted.
	if _, err := g.git(ctx, toDir, "fetch", "--no-tags", fromDir, ref); err != nil {
		return false, err
	}
	if _, err := g.git(ctx, toDir, "reset", "--hard", snap); err != nil {
		return false, err
	}
	landed = true
	if _, err := g.git(ctx, toDir, "reset", "--quiet", head); err != nil {
		return false, err
	}
	settled = true
	// The carry is recorded in the new checkout, under the spawn effect that
	// started the worker, so the worker's first turn knows it was told of the
	// unfinished work and a turn after a failed carry is not.
	if _, err := g.git(ctx, toDir, "config", "--local", factoryCarriedConfigKey, effectID); err != nil {
		return true, fmt.Errorf("factory: recording the carried work: %w", err)
	}
	return true, nil
}

// factoryCarriedConfigKey is the git config key a new worker's checkout records
// a carry under: the spawn effect of the worker the carry was made for.
const factoryCarriedConfigKey = "marshal.factory-carried"

// handOverUnfinishedWork gives a new implementer the unfinished work of the
// worker it replaces, when factoryHandoverFrom names one. A failure is logged
// and never fails the spawn: the new worker then starts from the last published
// commit (L8).
func (f *Fleet) handOverUnfinishedWork(ctx context.Context, item FactoryItem, to FactoryWorker) {
	from := factoryHandoverFrom(item, to.SpawnEffectID)
	if from == nil {
		return
	}
	carried, err := newFactoryGit(f).carryUnfinishedWork(ctx, item, *from, to, to.SpawnEffectID)
	switch {
	case err != nil && carried:
		slog.Default().Warn("webbridge: a new worker took the first worker's unfinished work, but the carry could not be recorded; its first turn is not told of it",
			"item", item.ID, "from", from.AgentID, "to", to.AgentID, "reason", err)
	case err != nil:
		slog.Default().Warn("webbridge: a new worker could not take the first worker's unfinished work; it starts from the last published commit",
			"item", item.ID, "from", from.AgentID, "to", to.AgentID, "reason", err)
	case carried:
		slog.Default().Info("webbridge: a new worker took the first worker's unfinished work", "item", item.ID, "from", from.AgentID, "to", to.AgentID)
	}
}

// factoryHandedOverSection tells a new implementer what the worker it replaces
// left in its checkout.
const factoryHandedOverSection = "Another worker began this round and did not finish it. Its unfinished commits and changes are in your checkout: read them with git log and git status, keep what is right, and carry on from there.\n"

// factoryFirstImplementTurn reports whether worker has completed no implement
// turn yet: the turn being prepared for it is then the first one it is given.
func factoryFirstImplementTurn(item FactoryItem, worker FactoryWorker) bool {
	for _, e := range item.Effects {
		if e.Kind == "implement" && e.Status == "completed" && e.Worker != nil && e.Worker.SpawnEffectID == worker.SpawnEffectID {
			return false
		}
	}
	return true
}

// handedOverPrompt is the handover sentence an implement turn is given, or ""
// when the turn's worker was not handed unfinished work. The sentence is given
// only when a carry into the worker's checkout was recorded, and only to its
// first implement turn: a carry that was refused or moved nothing records none,
// and a later turn of the same worker is not told again.
func (g *factoryGit) handedOverPrompt(ctx context.Context, item FactoryItem, worker FactoryWorker) string {
	if !factoryFirstImplementTurn(item, worker) {
		return ""
	}
	dst, err := g.ownedCheckout(item, worker)
	if err != nil {
		return ""
	}
	got, err := g.git(ctx, dst.Project, "config", "--local", "--get", factoryCarriedConfigKey)
	if err != nil || got != worker.SpawnEffectID {
		return ""
	}
	return factoryHandedOverSection
}
