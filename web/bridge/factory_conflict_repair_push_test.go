package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

func (r *repairFixture) detachedPublish(divergent bool, overlap bool, status string) (FactoryItem, string) {
	t := r.t
	t.Helper()
	// The publish goes through the real adapter and controller. The simulated
	// worker is idle after the implementation effect recorded its result.
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/end_work": json.RawMessage(`{}`),
	}}
	child := &Child{Transport: tr}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(child.Stop)
	rt := r.fleet.runtimes[r.worker.AgentID]
	rt.child, rt.reg = child, NewRegistry(child)
	rt.reg.track(r.worker.SessionID, AgentPath(r.depWork))
	r.ctrl.effects = NewFactoryEffects(r.fleet)
	base, oldHead := r.depAt, r.depAt
	var seed, seedTree string
	if divergent {
		input := factorySeedFilePath(r.dep.ID, "plan.md")
		set := func(path, body string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Dir(filepath.Join(r.depWork, path)), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(r.depWork, path), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		// Record the original seed, then replay it onto the common base.
		gitText(t, r.depWork, "checkout", "--detach", r.needAt)
		spec := factorySeedFilePath(r.dep.ID, "spec.md")
		set(input, r.dep.Approvals[0].Plan)
		set(spec, r.dep.Approvals[0].Spec)
		gitText(t, r.depWork, "add", "--", input, spec)
		gitText(t, r.depWork, "commit", "-m", "initial seed")
		seed = gitText(t, r.depWork, "rev-parse", "HEAD")
		seedTree = gitText(t, r.depWork, "rev-parse", "HEAD^{tree}")
		gitText(t, r.depWork, "checkout", r.dep.Branch)
		gitText(t, r.depWork, "cherry-pick", seed)
		gitText(t, r.depWork, "push", "origin", r.dep.Branch)
		oldHead = gitText(t, r.depWork, "rev-parse", "HEAD")
		gitText(t, r.depWork, "checkout", "--detach", base)
		if overlap {
			set(input, "candidate plan\n")
			gitText(t, r.depWork, "add", "--", input)
		}
	} else {
		gitText(t, r.depWork, "checkout", "--detach", oldHead)
	}
	restackTree := gitText(t, r.depWork, "rev-parse", oldHead+"^{tree}")
	for n := 0; n < 4; n++ {
		setLine(t, r.depWork, fmt.Sprintf("line %d", n+1), fmt.Sprintf("candidate line %d", n+1))
		gitText(t, r.depWork, "add", "f.txt")
		gitText(t, r.depWork, "commit", "-m", "candidate work")
	}
	candidate := gitText(t, r.depWork, "rev-parse", "HEAD")
	tree := gitText(t, r.depWork, "rev-parse", "HEAD^{tree}")
	item, err := r.store.Update(r.dep.ID, "detached", r.dep.Version, json.RawMessage(`{}`), func(i *FactoryItem) error {
		i.PRs[len(i.PRs)-1].HeadSHA = oldHead
		i.BaseSHA = base
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: candidate, TreeSHA: tree, ImplementEffectID: "implement-detached"}}
		if divergent {
			i.Effects = append(i.Effects,
				FactoryEffect{ID: "original-seed", Kind: "seed", Status: "completed", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "original-seed", Confirmed: true, HeadSHA: seed, TreeSHA: seedTree}},
				FactoryEffect{ID: "restacked-seed", Kind: "restack", Status: "completed", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "restacked-seed", Confirmed: true, BaseSHA: base, HeadSHA: oldHead, TreeSHA: restackTree}},
			)
		}
		i.Effects = append(i.Effects,
			FactoryEffect{ID: "implement-detached", Kind: "implement", Status: "completed", WorkerRole: "implementer", Worker: &r.worker, Round: 1, ApprovalRevision: 1, ExpectedBase: base, Outcome: &FactoryOutcome{
				EffectID: "implement-detached", Confirmed: true, HeadSHA: candidate, TreeSHA: tree,
				Report: &FactoryReport{OperationID: "implement-detached", Outcome: "complete"},
			}},
			FactoryEffect{ID: "publish-detached", Kind: "publish", Status: status, WorkerRole: "implementer", Worker: &r.worker, ApprovalRevision: 1, ExpectedHead: candidate, ExpectedBase: base},
		)
		i.State = "repairing"
		if status == "uncertain" {
			factoryDecision(i, "recovery", "an arbitrary old daemon error", r.now)
		}
		return nil
	}, r.now)
	if err != nil {
		t.Fatal(err)
	}
	return item, candidate
}

