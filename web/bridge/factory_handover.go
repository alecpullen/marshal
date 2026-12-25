package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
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
// worker effectID starts, and a pool started it on an agent. nil otherwise.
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
		if _, onAgent := factoryWorkerSeat(i, &w); !onAgent {
			return nil
		}
		return &w
	}
	return nil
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
		return false, fmt.Errorf("factory: the first worker's head %s does not descend from the new worker's head %s", head, toHead)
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
	staged, kept := false, false
	defer func() {
		if staged {
			if _, rerr := g.git(ctx, fromDir, "reset", "--quiet", "HEAD"); rerr != nil {
				slog.Default().Warn("webbridge: a handover could not restore the first worker's index", "item", item.ID, "err", rerr)
			}
		}
		if kept {
			if _, rerr := g.git(ctx, fromDir, "update-ref", "-d", ref); rerr != nil {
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
	if _, err := g.git(ctx, toDir, "reset", "--quiet", head); err != nil {
		return false, err
	}
	return true, nil
}

// handOverUnfinishedWork gives a new implementer the unfinished work of the
// worker an agent's limit parked, when the pool started that worker on an
// agent. A failure is logged and never fails the spawn: the new worker then
// starts from the last published commit (L8).
func (f *Fleet) handOverUnfinishedWork(ctx context.Context, item FactoryItem, to FactoryWorker) {
	from := factoryHandoverFrom(item, to.SpawnEffectID)
	if from == nil {
		return
	}
	carried, err := newFactoryGit(f).carryUnfinishedWork(ctx, item, *from, to, to.SpawnEffectID)
	if err != nil {
		slog.Default().Warn("webbridge: a new worker could not take the first worker's unfinished work; it starts from the last published commit",
			"item", item.ID, "from", from.AgentID, "to", to.AgentID, "reason", err)
		return
	}
	if carried {
		slog.Default().Info("webbridge: a new worker took the first worker's unfinished work", "item", item.ID, "from", from.AgentID, "to", to.AgentID)
	}
}

// factoryHandedOverSection tells a new implementer what the worker it replaces
// left in its checkout.
const factoryHandedOverSection = "Another worker began this round and its provider ran out. Its unfinished commits and changes are in your checkout: read them with git log and git status, keep what is right, and carry on from there.\n"

// handedOverPrompt is the handover sentence an implement turn is given, or ""
// when the turn's worker took over no unfinished work.
func handedOverPrompt(item FactoryItem, worker FactoryWorker, checkoutBehind string) string {
	if strings.TrimSpace(checkoutBehind) == "" || factoryHandoverFrom(item, worker.SpawnEffectID) == nil {
		return ""
	}
	return factoryHandedOverSection
}
