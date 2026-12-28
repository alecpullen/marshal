package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func crewTestRouting() json.RawMessage {
	return json.RawMessage(`{"model":"test/model"}`)
}

func crewTestDefaults() *FactoryDefaults {
	return &FactoryDefaults{
		TargetBranch:       "main",
		HostID:             "local",
		ImplementerRouting: crewTestRouting(),
		ReviewerRouting:    crewTestRouting(),
	}
}

func crewTestDraft(t *testing.T, f *factoryDefaultsFixture, requestID string, edit func(*FactoryCreate)) FactoryItem {
	t.Helper()
	req := f.handoff(requestID, f.root)
	if edit != nil {
		edit(&req)
	}
	return f.created(t, req)
}

func TestCrewPoolAndRouteReplaceEachOther(t *testing.T) {
	route := json.RawMessage(`{"model":"test/impl"}`)
	conf := FactoryConfig{ImplementerRouting: route}
	out := factoryCrewApply(conf, FactoryConfig{}, FactoryCrewCommand{
		Implementer: &FactoryCrewPick{Pool: "by-priority"},
	})
	if out.ImplementerPool != "by-priority" || len(out.ImplementerRouting) != 0 {
		t.Fatalf("pool pick = pool %q route %s, want the pool and no route", out.ImplementerPool, out.ImplementerRouting)
	}
	out = factoryCrewApply(out, FactoryConfig{}, FactoryCrewCommand{
		Implementer: &FactoryCrewPick{Route: route},
	})
	if out.ImplementerPool != "" || string(out.ImplementerRouting) != string(route) {
		t.Fatalf("route pick = pool %q route %s, want the route and no pool", out.ImplementerPool, out.ImplementerRouting)
	}
}

func TestCrewReviewerTakesEveryReview(t *testing.T) {
	oldReviewer := json.RawMessage(`{"model":"test/old-review"}`)
	newReviewer := json.RawMessage(`{"model":"test/new-review"}`)
	followUp := json.RawMessage(`{"model":"test/follow-up"}`)
	conf := FactoryConfig{
		ReviewerPool:            "pilot",
		ReviewerRouting:         oldReviewer,
		FollowUpReviewerRouting: followUp,
	}
	out := factoryCrewApply(conf, FactoryConfig{}, FactoryCrewCommand{
		Reviewer: &FactoryCrewPick{Route: newReviewer},
	})
	if out.ReviewerPool != "" || string(out.ReviewerRouting) != string(newReviewer) || len(out.FollowUpReviewerRouting) != 0 {
		t.Fatalf("reviewer route pick = pool %q route %s follow-up %s", out.ReviewerPool, out.ReviewerRouting, out.FollowUpReviewerRouting)
	}
	out = factoryCrewApply(conf, FactoryConfig{}, FactoryCrewCommand{
		Reviewer:         &FactoryCrewPick{Route: newReviewer},
		FollowUpReviewer: &FactoryCrewPick{Route: followUp},
	})
	if string(out.FollowUpReviewerRouting) != string(followUp) {
		t.Fatalf("follow-up pick = %s, want %s kept", out.FollowUpReviewerRouting, followUp)
	}
}

func TestCrewReviewerPoolReplacesAnAgent(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := f.agentDraft(t, "create-1", crewTestRouting(), agentRouteJSON("claude", nil), nil)
	updated, err := api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "crew-1", Kind: "set_crew", ExpectedVersion: item.Version,
		Crew: &FactoryCrewCommand{Reviewer: &FactoryCrewPick{Pool: "pilot"}},
	})
	if err != nil {
		t.Fatalf("set_crew reviewer pool: %v", err)
	}
	conf := updated.Draft.Config
	if conf.ReviewerPool != "pilot" {
		t.Fatalf("reviewer pool = %q, want pilot", conf.ReviewerPool)
	}
	if _, isAgent := factoryAgentRouteOf(conf.ReviewerRouting); isAgent {
		t.Fatalf("reviewer route %s is still an agent", conf.ReviewerRouting)
	}
	var read factoryRouteRead
	if err := json.Unmarshal(conf.ReviewerRouting, &read); err != nil || read.Model != "test/model" {
		t.Fatalf("reviewer route = %s (%v), want the project's model route", conf.ReviewerRouting, err)
	}
	if len(conf.FollowUpReviewerRouting) != 0 {
		t.Fatalf("follow-up route = %s, want cleared", conf.FollowUpReviewerRouting)
	}
	if updated.CrewChoice == nil || updated.CrewChoice.Reviewer != true {
		t.Fatalf("crew choice = %+v, want the reviewer chosen", updated.CrewChoice)
	}
}

