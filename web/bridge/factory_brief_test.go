package bridge

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func TestBriefNormalize(t *testing.T) {
	long := strings.Repeat("x", factoryBriefTextLimit+1)
	decision := func() FactoryBriefDecision {
		return FactoryBriefDecision{ID: "d1", Question: "Which?", Answer: "A"}
	}
	cases := []struct {
		name  string
		in    *FactoryBrief
		field string
		check func(t *testing.T, got *FactoryBrief)
	}{
		{name: "nil", in: nil},
		{name: "empty", in: &FactoryBrief{}},
		{name: "problem too long", in: &FactoryBrief{Problem: long}, field: "brief.problem"},
		{name: "notice too long", in: &FactoryBrief{Notice: long}, field: "brief.notice"},
		{name: "risk too long", in: &FactoryBrief{Risk: long}, field: "brief.risk"},
		{name: "changes too many", in: &FactoryBrief{Changes: make([]string, factoryBriefListLimit+1)}, field: "brief.changes"},
		{name: "left out too many", in: &FactoryBrief{LeftOut: make([]string, factoryBriefListLimit+1)}, field: "brief.leftOut"},
		{name: "changes entry too long", in: &FactoryBrief{Changes: []string{long}}, field: "brief.changes"},
		{name: "left out entry too long", in: &FactoryBrief{LeftOut: []string{long}}, field: "brief.leftOut"},
		{
			name:  "decisions too many",
			in:    &FactoryBrief{Decisions: make([]FactoryBriefDecision, factoryBriefDecisions+1)},
			field: "brief.decisions",
		},
		{
			name: "empty id",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{Question: "Which?", Answer: "A"},
			}},
			field: "brief.decisions[0].id",
		},
		{
			name: "id too long",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{ID: strings.Repeat("a", factoryBriefIDLimit+1), Question: "Which?", Answer: "A"},
			}},
			field: "brief.decisions[0].id",
		},
		{
			name: "id wrong characters",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{ID: "Bad_ID", Question: "Which?", Answer: "A"},
			}},
			field: "brief.decisions[0].id",
		},
		{
			name: "id used twice",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				decision(),
				{ID: "d1", Question: "Again?", Answer: "B"},
			}},
			field: "brief.decisions[1].id",
		},
		{
			name: "empty question",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{ID: "d1", Question: "  ", Answer: "A"},
			}},
			field: "brief.decisions[0].question",
		},
		{
			name: "question too long",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{ID: "d1", Question: long, Answer: "A"},
			}},
			field: "brief.decisions[0].question",
		},
		{
			name: "empty answer",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{ID: "d1", Question: "Which?", Answer: " "},
			}},
			field: "brief.decisions[0].answer",
		},
		{
			name: "answer too long",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{ID: "d1", Question: "Which?", Answer: long},
			}},
			field: "brief.decisions[0].answer",
		},
		{
			name: "why too long",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{ID: "d1", Question: "Which?", Answer: "A", Why: long},
			}},
			field: "brief.decisions[0].why",
		},
		{
			name: "options too many",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{ID: "d1", Question: "Which?", Answer: "A", Options: make([]string, factoryBriefOptions+1)},
			}},
			field: "brief.decisions[0].options",
		},
		{
			name: "option too long",
			in: &FactoryBrief{Decisions: []FactoryBriefDecision{
				{ID: "d1", Question: "Which?", Answer: "A", Options: []string{long}},
			}},
			field: "brief.decisions[0].options",
		},
		{
			name: "trimmed, empty entries dropped, answer dropped from options, source assumed",
			in: &FactoryBrief{
				Problem: "  p  ",
				Changes: []string{" c1 ", "", "c2"},
				Notice:  " n ",
				LeftOut: []string{"", " l "},
				Risk:    " r ",
				Decisions: []FactoryBriefDecision{{
					ID: " d1 ", Question: " q? ", Answer: " A ", Why: " w ",
					Options: []string{" B ", "", "A"},
					Source:  FactoryBriefAnswered,
					Change:  &FactoryBriefChange{Answer: "B", At: time.Now()},
				}},
			},
			check: func(t *testing.T, got *FactoryBrief) {
				want := &FactoryBrief{
					Problem: "p", Changes: []string{"c1", "c2"}, Notice: "n",
					LeftOut: []string{"l"}, Risk: "r",
					Decisions: []FactoryBriefDecision{{
						ID: "d1", Question: "q?", Answer: "A", Why: "w",
						Options: []string{"B"}, Source: FactoryBriefAssumed,
					}},
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("got %+v, want %+v", got, want)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := factoryNormalizeBrief(tc.in)
			if tc.field != "" {
				refusal, ok := factoryRefusalOf(err)
				if !ok || refusal.Field != tc.field {
					t.Fatalf("err = %v, want refusal on %s", err, tc.field)
				}
				if !errors.Is(err, errFactoryInput) {
					t.Fatalf("err = %v, want errFactoryInput", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.check != nil {
				tc.check(t, got)
				return
			}
			if tc.in == nil || len(tc.in.Changes)+len(tc.in.LeftOut)+len(tc.in.Decisions) == 0 &&
				strings.TrimSpace(tc.in.Problem)+strings.TrimSpace(tc.in.Notice)+strings.TrimSpace(tc.in.Risk) == "" {
				if got != nil {
					t.Fatalf("got %+v, want nil", got)
				}
			}
		})
	}
}

func briefTestPrincipal(id string) factoryPrincipal {
	return factoryPrincipal{
		Actor:    contract.Actor{Kind: contract.ActorPerson, Name: "sam"},
		ClientID: "client-1", ProjectID: "project-1", Action: factoryCapabilityEditDraft, RequestID: id,
	}
}

func TestBriefRewriteCarriesThePersonsDecision(t *testing.T) {
	prev := &FactoryBrief{Decisions: []FactoryBriefDecision{{
		ID: "d1", Question: "Which?", Answer: "A", Source: FactoryBriefAssumed,
		Change: &FactoryBriefChange{Answer: "B", At: time.Now()},
	}}}
	next := &FactoryBrief{Problem: "p", Decisions: []FactoryBriefDecision{{
		ID: "d1", Question: "Which?", Answer: " B ", Source: FactoryBriefAssumed,
	}}}
	got, err := factoryBriefCarried(prev, next)
	if err != nil {
		t.Fatalf("carried: %v", err)
	}
	if got.Decisions[0].Source != FactoryBriefAnswered || got.Decisions[0].Change != nil || got.Decisions[0].Answer != " B " {
		t.Fatalf("decision = %+v, want answered B without a change", got.Decisions[0])
	}
	if len(factoryBriefPending(got)) != 0 {
		t.Fatal("carried brief still has a pending change")
	}
	// The store keeps the rewritten answer and clears the waiting change.
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req := factoryReq()
	item, err := s.Create(req, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	// Seed the waiting change the way a person's change leaves it.
	item, err = s.Update(item.ID, "seed", item.Version, json.RawMessage(`{"kind":"seed"}`), func(i *FactoryItem) error {
		i.Draft.Brief = factoryCloneBrief(prev)
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	rewrite := item.Draft
	rewrite.RequestID = "rewrite-1"
	rewrite.Brief = next
	updated, err := s.ReplaceDraft(item.ID, "rewrite-1", item.Version, rewrite, rewrite, nil, briefTestPrincipal("rewrite-1"), time.Now().UTC())
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if updated.Draft.Brief == nil || updated.Draft.Brief.Decisions[0].Source != FactoryBriefAnswered ||
		updated.Draft.Brief.Decisions[0].Change != nil || updated.Draft.Brief.Decisions[0].Answer != "B" {
		t.Fatalf("stored brief = %+v", updated.Draft.Brief)
	}
}

func TestBriefRewriteRefused(t *testing.T) {
	nextDropped := &FactoryBrief{Decisions: []FactoryBriefDecision{{ID: "d2", Question: "Other?", Answer: "X"}}}
	nextOldAnswer := &FactoryBrief{Decisions: []FactoryBriefDecision{{ID: "d1", Question: "Which?", Answer: "A"}}}
	changed := &FactoryBrief{Decisions: []FactoryBriefDecision{{
		ID: "d1", Question: "Which?", Answer: "A", Source: FactoryBriefAssumed,
		Change: &FactoryBriefChange{Answer: "B", At: time.Now()},
	}}}
	for _, tc := range []struct {
		name string
		prev *FactoryBrief
		next *FactoryBrief
	}{
		{"dropped", changed, nextDropped},
		{"old answer", changed, nextOldAnswer},
		{"no brief while a change waits", changed, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := factoryBriefCarried(tc.prev, tc.next)
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("err = %v, want ErrFactoryConflict", err)
			}
			if !strings.Contains(err.Error(), `the person decided "Which?": B.`) {
				t.Fatalf("err = %v, want the refusal naming the decision", err)
			}
		})
	}

	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item, err := s.Create(factoryReq(), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	item, err = s.Update(item.ID, "seed", item.Version, json.RawMessage(`{"kind":"seed"}`), func(i *FactoryItem) error {
		i.Draft.Brief = factoryCloneBrief(changed)
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	before := factoryCloneBrief(item.Draft.Brief)
	rewrite := item.Draft
	rewrite.RequestID = "rewrite-old"
	rewrite.Plan = "a different plan"
	rewrite.Brief = nextOldAnswer
	_, err = s.ReplaceDraft(item.ID, "rewrite-old", item.Version, rewrite, rewrite, nil, briefTestPrincipal("rewrite-old"), time.Now().UTC())
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("replace err = %v, want ErrFactoryConflict", err)
	}
	stored, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Version != item.Version || !reflect.DeepEqual(stored.Draft.Brief, before) || stored.Draft.Plan != item.Draft.Plan {
		t.Fatalf("refused rewrite changed the draft: %+v", stored.Draft)
	}
}

func TestBriefLeftOutIsKept(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req := factoryReq()
	req.Brief = &FactoryBrief{Problem: "p", Decisions: []FactoryBriefDecision{{ID: "d1", Question: "Which?", Answer: "A"}}}
	item, err := s.Create(req, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	rewrite := item.Draft
	rewrite.RequestID = "rewrite-1"
	rewrite.Plan = "new plan"
	rewrite.Brief = nil
	updated, err := s.ReplaceDraft(item.ID, "rewrite-1", item.Version, rewrite, rewrite, nil, briefTestPrincipal("rewrite-1"), time.Now().UTC())
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if updated.Draft.Brief == nil || updated.Draft.Brief.Problem != "p" || len(updated.Draft.Brief.Decisions) != 1 {
		t.Fatalf("brief = %+v, want the stored brief kept", updated.Draft.Brief)
	}
}

func TestBriefIsNotInTheSummary(t *testing.T) {
	item := FactoryItem{Draft: FactoryCreate{Brief: &FactoryBrief{Problem: "p"}}}
	summary := factorySummarize(item)
	if summary.Draft.Brief != nil {
		t.Fatalf("summary draft brief = %+v, want nil", summary.Draft.Brief)
	}
}

func briefDraftWithThread(t *testing.T, fx *threadAccessFixture, threadID, requestID string, brief *FactoryBrief) FactoryItem {
	t.Helper()
	req := fx.handoff(requestID, fx.root)
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = crewTestRouting()
	req.Config.ReviewerRouting = crewTestRouting()
	req.Brief = brief
	item := fx.created(t, req)
	if threadID == "" {
		return item
	}
	updated, err := fx.store.Update(item.ID, "own-"+requestID, item.Version, json.RawMessage(`{"kind":"seed"}`), func(i *FactoryItem) error {
		if len(i.History) > 0 {
			if i.History[0].Provenance == nil {
				i.History[0].Provenance = &FactoryProvenance{}
			}
			i.History[0].Provenance.ThreadID = threadID
		}
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatalf("own item: %v", err)
	}
	return updated
}

func briefDecisionChange(api *factoryAPI, item FactoryItem, requestID, id, answer string) (FactoryItem, error) {
	return api.Command(actorCtx("sam"), item.ID, FactoryCommand{
		RequestID: requestID, Kind: "change_decision", ExpectedVersion: item.Version,
		DecisionChange: &FactoryDecisionChange{ID: id, Answer: answer},
	})
}

func briefTestDecision() *FactoryBrief {
	return &FactoryBrief{
		Problem: "Too cramped",
		Decisions: []FactoryBriefDecision{{
			ID: "layout", Question: "How should it look?", Answer: "Compact",
		}},
	}
}

// TestBriefDryRunCarriesThePersonsDecision pins that a dry run of a
// replacement settles the carried decisions the way the store does: a rewrite
// that follows a person's change is answered as answered, and one that drops
// or contradicts the decision, or omits the brief while it waits, is refused
// with the same conflict the real call would answer.
func TestBriefDryRunCarriesThePersonsDecision(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	item := briefDraftWithThread(t, fx, rec.ID, "create-1", briefTestDecision())
	api := fx.api.(*factoryAPI)
	changed, err := briefDecisionChange(api, item, "change-1", "layout", "Roomier")
	if err != nil {
		t.Fatalf("change_decision: %v", err)
	}
	req := changed.Draft
	req.RequestID = "rewrite-1"
	req.Plan = "a roomier plan"
	req.Brief = &FactoryBrief{
		Problem: "Too cramped",
		Decisions: []FactoryBriefDecision{{
			ID: "layout", Question: "How should it look?", Answer: "Roomier",
		}},
	}
	replace := &factoryDryRunReplace{ItemID: changed.ID, ExpectedVersion: changed.Version}
	res, err := api.DryRunDraft(req, "rewrite-dry", replace, nil)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("dry run answered %d items, want 1", len(res.Items))
	}
	brief := res.Items[0].Brief
	if brief == nil || len(brief.Decisions) != 1 {
		t.Fatalf("dry run brief = %+v", brief)
	}
	if d := brief.Decisions[0]; d.Source != FactoryBriefAnswered || d.Change != nil || d.Answer != "Roomier" {
		t.Fatalf("dry run decision = %+v, want answered Roomier without a change", d)
	}

	old := req
	old.RequestID = "rewrite-old"
	old.Brief = &FactoryBrief{
		Problem: "Too cramped",
		Decisions: []FactoryBriefDecision{{
			ID: "layout", Question: "How should it look?", Answer: "Compact",
		}},
	}
	if _, err := api.DryRunDraft(old, "rewrite-old-dry", replace, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("old answer dry run err = %v, want ErrFactoryConflict", err)
	}
	none := req
	none.RequestID = "rewrite-none"
	none.Brief = nil
	if _, err := api.DryRunDraft(none, "rewrite-none-dry", replace, nil); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("omitted brief dry run err = %v, want ErrFactoryConflict", err)
	}
}

// TestBriefDryRunKeepsThePersonsCrewAndHold pins that a dry run of a
// replacement settles the crew choice a person made and checks the hold, the
// way the store does: the answer names the crew the store would keep, and a
// caller the store would refuse is refused by the dry run too.
func TestBriefDryRunKeepsThePersonsCrewAndHold(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	item := briefDraftWithThread(t, fx, rec.ID, "create-1", briefTestDecision())
	owner := contract.Actor{Kind: contract.ActorPerson, Name: "alex"}
	held, err := fx.store.Update(item.ID, "own-crew", item.Version, json.RawMessage(`{"kind":"seed"}`), func(i *FactoryItem) error {
		i.CrewChoice = &FactoryCrewChoice{Reviewer: true}
		i.Draft.Config.ReviewerRouting = json.RawMessage(`{"model":"test/persons-reviewer"}`)
		i.Hold = &FactoryItemHold{
			ID: "hold-1", Owner: owner, Reason: "by hand",
			Since: time.Now().UTC(), State: contract.FactoryHoldInForce,
		}
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatalf("seed crew and hold: %v", err)
	}
	req := held.Draft
	req.RequestID = "rewrite-1"
	req.Plan = "a new plan"
	req.Brief = nil
	req.Config.ReviewerRouting = json.RawMessage(`{"model":"test/agents-reviewer"}`)
	replace := &factoryDryRunReplace{ItemID: held.ID, ExpectedVersion: held.Version}
	api := fx.api.(*factoryAPI)

	// Another caller cannot edit a held draft, and the dry run refuses too.
	sam := briefTestPrincipal("rewrite-dry")
	sam.Actor = contract.Actor{Kind: contract.ActorPerson, Name: "sam"}
	if _, err := api.DryRunDraft(req, "rewrite-dry", replace, &sam); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("held dry run as another caller err = %v, want ErrFactoryConflict", err)
	}
	// The owner's dry run answers the crew the person chose, not the agent's.
	byOwner := briefTestPrincipal("rewrite-dry")
	byOwner.Actor = owner
	res, err := api.DryRunDraft(req, "rewrite-dry", replace, &byOwner)
	if err != nil {
		t.Fatalf("owner dry run: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("dry run answered %d items, want 1", len(res.Items))
	}
	if got := string(res.Items[0].Config.ReviewerRouting); got != `{"model":"test/persons-reviewer"}` {
		t.Fatalf("dry run reviewer routing = %s, want the person's choice", got)
	}
}

func TestBriefKeepsOlderIdentities(t *testing.T) {
	req := FactoryCreate{
		RequestID: "create", Title: "title", Plan: "plan", Spec: "spec",
		Config: FactoryConfig{RepoID: "repo", Native: true},
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "brief") {
		t.Fatalf("a create without a brief wrote one: %s", raw)
	}
	canonical, err := factoryCanonicalUpTo(raw, factoryCreateBodyLimit)
	if err != nil {
		t.Fatal(err)
	}
	got := factoryDigest(append([]byte("create:"), canonical...))
	const want = "954b1086ac784b3604cfd3a610adf006a69ab2a78084206b65e726aca1c0eb26"
	if got != want {
		t.Fatalf("request digest = %s, want %s", got, want)
	}
}

func TestDecisionChangeStopsApproval(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	item := briefDraftWithThread(t, fx, rec.ID, "create-1", briefTestDecision())
	api := fx.api.(*factoryAPI)
	changed, err := briefDecisionChange(api, item, "change-1", "layout", "Roomier")
	if err != nil {
		t.Fatalf("change_decision: %v", err)
	}
	d := changed.Draft.Brief.Decisions[0]
	if d.Change == nil || d.Change.Answer != "Roomier" {
		t.Fatalf("decision change = %+v", d.Change)
	}
	if d.Source != FactoryBriefAssumed {
		t.Fatalf("source = %q, want assumed until the plan follows", d.Source)
	}
	_, err = approveAs(t, fx.factoryDefaultsFixture, changed, "sam@example.com", "approve-1")
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("approve err = %v, want ErrFactoryConflict", err)
	}
	if !strings.Contains(err.Error(), `the plan does not follow your answer to "How should it look?" yet`) {
		t.Fatalf("approve err = %v, want it to name the decision", err)
	}
}

func TestDecisionChangeThenRewriteApproves(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	item := briefDraftWithThread(t, fx, rec.ID, "create-1", briefTestDecision())
	api := fx.api.(*factoryAPI)
	changed, err := briefDecisionChange(api, item, "change-1", "layout", "Roomier")
	if err != nil {
		t.Fatalf("change_decision: %v", err)
	}
	rewrite := changed.Draft
	rewrite.RequestID = "rewrite-1"
	rewrite.Plan = "a roomier plan"
	rewrite.Brief = &FactoryBrief{
		Problem: "Too cramped",
		Decisions: []FactoryBriefDecision{{
			ID: "layout", Question: "How should it look?", Answer: "Roomier",
		}},
	}
	rewritten, err := fx.store.ReplaceDraft(changed.ID, "rewrite-1", changed.Version, rewrite, rewrite, nil, briefTestPrincipal("rewrite-1"), time.Now().UTC())
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	d := rewritten.Draft.Brief.Decisions[0]
	if d.Source != FactoryBriefAnswered || d.Change != nil || d.Answer != "Roomier" {
		t.Fatalf("decision = %+v, want answered Roomier without a change", d)
	}
	if _, err := approveAs(t, fx.factoryDefaultsFixture, rewritten, "sam@example.com", "approve-1"); err != nil {
		t.Fatalf("approve after rewrite: %v", err)
	}
}

func TestDecisionChangeBackToTheAnswer(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	item := briefDraftWithThread(t, fx, rec.ID, "create-1", briefTestDecision())
	api := fx.api.(*factoryAPI)
	changed, err := briefDecisionChange(api, item, "change-1", "layout", "Roomier")
	if err != nil {
		t.Fatalf("change_decision: %v", err)
	}
	back, err := briefDecisionChange(api, changed, "change-2", "layout", "Compact")
	if err != nil {
		t.Fatalf("change back: %v", err)
	}
	if back.Draft.Brief.Decisions[0].Change != nil {
		t.Fatalf("change = %+v, want it removed", back.Draft.Brief.Decisions[0].Change)
	}
	// Changing to the answer it already has is a no-op, not a second history entry.
	before := len(back.History)
	again, err := briefDecisionChange(api, back, "change-3", "layout", "Compact")
	if err != nil {
		t.Fatalf("no-op change: %v", err)
	}
	if len(again.History) != before {
		t.Fatalf("a no-op change wrote history: %d -> %d", before, len(again.History))
	}
	if again.Draft.Brief.Decisions[0].Change != nil {
		t.Fatal("a no-op change left a pending change behind")
	}
	if _, err := approveAs(t, fx.factoryDefaultsFixture, again, "sam@example.com", "approve-1"); err != nil {
		t.Fatalf("approve after returning to the answer: %v", err)
	}
}

func TestDecisionChangeRefusals(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	api := fx.api.(*factoryAPI)

	t.Run("an agent", func(t *testing.T) {
		item := briefDraftWithThread(t, fx, rec.ID, "agent-create", briefTestDecision())
		p := factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}, ClientID: "client-1", Action: factoryCapabilityEditDraft}
		err := factoryApplyDecisionChange(&item, FactoryCommand{Kind: "change_decision", DecisionChange: &FactoryDecisionChange{ID: "layout", Answer: "Roomier"}}, &p, time.Now().UTC())
		if !errors.Is(err, errFactoryDenied) {
			t.Fatalf("err = %v, want errFactoryDenied", err)
		}
	})
	t.Run("a thread", func(t *testing.T) {
		item := briefDraftWithThread(t, fx, rec.ID, "thread-create", briefTestDecision())
		p := factoryPrincipal{ClientID: "thread:" + rec.ID, ThreadID: rec.ID, Action: factoryCapabilityAnswerQuestion}
		err := factoryThreadCommandAdmits(item, FactoryCommand{Kind: "change_decision"}, &p)
		if !errors.Is(err, errFactoryDenied) {
			t.Fatalf("err = %v, want errFactoryDenied", err)
		}
	})
	t.Run("a queued item", func(t *testing.T) {
		item := briefDraftWithThread(t, fx, rec.ID, "queued-create", briefTestDecision())
		item.State = "queued"
		p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
		err := factoryApplyDecisionChange(&item, FactoryCommand{Kind: "change_decision", DecisionChange: &FactoryDecisionChange{ID: "layout", Answer: "Roomier"}}, p, time.Now().UTC())
		if !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("err = %v, want ErrFactoryConflict", err)
		}
	})
	t.Run("an unknown id", func(t *testing.T) {
		item := briefDraftWithThread(t, fx, rec.ID, "unknown-create", briefTestDecision())
		p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
		err := factoryApplyDecisionChange(&item, FactoryCommand{Kind: "change_decision", DecisionChange: &FactoryDecisionChange{ID: "nope", Answer: "Roomier"}}, p, time.Now().UTC())
		if !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("err = %v, want ErrFactoryConflict", err)
		}
	})
	t.Run("a draft without a thread", func(t *testing.T) {
		item := briefDraftWithThread(t, fx, "", "no-thread-create", briefTestDecision())
		_, err := briefDecisionChange(api, item, "no-thread-change", "layout", "Roomier")
		if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "this draft has no open thread to update its plan") {
			t.Fatalf("err = %v, want the no-open-thread refusal", err)
		}
	})
	t.Run("a closed thread", func(t *testing.T) {
		closed := fx.newThread(fx.projectID)
		if _, err := fx.threads().store.Update(closed.ID, func(r *threadRecord) bool {
			r.Closed = true
			return true
		}); err != nil {
			t.Fatal(err)
		}
		item := briefDraftWithThread(t, fx, closed.ID, "closed-create", briefTestDecision())
		_, err := briefDecisionChange(api, item, "closed-change", "layout", "Roomier")
		if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "this draft has no open thread to update its plan") {
			t.Fatalf("err = %v, want the no-open-thread refusal", err)
		}
	})
}

func TestOverviewSaysWhetherDecisionsCanChange(t *testing.T) {
	fx := newThreadAccessFixture(t)
	rec := fx.newThread(fx.projectID)
	withDecisions := briefDraftWithThread(t, fx, rec.ID, "ov-create-1", briefTestDecision())
	withoutDecisions := briefDraftWithThread(t, fx, rec.ID, "ov-create-2", &FactoryBrief{Problem: "no decisions here"})
	if got := crewOverviewGet(t, fx.factoryDefaultsFixture, withDecisions.ID); !got.DecisionsChange {
		t.Fatal("overview says the decisions cannot change for an open thread's draft")
	}
	if got := crewOverviewGet(t, fx.factoryDefaultsFixture, withoutDecisions.ID); got.DecisionsChange {
		t.Fatal("overview says decisions can change on a brief with none")
	}
	if _, err := fx.threads().store.Update(rec.ID, func(r *threadRecord) bool {
		r.Closed = true
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if got := crewOverviewGet(t, fx.factoryDefaultsFixture, withDecisions.ID); got.DecisionsChange {
		t.Fatal("overview says decisions can change for a closed thread")
	}
}
