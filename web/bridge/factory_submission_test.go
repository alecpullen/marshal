package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// submissionPlan is one plan of a test submission: a key, and the edges written
// against the call's other plans.
func submissionPlan(key string, needs, notAlongside []string) factorySubmissionPlan {
	return factorySubmissionPlan{
		Key:          key,
		Create:       FactoryCreate{RequestID: "req-" + key, Title: "plan " + key},
		Needs:        needs,
		NotAlongside: notAlongside,
	}
}

// submissionOf is a well-formed submission around the plans given, so a test
// varies only what it is about.
func submissionOf(plans ...factorySubmissionPlan) factorySubmission {
	return factorySubmission{
		ID:        "sub-1",
		RequestID: "req-1",
		Title:     "One feature in three plans",
		Plans:     plans,
	}
}

// submissionStore opens a store for one test and closes it when the test ends.
func submissionStore(t *testing.T) *FactoryStore {
	t.Helper()
	s, e := OpenFactoryStore(t.TempDir())
	if e != nil {
		t.Fatalf("open factory store: %v", e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// submittedPlan is one plan a store test can write: a create with a repository,
// a plan body and the edges the call writes against other plans. The store
// gives each plan its journal request id, so the create names none.
func submittedPlan(key, repoID string, needs, notAlongside []string) factorySubmissionPlan {
	create := FactoryCreate{
		Title:  "plan " + key,
		Plan:   "plan body for " + key + "\n",
		Spec:   "spec for " + key,
		Config: FactoryConfig{RepoID: repoID, Native: true, NoRequiredCIAcknowledged: true},
	}
	// A create's edges are the call's own: keys, still unresolved, which is
	// what the replay identity hashes and what the store resolves at write time.
	create.Needs, create.NotAlongside = needs, notAlongside
	return factorySubmissionPlan{Key: key, Create: create, Resolved: create, Needs: needs, NotAlongside: notAlongside}
}

// TestFactorySubmitWritesAllInOrder proves one call writes every plan of the
// call, in the order the call gave them: each draft carries its place and the
// call's size, its edges name the items the keys resolved to, and the journal's
// records hold them in list order.
func TestFactorySubmitWritesAllInOrder(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", []string{"key:alpha"}, nil),
		submittedPlan("gamma", "repo", []string{"key:beta"}, []string{"key:alpha"}),
	)
	sub.Principal = factoryPrincipal{ClientID: "client-1", ProjectID: "project-1", Action: "createDraft", RequestID: "req-1"}

	// The journal's records, in the order they are written, so "in order" is
	// read from what the store actually appended rather than from the answer.
	var appended []string
	write := s.write
	s.write = func(b []byte) (int, error) {
		var rec factoryRecord
		var p factoryPayload
		if e := json.Unmarshal(b, &rec); e != nil {
			t.Fatalf("the store appended a record that does not decode: %v", e)
		}
		if e := json.Unmarshal(rec.Payload, &p); e != nil {
			t.Fatalf("the store appended a payload that does not decode: %v", e)
		}
		appended = append(appended, p.ItemID)
		return write(b)
	}

	items, e := s.Submit(sub, now)
	if e != nil {
		t.Fatalf("submit: %v", e)
	}
	if len(items) != len(sub.Plans) {
		t.Fatalf("the call answered %d items for %d plans", len(items), len(sub.Plans))
	}
	if len(appended) != len(sub.Plans) {
		t.Fatalf("the call appended %d records for %d plans", len(appended), len(sub.Plans))
	}
	for at, item := range items {
		if appended[at] != item.ID {
			t.Fatalf("record %d holds item %s, and the call's plan %d answered %s", at+1, appended[at], at+1, item.ID)
		}
		if item.State != "draft" || item.Version != 1 {
			t.Fatalf("plan %q was written as %s version %d, not a draft", sub.Plans[at].Key, item.State, item.Version)
		}
		if item.Title != sub.Plans[at].Create.Title || item.Draft.Plan != sub.Plans[at].Create.Plan {
			t.Fatalf("plan %q was written as %q, not the content the call sent", sub.Plans[at].Key, item.Title)
		}
		if item.RepoID != "repo" || item.HostID != "local" {
			t.Fatalf("plan %q was written for %q on %q", sub.Plans[at].Key, item.RepoID, item.HostID)
		}
		if item.Branch != "marshal/factory/"+item.ID {
			t.Fatalf("plan %q has branch %q", sub.Plans[at].Key, item.Branch)
		}
		if !item.CreatedAt.Equal(now) || !item.UpdatedAt.Equal(now) {
			t.Fatalf("plan %q was written at %v, not %v", sub.Plans[at].Key, item.CreatedAt, now)
		}
		// Every draft says which submission it belongs to and where it sits.
		want := contract.FactorySubmissionRef{ID: sub.ID, Title: sub.Title, Position: at + 1, Size: len(sub.Plans)}
		if item.Submission == nil || *item.Submission != want {
			t.Fatalf("plan %q carries submission %+v, not %+v", sub.Plans[at].Key, item.Submission, want)
		}
		// Its provenance rides the same record, as a single create's does.
		if len(item.History) != 1 || item.History[0].Kind != "create" {
			t.Fatalf("plan %q was written with history %+v", sub.Plans[at].Key, item.History)
		}
		if p := item.History[0].Provenance; p == nil || p.ClientID != "client-1" || p.Action != "createDraft" {
			t.Fatalf("plan %q was written with provenance %+v", sub.Plans[at].Key, p)
		}
		// The journal names each plan by its own request, so a repeat finds it.
		written, ok := s.ItemForRequest("req-1:" + sub.Plans[at].Key)
		if !ok || written.ID != item.ID {
			t.Fatalf("plan %q was not journalled under its own request", sub.Plans[at].Key)
		}
	}

	// The keys resolved to the item ids of the plans before them, on the draft
	// the scheduler reads and on the item's own edges alike.
	if len(items[0].Needs) != 0 || len(items[0].NotAlongside) != 0 {
		t.Fatalf("the first plan was written with edges %v/%v", items[0].Needs, items[0].NotAlongside)
	}
	for _, edge := range []struct {
		name string
		got  []string
		want []string
	}{
		{"the second plan's need", items[1].Needs, []string{items[0].ID}},
		{"the second plan's draft need", items[1].Draft.Needs, []string{items[0].ID}},
		{"the third plan's need", items[2].Needs, []string{items[1].ID}},
		{"the third plan's not-alongside", items[2].NotAlongside, []string{items[0].ID}},
		{"the third plan's draft not-alongside", items[2].Draft.NotAlongside, []string{items[0].ID}},
	} {
		if !factorySameEdges(edge.got, edge.want) {
			t.Fatalf("%s is %v, not %v", edge.name, edge.got, edge.want)
		}
	}
	for _, item := range items {
		for _, edge := range append(append([]string(nil), item.Needs...), item.NotAlongside...) {
			if strings.HasPrefix(edge, factorySubmissionKeyPrefix) {
				t.Fatalf("item %s kept the key %q as an edge", item.ID, edge)
			}
		}
	}
	if all := s.List(); len(all) != len(sub.Plans) {
		t.Fatalf("the call left %d drafts", len(all))
	}
}

// TestFactorySubmitWritesNothingWhenOnePlanIsRefused proves the whole call is
// checked before the first append: a need on an item in another repository, at
// position 3, leaves the journal exactly as it was.
func TestFactorySubmitWritesNothingWhenOnePlanIsRefused(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	other, e := s.Create(FactoryCreate{RequestID: "other-1", Title: "another repository's work", Plan: "plan\n", Spec: "spec", Config: FactoryConfig{RepoID: "other-repo", Native: true, NoRequiredCIAcknowledged: true}}, now)
	if e != nil {
		t.Fatalf("create the other repository's item: %v", e)
	}

	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", []string{"key:alpha"}, nil),
		submittedPlan("gamma", "repo", []string{other.ID}, nil),
		submittedPlan("delta", "repo", nil, nil),
	)
	_, e = s.Submit(sub, now)
	if !errors.Is(e, ErrFactoryConflict) {
		t.Fatalf("a need on another repository's item was accepted: %v", e)
	}
	if !strings.Contains(e.Error(), other.ID) || !strings.Contains(e.Error(), "other-repo") {
		t.Fatalf("the refusal does not name the item and its repository: %v", e)
	}
	if all := s.List(); len(all) != 1 || all[0].ID != other.ID {
		t.Fatalf("a refused submission wrote %d items", len(all))
	}
	for _, plan := range sub.Plans {
		if _, ok := s.ItemForRequest("req-1:" + plan.Key); ok {
			t.Fatalf("plan %q was written by a refused submission", plan.Key)
		}
	}
}

// TestFactorySubmitReplaysAnInterruptedSubmission proves a repeat finishes a
// submission an interrupted append left half written: the drafts the first
// attempt made are taken as written — the same ids, not rewritten — and the
// plans after them are written, so the journal holds one draft per plan.
func TestFactorySubmitReplaysAnInterruptedSubmission(t *testing.T) {
	dir := t.TempDir()
	s, e := OpenFactoryStore(dir)
	if e != nil {
		t.Fatalf("open factory store: %v", e)
	}
	now := time.Now().UTC()
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", []string{"key:alpha"}, nil),
		submittedPlan("gamma", "repo", []string{"key:beta"}, nil),
		submittedPlan("delta", "repo", []string{"key:gamma"}, nil),
		submittedPlan("epsilon", "repo", nil, []string{"key:alpha"}),
	)

	// The journal's writer fails the third append, which is the prefix a crash
	// between two records of one call leaves.
	appends := 0
	write := s.write
	s.write = func(b []byte) (int, error) {
		appends++
		if appends >= 3 {
			return 0, os.ErrPermission
		}
		return write(b)
	}
	if _, e := s.Submit(sub, now); !errors.Is(e, ErrFactoryUnavailable) {
		t.Fatalf("an interrupted submission answered %v", e)
	}
	if all := s.List(); len(all) != 2 {
		t.Fatalf("the interrupted attempt left %d drafts, not 2", len(all))
	}
	first, ok := s.ItemForRequest("req-1:alpha")
	if !ok {
		t.Fatalf("the first plan was not journalled")
	}
	second, ok := s.ItemForRequest("req-1:beta")
	if !ok {
		t.Fatalf("the second plan was not journalled")
	}
	s.Close()

	// The same call again, on the journal the crash left.
	if s, e = OpenFactoryStore(dir); e != nil {
		t.Fatalf("reopen factory store: %v", e)
	}
	defer s.Close()
	items, e := s.Submit(sub, now.Add(time.Minute))
	if e != nil {
		t.Fatalf("a repeat of an interrupted submission was refused: %v", e)
	}
	if len(items) != len(sub.Plans) {
		t.Fatalf("the repeat answered %d items for %d plans", len(items), len(sub.Plans))
	}
	if items[0].ID != first.ID || items[1].ID != second.ID {
		t.Fatalf("the repeat rewrote the drafts the first attempt made: %s/%s, not %s/%s", items[0].ID, items[1].ID, first.ID, second.ID)
	}
	if !items[0].CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("the repeat rewrote the first draft's record")
	}
	// The plans the first attempt wrote are one per key, and the plans after
	// them were written by the repeat with the positions the list gives.
	seen := make(map[string]bool, len(sub.Plans))
	for at, plan := range sub.Plans {
		written, ok := s.ItemForRequest("req-1:" + plan.Key)
		if !ok {
			t.Fatalf("plan %q names no draft", plan.Key)
		}
		if seen[written.ID] {
			t.Fatalf("plan %q shares the item %s with another plan", plan.Key, written.ID)
		}
		seen[written.ID] = true
		if written.ID != items[at].ID {
			t.Fatalf("plan %q is %s in the journal and %s in the answer", plan.Key, written.ID, items[at].ID)
		}
		want := contract.FactorySubmissionRef{ID: sub.ID, Title: sub.Title, Position: at + 1, Size: len(sub.Plans)}
		if items[at].Submission == nil || *items[at].Submission != want {
			t.Fatalf("plan %q carries submission %+v, not %+v", plan.Key, items[at].Submission, want)
		}
	}
	if all := s.List(); len(all) != len(sub.Plans) {
		t.Fatalf("the repeat left %d drafts for %d plans", len(all), len(sub.Plans))
	}
	// A need that names an earlier plan resolves to the item the first attempt
	// wrote, not to one the repeat made.
	if !factorySameEdges(items[2].Needs, []string{second.ID}) {
		t.Fatalf("the third plan needs %v, not %s", items[2].Needs, second.ID)
	}
	if !factorySameEdges(items[4].NotAlongside, []string{first.ID}) {
		t.Fatalf("the fifth plan is not-alongside %v, not %s", items[4].NotAlongside, first.ID)
	}
}

