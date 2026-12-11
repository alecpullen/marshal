package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// pushRecorder is the git seam a publication test reads: it runs the real git
// and keeps the arguments of every push, so a test can say whether the factory
// sent a plain push or a leased one.
type pushRecorder struct {
	mu     sync.Mutex
	pushes [][]string
}

func (p *pushRecorder) run(dir string, env []string, args ...string) ([]byte, error) {
	for n, a := range args {
		if a == "push" {
			p.mu.Lock()
			p.pushes = append(p.pushes, append([]string(nil), args[n:]...))
			p.mu.Unlock()
			break
		}
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	return cmd.CombinedOutput()
}

// leased reports whether any recorded push carried a lease.
func (p *pushRecorder) leased() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, push := range p.pushes {
		for _, a := range push {
			if strings.HasPrefix(a, "--force-with-lease=") {
				return true
			}
		}
	}
	return false
}

func (p *pushRecorder) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pushes)
}

// repairFixture is a dependent published at f.depAt whose implementer then made
// a conflict repair, leaving the head in its checkout for the factory to publish.
type repairFixture struct {
	*restackFixture
	g      *factoryGit
	worker FactoryWorker
	push   *pushRecorder
}

func newRepairFixture(t *testing.T) *repairFixture {
	t.Helper()
	f := newRestackFixture(t)
	r := &repairFixture{restackFixture: f, g: newFactoryGit(f.fleet), push: &pushRecorder{}}
	r.worker = FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
	f.fleet.git.exec = r.push.run
	return r
}

// rewrite makes the repair the old prompt asked for: the dependent's commit is
// replayed on top of a new base, so the new head is not built on what was
// published.
func (r *repairFixture) rewrite() string {
	t := r.t
	t.Helper()
	gitText(t, r.depWork, "checkout", "-B", r.dep.Branch, r.needAt)
	setLine(t, r.depWork, "line 10", "line 10 dependent rewritten")
	gitText(t, r.depWork, "add", "f.txt")
	gitText(t, r.depWork, "commit", "-m", "the dependent's work, replayed")
	return gitText(t, r.depWork, "rev-parse", "HEAD")
}

// merge makes the repair the prompt asks for now: the base is merged into the
// published branch, so the new head descends from the published one.
func (r *repairFixture) merge() string {
	t := r.t
	t.Helper()
	newBase := r.onNeedBranch(func() { setLine(t, r.work, "line 3", "line 3 need") })
	gitText(t, r.depWork, "fetch", "origin", r.need.Branch)
	gitText(t, r.depWork, "merge", "--no-edit", newBase)
	return gitText(t, r.depWork, "rev-parse", "HEAD")
}

// someoneElsePushes moves the dependent's remote branch from a checkout of
// someone else's, on top of the head the item published, and answers the new
// head.
func (r *repairFixture) someoneElsePushes() string {
	t := r.t
	t.Helper()
	other := t.TempDir()
	gitText(t, "", "clone", r.bare, other)
	gitText(t, other, "config", "user.email", "other@example.com")
	gitText(t, other, "config", "user.name", "Other")
	gitText(t, other, "checkout", "-B", r.dep.Branch, "origin/"+r.dep.Branch)
	setLine(t, other, "line 15", "line 15 someone else")
	gitText(t, other, "add", "f.txt")
	gitText(t, other, "commit", "-m", "someone else's work")
	gitText(t, other, "push", "origin", r.dep.Branch)
	return gitText(t, other, "rev-parse", "HEAD")
}

// TestFactoryPublishLeasesAHeadThatRewroteHistory is the live failure: a head
// that does not descend from the published one is rejected by a plain push, so
// the factory sends it leased on the head the item published, and the remote
// ends up on it.
func TestFactoryPublishLeasesAHeadThatRewroteHistory(t *testing.T) {
	r := newRepairFixture(t)
	head := r.rewrite()
	if err := exec.Command("git", "-C", r.depWork, "merge-base", "--is-ancestor", r.depAt, head).Run(); err == nil {
		t.Fatal("the fixture's rewrite still descends from the published head")
	}
	got, tree, err := r.g.Publish(context.Background(), r.dep, r.worker, r.depAt)
	if err != nil {
		t.Fatalf("publishing the rewritten head: %v", err)
	}
	if got != head || tree == "" {
		t.Fatalf("published %q/%q, want %q", got, tree, head)
	}
	if r.pushed(r.dep.Branch) != head {
		t.Fatalf("the remote is at %q, want %q", r.pushed(r.dep.Branch), head)
	}
	if !r.push.leased() {
		t.Fatalf("the rewrite was pushed without a lease: %v", r.push.pushes)
	}
}

