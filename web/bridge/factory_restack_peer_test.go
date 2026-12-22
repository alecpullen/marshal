package bridge

// A restack on a peer (fleet) host: the host's adapter answers the same
// classification a local host's does, and the origin's effect settles the item
// from it. The classification and the merge-tree paths (or the failed rebase's
// masked stderr tail) cross the peer receipt in its existing Result field, so
// no wire or stored field changes.

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// peerRestackFixture is one peer-hosted restack test: the home's effects with
// the host named, a shared repository, and the implementer's checkout on the
// host. The work clone advances the need's branch and the base branch.
type peerRestackFixture struct {
	t        *testing.T
	home     *factoryPeerFixture
	host     *factoryPeerFixture
	repo     factoryPeerRepo
	effects  *factoryEffects
	item     FactoryItem
	worker   FactoryWorker
	work     string
	checkout string
	base     string
	needAt   string
	depAt    string
}

func newPeerRestackFixture(t *testing.T) *peerRestackFixture {
	t.Helper()
	home, host := newFactoryPeerFixture(t), newFactoryPeerFixture(t)
	repo := sharedRepo(t, home, host)

	// The base both sides change: f.txt with 20 lines on main.
	work := filepath.Join(t.TempDir(), "work")
	gitText(t, "", "clone", repo.bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	writeLines(t, work, "f.txt", numberedLines(20))
	gitText(t, work, "add", "f.txt")
	gitText(t, work, "commit", "-m", "the file both sides change")
	gitText(t, work, "push", "origin", "main")
	base := gitText(t, work, "rev-parse", "HEAD")

	home.reach(t, "box", host.coordinatorPeerFixture)
	_, token := host.issueGrant(t, home.instanceID(), host.projectA, contract.CoordinatorPeerGrantRequest{FactoryWorker: true})
	home.recordCredential(t, host.instanceID(), host.projectA, token)
	homeMirror := home.f.mirrorDirForSource("shared")
	gitText(t, "", "clone", "--mirror", repo.bare, homeMirror)

	effects := NewFactoryEffects(home.f).(*factoryEffects)
	effects.SetPeerHost(home.srv, "peer-a", host.instanceID(), host.projectA)

	item := factoryPeerItem(host, "item-1")
	item.RepoID = "shared"
	item.BaseSHA = base
	item.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: base}}

	spawnOut, err := effects.Execute(context.Background(), item, FactoryEffect{
		ID: "spawn-1", Kind: "spawn", WorkerRole: "implementer", Status: "prepared", Round: 1, ApprovalRevision: 1,
	})
	if err != nil || spawnOut.Worker == nil {
		t.Fatalf("the spawn on the peer = %+v, %v", spawnOut.Worker, err)
	}
	worker := *spawnOut.Worker
	item.Workers = append(item.Workers, worker)
	agent, ok := host.ws.Agent(worker.AgentID)
	if !ok {
		t.Fatalf("the host holds no worker %s", worker.AgentID)
	}
	checkout := agent.Project
	for _, dir := range []string{checkout} {
		gitText(t, dir, "config", "user.email", "worker@example.com")
		gitText(t, dir, "config", "user.name", "Factory worker")
	}
	return &peerRestackFixture{
		t: t, home: home, host: host, repo: repo, effects: effects,
		item: item, worker: worker, work: work, checkout: checkout, base: base,
	}
}

// startNeedBranch creates the need's branch from the base, commits what edit
// wrote, pushes it, and answers the need's first head.
func (f *peerRestackFixture) startNeedBranch(edit func()) string {
	f.t.Helper()
	gitText(f.t, f.work, "checkout", "-B", "marshal/factory/need-1", f.base)
	return f.commitNeedBranch(edit)
}

// advanceNeedBranch commits one more change on the need's branch, pushes it,
// and answers its new head.
func (f *peerRestackFixture) advanceNeedBranch(edit func()) string {
	f.t.Helper()
	gitText(f.t, f.work, "checkout", "marshal/factory/need-1")
	return f.commitNeedBranch(edit)
}

func (f *peerRestackFixture) commitNeedBranch(edit func()) string {
	f.t.Helper()
	edit()
	gitText(f.t, f.work, "add", "-A")
	gitText(f.t, f.work, "commit", "-m", "work for the need")
	gitText(f.t, f.work, "push", "origin", "marshal/factory/need-1")
	head := gitText(f.t, f.work, "rev-parse", "HEAD")
	gitText(f.t, f.work, "checkout", "main")
	return head
}

// stack records the item as stacked on the need branch at newBase and standing
// on oldBase, with the implementer's delivery pull request open at depHead.
func (f *peerRestackFixture) stack(oldBase, newBase, depHead string) {
	f.t.Helper()
	f.item.BaseSHA = oldBase
	f.item.Stack = &FactoryStack{
		BaseBranch: "marshal/factory/need-1", Kind: factoryStackNeed, State: factoryStackStacked,
		Needs: []FactoryStackNeed{{ItemID: "need-1", HeadSHA: newBase}},
	}
	f.item.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: oldBase, HeadSHA: depHead}}
	f.item.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: f.item.Branch, BaseRef: "marshal/factory/need-1", HeadSHA: depHead, BaseSHA: oldBase, State: "open", Draft: true}}
	f.needAt, f.depAt = oldBase, depHead
}

