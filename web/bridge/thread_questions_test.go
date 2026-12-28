package bridge

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func threadAskQuestion(id, question string, choices ...string) map[string]any {
	list := make([]map[string]any, 0, len(choices))
	for _, label := range choices {
		list = append(list, map[string]any{"label": label, "effect": "leads to " + label})
	}
	return map[string]any{
		"id":          id,
		"question":    question,
		"why":         "the plan depends on it",
		"choices":     list,
		"recommended": 0,
	}
}

func threadAskSet(t *testing.T, fx *threadAccessFixture, token string, intro string, questions ...map[string]any) map[string]any {
	t.Helper()
	return fx.ok(t, token, threadToolAsk, map[string]any{
		"intro":     intro,
		"questions": questions,
	})
}

func TestThreadAskStoresASet(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.clearPending(t, rec)

	value := threadAskSet(t, fx, token, "Two things I cannot decide.",
		threadAskQuestion("q-one", "Which layout?", "Side by side", "A list"),
		threadAskQuestion("q-two", "Which name?", "Accounts", "Members"))
	if value["asked"] != float64(2) {
		t.Fatalf("thread_ask = %v, want asked 2", value)
	}
	if msg, _ := value["message"].(string); !strings.Contains(msg, "End your turn now") {
		t.Fatalf("thread_ask message = %q", msg)
	}

	updated, err := fx.threads().store.Get(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	view := fx.srv.threadView(updated)
	if view.State != "asking" || view.Line != "2 questions for you" {
		t.Fatalf("view = state %q line %q, want asking with the count", view.State, view.Line)
	}
	if view.Questions == nil || len(view.Questions.Questions) != 2 || view.Questions.ID == "" {
		t.Fatalf("view questions = %+v", view.Questions)
	}
	if view.Questions.Intro != "Two things I cannot decide." {
		t.Fatalf("intro = %q", view.Questions.Intro)
	}

	// The set survives a restart, and is worked out with no session at all.
	reopened, err := openThreadStore(fx.fleet.stateDir, fx.fleet.now)
	if err != nil {
		t.Fatalf("openThreadStore: %v", err)
	}
	stored, err := reopened.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Open == nil || len(stored.Open.Questions) != 2 {
		t.Fatalf("stored questions = %+v", stored)
	}
	noSession := updated
	noSession.SessionID = ""
	state, line := fx.srv.threadState(noSession)
	if state != "asking" || line != "2 questions for you" {
		t.Fatalf("state with no session = %q %q", state, line)
	}

	// One question reads in the singular.
	threadAskSet(t, fx, token, "", threadAskQuestion("q-one", "Which layout?", "Side by side", "A list"))
	updated, err = fx.threads().store.Get(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state, line := fx.srv.threadState(updated); state != "asking" || line != "1 question for you" {
		t.Fatalf("one question state = %q %q", state, line)
	}
}

func TestThreadAskRefusals(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)

	long := strings.Repeat("x", threadQuestionTextLimit+1)
	five := []string{"a", "b", "c", "d", "e"}
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{
			name: "too many questions",
			args: map[string]any{"questions": []map[string]any{
				threadAskQuestion("q-1", "One?", five...),
				threadAskQuestion("q-2", "Two?", five...),
				threadAskQuestion("q-3", "Three?", five...),
				threadAskQuestion("q-4", "Four?", five...),
				threadAskQuestion("q-5", "Five?", five...),
				threadAskQuestion("q-6", "Six?", five...),
			}},
			want: "at most 5 questions",
		},
		{
			name: "too few choices",
			args: map[string]any{"questions": []map[string]any{threadAskQuestion("q-1", "Which?", "Only")}},
			want: "between 2 and 5 choices",
		},
		{
			name: "too many choices",
			args: map[string]any{"questions": []map[string]any{threadAskQuestion("q-1", "Which?", "a", "b", "c", "d", "e", "f")}},
			want: "between 2 and 5 choices",
		},
		{
			name: "recommended out of range",
			args: map[string]any{"questions": []map[string]any{{
				"id": "q-1", "question": "Which?",
				"choices":     []map[string]any{{"label": "a"}, {"label": "b"}},
				"recommended": 2,
			}}},
			want: "recommended choice",
		},
		{
			name: "recommended negative",
			args: map[string]any{"questions": []map[string]any{{
				"id": "q-1", "question": "Which?",
				"choices":     []map[string]any{{"label": "a"}, {"label": "b"}},
				"recommended": -1,
			}}},
			want: "recommended choice",
		},
		{
			name: "duplicate ids",
			args: map[string]any{"questions": []map[string]any{
				threadAskQuestion("q-1", "One?", "a", "b"),
				threadAskQuestion("q-1", "Two?", "a", "b"),
			}},
			want: "used more than once",
		},
		{
			name: "id with an invalid form",
			args: map[string]any{"questions": []map[string]any{threadAskQuestion("Q_One", "One?", "a", "b")}},
			want: "holds only a-z, 0-9 and -",
		},
		{
			name: "missing id",
			args: map[string]any{"questions": []map[string]any{threadAskQuestion("", "One?", "a", "b")}},
			want: "an id is required",
		},
		{
			name: "missing question text",
			args: map[string]any{"questions": []map[string]any{threadAskQuestion("q-1", "  ", "a", "b")}},
			want: "a question is required",
		},
		{
			name: "question too long",
			args: map[string]any{"questions": []map[string]any{threadAskQuestion("q-1", long, "a", "b")}},
			want: "at most 1000 bytes",
		},
		{
			name: "missing choice label",
			args: map[string]any{"questions": []map[string]any{{
				"id": "q-1", "question": "Which?",
				"choices":     []map[string]any{{"label": "a"}, {"label": " "}},
				"recommended": 0,
			}}},
			want: "every choice needs a label",
		},
		{
			name: "why too long",
			args: map[string]any{"questions": []map[string]any{{
				"id": "q-1", "question": "Which?", "why": long,
				"choices":     []map[string]any{{"label": "a"}, {"label": "b"}},
				"recommended": 0,
			}}},
			want: "why is at most 1000 bytes",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reply, value := runFactoryTool(t, fx.srv, token, threadToolAsk, tc.args)
			if !reply.IsError {
				t.Fatalf("thread_ask succeeded: %v", value)
			}
			if code, _ := value["code"].(string); code != factoryCodeInvalidInput {
				t.Fatalf("code = %q, want invalid_input", code)
			}
			msg, _ := value["message"].(string)
			if !strings.Contains(msg, tc.want) {
				t.Fatalf("message = %q, want it to mention %q", msg, tc.want)
			}
			if tc.name != "too many questions" && !strings.Contains(msg, "Question") {
				t.Fatalf("message = %q, want it to name the question", msg)
			}
		})
	}
	// No refused call stored a set.
	stored, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Open != nil {
		t.Fatalf("a refused ask stored a set: %+v", stored.Open)
	}
}