func TestCrewDefaultGivesTheRoleBack(t *testing.T) {
	defaults := crewTestDefaults()
	defaults.ImplementerRouting = nil
	defaults.ImplementerPool = "pilot"
	f, api := agentPoolFixture(t, ProjectSettings{FactoryDefaults: defaults},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", func(req *FactoryCreate) {
		req.Config.ImplementerRouting = json.RawMessage(`{"model":"test/old"}`)
		req.Config.ReviewerRouting = json.RawMessage(`{"model":"test/other"}`)
	})
	updated, err := api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "crew-1", Kind: "set_crew", ExpectedVersion: item.Version,
		Crew: &FactoryCrewCommand{Implementer: &FactoryCrewPick{Default: true}},
	})
	if err != nil {
		t.Fatalf("set_crew implementer default: %v", err)
	}
	conf := updated.Draft.Config
	if conf.ImplementerPool != "pilot" || len(factoryUnsetRoute(conf.ImplementerRouting)) != 0 {
		t.Fatalf("implementer = pool %q route %s, want the project's pool", conf.ImplementerPool, conf.ImplementerRouting)
	}
	var read factoryRouteRead
	if err := json.Unmarshal(conf.ReviewerRouting, &read); err != nil || read.Model != "test/other" {
		t.Fatalf("reviewer route = %s (%v), want the draft's own route kept", conf.ReviewerRouting, err)
	}
	if updated.CrewChoice != nil {
		t.Fatalf("crew choice = %+v, want nil once both roles are back to the project's defaults", updated.CrewChoice)
	}
}

func TestCrewSetWritesTheFollowFlags(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", nil)
	if !item.Draft.Config.ImplementerFollows || !item.Draft.Config.ReviewerFollows {
		t.Fatalf("draft flags = %v/%v, want both following the defaults",
			item.Draft.Config.ImplementerFollows, item.Draft.Config.ReviewerFollows)
	}

	chosen, err := api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "crew-chosen", Kind: "set_crew", ExpectedVersion: item.Version,
		Crew: &FactoryCrewCommand{Reviewer: &FactoryCrewPick{Route: json.RawMessage(`{"model":"test/other"}`)}},
	})
	if err != nil {
		t.Fatalf("set_crew chosen reviewer: %v", err)
	}
	if chosen.Draft.Config.ReviewerFollows {
		t.Fatal("a chosen reviewer route left the reviewer following the default")
	}
	if !chosen.Draft.Config.ImplementerFollows {
		t.Fatal("choosing the reviewer cleared the implementer's follow flag")
	}

	back, err := api.Command(context.Background(), chosen.ID, FactoryCommand{
		RequestID: "crew-back", Kind: "set_crew", ExpectedVersion: chosen.Version,
		Crew: &FactoryCrewCommand{Reviewer: &FactoryCrewPick{Default: true}},
	})
	if err != nil {
		t.Fatalf("set_crew reviewer default: %v", err)
	}
	if !back.Draft.Config.ReviewerFollows {
		t.Fatal("giving the reviewer back to the default did not mark it following")
	}
}

func TestCrewRefusesAPickThatNamesTwo(t *testing.T) {
	cases := []struct {
		name string
		crew *FactoryCrewCommand
	}{
		{"no role", &FactoryCrewCommand{}},
		{"an empty pick", &FactoryCrewCommand{Implementer: &FactoryCrewPick{}}},
		{"a pool beside a route", &FactoryCrewCommand{Implementer: &FactoryCrewPick{
			Pool: "pilot", Route: json.RawMessage(`{"model":"test/model"}`),
		}}},
		{"a follow-up pool", &FactoryCrewCommand{FollowUpReviewer: &FactoryCrewPick{Pool: "pilot"}}},
	}
	api := &factoryAPI{}
	item := FactoryItem{State: "draft"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := api.factoryResolveCrew(context.Background(), item, tc.crew, nil)
			if !errors.Is(err, errFactoryInput) {
				t.Fatalf("err = %v, want invalid input", err)
			}
			if tc.name == "a follow-up pool" && !strings.Contains(err.Error(), "provider list reviews every round") {
				t.Fatalf("err = %v, want the follow-up pool refusal", err)
			}
		})
	}
}