// TestFactorySubmitRefusesChangedContentOnRepeat proves a repeat is the same
// call: one whose plan content moved names the request the journal already
// holds with other bytes, so the whole call is refused rather than written
// twice or silently swallowed.
func TestFactorySubmitRefusesChangedContentOnRepeat(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", []string{"key:alpha"}, nil),
	)
	first, e := s.Submit(sub, now)
	if e != nil {
		t.Fatalf("submit: %v", e)
	}

	changed := sub
	changed.Plans = append([]factorySubmissionPlan(nil), sub.Plans...)
	changed.Plans[1].Create.Plan = "plan body for beta, rewritten\n"
	if _, e := s.Submit(changed, now); !errors.Is(e, ErrFactoryConflict) {
		t.Fatalf("a repeat with changed content answered %v", e)
	}
	if all := s.List(); len(all) != len(sub.Plans) {
		t.Fatalf("a refused repeat left %d drafts for %d plans", len(all), len(sub.Plans))
	}
	stored, e := s.Get(first[1].ID)
	if e != nil {
		t.Fatalf("read the second plan: %v", e)
	}
	if stored.Draft.Plan != sub.Plans[1].Create.Plan {
		t.Fatalf("a refused repeat rewrote the draft: %q", stored.Draft.Plan)
	}
	if written, ok := s.ItemForRequest("req-1:beta"); !ok || written.ID != first[1].ID {
		t.Fatalf("a refused repeat moved the second plan's item")
	}
}