func TestFactoryRecoversDetachedPublish(t *testing.T) {
	for _, tc := range []struct {
		name, refusal      string
		divergent, overlap bool
		alter              func(*repairFixture, string)
	}{
		{name: "direct descendant with an existing branch"},
		{name: "direct descendant without a branch", alter: func(r *repairFixture, _ string) { gitText(r.t, r.depWork, "branch", "-D", r.dep.Branch) }},
		{name: "restacked seed", divergent: true},
		{name: "restacked seed without its original commit", divergent: true, alter: func(r *repairFixture, _ string) {
			var seed string
			// The original seed was made on the need's head before restacking.
			// Its object is loose in this fixture, as it would be absent from
			// a fresh clone which only fetched the current delivery head.
			raw := gitText(r.t, r.depWork, "reflog", "--format=%H", "HEAD")
			for sha := range strings.SplitSeq(raw, "\n") {
				if gitText(r.t, r.depWork, "show", "-s", "--format=%s", sha) == "initial seed" {
					seed = sha
					break
				}
			}
			if seed == "" {
				r.t.Fatal("original seed not in fixture reflog")
			}
			if err := os.Remove(filepath.Join(r.depWork, ".git", "objects", seed[:2], seed[2:])); err != nil {
				r.t.Fatal(err)
			}
		}},
		{name: "dirty", refusal: "uncommitted", alter: func(r *repairFixture, _ string) { setLine(r.t, r.depWork, "line 20", "dirty") }},
		{name: "local branch changed", refusal: "local delivery branch", alter: func(r *repairFixture, candidate string) {
			gitText(r.t, r.depWork, "branch", "-f", r.dep.Branch, candidate+"~1")
		}},
		{name: "local branch held by another worktree", refusal: "another working tree", alter: func(r *repairFixture, _ string) {
			gitText(r.t, r.depWork, "worktree", "add", r.t.TempDir(), r.dep.Branch)
		}},
		{name: "overlapping seed", divergent: true, overlap: true, refusal: "seeded path"},
		{name: "remote moved", refusal: "remote branch changed", alter: func(r *repairFixture, _ string) { r.someoneElsePushes() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r := newRepairFixture(t)
			item, candidate := r.detachedPublish(tc.divergent, tc.overlap, "prepared")
			oldRemote := factoryPublishExpected(item)
			if tc.alter != nil {
				tc.alter(r, candidate)
			}
			remoteBefore := r.pushed(item.Branch)
			if err := r.ctrl.dispatch(ctx, item, *factoryLastEffect(item)); err != nil {
				t.Fatal(err)
			}
			got, err := r.store.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.refusal != "" {
				if got.Decision == nil || !strings.Contains(got.Decision.Reason, tc.refusal) {
					t.Fatalf("publication stop = %+v, want a reason containing %q", got.Decision, tc.refusal)
				}
				if tc.name == "remote moved" {
					if got.Decision.Kind != "conflict" || factoryEffectInFlight(got) {
						t.Fatalf("the moved remote did not enter ownership conflict: %+v", got.Decision)
					}
				} else if factoryStopCause(got) != "publish_failed" || !strings.HasSuffix(occurrenceFactoryWords(got), "The Factory couldn’t publish the changes") {
					t.Fatalf("the stop describes the wrong step: %q / %q", factoryStopCause(got), occurrenceFactoryWords(got))
				}
				if r.pushed(item.Branch) != remoteBefore || gitText(t, r.depWork, "rev-parse", "HEAD") != candidate || r.push.count() != 0 {
					t.Fatal("a refused recovery changed a tip")
				}
				return
			}
			last := factoryLastEffect(got)
			if got.Decision != nil || last.Status != "completed" || last.Outcome == nil || last.Outcome.HeadSHA != r.pushed(item.Branch) {
				t.Fatalf("publish did not complete: %+v, decision %+v", last, got.Decision)
			}
			if len(got.Effects) != len(item.Effects) || len(got.Rounds) != len(item.Rounds) || r.push.count() != 1 {
				t.Fatal("recovery spent another effect or round, or sent more than one push")
			}
			target := last.Outcome.HeadSHA
			gitText(t, r.depWork, "merge-base", "--is-ancestor", candidate, target)
			gitText(t, r.depWork, "merge-base", "--is-ancestor", oldRemote, target)
			if tc.divergent {
				seedPath := factorySeedFilePath(item.ID, "plan.md")
				gitText(t, r.depWork, "diff", "--exit-code", oldRemote, target, "--", seedPath)
			} else if candidate != target {
				t.Fatalf("direct recovery published %s, want %s", target, candidate)
			}
		})
	}
}