func TestCrewRefusesAnAgentsPrincipal(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		p    *factoryPrincipal
	}{
		{"a client", &factoryPrincipal{ClientID: "c1", Action: "operate"}},
		{"a thread", &factoryPrincipal{SessionID: "s1", Action: "operate"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := FactoryItem{ID: "item", Title: "the item", State: "draft"}
			before, _ := json.Marshal(item)
			freeze := FactoryConfig{ReviewerRouting: json.RawMessage(`{"model":"test/other"}`)}
			cmd := FactoryCommand{
				RequestID: "r1", Kind: "set_crew", CrewFreeze: &freeze,
				Crew: &FactoryCrewCommand{Reviewer: &FactoryCrewPick{Route: json.RawMessage(`{"model":"test/other"}`)}},
			}
			err := factoryApplyCommandFrom(&item, cmd, tc.p, false, nil, nil, nil, now)
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("set_crew by %s = %v, want a conflict", tc.name, err)
			}
			after, _ := json.Marshal(item)
			if string(after) != string(before) {
				t.Fatalf("the refused command changed the item: %s", after)
			}
		})
	}
}

func TestCrewRefusesAnItemThatStarted(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	crew := &FactoryCrewCommand{Reviewer: &FactoryCrewPick{Route: json.RawMessage(`{"model":"test/other"}`)}}
	item := FactoryItem{ID: "item", Title: "the item", State: "queued"}
	before, _ := json.Marshal(item)
	freeze := FactoryConfig{ReviewerRouting: json.RawMessage(`{"model":"test/other"}`)}
	cmd := FactoryCommand{RequestID: "r1", Kind: "set_crew", Crew: crew, CrewFreeze: &freeze}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
	err := factoryApplyCommandFrom(&item, cmd, p, false, nil, nil, nil, now)
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("set_crew on a queued item = %v, want a conflict", err)
	}
	after, _ := json.Marshal(item)
	if string(after) != string(before) {
		t.Fatalf("the refused command changed the item: %s", after)
	}
	api := &factoryAPI{}
	if _, err := api.factoryResolveCrew(context.Background(), item, crew, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("resolve crew on a queued item = %v, want a conflict", err)
	}
}

func TestCrewLeavesThePlanAlone(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", func(req *FactoryCreate) {
		req.Plan = "# Plan\n\n## Task 1: the thing\n\n**Goal:** do it.\n"
		req.Spec = "# Spec\n\nThe specification.\n"
		req.Priority = "high"
	})
	before := factoryCopy(item)
	route := json.RawMessage(`{"model":"test/other"}`)
	updated, err := api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "crew-1", Kind: "set_crew", ExpectedVersion: item.Version,
		Crew: &FactoryCrewCommand{Reviewer: &FactoryCrewPick{Route: route}},
	})
	if err != nil {
		t.Fatalf("set_crew reviewer route: %v", err)
	}
	if updated.Draft.Plan != before.Draft.Plan || updated.Draft.Spec != before.Draft.Spec {
		t.Fatal("the plan or the specification changed")
	}
	if !reflect.DeepEqual(updated.Draft.Needs, before.Draft.Needs) ||
		!reflect.DeepEqual(updated.Draft.NotAlongside, before.Draft.NotAlongside) ||
		updated.Priority != before.Priority || updated.Draft.Priority != before.Draft.Priority {
		t.Fatalf("the edges or the priority changed: %+v", updated)
	}
	want := before.Draft.Config
	want.ReviewerRouting = route
	want.FollowUpReviewerRouting = nil
	want.ReviewerFollows = false
	if !reflect.DeepEqual(updated.Draft.Config, want) {
		t.Fatalf("configuration = %+v, want only the reviewer route changed: %+v", updated.Draft.Config, want)
	}
}