// TestFactoryPublishPushesAMergePlain proves the lease is only for a rewrite:
// a head that merged the base into the published branch is a fast-forward and
// goes out as the plain push it always was.
func TestFactoryPublishPushesAMergePlain(t *testing.T) {
	r := newRepairFixture(t)
	head := r.merge()
	got, _, err := r.g.Publish(context.Background(), r.dep, r.worker, r.depAt)
	if err != nil {
		t.Fatalf("publishing the merge: %v", err)
	}
	if got != head || r.pushed(r.dep.Branch) != head {
		t.Fatalf("published %q, remote at %q, want %q", got, r.pushed(r.dep.Branch), head)
	}
	if r.push.count() != 1 || r.push.leased() {
		t.Fatalf("a fast-forward was not a single plain push: %v", r.push.pushes)
	}
}

// TestFactoryPublishRefusesARemoteThatMoved keeps the lease honest: a branch
// someone else moved after the item published is not the head the item
// expected, so nothing is pushed, whether the head is a rewrite or a merge.
func TestFactoryPublishRefusesARemoteThatMoved(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(*repairFixture) string
	}{
		{"rewrite", (*repairFixture).rewrite},
		{"merge", (*repairFixture).merge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepairFixture(t)
			tc.make(r)
			theirs := r.someoneElsePushes()
			before := r.push.count()
			_, _, err := r.g.Publish(context.Background(), r.dep, r.worker, r.depAt)
			if err == nil || !strings.Contains(err.Error(), "remote branch changed") {
				t.Fatalf("a moved remote was not refused: %v", err)
			}
			if r.pushed(r.dep.Branch) != theirs || r.push.count() != before {
				t.Fatalf("the refused publish pushed: remote %q, want %q", r.pushed(r.dep.Branch), theirs)
			}
		})
	}
}

// TestFactoryLeaseRefusesAMoveAfterTheRead covers the window the read cannot:
// the remote moves between the factory's read and its push. The lease is what
// refuses it, and the error says why.
func TestFactoryLeaseRefusesAMoveAfterTheRead(t *testing.T) {
	r := newRepairFixture(t)
	r.rewrite()
	moved := false
	var theirs string
	real := r.push.run
	r.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		for _, a := range args {
			if a == "push" && !moved {
				moved = true
				theirs = r.someoneElsePushes()
			}
		}
		return real(dir, env, args...)
	}
	_, _, err := r.g.Publish(context.Background(), r.dep, r.worker, r.depAt)
	if err == nil || !strings.Contains(err.Error(), "push outcome uncertain") {
		t.Fatalf("a lease over a late move did not fail: %v", err)
	}
	if !strings.Contains(err.Error(), "stale info") && !strings.Contains(err.Error(), "rejected") {
		t.Fatalf("the failure does not carry git's reason: %v", err)
	}
	if r.pushed(r.dep.Branch) != theirs {
		t.Fatalf("the remote is at %q, want the other person's %q", r.pushed(r.dep.Branch), theirs)
	}
}

// TestFactoryRejectedPushReportsGitsReason holds the error of a rejected push to
// what git said, so a stopped item names the cause and not just "exit status 1".
func TestFactoryRejectedPushReportsGitsReason(t *testing.T) {
	r := newRepairFixture(t)
	r.rewrite()
	cred := Credential{Kind: "none"}
	_, err := r.fleet.git.Push(r.depWork, r.dep.Branch, cred)
	if err == nil {
		t.Fatal("a non-fast-forward push succeeded")
	}
	for _, want := range []string{"rejected", "non-fast-forward"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error lacks %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "hint:") || strings.Contains(err.Error(), "\n") {
		t.Errorf("the error is not one line without hints: %q", err)
	}
}

func TestPushFailureDropsCredentialsAndBoundsTheText(t *testing.T) {
	out := []byte("To https://user:secret@example.test/o/r.git\n ! [rejected] HEAD -> b (fetch first)\nerror: failed to push to https://user:secret@example.test/o/r.git\nhint: pull first\n" + strings.Repeat("remote: noise\n", 200))
	err := pushFailure("b", out, errors.New("exit status 1"))
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "hint:") {
		t.Fatalf("credentials or hints leaked: %v", err)
	}
	if len(err.Error()) > pushFailureLimit+100 || !strings.Contains(err.Error(), "fetch first") {
		t.Fatalf("the failure is unbounded or empty: %d %v", len(err.Error()), err)
	}
}