func TestFactoryReplaysDetachedPublish(t *testing.T) {
	for _, phase := range []string{"legacy uncertain", "dispatched", "prepared integration", "attached integration", "remote updated", "remote updated without runtime"} {
		t.Run(phase, func(t *testing.T) {
			ctx := context.Background()
			r := newRepairFixture(t)
			status := "dispatched"
			if phase == "legacy uncertain" {
				status = "uncertain"
			}
			item, candidate := r.detachedPublish(true, false, status)
			intent := *factoryLastEffect(item)
			var target string
			landed := strings.HasPrefix(phase, "remote updated")
			if phase == "prepared integration" || phase == "attached integration" || landed {
				co, found, err := r.g.inspectPublishRecovery(ctx, item, intent)
				if err != nil || !found {
					t.Fatalf("inspect publish = %v, %v", found, err)
				}
				p, err := r.g.preparePublishTarget(ctx, item, intent, co)
				if err != nil {
					t.Fatal(err)
				}
				target = p.Target
				if err := r.ctrl.recordPublishPreparation(item.ID, intent.ID, p); err != nil {
					t.Fatal(err)
				}
				co.preparation = p
				if phase != "prepared integration" {
					if err := r.g.attachPublishTarget(ctx, item, co); err != nil {
						t.Fatal(err)
					}
				}
				if landed {
					if err := r.g.pushPublishTarget(ctx, item, co); err != nil {
						t.Fatal(err)
					}
				}
			}
			if phase == "remote updated without runtime" {
				delete(r.fleet.runtimes, r.worker.AgentID)
				setLine(t, r.depWork, "line 20", "uncommitted after push")
			}
			if err := r.store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenFactoryStore(r.store.dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reopened.Close() })
			ctrl := NewFactoryController(reopened, r.ctrl.effects, func() time.Time { return r.now })
			t.Cleanup(func() { _ = ctrl.Quiesce() })
			if err := ctrl.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			get := func() FactoryItem {
				t.Helper()
				item, err := reopened.Get(item.ID)
				if err != nil {
					t.Fatal(err)
				}
				return item
			}
			got := get()
			last := factoryLastEffect(got)
			if !landed {
				if got.Decision != nil || last.Status != "prepared" || r.push.count() != 0 {
					t.Fatalf("replay should only requeue without a push or decision: %+v, %+v", last, got.Decision)
				}
				if err := ctrl.dispatch(ctx, got, *last); err != nil {
					t.Fatal(err)
				}
				got = get()
				last = factoryLastEffect(got)
			}
			if got.Decision != nil || got.State != "checking" || last.Status != "completed" || last.Outcome == nil || last.Outcome.Error != "" {
				t.Fatalf("replay did not proceed to checks: %+v, decision %+v, state %s", last, got.Decision, got.State)
			}
			if last.ID != intent.ID || len(got.Rounds) != len(item.Rounds) || len(got.Effects) != len(item.Effects) || r.push.count() != 1 {
				t.Fatalf("replay changed the logical effect or spent an extra push or turn: %+v; %d pushes", last, r.push.count())
			}
			if target == "" {
				target = last.Outcome.HeadSHA
			}
			if last.Outcome.HeadSHA != target || r.pushed(item.Branch) != target || got.PRs[len(got.PRs)-1].HeadSHA != target {
				t.Fatal("replay lost the prepared target or its read-back")
			}
			if phase == "remote updated without runtime" {
				if got := gitText(t, r.depWork, "diff", "HEAD"); !strings.Contains(got, "uncommitted after push") {
					t.Fatal("read-back disturbed the uncommitted checkout edits")
				}
			}
			gitText(t, r.depWork, "merge-base", "--is-ancestor", candidate, target)
			gitText(t, r.depWork, "merge-base", "--is-ancestor", factoryPublishExpected(item), target)
			ledger := occurrenceLedger{s: &Server{fleet: r.fleet, factory: &factoryAPI{store: reopened, controller: ctrl, fleet: r.fleet}}}
			for _, ask := range ledger.localRead(r.now).Asks {
				if ask.Ref.Kind == occurrenceKindFactory && ask.Thread == item.ID {
					t.Fatalf("automatic publish recovery created an occurrence: %+v", ask)
				}
			}
		})
	}
}

