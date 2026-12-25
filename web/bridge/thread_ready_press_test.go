package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"marshal/web/bridge/contract"
)

func (fx *threadAccessFixture) pressCard(t *testing.T, rec threadRecord, cardID string, press contract.ThreadReadyPress) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok {
		t.Fatalf("ready = (%v, %v)", ok, err)
	}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press",
		contract.ThreadPressRequest{Press: press, Fingerprint: stored.Card.Fingerprint}, nil)
	var body map[string]any
	_ = json.Unmarshal(resp.Body.Bytes(), &body)
	return resp, body
}

// makeTwoPlanCard saves a spec and two plans (the second waits for the first)
// and makes their card.
func (fx *threadAccessFixture) makeTwoPlanCard(t *testing.T, rec threadRecord, token string) (string, string, string, string) {
	t.Helper()
	specID := fx.saveReadyDoc(t, token, "spec", "Spec", "the specification", 0)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)
	result := fx.makeReadyCard(t, token, "The work",
		readyPlan(plan1, "one", nil),
		readyPlan(plan2, "two", map[string]any{"needs": []string{"key:one"}}),
	)
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	if cardID == "" {
		t.Fatalf("no card: %v", result)
	}
	return cardID, specID, plan1, plan2
}

func (fx *threadAccessFixture) itemByPlan(t *testing.T, plan string) FactoryItem {
	t.Helper()
	for _, item := range fx.store.List() {
		if item.Draft.Plan == plan {
			return item
		}
	}
	t.Fatalf("no item with plan %q in %d items", plan, len(fx.store.List()))
	return FactoryItem{}
}

func TestThreadPressStart(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)

	resp, body := fx.pressCard(t, rec, cardID, contract.ThreadPressStart)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	ready, _ := body["ready"].(map[string]any)
	if ready == nil || ready["state"] != "done" {
		t.Fatalf("card after press = %v", ready)
	}
	items := fx.store.List()
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	first := fx.itemByPlan(t, "do the first thing")
	second := fx.itemByPlan(t, "do the second thing")
	if first.State == "draft" || second.State == "draft" {
		t.Fatalf("states = %q, %q, want both approved", first.State, second.State)
	}
	if len(first.Approvals) != 1 || len(second.Approvals) != 1 {
		t.Fatalf("approvals = %d, %d, want 1 each", len(first.Approvals), len(second.Approvals))
	}
	if first.Draft.Spec != "the specification" || second.Draft.Spec != "the specification" {
		t.Fatalf("spec not carried: %q, %q", first.Draft.Spec, second.Draft.Spec)
	}
	if len(second.Needs) != 1 || second.Needs[0] != first.ID {
		t.Fatalf("second needs = %v, want [%s]", second.Needs, first.ID)
	}
	if first.Approvals[0].PlanHash != FactoryPlanHash("do the first thing", "the specification") {
		t.Fatalf("approval plan hash = %q", first.Approvals[0].PlanHash)
	}
	// The person's press is recorded on the card.
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	if stored.Card.PressedBy == nil || stored.Card.Press != contract.ThreadPressStart || stored.Card.PressedAt == nil {
		t.Fatalf("pressed fields = %+v", stored.Card)
	}
}

func TestThreadPressDrafts(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)

	resp, body := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	ready, _ := body["ready"].(map[string]any)
	if ready == nil || ready["state"] != "done" {
		t.Fatalf("card after press = %v", ready)
	}
	items := fx.store.List()
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	for _, item := range items {
		if item.State != "draft" {
			t.Fatalf("item %s state = %q, want draft", item.ID, item.State)
		}
		if len(item.Approvals) != 0 {
			t.Fatalf("a drafts press approved %s", item.ID)
		}
	}
	// The thread's credential can revise its own draft.
	first := fx.itemByPlan(t, "do the first thing")
	fx.ok(t, token, factoryToolUpdateDraft, threadTestProposal(fx.projectID, "revise-1", map[string]any{
		"itemId": first.ID, "expectedVersion": first.Version,
		"plan": "a revised plan", "spec": "the specification",
	}))
}