func TestThreadAskReplacesAndWithdraws(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.clearPending(t, rec)

	threadAskSet(t, fx, token, "First ask.",
		threadAskQuestion("q-one", "One?", "a", "b"),
		threadAskQuestion("q-two", "Two?", "a", "b"))
	first, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if first.Open == nil || len(first.Open.Questions) != 2 {
		t.Fatalf("first set = %+v", first.Open)
	}

	// A second ask replaces the open one with a new set id.
	threadAskSet(t, fx, token, "Second ask.", threadAskQuestion("q-three", "Three?", "a", "b"))
	second, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second.Open == nil || len(second.Open.Questions) != 1 || second.Open.Questions[0].ID != "q-three" {
		t.Fatalf("second set = %+v", second.Open)
	}
	if second.Open.ID == first.Open.ID {
		t.Fatal("a replacement kept the old set id")
	}

	// An empty list withdraws the open set.
	value := fx.ok(t, token, threadToolAsk, map[string]any{"questions": []map[string]any{}})
	if withdrawn, _ := value["withdrawn"].(bool); !withdrawn {
		t.Fatalf("empty thread_ask = %v, want withdrawn", value)
	}
	after, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Open != nil {
		t.Fatalf("withdrawn set still open: %+v", after.Open)
	}
	updated, err := fx.threads().store.Get(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view := fx.srv.threadView(updated); view.Questions != nil {
		t.Fatalf("view questions after withdraw = %+v", view.Questions)
	}
	if state, _ := fx.srv.threadState(updated); state == "asking" {
		t.Fatal("thread still asking after withdraw")
	}
}

func TestThreadReadyWaitsForAnswers(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.clearPending(t, rec)
	plan := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the thing", 1)

	threadAskSet(t, fx, token, "", threadAskQuestion("q-one", "Which?", "a", "b"))
	reply, value := runFactoryTool(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Card",
		"plans": []map[string]any{readyPlan(plan, "one", nil)},
	})
	if !reply.IsError {
		t.Fatalf("thread_ready succeeded with an open question set: %v", value)
	}
	msg, _ := value["message"].(string)
	want := "Your questions are not answered yet. Wait for the answers, or take the questions back with an empty thread_ask."
	if msg != want {
		t.Fatalf("thread_ready message = %q, want %q", msg, want)
	}

	// Taking the questions back lets the card be made.
	fx.ok(t, token, threadToolAsk, map[string]any{"questions": []map[string]any{}})
	fx.makeReadyCard(t, token, "Card", readyPlan(plan, "one", nil))
}

