package bridge

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// threadCrewPools seeds the host's provider pools for the crew tests.
func threadCrewPools(t *testing.T, fx *threadAccessFixture) {
	t.Helper()
	if _, _, err := fx.store.PutHostSettings(FactoryHostSettings{
		Lanes: 4,
		ProviderPools: []FactoryProviderPool{
			{Name: "reviews", Routes: []FactoryProviderPoolRoute{{Model: "test/model"}}},
			{Name: "build", Routes: []FactoryProviderPoolRoute{{Model: "test/model"}}},
		},
	}, ""); err != nil {
		t.Fatalf("seed provider pools: %v", err)
	}
}

// crewCard makes a two-plan card and answers its id, its plans and its stored fingerprint.
func crewCard(t *testing.T, fx *threadAccessFixture) (threadRecord, string, string, []string) {
	t.Helper()
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)
	result := fx.makeReadyCard(t, token, "Crew", readyPlan(plan1, "one", nil), readyPlan(plan2, "two", nil))
	card, _ := result["card"].(map[string]any)
	id, _ := card["id"].(string)
	fingerprint, _ := card["fingerprint"].(string)
	if id == "" || fingerprint == "" {
		t.Fatalf("card = %v, want an id and a fingerprint", card)
	}
	return rec, token, id, []string{fingerprint}
}

func crewThread(t *testing.T, fx *threadAccessFixture, threadID string) contract.Thread {
	t.Helper()
	resp := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+threadID, nil, nil)
	var view contract.Thread
	decodeBody(t, resp, &view)
	return view
}

func TestThreadCrewChangesOnePlan(t *testing.T) {
	fx := newThreadReadyFixture(t)
	threadCrewPools(t, fx)
	rec, _, cardID, fp := crewCard(t, fx)
	before := crewThread(t, fx, rec.ID)
	if before.Ready == nil || before.Ready.State != contract.ThreadReadyOpen {
		t.Fatalf("card state = %+v, want open", before.Ready)
	}
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/crew",
		contract.ThreadCrewRequest{
			Key:         "two",
			Fingerprint: fp[0],
			Crew:        contract.FactoryCrewCommand{Reviewer: &contract.FactoryCrewPick{Pool: "reviews"}},
		}, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("crew = %d %s", resp.Code, resp.Body.String())
	}
	var view contract.Thread
	decodeBody(t, resp, &view)
	if view.Ready == nil || view.Ready.ID != cardID {
		t.Fatalf("card id = %+v, want %s", view.Ready, cardID)
	}
	if view.Ready.State != contract.ThreadReadyOpen {
		t.Fatalf("card state = %q, want open", view.Ready.State)
	}
	if view.Ready.Fingerprint == fp[0] {
		t.Fatal("fingerprint did not move after the choice")
	}
	if view.Ready.Plans[0].Config.ReviewerPool == "reviews" {
		t.Fatal("the first plan's config moved")
	}
	if got := view.Ready.Plans[1].Config.ReviewerPool; got != "reviews" {
		t.Fatalf("second plan reviewer pool = %q, want reviews", got)
	}
	if view.Ready.Plans[0].Config.ReviewerPool != "" || view.Ready.Plans[0].Config.ImplementerPool != "" {
		t.Fatalf("first plan config = %+v, want it unchanged", view.Ready.Plans[0].Config)
	}
	if view.Ready.Plans[1].Crew == nil || view.Ready.Plans[1].Crew.Reviewer.Kind != contract.FactoryOverviewRolePool ||
		view.Ready.Plans[1].Crew.Reviewer.Name != "reviews" {
		t.Fatalf("second plan crew = %+v, want the reviews pool", view.Ready.Plans[1].Crew)
	}
}