// restack runs the restack effect on the home's effects with the worker on
// the peer host.
func (f *peerRestackFixture) restack() (FactoryOutcome, error) {
	f.t.Helper()
	return f.effects.Execute(context.Background(), f.item, FactoryEffect{
		ID: "restack-1", Kind: "restack", Worker: &f.worker, WorkerRole: "implementer",
		Status: "prepared", Round: 1, ApprovalRevision: 1,
		ExpectedBase: f.needAt, ExpectedHead: f.depAt,
	})
}

// TestPeerRestackMergedBranchGoesToTheImplementer is the acceptance branch
// shape on a peer host: base → own commit → merge of an advanced base → own
// commit, restacked onto a newer base that conflicts with the own commit. The
// host's typed merge answer crosses the receipt, so the origin settles the
// restack as the implementer's merge naming the dependent's own path — never
// an uncertain effect.
func TestPeerRestackMergedBranchGoesToTheImplementer(t *testing.T) {
	f := newPeerRestackFixture(t)
	needBranch := "marshal/factory/need-1"

	oldBase := f.startNeedBranch(func() { setLine(t, f.work, "line 12", "line 12 need") })
	gitText(t, f.checkout, "fetch", "origin", needBranch)
	gitText(t, f.checkout, "checkout", "-B", f.item.Branch, oldBase)
	setLine(t, f.checkout, "line 10", "line 10 dependent")
	gitText(t, f.checkout, "add", "-A")
	gitText(t, f.checkout, "commit", "-m", "the dependent's work")
	gitText(t, f.checkout, "push", "origin", f.item.Branch)

	moved := f.advanceNeedBranch(func() { setLine(t, f.work, "line 12 need", "line 12 need moved") })
	gitText(t, f.checkout, "fetch", "origin", needBranch)
	gitText(t, f.checkout, "merge", "--no-ff", "--no-edit", "-m", "Merge "+moved+" into "+f.item.Branch, moved)
	setLine(t, f.checkout, "line 5", "line 5 dependent after the merge")
	gitText(t, f.checkout, "add", "-A")
	gitText(t, f.checkout, "commit", "-m", "the dependent's own work after the merge")
	gitText(t, f.checkout, "push", "origin", f.item.Branch)
	depHead := gitText(t, f.checkout, "rev-parse", "HEAD")

	newBase := f.advanceNeedBranch(func() { setLine(t, f.work, "line 10", "line 10 need") })
	f.stack(oldBase, newBase, depHead)

	out, err := f.restack()
	if err != nil {
		t.Fatalf("a merged branch's restack on the peer = %+v, %v, want the merge path", out, err)
	}
	if !out.Confirmed || out.BaseSHA != newBase {
		t.Fatalf("the restack on the peer = %+v, want a definite merge naming %s", out, newBase)
	}
	if !strings.Contains(out.Error, "f.txt") || !strings.Contains(out.Error, "conflicts in") {
		t.Fatalf("the restack does not name the merge's conflict paths: %q", out.Error)
	}
	if got := gitText(t, f.checkout, "rev-parse", "HEAD"); got != depHead {
		t.Fatalf("the restack rewrote the branch to %s, want it left at %s", got, depHead)
	}
}

// TestPeerRestackFailedRebaseWithNothingUnmergedTakesTheMergePath proves a
// rebase that failed with no unmerged path and left the peer's checkout clean
// at the head it read before the rebase crosses the receipt as the merge path,
// not an uncertain effect.
func TestPeerRestackFailedRebaseWithNothingUnmergedTakesTheMergePath(t *testing.T) {
	f := newPeerRestackFixture(t)
	needBranch := "marshal/factory/need-1"

	oldBase := f.startNeedBranch(func() { setLine(t, f.work, "line 12", "line 12 need") })
	gitText(t, f.checkout, "fetch", "origin", needBranch)
	gitText(t, f.checkout, "checkout", "-B", f.item.Branch, oldBase)
	setLine(t, f.checkout, "line 10", "line 10 dependent")
	gitText(t, f.checkout, "add", "-A")
	gitText(t, f.checkout, "commit", "-m", "the dependent's work")
	gitText(t, f.checkout, "push", "origin", f.item.Branch)
	depHead := gitText(t, f.checkout, "rev-parse", "HEAD")

	newBase := f.advanceNeedBranch(func() { setLine(t, f.work, "line 10", "line 10 need") })
	f.stack(oldBase, newBase, depHead)
	factoryFailsRebase(t, f.host.f, "fatal: untracked working tree files would be overwritten\n", nil)

	out, err := f.restack()
	if err != nil {
		t.Fatalf("a failed rebase with nothing unmerged on the peer = %+v, %v, want the merge path", out, err)
	}
	if !out.Confirmed || out.BaseSHA != newBase {
		t.Fatalf("the restack on the peer = %+v, want a definite merge naming %s", out, newBase)
	}
	if !strings.Contains(out.Error, "f.txt") {
		t.Fatalf("the restack does not name the merge's conflict paths: %q", out.Error)
	}
	if got := gitText(t, f.checkout, "rev-parse", "HEAD"); got != depHead {
		t.Fatalf("the restack rewrote the branch to %s, want it left at %s", got, depHead)
	}
}

