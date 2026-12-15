package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// Agents choose the ids of their own requests, and two of them repeat across
// agents (a skill gate's "skillgate-<skill>", a model's "call_0"). An answer
// must therefore land on the session it names, and an answer that names only
// the id must refuse to guess between two.

func permissionParams(t *testing.T, session, id string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"sessionId": session, "toolCallId": id, "toolName": "shell.run"})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func questionParams(t *testing.T, session, id string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"sessionId": session, "questionId": id})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// parkPermission runs the production waiter for one request and returns what
// its agent is answered.
func parkPermission(t *testing.T, r *Registry, session, id string) <-chan any {
	t.Helper()
	out := make(chan any, 1)
	go func() {
		res, _ := r.awaitPermission(context.Background(), permissionParams(t, session, id))
		out <- res
	}()
	eventually(t, "the parked permission "+session+"/"+id, func() bool {
		r.permMu.Lock()
		defer r.permMu.Unlock()
		_, ok := r.permissions[requestKey{session, id}]
		return ok
	})
	return out
}

func parkQuestion(t *testing.T, r *Registry, session, id string) <-chan any {
	t.Helper()
	out := make(chan any, 1)
	go func() {
		res, _ := r.awaitQuestion(context.Background(), questionParams(t, session, id))
		out <- res
	}()
	eventually(t, "the parked question "+session+"/"+id, func() bool {
		r.quesMu.Lock()
		defer r.quesMu.Unlock()
		_, ok := r.questions[requestKey{session, id}]
		return ok
	})
	return out
}

func answerOf(t *testing.T, ch <-chan any, what string) map[string]any {
	t.Helper()
	select {
	case res := <-ch:
		m, _ := res.(map[string]any)
		return m
	case <-time.After(5 * time.Second):
		t.Fatalf("%s was never answered", what)
		return nil
	}
}