// TestFactorySubmitEdgesNameExistingItems proves a plan's edge may name an item
// the journal already holds by its id, and that an id it does not hold refuses
// the call before any of its plans are written.
func TestFactorySubmitEdgesNameExistingItems(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	existing, e := s.Create(factoryReq(), now)
	if e != nil {
		t.Fatalf("create the existing item: %v", e)
	}

	sub := submissionOf(submittedPlan("alpha", "repo", []string{existing.ID}, []string{existing.ID}))
	items, e := s.Submit(sub, now)
	if e != nil {
		t.Fatalf("a need on an item the journal holds was refused: %v", e)
	}
	if !factorySameEdges(items[0].Needs, []string{existing.ID}) || !factorySameEdges(items[0].NotAlongside, []string{existing.ID}) {
		t.Fatalf("the plan's edges are %v/%v, not %s", items[0].Needs, items[0].NotAlongside, existing.ID)
	}

	unknown := "0123456789abcdef0123456789abcdef"
	refused := submissionOf(
		submittedPlan("alpha", "repo", nil, nil),
		submittedPlan("beta", "repo", []string{unknown}, nil),
	)
	refused.RequestID = "req-2"
	_, e = s.Submit(refused, now)
	if !errors.Is(e, ErrFactoryConflict) {
		t.Fatalf("a need on an item the journal does not hold was accepted: %v", e)
	}
	if !strings.Contains(e.Error(), unknown) {
		t.Fatalf("the refusal does not name the unknown item: %v", e)
	}
	for _, plan := range refused.Plans {
		if _, ok := s.ItemForRequest("req-2:" + plan.Key); ok {
			t.Fatalf("plan %q was written by a refused submission", plan.Key)
		}
	}
	if all := s.List(); len(all) != 2 {
		t.Fatalf("the journal holds %d items, not the existing one and the accepted plan", len(all))
	}
}

