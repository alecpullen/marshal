package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// seedAnswerItem stores one item owned by threadID, with the given decision
// and effects and the journal entries an answer needs.
func (fx *threadAccessFixture) seedAnswerItem(t *testing.T, threadID, title string, decision *FactoryDecision, effects []FactoryEffect, at time.Time, fn func(*FactoryItem)) FactoryItem {
	t.Helper()
	fx.seq++
	req := factoryReqNamed(fmt.Sprintf("answer-item-%d", fx.seq), title)
	req.Config.ProjectRoot = fx.root
	item, err := fx.store.Create(req, at)
	if err != nil {
		t.Fatalf("create answer item %s: %v", title, err)
	}
	provenance := &FactoryProvenance{ProjectID: fx.projectID}
	if threadID != "" {
		provenance.ThreadID = threadID
	}
	saved, err := fx.store.Update(item.ID, fmt.Sprintf("answer-seed-%d", fx.seq), item.Version, []byte(`{}`), func(dst *FactoryItem) error {
		dst.Title = title
		dst.State = "needs_input"
		dst.Decision = decision
		dst.Effects = effects
		dst.History = []FactoryEvent{{At: at, Kind: "approve", Provenance: provenance}}
		if fn != nil {
			fn(dst)
		}
		return nil
	}, at)
	if err != nil {
		t.Fatalf("seed answer item %s: %v", title, err)
	}
	return saved
}

func answerQuestionEffects(effectID string) []FactoryEffect {
	return []FactoryEffect{{
		ID:     effectID,
		Kind:   "implement",
		Status: "completed",
		Outcome: &FactoryOutcome{
			EffectID: effectID,
			Report:   &FactoryReport{Outcome: "needs_input", Question: "Which branch?"},
		},
	}}
}

func answerThreadTool(t *testing.T, s *Server, token, itemID, decisionID, answer string) (bool, string, string) {
	t.Helper()
	reply, value := runFactoryTool(t, s, token, threadToolAnswer, map[string]any{
		"itemId":     itemID,
		"decisionId": decisionID,
		"answer":     answer,
	})
	code, _ := value["code"].(string)
	message, _ := value["message"].(string)
	return reply.IsError, code, message
}

func TestThreadAnswersItsItem(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	item := fx.seedAnswerItem(t, rec.ID, "Plan item",
		&FactoryDecision{ID: "dec-q", Kind: "question", Question: "Which branch?", Reason: "the plan does not say", EffectID: "eff-1", CreatedAt: at},
		answerQuestionEffects("eff-1"), at, nil)

	fx.ok(t, token, threadToolAnswer, map[string]any{
		"itemId": item.ID, "decisionId": "dec-q", "answer": "main",
	})
	after, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State == "needs_input" || after.Decision != nil {
		t.Fatalf("item = state %q decision %+v, want the question answered", after.State, after.Decision)
	}
	found := false
	for _, ev := range after.History {
		if ev.Kind == "answer" && ev.Provenance != nil && ev.Provenance.ThreadID == rec.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("history = %+v, want an answer entry carrying the thread's id", after.History)
	}
}

func TestThreadCannotAnswerOthers(t *testing.T) {
	fx := newThreadReadyFixture(t)
	owner := fx.newThread(fx.projectID)
	other := fx.newThread(fx.projectID)
	ownerToken := fx.enroll(t, owner)
	otherToken := fx.enroll(t, other)
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	decision := &FactoryDecision{ID: "dec-q", Kind: "question", Question: "Which branch?", EffectID: "eff-1", CreatedAt: at}
	owned := fx.seedAnswerItem(t, owner.ID, "Owner item", decision, answerQuestionEffects("eff-1"), at, nil)
	nobodys := fx.seedAnswerItem(t, "", "Nobody's item",
		&FactoryDecision{ID: "dec-q", Kind: "question", Question: "Which branch?", EffectID: "eff-1", CreatedAt: at},
		answerQuestionEffects("eff-1"), at, nil)

	_, codeOther, msgOther := answerThreadTool(t, fx.srv, otherToken, owned.ID, "dec-q", "main")
	_, codeNobody, msgNobody := answerThreadTool(t, fx.srv, otherToken, nobodys.ID, "dec-q", "main")
	_, codeUnknown, msgUnknown := answerThreadTool(t, fx.srv, otherToken, "no-such-item", "dec-q", "main")
	if codeOther != factoryCodeNotFound || codeNobody != codeOther || codeUnknown != codeOther {
		t.Fatalf("codes = %q, %q, %q, want the same not_found", codeOther, codeNobody, codeUnknown)
	}
	if msgNobody != msgOther || msgUnknown != msgOther {
		t.Fatalf("messages = %q, %q, %q, want the same answer", msgOther, msgNobody, msgUnknown)
	}
	// The owner's thread still answers its own item.
	if err, code, msg := answerThreadTool(t, fx.srv, ownerToken, owned.ID, "dec-q", "main"); err {
		t.Fatalf("owner answer = %s %s", code, msg)
	}
}

func TestThreadCannotAnswerForAPerson(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	item := fx.seedAnswerItem(t, rec.ID, "Person-only item",
		&FactoryDecision{ID: "dec-p", Kind: "question", Question: "Which branch?", EffectID: "eff-1", PersonOnly: true, CreatedAt: at},
		answerQuestionEffects("eff-1"), at, nil)
	isErr, code, msg := answerThreadTool(t, fx.srv, token, item.ID, "dec-p", "main")
	if !isErr || code != factoryCodeDenied {
		t.Fatalf("answer = (error %v, %q, %q), want denied", isErr, code, msg)
	}
}