// TestFactoryRestackConflictPromptMergesNotRebases pins the repair prompt: the
// implementer merges the new base into its branch, never rebases and never
// rewrites what was published, because a merge is the one repair a plain push
// can publish.
func TestFactoryRestackConflictPromptMergesNotRebases(t *testing.T) {
	f := newRestackFixture(t)
	newHead := f.repairNeed(func() { setLine(t, f.work, "line 10", "line 10 need") })
	f.restacked()
	item := f.schedule()
	e := f.lastEffect(item)
	if e.Kind != "implement" {
		t.Fatalf("the conflicted restack derived %+v", e)
	}
	prompt, err := BuildFactoryPrompt(item, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"git merge " + newHead, "Always merge", "never rebase", "never force-push", "descend", "Do not push"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, prompt)
		}
	}
	for _, banned := range []string{"git rebase --onto", "continue the rebase"} {
		if strings.Contains(prompt, banned) {
			t.Errorf("the prompt still says %q:\n%s", banned, prompt)
		}
	}
}

// publishingEffects answers the publish step with the real git and observes the
// checkout the way the real adapter does, so a recovery runs against evidence.
type publishingEffects struct {
	*restackEffects
	r *repairFixture
}

func (e *publishingEffects) Observe(ctx context.Context, i FactoryItem) (FactoryObservation, error) {
	o, err := e.restackEffects.Observe(ctx, i)
	o.HeadSHA = gitText(e.r.t, e.r.depWork, "rev-parse", "HEAD")
	o.TreeSHA = gitText(e.r.t, e.r.depWork, "rev-parse", "HEAD^{tree}")
	o.RemoteHead = e.r.pushed(i.Branch)
	o.Dirty = gitText(e.r.t, e.r.depWork, "status", "--porcelain") != ""
	return o, err
}

func (e *publishingEffects) Execute(ctx context.Context, i FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	if effect.Kind != "publish" {
		return e.restackEffects.Execute(ctx, i, effect)
	}
	head, tree, err := e.r.g.Publish(ctx, i, *effect.Worker, factoryPublishExpected(i))
	if err != nil {
		return FactoryOutcome{}, errors.Join(ErrFactoryUncertain, err)
	}
	return FactoryOutcome{EffectID: effect.ID, Confirmed: true, HeadSHA: head, TreeSHA: tree}, nil
}