func TestThreadPressNeedsWhatWasShown(t *testing.T) {
	setup := func(t *testing.T) (*threadAccessFixture, threadRecord, string, string, string, string) {
		fx := newThreadReadyFixture(t)
		rec := fx.newThread(fx.projectID)
		token := fx.enroll(t, rec)
		cardID, specID, plan1, plan2 := fx.makeTwoPlanCard(t, rec, token)
		return fx, rec, token, cardID, specID, plan1 + "|" + plan2
	}

	cases := []struct {
		name        string
		wantChanged []string
		change      func(t *testing.T, fx *threadAccessFixture, rec threadRecord, token, cardID, specID string, planIDs []string) contract.ThreadPressRequest
	}{
		{"changed plan", []string{"plan"}, func(t *testing.T, fx *threadAccessFixture, rec threadRecord, token, cardID, specID string, planIDs []string) contract.ThreadPressRequest {
			if _, err := fx.threads().store.SaveDocument(rec.ID, planIDs[0], contract.ThreadPlan, "Plan 1", "a new text", 1, 1); err != nil {
				t.Fatalf("save plan v2: %v", err)
			}
			stored, _, _ := fx.threads().store.Ready(rec.ID)
			return contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
		}},
		{"changed spec", []string{"spec"}, func(t *testing.T, fx *threadAccessFixture, rec threadRecord, token, cardID, specID string, planIDs []string) contract.ThreadPressRequest {
			if _, err := fx.threads().store.SaveDocument(rec.ID, specID, contract.ThreadSpec, "Spec", "a new spec", 0, 1); err != nil {
				t.Fatalf("save spec v2: %v", err)
			}
			stored, _, _ := fx.threads().store.Ready(rec.ID)
			return contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
		}},
		{"another fingerprint", nil, func(t *testing.T, fx *threadAccessFixture, rec threadRecord, token, cardID, specID string, planIDs []string) contract.ThreadPressRequest {
			return contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: "not-the-fingerprint"}
		}},
		{"changed settings", []string{"settings"}, func(t *testing.T, fx *threadAccessFixture, rec threadRecord, token, cardID, specID string, planIDs []string) contract.ThreadPressRequest {
			fx.putSubagentDefaults(t, &FactoryDefaults{ReviewerSubagents: &FactorySubagentOverrides{Model: factoryTestString("prov/other")}})
			stored, _, _ := fx.threads().store.Ready(rec.ID)
			return contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, rec, token, cardID, specID, joined := setup(t)
			parts := strings.Split(joined, "|")
			req := tc.change(t, fx, rec, token, cardID, specID, parts)
			resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
			if resp.Code != http.StatusConflict {
				t.Fatalf("press = %d %s, want 409", resp.Code, resp.Body.String())
			}
			var errBody struct {
				Error  string          `json:"error"`
				Thread contract.Thread `json:"thread"`
			}
			decodeBody(t, resp, &errBody)
			if errBody.Error != "changed" {
				t.Fatalf("error = %q, want changed", errBody.Error)
			}
			// The 409 carries the thread as it is now, changed names included.
			if errBody.Thread.ID != rec.ID || errBody.Thread.Ready == nil {
				t.Fatalf("409 changed thread = %+v", errBody.Thread)
			}
			want := append([]string(nil), tc.wantChanged...)
			if tc.name == "changed plan" {
				want[0] = parts[0]
			}
			if tc.name == "changed spec" {
				want[0] = specID
			}
			if len(want) > 0 && strings.Join(errBody.Thread.Ready.Changed, ",") != strings.Join(want, ",") {
				t.Fatalf("changed = %v, want %v", errBody.Thread.Ready.Changed, want)
			}
			if len(want) == 0 && len(errBody.Thread.Ready.Changed) != 0 {
				t.Fatalf("changed = %v, want none for another fingerprint", errBody.Thread.Ready.Changed)
			}
			if len(fx.store.List()) != 0 {
				t.Fatalf("a changed card wrote %d items", len(fx.store.List()))
			}
			stored, _, _ := fx.threads().store.Ready(rec.ID)
			if stored.Card.Press != "" {
				t.Fatal("a refused press stored a press")
			}
		})
	}
}

func TestThreadPressTwice(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)

	stored, _, _ := fx.threads().store.Ready(rec.ID)
	req := contract.ThreadPressRequest{Press: contract.ThreadPressStart, Fingerprint: stored.Card.Fingerprint}
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
			if resp.Code != http.StatusOK {
				t.Errorf("concurrent press = %d %s", resp.Code, resp.Body.String())
			}
		}()
	}
	wg.Wait()
	if items := fx.store.List(); len(items) != 2 {
		t.Fatalf("items = %d, want 2 after two presses", len(items))
	}
	// The same press again with the other choice is refused as pressed.
	other := contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", other, nil)
	if resp.Code != http.StatusConflict || !strings.Contains(resp.Body.String(), "pressed") {
		t.Fatalf("other choice = %d %s, want 409 pressed", resp.Code, resp.Body.String())
	}
	// The same press again (the repeat) succeeds and makes nothing new.
	repeat := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if repeat.Code != http.StatusOK {
		t.Fatalf("repeat press = %d %s", repeat.Code, repeat.Body.String())
	}
	if items := fx.store.List(); len(items) != 2 {
		t.Fatalf("items = %d, want 2 after the repeat", len(items))
	}
}