func choiceOf(i int) *int { return &i }

// threadAskedSet creates a thread with one open set of two questions and returns
// its set id and a valid answer request.
func threadAskedSet(t *testing.T, fx *threadAccessFixture) (threadRecord, string, contract.ThreadAnswersRequest) {
	t.Helper()
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.clearPending(t, rec)
	threadAskSet(t, fx, token, "Two questions.",
		threadAskQuestion("q-one", "Which layout?", "Side by side", "A list"),
		threadAskQuestion("q-two", "Which name?", "Accounts", "Members"))
	stored, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Open == nil {
		t.Fatal("no open set")
	}
	req := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{
		{ID: "q-one", Choice: choiceOf(1)},
		{ID: "q-two", Decide: true},
	}}
	return rec, stored.Open.ID, req
}

func TestThreadAnswersStartATurn(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec, set, req := threadAskedSet(t, fx)
	respRec := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/questions/"+set+"/answers", req, nil)
	if respRec.Code != http.StatusAccepted {
		t.Fatalf("answers = %d %s", respRec.Code, respRec.Body.String())
	}
	var view contract.Thread
	decodeBody(t, respRec, &view)
	if view.State != contract.ThreadWorking || view.Questions != nil {
		t.Fatalf("view = state %q questions %+v, want working with no open set", view.State, view.Questions)
	}

	msg, ok, err := fx.threads().store.Pending(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("no message waiting for the agent")
	}
	if msg.RequestID != threadAnswerIDPrefix+set {
		t.Fatalf("message request id = %q, want %q", msg.RequestID, threadAnswerIDPrefix+set)
	}
	if !strings.HasPrefix(msg.Text, "Here are my answers.") {
		t.Fatalf("message = %q", msg.Text)
	}
	if !strings.Contains(msg.Text, "- Which layout? \u2192 A list") {
		t.Fatalf("message = %q, want the chosen answer", msg.Text)
	}
	if !strings.Contains(msg.Text, "- Which name? \u2192 you decide; take your recommendation: Accounts") {
		t.Fatalf("message = %q, want the decide line", msg.Text)
	}

	after, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Open != nil || after.Outbox != nil {
		t.Fatalf("record = open %+v outbox %+v, want the set answered and sent", after.Open, after.Outbox)
	}
	if after.AnsweredID != set || after.AnsweredDigest == "" {
		t.Fatalf("answered = %q %q", after.AnsweredID, after.AnsweredDigest)
	}
	if d := after.Decisions["q-one"]; d.Answer != "A list" || d.Assumed || len(d.Options) != 1 || d.Options[0] != "Side by side" {
		t.Fatalf("q-one decision = %+v", d)
	}
	if d := after.Decisions["q-two"]; d.Answer != "Accounts" || !d.Assumed {
		t.Fatalf("q-two decision = %+v", d)
	}
}