func assertUnanswered(t *testing.T, ch <-chan any, what string) {
	t.Helper()
	select {
	case res := <-ch:
		t.Fatalf("%s was answered with %v, but nothing named it", what, res)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestPermissionAnswersRouteBySession(t *testing.T) {
	r := NewRegistry(&Child{})
	r.track("s-a", AgentPath("/tmp/a"))
	r.track("s-b", AgentPath("/tmp/b"))
	a := parkPermission(t, r, "s-a", "skillgate-review")
	b := parkPermission(t, r, "s-b", "skillgate-review")

	// Both are listed: neither clobbered the other's entry.
	for _, sid := range []string{"s-a", "s-b"} {
		req, ok := r.PendingRequest(sid)
		if !ok || req.ID != "skillgate-review" || req.SessionID != sid {
			t.Fatalf("PendingRequest(%s) = %+v ok=%v", sid, req, ok)
		}
	}

	// The id alone cannot say which, so nothing is answered.
	err := r.ResolvePermission("", "skillgate-review", Decision{Approved: true})
	var required ErrSessionRequired
	if !errors.As(err, &required) {
		t.Fatalf("an ambiguous id: want ErrSessionRequired, got %v", err)
	}
	if len(required.Sessions) != 2 || required.Sessions[0] != "s-a" || required.Sessions[1] != "s-b" {
		t.Fatalf("the refusal names %v, want both sessions", required.Sessions)
	}
	assertUnanswered(t, a, "s-a's request")
	assertUnanswered(t, b, "s-b's request")

	// Naming the session answers that agent and no other.
	if err := r.ResolvePermission("s-b", "skillgate-review", Decision{Approved: true}); err != nil {
		t.Fatalf("answering s-b: %v", err)
	}
	if got := answerOf(t, b, "s-b's request"); got["approved"] != true {
		t.Fatalf("s-b was answered %v, want approved", got)
	}
	assertUnanswered(t, a, "s-a's request")

	// A repeat answer is late.
	if err := r.ResolvePermission("s-b", "skillgate-review", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("a repeat answer: want ErrGone, got %v", err)
	}

	// s-a is now the only one with the id, so an old client's id alone is
	// enough, and it is denied, not s-b's answer.
	if err := r.ResolvePermission("", "skillgate-review", Decision{Approved: false}); err != nil {
		t.Fatalf("a unique id alone: %v", err)
	}
	if got := answerOf(t, a, "s-a's request"); got["approved"] != false {
		t.Fatalf("s-a was answered %v, want denied", got)
	}
	if err := r.ResolvePermission("", "skillgate-review", Decision{}); !errors.Is(err, ErrGone) {
		t.Fatalf("nothing parked: want ErrGone, got %v", err)
	}
}

func TestPermissionNamingTheWrongSessionIsGone(t *testing.T) {
	r := NewRegistry(&Child{})
	r.track("s-a", AgentPath("/tmp/a"))
	a := parkPermission(t, r, "s-a", "tc-1")
	if err := r.ResolvePermission("s-other", "tc-1", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("another session's answer: want ErrGone, got %v", err)
	}
	assertUnanswered(t, a, "s-a's request")
}

func TestQuestionAnswersRouteBySession(t *testing.T) {
	r := NewRegistry(&Child{})
	r.track("s-a", AgentPath("/tmp/a"))
	r.track("s-b", AgentPath("/tmp/b"))
	a := parkQuestion(t, r, "s-a", "q-1")
	b := parkQuestion(t, r, "s-b", "q-1")

	err := r.ResolveQuestion("", "q-1", Answers{Declined: true})
	var required ErrSessionRequired
	if !errors.As(err, &required) || required.Kind != "question" {
		t.Fatalf("an ambiguous id: want ErrSessionRequired for a question, got %v", err)
	}
	assertUnanswered(t, a, "s-a's question")
	assertUnanswered(t, b, "s-b's question")

	if err := r.ResolveQuestion("s-a", "q-1", Answers{Answers: []Answer{{Question: "q", Answer: "yes"}}}); err != nil {
		t.Fatalf("answering s-a: %v", err)
	}
	if got := answerOf(t, a, "s-a's question"); got["answers"] == nil {
		t.Fatalf("s-a was answered %v, want its answers", got)
	}
	assertUnanswered(t, b, "s-b's question")
	if err := r.ResolveQuestion("s-a", "q-1", Answers{Declined: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("a repeat answer: want ErrGone, got %v", err)
	}

	if err := r.ResolveQuestion("", "q-1", Answers{Declined: true}); err != nil {
		t.Fatalf("a unique id alone: %v", err)
	}
	if got := answerOf(t, b, "s-b's question"); got["declined"] != true {
		t.Fatalf("s-b was answered %v, want declined", got)
	}
}

// A session holding two requests reports the one parked first, and the same
// one on every read, rather than whichever the map yields.
func TestPendingRequestReportsTheOldestParked(t *testing.T) {
	r := NewRegistry(&Child{})
	r.track("s-a", AgentPath("/tmp/a"))
	parkPermission(t, r, "s-a", "zz-first")
	time.Sleep(5 * time.Millisecond)
	parkPermission(t, r, "s-a", "aa-second")
	for i := 0; i < 20; i++ {
		req, ok := r.PendingRequest("s-a")
		if !ok || req.ID != "zz-first" {
			t.Fatalf("read %d: PendingRequest = %+v, want the one parked first", i, req)
		}
	}
	if err := r.ResolvePermission("s-a", "zz-first", Decision{Approved: true}); err != nil {
		t.Fatal(err)
	}
	if req, _ := r.PendingRequest("s-a"); req.ID != "aa-second" {
		t.Fatalf("after answering the first, PendingRequest = %+v, want the second", req)
	}
}

// twoAgentsParked runs two fleet agents that both park the same ids.
func twoAgentsParked(t *testing.T) (f *Fleet, sessions [2]string, perms, ques [2]<-chan any) {
	t.Helper()
	f = testFleet(t)
	ctx, cancel := testContext(t)
	t.Cleanup(cancel)
	for i, name := range []string{"one", "two"} {
		id, err := f.Spawn(ctx, "/home/u/"+name, SpawnOptions{Name: "agent " + name, Mode: "edit"})
		if err != nil {
			t.Fatal(err)
		}
		rt, err := f.runtimeForAgent(id)
		if err != nil {
			t.Fatal(err)
		}
		// The fake child names every agent's first session "s-1", which real
		// children never do: give the second agent a session of its own.
		sessions[i] = rt.sessionID
		if i == 1 {
			sessions[i] = "s-2"
			rt.reg.track(sessions[i], AgentPath("/home/u/"+name))
		}
		perms[i] = parkPermission(t, rt.reg, sessions[i], "skillgate-review")
		ques[i] = parkQuestion(t, rt.reg, sessions[i], "call_0")
	}
	return f, sessions, perms, ques
}

func TestFleetRoutesAnswersBySession(t *testing.T) {
	f, sessions, perms, ques := twoAgentsParked(t)

	// An agent's listing carries the session its request must be answered on.
	var seen int
	for _, st := range f.Snapshot() {
		if st.Pending == nil {
			continue
		}
		seen++
		if st.Pending.SessionID != sessions[0] || st.Pending.ID == "" {
			t.Fatalf("agent %s's pending request = %+v, want session %s", st.ID, st.Pending, sessions[0])
		}
	}
	if seen == 0 {
		t.Fatal("no agent reports its pending request")
	}

	var required ErrSessionRequired
	if err := f.ResolvePermission("", "skillgate-review", Decision{Approved: true}); !errors.As(err, &required) {
		t.Fatalf("approval by id alone: want ErrSessionRequired, got %v", err)
	}
	if err := f.ResolveQuestion("", "call_0", Answers{Declined: true}); !errors.As(err, &required) {
		t.Fatalf("question by id alone: want ErrSessionRequired, got %v", err)
	}
	assertUnanswered(t, perms[0], "agent one's approval")
	assertUnanswered(t, perms[1], "agent two's approval")

	if err := f.ResolvePermission(sessions[1], "skillgate-review", Decision{Approved: true}); err != nil {
		t.Fatalf("approving agent two: %v", err)
	}
	if got := answerOf(t, perms[1], "agent two's approval"); got["approved"] != true {
		t.Fatalf("agent two answered %v", got)
	}
	assertUnanswered(t, perms[0], "agent one's approval")
	if err := f.ResolvePermission(sessions[1], "skillgate-review", Decision{Approved: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("a repeat answer: want ErrGone, got %v", err)
	}
	// Agent one is now the only holder of the id: an old client still works.
	if err := f.ResolvePermission("", "skillgate-review", Decision{Approved: false}); err != nil {
		t.Fatalf("a unique id alone: %v", err)
	}
	if got := answerOf(t, perms[0], "agent one's approval"); got["approved"] != false {
		t.Fatalf("agent one answered %v", got)
	}

	if err := f.ResolveQuestion(sessions[0], "call_0", Answers{Declined: true}); err != nil {
		t.Fatalf("declining agent one's question: %v", err)
	}
	if got := answerOf(t, ques[0], "agent one's question"); got["declined"] != true {
		t.Fatalf("agent one answered %v", got)
	}
	assertUnanswered(t, ques[1], "agent two's question")
	if err := f.ResolveQuestion(sessions[0], "call_0", Answers{Declined: true}); !errors.Is(err, ErrGone) {
		t.Fatalf("a repeat answer: want ErrGone, got %v", err)
	}
}

func TestHTTPAnswersNameTheSession(t *testing.T) {
	f, sessions, perms, ques := twoAgentsParked(t)
	s := NewServer(f)

	rec := doReq(t, s, http.MethodPost, "/api/permissions/skillgate-review", contract.Decision{Approved: true}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("an ambiguous id = %d, want 409 (body %s)", rec.Code, rec.Body.String())
	}
	var refusal struct {
		Code     string   `json:"code"`
		Sessions []string `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refusal); err != nil || refusal.Code != "session_required" || len(refusal.Sessions) != 2 {
		t.Fatalf("the refusal = %s, want code session_required naming both sessions", rec.Body.String())
	}
	assertUnanswered(t, perms[0], "agent one's approval")
	assertUnanswered(t, perms[1], "agent two's approval")

	rec = doReq(t, s, http.MethodPost, "/api/permissions/skillgate-review?sessionId="+sessions[0], contract.Decision{Approved: true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("a named session = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if got := answerOf(t, perms[0], "agent one's approval"); got["approved"] != true {
		t.Fatalf("agent one answered %v", got)
	}
	assertUnanswered(t, perms[1], "agent two's approval")
	rec = doReq(t, s, http.MethodPost, "/api/permissions/skillgate-review?sessionId="+sessions[0], contract.Decision{Approved: true}, nil)
	if rec.Code != http.StatusGone {
		t.Fatalf("a repeat answer = %d, want 410", rec.Code)
	}

	rec = doReq(t, s, http.MethodPost, "/api/questions/call_0", contract.Answers{Declined: true}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("an ambiguous question id = %d, want 409", rec.Code)
	}
	rec = doReq(t, s, http.MethodPost, "/api/questions/call_0?sessionId="+sessions[1], contract.Answers{Declined: true}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("a named question session = %d, want 200 (body %s)", rec.Code, rec.Body.String())
	}
	if got := answerOf(t, ques[1], "agent two's question"); got["declined"] != true {
		t.Fatalf("agent two answered %v", got)
	}
	assertUnanswered(t, ques[0], "agent one's question")
	rec = doReq(t, s, http.MethodPost, "/api/questions/call_0?sessionId="+sessions[1], contract.Answers{Declined: true}, nil)
	if rec.Code != http.StatusGone {
		t.Fatalf("a repeat question answer = %d, want 410", rec.Code)
	}
}