func TestThreadPressFinishesTheRest(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rootB := t.TempDir()
	if err := fx.fleet.ws.AddProject(rootB); err != nil {
		t.Fatal(err)
	}
	projectB, _ := fx.fleet.ws.ProjectID(rootB)
	rec := fx.newThread(fx.projectID, projectB)
	token := fx.enroll(t, rec)
	planA := fx.saveReadyDoc(t, token, "plan", "Plan A", "project a plan", 1)
	planB := fx.saveReadyDoc(t, token, "plan", "Plan B", "project b plan", 2)
	result := fx.makeReadyCard(t, token, "Two projects",
		readyPlan(planA, "a", map[string]any{"projectId": fx.projectID}),
		readyPlan(planB, "b", map[string]any{"projectId": projectB}))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)

	flaky := &flakyFactory{FactoryAPI: fx.srv.factory, failSubmitAt: 2}
	fx.srv.factory = flaky
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	req := contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("first press = %d %s", resp.Code, resp.Body.String())
	}
	if items := fx.store.List(); len(items) != 1 {
		t.Fatalf("items after partial press = %d, want 1", len(items))
	}
	flaky.mu.Lock()
	flaky.failSubmitAt = 0
	flaky.mu.Unlock()
	resp = doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("second press = %d %s", resp.Code, resp.Body.String())
	}
	if items := fx.store.List(); len(items) != 2 {
		t.Fatalf("items after finishing = %d, want 2", len(items))
	}
}

type flakyFactory struct {
	FactoryAPI
	mu            sync.Mutex
	submits       int
	failSubmitAt  int
	approvals     int
	failApproveAt int
	requestIDs    []string
}

func (f *flakyFactory) FactorySettingsVersion(root string) (string, error) {
	if reader, ok := f.FactoryAPI.(interface {
		FactorySettingsVersion(string) (string, error)
	}); ok {
		return reader.FactorySettingsVersion(root)
	}
	return "", nil
}

func (f *flakyFactory) ThreadResolvedFreeze(ctx context.Context, root string, configs []FactoryConfig) ([]factorySubagentFreeze, string, error) {
	if reader, ok := f.FactoryAPI.(threadResolvedFreezeReader); ok {
		return reader.ThreadResolvedFreeze(ctx, root, configs)
	}
	return nil, "", fmt.Errorf("%w: the factory cannot resolve a project's settings", ErrFactoryUnavailable)
}

func (f *flakyFactory) SubmitAuthorized(sub factorySubmission, p factoryPrincipal) ([]FactoryItem, error) {
	f.mu.Lock()
	f.submits++
	n := f.submits
	f.requestIDs = append(f.requestIDs, sub.RequestID)
	fail := f.failSubmitAt > 0 && n == f.failSubmitAt
	f.mu.Unlock()
	if fail {
		return nil, fmt.Errorf("%w: the store failed", ErrFactoryUnavailable)
	}
	return f.FactoryAPI.(threadReadyPressable).SubmitAuthorized(sub, p)
}

func (f *flakyFactory) Command(ctx context.Context, id string, cmd FactoryCommand) (FactoryItem, error) {
	f.mu.Lock()
	fail := false
	if cmd.Kind == "approve" {
		f.approvals++
		fail = f.failApproveAt > 0 && f.approvals == f.failApproveAt
	}
	f.mu.Unlock()
	if fail {
		return FactoryItem{}, fmt.Errorf("%w: the approval was refused", ErrFactoryConflict)
	}
	return f.FactoryAPI.Command(ctx, id, cmd)
}

func TestThreadPressSurvivesARestart(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)

	// A stop after the press was stored but before any submission.
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	stored.Card.Press = contract.ThreadPressDrafts
	stored.Card.PressedBy = &contract.Actor{Kind: ActorOwner}
	if err := fx.threads().store.PutReady(rec.ID, stored); err != nil {
		t.Fatal(err)
	}
	restarted := NewServer(fx.fleet, noCoordinatorWorker{}, fx.api)
	restarted.SetDaemonInfo(testMarshalInstance(testMarshalPID, testMarshalStarted))
	restarted.factory = fx.srv.factory
	req := contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
	resp := doReq(t, restarted, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("press after restart = %d %s", resp.Code, resp.Body.String())
	}
	if items := fx.store.List(); len(items) != 2 {
		t.Fatalf("items after restart = %d, want 2", len(items))
	}
	// Pressing again makes no duplicates.
	resp = doReq(t, restarted, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("repeat after restart = %d %s", resp.Code, resp.Body.String())
	}
	if items := fx.store.List(); len(items) != 2 {
		t.Fatalf("items after repeat = %d, want 2", len(items))
	}
}

