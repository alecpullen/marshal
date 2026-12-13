package bridge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// freshResumeCheckoutFixture is newFactorySubagentWorkerFixture with the git
// runner set in the open, so ResumeFactoryWorkerFresh confirms the retained
// checkout exactly as a daemon does. The fixture's own fleet already runs with
// the real runner: NewFleet installs one whenever git is on PATH, so every
// fresh-resume test reaches that confirmation. The others never met a
// reviewer's refusal because recoverableWorker seated a reviewer on the item's
// branch, a state the factory never creates.
type freshResumeCheckoutFixture struct {
	*factorySubagentWorkerFixture
	// bare is the fixture repository, the origin a worker's checkout is
	// cloned from.
	bare string
}

func newFreshResumeCheckoutFixture(t *testing.T) *freshResumeCheckoutFixture {
	t.Helper()
	fx := newFactorySubagentWorkerFixture(t)
	fx.f.git = testGitRunner(t)
	repo, ok := fx.f.ws.Repo("repo-1")
	if !ok {
		t.Fatal("the fixture registered no repository")
	}
	return &freshResumeCheckoutFixture{factorySubagentWorkerFixture: fx, bare: repo.URL}
}

// clone is a plain clone of the fixture repository, which is what the spawn
// path's PrepareTree cuts a worker's checkout down to.
func (fx *freshResumeCheckoutFixture) clone(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "work")
	mustGit(t, "", "clone", fx.bare, dir)
	mustGit(t, dir, "config", "user.email", "test@example.com")
	mustGit(t, dir, "config", "user.name", "Test")
	return dir
}