func TestCrewRepeatedRequestChangesNothing(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", nil)
	cmd := FactoryCommand{
		RequestID: "crew-repeat", Kind: "set_crew", ExpectedVersion: item.Version,
		Crew: &FactoryCrewCommand{Reviewer: &FactoryCrewPick{Route: json.RawMessage(`{"model":"test/other"}`)}},
	}
	first, err := api.Command(context.Background(), item.ID, cmd)
	if err != nil {
		t.Fatalf("first set_crew: %v", err)
	}
	// A defaults change that would refuse the same command if it were
	// resolved again.
	broken := crewTestDefaults()
	broken.ReviewerPool = "gone"
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: broken}); err != nil {
		t.Fatal(err)
	}
	again, err := api.Command(context.Background(), item.ID, cmd)
	if err != nil {
		t.Fatalf("repeated set_crew: %v", err)
	}
	if again.Version != first.Version {
		t.Fatalf("repeated request answered version %d, want %d", again.Version, first.Version)
	}
	if !reflect.DeepEqual(again.Draft.Config, first.Draft.Config) {
		t.Fatalf("repeated request changed the crew: %+v, want %+v", again.Draft.Config, first.Draft.Config)
	}
}

func TestCrewRefusesAModelTheHostDoesNotServe(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", nil)
	_, err := api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "crew-bad", Kind: "set_crew", ExpectedVersion: item.Version,
		Crew: &FactoryCrewCommand{Reviewer: &FactoryCrewPick{Route: json.RawMessage(`{"model":"ghost/missing"}`)}},
	})
	if err == nil {
		t.Fatal("set_crew with an unserved model succeeded")
	}
	refusal, ok := factoryRefusalOf(err)
	if !ok || refusal.Field != "config.reviewerRouting" {
		t.Fatalf("refusal = %+v, want config.reviewerRouting", refusal)
	}
	stored, getErr := api.Get(item.ID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	if stored.Version != item.Version || !reflect.DeepEqual(stored.Draft.Config, item.Draft.Config) {
		t.Fatalf("the refused command changed the draft: %+v", stored.Draft.Config)
	}
}

func crewRewrite(t *testing.T, f *factoryDefaultsFixture, item FactoryItem, requestID string, edit func(*FactoryCreate)) FactoryItem {
	t.Helper()
	req := item.Draft
	req.RequestID = requestID
	req.SubmissionID = ""
	if edit != nil {
		edit(&req)
	}
	p := factoryPrincipal{
		Actor:    contract.Actor{Kind: contract.ActorPerson, Name: "sam"},
		ClientID: "client-1", ProjectID: "project-1", Action: factoryCapabilityEditDraft, RequestID: requestID,
	}
	updated, err := f.store.ReplaceDraft(item.ID, requestID, item.Version, req, req, nil, p, time.Now().UTC())
	if err != nil {
		t.Fatalf("replace draft: %v", err)
	}
	return updated
}

func TestCrewFollowUpDefaultKeepsReviewerChoice(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	reviewer := json.RawMessage(`{"model":"test/chosen-reviewer"}`)
	followUp := json.RawMessage(`{"model":"test/follow-up"}`)
	item := FactoryItem{
		ID: "item", Title: "the item", State: "draft",
		Draft:      FactoryCreate{Config: FactoryConfig{ReviewerRouting: reviewer, FollowUpReviewerRouting: followUp}},
		CrewChoice: &FactoryCrewChoice{Reviewer: true},
	}
	freeze := FactoryConfig{ReviewerRouting: reviewer}
	cmd := FactoryCommand{
		RequestID: "r1", Kind: "set_crew", CrewFreeze: &freeze,
		Crew: &FactoryCrewCommand{FollowUpReviewer: &FactoryCrewPick{Default: true}},
	}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
	if err := factoryApplyCommandFrom(&item, cmd, p, false, nil, nil, nil, now); err != nil {
		t.Fatalf("set_crew follow-up default = %v", err)
	}
	if len(factoryUnsetRoute(item.Draft.Config.FollowUpReviewerRouting)) != 0 {
		t.Fatalf("follow-up route = %s, want cleared", item.Draft.Config.FollowUpReviewerRouting)
	}
	if item.Draft.Config.ReviewerFollows {
		t.Fatal("giving only the follow-up route back to the default marked the chosen reviewer as following")
	}
	if item.CrewChoice == nil || !item.CrewChoice.Reviewer {
		t.Fatalf("crew choice = %+v, want the reviewer still chosen", item.CrewChoice)
	}
}