func TestThreadCrewThenPress(t *testing.T) {
	fx := newThreadReadyFixture(t)
	threadCrewPools(t, fx)
	rec, _, cardID, fp := crewCard(t, fx)

	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/crew",
		contract.ThreadCrewRequest{
			Key:         "two",
			Fingerprint: fp[0],
			Crew:        contract.FactoryCrewCommand{Reviewer: &contract.FactoryCrewPick{Pool: "reviews"}},
		}, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("crew = %d %s", resp.Code, resp.Body.String())
	}
	var after contract.Thread
	decodeBody(t, resp, &after)
	newFingerprint := after.Ready.Fingerprint

	// The old fingerprint is refused as changed.
	old := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press",
		contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: fp[0]}, nil)
	if old.Code != http.StatusConflict {
		t.Fatalf("press with the old fingerprint = %d %s, want 409 changed", old.Code, old.Body.String())
	}
	var conflict map[string]any
	decodeBody(t, old, &conflict)
	if conflict["error"] != "changed" {
		t.Fatalf("old fingerprint error = %v, want changed", conflict["error"])
	}

	press := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/press",
		contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: newFingerprint}, nil)
	if press.Code != http.StatusOK {
		t.Fatalf("press = %d %s", press.Code, press.Body.String())
	}
	var pressed contract.Thread
	decodeBody(t, press, &pressed)
	if pressed.Ready == nil || pressed.Ready.State != contract.ThreadReadyDone {
		t.Fatalf("pressed card = %+v, want done", pressed.Ready)
	}
	var secondID string
	for _, plan := range pressed.Ready.Plans {
		if plan.Key == "two" {
			secondID = plan.ItemID
		}
	}
	if secondID == "" {
		t.Fatal("plan two was not submitted")
	}
	item, err := fx.store.Get(secondID)
	if err != nil {
		t.Fatalf("get item: %v", err)
	}
	if item.Draft.Config.ReviewerPool != "reviews" {
		t.Fatalf("draft reviewer pool = %q, want reviews", item.Draft.Config.ReviewerPool)
	}
	if item.CrewChoice == nil || !item.CrewChoice.Reviewer || item.CrewChoice.Implementer {
		t.Fatalf("crew choice = %+v, want the reviewer chosen", item.CrewChoice)
	}
}

func TestThreadCrewRefusals(t *testing.T) {
	fx := newThreadReadyFixture(t)
	threadCrewPools(t, fx)
	rec, token, cardID, fp := crewCard(t, fx)
	good := contract.ThreadCrewRequest{
		Key:         "two",
		Fingerprint: fp[0],
		Crew:        contract.FactoryCrewCommand{Reviewer: &contract.FactoryCrewPick{Pool: "reviews"}},
	}

	// A pressed card refuses a crew change.
	pressedRec, _, pressedCard, pressedFP := crewCard(t, fx)
	press := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+pressedRec.ID+"/ready/"+pressedCard+"/press",
		contract.ThreadPressRequest{Press: contract.ThreadPressDrafts, Fingerprint: pressedFP[0]}, nil)
	if press.Code != http.StatusOK {
		t.Fatalf("press = %d %s", press.Code, press.Body.String())
	}

	// A closed card refuses one too.
	closedRec, _, closedCard, closedFP := crewCard(t, fx)
	closeResp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+closedRec.ID+"/ready/"+closedCard+"/close", nil, nil)
	if closeResp.Code != http.StatusOK {
		t.Fatalf("close = %d %s", closeResp.Code, closeResp.Body.String())
	}

	cases := []struct {
		name    string
		thread  string
		token   string
		card    string
		req     contract.ThreadCrewRequest
		headers map[string]string
		status  int
		code    string
	}{
		{"a pressed card", pressedRec.ID, "", pressedCard, contract.ThreadCrewRequest{Key: "two", Fingerprint: pressedFP[0], Crew: good.Crew}, nil, http.StatusConflict, "pressed"},
		{"a closed card", closedRec.ID, "", closedCard, contract.ThreadCrewRequest{Key: "two", Fingerprint: closedFP[0], Crew: good.Crew}, nil, http.StatusConflict, "closed"},
		{"an unknown key", rec.ID, "", cardID, contract.ThreadCrewRequest{Key: "nope", Fingerprint: fp[0], Crew: good.Crew}, nil, http.StatusNotFound, "not_found"},
		{"an old fingerprint", rec.ID, "", cardID, contract.ThreadCrewRequest{Key: "two", Fingerprint: "old", Crew: good.Crew}, nil, http.StatusConflict, "changed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+tc.thread+"/ready/"+tc.card+"/crew", tc.req, tc.headers)
			if resp.Code != tc.status {
				t.Fatalf("status = %d %s, want %d", resp.Code, resp.Body.String(), tc.status)
			}
			var body map[string]any
			decodeBody(t, resp, &body)
			if body["error"] != tc.code {
				t.Fatalf("error = %v, want %s", body["error"], tc.code)
			}
		})
	}
	t.Run("an agent's credential", func(t *testing.T) {
		resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/crew", good,
			map[string]string{"Authorization": "Bearer " + token})
		if resp.Code != http.StatusForbidden {
			t.Fatalf("status = %d %s, want 403", resp.Code, resp.Body.String())
		}
		var body map[string]any
		decodeBody(t, resp, &body)
		if body["error"] != "not_allowed" {
			t.Fatalf("error = %v, want not_allowed", body["error"])
		}
	})
}