func TestThreadAnswersWaitBehindAMessage(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec, set, req := threadAskedSet(t, fx)
	blocker := contract.PromptRequest{RequestID: "msg-blocker", Text: "a person's message"}
	if err := fx.threads().store.PutPending(rec.ID, blocker); err != nil {
		t.Fatal(err)
	}
	respRec := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/questions/"+set+"/answers", req, nil)
	if respRec.Code != http.StatusAccepted {
		t.Fatalf("answers = %d %s", respRec.Code, respRec.Body.String())
	}
	pending, ok, err := fx.threads().store.Pending(rec.ID)
	if err != nil || !ok || pending.RequestID != "msg-blocker" {
		t.Fatalf("pending = (%+v, %v, %v), want the blocker untouched", pending, ok, err)
	}
	after, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Open != nil {
		t.Fatalf("open set still there: %+v", after.Open)
	}
	if after.Outbox == nil || after.Outbox.RequestID != threadAnswerIDPrefix+set {
		t.Fatalf("outbox = %+v, want the answer message kept", after.Outbox)
	}

	// A later pass sends the kept message once the blocker is gone.
	if err := fx.threads().store.DropPending(rec.ID, "msg-blocker"); err != nil {
		t.Fatal(err)
	}
	if err := fx.srv.threadSendAnswers(rec.ID); err != nil {
		t.Fatalf("threadSendAnswers: %v", err)
	}
	pending, ok, err = fx.threads().store.Pending(rec.ID)
	if err != nil || !ok || pending.RequestID != threadAnswerIDPrefix+set {
		t.Fatalf("pending after pass = (%+v, %v, %v)", pending, ok, err)
	}
	after, err = fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Outbox != nil {
		t.Fatalf("outbox after pass = %+v, want cleared", after.Outbox)
	}
}

func TestThreadAnswersSurviveACrash(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec, set, req := threadAskedSet(t, fx)
	blocker := contract.PromptRequest{RequestID: "msg-blocker", Text: "a person's message"}
	if err := fx.threads().store.PutPending(rec.ID, blocker); err != nil {
		t.Fatal(err)
	}
	respRec := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/questions/"+set+"/answers", req, nil)
	if respRec.Code != http.StatusAccepted {
		t.Fatalf("answers = %d %s", respRec.Code, respRec.Body.String())
	}

	reopened, err := openThreadStore(fx.fleet.stateDir, fx.fleet.now)
	if err != nil {
		t.Fatalf("openThreadStore: %v", err)
	}
	onDisk, err := reopened.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if onDisk.Outbox == nil || onDisk.Outbox.RequestID != threadAnswerIDPrefix+set {
		t.Fatalf("outbox on disk = %+v", onDisk.Outbox)
	}
	if err := reopened.DropPending(rec.ID, "msg-blocker"); err != nil {
		t.Fatal(err)
	}
	// Stand in for the daemon after a restart: it serves the store opened again.
	original := fx.threads().store
	fx.threads().store = reopened
	defer func() { fx.threads().store = original }()
	if err := fx.srv.threadSendAnswers(rec.ID); err != nil {
		t.Fatalf("threadSendAnswers: %v", err)
	}
	pending, ok, err := reopened.Pending(rec.ID)
	if err != nil || !ok || pending.RequestID != threadAnswerIDPrefix+set {
		t.Fatalf("pending = (%+v, %v, %v), want the answer message sent once", pending, ok, err)
	}
	// A second send is the same request ID again and changes nothing.
	if err := fx.srv.threadSendAnswers(rec.ID); err != nil {
		t.Fatalf("second threadSendAnswers: %v", err)
	}
	again, ok, err := reopened.Pending(rec.ID)
	if err != nil || !ok || again.RequestID != pending.RequestID || again.Text != pending.Text {
		t.Fatalf("pending after repeat = (%+v, %v, %v)", again, ok, err)
	}
	after, err := reopened.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Outbox != nil {
		t.Fatalf("outbox after send = %+v, want cleared", after.Outbox)
	}
}

func TestThreadAnswersRepeat(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec, set, req := threadAskedSet(t, fx)
	path := "/api/threads/" + rec.ID + "/questions/" + set + "/answers"
	first := doReq(t, fx.srv, http.MethodPost, path, req, nil)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first answers = %d %s", first.Code, first.Body.String())
	}
	before, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	second := doReq(t, fx.srv, http.MethodPost, path, req, nil)
	if second.Code != http.StatusAccepted {
		t.Fatalf("repeat answers = %d %s", second.Code, second.Body.String())
	}
	after, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.AnsweredID != before.AnsweredID || after.AnsweredDigest != before.AnsweredDigest {
		t.Fatalf("repeat changed the answered record: %+v -> %+v", before, after)
	}
	// The first turn is already on its way and delivery may have drained the
	// waiting slot; what a repeat must not do is compose a second message.
	if after.Outbox != nil {
		t.Fatalf("repeat left an outbox = %+v, want none", after.Outbox)
	}
	if after.AnsweredID != set {
		t.Fatalf("answered id = %q, want %q", after.AnsweredID, set)
	}

	other := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{
		{ID: "q-one", Choice: choiceOf(0)},
		{ID: "q-two", Decide: true},
	}}
	conflict := doReq(t, fx.srv, http.MethodPost, path, other, nil)
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "conflict") {
		t.Fatalf("different body = %d %s, want 409 conflict", conflict.Code, conflict.Body.String())
	}
}