func TestCrewFollowUpDefaultLeavesReviewerFollowAlone(t *testing.T) {
	route := json.RawMessage(`{"model":"test/default-reviewer"}`)
	followUp := json.RawMessage(`{"model":"test/follow-up"}`)
	defaults := FactoryConfig{ReviewerPool: "pilot", ReviewerRouting: route}

	// A reviewer explicitly chosen with the same pool and route as the project
	// default is still a chosen reviewer: giving only the follow-up route back
	// to the default must not convert the role into a following one.
	chosen := FactoryConfig{ReviewerPool: "pilot", ReviewerRouting: route, FollowUpReviewerRouting: followUp}
	out := factoryCrewApply(chosen, defaults, FactoryCrewCommand{
		FollowUpReviewer: &FactoryCrewPick{Default: true},
	})
	if len(factoryUnsetRoute(out.FollowUpReviewerRouting)) != 0 {
		t.Fatalf("follow-up route = %s, want cleared", out.FollowUpReviewerRouting)
	}
	if out.ReviewerFollows {
		t.Fatal("giving only the follow-up route back to the default marked a chosen reviewer as following")
	}
	if out.ReviewerPool != "pilot" || string(out.ReviewerRouting) != string(route) {
		t.Fatalf("reviewer = pool %q route %s, want the chosen reviewer kept", out.ReviewerPool, out.ReviewerRouting)
	}

	// A reviewer that follows the default stops following when a follow-up
	// route is chosen for it: the chosen follow-up route is an exact choice
	// and the follow pass must leave it alone (G10).
	following := FactoryConfig{ReviewerPool: "pilot", ReviewerRouting: route, ReviewerFollows: true}
	out = factoryCrewApply(following, defaults, FactoryCrewCommand{
		FollowUpReviewer: &FactoryCrewPick{Route: followUp},
	})
	if out.ReviewerFollows {
		t.Fatal("choosing a follow-up route kept the reviewer role following the default")
	}
	if string(out.FollowUpReviewerRouting) != string(followUp) {
		t.Fatalf("follow-up route = %s, want %s", out.FollowUpReviewerRouting, followUp)
	}
	if out.ReviewerPool != "pilot" || string(out.ReviewerRouting) != string(route) {
		t.Fatalf("reviewer = pool %q route %s, want the reviewer kept", out.ReviewerPool, out.ReviewerRouting)
	}

	// The overview reports the chosen follow-up route as the person's choice,
	// not as the project default.
	item := FactoryItem{State: "draft", CrewChoice: &FactoryCrewChoice{Reviewer: true}}
	overview := factoryOverviewCrew(item, FactoryConfig{ReviewerRouting: route, FollowUpReviewerRouting: followUp}, &defaults, nil)
	if overview == nil || overview.FollowUpReviewer == nil {
		t.Fatalf("overview = %+v, want a follow-up reviewer role", overview)
	}
	if overview.FollowUpReviewer.ProjectDefault {
		t.Fatal("the overview reported the chosen follow-up route as the project default")
	}
	if !overview.FollowUpReviewer.ChosenByPerson {
		t.Fatal("the overview did not report the chosen follow-up route as the person's choice")
	}
}

func TestCrewSurvivesARewrite(t *testing.T) {
	f, api := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", func(req *FactoryCreate) {
		req.Config.ImplementerRouting = json.RawMessage(`{"model":"test/old-builder"}`)
		req.Config.ReviewerRouting = json.RawMessage(`{"model":"test/old-reviewer"}`)
	})
	chosen, err := api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "crew-1", Kind: "set_crew", ExpectedVersion: item.Version,
		Crew: &FactoryCrewCommand{Reviewer: &FactoryCrewPick{Route: json.RawMessage(`{"model":"test/chosen-reviewer"}`)}},
	})
	if err != nil {
		t.Fatalf("set_crew: %v", err)
	}
	rewritten := crewRewrite(t, f, chosen, "rewrite-1", func(req *FactoryCreate) {
		req.Config.ImplementerRouting = json.RawMessage(`{"model":"test/new-builder"}`)
		req.Config.ReviewerRouting = json.RawMessage(`{"model":"test/new-reviewer"}`)
	})
	var impl, rev factoryRouteRead
	if err := json.Unmarshal(rewritten.Draft.Config.ImplementerRouting, &impl); err != nil || impl.Model != "test/new-builder" {
		t.Fatalf("implementer = %s (%v), want the replacement's builder", rewritten.Draft.Config.ImplementerRouting, err)
	}
	if err := json.Unmarshal(rewritten.Draft.Config.ReviewerRouting, &rev); err != nil || rev.Model != "test/chosen-reviewer" {
		t.Fatalf("reviewer = %s (%v), want the person's chosen reviewer kept", rewritten.Draft.Config.ReviewerRouting, err)
	}
}