func TestThreadCrewRefusesWhatCannotRun(t *testing.T) {
	fx := newThreadReadyFixture(t)
	threadCrewPools(t, fx)
	rec, _, cardID, fp := crewCard(t, fx)
	path := fx.threads().store.readyPath(rec.ID)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read card: %v", err)
	}

	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/crew",
		contract.ThreadCrewRequest{
			Key:         "two",
			Fingerprint: fp[0],
			Crew:        contract.FactoryCrewCommand{Reviewer: &contract.FactoryCrewPick{Pool: "no-such-pool"}},
		}, nil)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("status = %d %s, want 400", resp.Code, resp.Body.String())
	}
	var body map[string]string
	decodeBody(t, resp, &body)
	if body["error"] != "invalid_crew" || body["message"] == "" || body["field"] == "" {
		t.Fatalf("body = %v, want invalid_crew with a message and field", body)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read card after refusal: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("stored card changed on a refused choice:\n before %s\n after  %s", before, after)
	}
}

func TestThreadCrewSurvivesANewCard(t *testing.T) {
	fx := newThreadReadyFixture(t)
	threadCrewPools(t, fx)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)
	result := fx.makeReadyCard(t, token, "Crew", readyPlan(plan1, "one", nil), readyPlan(plan2, "two", nil))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	fingerprint, _ := card["fingerprint"].(string)
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/crew",
		contract.ThreadCrewRequest{
			Key:         "two",
			Fingerprint: fingerprint,
			Crew:        contract.FactoryCrewCommand{Reviewer: &contract.FactoryCrewPick{Pool: "reviews"}},
		}, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("crew = %d %s", resp.Code, resp.Body.String())
	}

	// The agent rewrites the plan and calls thread_ready again.
	if _, err := fx.threads().store.SaveDocument(rec.ID, plan2, contract.ThreadPlan, "Plan 2", "changed", 2, 1); err != nil {
		t.Fatal(err)
	}
	again := fx.makeReadyCard(t, token, "Crew again", readyPlan(plan1, "one", nil), readyPlan(plan2, "two", nil))
	againCard, _ := again["card"].(map[string]any)
	plans, _ := againCard["plans"].([]any)
	second, _ := plans[1].(map[string]any)
	config, _ := second["config"].(map[string]any)
	if config["reviewerPool"] != "reviews" {
		t.Fatalf("remade card plan two config = %v, want the reviews pool kept", config)
	}
	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok {
		t.Fatalf("stored card = (%v, %v)", ok, err)
	}
	if _, held := stored.Crew["two"]; !held {
		t.Fatalf("stored crew = %+v, want the choice for plan two kept", stored.Crew)
	}
}

func TestThreadCrewDefaultsChoiceSurvivesANewCard(t *testing.T) {
	fx := newThreadReadyFixture(t)
	threadCrewPools(t, fx)
	if err := fx.fleet.ws.PutProjectSettings(fx.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:       "main",
		HostID:             "local",
		ImplementerRouting: json.RawMessage(`{"model":"test/model"}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/default-review"}`),
	}}); err != nil {
		t.Fatalf("seed project defaults: %v", err)
	}
	planConfig := func() map[string]any {
		return threadReadyPlanConfig()
	}
	withConfig := func(doc, key string, config map[string]any) map[string]any {
		plan := readyPlan(doc, key, nil)
		plan["config"] = config
		return plan
	}
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)
	result := fx.makeReadyCard(t, token, "Crew", withConfig(plan1, "one", planConfig()), withConfig(plan2, "two", planConfig()))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	fingerprint, _ := card["fingerprint"].(string)
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/crew",
		contract.ThreadCrewRequest{
			Key:         "two",
			Fingerprint: fingerprint,
			Crew:        contract.FactoryCrewCommand{Reviewer: &contract.FactoryCrewPick{Default: true}},
		}, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("crew = %d %s", resp.Code, resp.Body.String())
	}
	var chosen contract.Thread
	decodeBody(t, resp, &chosen)
	if chosen.Ready == nil || chosen.Ready.Plans[1].Crew == nil || !chosen.Ready.Plans[1].Crew.Reviewer.ChosenByPerson {
		t.Fatalf("second plan crew = %+v, want the reviewer marked as the person's choice", chosen.Ready)
	}
	if got := string(chosen.Ready.Plans[1].Config.ReviewerRouting); got != `{"model":"test/default-review"}` {
		t.Fatalf("second plan reviewer routing = %s, want the project default", got)
	}

	// The agent rewrites the plan, stating its own reviewer route again, and calls thread_ready again.
	if _, err := fx.threads().store.SaveDocument(rec.ID, plan2, contract.ThreadPlan, "Plan 2", "changed", 2, 1); err != nil {
		t.Fatal(err)
	}
	again := fx.makeReadyCard(t, token, "Crew again", withConfig(plan1, "one", planConfig()), withConfig(plan2, "two", planConfig()))
	againCard, _ := again["card"].(map[string]any)
	plans, _ := againCard["plans"].([]any)
	second, _ := plans[1].(map[string]any)
	config, _ := second["config"].(map[string]any)
	rawConfig, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("remade card plan two config: %v", err)
	}
	var remade FactoryConfig
	if err := json.Unmarshal(rawConfig, &remade); err != nil {
		t.Fatalf("remade card plan two config: %v", err)
	}
	if got := string(remade.ReviewerRouting); !strings.Contains(got, "test/default-review") {
		t.Fatalf("remade card plan two reviewer routing = %s, want the person's project default kept over the agent's route (config %s)", got, rawConfig)
	}
	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok {
		t.Fatalf("stored card = (%v, %v)", ok, err)
	}
	if _, held := stored.Crew["two"]; !held {
		t.Fatalf("stored crew = %+v, want the default choice for plan two kept", stored.Crew)
	}
}