// TestFactorySubmissionShapeRefusesAForwardNeed proves a key need may name only
// an earlier plan: the list is the approval order, so a need that points at
// itself or forwards is an order that cannot exist.
func TestFactorySubmissionShapeRefusesAForwardNeed(t *testing.T) {
	// The well-formed case: the second plan needs the first.
	if err := factoryCheckSubmissionShape(submissionOf(
		submissionPlan("alpha", nil, nil),
		submissionPlan("beta", []string{"key:alpha"}, nil),
	)); err != nil {
		t.Fatalf("a backwards need was refused: %v", err)
	}

	for _, tc := range []struct {
		name  string
		plans []factorySubmissionPlan
		key   string
	}{
		{
			name: "a need on itself",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", []string{"key:alpha"}, nil),
			},
			key: "alpha",
		},
		{
			name: "a need on the next plan",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", []string{"key:beta"}, nil),
				submissionPlan("beta", nil, nil),
			},
			key: "alpha",
		},
		{
			name: "a need on a later plan",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", []string{"key:gamma"}, nil),
				submissionPlan("beta", nil, nil),
				submissionPlan("gamma", nil, nil),
			},
			key: "alpha",
		},
		{
			name: "a need naming no plan of the submission",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", []string{"key:nowhere"}, nil),
			},
			key: "alpha",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := factoryCheckSubmissionShape(submissionOf(tc.plans...))
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("the need was accepted: %v", err)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("%q", tc.key)) {
				t.Fatalf("the refusal does not name the plan's key %q: %v", tc.key, err)
			}
		})
	}
}