func TestThreadAnswersRefusals(t *testing.T) {
	type refusalCase struct {
		name   string
		setup  func(t *testing.T, fx *threadAccessFixture) (threadRecord, string, contract.ThreadAnswersRequest, map[string]string)
		status int
		code   string
	}
	validReq := func() contract.ThreadAnswersRequest {
		return contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{
			{ID: "q-one", Choice: choiceOf(0)},
			{ID: "q-two", Text: "fine"},
		}}
	}
	cases := []refusalCase{
		{
			name: "missing question",
			setup: func(t *testing.T, fx *threadAccessFixture) (threadRecord, string, contract.ThreadAnswersRequest, map[string]string) {
				rec := fx.newThread(fx.projectID)
				token := fx.enroll(t, rec)
				fx.clearPending(t, rec)
				threadAskSet(t, fx, token, "",
					threadAskQuestion("q-one", "One?", "a", "b"),
					threadAskQuestion("q-two", "Two?", "a", "b"))
				stored, _ := fx.threads().store.Questions(rec.ID)
				req := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{{ID: "q-one", Choice: choiceOf(0)}}}
				return rec, stored.Open.ID, req, nil
			},
			status: http.StatusBadRequest,
			code:   "invalid_input",
		},
		{
			name: "two forms for one",
			setup: func(t *testing.T, fx *threadAccessFixture) (threadRecord, string, contract.ThreadAnswersRequest, map[string]string) {
				rec, set, _ := threadAskedSet(t, fx)
				req := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{
					{ID: "q-one", Choice: choiceOf(0), Text: "also this"},
					{ID: "q-two", Text: "fine"},
				}}
				return rec, set, req, nil
			},
			status: http.StatusBadRequest,
			code:   "invalid_input",
		},
		{
			name: "unknown choice",
			setup: func(t *testing.T, fx *threadAccessFixture) (threadRecord, string, contract.ThreadAnswersRequest, map[string]string) {
				rec, set, _ := threadAskedSet(t, fx)
				req := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{
					{ID: "q-one", Choice: choiceOf(5)},
					{ID: "q-two", Text: "fine"},
				}}
				return rec, set, req, nil
			},
			status: http.StatusBadRequest,
			code:   "invalid_input",
		},
		{
			name: "an agent",
			setup: func(t *testing.T, fx *threadAccessFixture) (threadRecord, string, contract.ThreadAnswersRequest, map[string]string) {
				rec := fx.newThread(fx.projectID)
				token := fx.enroll(t, rec)
				fx.clearPending(t, rec)
				threadAskSet(t, fx, token, "",
					threadAskQuestion("q-one", "One?", "a", "b"),
					threadAskQuestion("q-two", "Two?", "a", "b"))
				stored, _ := fx.threads().store.Questions(rec.ID)
				return rec, stored.Open.ID, validReq(), map[string]string{"Authorization": "Bearer " + token}
			},
			status: http.StatusForbidden,
			code:   "not_allowed",
		},
		{
			name: "a closed thread",
			setup: func(t *testing.T, fx *threadAccessFixture) (threadRecord, string, contract.ThreadAnswersRequest, map[string]string) {
				rec, set, _ := threadAskedSet(t, fx)
				if _, err := fx.threads().store.Update(rec.ID, func(r *threadRecord) bool {
					r.Closed = true
					return true
				}); err != nil {
					t.Fatal(err)
				}
				return rec, set, validReq(), nil
			},
			status: http.StatusConflict,
			code:   "closed",
		},
		{
			name: "a set that was replaced",
			setup: func(t *testing.T, fx *threadAccessFixture) (threadRecord, string, contract.ThreadAnswersRequest, map[string]string) {
				rec := fx.newThread(fx.projectID)
				token := fx.enroll(t, rec)
				fx.clearPending(t, rec)
				threadAskSet(t, fx, token, "",
					threadAskQuestion("q-one", "One?", "a", "b"),
					threadAskQuestion("q-two", "Two?", "a", "b"))
				first, _ := fx.threads().store.Questions(rec.ID)
				threadAskSet(t, fx, token, "", threadAskQuestion("q-one", "One again?", "a", "b"))
				return rec, first.Open.ID, validReq(), nil
			},
			status: http.StatusNotFound,
			code:   "not_found",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newThreadReadyFixture(t)
			rec, set, req, headers := tc.setup(t, fx)
			resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/questions/"+set+"/answers", req, headers)
			if resp.Code != tc.status {
				t.Fatalf("status = %d %s, want %d", resp.Code, resp.Body.String(), tc.status)
			}
			if !strings.Contains(resp.Body.String(), tc.code) {
				t.Fatalf("body = %s, want it to name %q", resp.Body.String(), tc.code)
			}
		})
	}
}