// candidate is the head a reviewer reviews: one commit on the item's branch,
// published to the fixture repository so a later clone can check it out.
func (fx *freshResumeCheckoutFixture) candidate(t *testing.T, item FactoryItem) string {
	t.Helper()
	dir := fx.clone(t)
	mustGit(t, dir, "checkout", "-b", item.Branch)
	if err := os.WriteFile(filepath.Join(dir, "candidate.txt"), []byte("candidate\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", "candidate.txt")
	mustGit(t, dir, "commit", "-m", "candidate")
	mustGit(t, dir, "push", "origin", item.Branch)
	return gitText(t, dir, "rev-parse", "HEAD")
}

// recoverableWorkerAt is recoverableWorker over a checkout the test seats
// itself: the agent row names project as the retained checkout, exactly as a
// worker the fleet parked or lost would.
func (fx *factorySubagentWorkerFixture) recoverableWorkerAt(t *testing.T, item FactoryItem, role, project string, bound FactoryWorker) FactoryWorker {
	t.Helper()
	worker := bound
	worker.AgentID, worker.SessionID = "a-"+role, "session-lost-"+role
	worker.Role, worker.SpawnEffectID = role, "spawn-1"
	if err := fx.f.ws.PutAgent(Agent{
		ID: worker.AgentID, Project: project, SessionID: worker.SessionID,
		SourceKind: "git",
		OwnerID:    DefaultOwnerID, Origin: OriginUI,
		FactoryItemID: item.ID, FactoryRole: role, FactorySpawnEffectID: worker.SpawnEffectID,
	}); err != nil {
		t.Fatal(err)
	}
	return worker
}

// TestResumeFactoryWorkerFreshConfirmsTheRetainedCheckoutByRole drives the
// fresh resume on a fleet with a real git runner, so the retained-checkout
// confirmation runs as it does on a daemon. The branch is the implementer's
// ownership evidence: its checkout must be on the item's branch. A reviewer
// owns no branch: the spawn cuts its checkout at the candidate head it reviews,
// which leaves HEAD detached, and nothing in the factory moves it afterwards.
func TestResumeFactoryWorkerFreshConfirmsTheRetainedCheckoutByRole(t *testing.T) {
	ctx := context.Background()

	// item is one approved item whose candidate, the head a reviewer reviews,
	// is published on its branch.
	item := func(t *testing.T, fx *freshResumeCheckoutFixture) (FactoryItem, string) {
		t.Helper()
		it := fx.item("i-1", fx.approval(FactorySubagentSettings{}, FactorySubagentSettings{}))
		head := fx.candidate(t, it)
		it.Rounds[0].HeadSHA = head
		return it, head
	}
	// resumed asserts the fresh resume gave the worker a new session on the
	// retained checkout: the worker runs again, the saved row says so, and the
	// checkout itself was not moved.
	resumed := func(t *testing.T, fx *freshResumeCheckoutFixture, project, head string, previous, worker FactoryWorker, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("fresh resume: %v", err)
		}
		if worker.SessionID == "" || worker.SessionID == previous.SessionID {
			t.Fatalf("fresh resume session = %q, want a new session", worker.SessionID)
		}
		a, ok := fx.f.ws.Agent(previous.AgentID)
		if !ok || a.SessionID != worker.SessionID || a.FactoryParked {
			t.Fatalf("saved worker after the fresh resume: %+v", a)
		}
		if _, err := fx.f.runtimeForAgent(previous.AgentID); err != nil {
			t.Fatalf("the fresh resume left no runtime for the worker: %v", err)
		}
		if got := gitText(t, project, "rev-parse", "HEAD"); got != head {
			t.Fatalf("the fresh resume moved the retained checkout to %s, want %s", got, head)
		}
	}
	// refused asserts the fresh resume refused the worker with a factory
	// conflict and left nothing behind: no runtime, no slot, and the saved
	// session where it was.
	refused := func(t *testing.T, fx *freshResumeCheckoutFixture, previous FactoryWorker, err error) {
		t.Helper()
		if !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("fresh resume err = %v, want ErrFactoryConflict", err)
		}
		if _, err := fx.f.runtimeForAgent(previous.AgentID); err == nil {
			t.Fatal("the refused fresh resume left a runtime running")
		}
		if n, _ := fx.f.slots.stats(); n != 0 {
			t.Fatalf("the refused fresh resume took %d slots", n)
		}
		a, ok := fx.f.ws.Agent(previous.AgentID)
		if !ok || a.SessionID != previous.SessionID {
			t.Fatalf("the refused fresh resume moved the saved session: %+v", a)
		}
	}

	t.Run("a reviewer's checkout detached at the reviewed head resumes", func(t *testing.T) {
		fx := newFreshResumeCheckoutFixture(t)
		it, head := item(t, fx)
		project := fx.clone(t)
		mustGit(t, project, "checkout", "--detach", head)
		previous := fx.recoverableWorkerAt(t, it, "reviewer", project, FactoryWorker{ApprovalRevision: 1})
		worker, err := fx.f.ResumeFactoryWorkerFresh(ctx, it, previous)
		resumed(t, fx, project, head, previous, worker, err)
	})

	t.Run("an implementer's checkout on the item's branch resumes", func(t *testing.T) {
		fx := newFreshResumeCheckoutFixture(t)
		it, _ := item(t, fx)
		project := fx.clone(t)
		mustGit(t, project, "checkout", "-b", it.Branch)
		head := gitText(t, project, "rev-parse", "HEAD")
		previous := fx.recoverableWorkerAt(t, it, "implementer", project, FactoryWorker{})
		worker, err := fx.f.ResumeFactoryWorkerFresh(ctx, it, previous)
		resumed(t, fx, project, head, previous, worker, err)
	})

	t.Run("an implementer's checkout on another branch is refused", func(t *testing.T) {
		fx := newFreshResumeCheckoutFixture(t)
		it, _ := item(t, fx)
		project := fx.clone(t)
		mustGit(t, project, "checkout", "-b", "marshal/factory/someone-else")
		previous := fx.recoverableWorkerAt(t, it, "implementer", project, FactoryWorker{})
		_, err := fx.f.ResumeFactoryWorkerFresh(ctx, it, previous)
		refused(t, fx, previous, err)
	})

	t.Run("an implementer's detached checkout is refused", func(t *testing.T) {
		fx := newFreshResumeCheckoutFixture(t)
		it, head := item(t, fx)
		project := fx.clone(t)
		mustGit(t, project, "checkout", "--detach", head)
		previous := fx.recoverableWorkerAt(t, it, "implementer", project, FactoryWorker{})
		_, err := fx.f.ResumeFactoryWorkerFresh(ctx, it, previous)
		refused(t, fx, previous, err)
	})

	t.Run("an implementer's bare repository is refused", func(t *testing.T) {
		fx := newFreshResumeCheckoutFixture(t)
		it, _ := item(t, fx)
		// A bare repository resolves HEAD, its tree and a branch name, but has
		// no working tree to resume a worker into.
		dir := filepath.Join(t.TempDir(), "bare.git")
		mustGit(t, "", "clone", "--bare", fx.bare, dir)
		mustGit(t, dir, "symbolic-ref", "HEAD", "refs/heads/"+it.Branch)
		previous := fx.recoverableWorkerAt(t, it, "implementer", dir, FactoryWorker{})
		_, err := fx.f.ResumeFactoryWorkerFresh(ctx, it, previous)
		refused(t, fx, previous, err)
	})

	t.Run("a reviewer's checkout put on a branch is refused", func(t *testing.T) {
		fx := newFreshResumeCheckoutFixture(t)
		it, head := item(t, fx)
		project := fx.clone(t)
		// The item's own branch is the one a reviewer is most likely to be put
		// on by hand; the factory never seats one there.
		mustGit(t, project, "checkout", it.Branch)
		if got := gitText(t, project, "rev-parse", "HEAD"); got != head {
			t.Fatalf("the item's branch is at %s, want the reviewed head %s", got, head)
		}
		previous := fx.recoverableWorkerAt(t, it, "reviewer", project, FactoryWorker{ApprovalRevision: 1})
		_, err := fx.f.ResumeFactoryWorkerFresh(ctx, it, previous)
		refused(t, fx, previous, err)
	})

	t.Run("a directory that is not a readable git checkout is refused", func(t *testing.T) {
		fx := newFreshResumeCheckoutFixture(t)
		it, _ := item(t, fx)
		for _, c := range []struct{ name, project string }{
			{"an empty directory", t.TempDir()},
			{"a missing directory", filepath.Join(t.TempDir(), "gone")},
		} {
			t.Run(c.name, func(t *testing.T) {
				previous := fx.recoverableWorkerAt(t, it, "reviewer", c.project, FactoryWorker{ApprovalRevision: 1})
				_, err := fx.f.ResumeFactoryWorkerFresh(ctx, it, previous)
				refused(t, fx, previous, err)
			})
		}
	})
}
