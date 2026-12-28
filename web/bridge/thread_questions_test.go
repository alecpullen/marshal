package bridge

import (
	"strings"
	"testing"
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
