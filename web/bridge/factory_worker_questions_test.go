package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// parkWorkerQuestion parks one question on r's registry, the way awaitQuestion
// registers a request the agent issued mid-turn: the params hold the agent's own
// questions and options, and the channel is what the answer is delivered to.
func parkWorkerQuestion(r *Registry, sessionID, questionID string, params json.RawMessage) chan Answers {
	ch := make(chan Answers, 1)
	key := requestKey{Session: sessionID, ID: questionID}
	r.quesMu.Lock()
	r.questions[key] = ch
	r.quesParams[key] = params
	r.quesAt[key] = time.Now().UTC()
	r.quesMu.Unlock()
	return ch
}

func workerQuestionItem(id string, w FactoryWorker) FactoryItem {
	return FactoryItem{ID: id, Workers: []FactoryWorker{w}}
}

// TestLocalPendingQuestionDecodes pins that the local host reads the question a
// worker's agent parked mid-turn: the request's id and session, the question,
// and the agent's options with each label kept exactly as sent, including any
// "(recommended)" suffix, and its description as the choice's detail.
func TestLocalPendingQuestionDecodes(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	item := workerQuestionItem("i1", w)
	params := json.RawMessage(`{"sessionId":"s1","questionId":"q-1","questions":[{"question":"Which branch?","options":[{"label":"target the release branch (recommended)","description":"ships with the next release"},{"label":"target main"}]}]}`)
	parkWorkerQuestion(f.runtimes[w.AgentID].reg, w.SessionID, "q-1", params)

	h := newFactoryLocalHost(f, newFactoryWorkers(f), nil)
	q, ok, err := h.PendingQuestion(context.Background(), item, w)
	if err != nil {
		t.Fatalf("PendingQuestion: %v", err)
	}
	if !ok {
		t.Fatal("the parked question was not seen")
	}
	if q.ID != "q-1" || q.SessionID != "s1" {
		t.Fatalf("question id/session = %q/%q, want q-1/s1", q.ID, q.SessionID)
	}
	if len(q.Questions) != 1 {
		t.Fatalf("questions = %+v, want one", q.Questions)
	}
	if got := q.Questions[0].Question; got != "Which branch?" {
		t.Fatalf("question = %q, want Which branch?", got)
	}
	options := q.Questions[0].Options
	if len(options) != 2 {
		t.Fatalf("options = %+v, want two", options)
	}
	if options[0].Label != "target the release branch (recommended)" || options[0].Detail != "ships with the next release" {
		t.Fatalf("first option = %+v, want the labelled choice with its description as detail", options[0])
	}
	if options[1].Label != "target main" {
		t.Fatalf("second option = %+v, want target main", options[1])
	}
}

// TestLocalPendingQuestionAbsent pins that a worker with no parked question
// reports none, and a parked approval is not read as a question.
func TestLocalPendingQuestionAbsent(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	item := workerQuestionItem("i1", w)
	h := newFactoryLocalHost(f, newFactoryWorkers(f), nil)
	if _, ok, err := h.PendingQuestion(context.Background(), item, w); err != nil || ok {
		t.Fatalf("pending question report = %v, %v; want none, nil", ok, err)
	}
	// A parked approval is a different kind and never read as a question.
	r := f.runtimes[w.AgentID].reg
	r.permMu.Lock()
	r.permissions[requestKey{Session: w.SessionID, ID: "tc-1"}] = make(chan Decision, 1)
	r.permMu.Unlock()
	if _, ok, err := h.PendingQuestion(context.Background(), item, w); err != nil || ok {
		t.Fatalf("pending approval report = %v, %v; want none, nil", ok, err)
	}
}

// TestLocalAnswerQuestionResolves pins that the local host delivers an answer
// to the parked question's own channel, and that the second answer is gone.
func TestLocalAnswerQuestionResolves(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	item := workerQuestionItem("i1", w)
	ch := parkWorkerQuestion(f.runtimes[w.AgentID].reg, w.SessionID, "q-1", json.RawMessage(`{"questions":[{"question":"proceed?"}]}`))
	h := newFactoryLocalHost(f, newFactoryWorkers(f), nil)
	a := Answers{Answers: []Answer{{Question: "proceed?", Answer: "yes"}}}
	if err := h.AnswerQuestion(context.Background(), item, w, "q-1", a); err != nil {
		t.Fatalf("AnswerQuestion: %v", err)
	}
	select {
	case got := <-ch:
		if len(got.Answers) != 1 || got.Answers[0].Answer != "yes" {
			t.Fatalf("delivered = %+v, want yes", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the question was not answered")
	}
	if err := h.AnswerQuestion(context.Background(), item, w, "q-1", a); !errors.Is(err, ErrGone) {
		t.Fatalf("late answer = %v, want ErrGone", err)
	}
}
