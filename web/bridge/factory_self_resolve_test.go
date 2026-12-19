package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func initTestGitRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	run("commit", "--allow-empty", "-m", "init")
	return dir, run("rev-parse", "HEAD")
}

func TestVerifyReviewerCheckoutHeadRefusesStaleCheckout(t *testing.T) {
	dir, head := initTestGitRepo(t)
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	a, ok := f.ws.Agent(w.AgentID)
	if !ok {
		t.Fatal("missing fixture agent")
	}
	a.Project = dir
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	workers := newFactoryWorkers(f)

	// Matching HEAD passes.
	if err := workers.verifyReviewerCheckoutHead(context.Background(), FactoryEffect{Kind: "review", ExpectedHead: head}, w); err != nil {
		t.Fatalf("matching head refused: %v", err)
	}

	// Stale HEAD returns *factoryReviewCheckoutChangedError (wrapping ErrFactoryInvalidResult).
	err := workers.verifyReviewerCheckoutHead(context.Background(), FactoryEffect{Kind: "review", ExpectedHead: "0000000000000000000000000000000000000000"}, w)
	var changed *factoryReviewCheckoutChangedError
	if !errors.As(err, &changed) || !errors.Is(err, ErrFactoryInvalidResult) {
		t.Fatalf("stale head err = %v, want *factoryReviewCheckoutChangedError wrapping ErrFactoryInvalidResult", err)
	}
	if changed.Head != head {
		t.Fatalf("changed.Head = %q, want %q", changed.Head, head)
	}

	// Unreadable/non-git dir defers to post-turn Observe instead of refusing.
	a.Project = t.TempDir()
	if err := f.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	if err := workers.verifyReviewerCheckoutHead(context.Background(), FactoryEffect{Kind: "review", ExpectedHead: head}, w); err != nil {
		t.Fatalf("non-git dir should defer to Observe, got %v", err)
	}
}

func TestParkFactoryWorkerIdempotentWhenAlreadyParked(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatalf("first park failed: %v", err)
	}
	// Second park on the same already-parked worker with no live runtime succeeds.
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatalf("idempotent second park failed: %v", err)
	}
	// Mismatched ownership still fails even when parked.
	wrong := w
	wrong.SessionID = "other-session"
	if err := f.ParkFactoryWorker(context.Background(), wrong); err == nil {
		t.Fatal("mismatched session on parked worker should fail")
	}
	// A live runtime unexpectedly attached to an already-parked worker still fails.
	fLive, wLive, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	aLive, ok := fLive.ws.Agent(wLive.AgentID)
	if !ok {
		t.Fatal("missing fixture agent")
	}
	aLive.FactoryParked = true
	if err := fLive.ws.PutAgent(aLive); err != nil {
		t.Fatal(err)
	}
	if err := fLive.ParkFactoryWorker(context.Background(), wLive); err == nil {
		t.Fatal("parked worker with live runtime should fail")
	}
}
