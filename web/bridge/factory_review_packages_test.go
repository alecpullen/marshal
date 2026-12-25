package bridge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reviewPackagesFixture builds a reviewer checkout plus one or more
// implementer agents whose checkout folders exist.
func reviewPackagesFixture(t *testing.T) (*factoryWorkers, FactoryWorker, string) {
	t.Helper()
	w, worker, _ := reviewerCheckoutFixture(t)
	worker.Role = "reviewer"
	worker.ApprovalRevision = 1
	return w, worker, ""
}

func addImplementer(t *testing.T, w *factoryWorkers, id string) string {
	t.Helper()
	dir := t.TempDir()
	if err := w.fleet.ws.PutAgent(Agent{
		ID:                   id,
		SessionID:            "s-" + id,
		Project:              dir,
		SourceKind:           "git",
		SourceRef:            "repo",
		FactoryItemID:        "item-1",
		FactoryRole:          "implementer",
		FactorySpawnEffectID: "spawn-" + id,
	}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func reviewPackagesItem(implementers ...FactoryWorker) FactoryItem {
	i := loopItem()
	i.ID = "item-1"
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head-1"}}
	i.Workers = append(append([]FactoryWorker(nil), implementers...), FactoryWorker{
		AgentID: "rev-1", SessionID: "s-rev", Role: "reviewer", SpawnEffectID: "spawn-1", ApprovalRevision: 1,
	})
	return i
}

// TestReviewNamesTheImplementersPackages: marshal-packages names the newest
// implementer's checkout of the same approval.
func TestReviewNamesTheImplementersPackages(t *testing.T) {
	w, worker, _ := reviewPackagesFixture(t)
	older := addImplementer(t, w, "impl-old")
	newer := addImplementer(t, w, "impl-new")
	item := reviewPackagesItem(
		FactoryWorker{AgentID: "impl-old", Role: "implementer", ApprovalRevision: 1},
		FactoryWorker{AgentID: "impl-new", Role: "implementer", ApprovalRevision: 1},
	)
	effect := FactoryEffect{ID: "review-1", Kind: "review", ApprovalRevision: 1}
	if err := w.writeReviewPackages(context.Background(), item, effect, worker); err != nil {
		t.Fatalf("writeReviewPackages: %v", err)
	}
	a, _ := w.fleet.ws.Agent(worker.AgentID)
	raw, err := os.ReadFile(filepath.Join(a.Project, ".git", reviewPackagesFile))
	if err != nil {
		t.Fatalf("read marshal-packages: %v", err)
	}
	if got, want := strings.TrimSpace(string(raw)), newer; got != want {
		t.Fatalf("marshal-packages = %q, want the newest implementer's checkout %q (older was %q)", got, want, older)
	}
}

// TestReviewPackagesFollowsRouteOnlyAndLegacyRevisions: an implementer from a
// revision that only moved a route, or a legacy record with no revision, is
// still the implementer of the approval under review (B8).
func TestReviewPackagesFollowsRouteOnlyAndLegacyRevisions(t *testing.T) {
	cases := []struct {
		name      string
		revision  uint64
		approvals []FactoryApproval
		effectRev uint64
	}{
		{
			name:     "route-only revision",
			revision: 1,
			approvals: []FactoryApproval{
				{Revision: 1},
				{Revision: 2, RouteOnly: true},
			},
			effectRev: 2,
		},
		{
			name:      "legacy zero revision",
			revision:  0,
			approvals: []FactoryApproval{{Revision: 1}},
			effectRev: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, worker, _ := reviewPackagesFixture(t)
			dir := addImplementer(t, w, "impl-new")
			item := reviewPackagesItem(FactoryWorker{AgentID: "impl-new", Role: "implementer", ApprovalRevision: tc.revision})
			item.Approvals = tc.approvals
			effect := FactoryEffect{ID: "review-1", Kind: "review", ApprovalRevision: tc.effectRev}
			if err := w.writeReviewPackages(context.Background(), item, effect, worker); err != nil {
				t.Fatalf("writeReviewPackages: %v", err)
			}
			a, _ := w.fleet.ws.Agent(worker.AgentID)
			raw, err := os.ReadFile(filepath.Join(a.Project, ".git", reviewPackagesFile))
			if err != nil {
				t.Fatalf("read marshal-packages: %v", err)
			}
			if got := strings.TrimSpace(string(raw)); got != dir {
				t.Fatalf("marshal-packages = %q, want %q", got, dir)
			}
		})
	}
}

// TestReviewPackagesZeroRevisionIgnoresOlderApproval: a legacy implementer
// record (no revision) belongs to the newest approval only, so a review of an
// older approval does not pick it up.
func TestReviewPackagesZeroRevisionIgnoresOlderApproval(t *testing.T) {
	w, worker, _ := reviewPackagesFixture(t)
	addImplementer(t, w, "impl-legacy")
	item := reviewPackagesItem(FactoryWorker{AgentID: "impl-legacy", Role: "implementer", ApprovalRevision: 0})
	item.Approvals = []FactoryApproval{{Revision: 1}, {Revision: 2}}
	effect := FactoryEffect{ID: "review-1", Kind: "review", ApprovalRevision: 1}
	if err := w.writeReviewPackages(context.Background(), item, effect, worker); err != nil {
		t.Fatalf("writeReviewPackages: %v", err)
	}
	a, _ := w.fleet.ws.Agent(worker.AgentID)
	path := filepath.Join(a.Project, ".git", reviewPackagesFile)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("marshal-packages named a legacy implementer for an older approval: %v", err)
	}
}