// TestFactorySubmissionShapeRefusesDuplicateKeys proves a key names one plan:
// two plans under one key would make every "key:" edge into that key ambiguous.
func TestFactorySubmissionShapeRefusesDuplicateKeys(t *testing.T) {
	err := factoryCheckSubmissionShape(submissionOf(
		submissionPlan("alpha", nil, nil),
		submissionPlan("beta", nil, nil),
		submissionPlan("alpha", nil, nil),
	))
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a repeated key was accepted: %v", err)
	}
	if !strings.Contains(err.Error(), `"alpha"`) {
		t.Fatalf("the refusal does not name the repeated key: %v", err)
	}
}

// TestFactorySubmissionShapeAllowsNotAlongsideEitherWay proves a not-alongside
// key need not point backwards: sharing a lane is a fact about a pair, not
// about an order, so either end may state it — but it still must name a plan of
// the submission, and not the plan itself.
func TestFactorySubmissionShapeAllowsNotAlongsideEitherWay(t *testing.T) {
	for _, tc := range []struct {
		name  string
		plans []factorySubmissionPlan
	}{
		{
			name: "backwards",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, nil),
				submissionPlan("beta", nil, []string{"key:alpha"}),
			},
		},
		{
			name: "forwards",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, []string{"key:beta"}),
				submissionPlan("beta", nil, nil),
			},
		},
		{
			name: "both ways at once",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, []string{"key:beta"}),
				submissionPlan("beta", nil, []string{"key:alpha"}),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := factoryCheckSubmissionShape(submissionOf(tc.plans...)); err != nil {
				t.Fatalf("a not-alongside key was refused: %v", err)
			}
		})
	}

	for _, tc := range []struct {
		name  string
		plans []factorySubmissionPlan
		key   string
	}{
		{
			name: "naming no plan of the submission",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, []string{"key:nowhere"}),
			},
			key: "alpha",
		},
		{
			name: "on the plan itself",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, []string{"key:alpha"}),
			},
			key: "alpha",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := factoryCheckSubmissionShape(submissionOf(tc.plans...))
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("the not-alongside key was accepted: %v", err)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("%q", tc.key)) {
				t.Fatalf("the refusal does not name the plan's key %q: %v", tc.key, err)
			}
		})
	}
}

