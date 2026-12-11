package bridge

// This file pins the send route's answer when an ACP owner's drain fence refuses
// an independently submitted prompt (durable restart, plan 6 task 3).
//
// A prompt is an independent operation: a fence that refuses it started nothing,
// so the caller keeps its draft and the same request is admitted once the drain
// settles. The route therefore answers the typed daemon_draining refusal — the
// code acpwire.CodeDraining puts on the owner's own wire, repeated in intake.go
// because web/ may not import it — in the retryable shape the intake gate
// answers, and it records nothing as admitted: no send receipt survives, and no
// turn is dispatched to a fenced owner. Every other ACP error keeps the mapping
// it had.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// drainSendFixture is a fleet with one promptable project session, driven
// through the bridge's send route, with the drain fixture's coordinator behind
// it.
type drainSendFixture struct {
	*drainOwnerFixture
	srv     *Server
	root    string
	agent   string
	session string
}

// newDrainSendFixture spawns one agent on a fresh project child and resolves the
// session the send route addresses.
func newDrainSendFixture(t *testing.T) *drainSendFixture {
	t.Helper()
	x := newDrainOwnerFixture(t)
	ctx := ctlContext(t)
	root := t.TempDir()
	id, err := x.f.Spawn(ctx, root, SpawnOptions{Name: "one"})
	if err != nil {
		t.Fatalf("spawn the agent: %v", err)
	}
	rt, err := x.f.runtimeForAgent(id)
	if err != nil {
		t.Fatalf("resolve the agent's runtime: %v", err)
	}
	return &drainSendFixture{
		drainOwnerFixture: x,
		srv:               NewServer(x.f),
		root:              root,
		agent:             id,
		session:           x.f.sessionIDFor(rt),
	}
}

// closeTheFence starts a drain and installs its gate on every owner, as the
// bridge does when an operator requests an update.
func (x *drainSendFixture) closeTheFence(t *testing.T) contract.DrainStatus {
	t.Helper()
	st, err := x.c.Start(drainOwnerInstance, drainTestPair("target-1"), drainRunningPair, 0)
	if err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	x.f.InstallDrainGates(context.Background())
	return st
}

// refusePrompt makes the agent's transport answer session/prompt with the given
// error, as a fenced owner process does on its own wire.
func (x *drainSendFixture) refusePrompt(t *testing.T, refusal *childError) {
	t.Helper()
	fa := x.fake(x.agent)
	if fa == nil {
		t.Fatal("the agent's transport is not a fake")
	}
	fa.mu.Lock()
	if fa.refusals == nil {
		fa.refusals = map[string]*childError{}
	}
	fa.refusals["session/prompt"] = refusal
	fa.mu.Unlock()
}

// acceptPrompt stops the transport refusing session/prompt.
func (x *drainSendFixture) acceptPrompt(t *testing.T) {
	t.Helper()
	fa := x.fake(x.agent)
	fa.mu.Lock()
	delete(fa.refusals, "session/prompt")
	fa.mu.Unlock()
}

// send posts one prompt to the send route.
func (x *drainSendFixture) send(t *testing.T, requestID, text string) (map[string]any, int) {
	t.Helper()
	rec := doReq(t, x.srv, http.MethodPost, "/api/sessions/"+x.session+"/prompt",
		map[string]string{"text": text, "requestId": requestID}, nil)
	var doc map[string]any
	decodeBody(t, rec, &doc)
	return doc, rec.Code
}

// fenceRefusal is the error object a fenced ACP process answers a submission
// with: acpwire.DrainRefusalError, whose data is the whole typed error.
func fenceRefusal(drainID string) *childError {
	const sentence = "the process is draining: new work is refused until the drain is withdrawn"
	data, _ := json.Marshal(map[string]any{
		"code":    intakeCodeDraining,
		"message": sentence,
		"data":    map[string]any{"drainId": drainID, "retryable": true},
	})
	return &childError{Code: rpcServerError, Message: sentence, Data: data}
}