// TestDropStaleReviewPackagesRemovesPreviousReference: a failed write drops
// the previous review's reference instead of leaving it behind.
func TestDropStaleReviewPackagesRemovesPreviousReference(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, reviewPackagesFile)
	if err := os.WriteFile(path, []byte("/stale/checkout\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dropStaleReviewPackages(path)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stale marshal-packages still exists: %v", err)
	}
	// A missing file is not an error and does not panic.
	dropStaleReviewPackages(path)
}

// TestReviewPackagesFollowsPeerHostedImplementer: a review running on the peer
// that hosts its own implementer finds it through the local workspace store,
// even though the journalled worker names the host as the home does.
func TestReviewPackagesFollowsPeerHostedImplementer(t *testing.T) {
	w, worker, _ := reviewPackagesFixture(t)
	dir := addImplementer(t, w, "impl-peer")
	item := reviewPackagesItem(FactoryWorker{
		AgentID: "impl-peer", Role: "implementer", ApprovalRevision: 1, Host: "peer-a",
	})
	effect := FactoryEffect{ID: "review-1", Kind: "review", ApprovalRevision: 1}
	if err := w.writeReviewPackages(context.Background(), item, effect, worker); err != nil {
		t.Fatalf("writeReviewPackages: %v", err)
	}
	a, _ := w.fleet.ws.Agent(worker.AgentID)
	raw, err := os.ReadFile(filepath.Join(a.Project, ".git", reviewPackagesFile))
	if err != nil {
		t.Fatalf("read marshal-packages: %v", err)
	}
	if got := strings.TrimSpace(string(raw)); got != dir {
		t.Fatalf("marshal-packages = %q, want %q", got, dir)
	}
}

// TestReviewPackagesFileIsRemovedWhenGone: the reference is removed when there
// is no implementer, or its folder is gone.
func TestReviewPackagesFileIsRemovedWhenGone(t *testing.T) {
	cases := []struct {
		name  string
		build func(t *testing.T, w *factoryWorkers) FactoryItem
	}{
		{
			name: "no implementer",
			build: func(t *testing.T, w *factoryWorkers) FactoryItem {
				return reviewPackagesItem()
			},
		},
		{
			name: "folder gone",
			build: func(t *testing.T, w *factoryWorkers) FactoryItem {
				dir := addImplementer(t, w, "impl-gone")
				if err := os.RemoveAll(dir); err != nil {
					t.Fatal(err)
				}
				return reviewPackagesItem(FactoryWorker{AgentID: "impl-gone", Role: "implementer", ApprovalRevision: 1})
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, worker, _ := reviewPackagesFixture(t)
			a, _ := w.fleet.ws.Agent(worker.AgentID)
			path := filepath.Join(a.Project, ".git", reviewPackagesFile)
			if err := os.WriteFile(path, []byte("/stale/checkout\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			item := tc.build(t, w)
			effect := FactoryEffect{ID: "review-1", Kind: "review", ApprovalRevision: 1}
			if err := w.writeReviewPackages(context.Background(), item, effect, worker); err != nil {
				t.Fatalf("writeReviewPackages: %v", err)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("marshal-packages still exists: %v", err)
			}
		})
	}
}

// TestReviewPackagesFailureIsNotAFailure: a write failure returns an error the
// review path logs and ignores, never a failed review.
func TestReviewPackagesFailureIsNotAFailure(t *testing.T) {
	w, worker, _ := reviewPackagesFixture(t)
	addImplementer(t, w, "impl-new")
	a, _ := w.fleet.ws.Agent(worker.AgentID)
	// A non-empty directory where the file belongs makes the rename fail.
	blocked := filepath.Join(a.Project, ".git", reviewPackagesFile)
	if err := os.MkdirAll(filepath.Join(blocked, "occupied"), 0o755); err != nil {
		t.Fatal(err)
	}
	item := reviewPackagesItem(FactoryWorker{AgentID: "impl-new", Role: "implementer", ApprovalRevision: 1})
	effect := FactoryEffect{ID: "review-1", Kind: "review", ApprovalRevision: 1}
	if err := w.writeReviewPackages(context.Background(), item, effect, worker); err == nil {
		t.Fatal("a blocked marshal-packages path did not report an error")
	}
	// The review path's wrapper only logs it and returns.
	w.installReviewPackages(context.Background(), item, effect, worker)
}
