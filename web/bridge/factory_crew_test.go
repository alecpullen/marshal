package bridge

import (
	"context"
	"encoding/json"
	"errors"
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