func TestThreadPressAfterTheSessionWasReplaced(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)
	flaky := &flakyFactory{FactoryAPI: fx.srv.factory}
	fx.srv.factory = flaky

	stored, _, _ := fx.threads().store.Ready(rec.ID)
	req := contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	// Replace the session between two presses.
	if _, err := fx.threads().store.Update(rec.ID, func(r *threadRecord) bool {
		r.SessionID = "thread-session-replaced"
		return true
	}); err != nil {
		t.Fatal(err)
	}
	resp = doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("repeat press = %d %s", resp.Code, resp.Body.String())
	}
	if items := fx.store.List(); len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	flaky.mu.Lock()
	ids := append([]string(nil), flaky.requestIDs...)
	flaky.mu.Unlock()
	if len(ids) < 2 || ids[0] != ids[1] {
		t.Fatalf("request ids across the session change = %v, want the same", ids)
	}
}

func TestThreadPressUsesTheCardsVersions(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, plan1, _ := fx.makeTwoPlanCard(t, rec, token)
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	req := contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	// The document is saved again after the press was stored.
	if _, err := fx.threads().store.SaveDocument(rec.ID, plan1, contract.ThreadPlan, "Plan 1", "a newer text", 1, 1); err != nil {
		t.Fatal(err)
	}
	resp = doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("repeat press = %d %s", resp.Code, resp.Body.String())
	}
	item := fx.itemByPlan(t, "do the first thing")
	if item.Draft.Plan != "do the first thing" {
		t.Fatalf("item plan = %q, want the card's text", item.Draft.Plan)
	}
	if items := fx.store.List(); len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
}

func TestThreadPressApprovalRefused(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	specID := fx.saveReadyDoc(t, token, "spec", "Spec", "the specification", 0)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "first plan", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "second plan", 2)
	plan3 := fx.saveReadyDoc(t, token, "plan", "Plan 3", "third plan", 3)
	_ = specID
	result := fx.makeReadyCard(t, token, "Three",
		readyPlan(plan1, "one", nil),
		readyPlan(plan2, "two", map[string]any{"needs": []string{"key:one"}}),
		readyPlan(plan3, "three", nil))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)

	// Refuse the first plan's approval.
	flaky := &flakyFactory{FactoryAPI: fx.srv.factory, failApproveAt: 1}
	fx.srv.factory = flaky
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	req := contract.ThreadPressRequest{Press: contract.ThreadPressStart, Fingerprint: stored.Card.Fingerprint}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	stored, _, _ = fx.threads().store.Ready(rec.ID)
	if stored.Card.Plans[0].Problem == "" {
		t.Fatal("the refused plan carries no problem")
	}
	if stored.Card.Plans[1].Problem != "Waits for Plan 1, which was not started." {
		t.Fatalf("dependent problem = %q", stored.Card.Plans[1].Problem)
	}
	if !stored.Card.Plans[2].Started {
		t.Fatal("the independent plan was not started")
	}
	if items := fx.store.List(); len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
}

// TestThreadPressRepeatSeesMovedSettings checks that a repeat press refused
// because the settings moved answers 409 changed with the thread, rather than
// leaving a permanent conflict Problem on the card.
func TestThreadPressRepeatSeesMovedSettings(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "first plan", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "second plan", 2)
	result := fx.makeReadyCard(t, token, "Two", readyPlan(plan1, "one", nil), readyPlan(plan2, "two", nil))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)

	// Refuse the first approval so the card is partial.
	flaky := &flakyFactory{FactoryAPI: fx.srv.factory, failApproveAt: 1}
	fx.srv.factory = flaky
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	req := contract.ThreadPressRequest{Press: contract.ThreadPressStart, Fingerprint: stored.Card.Fingerprint}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	if view := fx.srv.threadReadyView(rec); view == nil || view.State != contract.ThreadReadyPartial {
		t.Fatalf("card after refused approval = %+v, want partial", view)
	}
	// The project's settings move while the card waits for its repeat.
	fx.putSubagentDefaults(t, &FactoryDefaults{ReviewerSubagents: &FactorySubagentOverrides{Model: factoryTestString("prov/other")}})
	resp = doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusConflict {
		t.Fatalf("repeat press after settings moved = %d %s, want 409", resp.Code, resp.Body.String())
	}
	var body struct {
		Error  string          `json:"error"`
		Thread contract.Thread `json:"thread"`
	}
	decodeBody(t, resp, &body)
	if body.Error != "changed" {
		t.Fatalf("error = %q, want changed", body.Error)
	}
	if body.Thread.ID != rec.ID || body.Thread.Ready == nil || body.Thread.Ready.State != contract.ThreadReadyPartial {
		t.Fatalf("409 changed thread = %+v", body.Thread)
	}
	namedSettings := false
	for _, name := range body.Thread.Ready.Changed {
		if name == "settings" {
			namedSettings = true
		}
	}
	if !namedSettings {
		t.Fatalf("409 changed names = %v, want settings", body.Thread.Ready.Changed)
	}
}