func TestFactoryRecoversDetachedPublishRefusesRemoteRace(t *testing.T) {
	for _, remote := range []string{"ancestor", "deleted"} {
		t.Run(remote, func(t *testing.T) {
			ctx := context.Background()
			r := newRepairFixture(t)
			item, candidate := r.detachedPublish(false, false, "prepared")
			ref := "refs/heads/" + item.Branch
			ancestor := gitText(t, r.depWork, "rev-parse", r.depAt+"^")
			r.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
				if slices.Contains(args, "push") {
					if remote == "deleted" {
						gitText(t, r.bare, "update-ref", "-d", ref)
					} else {
						gitText(t, r.bare, "update-ref", ref, ancestor, r.depAt)
					}
				}
				return r.push.run(dir, env, args...)
			}
			if err := r.ctrl.dispatch(ctx, item, *factoryLastEffect(item)); err != nil {
				t.Fatal(err)
			}
			got, _ := r.store.Get(item.ID)
			if got.Decision == nil || !strings.Contains(got.Decision.Reason, "remote branch changed") || r.push.count() != 1 {
				t.Fatalf("race did not hold publication: %+v, %d pushes", got.Decision, r.push.count())
			}
			want := ancestor
			if remote == "deleted" {
				want = ""
			}
			head, err := r.g.remoteHead(ctx, r.depWork, item.Branch, Credential{})
			if err != nil || head != want {
				t.Fatalf("racing update was overwritten: %s (%v), expected %s", head, err, want)
			}
			gitText(t, r.depWork, "merge-base", "--is-ancestor", candidate, "HEAD")
		})
	}
}

func TestFactoryRecoversDetachedPublishChecksTheIntegratedTree(t *testing.T) {
	ctx := context.Background()
	r := newRepairFixture(t)
	item, candidate := r.detachedPublish(true, false, "prepared")
	seedPath := factorySeedFilePath(item.ID, "plan.md")
	gitText(t, r.depWork, "cat-file", "-e", factoryPublishExpected(item)+":"+seedPath)
	cmd := filepath.Join(t.TempDir(), "check.sh")
	writeExecutable(t, filepath.Dir(cmd), filepath.Base(cmd), "#!/bin/sh\ntest -f "+seedPath+" && grep -q 'candidate line 1' f.txt\n")
	item.Approvals[len(item.Approvals)-1].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{cmd}}
	intent := *factoryLastEffect(item)
	var recorded *FactoryPublishPreparation
	out, err := r.ctrl.effects.(*factoryEffects).executePublish(ctx, item, intent, func(p FactoryPublishPreparation) error {
		recorded = &p
		return nil
	})
	if err != nil || out.PrePush == nil || !out.PrePush.Passed || r.push.count() != 1 || out.HeadSHA == candidate || recorded == nil || out.HeadSHA != recorded.Target {
		t.Fatalf("the check did not pass on the integrated tree before publication: %+v, %v, %d pushes", out, err, r.push.count())
	}
}