func TestCrewRewriteWithoutAChoice(t *testing.T) {
	f, _ := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", nil)
	rewritten := crewRewrite(t, f, item, "rewrite-1", func(req *FactoryCreate) {
		req.Config.ImplementerRouting = json.RawMessage(`{"model":"test/new-builder"}`)
		req.Config.ReviewerRouting = json.RawMessage(`{"model":"test/new-reviewer"}`)
	})
	var impl, rev factoryRouteRead
	if err := json.Unmarshal(rewritten.Draft.Config.ImplementerRouting, &impl); err != nil || impl.Model != "test/new-builder" {
		t.Fatalf("implementer = %s (%v), want the replacement's builder", rewritten.Draft.Config.ImplementerRouting, err)
	}
	if err := json.Unmarshal(rewritten.Draft.Config.ReviewerRouting, &rev); err != nil || rev.Model != "test/new-reviewer" {
		t.Fatalf("reviewer = %s (%v), want the replacement's reviewer", rewritten.Draft.Config.ReviewerRouting, err)
	}
}

func crewOverviewGet(t *testing.T, f *factoryDefaultsFixture, id string) contract.FactoryItemOverview {
	t.Helper()
	rec := doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+id+"/overview", nil, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("overview: status %d, body %s", rec.Code, rec.Body.String())
	}
	var ov contract.FactoryItemOverview
	decodeBody(t, rec, &ov)
	return ov
}

func TestOverviewCrewNamesEachKind(t *testing.T) {
	item := FactoryItem{State: "draft"}
	pools := []FactoryProviderPool{{
		Name:   "by-priority",
		Routes: []FactoryProviderPoolRoute{{Model: "alpha/model", Thinking: "high"}, {Model: "beta/model"}},
	}}
	conf := FactoryConfig{
		ImplementerPool:         "by-priority",
		ReviewerRouting:         json.RawMessage(`{"model":"test/model","thinking":"high"}`),
		FollowUpReviewerRouting: agentRouteJSON("claude", map[string]string{"model": "haiku"}),
	}
	crew := factoryOverviewCrew(item, conf, nil, pools)
	if crew == nil {
		t.Fatal("crew = nil, want a crew")
	}
	if crew.Implementer.Kind != contract.FactoryOverviewRolePool || crew.Implementer.Name != "by-priority" ||
		!reflect.DeepEqual(crew.Implementer.Routes, []string{"alpha/model", "beta/model"}) {
		t.Fatalf("implementer = %+v, want the pool with its routes in order", crew.Implementer)
	}
	if crew.Reviewer.Kind != contract.FactoryOverviewRoleModel || crew.Reviewer.Name != "test/model" || crew.Reviewer.Thinking != "high" {
		t.Fatalf("reviewer = %+v, want the model with its effort", crew.Reviewer)
	}
	if crew.FollowUpReviewer == nil {
		t.Fatal("follow-up reviewer = nil, want the agent named")
	}
	if crew.FollowUpReviewer.Kind != contract.FactoryOverviewRoleAgent || crew.FollowUpReviewer.Name != "claude" ||
		crew.FollowUpReviewer.Options["model"] != "haiku" {
		t.Fatalf("follow-up reviewer = %+v, want the agent with its options", crew.FollowUpReviewer)
	}
	none := factoryOverviewCrew(item, FactoryConfig{}, nil, nil)
	if none.Implementer.Kind != contract.FactoryOverviewRoleNone || none.Reviewer.Kind != contract.FactoryOverviewRoleNone {
		t.Fatalf("empty configuration = %+v, want no role", none)
	}
}

