package bridge

import (
	"errors"
	"net/http"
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

// waitUnsent waits until a thread's failed message is kept and shown.
func waitUnsent(t *testing.T, fx *threadFixture, id string) threadRecord {
	t.Helper()
	var rec threadRecord
	waitFor(t, 5*time.Second, "the failed message to be kept", func() bool {
		current, err := fx.store().Get(id)
		if err != nil || current.Failure == "" {
			return false
		}
		rec = current
		return fx.srv.threadView(current).Unsent != nil
	})
	return rec
}

func TestResendSendsTheWholeMessage(t *testing.T) {
	fx := newThreadFixture(t)
	fx.refuseThreadPrompt(-32000, "boom")
	long := strings.Repeat("x", 5000)
	msg := contract.PromptRequest{
		RequestID:   "req-1",
		Text:        long,
		Links:       []contract.PromptLink{{Path: "notes.txt"}},
		Attachments: []contract.PromptFile{{Name: "a.txt", Text: "the attachment"}},
	}
	rec, _, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Message:   msg,
	}, nil)
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	_, sessionID, workDir := deliverThread(t, fx, rec)
	waitUnsent(t, fx, rec.ID)
	fx.acceptThreadPrompt(workDir)

	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/resend",
		contract.ThreadResendRequest{RequestID: "req-retry"}, nil)
	if resp.Code != http.StatusAccepted {
		t.Fatalf("POST resend = %d %s, want 202", resp.Code, resp.Body.String())
	}
	fx.srv.threadPass(ctlContext(t))
	waitFor(t, 5*time.Second, "the resent prompt", func() bool {
		return len(fx.child(workDir).calls("session/prompt")) == 2
	})
	prompts := fx.child(workDir).calls("session/prompt")
	blocks, _ := paramsOf(t, prompts[1])["prompt"].([]any)
	if len(blocks) != 3 {
		t.Fatalf("resent prompt has %d blocks, want the text, attachment and link", len(blocks))
	}
	first, _ := blocks[0].(map[string]any)
	if text, _ := first["text"].(string); text != long {
		t.Fatalf("resent text is %d bytes, want the whole %d-byte message", len(text), len(long))
	}
	second, _ := blocks[1].(map[string]any)
	if text, _ := second["text"].(string); !strings.Contains(text, "a.txt") || !strings.Contains(text, "the attachment") {
		t.Fatalf("resent attachment = %q, want the attachment", text)
	}
	third, _ := blocks[2].(map[string]any)
	if third["type"] != "resource_link" || third["name"] != "notes.txt" {
		t.Fatalf("resent link = %v, want the resource link to notes.txt", third)
	}
	waitFor(t, 5*time.Second, "the resend's receipt", func() bool {
		receipt, ok := fx.srv.receiptStore().lookup(sessionID, contract.SendOperationPrompt, "req-retry")
		return ok && receipt.State == contract.SendCompleted
	})
}

func TestResendTwiceSendsOnce(t *testing.T) {
	fx := newThreadFixture(t)
	fx.refuseThreadPrompt(-32000, "boom")
	rec := fx.createThread(fx.projectA, "first", "req-1")
	_, _, workDir := deliverThread(t, fx, rec)
	waitUnsent(t, fx, rec.ID)
	fx.acceptThreadPrompt(workDir)

	first := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/resend",
		contract.ThreadResendRequest{RequestID: "req-a"}, nil)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first resend = %d %s, want 202", first.Code, first.Body.String())
	}
	fx.srv.threadPass(ctlContext(t))
	waitFor(t, 5*time.Second, "the resent prompt to clear", func() bool {
		if len(fx.child(workDir).calls("session/prompt")) != 2 {
			return false
		}
		_, pending, err := fx.store().Pending(rec.ID)
		if err != nil || pending {
			return false
		}
		_, kept, err := fx.store().Unsent(rec.ID)
		return err == nil && !kept
	})
	second := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/resend",
		contract.ThreadResendRequest{RequestID: "req-b"}, nil)
	if second.Code != http.StatusOK {
		t.Fatalf("second resend = %d %s, want 200", second.Code, second.Body.String())
	}
	if got := len(fx.child(workDir).calls("session/prompt")); got != 2 {
		t.Fatalf("session/prompt sent %d times, want 2", got)
	}
}

