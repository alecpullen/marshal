package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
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

// workerQuestionHost is a factoryHost whose only seam is the worker question:
// the embedded nil interface makes any other host call panic, so a test proves
// the pass only asks for the pending question and answers it.
type workerQuestionHost struct {
	factoryHost
	question *factoryWorkerQuestion
	// answerErr is returned by AnswerQuestion, nil by default.
	answerErr error
	// answered is every Answers handed to AnswerQuestion, and questionIDs the
	// question ids they named.
	answered    []Answers
	questionIDs []string
}

func (h *workerQuestionHost) PendingQuestion(context.Context, FactoryItem, FactoryWorker) (factoryWorkerQuestion, bool, error) {
	if h.question == nil {
		return factoryWorkerQuestion{}, false, nil
	}
	return *h.question, true, nil
}

func (h *workerQuestionHost) AnswerQuestion(_ context.Context, _ FactoryItem, _ FactoryWorker, questionID string, a Answers) error {
	if h.answerErr != nil {
		return h.answerErr
	}
	h.answered = append(h.answered, a)
	h.questionIDs = append(h.questionIDs, questionID)
	return nil
}

// workerQuestionEffects is the minimal effects adapter the pass reads: one host
// registered as the local host.
type workerQuestionEffects struct {
	host *workerQuestionHost
}

func (f *workerQuestionEffects) Execute(context.Context, FactoryItem, FactoryEffect) (FactoryOutcome, error) {
	return FactoryOutcome{}, nil
}

func (f *workerQuestionEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return FactoryObservation{}, nil
}

func (f *workerQuestionEffects) factoryHosts() map[string]factoryHost {
	return map[string]factoryHost{factoryHostLocal: f.host}
}

// workerQuestionFixture is an approved work item with one dispatched implement
// effect and its worker, and a controller whose local host answers the question.
type workerQuestionFixture struct {
	t      *testing.T
	store  *FactoryStore
	ctl    *FactoryController
	host   *workerQuestionHost
	item   FactoryItem
	worker FactoryWorker
	now    time.Time
}

func newWorkerQuestionFixture(t *testing.T, question *factoryWorkerQuestion) *workerQuestionFixture {
	t.Helper()
	now := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	created, err := store.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	worker := FactoryWorker{AgentID: "w1", SessionID: "s1", Role: "implementer", SpawnEffectID: "spawn-1"}
	item, err := store.Update(created.ID, "seed", created.Version, json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
		req := factoryReq()
		req.Config.TargetBranch = "main"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: req.Config.MaxRounds, At: now}}
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{worker}
		factoryNextBased(dst, "implement", "implementer", 1, "", now)
		dst.Effects[len(dst.Effects)-1].Status = "dispatched"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	host := &workerQuestionHost{question: question}
	ctl := NewFactoryController(store, &workerQuestionEffects{host: host}, func() time.Time { return now })
	return &workerQuestionFixture{t: t, store: store, ctl: ctl, host: host, item: item, worker: worker, now: now}
}

