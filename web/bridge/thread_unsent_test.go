package bridge

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// refuseThreadPrompt makes every project child the fixture builds answer
// session/prompt with the given JSON-RPC error.
func (fx *threadFixture) refuseThreadPrompt(code int, message string) {
	fx.f.newProjectChild = func(root, socket string) (*Child, error) {
		fake := newFakeProjectChild(socket)
		fake.refusals = map[string]*childError{"session/prompt": {Code: code, Message: message}}
		fx.mu.Lock()
		fx.children[filepath.Clean(root)] = fake
		fx.mu.Unlock()
		return &Child{Transport: fake, Dir: root}, nil
	}
}

// acceptThreadPrompt stops an existing thread's child refusing session/prompt.
func (fx *threadFixture) acceptThreadPrompt(workDir string) {
	child := fx.child(workDir)
	child.mu.Lock()
	delete(child.refusals, "session/prompt")
	child.mu.Unlock()
}

func TestAFailedMessageIsKept(t *testing.T) {
	fx := newThreadFixture(t)
	fx.refuseThreadPrompt(-32000, "server error: turn failed: Claude Agent may not run here")
	rec, _, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Message: contract.PromptRequest{
			RequestID: "req-1",
			Text:      "fix the build",
			Attachments: []contract.PromptFile{
				{Name: "a.txt", Text: "a"},
				{Name: "b.txt", Text: "b"},
			},
		},
	}, nil)
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	fx.srv.threadDeliver(ctlContext(t), rec.ID)
	var view contract.Thread
	waitFor(t, 5*time.Second, "the failed message to be kept", func() bool {
		current, err := fx.store().Get(rec.ID)
		if err != nil || current.Failure == "" {
			return false
		}
		view = fx.srv.threadView(current)
		return view.State == contract.ThreadFailed && view.Unsent != nil
	})
	if view.Unsent == nil {
		t.Fatal("a failed thread shows no unsent message")
	}
	if view.Unsent.Text != "fix the build" {
		t.Errorf("unsent text = %q, want the message", view.Unsent.Text)
	}
	if view.Unsent.Attachments != 2 {
		t.Errorf("unsent attachments = %d, want 2", view.Unsent.Attachments)
	}
}

func TestAFailureShowsPlainWords(t *testing.T) {
	fx := newThreadFixture(t)
	fx.refuseThreadPrompt(-32000, "server error: turn failed: Claude Agent may not run here")
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	fx.srv.threadDeliver(ctlContext(t), rec.ID)
	var view contract.Thread
	waitFor(t, 5*time.Second, "the failed thread's line", func() bool {
		current, err := fx.store().Get(rec.ID)
		if err != nil || current.Failure == "" {
			return false
		}
		view = fx.srv.threadView(current)
		return view.State == contract.ThreadFailed
	})
	if view.Line != "Claude Agent may not run here" {
		t.Fatalf("failed line = %q, want plain words", view.Line)
	}
	current, _ := fx.store().Get(rec.ID)
	if !strings.Contains(current.Failure, "jsonrpc error -32000") {
		t.Fatalf("stored failure = %q, want the full reason kept", current.Failure)
	}
}

func TestThreadFailureWords(t *testing.T) {
	cases := []struct {
		name   string
		reason string
		want   string
	}{
		{"jsonrpc code", "jsonrpc error -32000: boom", "boom"},
		{"server error", "server error: boom", "boom"},
		{"turn failed", "turn failed: boom", "boom"},
		{"all three", "jsonrpc error -32000: server error: turn failed: boom", "boom"},
		{"none", "boom", "boom"},
		{"in the middle", "a server error: boom", "a server error: boom"},
		{"not a code", "jsonrpc error oops: boom", "jsonrpc error oops: boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := threadFailureWords(tc.reason); got != tc.want {
				t.Fatalf("threadFailureWords(%q) = %q, want %q", tc.reason, got, tc.want)
			}
		})
	}
}

func TestAWaitingMessageIsShownWhenTheAgentCannotStart(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	fx.failRoot(fx.workDir(rec.ID), errors.New("the thread child could not start"))
	fx.srv.threadPass(ctlContext(t))
	current, err := fx.store().Get(rec.ID)
	if err != nil || current.Failure == "" {
		t.Fatalf("thread after a failed start = (%+v, %v), want a failure", current, err)
	}
	view := fx.srv.threadView(current)
	if view.State != contract.ThreadFailed || view.Unsent == nil {
		t.Fatalf("view = %q unsent %+v, want failed with the waiting message", view.State, view.Unsent)
	}
	if view.Unsent.Text != "hello" {
		t.Fatalf("unsent text = %q, want the waiting message", view.Unsent.Text)
	}
}

func TestADeliveredMessageForgetsTheFailedOne(t *testing.T) {
	fx := newThreadFixture(t)
	fx.refuseThreadPrompt(-32000, "server error: turn failed: boom")
	rec := fx.createThread(fx.projectA, "first", "req-1")
	_, _, workDir := deliverThread(t, fx, rec)
	waitFor(t, 5*time.Second, "the first failure to be kept", func() bool {
		if _, ok, err := fx.store().Unsent(rec.ID); err != nil || !ok {
			return false
		}
		return fx.srv.threadView(mustThread(t, fx, rec.ID)).Unsent != nil
	})
	fx.acceptThreadPrompt(workDir)
	if err := fx.store().PutPending(rec.ID, contract.PromptRequest{RequestID: "req-2", Text: "second"}); err != nil {
		t.Fatalf("PutPending: %v", err)
	}
	fx.srv.threadDeliver(ctlContext(t), rec.ID)
	waitFor(t, 5*time.Second, "the second message to be delivered", func() bool {
		current, err := fx.store().Get(rec.ID)
		if err != nil || current.Failure != "" {
			return false
		}
		view := fx.srv.threadView(current)
		return view.Unsent == nil && view.State == contract.ThreadIdle
	})
	if _, ok, err := fx.store().Unsent(rec.ID); err != nil || ok {
		t.Fatalf("Unsent after delivery = (%v, %v), want none", ok, err)
	}
}

func TestATurnRefusedAtOnceKeepsItsFailure(t *testing.T) {
	fx := newThreadFixture(t)
	fx.refuseThreadPrompt(-32000, "boom")
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	deliverThread(t, fx, rec)
	waitFor(t, 5*time.Second, "the refused turn's failure", func() bool {
		current, err := fx.store().Get(rec.ID)
		return err == nil && current.Failure != ""
	})
	// Give the turn's goroutine time to finish: an earlier clear behind it would
	// wipe the failure it just recorded.
	time.Sleep(50 * time.Millisecond)
	current, _ := fx.store().Get(rec.ID)
	if current.Failure == "" {
		t.Fatal("the failure of a turn refused at once was cleared")
	}
	view := fx.srv.threadView(current)
	if view.State != contract.ThreadFailed || view.Unsent == nil {
		t.Fatalf("view = %q unsent %+v, want failed with the message", view.State, view.Unsent)
	}
}

func mustThread(t *testing.T, fx *threadFixture, id string) threadRecord {
	t.Helper()
	rec, err := fx.store().Get(id)
	if err != nil {
		t.Fatalf("get thread: %v", err)
	}
	return rec
}