// TestThreadPressRepeatAfterSettingsMovedStillFinishes checks that a repeat
// press that attempts no approval repeats idempotently after the settings
// moved: a drafts press still creates what is missing, and a done card answers
// the done card.
func TestThreadPressRepeatAfterSettingsMovedStillFinishes(t *testing.T) {
	t.Run("drafts", func(t *testing.T) {
		fx := newThreadReadyFixture(t)
		rootB := t.TempDir()
		if err := fx.fleet.ws.AddProject(rootB); err != nil {
			t.Fatal(err)
		}
		projectB, _ := fx.fleet.ws.ProjectID(rootB)
		rec := fx.newThread(fx.projectID, projectB)
		token := fx.enroll(t, rec)
		planA := fx.saveReadyDoc(t, token, "plan", "Plan A", "project a plan", 1)
		planB := fx.saveReadyDoc(t, token, "plan", "Plan B", "project b plan", 2)
		result := fx.makeReadyCard(t, token, "Two projects",
			readyPlan(planA, "a", map[string]any{"projectId": fx.projectID}),
			readyPlan(planB, "b", map[string]any{"projectId": projectB}),
		)
		card, _ := result["card"].(map[string]any)
		cardID, _ := card["id"].(string)
		flaky := &flakyFactory{FactoryAPI: fx.srv.factory, failSubmitAt: 2}
		fx.srv.factory = flaky
		resp, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
		if resp.Code != http.StatusOK {
			t.Fatalf("first press = %d %s", resp.Code, resp.Body.String())
		}
		flaky.mu.Lock()
		flaky.failSubmitAt = 0
		flaky.mu.Unlock()
		// The settings move while the card waits for its repeat.
		fx.putSettings(t, fx.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{TargetBranch: "main"}})
		resp, body := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
		if resp.Code != http.StatusOK {
			t.Fatalf("repeat press = %d %s", resp.Code, resp.Body.String())
		}
		ready, _ := body["ready"].(map[string]any)
		if ready == nil || ready["state"] != "done" {
			t.Fatalf("card after repeat = %v, want done", ready)
		}
		if items := fx.store.List(); len(items) != 2 {
			t.Fatalf("items = %d, want 2", len(items))
		}
	})
	t.Run("done", func(t *testing.T) {
		fx := newThreadReadyFixture(t)
		rec := fx.newThread(fx.projectID)
		token := fx.enroll(t, rec)
		cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)
		resp, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
		if resp.Code != http.StatusOK {
			t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
		}
		fx.putSettings(t, fx.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{TargetBranch: "main"}})
		resp, body := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
		if resp.Code != http.StatusOK {
			t.Fatalf("repeat press = %d %s", resp.Code, resp.Body.String())
		}
		ready, _ := body["ready"].(map[string]any)
		if ready == nil || ready["state"] != "done" {
			t.Fatalf("card after repeat = %v, want done", ready)
		}
		if items := fx.store.List(); len(items) != 2 {
			t.Fatalf("items = %d, want 2", len(items))
		}
	})
}

func TestThreadPressLeavesAnEditedDraft(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	req := contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("drafts press = %d %s", resp.Code, resp.Body.String())
	}
	item := fx.itemByPlan(t, "do the first thing")
	// The person edits the draft on the Work page, then the card is pressed to
	// start what is left.
	updated := fx.ok(t, token, factoryToolUpdateDraft, threadTestProposal(fx.projectID, "edit-1", map[string]any{
		"itemId": item.ID, "expectedVersion": item.Version,
		"plan": "an edited plan", "spec": "the specification",
	}))
	_ = updated
	stored, _, _ = fx.threads().store.Ready(rec.ID)
	stored.Card.Press = contract.ThreadPressStart
	stored.Card.PressedBy = &contract.Actor{Kind: ActorOwner}
	stored.Card.Plans[0].Started = false
	stored.Card.Plans[1].Started = false
	if err := fx.threads().store.PutReady(rec.ID, stored); err != nil {
		t.Fatal(err)
	}
	startReq := contract.ThreadPressRequest{Press: contract.ThreadPressStart, Fingerprint: stored.Card.Fingerprint}
	resp = doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", startReq, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("start press = %d %s", resp.Code, resp.Body.String())
	}
	stored, _, _ = fx.threads().store.Ready(rec.ID)
	if stored.Card.Plans[0].Problem != threadReadyEditedDraft {
		t.Fatalf("problem = %q, want %q", stored.Card.Plans[0].Problem, threadReadyEditedDraft)
	}
}