func TestFactoryRecoversDetachedPublishRetriesVerifiedOldHead(t *testing.T) {
	ctx := context.Background()
	r := newRepairFixture(t)
	item, candidate := r.detachedPublish(false, false, "prepared")
	previous := factoryPublishExpected(item)
	attempts := 0
	r.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		if slices.Contains(args, "push") {
			attempts++
			if attempts == 1 {
				return []byte("remote rejected the first attempt"), errors.New("rejected")
			}
		}
		return r.push.run(dir, env, args...)
	}
	intent := *factoryLastEffect(item)
	if err := r.ctrl.dispatch(ctx, item, intent); !errors.Is(err, errFactoryPublishRetry) {
		t.Fatalf("first dispatch = %v, want the scheduler to retry", err)
	}
	item, _ = r.store.Get(item.ID)
	prepared := *factoryLastEffect(item)
	if prepared.Status != "prepared" || prepared.PublishPreparation == nil || prepared.PublishPreparation.Target != candidate ||
		item.Decision != nil || r.pushed(item.Branch) != previous {
		t.Fatalf("first attempt did not retain its prepared target: %+v, decision %+v", prepared, item.Decision)
	}
	if err := r.ctrl.dispatch(ctx, item, prepared); err != nil {
		t.Fatal(err)
	}
	item, _ = r.store.Get(item.ID)
	last := factoryLastEffect(item)
	if item.Decision != nil || last.ID != intent.ID || last.Status != "completed" ||
		last.Outcome.HeadSHA != candidate || r.pushed(item.Branch) != candidate || attempts != 2 {
		t.Fatalf("retry did not complete the original publication: %+v, decision %+v, %d attempts", last, item.Decision, attempts)
	}
}

func TestFactoryRecoversDetachedPublishRefusesCheckoutRace(t *testing.T) {
	for _, race := range []string{"head moved after remote check", "head moved during switch", "branch deleted after attachment was prepared"} {
		t.Run(race, func(t *testing.T) {
			ctx := context.Background()
			r := newRepairFixture(t)
			item, candidate := r.detachedPublish(false, false, "prepared")
			oldRemote := r.pushed(item.Branch)
			var switchedFrom string
			remoteReads := 0
			r.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
				out, err := r.push.run(dir, env, args...)
				if race == "head moved after remote check" && slices.Contains(args, "ls-remote") {
					remoteReads++
					if remoteReads == 2 {
						gitText(t, dir, "commit", "--allow-empty", "-m", "newer detached work")
						switchedFrom = gitText(t, dir, "rev-parse", "HEAD")
					}
				}
				return out, err
			}
			if race != "head moved after remote check" {
				r.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
					if slices.Contains(args, "switch") {
						if race == "head moved during switch" {
							gitText(t, dir, "commit", "--allow-empty", "-m", "newer detached work")
							switchedFrom = gitText(t, dir, "rev-parse", "HEAD")
						} else {
							gitText(t, dir, "update-ref", "-d", "refs/heads/"+item.Branch)
						}
					}
					return r.push.run(dir, env, args...)
				}
			}
			if err := r.ctrl.dispatch(ctx, item, *factoryLastEffect(item)); err != nil {
				t.Fatal(err)
			}
			got, _ := r.store.Get(item.ID)
			if got.Decision == nil || r.push.count() != 0 || r.pushed(item.Branch) != oldRemote {
				t.Fatalf("checkout race did not hold publication: %+v, %d pushes", got.Decision, r.push.count())
			}
			switch race {
			case "head moved after remote check":
				if switchedFrom == "" || gitText(t, r.depWork, "rev-parse", "HEAD") != switchedFrom {
					t.Fatal("the newer detached candidate was displaced")
				}
			case "head moved during switch":
				if switchedFrom == "" || gitText(t, r.depWork, "rev-parse", "HEAD@{1}") != switchedFrom {
					t.Fatal("the newer detached candidate was lost")
				}
			default:
				branch, err := r.fleet.git.factoryBranchHead(ctx, r.depWork, item.Branch)
				if err != nil || branch != "" || gitText(t, r.depWork, "rev-parse", "HEAD") != candidate {
					t.Fatalf("the deleted branch was recreated or HEAD moved: %q, %v", branch, err)
				}
			}
		})
	}
}