// TestFactorySubmissionShapeLimits proves the call's limits: at least one plan,
// at most factorySubmissionMaxPlans, keys within their length and characters,
// and a title.
func TestFactorySubmissionShapeLimits(t *testing.T) {
	t.Run("no plans", func(t *testing.T) {
		if err := factoryCheckSubmissionShape(submissionOf()); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("an empty submission was accepted: %v", err)
		}
	})

	t.Run("the maximum number of plans is accepted", func(t *testing.T) {
		plans := make([]factorySubmissionPlan, 0, factorySubmissionMaxPlans)
		for n := 0; n < factorySubmissionMaxPlans; n++ {
			plans = append(plans, submissionPlan(fmt.Sprintf("plan-%d", n), nil, nil))
		}
		if err := factoryCheckSubmissionShape(submissionOf(plans...)); err != nil {
			t.Fatalf("%d plans were refused: %v", len(plans), err)
		}
	})

	t.Run("one plan too many", func(t *testing.T) {
		plans := make([]factorySubmissionPlan, 0, factorySubmissionMaxPlans+1)
		for n := 0; n <= factorySubmissionMaxPlans; n++ {
			plans = append(plans, submissionPlan(fmt.Sprintf("plan-%d", n), nil, nil))
		}
		if err := factoryCheckSubmissionShape(submissionOf(plans...)); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("%d plans were accepted: %v", len(plans), err)
		}
	})

	t.Run("keys", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			key  string
		}{
			{"empty", ""},
			{"too long", strings.Repeat("a", factorySubmissionKeyLimit+1)},
			{"upper case", "Alpha"},
			{"underscore", "al_pha"},
			{"a space", "al pha"},
			{"a colon", "al:pha"},
			{"non-ASCII", "älpha"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if err := factoryCheckSubmissionShape(submissionOf(submissionPlan(tc.key, nil, nil))); !errors.Is(err, ErrFactoryConflict) {
					t.Fatalf("the key %q was accepted: %v", tc.key, err)
				}
			})
		}

		// The longest key a plan may carry, and every character one may hold.
		longest := strings.Repeat("a", factorySubmissionKeyLimit)
		if err := factoryCheckSubmissionShape(submissionOf(submissionPlan(longest, nil, nil))); err != nil {
			t.Fatalf("a %d-character key was refused: %v", len(longest), err)
		}
		if err := factoryCheckSubmissionShape(submissionOf(submissionPlan("a-z-0-9", nil, nil))); err != nil {
			t.Fatalf("a key of the allowed characters was refused: %v", err)
		}
	})

	t.Run("title", func(t *testing.T) {
		sub := submissionOf(submissionPlan("alpha", nil, nil))
		sub.Title = "   "
		if err := factoryCheckSubmissionShape(sub); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("a submission without a title was accepted: %v", err)
		}
	})
}

// TestFactorySubmissionShapeRefusesOneEntryOnTwoPlans proves one backlog entry
// becomes one plan: two plans naming it would write the whole submission and
// then fail the second start, so the call is refused before anything is written,
// naming the plan that repeats it.
func TestFactorySubmissionShapeRefusesOneEntryOnTwoPlans(t *testing.T) {
	entry := "0123456789abcdef0123456789abcdef"
	withEntry := func(key, entryID string) factorySubmissionPlan {
		plan := submissionPlan(key, nil, nil)
		plan.Create.BacklogEntryID = entryID
		return plan
	}

	err := factoryCheckSubmissionShape(submissionOf(
		withEntry("alpha", entry),
		submissionPlan("beta", nil, nil),
		withEntry("gamma", entry),
	))
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("two plans starting one entry were accepted: %v", err)
	}
	if !strings.Contains(err.Error(), `"gamma"`) || !strings.Contains(err.Error(), `"alpha"`) {
		t.Fatalf("the refusal does not name the plans that start the entry: %v", err)
	}

	// Two plans starting two different entries, and one plan starting one, are
	// both what the call may name.
	if err := factoryCheckSubmissionShape(submissionOf(
		withEntry("alpha", entry),
		withEntry("beta", "fedcba9876543210fedcba9876543210"),
		submissionPlan("gamma", nil, nil),
	)); err != nil {
		t.Fatalf("two plans starting two entries were refused: %v", err)
	}
}