func TestThreadCrewIsDroppedWithItsPlan(t *testing.T) {
	fx := newThreadReadyFixture(t)
	threadCrewPools(t, fx)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)
	result := fx.makeReadyCard(t, token, "Crew", readyPlan(plan1, "one", nil), readyPlan(plan2, "two", nil))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	fingerprint, _ := card["fingerprint"].(string)
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/crew",
		contract.ThreadCrewRequest{
			Key:         "two",
			Fingerprint: fingerprint,
			Crew:        contract.FactoryCrewCommand{Reviewer: &contract.FactoryCrewPick{Pool: "reviews"}},
		}, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("crew = %d %s", resp.Code, resp.Body.String())
	}

	// The new card leaves plan two off: its choice is not kept for a later one.
	fx.makeReadyCard(t, token, "Only one", readyPlan(plan1, "one", nil))
	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok {
		t.Fatalf("stored card = (%v, %v)", ok, err)
	}
	if _, held := stored.Crew["two"]; held {
		t.Fatalf("stored crew = %+v, want the dropped plan's choice gone", stored.Crew)
	}

	// A later card that names the key again gets no choice.
	third := fx.makeReadyCard(t, token, "Two again", readyPlan(plan2, "two", nil))
	thirdCard, _ := third["card"].(map[string]any)
	plans, _ := thirdCard["plans"].([]any)
	only, _ := plans[0].(map[string]any)
	config, _ := only["config"].(map[string]any)
	if config["reviewerPool"] == "reviews" {
		t.Fatalf("later card plan two config = %v, want no kept choice", config)
	}
}

func TestThreadCrewThatCannotRunIsAsked(t *testing.T) {
	fx := newThreadReadyFixture(t)
	threadCrewPools(t, fx)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)
	plan2 := fx.saveReadyDoc(t, token, "plan", "Plan 2", "do the second thing", 2)
	result := fx.makeReadyCard(t, token, "Crew", readyPlan(plan1, "one", nil), readyPlan(plan2, "two", nil))
	card, _ := result["card"].(map[string]any)
	cardID, _ := card["id"].(string)
	fingerprint, _ := card["fingerprint"].(string)
	resp := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+rec.ID+"/ready/"+cardID+"/crew",
		contract.ThreadCrewRequest{
			Key:         "two",
			Fingerprint: fingerprint,
			Crew:        contract.FactoryCrewCommand{Reviewer: &contract.FactoryCrewPick{Pool: "reviews"}},
		}, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("crew = %d %s", resp.Code, resp.Body.String())
	}

	// The host's pool is removed before the agent makes the card again.
	if _, _, err := fx.store.PutHostSettings(FactoryHostSettings{
		Lanes:         4,
		ProviderPools: []FactoryProviderPool{{Name: "build", Routes: []FactoryProviderPoolRoute{{Model: "test/model"}}}},
	}, ""); err != nil {
		t.Fatal(err)
	}
	failure := threadReadyFailureText(t, fx.srv, token, threadToolReady, map[string]any{
		"title": "Crew again",
		"plans": []map[string]any{readyPlan(plan1, "one", nil), readyPlan(plan2, "two", nil)},
	})
	want := `Plan "two": the person chose who works on it, and that cannot run now: unknown reviewer pool Ask them.`
	if !strings.Contains(failure, want) {
		t.Fatalf("failure = %q, want %q", failure, want)
	}
}