// TestPeerRestackFailedRebaseWithMovedHeadStaysUncertain proves a rebase that
// failed and moved the head still crosses as uncertain on a peer host, with
// git's bounded, masked stderr tail in the decision text.
func TestPeerRestackFailedRebaseWithMovedHeadStaysUncertain(t *testing.T) {
	f := newPeerRestackFixture(t)
	needBranch := "marshal/factory/need-1"

	oldBase := f.startNeedBranch(func() { setLine(t, f.work, "line 12", "line 12 need") })
	gitText(t, f.checkout, "fetch", "origin", needBranch)
	gitText(t, f.checkout, "checkout", "-B", f.item.Branch, oldBase)
	setLine(t, f.checkout, "line 10", "line 10 dependent")
	gitText(t, f.checkout, "add", "-A")
	gitText(t, f.checkout, "commit", "-m", "the dependent's work")
	gitText(t, f.checkout, "push", "origin", f.item.Branch)
	depHead := gitText(t, f.checkout, "rev-parse", "HEAD")

	newBase := f.advanceNeedBranch(func() { setLine(t, f.work, "line 10", "line 10 need") })
	f.stack(oldBase, newBase, depHead)
	stderr := "fatal: early-marker " + strings.Repeat("x", 2048) + "\ncould not apply 1234567890abcdef late-marker\n"
	factoryFailsRebase(t, f.host.f, stderr, func(dir string) {
		gitText(t, dir, "commit", "--allow-empty", "-m", "the checkout moved during the failed rebase")
	})

	_, err := f.restack()
	if err == nil {
		t.Fatal("a rebase that moved the head on the peer reported success")
	}
	var off *factoryRestackOffBase
	if errors.As(err, &off) {
		t.Fatalf("a moved head took the merge path on the peer: %+v", off)
	}
	for _, want := range []string{"could not apply", "late-marker", "<sha>"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the uncertain error on the peer lacks %q: %v", want, err)
		}
	}
	for _, unwanted := range []string{"early-marker", "1234567890abcdef"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("the uncertain error on the peer carries %q outside the bounded masked tail: %v", unwanted, err)
		}
	}
}

// TestPeerRestackReceiptCarriesTheClassification pins the carrier itself: the
// peer host's receipt carries the classification and conflict paths in its
// existing Result field, the origin rebuilds the typed answer from it, and a
// receipt written before it (with no Result) still answers as it always did.
func TestPeerRestackReceiptCarriesTheClassification(t *testing.T) {
	hostErr := func(off *factoryRestackOffBase) error {
		return factoryPeerFactoryRefusal(off)
	}
	detail := coordinatorPeerFactoryRestackFailure("restack", hostErr(&factoryRestackOffBase{
		OldBase: "9fde6fbce7fb", Paths: []string{"f.txt"}, Merged: true,
	}))
	if len(detail) == 0 {
		t.Fatal("the peer receipt carries no restack classification")
	}
	receipt := contract.CoordinatorPeerFactoryReceipt{
		Operation: "restack", State: contract.CoordinatorPeerFactoryRefused,
		Failure: "refused", Result: detail,
	}
	var off *factoryRestackOffBase
	if err := coordinatorPeerFactoryRestackAnswer(receipt); !errors.As(err, &off) {
		t.Fatalf("the origin rebuilt %v, want the off-base typed answer", err)
	} else if !off.Merged || off.OldBase != "9fde6fbce7fb" || len(off.Paths) != 1 || off.Paths[0] != "f.txt" {
		t.Fatalf("the rebuilt answer is %+v, want the merged branch and its path", off)
	}

	// A failed rebase's masked stderr tail crosses the same way.
	failedDetail := coordinatorPeerFactoryRestackFailure("restack", factoryPeerFactoryRefusal(
		&factoryRestackRebaseFailed{Err: errors.New("exit status 1: fatal: could not apply <number>")},
	))
	failed := contract.CoordinatorPeerFactoryReceipt{
		Operation: "restack", State: contract.CoordinatorPeerFactoryRefused,
		Failure: "refused", Result: failedDetail,
	}
	if err := coordinatorPeerFactoryRestackAnswer(failed); err == nil || !strings.Contains(err.Error(), "could not apply") {
		t.Fatalf("the origin rebuilt %v, want the failed rebase's stderr tail", err)
	}

	// A receipt written before the carrier has no Result and answers as before.
	old := contract.CoordinatorPeerFactoryReceipt{
		Operation: "restack", State: contract.CoordinatorPeerFactoryRefused, Failure: "refused",
	}
	if err := coordinatorPeerFactoryRestackAnswer(old); err != nil {
		t.Fatalf("an old receipt answered %v, want no rebuilt answer", err)
	}
}