// stuckAtUncertainPublish is item 0d2814 as the journal held it: the repair's
// head is in the checkout, the publish of it ended uncertain, and the decision
// is the recovery the person is looking at.
func (r *repairFixture) stuckAtUncertainPublish(head string) FactoryItem {
	t := r.t
	t.Helper()
	r.effects.fixedBase = false
	pe := &publishingEffects{restackEffects: r.effects, r: r}
	r.ctrl.effects = pe
	saved, err := r.store.Update(r.dep.ID, "stuck", r.dep.Version, json.RawMessage(`{"stuck":true}`), func(dst *FactoryItem) error {
		dst.Rounds = append(dst.Rounds, FactoryRound{Number: 2, ApprovalRevision: 1, BaseSHA: r.needAt, HeadSHA: head, ImplementEffectID: "implement-2", StartedAt: r.now})
		dst.Effects = append(dst.Effects,
			FactoryEffect{ID: "implement-2", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 2, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-2", Confirmed: true}},
			FactoryEffect{ID: "publish-2", Kind: "publish", Status: "uncertain", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &r.worker, ExpectedHead: head},
		)
		factoryDecision(dst, "recovery", "factory effect outcome uncertain: publish: factory: push outcome uncertain: push: exit status 1", r.now)
		return nil
	}, r.now)
	if err != nil {
		t.Fatalf("journal the stuck publish: %v", err)
	}
	r.dep = saved
	return saved
}

// TestFactoryRecoveryRepublishesARewrittenHeadWithTheLease walks the item the
// way its person does: a retry is refused while the publish is uncertain, the
// recovery reads the remote and settles the publish as not landed, and the
// retry then publishes the rewritten head through the leased path.
func TestFactoryRecoveryRepublishesARewrittenHeadWithTheLease(t *testing.T) {
	ctx := context.Background()
	r := newRepairFixture(t)
	head := r.rewrite()
	item := r.stuckAtUncertainPublish(head)

	_, err := r.ctrl.Command(ctx, item.ID, FactoryCommand{Kind: "retry", RequestID: "early-retry", ExpectedVersion: item.Version, DecisionID: item.Decision.ID, Reason: "try again"})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a retry over an uncertain publish was not refused: %v", err)
	}

	item, err = r.ctrl.Command(ctx, item.ID, FactoryCommand{Kind: "recover", RequestID: "recover", ExpectedVersion: item.Version})
	if err != nil {
		t.Fatal(err)
	}
	last := r.lastEffect(item)
	if last.Kind != "publish" || last.Status != "completed" || last.Outcome == nil || !strings.Contains(last.Outcome.Error, "publish did not land") {
		t.Fatalf("the recovery left the publish %+v", last)
	}
	if item.Decision == nil || item.Decision.Kind != "worker_failed" {
		t.Fatalf("the settled publish raised %+v, want a decision the person can retry", item.Decision)
	}
	if r.pushed(item.Branch) != r.depAt {
		t.Fatalf("recovering moved the remote to %q", r.pushed(item.Branch))
	}

	item, err = r.ctrl.Command(ctx, item.ID, FactoryCommand{Kind: "retry", RequestID: "retry", ExpectedVersion: item.Version, DecisionID: item.Decision.ID, Reason: "publish the repair"})
	if err != nil {
		t.Fatalf("retry after recovery: %v", err)
	}
	item = startScheduled(t, r.ctrl, r.store, item.ID)
	last = r.lastEffect(item)
	if last.Kind != "publish" || last.Status != "completed" || last.Outcome == nil || last.Outcome.Error != "" || last.Outcome.HeadSHA != head {
		t.Fatalf("the retry did not publish the repair: %+v (decision %+v)", last, item.Decision)
	}
	if r.pushed(item.Branch) != head {
		t.Fatalf("the remote is at %q, want the repair %q", r.pushed(item.Branch), head)
	}
	if !r.push.leased() {
		t.Fatalf("the retry replayed a plain push: %v", r.push.pushes)
	}
	if item.PRs[len(item.PRs)-1].HeadSHA != head {
		t.Fatalf("the pull request records %q, want %q", item.PRs[len(item.PRs)-1].HeadSHA, head)
	}
}

// TestFactoryRecoveryLeavesAForeignRemoteUncertain keeps the settling honest: a
// remote that holds neither the published head nor the repair is someone
// else's work, and a recovery does not read that as "the push did not land".
func TestFactoryRecoveryLeavesAForeignRemoteUncertain(t *testing.T) {
	ctx := context.Background()
	r := newRepairFixture(t)
	head := r.rewrite()
	item := r.stuckAtUncertainPublish(head)
	r.someoneElsePushes()

	item, err := r.ctrl.Command(ctx, item.ID, FactoryCommand{Kind: "recover", RequestID: "recover", ExpectedVersion: item.Version})
	if err != nil {
		t.Fatal(err)
	}
	if last := r.lastEffect(item); last.Status == "completed" {
		t.Fatalf("a foreign remote settled the publish: %+v", last)
	}
	if item.Decision == nil || item.Decision.Kind != "recovery" {
		t.Fatalf("the decision is %+v, want the recovery to stay", item.Decision)
	}
}

// TestFactoryAdvanceRepublishesAFailedPublish pins the rule the retry stands
// on: a publish that definitely did not land is published again, not parked.
func TestFactoryAdvanceRepublishesAFailedPublish(t *testing.T) {
	now := time.Now().UTC()
	obs := FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, HeadSHA: "head", TreeSHA: "tree", BaseSHA: "base", ObservedAt: now}
	i := loopItem()
	i.State = "repairing"
	i.Workers = []FactoryWorker{{AgentID: "worker", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}}
	i.PRs = []FactoryPR{{Number: 1, HeadRef: i.Branch, BaseRef: "main", HeadSHA: "old", State: "open", Draft: true}}
	i.Effects = []FactoryEffect{{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "publish-1", Error: "publish did not land", Confirmed: true}}}
	_, e, err := AdvanceFactory(i, obs, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "publish" {
		t.Fatalf("a failed publish derived %+v, want a publish", e)
	}
}