// TestFactorySubmitRefusesAChangedPlanSetOnRepeat proves a repeat is the same
// call: a plan the journal already holds for this request was written as part of
// a submission of one size — and at one place in it — so a call whose plan set
// moved is a different call under one request id, and is refused whole rather
// than silently extending the first (§5.4).
func TestFactorySubmitRefusesAChangedPlanSetOnRepeat(t *testing.T) {
	for _, tc := range []struct {
		name  string
		plans []factorySubmissionPlan
	}{
		{
			name: "one plan more",
			plans: []factorySubmissionPlan{
				submittedPlan("alpha", "repo", nil, nil),
				submittedPlan("beta", "repo", nil, nil),
				submittedPlan("gamma", "repo", nil, nil),
			},
		},
		{
			name: "one plan fewer",
			plans: []factorySubmissionPlan{
				submittedPlan("alpha", "repo", nil, nil),
			},
		},
		{
			name: "the same plans in another place",
			plans: []factorySubmissionPlan{
				submittedPlan("beta", "repo", nil, nil),
				submittedPlan("alpha", "repo", nil, nil),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := submissionStore(t)
			now := time.Now().UTC()
			sub := submissionOf(
				submittedPlan("alpha", "repo", nil, nil),
				submittedPlan("beta", "repo", nil, nil),
			)
			if _, e := s.Submit(sub, now); e != nil {
				t.Fatalf("submit: %v", e)
			}

			changed := sub
			changed.Plans = tc.plans
			if _, e := s.Submit(changed, now); !errors.Is(e, ErrFactoryConflict) {
				t.Fatalf("a repeat with a different plan set answered %v", e)
			}
			// The refused call wrote nothing, and the drafts the first call made
			// still say what they said.
			if all := s.List(); len(all) != 2 {
				t.Fatalf("the journal holds %d items, not the two the first call wrote", len(all))
			}
			for _, key := range []string{"alpha", "beta"} {
				written, ok := s.ItemForRequest("req-1:" + key)
				if !ok {
					t.Fatalf("plan %q names no draft", key)
				}
				if ref := written.Submission; ref == nil || ref.Size != 2 {
					t.Fatalf("plan %q carries submission %+v, want the two-plan set", key, ref)
				}
			}
		})
	}
}

// TestFactorySubmitRecordsAForwardNotAlongside proves the symmetric relation
// survives a forward reference: a plan that names a later plan of the call has
// the edge written on the plan it named, once that plan's id is known, so the
// two items are joined whichever side the client wrote it on (spec §2.1). The
// scheduler reads the relation from both sides.
func TestFactorySubmitRecordsAForwardNotAlongside(t *testing.T) {
	s := submissionStore(t)
	now := time.Now().UTC()
	sub := submissionOf(
		submittedPlan("alpha", "repo", nil, []string{"key:beta"}),
		submittedPlan("beta", "repo", nil, nil),
	)

	items, e := s.Submit(sub, now)
	if e != nil {
		t.Fatalf("a forward not-alongside was refused: %v", e)
	}
	if len(items) != 2 {
		t.Fatalf("the call answered %d items for 2 plans", len(items))
	}
	alpha, beta := items[0], items[1]

	// The later plan carries the edge the earlier one could only write forwards,
	// and the earlier one's own list is empty.
	if !factorySameEdges(beta.NotAlongside, []string{alpha.ID}) {
		t.Fatalf("plan beta is not-alongside %v, want [%s]", beta.NotAlongside, alpha.ID)
	}
	if !factorySameEdges(beta.Draft.NotAlongside, []string{alpha.ID}) {
		t.Fatalf("plan beta's draft is not-alongside %v, want [%s]", beta.Draft.NotAlongside, alpha.ID)
	}
	if len(alpha.NotAlongside) != 0 {
		t.Fatalf("plan alpha kept a not-alongside list %v, want the forward edge written on beta", alpha.NotAlongside)
	}
	// The relation is one relationship: it joins the two items from whichever
	// side it is read.
	if !factoryNotAlongsidePartner(alpha, beta) || !factoryNotAlongsidePartner(beta, alpha) {
		t.Fatalf("the two items are not joined: alpha %v, beta %v", alpha.NotAlongside, beta.NotAlongside)
	}
	// Nothing kept a key as an edge.
	for _, item := range items {
		for _, edge := range append(append([]string(nil), item.Needs...), item.NotAlongside...) {
			if strings.HasPrefix(edge, factorySubmissionKeyPrefix) {
				t.Fatalf("item %s kept the key %q as an edge", item.ID, edge)
			}
		}
	}
	// A forward reference to a plan the call does not name is still refused.
	unknown := submissionOf(submittedPlan("alpha", "repo", nil, []string{"key:nowhere"}))
	unknown.RequestID = "req-2"
	if _, e := s.Submit(unknown, now); !errors.Is(e, ErrFactoryConflict) || !strings.Contains(e.Error(), "nowhere") {
		t.Fatalf("a not-alongside naming no plan of the call answered %v", e)
	}
}