// current reads the item as the journal holds it now.
func (f *workerQuestionFixture) current() FactoryItem {
	f.t.Helper()
	i, err := f.store.Get(f.item.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return i
}

func workerQuestionText(id, sessionID, question string, options ...string) *factoryWorkerQuestion {
	q := &factoryWorkerQuestion{ID: id, SessionID: sessionID}
	entry := factoryWorkerQuestionEntry{Question: question}
	for _, label := range options {
		entry.Options = append(entry.Options, FactoryChoice{Label: label})
	}
	q.Questions = []factoryWorkerQuestionEntry{entry}
	return q
}

// TestWorkerQuestionRecommendedAnsweredAutomatically pins D2: a question with
// exactly one question and one option labelled "(recommended)" is answered with
// that option, the suffix ignored, and the turn just carries on — the decision
// is never raised and the effect stays dispatched.
func TestWorkerQuestionRecommendedAnsweredAutomatically(t *testing.T) {
	q := workerQuestionText("q-1", "s1", "Should the guard cover the batch path?",
		"Leave the batch path alone (recommended)", "Cover the batch path too")
	f := newWorkerQuestionFixture(t, q)
	if err := f.ctl.handleWorkerQuestions(context.Background()); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	if len(f.host.answered) != 1 || len(f.host.answered[0].Answers) != 1 {
		t.Fatalf("answered = %+v, want one answer", f.host.answered)
	}
	if got := f.host.answered[0].Answers[0]; got.Question != "Should the guard cover the batch path?" || got.Answer != "Leave the batch path alone" {
		t.Fatalf("answer = %+v, want the recommendation without the suffix", got)
	}
	if len(f.host.questionIDs) != 1 || f.host.questionIDs[0] != "q-1" {
		t.Fatalf("question ids = %v, want q-1", f.host.questionIDs)
	}
	after := f.current()
	if after.Decision != nil {
		t.Fatalf("the answer raised a decision: %+v", after.Decision)
	}
	if after.State != "implementing" || len(after.Effects) != 1 || after.Effects[0].Status != "dispatched" {
		t.Fatalf("item = state %s effects %+v, want implementing and dispatched", after.State, after.Effects)
	}
	entry, ok := factoryEventOfKind(after, "worker_question_answered")
	if !ok {
		t.Fatalf("no worker_question_answered event: %+v", after.History)
	}
	if want := "Should the guard cover the batch path? → Leave the batch path alone"; entry.Message != want {
		t.Fatalf("event = %q, want %q", entry.Message, want)
	}
	if entry.EffectID != "e1" && entry.EffectID != after.Effects[0].ID {
		t.Fatalf("event names effect %q, want the effect that asked", entry.EffectID)
	}
}

// factoryEventOfKind returns the newest journal entry of one kind.
func factoryEventOfKind(i FactoryItem, kind string) (FactoryEvent, bool) {
	for n := len(i.History) - 1; n >= 0; n-- {
		if i.History[n].Kind == kind {
			return i.History[n], true
		}
	}
	return FactoryEvent{}, false
}

// TestWorkerQuestionWithoutRecommendationBecomesDecision pins D3: a question
// the factory does not answer becomes a question decision with the request's
// options, its pending request recorded, and the effect left dispatched.
func TestWorkerQuestionWithoutRecommendationBecomesDecision(t *testing.T) {
	q := workerQuestionText("q-1", "s1", "Should the guard cover the batch path?",
		"Leave the batch path alone", "Cover the batch path too")
	f := newWorkerQuestionFixture(t, q)
	if err := f.ctl.handleWorkerQuestions(context.Background()); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	if len(f.host.answered) != 0 {
		t.Fatalf("the factory answered a question with no recommendation: %+v", f.host.answered)
	}
	after := f.current()
	if after.State != "needs_input" || after.Decision == nil || after.Decision.Kind != "question" {
		t.Fatalf("item = state %s decision %+v, want needs_input on a question", after.State, after.Decision)
	}
	if got := after.Decision.Question; got != "Should the guard cover the batch path?" {
		t.Fatalf("decision question = %q", got)
	}
	if len(after.Decision.Choices) != 2 || after.Decision.Choices[0].Label != "Leave the batch path alone" {
		t.Fatalf("decision choices = %+v", after.Decision.Choices)
	}
	if after.Decision.EffectID != after.Effects[0].ID {
		t.Fatalf("decision effect = %q, want the dispatched effect %q", after.Decision.EffectID, after.Effects[0].ID)
	}
	if after.Decision.WorkerRequest == nil || after.Decision.WorkerRequest.SessionID != "s1" || after.Decision.WorkerRequest.QuestionID != "q-1" {
		t.Fatalf("decision worker request = %+v, want s1/q-1", after.Decision.WorkerRequest)
	}
	if len(after.Effects) != 1 || after.Effects[0].Status != "dispatched" {
		t.Fatalf("effects = %+v, want one dispatched", after.Effects)
	}
}

// TestAnswerWorkerQuestionResolvesRequest pins that answering the decision
// resolves the pending request through the host, clears the decision, restores
// the state the effect runs in, and leaves the effect dispatched with no new
// effect added.
func TestAnswerWorkerQuestionResolvesRequest(t *testing.T) {
	q := workerQuestionText("q-1", "s1", "Should the guard cover the batch path?",
		"Leave the batch path alone", "Cover the batch path too")
	f := newWorkerQuestionFixture(t, q)
	if err := f.ctl.handleWorkerQuestions(context.Background()); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	asked := f.current()
	if asked.Decision == nil || asked.Decision.WorkerRequest == nil {
		t.Fatalf("no worker question decision: %+v", asked.Decision)
	}
	answered, err := f.ctl.Command(context.Background(), asked.ID, FactoryCommand{
		Kind: "answer", RequestID: "answer-1", ExpectedVersion: asked.Version,
		DecisionID: asked.Decision.ID, Answer: "Cover the batch path too",
	})
	if err != nil {
		t.Fatalf("Command answer: %v", err)
	}
	if len(f.host.answered) != 1 || len(f.host.answered[0].Answers) != 1 {
		t.Fatalf("answered = %+v, want one answer delivered", f.host.answered)
	}
	if got := f.host.answered[0].Answers[0]; got.Question != "Should the guard cover the batch path?" || got.Answer != "Cover the batch path too" {
		t.Fatalf("answer = %+v", got)
	}
	if got := f.host.questionIDs[0]; got != "q-1" {
		t.Fatalf("question id = %q, want q-1", got)
	}
	if answered.Decision != nil {
		t.Fatalf("the decision was not cleared: %+v", answered.Decision)
	}
	if answered.State != "implementing" {
		t.Fatalf("state = %s, want implementing", answered.State)
	}
	if len(answered.Effects) != 1 || answered.Effects[0].Status != "dispatched" {
		t.Fatalf("effects = %+v, want the one effect still dispatched and no new effect", answered.Effects)
	}
	if entry, ok := factoryEventOfKind(answered, factoryAnswerKind); !ok || entry.Message != "Cover the batch path too" {
		t.Fatalf("answer events = %+v", answered.History)
	}
}

// TestWorkerQuestionGoneClearsDecision pins that a decision whose pending
// request has gone is cleared at the next pass, with an event saying so, and
// the item returns to the state its effect runs in. Answering an already-gone
// decision clears it the same way.
func TestWorkerQuestionGoneClearsDecision(t *testing.T) {
	q := workerQuestionText("q-1", "s1", "Should the guard cover the batch path?",
		"Leave the batch path alone", "Cover the batch path too")
	t.Run("at the next pass", func(t *testing.T) {
		f := newWorkerQuestionFixture(t, q)
		if err := f.ctl.handleWorkerQuestions(context.Background()); err != nil {
			t.Fatalf("the first pass failed: %v", err)
		}
		f.host.question = nil
		if err := f.ctl.handleWorkerQuestions(context.Background()); err != nil {
			t.Fatalf("the second pass failed: %v", err)
		}
		after := f.current()
		if after.Decision != nil {
			t.Fatalf("the gone decision was not cleared: %+v", after.Decision)
		}
		if after.State != "implementing" {
			t.Fatalf("state = %s, want implementing", after.State)
		}
		if len(after.Effects) != 1 || after.Effects[0].Status != "dispatched" {
			t.Fatalf("effects = %+v, want one dispatched", after.Effects)
		}
		if _, ok := factoryEventOfKind(after, "worker_question_gone"); !ok {
			t.Fatalf("no worker_question_gone event: %+v", after.History)
		}
	})
	t.Run("answering a gone request", func(t *testing.T) {
		f := newWorkerQuestionFixture(t, q)
		if err := f.ctl.handleWorkerQuestions(context.Background()); err != nil {
			t.Fatalf("the pass failed: %v", err)
		}
		asked := f.current()
		f.host.answerErr = ErrGone
		answered, err := f.ctl.Command(context.Background(), asked.ID, FactoryCommand{
			Kind: "answer", RequestID: "answer-gone", ExpectedVersion: asked.Version,
			DecisionID: asked.Decision.ID, Answer: "Leave the batch path alone",
		})
		if err != nil {
			t.Fatalf("answering a gone request failed: %v", err)
		}
		if answered.Decision != nil {
			t.Fatalf("the gone decision was not cleared: %+v", answered.Decision)
		}
		if answered.State != "implementing" {
			t.Fatalf("state = %s, want implementing", answered.State)
		}
		if _, ok := factoryEventOfKind(answered, "worker_question_gone"); !ok {
			t.Fatalf("no worker_question_gone event: %+v", answered.History)
		}
	})
}

// TestWorkerQuestionRecommendationSwitchOff pins that a project that turned the
// policy off leaves the recommended question to the person: it becomes a
// decision and the factory answers nothing.
func TestWorkerQuestionRecommendationSwitchOff(t *testing.T) {
	q := workerQuestionText("q-1", "s1", "Should the guard cover the batch path?",
		"Leave the batch path alone (recommended)", "Cover the batch path too")
	f := newWorkerQuestionFixture(t, q)
	off := false
	f.ctl.projectSettings = func(string) (ProjectSettings, bool) {
		return ProjectSettings{FactoryDefaults: &FactoryDefaults{AutoAnswerRecommendation: &off}}, true
	}
	if err := f.ctl.handleWorkerQuestions(context.Background()); err != nil {
		t.Fatalf("the pass failed: %v", err)
	}
	if len(f.host.answered) != 0 {
		t.Fatalf("the factory answered with the policy off: %+v", f.host.answered)
	}
	after := f.current()
	if after.Decision == nil || after.Decision.Kind != "question" || after.State != "needs_input" {
		t.Fatalf("item = state %s decision %+v, want a question decision", after.State, after.Decision)
	}
	if after.Decision.WorkerRequest == nil || after.Decision.WorkerRequest.QuestionID != "q-1" {
		t.Fatalf("decision worker request = %+v", after.Decision.WorkerRequest)
	}
}

// TestStopWorkerNamesPendingQuestion pins D4 for stop_worker: a worker whose
// session waits on a question refuses the stop with a message that names the
// question, not "turn is not confirmed idle", and its runtime stays live.
func TestStopWorkerNamesPendingQuestion(t *testing.T) {
	ctx := context.Background()
	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")
	params := json.RawMessage(`{"sessionId":"` + sw.w.SessionID + `","questionId":"q-1","questions":[{"question":"Should the guard cover the batch path?","options":[{"label":"Cover it"},{"label":"Leave it"}]}]}`)
	parkWorkerQuestion(sw.f.runtimes[sw.w.AgentID].reg, sw.w.SessionID, "q-1", params)

	_, err := sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version))
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("stop_worker error = %v, want ErrFactoryConflict", err)
	}
	if !strings.Contains(err.Error(), "the worker is waiting on a question: Should the guard cover the batch path?") {
		t.Fatalf("the refusal does not name the question: %v", err)
	}
	if strings.Contains(err.Error(), "turn is not confirmed idle") {
		t.Fatalf("the refusal still says the turn is not confirmed idle: %v", err)
	}
	if !sw.live() {
		t.Fatal("the refused stop_worker ended the runtime")
	}
	cur, err := sw.s.Get(sw.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cur.Decision == nil || cur.Decision.Kind != "recovery" {
		t.Fatalf("the refused stop_worker settled the recovery decision: %+v", cur.Decision)
	}
	// The recovery message names it too.
	note := sw.c.factoryPendingQuestionNote(ctx, cur, &sw.w)
	if want := "the worker is waiting on a question: Should the guard cover the batch path?; answer it on the item"; note != want {
		t.Fatalf("pending question note = %q, want %q", note, want)
	}
}