func TestThreadPressTwoProjects(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rootB := t.TempDir()
	if err := fx.fleet.ws.AddProject(rootB); err != nil {
		t.Fatal(err)
	}
	projectB, _ := fx.fleet.ws.ProjectID(rootB)
	rec := fx.newThread(fx.projectID, projectB)
	token := fx.enroll(t, rec)
	planA := fx.saveReadyDoc(t, token, "plan", "Plan A", "project a plan", 1)
	planB := fx.saveReadyDoc(t, token, "plan", "Plan B", "project b plan", 2)
	result := fx.makeReadyCard(t, token, "Two projects",
		readyPlan(planA, "a", map[string]any{"projectId": fx.projectID}),
		readyPlan(planB, "b", map[string]any{"projectId": projectB}))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)

	resp, body := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	if ready, _ := body["ready"].(map[string]any); ready == nil || ready["state"] != "done" {
		t.Fatalf("card = %v, want done", ready)
	}
	if items := fx.store.List(); len(items) != 2 {
		t.Fatalf("items = %d, want 2 across two projects", len(items))
	}
}

// TestThreadReadyRoutes checks press and close and the refusals in the table.
func TestThreadReadyRoutes(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)
	stored, _, _ := fx.threads().store.Ready(rec.ID)

	// Unknown card and unknown thread.
	unknown := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/nope/press",
		contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}, nil)
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown card = %d %s, want 404", unknown.Code, unknown.Body.String())
	}
	missing := doReq(t, fx.srv, http.MethodPost, "/api/threads/nope/ready/"+cardID+"/close", nil, nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("unknown thread = %d %s, want 404", missing.Code, missing.Body.String())
	}

	// Keep talking closes the card; it is then gone from the thread.
	closeResp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/close", nil, nil)
	if closeResp.Code != http.StatusOK {
		t.Fatalf("close card = %d %s", closeResp.Code, closeResp.Body.String())
	}
	var closedThread contract.Thread
	decodeBody(t, closeResp, &closedThread)
	if closedThread.Ready != nil {
		t.Fatalf("a closed card is still on the thread: %+v", closedThread.Ready)
	}
	pressClosed := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press",
		contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}, nil)
	if pressClosed.Code != http.StatusConflict {
		t.Fatalf("press on a closed card = %d %s, want 409", pressClosed.Code, pressClosed.Body.String())
	}
	if items := fx.store.List(); len(items) != 0 {
		t.Fatalf("closed card press made %d items", len(items))
	}

	// Closing the thread closes the card and refuses a press as closed.
	docs, _ := fx.threads().store.Documents(rec.ID)
	var planDoc string
	for _, d := range docs {
		if d.Kind == contract.ThreadPlan {
			planDoc = d.ID
			break
		}
	}
	if planDoc == "" {
		t.Fatal("no plan document")
	}
	card2Result := fx.makeReadyCard(t, token, "Again", readyPlan(planDoc, "again", nil))
	card2Map, _ := card2Result["card"].(map[string]any)
	card2, _ := card2Map["id"].(string)
	threadClose := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/close", nil, nil)
	if threadClose.Code != http.StatusOK {
		t.Fatalf("close thread = %d %s", threadClose.Code, threadClose.Body.String())
	}
	afterClose := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+card2+"/press",
		contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: "x"}, nil)
	if afterClose.Code != http.StatusConflict || !strings.Contains(afterClose.Body.String(), "closed") {
		t.Fatalf("press on a closed thread = %d %s, want 409 closed", afterClose.Code, afterClose.Body.String())
	}
}

// TestThreadCannotPressItsOwnCard checks that no tool or thread credential
// presses a card.
func TestThreadCannotPressItsOwnCard(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)
	stored, _, _ := fx.threads().store.Ready(rec.ID)

	// No tool in threadTools is a press.
	for name := range threadTools {
		if strings.Contains(name, "press") || strings.Contains(name, "ready") && name != threadToolReady {
			t.Fatalf("threadTool %q looks like a press", name)
		}
	}
	// The thread's own credential is refused by both routes.
	for _, path := range []string{
		"/api/threads/" + rec.ID + "/ready/" + cardID + "/press",
		"/api/threads/" + rec.ID + "/ready/" + cardID + "/close",
	} {
		body := contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
		resp := doReq(t, fx.srv, http.MethodPost, path, body, map[string]string{"Authorization": "Bearer " + token})
		if resp.Code != http.StatusForbidden {
			t.Fatalf("route %s with the thread credential = %d %s, want 403", path, resp.Code, resp.Body.String())
		}
	}
	stored, _, _ = fx.threads().store.Ready(rec.ID)
	if stored.Card.Press != "" {
		t.Fatal("the thread pressed its own card")
	}
	if items := fx.store.List(); len(items) != 0 {
		t.Fatalf("the thread's attempt made %d items", len(items))
	}
}

func TestThreadCloseClosesItsCard(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/close", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("close = %d %s", resp.Code, resp.Body.String())
	}
	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok {
		t.Fatalf("ready = (%v, %v)", ok, err)
	}
	if !stored.Closed || stored.Card.ID != cardID {
		t.Fatalf("card after close = %+v", stored.Card)
	}
}