func TestThreadAnswersADispute(t *testing.T) {
	for _, side := range []string{factoryDisputeSideImplementer, factoryDisputeSideReviewer} {
		t.Run(side, func(t *testing.T) {
			fx := newThreadReadyFixture(t)
			rec := fx.newThread(fx.projectID)
			token := fx.enroll(t, rec)
			at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
			template := disputeItemAtDecision(t)
			decision := template.Decision
			item := fx.seedAnswerItem(t, rec.ID, "Disputed item", decision, template.Effects, at, func(dst *FactoryItem) {
				dst.State = template.State
				dst.Rounds = template.Rounds
				dst.Approvals = template.Approvals
				dst.Grants = template.Grants
			})
			if isErr, code, msg := answerThreadTool(t, fx.srv, token, item.ID, decision.ID, side); isErr {
				t.Fatalf("answer %q = %s %s", side, code, msg)
			}
			after, err := fx.store.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.Decision != nil {
				t.Fatalf("decision still open: %+v", after.Decision)
			}
		})
	}
	for _, bad := range []string{factoryDisputeStop, "the reviewer is wrong"} {
		t.Run("refuse "+bad, func(t *testing.T) {
			fx := newThreadReadyFixture(t)
			rec := fx.newThread(fx.projectID)
			token := fx.enroll(t, rec)
			at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
			template := disputeItemAtDecision(t)
			decision := template.Decision
			item := fx.seedAnswerItem(t, rec.ID, "Disputed item", decision, template.Effects, at, func(dst *FactoryItem) {
				dst.State = template.State
				dst.Rounds = template.Rounds
				dst.Approvals = template.Approvals
				dst.Grants = template.Grants
			})
			isErr, code, msg := answerThreadTool(t, fx.srv, token, item.ID, decision.ID, bad)
			if !isErr || code != factoryCodeInvalidInput {
				t.Fatalf("answer %q = (error %v, %q, %q), want invalid_input", bad, isErr, code, msg)
			}
			for _, want := range []string{factoryDisputeSideImplementer, factoryDisputeSideReviewer} {
				if !strings.Contains(msg, want) {
					t.Fatalf("message %q does not name %q", msg, want)
				}
			}
		})
	}
}

func TestThreadCannotSettleOtherStops(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	for _, kind := range []string{"not_converging", "recovery", "ci_wait"} {
		item := fx.seedAnswerItem(t, rec.ID, "Stopped item "+kind,
			&FactoryDecision{ID: "dec-" + kind, Kind: kind, Question: "what now?", Reason: "stopped", CreatedAt: at},
			nil, at, nil)
		isErr, code, _ := answerThreadTool(t, fx.srv, token, item.ID, "dec-"+kind, "do it")
		if !isErr || code != factoryCodeDenied {
			t.Fatalf("%s answer = (error %v, %q), want denied", kind, isErr, code)
		}
	}
}

func TestThreadAnswerIsNotLate(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	item := fx.seedAnswerItem(t, rec.ID, "Plan item",
		&FactoryDecision{ID: "dec-q", Kind: "question", Question: "Which branch?", EffectID: "eff-1", CreatedAt: at},
		answerQuestionEffects("eff-1"), at, nil)
	if isErr, code, msg := answerThreadTool(t, fx.srv, token, item.ID, "dec-q", "main"); isErr {
		t.Fatalf("first answer = %s %s", code, msg)
	}
	answered, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	isErr, code, _ := answerThreadTool(t, fx.srv, token, item.ID, "dec-q", "develop")
	if !isErr || code != factoryCodeConflict {
		t.Fatalf("late answer = (error %v, %q), want conflict", isErr, code)
	}
	after, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Version != answered.Version || len(after.History) != len(answered.History) {
		t.Fatalf("a late answer changed the item: version %d -> %d, history %d -> %d",
			answered.Version, after.Version, len(answered.History), len(after.History))
	}
}

func TestThreadStillCannotUseFactoryAnswer(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	code := factoryToolErrorCode(t, fx.srv, token, factoryToolAnswerQuestion, map[string]any{
		"projectId": fx.projectID, "itemId": "item-1", "requestId": "req-1",
		"expectedVersion": 1, "decisionId": "dec-1", "answer": "main", "authority": factoryAuthorityUserDirected,
	})
	if code != factoryCodeDenied {
		t.Fatalf("factory_answer_question = %q, want denied for a thread", code)
	}
	if threadTools[factoryToolAnswerQuestion] {
		t.Fatal("factory_answer_question is in threadTools")
	}
}

func TestClosedThreadCannotAnswer(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	item := fx.seedAnswerItem(t, rec.ID, "Plan item",
		&FactoryDecision{ID: "dec-q", Kind: "question", Question: "Which branch?", EffectID: "eff-1", CreatedAt: at},
		answerQuestionEffects("eff-1"), at, nil)
	_ = token
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/close", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("close = %d %s", resp.Code, resp.Body.String())
	}
	closed, err := fx.threads().store.Get(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !closed.Closed {
		t.Fatal("the thread did not close")
	}
	if err := fx.srv.threadAnswer(context.Background(), closed, item.ID, "dec-q", "main"); !errors.Is(err, errThreadClosed) {
		t.Fatalf("closed thread answer = %v, want errThreadClosed", err)
	}
	after, err := fx.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Decision == nil || after.State != "needs_input" {
		t.Fatalf("closed thread changed the item: state %q decision %+v", after.State, after.Decision)
	}
}

var _ = httptest.ResponseRecorder{}
