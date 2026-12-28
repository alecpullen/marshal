package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gitText(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func factoryGitFixture(t *testing.T) (*factoryGit, FactoryItem, FactoryWorker, string, string) {
	t.Helper()
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "checkout")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	base := gitText(t, work, "rev-parse", "HEAD")
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "s-1", Role: "implementer", SpawnEffectID: "spawn-1"}
	a := Agent{ID: worker.AgentID, SessionID: worker.SessionID, Project: work, SourceKind: "git", SourceRef: "repo", FactoryItemID: "item-1", FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	tr := &captureTransport{onRequest: func(method string) error {
		if method == "session/commit" {
			gitText(t, work, "add", "--", "docs/marshal-factory/item-1/plan.md", "docs/marshal-factory/item-1/spec.md")
			gitText(t, work, "commit", "-m", "seed")
		}
		return nil
	}}
	c := &Child{Transport: tr}
	r := NewRegistry(c)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	r.track(worker.SessionID, AgentPath(work))
	rt := &agentRuntime{id: worker.AgentID, root: work, sessionID: worker.SessionID, child: c, reg: r, sourceKind: "git"}
	f.runtimes[worker.AgentID] = rt
	f.sessionAgent[worker.SessionID] = worker.AgentID
	item := FactoryItem{ID: "item-1", RepoID: "repo", Branch: "marshal/factory/item-1", BaseSHA: base, Approvals: []FactoryApproval{{Plan: "line 1\n", Spec: "spec\n"}}}
	return newFactoryGit(f), item, worker, work, bare
}