func TestThreadWithAPressIsNotDeleted(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	stored.Card.Press = contract.ThreadPressDrafts
	if err := fx.threads().store.PutReady(rec.ID, stored); err != nil {
		t.Fatal(err)
	}
	del := doReq(t, fx.srv, http.MethodDelete, "/api/threads/"+rec.ID, nil, nil)
	if del.Code != http.StatusConflict || !strings.Contains(del.Body.String(), "submitted") {
		t.Fatalf("delete a pressed card's thread = %d %s, want 409 submitted", del.Code, del.Body.String())
	}
	_ = cardID
}

func TestThreadDocumentsNameTheirItems(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, plan1, _ := fx.makeTwoPlanCard(t, rec, token)
	stored, _, _ := fx.threads().store.Ready(rec.ID)
	req := contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: stored.Card.Fingerprint}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press", req, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	item := fx.itemByPlan(t, "do the first thing")
	out := fx.ok(t, token, threadToolDocuments, map[string]any{})
	raw, _ := json.Marshal(out)
	var list contract.ThreadDocuments
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	for _, doc := range list.Documents {
		if doc.ID == plan1 && doc.ItemID != item.ID {
			t.Fatalf("plan document itemId = %q, want %q", doc.ItemID, item.ID)
		}
	}
	if list.Ready == nil || *list.Ready != contract.ThreadReadyDone {
		t.Fatalf("documents ready state = %v, want done", list.Ready)
	}
}

// makePartialTwoProjectCard makes a two-project card and presses it as start
// with the second project's submission refused, so the first plan has a started
// item and the second plan has none.
func makePartialTwoProjectCard(t *testing.T) (*threadAccessFixture, threadRecord, string, string, string, string) {
	t.Helper()
	fx := newThreadReadyFixture(t)
	rootB := t.TempDir()
	if err := fx.fleet.ws.AddProject(rootB); err != nil {
		t.Fatal(err)
	}
	projectB, _ := fx.fleet.ws.ProjectID(rootB)
	rec := fx.newThread(fx.projectID, projectB)
	token := fx.enroll(t, rec)
	planA := fx.saveReadyDoc(t, token, "plan", "Plan A", "project a plan", 1)
	planB := fx.saveReadyDoc(t, token, "plan", "Plan B", "project b plan", 2)
	result := fx.makeReadyCard(t, token, "Two projects",
		readyPlan(planA, "a", map[string]any{"projectId": fx.projectID}),
		readyPlan(planB, "b", map[string]any{"projectId": projectB}),
	)
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	fx.srv.factory = &flakyFactory{FactoryAPI: fx.srv.factory, failSubmitAt: 2}
	resp, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressStart)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	view := fx.srv.threadReadyView(rec)
	if view == nil || view.State != contract.ThreadReadyPartial {
		t.Fatalf("card after partial press = %+v, want partial", view)
	}
	// A plain factory again so the settings check and a new card work.
	fx.srv.factory = fx.srv.factory.(*flakyFactory).FactoryAPI
	return fx, rec, token, cardID, planB, projectB
}

func TestThreadCloseAPartialCard(t *testing.T) {
	fx, rec, _, cardID, _, _ := makePartialTwoProjectCard(t)
	first := fx.itemByPlan(t, "project a plan")
	if second := len(fx.store.List()); second != 1 {
		t.Fatalf("items after partial press = %d, want 1", second)
	}

	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/close", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("close partial card = %d %s", resp.Code, resp.Body.String())
	}
	var thread contract.Thread
	decodeBody(t, resp, &thread)
	if thread.Ready != nil {
		t.Fatalf("a closed card is still on the thread: %+v", thread.Ready)
	}
	// The first plan's item keeps its state, and itemIds still names it.
	state := ""
	for _, item := range fx.store.List() {
		if item.ID == first.ID {
			state = item.State
		}
	}
	if state != first.State {
		t.Fatalf("item state = %q, want %q", state, first.State)
	}
	if len(thread.ItemIDs) != 1 || thread.ItemIDs[0] != first.ID {
		t.Fatalf("thread itemIds = %v, want [%s]", thread.ItemIDs, first.ID)
	}
}

func TestThreadCloseAPartialCardUnderMovedSettings(t *testing.T) {
	fx, rec, _, cardID, _, _ := makePartialTwoProjectCard(t)
	fx.putSubagentDefaults(t, &FactoryDefaults{ReviewerSubagents: &FactorySubagentOverrides{Model: factoryTestString("prov/other")}})

	resp, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressStart)
	if resp.Code != http.StatusConflict || !strings.Contains(resp.Body.String(), "changed") {
		t.Fatalf("repeat press after settings moved = %d %s, want 409 changed", resp.Code, resp.Body.String())
	}
	closeResp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/close", nil, nil)
	if closeResp.Code != http.StatusOK {
		t.Fatalf("close partial card under moved settings = %d %s", closeResp.Code, closeResp.Body.String())
	}
	if view := fx.srv.threadReadyView(rec); view != nil {
		t.Fatalf("card after close = %+v, want nil", view)
	}
}