func TestOverviewCrewMarksTheProjectsOwn(t *testing.T) {
	item := FactoryItem{State: "draft"}
	defaults := FactoryConfig{
		ImplementerRouting: json.RawMessage(`{"model":"test/model","thinking":"high"}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
	}
	inherited := FactoryConfig{
		ImplementerRouting: json.RawMessage(`{"thinking":"high","model":"test/model"}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
	}
	crew := factoryOverviewCrew(item, inherited, &defaults, nil)
	if !crew.Implementer.ProjectDefault || !crew.Reviewer.ProjectDefault {
		t.Fatalf("crew = %+v, want both roles marked the project's own", crew)
	}
	if crew.Implementer.ChosenByPerson || crew.Reviewer.ChosenByPerson {
		t.Fatalf("crew = %+v, want neither role marked chosen by a person", crew)
	}
	changed := inherited
	changed.ImplementerRouting = json.RawMessage(`{"model":"test/other"}`)
	item.CrewChoice = &FactoryCrewChoice{Implementer: true}
	crew = factoryOverviewCrew(item, changed, &defaults, nil)
	if crew.Implementer.ProjectDefault || !crew.Implementer.ChosenByPerson {
		t.Fatalf("implementer = %+v, want changed and chosen by a person", crew.Implementer)
	}
	if !crew.Reviewer.ProjectDefault || crew.Reviewer.ChosenByPerson {
		t.Fatalf("reviewer = %+v, want the project's own still", crew.Reviewer)
	}
}

func TestOverviewCrewFollowUpOnlyWhenItDiffers(t *testing.T) {
	item := FactoryItem{State: "draft"}
	reviewer := json.RawMessage(`{"model":"test/reviewer"}`)
	same := json.RawMessage(`{"model":"test/reviewer"}`)
	other := json.RawMessage(`{"model":"test/follow-up"}`)
	crew := factoryOverviewCrew(item, FactoryConfig{ReviewerRouting: reviewer, FollowUpReviewerRouting: other}, nil, nil)
	if crew.FollowUpReviewer == nil || crew.FollowUpReviewer.Name != "test/follow-up" {
		t.Fatalf("follow-up = %+v, want the other route named", crew.FollowUpReviewer)
	}
	crew = factoryOverviewCrew(item, FactoryConfig{ReviewerRouting: reviewer, FollowUpReviewerRouting: same}, nil, nil)
	if crew.FollowUpReviewer != nil {
		t.Fatalf("follow-up = %+v, want none when it is the reviewer's own route", crew.FollowUpReviewer)
	}
	crew = factoryOverviewCrew(item, FactoryConfig{ReviewerPool: "pilot", ReviewerRouting: reviewer, FollowUpReviewerRouting: other}, nil, nil)
	if crew.FollowUpReviewer != nil {
		t.Fatalf("follow-up = %+v, want none beside a reviewer pool", crew.FollowUpReviewer)
	}
}

func TestOverviewCrewSaysWhatCannotRun(t *testing.T) {
	f, _ := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", func(req *FactoryCreate) {
		req.Config.ImplementerPool = "pilot"
		req.Config.ImplementerRouting = nil
	})
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{Lanes: 12}, ""); err != nil {
		t.Fatal(err)
	}
	ov := crewOverviewGet(t, f, item.ID)
	if ov.Crew == nil {
		t.Fatal("crew = nil, want a crew on a draft")
	}
	if ov.Crew.Problem == "" || ov.Crew.ProblemField != "config.implementerPool" {
		t.Fatalf("crew = %+v, want a problem naming config.implementerPool", ov.Crew)
	}
	if !ov.Crew.CanChange {
		t.Fatal("canChange = false on a draft")
	}
}

func TestOverviewCrewUnreadableModelsIsNoProblem(t *testing.T) {
	f, _ := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", nil)
	f.agent.refusals = map[string]*childError{"config/get": {Code: -32603, Message: "no configuration"}}
	ov := crewOverviewGet(t, f, item.ID)
	if ov.Crew == nil {
		t.Fatal("crew = nil, want a crew on a draft")
	}
	if ov.Crew.Problem != "" || ov.Crew.ProblemField != "" {
		t.Fatalf("crew = %+v, want no problem when the model list cannot be read", ov.Crew)
	}
}