func TestThreadAnswersPicturesAreNamed(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.clearPending(t, rec)
	threadAskSet(t, fx, token, "", map[string]any{
		"id": "look-one", "question": "How should it look?", "look": true,
		"choices":     []map[string]any{{"label": "Like the settings page"}, {"label": "Something else"}},
		"recommended": 0,
	})
	stored, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	req := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{{
		ID: "look-one",
		Pictures: []contract.FactoryPictureUpload{{
			Name:  "look.png",
			About: "what I mean",
			Data:  testPNG(7),
		}},
	}}}
	respRec := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/questions/"+stored.Open.ID+"/answers", req, nil)
	if respRec.Code != http.StatusAccepted {
		t.Fatalf("answers = %d %s", respRec.Code, respRec.Body.String())
	}
	msg, ok, err := fx.threads().store.Pending(rec.ID)
	if err != nil || !ok {
		t.Fatalf("pending = (%+v, %v, %v)", msg, ok, err)
	}
	if !strings.Contains(msg.Text, "look.png") {
		t.Fatalf("message = %q, want the picture named", msg.Text)
	}
	if !strings.Contains(msg.Text, "The builder will see it. Refer to it by its name in the plan.") {
		t.Fatalf("message = %q, want the picture sentence", msg.Text)
	}
	after, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	d := after.Decisions["look-one"]
	if len(d.Pictures) != 1 || d.Pictures[0].Name != "look.png" || d.Pictures[0].SHA256 == "" || d.Pictures[0].Bytes == 0 {
		t.Fatalf("stored picture = %+v", d.Pictures)
	}
}

func threadCardBrief(t *testing.T, result map[string]any, index int) map[string]any {
	t.Helper()
	card, _ := result["card"].(map[string]any)
	plans, _ := card["plans"].([]any)
	if index >= len(plans) {
		t.Fatalf("card has %d plans, want plan %d: %v", len(plans), index, result)
	}
	plan, _ := plans[index].(map[string]any)
	brief, _ := plan["brief"].(map[string]any)
	if brief == nil {
		t.Fatalf("plan %d has no brief: %v", index, plan)
	}
	return brief
}

func threadBriefDecision(t *testing.T, brief map[string]any, id string) map[string]any {
	t.Helper()
	decisions, _ := brief["decisions"].([]any)
	for _, raw := range decisions {
		d, _ := raw.(map[string]any)
		if d["id"] == id {
			return d
		}
	}
	t.Fatalf("brief has no decision %q: %v", id, brief)
	return nil
}

func threadBriefDecisionIDs(brief map[string]any) []string {
	decisions, _ := brief["decisions"].([]any)
	out := make([]string, 0, len(decisions))
	for _, raw := range decisions {
		d, _ := raw.(map[string]any)
		id, _ := d["id"].(string)
		out = append(out, id)
	}
	return out
}