func TestResendWakesAWaitingMessage(t *testing.T) {
	fx := newThreadFixture(t)
	ctx := ctlContext(t)
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	workDir := fx.workDir(rec.ID)
	fx.failRoot(workDir, errors.New("the thread child could not start"))
	fx.srv.threadPass(ctx)
	waitFor(t, 5*time.Second, "the failed start", func() bool {
		current, err := fx.store().Get(rec.ID)
		return err == nil && current.Failure != ""
	})
	fx.failRoot(workDir, nil)
	// The retry backoff still holds: an ordinary pass starts nothing.
	fx.srv.threadPass(ctx)
	if pc := fx.f.projectChild(workDir); pc != nil {
		t.Fatalf("a pass before the backoff elapsed started a child: %+v", pc)
	}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/resend",
		contract.ThreadResendRequest{RequestID: "req-2"}, nil)
	if resp.Code != http.StatusAccepted {
		t.Fatalf("POST resend = %d %s, want 202", resp.Code, resp.Body.String())
	}
	fx.srv.threadPass(ctx)
	waitFor(t, 5*time.Second, "the waiting message to be sent", func() bool {
		fx.mu.Lock()
		child := fx.children[filepath.Clean(workDir)]
		fx.mu.Unlock()
		return child != nil && len(child.calls("session/prompt")) == 1
	})
}

func TestResendAsksForTheProjectsPermission(t *testing.T) {
	fx := newThreadFixture(t)
	rec, _, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Runner:    "claude",
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "hello"},
	}, nil)
	if err != nil {
		t.Fatalf("create thread: %v", err)
	}
	if err := fx.store().PutUnsent(rec.ID, contract.PromptRequest{RequestID: "req-1", Text: "hello"}); err != nil {
		t.Fatalf("PutUnsent: %v", err)
	}
	fx.ctl.results["config/external_agents"] = threadPermissionResult(nil, false)
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/resend",
		contract.ThreadResendRequest{RequestID: "req-2"}, nil)
	if resp.Code != http.StatusForbidden {
		t.Fatalf("POST resend = %d %s, want 403", resp.Code, resp.Body.String())
	}
	var refusal contract.ThreadPermissionRefusal
	decodeBody(t, resp, &refusal)
	if refusal.Code != contract.SpawnAgentNotAllowed {
		t.Errorf("code = %q, want %q", refusal.Code, contract.SpawnAgentNotAllowed)
	}
	if refusal.Agent != "Claude Code" || len(refusal.Projects) != 1 || refusal.Projects[0] != fx.rootA {
		t.Errorf("refusal = %+v", refusal)
	}
	if msg, ok, err := fx.store().Unsent(rec.ID); err != nil || !ok || msg.Text != "hello" {
		t.Fatalf("refused resend changed the kept message: (%+v, %v, %v)", msg, ok, err)
	}
}

func TestResendOnAClosedThread(t *testing.T) {
	fx := newThreadFixture(t)
	rec := fx.createThread(fx.projectA, "hello", "req-1")
	closeRec := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/close", nil, nil)
	if closeRec.Code != http.StatusOK {
		t.Fatalf("close = %d %s", closeRec.Code, closeRec.Body.String())
	}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/resend",
		contract.ThreadResendRequest{RequestID: "req-2"}, nil)
	if resp.Code != http.StatusConflict {
		t.Fatalf("POST resend on a closed thread = %d %s, want 409", resp.Code, resp.Body.String())
	}
	var body map[string]string
	decodeBody(t, resp, &body)
	if body["error"] != "closed" {
		t.Fatalf("resend on a closed thread error = %q, want closed", body["error"])
	}
}
