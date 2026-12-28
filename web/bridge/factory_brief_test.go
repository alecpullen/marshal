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