func factoryDecisionByID(t *testing.T, brief *FactoryBrief, id string) FactoryBriefDecision {
	t.Helper()
	if brief == nil {
		t.Fatalf("the draft has no brief, want decision %q", id)
	}
	for _, d := range brief.Decisions {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("the draft's brief has no decision %q: %+v", id, brief.Decisions)
	return FactoryBriefDecision{}
}

func TestAnswersAreTheDaemonsWords(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.clearPending(t, rec)
	threadAskSet(t, fx, token, "",
		threadAskQuestion("q-one", "Which layout?", "Side by side", "A list"),
		threadAskQuestion("q-two", "Which name?", "Accounts", "Members"))
	stored, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	req := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{
		{ID: "q-one", Choice: choiceOf(1)},
		{ID: "q-two", Text: "Ledger"},
	}}
	resp := doReq(t, fx.srv, http.MethodPost,
		"/api/threads/"+rec.ID+"/questions/"+stored.Open.ID+"/answers", req, nil)
	if resp.Code != http.StatusAccepted {
		t.Fatalf("answers = %d %s", resp.Code, resp.Body.String())
	}

	plan := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the thing", 1)
	agentBrief := map[string]any{
		"problem": "the page is crowded",
		"decisions": []map[string]any{
			{"id": "q-one", "question": "Which layout?", "answer": "Side by side",
				"why": "so the page fits", "options": []string{"Side by side"}},
			{"id": "keep-one", "question": "Keep the header?", "answer": "Yes", "why": "it names the page"},
		},
	}
	result := fx.makeReadyCard(t, token, "The work",
		readyPlan(plan, "one", map[string]any{"brief": agentBrief}))
	brief := threadCardBrief(t, result, 0)
	if brief["problem"] != "the page is crowded" {
		t.Fatalf("brief problem = %v", brief["problem"])
	}
	qOne := threadBriefDecision(t, brief, "q-one")
	if qOne["answer"] != "A list" || qOne["source"] != contract.FactoryBriefAnswered {
		t.Fatalf("q-one = %v, want the person's answer as the daemon's words", qOne)
	}
	if qOne["why"] != "so the page fits" {
		t.Fatalf("q-one why = %v, want the agent's why", qOne["why"])
	}
	options, _ := qOne["options"].([]any)
	if len(options) != 1 || options[0] != "Side by side" {
		t.Fatalf("q-one options = %v, want the other choice", options)
	}
	qTwo := threadBriefDecision(t, brief, "q-two")
	if qTwo["answer"] != "Ledger" || qTwo["source"] != contract.FactoryBriefAnswered {
		t.Fatalf("q-two = %v", qTwo)
	}
	keep := threadBriefDecision(t, brief, "keep-one")
	if keep["source"] != contract.FactoryBriefAssumed || keep["answer"] != "Yes" {
		t.Fatalf("keep-one = %v, want the agent's own assumption", keep)
	}
	ids := threadBriefDecisionIDs(brief)
	want := []string{"q-one", "q-two", "keep-one"}
	if len(ids) != len(want) {
		t.Fatalf("decision order = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("decision order = %v, want %v", ids, want)
		}
	}
}

func TestBriefWithAnswersHoldsAtMostTwentyDecisions(t *testing.T) {
	brief := &FactoryBrief{}
	for i := 0; i < factoryBriefDecisions; i++ {
		brief.Decisions = append(brief.Decisions, FactoryBriefDecision{
			ID:       fmt.Sprintf("own-%02d", i),
			Question: "Own?",
			Answer:   "Yes",
		})
	}
	decisions := map[string]threadAnswered{}
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("asked-%02d", i)
		decisions[id] = threadAnswered{Question: "Asked?", Answer: "This", Order: i}
	}
	out := threadBriefWithAnswers(brief, decisions)
	if len(out.Decisions) != factoryBriefDecisions {
		t.Fatalf("decisions = %d, want %d", len(out.Decisions), factoryBriefDecisions)
	}
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("asked-%02d", i)
		if out.Decisions[i].ID != id || out.Decisions[i].Source != FactoryBriefAnswered {
			t.Fatalf("decision %d = %+v, want the person's answer %q first", i, out.Decisions[i], id)
		}
	}
}

func TestDecideIsAnAssumption(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.clearPending(t, rec)
	threadAskSet(t, fx, token, "", threadAskQuestion("q-one", "Which layout?", "Side by side", "A list"))
	stored, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	req := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{{ID: "q-one", Decide: true}}}
	resp := doReq(t, fx.srv, http.MethodPost,
		"/api/threads/"+rec.ID+"/questions/"+stored.Open.ID+"/answers", req, nil)
	if resp.Code != http.StatusAccepted {
		t.Fatalf("answers = %d %s", resp.Code, resp.Body.String())
	}

	plan := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the thing", 1)
	result := fx.makeReadyCard(t, token, "The work", readyPlan(plan, "one", nil))
	d := threadBriefDecision(t, threadCardBrief(t, result, 0), "q-one")
	if d["answer"] != "Side by side" {
		t.Fatalf("decision answer = %v, want the recommended choice", d["answer"])
	}
	if d["source"] != contract.FactoryBriefAssumed {
		t.Fatalf("decision source = %v, want assumed", d["source"])
	}
}