func TestOverviewCrewAfterApproval(t *testing.T) {
	f, _ := agentPoolFixture(t, ProjectSettings{FactoryDefaults: crewTestDefaults()},
		true, []FactoryProviderPoolRoute{agentPoolAlpha}, nil)
	item := crewTestDraft(t, f, "create-1", nil)
	running, err := f.store.Update(item.ID, "make-running", item.Version, json.RawMessage(`{}`), func(i *FactoryItem) error {
		i.State = "queued"
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	before := len(f.agent.calls("config/get"))
	ov := crewOverviewGet(t, f, running.ID)
	if ov.Crew == nil {
		t.Fatal("crew = nil, want a crew on a running item")
	}
	if ov.Crew.CanChange {
		t.Fatal("canChange = true on a running item")
	}
	if after := len(f.agent.calls("config/get")); after != before {
		t.Fatalf("overview made %d model configuration reads, want none", after-before)
	}
}

func TestCrewMergeKeepsTheOtherRole(t *testing.T) {
	reviewer := &FactoryCrewPick{Pool: "reviews"}
	implementer := &FactoryCrewPick{Route: crewTestRouting()}
	followUp := &FactoryCrewPick{Route: json.RawMessage(`{"model":"test/follow-up"}`)}
	earlier := FactoryCrewCommand{Implementer: &FactoryCrewPick{Pool: "build"}, Reviewer: reviewer}
	merged := factoryCrewMerge(earlier, FactoryCrewCommand{Implementer: implementer, FollowUpReviewer: followUp})
	if merged.Implementer != implementer {
		t.Fatalf("implementer = %+v, want the later pick", merged.Implementer)
	}
	if merged.Reviewer != reviewer {
		t.Fatalf("reviewer = %+v, want the earlier pick kept", merged.Reviewer)
	}
	if merged.FollowUpReviewer != followUp {
		t.Fatalf("follow-up = %+v, want the later pick", merged.FollowUpReviewer)
	}
	if earlier.Implementer == implementer {
		t.Fatal("merging changed the earlier command")
	}
}

func TestCrewChoiceOfDefaultsIsNil(t *testing.T) {
	by := &contract.Actor{Kind: "person", Name: "alex"}
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	defaults := factoryCrewChoiceOf(FactoryCrewCommand{
		Implementer: &FactoryCrewPick{Default: true},
		Reviewer:    &FactoryCrewPick{Default: true},
	}, by, at)
	if defaults != nil {
		t.Fatalf("choice = %+v, want nil when both roles are the project's defaults", defaults)
	}
	chosen := factoryCrewChoiceOf(FactoryCrewCommand{
		Reviewer: &FactoryCrewPick{Pool: "reviews"},
	}, by, at)
	if chosen == nil || chosen.Implementer || !chosen.Reviewer || chosen.By != by || !chosen.At.Equal(at) {
		t.Fatalf("choice = %+v, want the reviewer chosen by the person", chosen)
	}
}

func TestSubmitKeepsTheCrewChoice(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	now := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	choice := &FactoryCrewChoice{
		Implementer: true,
		Reviewer:    true,
		By:          &contract.Actor{Kind: "person", Name: "alex"},
		At:          now,
	}
	plan := submittedPlan("alpha", "repo", nil, nil)
	plan.Create.CrewChoice = choice
	plan.Resolved = plan.Create
	sub := submissionOf(plan)
	sub.Principal = factoryPrincipal{ClientID: "client-1", ProjectID: "project-1", Action: "createDraft", RequestID: "req-1"}

	items, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if len(items) != 1 || items[0].CrewChoice == nil {
		t.Fatalf("items = %+v, want one item with its crew choice", items)
	}
	first := items[0]
	if !first.CrewChoice.Implementer || !first.CrewChoice.Reviewer || first.CrewChoice.By == nil || first.CrewChoice.By.Name != "alex" {
		t.Fatalf("crew choice = %+v, want both roles chosen by alex", first.CrewChoice)
	}
	if first.Draft.CrewChoice != nil {
		t.Fatalf("draft crew choice = %+v, want it kept off the draft", first.Draft.CrewChoice)
	}

	again, err := s.Submit(sub, now)
	if err != nil {
		t.Fatalf("repeat submit: %v", err)
	}
	if len(again) != 1 || again[0].ID != first.ID {
		t.Fatalf("repeat gave %+v, want item %s", again, first.ID)
	}
	if again[0].CrewChoice == nil || !again[0].CrewChoice.Reviewer {
		t.Fatalf("repeat crew choice = %+v, want the same choice", again[0].CrewChoice)
	}

	if err := s.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("reopen factory store: %v", err)
	}
	defer reopened.Close()
	got, err := reopened.Get(first.ID)
	if err != nil {
		t.Fatalf("get after reopen: %v", err)
	}
	if got.CrewChoice == nil || !got.CrewChoice.Implementer || !got.CrewChoice.Reviewer {
		t.Fatalf("reopened crew choice = %+v, want both roles chosen", got.CrewChoice)
	}
}