func TestFactorySeedAndPublish(t *testing.T) {
	ctx := context.Background()
	t.Run("seed exact bytes and publish without force", func(t *testing.T) {
		g, item, worker, work, bare := factoryGitFixture(t)
		marker := filepath.Join(t.TempDir(), "should-not-run")
		item.Approvals[0].Plan += "$(touch " + marker + ")\n"
		head, tree, err := g.Seed(ctx, item, worker)
		if err != nil {
			t.Fatal(err)
		}
		if head == item.BaseSHA || tree == "" {
			t.Fatalf("head=%q tree=%q", head, tree)
		}
		plan, err := os.ReadFile(filepath.Join(work, "docs/marshal-factory/item-1/plan.md"))
		if err != nil {
			t.Fatal(err)
		}
		if string(plan) != item.Approvals[0].Plan {
			t.Fatalf("plan bytes changed: %q", plan)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("plan text executed as shell command: %v", err)
		}
		ph, pt, err := g.Publish(ctx, item, worker, "")
		if err != nil {
			t.Fatal(err)
		}
		if ph != head || pt != tree || gitText(t, bare, "rev-parse", "refs/heads/"+item.Branch) != head {
			t.Fatal("published head mismatch")
		}
		if _, _, err := g.Publish(ctx, item, worker, ""); err != nil {
			t.Fatalf("uncertain push reconciliation: %v", err)
		}
	})
	t.Run("dirty initial work rejected", func(t *testing.T) {
		g, item, worker, work, _ := factoryGitFixture(t)
		if err := os.WriteFile(filepath.Join(work, "extra"), []byte("user"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := g.Seed(ctx, item, worker); err == nil {
			t.Fatal("dirty checkout seeded")
		}
	})
	t.Run("unsafe ID rejected", func(t *testing.T) {
		g, item, worker, _, _ := factoryGitFixture(t)
		item.ID = "../escape"
		item.Branch = "marshal/factory/../escape"
		if _, _, err := g.Seed(ctx, item, worker); err == nil {
			t.Fatal("unsafe ID seeded")
		}
	})
	t.Run("unexpected remote rejected", func(t *testing.T) {
		g, item, worker, _, bare := factoryGitFixture(t)
		if _, _, err := g.Seed(ctx, item, worker); err != nil {
			t.Fatal(err)
		}
		gitText(t, bare, "update-ref", "refs/heads/"+item.Branch, item.BaseSHA)
		if _, _, err := g.Publish(ctx, item, worker, ""); err == nil {
			t.Fatal("unexpected branch published")
		}
	})
}

// TestFactorySeedRefusesADirtyCheckout holds a seed to a definite refusal: it
// changed nothing, so the effect is retryable rather than uncertain, and the
// refusal names the paths git status listed (Decision 6).
func TestFactorySeedRefusesADirtyCheckout(t *testing.T) {
	g, item, worker, work, _ := factoryGitFixture(t)
	if err := os.WriteFile(filepath.Join(work, "unreviewed.txt"), []byte("user\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := g.Seed(context.Background(), item, worker)
	if !errors.Is(err, ErrFactoryRefused) {
		t.Fatalf("a dirty seed is not refused: %v", err)
	}
	if !strings.Contains(err.Error(), "unreviewed.txt") {
		t.Fatalf("the refusal does not name the dirty path: %v", err)
	}
	if gitText(t, work, "symbolic-ref", "--quiet", "--short", "HEAD") != "main" {
		t.Fatal("a refused seed created or switched a branch")
	}
}

// factorySeedRefusalEffects is the controller's seam for the retryability test:
// only the seed is real, so the refusal the controller classifies is the one
// factoryEffects produces. The other effects are stubs.
type factorySeedRefusalEffects struct{ seed FactoryEffects }

func (f *factorySeedRefusalEffects) Observe(_ context.Context, i FactoryItem) (FactoryObservation, error) {
	// The first item's worker holds the dispatch slot until the item is asked
	// to stop; the second item has no worker at all.
	live := len(i.Workers) > 0 && !i.Workers[0].Parked && i.State != "stopping"
	return FactoryObservation{RuntimeKnown: true, TurnIdle: !live, ActiveWorkKnown: true, WorkIdle: !live}, nil
}

func (f *factorySeedRefusalEffects) Execute(ctx context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	if e.Kind == "seed" {
		return f.seed.Execute(ctx, i, e)
	}
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	if e.Kind == "spawn" {
		out.Worker = &FactoryWorker{AgentID: "worker-" + i.ID, SessionID: "session-" + i.ID, Role: e.WorkerRole, SpawnEffectID: e.ID}
	}
	return out, nil
}

// TestFactoryRefusedSeedIsRetryable proves a refused seed does not block the
// queue the way an uncertain outcome does: its effect is completed with an
// error, the decision is worker_failed, and the next item is dispatched once
// the refused one is stopped.
func TestFactoryRefusedSeedIsRetryable(t *testing.T) {
	ctx := context.Background()
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "checkout")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	base := gitText(t, work, "rev-parse", "HEAD")
	// The session's own untracked file is what makes the seed refuse.
	if err := os.WriteFile(filepath.Join(work, "unreviewed.txt"), []byte("user\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(func() { fleet.Close() })
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	first, err := s.Create(factoryReq(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "s-1", Role: "implementer", SpawnEffectID: "spawn-1"}
	if err := ws.PutAgent(Agent{ID: worker.AgentID, SessionID: worker.SessionID, Project: work, SourceKind: "git", SourceRef: "repo", FactoryItemID: first.ID, FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}); err != nil {
		t.Fatal(err)
	}
	fleet.runtimes[worker.AgentID] = &agentRuntime{id: worker.AgentID, root: work, sessionID: worker.SessionID, sourceKind: "git"}
	fleet.sessionAgent[worker.SessionID] = worker.AgentID
	first, err = s.Update(first.ID, "prepare-seed", first.Version, json.RawMessage(`{"kind":"prepare"}`), func(dst *FactoryItem) error {
		dst.State = "preparing"
		dst.BaseSHA = base
		dst.Branch = "marshal/factory/" + dst.ID
		req := factoryReq()
		req.Config.TargetBranch = "main"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = []FactoryEffect{{ID: "spawn-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: "spawn-1", Confirmed: true, Worker: &worker}}}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	secondReq := factoryReq()
	secondReq.RequestID = "create-second"
	second, err := s.Create(secondReq, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	second, err = s.Update(second.ID, "queue-second", second.Version, json.RawMessage(`{"kind":"queue"}`), func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.BaseSHA = "base"
		dst.Branch = "marshal/factory/" + dst.ID
		dst.ApprovedAt = time.Now()
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	effects := &factorySeedRefusalEffects{seed: NewFactoryEffects(fleet)}
	c := NewFactoryController(s, effects, time.Now)
	c.admitAfterRecovery()
	if err := c.tick(ctx); err != nil {
		t.Fatal(err)
	}
	refused, err := s.Get(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	last := refused.Effects[len(refused.Effects)-1]
	if last.Kind != "seed" || last.Status != "completed" || last.Outcome == nil || !strings.Contains(last.Outcome.Error, "unreviewed.txt") {
		t.Fatalf("refused seed is not a completed failure: %+v", last)
	}
	if refused.Decision == nil || refused.Decision.Kind != "worker_failed" {
		t.Fatalf("refused seed is not actionable: %+v", refused.Decision)
	}
	// The refused item's worker still holds the only lane, so the next item
	// records nothing new and no worker is made for it (spec §3.1).
	if err := c.tick(ctx); err != nil {
		t.Fatal(err)
	}
	waiting, err := s.Get(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting.Workers) != 0 {
		t.Fatalf("the queue started behind a live item: %+v", waiting.Workers)
	}
	if len(waiting.Effects) != 0 {
		t.Fatalf("the next item recorded work while the only lane was held: %+v", waiting.Effects)
	}
	if _, err := c.Command(ctx, first.ID, FactoryCommand{RequestID: "stop-refused", Kind: "stop", ExpectedVersion: refused.Version}); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 6; n++ {
		if err := c.tick(ctx); err != nil {
			t.Fatal(err)
		}
		if waiting, err = s.Get(second.ID); err != nil {
			t.Fatal(err)
		}
		// The waiting item starts on the tick the stop parks the worker, and
		// the first item becomes stopped on the tick after it: wait for both.
		ending, err := s.Get(first.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(waiting.Workers) > 0 && ending.State == "stopped" {
			break
		}
	}
	stopped, err := s.Get(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.State != "stopped" {
		t.Fatalf("the refused item was not stopped: %s", stopped.State)
	}
	if len(waiting.Workers) != 1 || len(waiting.Effects) == 0 || waiting.Effects[0].Kind != "spawn" || waiting.Effects[0].Status != "completed" {
		t.Fatalf("the next item was not dispatched: effects %+v, workers %+v", waiting.Effects, waiting.Workers)
	}
}

// TestPublishIntegrationBaseRefusesAForeignMove proves the integration branch
// is never overwritten by a push the factory did not make (spec §4.3, R6): a
// branch that is new is pushed plainly, one the factory published before is
// pushed with a lease on the recorded base, and any other remote commit is a
// foreign move the publish refuses with an error naming the branch, leaving the
// remote unchanged.
func TestPublishIntegrationBaseRefusesAForeignMove(t *testing.T) {
	ctx := context.Background()
	g, item, _, work, bare := factoryGitFixture(t)
	branch := factoryIntegrationBranch(item.ID)

	// Someone else's commit is on the integration branch, which the factory
	// has never published.
	gitText(t, work, "checkout", "-B", "foreign-work", "main")
	if err := os.WriteFile(filepath.Join(work, "foreign.txt"), []byte("someone else's work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "foreign.txt")
	gitText(t, work, "commit", "-m", "someone else's commit")
	foreign := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "push", "origin", "foreign-work:refs/heads/"+branch)
	gitText(t, work, "checkout", "main")

	err := g.publishIntegrationBase(ctx, work, item, branch, item.BaseSHA, Credential{})
	if err == nil {
		t.Fatal("a foreign move of the integration branch was overwritten")
	}
	if !strings.Contains(err.Error(), branch) {
		t.Fatalf("the refusal does not name the branch %s: %v", branch, err)
	}
	if got := gitText(t, bare, "rev-parse", "refs/heads/"+branch); got != foreign {
		t.Fatalf("the refused publish moved the remote branch from %s to %s", foreign, got)
	}

	// The remote holds the base the journal records: the publish pushes with a
	// lease on that base. The local head does not descend from it, so a plain
	// push would be refused — a successful publish proves the lease was on the
	// recorded base.
	item.BaseSHA = foreign
	gitText(t, work, "checkout", "-B", "factory-work", "main")
	if err := os.WriteFile(filepath.Join(work, "base.txt"), []byte("the recorded base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "base.txt")
	gitText(t, work, "commit", "-m", "the integration base")
	pushed := gitText(t, work, "rev-parse", "HEAD")
	if err := g.publishIntegrationBase(ctx, work, item, branch, pushed, Credential{}); err != nil {
		t.Fatalf("a publish on the recorded base: %v", err)
	}
	if got := gitText(t, bare, "rev-parse", "refs/heads/"+branch); got != pushed {
		t.Fatalf("the leased publish left the integration branch at %s, want %s", got, pushed)
	}
}

// factoryCancelAfterCommand swaps the runner's exec seam so the first git
// command whose args hold token cancels ctx right after the command returns.
// It cancels at an exact command instead of racing a timeout, and the cleanup
// Restack and MergeTarget run afterwards still reaches real git: the seam runs
// git itself and never checks ctx.
func factoryCancelAfterCommand(t *testing.T, fleet *Fleet, cancel context.CancelFunc, token string) {
	t.Helper()
	runner := fleet.git
	prev := runner.exec
	runner.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		cmd := exec.Command(runner.bin, args...)
		cmd.Dir = dir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		for _, a := range args {
			if a == token {
				cancel()
				break
			}
		}
		return out, err
	}
	t.Cleanup(func() { runner.exec = prev })
}

// TestRestackAbortsCleanlyWhenContextCancelled proves a cancelled restack
// still aborts its conflicting rebase: the abort runs on a detached context,
// so no .git/rebase-merge is left behind and the checkout stays clean on the
// item's branch.
func TestRestackAbortsCleanlyWhenContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}

	// The dependent adds a file the need also adds, so the rebase conflicts.
	if err := os.WriteFile(filepath.Join(f.depWork, "conflict.txt"), []byte("dependent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, f.depWork, "add", "conflict.txt")
	gitText(t, f.depWork, "commit", "-m", "the dependent's file")
	newBase := f.onNeedBranch(func() {
		if err := os.WriteFile(filepath.Join(f.work, "conflict.txt"), []byte("need\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})

	factoryCancelAfterCommand(t, f.fleet, cancel, "rebase")
	head, tree, conflicts, err := g.Restack(ctx, f.dep, worker, f.needAt, newBase)
	if err == nil {
		t.Fatal("a cancelled restack reported success")
	}
	if head != "" || tree != "" || len(conflicts) != 0 {
		t.Fatalf("a cancelled restack reported head=%q tree=%q conflicts=%q", head, tree, conflicts)
	}
	if _, statErr := os.Stat(filepath.Join(f.depWork, ".git", "rebase-merge")); !os.IsNotExist(statErr) {
		t.Fatalf("a cancelled restack left .git/rebase-merge: %v", statErr)
	}
	if status := gitText(t, f.depWork, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("a cancelled restack left the checkout dirty: %q", status)
	}
	if got := gitText(t, f.depWork, "symbolic-ref", "--quiet", "--short", "HEAD"); got != f.dep.Branch {
		t.Fatalf("a cancelled restack left the checkout on %q, want %q", got, f.dep.Branch)
	}
}

// TestAbortWaitsForTheIndexLock proves an abort that meets another git
// command's index lock tries again: the conflicting restack's first
// rebase --abort fails on a real .git/index.lock, which the test removes after
// that attempt, and the checkout still ends clean on the item's branch.
func TestAbortWaitsForTheIndexLock(t *testing.T) {
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}

	if err := os.WriteFile(filepath.Join(f.depWork, "conflict.txt"), []byte("dependent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, f.depWork, "add", "conflict.txt")
	gitText(t, f.depWork, "commit", "-m", "the dependent's file")
	oldHead := gitText(t, f.depWork, "rev-parse", "HEAD")
	newBase := f.onNeedBranch(func() {
		if err := os.WriteFile(filepath.Join(f.work, "conflict.txt"), []byte("need\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})

	runner := f.fleet.git
	prev := runner.exec
	lock := filepath.Join(f.depWork, ".git", "index.lock")
	aborts := 0
	runner.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		cmd := exec.Command(runner.bin, args...)
		cmd.Dir = dir
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		has := func(want string) bool {
			for _, a := range args {
				if a == want {
					return true
				}
			}
			return false
		}
		if has("rebase") && has("--onto") {
			// The rebase has stopped mid-flight: take the lock the abort needs.
			if werr := os.WriteFile(lock, []byte("held\n"), 0o644); werr != nil {
				t.Errorf("write index.lock: %v", werr)
			}
		}
		if has("rebase") && has("--abort") {
			aborts++
			if aborts == 1 {
				if rerr := os.Remove(lock); rerr != nil {
					t.Errorf("remove index.lock: %v", rerr)
				}
			}
		}
		return out, err
	}
	t.Cleanup(func() { runner.exec = prev })

	_, _, conflicts, err := g.Restack(context.Background(), f.dep, worker, f.needAt, newBase)
	if err != nil {
		t.Fatalf("a conflicting restack after the lock cleared: %v", err)
	}
	if len(conflicts) == 0 {
		t.Fatal("a conflicting restack reported no conflicts")
	}
	if aborts < 2 {
		t.Fatalf("rebase --abort ran %d times, want at least 2", aborts)
	}
	if _, statErr := os.Stat(filepath.Join(f.depWork, ".git", "rebase-merge")); !os.IsNotExist(statErr) {
		t.Fatalf("the aborted restack left .git/rebase-merge: %v", statErr)
	}
	if status := gitText(t, f.depWork, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("the aborted restack left the checkout dirty: %q", status)
	}
	if got := gitText(t, f.depWork, "symbolic-ref", "--quiet", "--short", "HEAD"); got != f.dep.Branch {
		t.Fatalf("the aborted restack left the checkout on %q, want %q", got, f.dep.Branch)
	}
	if got := gitText(t, f.depWork, "rev-parse", "HEAD"); got != oldHead {
		t.Fatalf("the aborted restack left HEAD at %s, want %s", got, oldHead)
	}
}

// TestAbortGivesUpWhenTheLockStays proves abort returns within its context when
// the index lock never clears, and never removes a lock it does not own.
func TestAbortGivesUpWhenTheLockStays(t *testing.T) {
	dir := t.TempDir()
	mustGit(t, dir, "init", "--initial-branch=main")
	mustGit(t, dir, "config", "user.email", "test@example.com")
	mustGit(t, dir, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "conflict.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", "conflict.txt")
	mustGit(t, dir, "commit", "-m", "base")
	mustGit(t, dir, "checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(dir, "conflict.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", "conflict.txt")
	mustGit(t, dir, "commit", "-m", "feature")
	mustGit(t, dir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(dir, "conflict.txt"), []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", "conflict.txt")
	mustGit(t, dir, "commit", "-m", "main")
	mustGit(t, dir, "checkout", "feature")
	conflict := exec.Command("git", "rebase", "main")
	conflict.Dir = dir
	if err := conflict.Run(); err == nil {
		t.Fatal("the fixture rebase did not conflict")
	}
	lock := filepath.Join(dir, ".git", "index.lock")
	if err := os.WriteFile(lock, []byte("held\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runner, err := newGitRunner()
	if err != nil {
		t.Fatal(err)
	}
	g := newFactoryGit(&Fleet{git: runner})
	ctx, cancel := context.WithTimeout(context.Background(), factoryGitAbortRetry+100*time.Millisecond)
	defer cancel()
	start := time.Now()
	g.abort(ctx, dir, "rebase")
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("abort took %v to give up", elapsed)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatalf("abort removed the lock file: %v", err)
	}
}

// TestAbortDoesNotRepeatAnotherFailure proves an abort that fails for a reason
// other than the index lock ends after one attempt.
func TestAbortDoesNotRepeatAnotherFailure(t *testing.T) {
	calls := 0
	runner := &gitRunner{
		bin: "git",
		exec: func(dir string, env []string, args ...string) ([]byte, error) {
			calls++
			return []byte("fatal: No rebase in progress?\n"), errors.New("exit status 128")
		},
	}
	g := newFactoryGit(&Fleet{git: runner})
	g.abort(context.Background(), "/tmp/checkout", "rebase")
	if calls != 1 {
		t.Fatalf("abort ran git %d times, want 1", calls)
	}
}

// TestMergeTargetAbortsCleanlyWhenContextCancelled proves a cancelled target
// merge still aborts: no MERGE_HEAD is left behind and the checkout stays
// clean on the item's branch.
func TestMergeTargetAbortsCleanlyWhenContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}

	// The dependent commits a file the target also adds, so the merge conflicts.
	if err := os.WriteFile(filepath.Join(f.depWork, "conflict.txt"), []byte("dependent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, f.depWork, "add", "conflict.txt")
	gitText(t, f.depWork, "commit", "-m", "the dependent's file")
	head := gitText(t, f.depWork, "rev-parse", "HEAD")
	// The target commit lives on the need's branch, so restackHave finds it
	// with the branch fetch before the merge is tried.
	target := f.onNeedBranch(func() {
		if err := os.WriteFile(filepath.Join(f.work, "conflict.txt"), []byte("target\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})

	factoryCancelAfterCommand(t, f.fleet, cancel, "merge")
	newHead, tree, conflicts, err := g.MergeTarget(ctx, f.dep, worker, head, target)
	if err == nil {
		t.Fatal("a cancelled merge reported success")
	}
	if newHead != "" || tree != "" || len(conflicts) != 0 {
		t.Fatalf("a cancelled merge reported head=%q tree=%q conflicts=%q", newHead, tree, conflicts)
	}
	if _, statErr := os.Stat(filepath.Join(f.depWork, ".git", "MERGE_HEAD")); !os.IsNotExist(statErr) {
		t.Fatalf("a cancelled merge left MERGE_HEAD: %v", statErr)
	}
	if status := gitText(t, f.depWork, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("a cancelled merge left the checkout dirty: %q", status)
	}
	if got := gitText(t, f.depWork, "symbolic-ref", "--quiet", "--short", "HEAD"); got != f.dep.Branch {
		t.Fatalf("a cancelled merge left the checkout on %q, want %q", got, f.dep.Branch)
	}
}

// newRestackHaveFixture builds a bare origin with a commit oldBase published
// only under a non-head ref, and a checkout cloned without it: the shape a
// restack sees when the parent branch was force-pushed or deleted.
func newRestackHaveFixture(t *testing.T) (g *factoryGit, fleet *Fleet, item FactoryItem, work, oldBase, bare string) {
	t.Helper()
	bare = newBareRepoFixture(t)
	author := filepath.Join(t.TempDir(), "author")
	gitText(t, "", "clone", bare, author)
	gitText(t, author, "config", "user.email", "test@example.com")
	gitText(t, author, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(author, "old.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, author, "add", "old.txt")
	gitText(t, author, "commit", "-m", "old base")
	oldBase = gitText(t, author, "rev-parse", "HEAD")
	gitText(t, author, "push", "origin", "HEAD:refs/keep/old")

	work = filepath.Join(t.TempDir(), "checkout")
	// init and a ref-scoped fetch rather than clone: a local clone hardlinks
	// the bare object store, which would hand the checkout oldBase too.
	gitText(t, "", "init", "--initial-branch=main", work)
	gitText(t, work, "remote", "add", "origin", bare)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	gitText(t, work, "fetch", "origin", "refs/heads/main:refs/remotes/origin/main")
	gitText(t, work, "checkout", "-B", "main", "origin/main")

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fleet = NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(func() { fleet.Close() })
	item = FactoryItem{
		ID:     "item-1",
		RepoID: "repo",
		Branch: "marshal/factory/item-1",
		Approvals: []FactoryApproval{{
			Revision: 1,
			Config:   FactoryConfig{TargetBranch: "main"},
		}},
	}
	return newFactoryGit(fleet), fleet, item, work, oldBase, bare
}

// TestRestackHaveFallsBackToDirectSHAFetch proves a base missing from its
// branch is still fetched when origin accepts a commit by its full SHA.
func TestRestackHaveFallsBackToDirectSHAFetch(t *testing.T) {
	ctx := context.Background()
	g, _, item, work, oldBase, bare := newRestackHaveFixture(t)
	if _, err := exec.Command("git", "-C", work, "cat-file", "-e", oldBase+"^{commit}").CombinedOutput(); err == nil {
		t.Fatal("the fixture's checkout already holds oldBase")
	}
	gitText(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true")
	if err := g.restackHave(ctx, work, item, Credential{}, oldBase); err != nil {
		t.Fatalf("restackHave with a direct SHA fetch: %v", err)
	}
	if _, err := exec.Command("git", "-C", work, "cat-file", "-e", oldBase+"^{commit}").CombinedOutput(); err != nil {
		t.Fatalf("the direct SHA fetch did not bring oldBase into the checkout: %v", err)
	}
}

// TestRestackHaveFallsBackToLocalMirror proves a base origin no longer
// advertises and refuses by SHA is still fetched from the local bridge
// mirror, whose temp ref makes a plain upload-pack transfer it.
func TestRestackHaveFallsBackToLocalMirror(t *testing.T) {
	ctx := context.Background()
	g, fleet, item, work, oldBase, bare := newRestackHaveFixture(t)
	// The mirror caches oldBase while a branch on origin names it, and then
	// every advertised ref on origin that reached oldBase is removed, so no
	// ref origin advertises resolves to oldBase and a want-by-SHA is refused.
	// The mirror still holds the commit, so only the mirror fallback can
	// bring oldBase into the checkout.
	gitText(t, bare, "update-ref", "refs/heads/need", oldBase)
	if _, err := fleet.git.EnsureMirrorCapped(ctx, fleet.stateDir, bare, Credential{}, 0); err != nil {
		t.Fatal(err)
	}
	gitText(t, bare, "update-ref", "-d", "refs/heads/need")
	gitText(t, bare, "update-ref", "-d", "refs/keep/old")
	gitText(t, bare, "config", "uploadpack.allowAnySHA1InWant", "false")
	gitText(t, bare, "config", "uploadpack.allowReachableSHA1InWant", "false")
	advertised := gitText(t, bare, "for-each-ref", "--format=%(objectname)")
	if strings.Contains(advertised, oldBase) {
		t.Fatalf("origin still advertises oldBase: %q", advertised)
	}
	if _, err := exec.Command("git", "-C", work, "cat-file", "-e", oldBase+"^{commit}").CombinedOutput(); err == nil {
		t.Fatal("the fixture's checkout already holds oldBase")
	}
	// A current git client speaking protocol v2 still asks for an object no
	// advertised ref names; pin this checkout to v0 so origin refuses oldBase
	// by SHA the way the reported server does.
	gitText(t, work, "config", "protocol.version", "0")
	// Origin refuses oldBase by SHA, so the direct-SHA fallback cannot pass
	// and only the mirror fallback remains.
	if out, err := exec.Command("git", "-C", work, "fetch", "origin", oldBase).CombinedOutput(); err == nil {
		t.Fatalf("origin still serves oldBase by SHA: %s", out)
	}
	item.Stack = &FactoryStack{BaseBranch: "need"}

	var calls [][]string
	runner := fleet.git
	prev := runner.exec
	runner.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		cmd := exec.Command(runner.bin, args...)
		cmd.Dir = dir
		cmd.Env = env
		return cmd.CombinedOutput()
	}
	t.Cleanup(func() { runner.exec = prev })

	if err := g.restackHave(ctx, work, item, Credential{}, oldBase); err != nil {
		t.Fatalf("restackHave with the local mirror fallback: %v", err)
	}
	if _, err := exec.Command("git", "-C", work, "cat-file", "-e", oldBase+"^{commit}").CombinedOutput(); err != nil {
		t.Fatalf("the mirror fetch did not bring oldBase into the checkout: %v", err)
	}
	// The fetch that brought oldBase in came from the mirror through the
	// short-lived ref, not from origin.
	mirror := fleet.mirrorDirForSource(item.RepoID)
	fetchedFromMirror := false
	for _, args := range calls {
		line := strings.Join(args, " ")
		if strings.Contains(line, " fetch ") && strings.Contains(line, mirror) &&
			strings.Contains(line, "refs/marshal-fetch/") {
			fetchedFromMirror = true
		}
	}
	if !fetchedFromMirror {
		t.Fatalf("restackHave did not fetch oldBase from the local mirror: %q", calls)
	}
	// The temp ref is cleaned up, so the mirror is left as it was.
	refs := gitText(t, mirror, "for-each-ref", "--format=%(refname)", "refs/marshal-fetch/")
	if refs != "" {
		t.Fatalf("the mirror fallback left temp refs: %q", refs)
	}
}

// TestRestackHaveRejectsInvalidSHA proves a value that is not a full commit
// name is never passed to a fetch and fails cleanly.
func TestRestackHaveRejectsInvalidSHA(t *testing.T) {
	ctx := context.Background()
	g, fleet, item, work, _, bare := newRestackHaveFixture(t)
	item.Approvals = nil
	// A mirror the fallback could read makes its guard observable: no git
	// command runs in the mirror with a value that is not a full commit name.
	if _, err := fleet.git.EnsureMirrorCapped(ctx, fleet.stateDir, bare, Credential{}, 0); err != nil {
		t.Fatal(err)
	}
	mirror := fleet.mirrorDirForSource(item.RepoID)
	invalid := "not-a-commit"
	type call struct {
		dir  string
		args []string
	}
	var calls []call
	runner := fleet.git
	prev := runner.exec
	runner.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		calls = append(calls, call{dir: dir, args: append([]string(nil), args...)})
		cmd := exec.Command(runner.bin, args...)
		cmd.Dir = dir
		cmd.Env = env
		return cmd.CombinedOutput()
	}
	t.Cleanup(func() { runner.exec = prev })

	if err := g.restackHave(ctx, work, item, Credential{}, invalid); err == nil {
		t.Fatal("restackHave accepted a value that is not a commit")
	}
	for _, c := range calls {
		if c.dir == mirror {
			for _, a := range c.args {
				if strings.Contains(a, invalid) {
					t.Fatalf("the mirror ran git with the invalid revision: %q", c.args)
				}
			}
		}
		for _, a := range c.args {
			if a == "fetch" && strings.Contains(strings.Join(c.args, " "), invalid) {
				t.Fatalf("a fetch ran with the invalid revision: %q", c.args)
			}
		}
	}
}

// restackImplementer is the worker whose checkout the dependent's restack runs
// in.
func restackImplementer() FactoryWorker {
	return FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
}

// mergeAdvancedBase rewrites the dependent's branch into the shape an
// implementer leaves after resolving an earlier conflict by merging its base:
// base → own commit → merge of an advanced base → own commit. It answers the
// base the branch was cut from and the branch's head.
func mergeAdvancedBase(t *testing.T, f *restackFixture) (oldBase, head string) {
	t.Helper()
	oldBase = f.needAt
	// An advanced base the branch merges: the need moves a line the dependent
	// did not touch, so it cannot conflict with the dependent's own work.
	moved := f.onNeedBranch(func() { setLine(t, f.work, "line 12 need", "line 12 need moved") })
	gitText(t, f.depWork, "fetch", "origin", f.need.Branch)
	gitText(t, f.depWork, "merge", "--no-ff", "--no-edit", "-m", "Merge "+moved+" into "+f.dep.Branch, moved)
	// A second own commit after the merge.
	setLine(t, f.depWork, "line 5", "line 5 dependent after the merge")
	gitText(t, f.depWork, "add", "-A")
	gitText(t, f.depWork, "commit", "-m", "the dependent's own work after the merge")
	gitText(t, f.depWork, "push", "origin", f.dep.Branch)
	return oldBase, gitText(t, f.depWork, "rev-parse", "HEAD")
}

// factoryFailsRebase swaps the git seam for one that runs real git except a
// rebase that would replay onto a new base, which fails as git exit 1 with
// stderr and the edit applied to the checkout first. Every other command runs
// real git through the same seam.
func factoryFailsRebase(t *testing.T, fleet *Fleet, stderr string, edit func(dir string)) {
	t.Helper()
	runner := fleet.git
	prev := runner.exec
	runner.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		for n := 0; n+1 < len(args); n++ {
			if args[n] == "rebase" && args[n+1] == "--onto" {
				if edit != nil {
					edit(dir)
				}
				return []byte(stderr), errors.New("exit status 1")
			}
		}
		cmd := exec.Command(runner.bin, args...)
		cmd.Dir = dir
		cmd.Env = env
		return cmd.CombinedOutput()
	}
	t.Cleanup(func() { runner.exec = prev })
}

// TestRestackMergedBranchTakesTheMergePath is the acceptance branch shape: a
// branch cut from its base with its own commit, then a merge of an advanced
// base, then its own commit, restacked onto a newer base that conflicts with
// its own commit. It is not rebased: the merge path names the dependent's own
// conflict path, not a path the base changed, and leaves the branch as it was.
func TestRestackMergedBranchTakesTheMergePath(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := restackImplementer()

	oldBase, depHead := mergeAdvancedBase(t, f)
	newBase := f.repairNeed(func() { setLine(t, f.work, "line 10", "line 10 need") })

	_, _, conflicts, err := g.Restack(ctx, f.dep, worker, oldBase, newBase)
	var off *factoryRestackOffBase
	if !errors.As(err, &off) {
		t.Fatalf("restack of a branch that merged its base = %v (conflicts %q), want the merge path", err, conflicts)
	}
	if !off.Merged || off.OldBase != oldBase {
		t.Fatalf("the merge path is %+v, want a merged branch off %s", off, oldBase)
	}
	if len(off.Paths) != 1 || off.Paths[0] != "f.txt" {
		t.Fatalf("the merge conflicts in %v, want only the dependent's own file", off.Paths)
	}
	if got := gitText(t, f.depWork, "rev-parse", "HEAD"); got != depHead {
		t.Fatalf("the restack rewrote the branch to %s, want it left at %s", got, depHead)
	}
}

// TestRestackLinearBranchStillRebases proves a branch with no merge commit in
// its own commits is still rebased onto the new base.
func TestRestackLinearBranchStillRebases(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := restackImplementer()

	newBase := f.onNeedBranch(func() { setLine(t, f.work, "line 18", "line 18 need") })
	head, _, conflicts, err := g.Restack(ctx, f.dep, worker, f.needAt, newBase)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("a linear branch restack = head %q conflicts %q err %v, want a clean rebase", head, conflicts, err)
	}
	if parents := strings.Fields(gitText(t, f.depWork, "rev-list", "--parents", "-n", "1", head)); len(parents) != 2 || parents[1] != newBase {
		t.Fatalf("the rebased head %s has parents %v, want %s alone", head, parents, newBase)
	}
}

// TestFactoryRestackMergedBranchGoesToTheImplementer is the live loop: a branch
// that merged an advanced base is restacked onto a newer base that conflicts
// with its own commit. The restack settles as the conflict the implementer must
// merge, naming the dependent's own path, never uncertain and never rebased.
func TestFactoryRestackMergedBranchGoesToTheImplementer(t *testing.T) {
	f := newRestackFixture(t)
	mergeAdvancedBase(t, f)
	newHead := f.repairNeed(func() { setLine(t, f.work, "line 10", "line 10 need") })

	item := f.restacked()
	last := f.lastEffect(item)
	if last.Kind != "restack" || last.Status != "completed" || last.Outcome == nil || last.Outcome.BaseSHA != newHead || !last.Outcome.Confirmed {
		t.Fatalf("the restack is %+v, want a definite conflict naming %s", last, newHead)
	}
	if !strings.Contains(last.Outcome.Error, "f.txt") {
		t.Fatalf("the conflict does not name the dependent's file: %q", last.Outcome.Error)
	}
	if item.Decision != nil {
		t.Fatalf("a merged branch's restack raised a decision: %+v", item.Decision)
	}
	if !factoryHistoryHas(item, "restack_conflict") {
		t.Fatalf("no restack_conflict event: %+v", item.History)
	}
	for _, ev := range item.History {
		if ev.Kind == "recovery" {
			t.Fatalf("the restack was journalled uncertain: %+v", ev)
		}
	}
	item = f.schedule()
	e := f.lastEffect(item)
	if e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("derived %+v (decision %+v), want the implementer's merge", e, item.Decision)
	}
	prompt, err := BuildFactoryPrompt(item, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"git merge " + newHead, "f.txt", "conflicts in", "never rebase"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the repair's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestRestackFailedRebaseWithNothingUnmergedTakesTheMergePath proves a rebase
// that failed with no unmerged path and left the checkout clean at the head it
// read before the rebase is not uncertain: the branch takes the new base by a
// merge, with the paths merge-tree finds.
func TestRestackFailedRebaseWithNothingUnmergedTakesTheMergePath(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := restackImplementer()
	newBase := f.repairNeed(func() { setLine(t, f.work, "line 10", "line 10 need") })
	factoryFailsRebase(t, f.fleet, "fatal: untracked working tree files would be overwritten\n", nil)

	head, tree, conflicts, err := g.Restack(ctx, f.dep, worker, f.needAt, newBase)
	var off *factoryRestackOffBase
	if !errors.As(err, &off) {
		t.Fatalf("a failed rebase with nothing unmerged = head %q tree %q conflicts %q err %v, want the merge path", head, tree, conflicts, err)
	}
	if off.Merged || off.OldBase != f.needAt {
		t.Fatalf("the merge path is %+v, want the branch off %s", off, f.needAt)
	}
	if len(off.Paths) != 1 || off.Paths[0] != "f.txt" {
		t.Fatalf("the merge conflicts in %v, want the dependent's own file", off.Paths)
	}
}

// TestFactoryRestackFailedRebaseWithNothingUnmergedGoesToTheImplementer is the
// live loop: a rebase that failed with no unmerged path and left the checkout
// clean at its recorded head derives the implementer's merge, with no recovery
// decision and nothing journalled uncertain.
func TestFactoryRestackFailedRebaseWithNothingUnmergedGoesToTheImplementer(t *testing.T) {
	f := newRestackFixture(t)
	newHead := f.repairNeed(func() { setLine(t, f.work, "line 10", "line 10 need") })
	factoryFailsRebase(t, f.fleet, "fatal: untracked working tree files would be overwritten\n", nil)

	item := f.restacked()
	last := f.lastEffect(item)
	if last.Kind != "restack" || last.Status != "completed" || last.Outcome == nil || last.Outcome.BaseSHA != newHead || !last.Outcome.Confirmed {
		t.Fatalf("the restack is %+v, want a definite conflict naming %s", last, newHead)
	}
	if !strings.Contains(last.Outcome.Error, "f.txt") {
		t.Fatalf("the conflict does not name the dependent's file: %q", last.Outcome.Error)
	}
	if item.Decision != nil {
		t.Fatalf("a failed rebase with nothing unmerged raised a decision: %+v", item.Decision)
	}
	if !factoryHistoryHas(item, "restack_conflict") {
		t.Fatalf("no restack_conflict event: %+v", item.History)
	}
	for _, ev := range item.History {
		if ev.Kind == "recovery" {
			t.Fatalf("the restack was journalled uncertain: %+v", ev)
		}
	}
	if got := f.pushed(item.Branch); got != f.depAt {
		t.Fatalf("the restack published %q, want the remote left at %q", got, f.depAt)
	}
	item = f.schedule()
	e := f.lastEffect(item)
	if e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("derived %+v (decision %+v), want the implementer's merge", e, item.Decision)
	}
	prompt, err := BuildFactoryPrompt(item, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"git merge " + newHead, "f.txt"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the repair's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestRestackFailedRebaseWithMovedHeadStaysUncertain proves a rebase that
// failed and left the head moved still yields an uncertain error, and that the
// error names a bounded, masked tail of git's stderr.
func TestRestackFailedRebaseWithMovedHeadStaysUncertain(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := restackImplementer()
	newBase := f.onNeedBranch(func() { setLine(t, f.work, "line 18", "line 18 need") })
	stderr := "fatal: early-marker " + strings.Repeat("x", 2048) + "\ncould not apply 1234567890abcdef late-marker\n"
	factoryFailsRebase(t, f.fleet, stderr, func(dir string) {
		gitText(t, dir, "commit", "--allow-empty", "-m", "the checkout moved during the failed rebase")
	})

	_, _, _, err := g.Restack(ctx, f.dep, worker, f.needAt, newBase)
	if err == nil {
		t.Fatal("a rebase that moved the head reported success")
	}
	var off *factoryRestackOffBase
	if errors.As(err, &off) {
		t.Fatalf("a moved head took the merge path: %+v", off)
	}
	for _, want := range []string{"could not apply", "late-marker", "<sha>"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the uncertain error lacks %q: %v", want, err)
		}
	}
	for _, unwanted := range []string{"early-marker", "1234567890abcdef"} {
		if strings.Contains(err.Error(), unwanted) {
			t.Errorf("the uncertain error carries %q outside the bounded masked tail: %v", unwanted, err)
		}
	}
}

// freshCommitFixture is a factoryGitFixture whose item branch is pushed to the
// bare remote at one commit, standing on the base.
func freshCommitFixture(t *testing.T) (*factoryGit, FactoryItem, string, string, string) {
	t.Helper()
	g, item, _, work, bare := factoryGitFixture(t)
	gitText(t, work, "switch", "-c", item.Branch)
	if err := os.WriteFile(filepath.Join(work, "work.txt"), []byte("work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "work.txt")
	gitText(t, work, "commit", "-m", "item work")
	head := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "push", "origin", item.Branch)
	return g, item, head, work, bare
}

func testMergedTarget(t *testing.T, mode string, want bool) {
	t.Helper()
	g, item, old, work, _ := freshCommitFixture(t)
	target := "main"
	source := target
	if mode == "other" {
		source = "other"
		gitText(t, work, "switch", "-c", source, target)
	} else if mode != "push" {
		gitText(t, work, "switch", target)
	}
	if err := os.WriteFile(filepath.Join(work, "target.txt"), []byte("change\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "target.txt")
	gitText(t, work, "commit", "-m", "another change")
	if mode != "push" {
		gitText(t, work, "push", "origin", source)
		gitText(t, work, "switch", item.Branch)
		gitText(t, work, "merge", "--no-ff", "--no-edit", source)
	}
	if mode == "edited" {
		if err := os.WriteFile(filepath.Join(work, "work.txt"), []byte("work\nextra edit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitText(t, work, "commit", "-a", "--amend", "--no-edit")
	}
	gitText(t, work, "push", "origin", item.Branch)
	newHead := gitText(t, work, "rev-parse", "HEAD")
	if got := g.MergedTarget(context.Background(), item, old, newHead, target); got != want {
		t.Fatalf("MergedTarget = %v, want %v", got, want)
	}
}

func TestMergedTargetAcceptsACleanMerge(t *testing.T)   { testMergedTarget(t, "clean", true) }
func TestMergedTargetRefusesAnEditedMerge(t *testing.T) { testMergedTarget(t, "edited", false) }
func TestMergedTargetRefusesAPushedCommit(t *testing.T) { testMergedTarget(t, "push", false) }
func TestMergedTargetRefusesAnotherBranch(t *testing.T) { testMergedTarget(t, "other", false) }

func TestFreshCommitMovesTheBranchWithTheSameTree(t *testing.T) {
	g, item, head, _, bare := freshCommitFixture(t)
	oldTree := gitText(t, bare, "rev-parse", head+"^{tree}")

	newHead, tree, err := g.FreshCommit(context.Background(), item, head, "fresh-1")
	if err != nil {
		t.Fatal(err)
	}
	if newHead == "" || newHead == head {
		t.Fatalf("new head = %q, want a new commit on top of %s", newHead, head)
	}
	if tree != oldTree {
		t.Fatalf("tree = %q, want the old head's tree %q", tree, oldTree)
	}
	if got := gitText(t, bare, "rev-parse", "refs/heads/"+item.Branch); got != newHead {
		t.Fatalf("remote branch = %q, want the new head %q", got, newHead)
	}
	if got := gitText(t, bare, "rev-parse", newHead+"^{tree}"); got != oldTree {
		t.Fatalf("new head's tree = %q, want %q", got, oldTree)
	}
	parents := strings.Fields(gitText(t, bare, "rev-list", "--parents", "-n", "1", newHead))
	if len(parents) != 2 || parents[1] != head {
		t.Fatalf("new head's parents = %v, want only %s", parents, head)
	}
	message := gitText(t, bare, "log", "-1", "--format=%B", newHead)
	if !strings.Contains(message, "Marshal-Effect: fresh-1") {
		t.Fatalf("the commit's message lacks the effect line:\n%s", message)
	}
}

func TestFreshCommitIsNotPushedTwice(t *testing.T) {
	g, item, head, _, bare := freshCommitFixture(t)
	first, firstTree, err := g.FreshCommit(context.Background(), item, head, "fresh-1")
	if err != nil {
		t.Fatal(err)
	}
	again, againTree, err := g.FreshCommit(context.Background(), item, head, "fresh-1")
	if err != nil {
		t.Fatal(err)
	}
	if again != first || againTree != firstTree {
		t.Fatalf("second call = (%q, %q), want the first answer (%q, %q)", again, againTree, first, firstTree)
	}
	if got := gitText(t, bare, "rev-parse", "refs/heads/"+item.Branch); got != first {
		t.Fatalf("remote branch = %q, want %q", got, first)
	}
	if count := gitText(t, bare, "rev-list", "--count", head+".."+first); count != "1" {
		t.Fatalf("the branch gained %s commits, want one", count)
	}
}

func TestFreshCommitRefusesAMovedBranch(t *testing.T) {
	g, item, head, work, bare := freshCommitFixture(t)
	if err := os.WriteFile(filepath.Join(work, "someone.txt"), []byte("theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "someone.txt")
	gitText(t, work, "commit", "-m", "someone else's commit")
	other := gitText(t, work, "rev-parse", "HEAD")
	gitText(t, work, "push", "origin", item.Branch)

	if _, _, err := g.FreshCommit(context.Background(), item, head, "fresh-1"); err == nil {
		t.Fatal("a branch someone else moved accepted the empty commit")
	}
	if got := gitText(t, bare, "rev-parse", "refs/heads/"+item.Branch); got != other {
		t.Fatalf("remote branch = %q, want it left on %q", got, other)
	}
}
