package bridge

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

// gitIn runs one git command in a checkout and returns its trimmed output.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=marshal", "GIT_AUTHOR_EMAIL=marshal@local",
		"GIT_COMMITTER_NAME=marshal", "GIT_COMMITTER_EMAIL=marshal@local")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestFactoryWorkerFactsReportsAParkedWorker proves a parked worker's state and
// its retained checkout's head are served as the fleet holds them (legibility
// spec D1): the checkout survives the park, and its HEAD is the work kept.
func TestFactoryWorkerFactsReportsAParkedWorker(t *testing.T) {
	f, id, tree, _, item := parkedGitFactoryWorker(t)

	worker, head, _, known := f.factoryWorkerFacts(context.Background(), item)
	if worker == nil || worker.AgentID != id || worker.Role != "implementer" {
		t.Fatalf("worker = %+v, want the item's implementer %s", worker, id)
	}
	if worker.State != factoryWorkerParked {
		t.Fatalf("state = %q, want %q", worker.State, factoryWorkerParked)
	}
	if want := gitIn(t, tree, "rev-parse", "HEAD"); head != want {
		t.Fatalf("checkoutHead = %q, want the checkout's HEAD %q", head, want)
	}
	if known {
		t.Fatal("unpushed work was reported known for an item with no pull request")
	}
}

// TestFactoryWorkerFactsCountsUnpushedCommits proves the commits the delivery
// pull request does not have are counted: a merge commit sitting in a parked
// worker's checkout is exactly what the person could not otherwise see.
func TestFactoryWorkerFactsCountsUnpushedCommits(t *testing.T) {
	f, _, tree, _, item := parkedGitFactoryWorker(t)

	// The pull request carries the head the checkout has now.
	pushed := gitIn(t, tree, "rev-parse", "HEAD")
	item.PRs = []FactoryPR{{Number: 7, State: "open", HeadSHA: pushed, BaseSHA: "base"}}
	gitIn(t, tree, "commit", "--allow-empty", "-m", "one")
	gitIn(t, tree, "commit", "--allow-empty", "-m", "two")

	_, head, unpushed, known := f.factoryWorkerFacts(context.Background(), item)
	if !known {
		t.Fatal("unpushed work could not be counted")
	}
	if unpushed != 2 {
		t.Fatalf("unpushed = %d, want 2", unpushed)
	}
	if want := gitIn(t, tree, "rev-parse", "HEAD"); head != want {
		t.Fatalf("checkoutHead = %q, want %q", head, want)
	}
}

// TestFactoryWorkerFactsNeverStartsARuntime proves the read is passive: a status
// is asked for on every Studio poll, so it must not bring a worker up, and it
// must not go through the path a session read takes either.
func TestFactoryWorkerFactsNeverStartsARuntime(t *testing.T) {
	f, _, tree, _, item := parkedGitFactoryWorker(t)
	var starts atomic.Int32
	f.newRuntime = func(Agent) (*Child, error) {
		starts.Add(1)
		return nil, nil
	}

	worker, head, _, _ := f.factoryWorkerFacts(context.Background(), item)
	if got := starts.Load(); got != 0 {
		t.Fatalf("the status read started %d runtimes", got)
	}
	if worker == nil || head == "" {
		t.Fatalf("worker=%+v head=%q, want the parked worker's facts", worker, head)
	}
	if _, err := os.Stat(tree); err != nil {
		t.Fatalf("the retained checkout is gone: %v", err)
	}
}

// TestFactoryWorkerFactsWithoutAWorker proves an item that never started a
// worker reports none, rather than a worker with empty fields a client would
// draw.
func TestFactoryWorkerFactsWithoutAWorker(t *testing.T) {
	f, _, _, _, item := parkedGitFactoryWorker(t)
	item.Workers = nil

	worker, head, unpushed, known := f.factoryWorkerFacts(context.Background(), item)
	if worker != nil || head != "" || unpushed != 0 || known {
		t.Fatalf("worker=%+v head=%q unpushed=%d known=%v, want nothing", worker, head, unpushed, known)
	}
}