// TestDrainRefusesASendOnTheSendRoute pins the send route's answer while a drain
// holds admission.
func TestDrainRefusesASendOnTheSendRoute(t *testing.T) {
	t.Run("a fenced send answers daemon_draining and records nothing", func(t *testing.T) {
		x := newDrainSendFixture(t)
		st := x.closeTheFence(t)

		doc, code := x.send(t, "req-fenced", "fix the login redirect")
		if code != http.StatusServiceUnavailable {
			t.Fatalf("a fenced send answered %d %v, want 503", code, doc)
		}
		if doc["code"] != intakeCodeDraining {
			t.Fatalf("a fenced send answered code %v, want %q", doc["code"], intakeCodeDraining)
		}
		// The refusal still says which operation is holding the send: the draft
		// a composer keeps links to that host's drain.
		message, _ := doc["error"].(string)
		if !strings.Contains(message, st.OperationID) {
			t.Fatalf("a fenced send answered %q, want it to name drain %q", message, st.OperationID)
		}
		if doc["drainId"] != st.OperationID {
			t.Fatalf("a fenced send answered drainId %v, want %q", doc["drainId"], st.OperationID)
		}

		// Nothing is recorded as admitted: no receipt answers for the ID, and the
		// turn was never handed to the fenced owner.
		if _, got := receiptOf(t, x.srv, x.session, contract.SendOperationPrompt, "req-fenced"); got != http.StatusNotFound {
			t.Fatalf("a fenced send recorded a receipt (lookup answered %d)", got)
		}
		if got := fakeCalls(x.fake(x.agent), "session/prompt"); got != 0 {
			t.Fatalf("a fenced send dispatched %d prompt(s) to the fenced owner, want none", got)
		}
	})

	t.Run("an identical send on a fleet with no drain completes", func(t *testing.T) {
		x := newDrainSendFixture(t)

		doc, code := x.send(t, "req-open", "fix the login redirect")
		if code != http.StatusAccepted {
			t.Fatalf("an unfenced send answered %d %v, want 202", code, doc)
		}
		receipt := waitForReceiptState(t, x.srv, x.session, contract.SendOperationPrompt, "req-open", contract.SendCompleted)
		if receipt.State != contract.SendCompleted {
			t.Fatalf("an unfenced send settled as %q, want completed", receipt.State)
		}
		if got := fakeCalls(x.fake(x.agent), "session/prompt"); got != 1 {
			t.Fatalf("an unfenced send dispatched %d prompt(s), want one", got)
		}
	})

	t.Run("a fence that answers after admission records nothing as admitted", func(t *testing.T) {
		x := newDrainSendFixture(t)
		x.refusePrompt(t, fenceRefusal("drain-7"))

		doc, code := x.send(t, "req-race", "fix the login redirect")
		if code != http.StatusAccepted {
			t.Fatalf("the racing send answered %d %v, want the admission's 202", code, doc)
		}
		// The owner refused before it ran anything, so the record the admission
		// wrote is released rather than left saying the send was admitted.
		waitFor(t, 3*time.Second, "the fenced send's record to be released", func() bool {
			_, got := receiptOf(t, x.srv, x.session, contract.SendOperationPrompt, "req-race")
			return got == http.StatusNotFound
		})

		// The session is free again: the same conversation takes the next send.
		x.acceptPrompt(t)
		if _, code := x.send(t, "req-next", "and its tests"); code != http.StatusAccepted {
			t.Fatalf("the send after a fenced one answered %d, want 202", code)
		}
		waitForReceiptState(t, x.srv, x.session, contract.SendOperationPrompt, "req-next", contract.SendCompleted)
	})

	t.Run("a different ACP error keeps its mapping", func(t *testing.T) {
		x := newDrainSendFixture(t)
		x.refusePrompt(t, &childError{Code: rpcServerError, Message: "the agent declined this prompt"})

		if doc, code := x.send(t, "req-other", "fix the login redirect"); code != http.StatusAccepted {
			t.Fatalf("a send the agent declines answered %d %v, want 202", code, doc)
		}
		refused := waitForReceiptState(t, x.srv, x.session, contract.SendOperationPrompt, "req-other", contract.SendRefused)
		if refused.Reason == "" {
			t.Fatal("a refused send was recorded with no reason")
		}

		// The retry replays the refusal under the code it always had.
		doc, code := x.send(t, "req-other", "fix the login redirect")
		if code != http.StatusConflict {
			t.Fatalf("the retry answered %d %v, want 409", code, doc)
		}
		if doc["code"] != sendCodeRefused {
			t.Fatalf("the retry answered code %v, want %q", doc["code"], sendCodeRefused)
		}
		if got := fakeCalls(x.fake(x.agent), "session/prompt"); got != 1 {
			t.Fatalf("the retry dispatched %d prompt(s), want exactly one", got)
		}
	})
}
