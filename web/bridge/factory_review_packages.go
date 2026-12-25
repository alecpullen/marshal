package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// reviewPackagesFile names, in a reviewer checkout's git directory, the
// checkout of the item's newest implementer of the approval under review. A
// pull request cannot commit a file there, so a worker cannot forge the
// reference. The throwaway sandbox reads it to mount the implementer's
// installed packages into the reviewer's checkout (B8).
const reviewPackagesFile = "marshal-packages"

// installReviewPackages writes or removes the reviewer's package reference.
// It never fails the review: a problem is logged and the reviewer runs without
// the implementer's packages.
func (w *factoryWorkers) installReviewPackages(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker) {
	if err := w.writeReviewPackages(ctx, item, effect, worker); err != nil {
		slog.Default().Warn("webbridge: reviewer package reference could not be updated",
			"item", item.ID, "effect", effect.ID, "err", err)
	}
}

// writeReviewPackages writes marshal-packages in the reviewer checkout's git
// directory by a temporary file and a rename, naming the newest implementer's
// checkout of the same approval when that agent is on this host and its folder
// exists; otherwise it removes the file. A workspace or external reviewer is
// skipped.
func (w *factoryWorkers) writeReviewPackages(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker) error {
	if w == nil || w.fleet == nil || w.fleet.ws == nil || w.fleet.git == nil {
		return nil
	}
	if worker.Role != "reviewer" || worker.Agent != "" {
		return nil
	}
	a, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok || a.Project == "" || a.ExternalAgent != "" {
		return nil
	}
	approval, ok := currentFactoryApproval(item)
	if !ok {
		return nil
	}
	// A workspace agent's checkout is inside its workspace container, not a
	// host folder the sandbox can mount from.
	if approval.Config.Workspace != "" || a.Workspace != nil {
		return nil
	}

	checkCtx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	out, err := w.fleet.git.runCtx(checkCtx, a.Project, Credential{}, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return fmt.Errorf("resolve reviewer git directory: %w", err)
	}
	gitDir := strings.TrimSpace(string(out))
	if gitDir == "" {
		return fmt.Errorf("resolve reviewer git directory: empty answer")
	}
	path := filepath.Join(gitDir, reviewPackagesFile)

	target, ok := w.reviewImplementerCheckout(item, effect)
	if !ok {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove %s: %w", reviewPackagesFile, err)
		}
		return nil
	}
	tmp, err := os.CreateTemp(gitDir, ".marshal-packages-*")
	if err != nil {
		dropStaleReviewPackages(path)
		return fmt.Errorf("create temporary package reference: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.WriteString(target + "\n"); err != nil {
		_ = tmp.Close()
		dropStaleReviewPackages(path)
		return fmt.Errorf("write %s: %w", reviewPackagesFile, err)
	}
	if err := tmp.Close(); err != nil {
		dropStaleReviewPackages(path)
		return fmt.Errorf("close %s: %w", reviewPackagesFile, err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		dropStaleReviewPackages(path)
		return fmt.Errorf("chmod %s: %w", reviewPackagesFile, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		dropStaleReviewPackages(path)
		return fmt.Errorf("rename %s: %w", reviewPackagesFile, err)
	}
	return nil
}

// dropStaleReviewPackages removes a previous review's package reference after
// this review failed to replace it, so the reviewer runs without the
// implementer's packages instead of with a stale one.
func dropStaleReviewPackages(path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		slog.Default().Warn("webbridge: stale reviewer package reference could not be removed",
			"path", path, "err", err)
	}
}

// currentFactoryApproval returns the item's latest approval.
func currentFactoryApproval(item FactoryItem) (FactoryApproval, bool) {
	if len(item.Approvals) == 0 {
		return FactoryApproval{}, false
	}
	return item.Approvals[len(item.Approvals)-1], true
}

// reviewImplementerCheckout returns the checkout of the item's newest
// implementer of the approval under review, when that agent is on this host and
// its folder exists.
func (w *factoryWorkers) reviewImplementerCheckout(item FactoryItem, effect FactoryEffect) (string, bool) {
	revision := effect.ApprovalRevision
	if revision == 0 {
		if approval, ok := currentFactoryApproval(item); ok {
			revision = approval.Revision
		}
	}
	var newest *FactoryWorker
	for i := len(item.Workers) - 1; i >= 0; i-- {
		worker := item.Workers[i]
		if worker.Role != "implementer" || worker.Agent != "" {
			continue
		}
		// A route-only approval revision still stands for the same approved
		// work, and a worker journalled before ApprovalRevision existed (zero)
		// belongs to the newest approval — never to an older one.
		if worker.ApprovalRevision == 0 {
			if !factoryRevisionCurrent(item, revision) {
				continue
			}
		} else if !factoryRevisionsAlike(item, worker.ApprovalRevision, revision) {
			continue
		}
		newest = &worker
		break
	}
	if newest == nil {
		return "", false
	}
	// The local workspace store is the locality check: an implementer on
	// another host has no agent entry here. Comparing worker.Host would reject
	// a peer's own review of its own implementer, since the home's journal copy
	// names the peer while the peer's host id is local.
	a, ok := w.fleet.ws.Agent(newest.AgentID)
	if !ok || a.Project == "" || a.ExternalAgent != "" || a.Workspace != nil {
		return "", false
	}
	info, err := os.Stat(a.Project)
	if err != nil || !info.IsDir() {
		return "", false
	}
	abs, err := filepath.Abs(a.Project)
	if err != nil {
		return "", false
	}
	return abs, true
}