// TestFactorySubmissionIDIsStable proves a repeat names the same submission:
// the digest depends on the client, the project and the request, and on nothing
// else, so a client retrying one call finds the drafts the first attempt wrote.
func TestFactorySubmissionIDIsStable(t *testing.T) {
	first := factorySubmissionID("client-1", "project-1", "req-1")
	if again := factorySubmissionID("client-1", "project-1", "req-1"); again != first {
		t.Fatalf("the same call named two submissions: %q and %q", first, again)
	}
	if !strings.HasPrefix(first, "sub-") {
		t.Fatalf("the submission id %q does not carry the sub- prefix", first)
	}
	if len(first) == len("sub-") {
		t.Fatalf("the submission id %q carries no digest", first)
	}

	// Every part of the identity is in the digest: moving any one of them names
	// a different submission.
	for _, tc := range []struct {
		name                           string
		clientID, projectID, requestID string
	}{
		{"another client", "client-2", "project-1", "req-1"},
		{"another project", "client-1", "project-2", "req-1"},
		{"another request", "client-1", "project-1", "req-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if other := factorySubmissionID(tc.clientID, tc.projectID, tc.requestID); other == first {
				t.Fatalf("%s named the same submission %q", tc.name, first)
			}
		})
	}

	// NUL separation keeps a part from sliding into its neighbour: these two
	// calls name different submissions even though their parts concatenate to
	// the same bytes.
	a := factorySubmissionID("client", "project", "req")
	b := factorySubmissionID("clientproject", "", "req")
	if a == b {
		t.Fatalf("two different calls named one submission %q", a)
	}
}

// TestAFactorySubmissionStoresItsPictures: a plan of a submission that sends
// pictures keeps them, with the bytes in the store by digest, as a single
// create's do (pictures P1). The plan's canonical bytes are allowed the picture
// allowance, so a picture-bearing plan is not refused as too large.
func TestAFactorySubmissionStoresItsPictures(t *testing.T) {
	s := submissionStore(t)
	png := testPNG(6)
	plan := submittedPlan("alpha", "repo", nil, nil)
	plan.Create.PictureUploads = []FactoryPictureUpload{pictureUpload("shot.png", "a shot", png)}
	plan.Resolved = plan.Create
	sub := submissionOf(plan)
	sub.Principal = factoryPrincipal{ClientID: "client-1", ProjectID: "project-1", Action: "createDraft", RequestID: "req-1"}
	items, err := s.Submit(sub, time.Now().UTC())
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	got := items[0].Draft.Pictures
	if len(got) != 1 || got[0].Name != "shot.png" || got[0].SHA256 != factoryDigest(png) || got[0].Bytes != len(png) {
		t.Fatalf("submitted pictures = %+v, want the uploaded picture", got)
	}
	rc, typ, err := s.pictures.open(got[0].SHA256)
	if err != nil || typ != "image/png" {
		t.Fatalf("the submitted picture is not in the store: %v, %s", err, typ)
	}
	_ = rc.Close()
}
