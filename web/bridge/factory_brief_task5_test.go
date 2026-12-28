package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func briefArgsMap(problem, answer string) map[string]any {
	return map[string]any{
		"problem": problem,
		"changes": []string{"A roomier layout"},
		"notice":  "The screen is less cramped",
		"leftOut": []string{"No theme change"},
		"risk":    "Nothing major",
		"decisions": []any{map[string]any{
			"id": "layout", "question": "How should it look?", "answer": answer,
			"why":     "The old one was cramped",
			"options": []string{"Compact", "Roomier"},
			"source":  "answered",
		}},
	}
}

func TestDraftToolsTakeABrief(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())

	// Create stores the brief, trimmed and with its decisions assumed.
	args := f.proposal("brief-create")
	args["brief"] = briefArgsMap("  Too cramped  ", "Compact")
	created := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, args)
	itemID := created["itemId"].(string)
	item, err := f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Draft.Brief == nil || item.Draft.Brief.Problem != "Too cramped" {
		t.Fatalf("created brief = %+v", item.Draft.Brief)
	}
	if d := item.Draft.Brief.Decisions[0]; d.Source != FactoryBriefAssumed || d.ID != "layout" {
		t.Fatalf("created decision = %+v", d)
	}

	// A dry run answers the brief as it would be stored.
	dryArgs := f.proposal("brief-dry")
	dryArgs["brief"] = briefArgsMap("  Dry problem  ", "Compact")
	dryArgs["dryRun"] = true
	dry := factoryToolOK(t, f.srv, f.token, factoryToolCreateDraft, dryArgs)
	dryItem := dry["items"].([]any)[0].(map[string]any)
	dryBrief, _ := dryItem["brief"].(map[string]any)
	if dryBrief == nil || dryBrief["problem"] != "Dry problem" {
		t.Fatalf("dry run brief = %v", dryItem["brief"])
	}
	dryDecisions, _ := dryBrief["decisions"].([]any)
	if len(dryDecisions) != 1 || dryDecisions[0].(map[string]any)["source"] != FactoryBriefAssumed {
		t.Fatalf("dry run decisions = %v", dryBrief["decisions"])
	}

	// Update replaces the brief it sends.
	update := f.update(itemID, "brief-update", item.Version, "Add the thing")
	update["brief"] = briefArgsMap("Still cramped", "Roomier")
	factoryToolOK(t, f.srv, f.token, factoryToolUpdateDraft, update)
	item, err = f.store.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Draft.Brief == nil || item.Draft.Brief.Problem != "Still cramped" ||
		item.Draft.Brief.Decisions[0].Answer != "Roomier" {
		t.Fatalf("updated brief = %+v", item.Draft.Brief)
	}

	// Submit stores each plan's brief.
	config := f.submitConfig()
	plan := f.submittedPlan("brief-plan", map[string]any{
		"config": config,
		"brief":  briefArgsMap("Submitted problem", "Compact"),
	})
	result := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, f.submitArgs("brief-submit", plan))
	submittedID := submittedPlans(t, result)[0]["itemId"].(string)
	submitted, err := f.store.Get(submittedID)
	if err != nil {
		t.Fatal(err)
	}
	if submitted.Draft.Brief == nil || submitted.Draft.Brief.Problem != "Submitted problem" {
		t.Fatalf("submitted brief = %+v", submitted.Draft.Brief)
	}
}

func TestThreadCardCarriesABrief(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)

	cardA := fx.makeReadyCard(t, token, "The work",
		readyPlan(plan1, "one", map[string]any{"brief": briefArgsMap("First problem", "Compact")}))
	cardAMap := cardA["card"].(map[string]any)
	planA := cardAMap["plans"].([]any)[0].(map[string]any)
	briefA, _ := planA["brief"].(map[string]any)
	if briefA == nil || briefA["problem"] != "First problem" {
		t.Fatalf("card plan brief = %v", planA["brief"])
	}
	fpA := cardAMap["fingerprint"].(string)

	// A card with another brief has another fingerprint.
	cardB := fx.makeReadyCard(t, token, "The work",
		readyPlan(plan1, "one", map[string]any{"brief": briefArgsMap("Second problem", "Roomier")}))
	cardBMap := cardB["card"].(map[string]any)
	fpB := cardBMap["fingerprint"].(string)
	if fpA == fpB {
		t.Fatal("two cards with different briefs have the same fingerprint")
	}

	// The press stores the brief on the draft.
	cardID := cardBMap["id"].(string)
	resp, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
	if resp.Code != 200 {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	item := fx.itemByPlan(t, "do the first thing")
	if item.Draft.Brief == nil || item.Draft.Brief.Problem != "Second problem" {
		t.Fatalf("pressed draft brief = %+v", item.Draft.Brief)
	}
	if d := item.Draft.Brief.Decisions[0]; d.Source != FactoryBriefAssumed || d.Answer != "Roomier" {
		t.Fatalf("pressed draft decision = %+v", d)
	}
}

func TestThreadCardWithoutABriefKeepsItsFingerprint(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	plan1 := fx.saveReadyDoc(t, token, "plan", "Plan 1", "do the first thing", 1)

	result := fx.makeReadyCard(t, token, "The work", readyPlan(plan1, "one", nil))
	card := result["card"].(map[string]any)
	cardID := card["id"].(string)

	// The fingerprint is the one the pre-brief payload hashes: no "brief" key
	// is written for a card that carries none.
	stored, ok, err := fx.threads().store.Ready(rec.ID)
	if err != nil || !ok {
		t.Fatalf("ready = (%v, %v)", ok, err)
	}
	type legacyPlan struct {
		Key          string                       `json:"key"`
		DocumentID   string                       `json:"documentId"`
		Version      int                          `json:"version"`
		SHA256       string                       `json:"sha256"`
		ProjectID    string                       `json:"projectId"`
		Config       json.RawMessage              `json:"config"`
		Needs        []string                     `json:"needs,omitempty"`
		NotAlongside []string                     `json:"notAlongside,omitempty"`
		Criteria     []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	}
	p := stored.Card.Plans[0]
	config, _ := json.Marshal(p.Config)
	payload, _ := json.Marshal(struct {
		Title string       `json:"title"`
		Spec  *struct{}    `json:"spec,omitempty"`
		Plans []legacyPlan `json:"plans"`
	}{Title: stored.Card.Title, Plans: []legacyPlan{{
		Key: p.Key, DocumentID: p.DocumentID, Version: p.Version, SHA256: p.SHA256,
		ProjectID: p.ProjectID, Config: config, Needs: p.Needs, NotAlongside: p.NotAlongside,
		Criteria: stored.Args[0].AcceptanceCriteria,
	}}})
	if strings.Contains(string(payload), "brief") {
		t.Fatalf("legacy payload mentions brief: %s", payload)
	}
	sum := sha256.Sum256(payload)
	if want := hex.EncodeToString(sum[:]); stored.Card.Fingerprint != want {
		t.Fatalf("fingerprint = %s, want the legacy %s", stored.Card.Fingerprint, want)
	}

	resp, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressDrafts)
	if resp.Code != 200 {
		t.Fatalf("press of a card without a brief = %d %s", resp.Code, resp.Body.String())
	}
	item := fx.itemByPlan(t, "do the first thing")
	if item.Draft.Brief != nil {
		t.Fatalf("pressed draft brief = %+v, want none", item.Draft.Brief)
	}
}