func TestAnsweredSurvivesThePress(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.clearPending(t, rec)
	threadAskSet(t, fx, token, "",
		threadAskQuestion("q-one", "Which layout?", "Side by side", "A list"),
		threadAskQuestion("q-two", "Which name?", "Accounts", "Members"))
	stored, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	req := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{
		{ID: "q-one", Choice: choiceOf(1)},
		{ID: "q-two", Decide: true},
	}}
	resp := doReq(t, fx.srv, http.MethodPost,
		"/api/threads/"+rec.ID+"/questions/"+stored.Open.ID+"/answers", req, nil)
	if resp.Code != http.StatusAccepted {
		t.Fatalf("answers = %d %s", resp.Code, resp.Body.String())
	}

	plan := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the thing", 1)
	agentBrief := map[string]any{"decisions": []map[string]any{
		{"id": "q-one", "question": "Which layout?", "answer": "Side by side"},
	}}
	result := fx.makeReadyCard(t, token, "The work",
		readyPlan(plan, "one", map[string]any{"brief": agentBrief}))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	press, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
	if press.Code != http.StatusOK {
		t.Fatalf("press = %d %s", press.Code, press.Body.String())
	}
	item := fx.itemByPlan(t, "do the thing")
	qOne := factoryDecisionByID(t, item.Draft.Brief, "q-one")
	if qOne.Source != FactoryBriefAnswered || qOne.Answer != "A list" {
		t.Fatalf("q-one = %+v, want answered with the person's answer", qOne)
	}
	qTwo := factoryDecisionByID(t, item.Draft.Brief, "q-two")
	if qTwo.Source != FactoryBriefAssumed || qTwo.Answer != "Accounts" {
		t.Fatalf("q-two = %+v, want assumed with the recommended answer", qTwo)
	}

	// The answer survives the journal being opened again.
	dir := fx.store.dir
	if err := fx.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("OpenFactoryStore: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	saved, err := reopened.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	qOne = factoryDecisionByID(t, saved.Draft.Brief, "q-one")
	if qOne.Source != FactoryBriefAnswered || qOne.Answer != "A list" {
		t.Fatalf("q-one after reopen = %+v, want answered", qOne)
	}
}

func TestAnswerPictureReachesTheDraft(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	fx.clearPending(t, rec)
	threadAskSet(t, fx, token, "", map[string]any{
		"id": "look-one", "question": "How should it look?", "look": true,
		"choices":     []map[string]any{{"label": "Like the settings page"}, {"label": "Something else"}},
		"recommended": 0,
	})
	stored, err := fx.threads().store.Questions(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	req := contract.ThreadAnswersRequest{Answers: []contract.ThreadQuestionAnswer{{
		ID: "look-one",
		Pictures: []contract.FactoryPictureUpload{
			{Name: "look.png", About: "what I mean", Data: testPNG(7)},
			{Name: "look-again.png", About: "the same picture", Data: testPNG(7)},
		},
	}}}
	resp := doReq(t, fx.srv, http.MethodPost,
		"/api/threads/"+rec.ID+"/questions/"+stored.Open.ID+"/answers", req, nil)
	if resp.Code != http.StatusAccepted {
		t.Fatalf("answers = %d %s", resp.Code, resp.Body.String())
	}

	plan := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the thing", 1)
	result := fx.makeReadyCard(t, token, "The work", readyPlan(plan, "one", nil))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	press, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
	if press.Code != http.StatusOK {
		t.Fatalf("press = %d %s", press.Code, press.Body.String())
	}
	item := fx.itemByPlan(t, "do the thing")
	if len(item.Draft.Pictures) != 1 {
		t.Fatalf("draft pictures = %+v, want the picture once without repeats", item.Draft.Pictures)
	}
	if item.Draft.Pictures[0].Name != "look.png" || item.Draft.Pictures[0].SHA256 == "" {
		t.Fatalf("draft picture = %+v", item.Draft.Pictures[0])
	}
}