func TestThreadNewCardAfterPuttingTheRestAway(t *testing.T) {
	fx, rec, token, cardID, planB, projectB := makePartialTwoProjectCard(t)
	closeResp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/close", nil, nil)
	if closeResp.Code != http.StatusOK {
		t.Fatalf("close partial card = %d %s", closeResp.Code, closeResp.Body.String())
	}

	result := fx.makeReadyCard(t, token, "The rest", readyPlan(planB, "b", map[string]any{"projectId": projectB}))
	card, _ := result["card"].(map[string]any)
	newCardID, _ := card["id"].(string)
	if newCardID == "" {
		t.Fatalf("no new card: %v", result)
	}
	resp, body := fx.pressCard(t, rec, newCardID, contract.ThreadPressDrafts)
	if resp.Code != http.StatusOK {
		t.Fatalf("press new card = %d %s", resp.Code, resp.Body.String())
	}
	ready, _ := body["ready"].(map[string]any)
	if ready == nil || ready["state"] != "done" {
		t.Fatalf("new card after press = %v, want done", ready)
	}
	items := fx.store.List()
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	fx.itemByPlan(t, "project b plan")
}

func TestThreadCloseAFinishedCardIsRefused(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)
	resp, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}

	closeResp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/close", nil, nil)
	if closeResp.Code != http.StatusConflict || !strings.Contains(closeResp.Body.String(), "pressed") {
		t.Fatalf("close finished card = %d %s, want 409 pressed", closeResp.Code, closeResp.Body.String())
	}
	if view := fx.srv.threadReadyView(rec); view == nil || view.State != contract.ThreadReadyDone {
		t.Fatalf("card after refused close = %+v, want done", view)
	}
}

func TestThreadCloseTwice(t *testing.T) {
	fx, rec, _, cardID, _, _ := makePartialTwoProjectCard(t)
	for i := 0; i < 2; i++ {
		resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/close", nil, nil)
		if resp.Code != http.StatusOK {
			t.Fatalf("close %d = %d %s, want 200", i+1, resp.Code, resp.Body.String())
		}
	}
}

func TestThreadReadyRefusalNamesTheWayOut(t *testing.T) {
	fx, _, token, _, planB, projectB := makePartialTwoProjectCard(t)
	msg := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "The rest",
		"plans": []map[string]any{readyPlan(planB, "b", map[string]any{"projectId": projectB})},
	})
	want := "The person's last press is not finished. They can finish it, or put the rest away, on the card."
	if msg != want {
		t.Fatalf("partial refusal = %q, want %q", msg, want)
	}
}

func TestAPressAfterAnUnrelatedSettingApproves(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)

	// A budget the plans do not use moves the settings file, not the card.
	fx.putSettings(t, fx.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		Escalation: &FactoryEscalation{Rounds: 3},
	}})
	resp, body := fx.pressCard(t, rec, cardID, contract.ThreadPressStart)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s, want 200", resp.Code, resp.Body.String())
	}
	ready, _ := body["ready"].(map[string]any)
	if ready == nil || ready["state"] != "done" {
		t.Fatalf("card after press = %v, want done", ready)
	}
	items := fx.store.List()
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	for _, item := range items {
		if len(item.Approvals) != 1 {
			t.Fatalf("item %s approvals = %d, want 1", item.ID, len(item.Approvals))
		}
	}
}

// TestThreadReadyPressUsesTheFilledConfig: pressing a card whose plan stated
// only its routes creates the drafts with the repository, branch and native the
// card filled in.
func TestThreadReadyPressUsesTheFilledConfig(t *testing.T) {
	fx := newThreadReadyFixture(t)
	fx.putSettings(t, fx.root, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-1"}})
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)

	result := fx.makeReadyCard(t, token, "Filled", map[string]any{
		"document": plan1,
		"key":      "one",
		"config": map[string]any{
			"implementerRouting":       json.RawMessage(`{"model":"test/model"}`),
			"reviewerRouting":          json.RawMessage(`{"model":"test/model"}`),
			"noRequiredCIAcknowledged": true,
		},
	})
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	if cardID == "" {
		t.Fatalf("no card: %v", result)
	}

	resp, body := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	ready, _ := body["ready"].(map[string]any)
	if ready == nil || ready["state"] != "done" {
		t.Fatalf("card after press = %v, want done", ready)
	}
	item := fx.itemByPlan(t, "do the first thing")
	if item.Draft.Config.RepoID != "repo-1" || item.Draft.Config.TargetBranch != "main" || !item.Draft.Config.Native {
		t.Fatalf("created draft config = %+v, want repo-1, main and native", item.Draft.Config)
	}
}
