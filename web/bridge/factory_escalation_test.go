package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// escalationFallbackRoute is the implementer route the escalation ladder falls
// back to in these tests.
var escalationFallbackRoute = json.RawMessage(`{"model":"test/strong"}`)

// escalationPreviousRoute is the implementer route the first approval carries,
// to which the ladder restores after the fallback rounds.
var escalationPreviousRoute = json.RawMessage(`{"model":"test/previous"}`)

// TestEscalationInheritedFromDefaults proves the escalation budget is an
// inheritable factory field: a handoff that states none inherits the project's
// default as its own copy, a handoff that states one keeps it, and resolution
// reports the layer that filled it.
func TestEscalationInheritedFromDefaults(t *testing.T) {
	defaults := &FactoryDefaults{Escalation: &FactoryEscalation{
		Rounds:              1,
		ImplementerFallback: escalationFallbackRoute,
		FallbackRounds:      2,
	}}
	got := factoryMergeDefaults(FactoryConfig{}, defaults)
	if got.Escalation == nil || got.Escalation.Rounds != 1 || got.Escalation.FallbackRounds != 2 ||
		!bytes.Equal(got.Escalation.ImplementerFallback, escalationFallbackRoute) {
		t.Fatalf("escalation = %+v, want the project default", got.Escalation)
	}
	if got.Escalation == defaults.Escalation {
		t.Fatal("the inherited escalation aliases the defaults' object")
	}

	own := &FactoryEscalation{Rounds: 3}
	got = factoryMergeDefaults(FactoryConfig{Escalation: own}, defaults)
	if got.Escalation != own || got.Escalation.Rounds != 3 {
		t.Fatalf("escalation = %+v, want the handoff's own", got.Escalation)
	}
	got = factoryMergeDefaults(FactoryConfig{}, &FactoryDefaults{})
	if got.Escalation != nil {
		t.Fatalf("escalation = %+v, want unset when the defaults state none", got.Escalation)
	}

	// Resolution reports the source: the handoff's own, the project's factory
	// defaults, or unset.
	req := FactoryCreate{Config: FactoryConfig{Escalation: &FactoryEscalation{Rounds: 2}}}
	_, sources, err := (&factoryAPI{}).factoryResolveDefaultsWithSources(req)
	if err != nil {
		t.Fatal(err)
	}
	if sources["escalation"] != factorySourceRequest {
		t.Fatalf("escalation source = %q, want %q", sources["escalation"], factorySourceRequest)
	}
	_, sources, err = (&factoryAPI{}).factoryResolveDefaultsWithSources(FactoryCreate{})
	if err != nil {
		t.Fatal(err)
	}
	if sources["escalation"] != factorySourceUnset {
		t.Fatalf("escalation source = %q, want %q", sources["escalation"], factorySourceUnset)
	}
	// The per-layer source is derived from the layers' own effects.
	sources = factoryRequestSources(FactoryConfig{})
	factoryRecordFilledSources(sources, FactoryConfig{}, got, factorySourceProjectFactoryDefaults)
	if sources["escalation"] != factorySourceUnset {
		t.Fatalf("escalation source = %q, want %q after an empty defaults layer", sources["escalation"], factorySourceUnset)
	}
	sources = factoryRequestSources(FactoryConfig{})
	factoryRecordFilledSources(sources, FactoryConfig{}, factoryMergeDefaults(FactoryConfig{}, defaults), factorySourceProjectFactoryDefaults)
	if sources["escalation"] != factorySourceProjectFactoryDefaults {
		t.Fatalf("escalation source = %q, want %q", sources["escalation"], factorySourceProjectFactoryDefaults)
	}
}

// TestEscalationValidation proves the escalation defaults are validated on
// their own: negative counts are refused, a fallback route that does not parse
// is refused, and a well-formed budget passes.
func TestEscalationValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		esc  *FactoryEscalation
		ok   bool
	}{
		{"unset", nil, true},
		{"empty", &FactoryEscalation{}, true},
		{"a guided round", &FactoryEscalation{Rounds: 1}, true},
		{"a fallback route and rounds", &FactoryEscalation{Rounds: 1, ImplementerFallback: escalationFallbackRoute, FallbackRounds: 1}, true},
		{"negative rounds", &FactoryEscalation{Rounds: -1}, false},
		{"negative fallback rounds", &FactoryEscalation{FallbackRounds: -1}, false},
		{"a fallback route that does not parse", &FactoryEscalation{ImplementerFallback: json.RawMessage(`{"model":`)}, false},
		{"a fallback route with a bad reference", &FactoryEscalation{ImplementerFallback: json.RawMessage(`{"model":"not-a-ref"}`)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := factoryValidateDefaults(&FactoryDefaults{Escalation: tc.esc})
			if tc.ok && err != nil {
				t.Fatalf("validation refused a valid escalation: %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatal("validation accepted an invalid escalation")
			}
		})
	}
}

// TestFactoryDefaultsReportsEscalationSource proves the factory_defaults view
// reports the escalation budget like every other inheritable field: its value
// and the layer that supplies it, or unset when no layer fills it.
func TestFactoryDefaultsReportsEscalationSource(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		Escalation: &FactoryEscalation{
			Rounds:              2,
			ImplementerFallback: escalationFallbackRoute,
			FallbackRounds:      1,
		},
	}})
	view := f.defaultsOf(t, f.root)
	assertDefaultField(t, view, "escalation", factorySourceProjectFactoryDefaults,
		`{"rounds":2,"implementerFallback":{"model":"test/strong"},"fallbackRounds":1}`)

	empty := t.TempDir()
	if err := f.fleet.ws.AddProject(empty); err != nil {
		t.Fatal(err)
	}
	view = f.defaultsOf(t, empty)
	assertDefaultField(t, view, "escalation", factorySourceUnset, "")
}

// escalationItem is a non-converging convergence fixture with the escalation
// budget configured on its first approval, whose implementer stands on the
// previous route.
func escalationItem(esc *FactoryEscalation, counts ...int) FactoryItem {
	i := convergenceItem(convergenceRounds(counts...)...)
	i.Approvals[0].Config.ImplementerRouting = escalationPreviousRoute
	i.Approvals[0].Config.Escalation = esc
	return i
}

// escalationBudget is one guided round followed by one round on the fallback
// route.
func escalationBudget() *FactoryEscalation {
	return &FactoryEscalation{
		Rounds:              1,
		ImplementerFallback: escalationFallbackRoute,
		FallbackRounds:      1,
	}
}

// TestEscalationGuidedRoundBeforeNotConverging: with one guided round
// configured, the first would-be not_converging stop grants a round with the
// retry brief and raises no decision; the next tick derives the implement
// round it bought.
func TestEscalationGuidedRoundBeforeNotConverging(t *testing.T) {
	i := escalationItem(escalationBudget(), 1, 1, 1)
	before := len(i.Grants)
	now := factoryConvergenceNow.Add(4 * time.Minute)

	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("the guided round raised a decision: %+v", got.Decision)
	}
	if e != nil {
		t.Fatalf("derived %+v, want no effect until the granted round is derived", e)
	}
	if len(got.Grants) != before+1 {
		t.Fatalf("grants = %d, want the guided round granted", len(got.Grants))
	}
	grant := got.Grants[len(got.Grants)-1]
	if grant.AdditionalRounds != 1 {
		t.Fatalf("grant = %+v, want one guided round", grant)
	}
	if !strings.Contains(grant.Reason, "The reviews keep finding") {
		t.Fatalf("the grant's reason %q does not carry the retry brief", grant.Reason)
	}
	if len(got.Approvals) != 1 {
		t.Fatalf("approvals = %d, want no route change on the guided rung", len(got.Approvals))
	}
	event := got.History[len(got.History)-1]
	if event.Kind != factoryEscalationGrantKind || !event.Auto || !strings.Contains(event.Message, "not_converging") {
		t.Fatalf("event = %+v, want an auto escalation grant before not_converging", event)
	}

	next, e, err := AdvanceFactory(got, FactoryObservation{}, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil {
		t.Fatalf("the granted round raised a decision: %+v", next.Decision)
	}
	if e == nil || e.Kind != "implement" {
		t.Fatalf("derived %+v, want the granted implement round", e)
	}
}

// escalationAfterGuided is the convergence item after the guided round ran and
// another review failed to converge: the guided grant answers the first
// would-be stop, the newest review finishes after it.
func escalationAfterGuided() FactoryItem {
	i := escalationItem(escalationBudget(), 1, 1, 1, 1)
	grantAt := factoryConvergenceNow.Add(3*time.Minute + 30*time.Second)
	i.Grants = append(i.Grants, FactoryGrant{
		ID:               factoryEscalationGrantID(i),
		Reason:           "guided round",
		AdditionalRounds: 1,
		At:               grantAt,
	})
	i.History = append(i.History, FactoryEvent{
		At:      grantAt,
		Kind:    factoryEscalationGrantKind,
		Message: "guided round granted instead of not_converging",
		Auto:    true,
	})
	return i
}

// TestEscalationFallbackAfterGuided: once the guided round is spent and the
// reviews still do not converge, the second would-be stop switches the
// implementer route to the configured fallback and grants its fallback rounds.
func TestEscalationFallbackAfterGuided(t *testing.T) {
	i := escalationAfterGuided()
	before := len(i.Grants)
	now := factoryConvergenceNow.Add(5 * time.Minute)

	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("the fallback rung raised a decision: %+v", got.Decision)
	}
	if e != nil {
		t.Fatalf("derived %+v, want no effect until the fallback round is derived", e)
	}
	if len(got.Approvals) != 2 {
		t.Fatalf("approvals = %d, want the fallback route change appended", len(got.Approvals))
	}
	approval := got.Approvals[1]
	if approval.Revision != 2 || !approval.RouteOnly {
		t.Fatalf("approval = %+v, want a route-only revision", approval)
	}
	if !bytes.Equal(approval.Config.ImplementerRouting, escalationFallbackRoute) {
		t.Fatalf("implementer route = %q, want the fallback", approval.Config.ImplementerRouting)
	}
	if len(got.Grants) != before+1 {
		t.Fatalf("grants = %d, want the fallback rounds granted", len(got.Grants))
	}
	if grant := got.Grants[len(got.Grants)-1]; grant.AdditionalRounds != 1 || grant.Reason == "" {
		t.Fatalf("grant = %+v, want one fallback round with the brief", grant)
	}
	event := got.History[len(got.History)-1]
	if event.Kind != factoryEscalationFallbackKind || !event.Auto {
		t.Fatalf("event = %+v, want an auto escalation fallback", event)
	}
	if !strings.Contains(event.Message, "test/previous") || !strings.Contains(event.Message, "test/strong") {
		t.Fatalf("the fallback message %q does not name the route moved from and to", event.Message)
	}
}

// escalationAfterFallback is the item after the fallback round ran and its
// review failed to converge again.
func escalationAfterFallback(t *testing.T) FactoryItem {
	t.Helper()
	i := escalationAfterGuided()
	got, _, err := AdvanceFactory(i, FactoryObservation{}, factoryConvergenceNow.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	// The delivery pull request stands on the item's branch, so the spawn is
	// followed by another implement round.
	got.PRs = []FactoryPR{{Number: 1, HeadRef: got.Branch, BaseRef: "main", HeadSHA: "head-5", BaseSHA: "base", State: "open"}}
	// The fallback route is a fresh implementer's, so its round is spawned
	// after the route change, under the new approval revision.
	round := convergenceRound(5, 1, factoryConvergenceNow.Add(6*time.Minute))
	round.ApprovalRevision = uint64(len(got.Approvals))
	got.Rounds = append(got.Rounds, round)
	got.Effects = []FactoryEffect{{
		ID:               "spawn",
		Kind:             "spawn",
		Status:           "completed",
		WorkerRole:       "implementer",
		ApprovalRevision: round.ApprovalRevision,
		Outcome:          &FactoryOutcome{EffectID: "spawn", Confirmed: true},
	}}
	return got
}

// TestEscalationRestoresRouteAfterFallbackRounds: once the fallback round is
// spent, the next implement switches the implementer back to the route the
// approval before the fallback recorded, and journals the restore.
func TestEscalationRestoresRouteAfterFallbackRounds(t *testing.T) {
	i := escalationAfterFallback(t)
	if !factoryEscalationRestoreDue(i) {
		t.Fatalf("the restore is not due after the fallback rounds: %+v", i.History)
	}
	got, _, err := AdvanceFactory(i, FactoryObservation{}, factoryConvergenceNow.Add(7*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 3 {
		t.Fatalf("approvals = %d, want the restore appended", len(got.Approvals))
	}
	restored := got.Approvals[2]
	if !restored.RouteOnly || !bytes.Equal(restored.Config.ImplementerRouting, escalationPreviousRoute) {
		t.Fatalf("restored approval = %+v, want the previous implementer route", restored)
	}
	restoreEvent := false
	for _, e := range got.History {
		if e.Kind == factoryEscalationRestoreKind && e.Auto {
			restoreEvent = true
		}
	}
	if !restoreEvent {
		t.Fatalf("the restore is not journalled: %+v", got.History)
	}
	if factoryEscalationRestoreDue(got) {
		t.Fatal("the restore is still due after it was journalled")
	}
}

// TestEscalationExhaustedListsTried: once both rungs are spent, the
// would-be stop raises its decision, whose reason lists what was tried.
func TestEscalationExhaustedListsTried(t *testing.T) {
	i := escalationAfterFallback(t)
	got, _, err := AdvanceFactory(i, FactoryObservation{}, factoryConvergenceNow.Add(7*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision == nil || got.Decision.Kind != "not_converging" {
		t.Fatalf("decision = %+v, want not_converging once both rungs are spent", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, "already tried: 1 guided round, 1 round on test/strong") {
		t.Fatalf("the decision's reason %q does not list what was tried", got.Decision.Reason)
	}
}

// TestNoEscalationConfiguredStopsAsBefore: an item with no escalation
// configured stops with the same decision and reason it always did.
func TestNoEscalationConfiguredStopsAsBefore(t *testing.T) {
	i := convergenceItem(convergenceRounds(1, 1, 1)...)
	reviews := factoryApprovalReviews(i)
	want := factoryNotConvergingReason(i, reviews)
	before := len(i.Grants)

	got, e, err := AdvanceFactory(i, FactoryObservation{}, factoryConvergenceNow.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e != nil || got.Decision == nil || got.Decision.Kind != "not_converging" {
		t.Fatalf("effect=%+v decision=%+v err=%v, want not_converging", e, got.Decision, err)
	}
	if got.Decision.Reason != want {
		t.Fatalf("reason = %q, want %q", got.Decision.Reason, want)
	}
	if len(got.Grants) != before {
		t.Fatalf("grants = %d, want none granted without escalation", len(got.Grants))
	}
	for _, event := range got.History {
		if event.Kind == factoryEscalationGrantKind || event.Kind == factoryEscalationFallbackKind || event.Kind == factoryEscalationRestoreKind {
			t.Fatalf("an escalation event was journalled without escalation: %+v", event)
		}
	}
}

// TestEscalationBudgetPerRevision: a new approval revision of the approved
// work starts the escalation budget again, while a route-only revision (the
// fallback and the restore) does not.
func TestEscalationBudgetPerRevision(t *testing.T) {
	now := factoryConvergenceNow.Add(6 * time.Minute)
	i := escalationAfterFallback(t)
	// Both rungs are spent under the first approval's revision.
	if _, tried, err := factoryEscalate(&i, "not_converging", now); err != nil || len(tried) == 0 {
		t.Fatalf("tried = %v, err = %v, want both rungs spent", tried, err)
	}
	// A new approval revision of the approved work resets the budget.
	i.Approvals = append(i.Approvals, FactoryApproval{
		Revision:   uint64(len(i.Approvals) + 1),
		Plan:       i.Approvals[0].Plan,
		Spec:       i.Approvals[0].Spec,
		PlanHash:   i.Approvals[0].PlanHash,
		Config:     i.Approvals[0].Config,
		ApprovedAt: now.Add(time.Minute),
	})
	before := len(i.Grants)
	acted, tried, err := factoryEscalate(&i, "not_converging", now.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !acted || len(tried) != 0 {
		t.Fatalf("acted = %v, tried = %v, want the budget reset on a new revision", acted, tried)
	}
	if len(i.Grants) != before+1 {
		t.Fatalf("grants = %d, want the guided round granted again", len(i.Grants))
	}
	if grant := i.Grants[len(i.Grants)-1]; grant.AdditionalRounds != 1 {
		t.Fatalf("grant = %+v, want one guided round", grant)
	}
}

// TestStallBudgetSpentEscalates: a step whose stall retries are spent takes
// the escalation ladder instead of stopping as worker_failed, and its effect is
// prepared to be re-dispatched.
func TestStallBudgetSpentEscalates(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 18, 14, 50, 0, 0, time.UTC)}
	stall := stalledTurnError()
	fx := &stalledWorkerEffects{failure: stall, obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := stalledEscalationItem(t, s, "stall-escalation", clock.now())
	c.admitAfterRecovery()
	before := len(item.Grants)

	if err := c.dispatch(context.Background(), item, item.Effects[1]); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the spent stall to escalate", func() bool {
		cur := getItem(t, s, item.ID)
		return cur.Effects[1].Status != "dispatched" || len(cur.Grants) > before
	})
	got := getItem(t, s, item.ID)
	if got.Decision != nil {
		t.Fatalf("the spent stall raised a decision for a person: %+v", got.Decision)
	}
	if len(got.Grants) != before+1 {
		t.Fatalf("grants = %d, want the guided round granted", len(got.Grants))
	}
	if grant := got.Grants[len(got.Grants)-1]; grant.AdditionalRounds != 1 || !strings.Contains(grant.Reason, "no stream activity") {
		t.Fatalf("grant = %+v, want one guided round whose reason names the stall cause", grant)
	}
	if got.Effects[1].Status != "prepared" {
		t.Fatalf("the effect is %q, want prepared for the granted round", got.Effects[1].Status)
	}
	event := got.History[len(got.History)-1]
	if event.Kind != factoryEscalationGrantKind || !event.Auto || !strings.Contains(event.Message, "exhausted") {
		t.Fatalf("event = %+v, want an auto escalation grant before the stall stop", event)
	}
}

// stalledEscalationItem is a started item whose newest effect is a round-1
// implement bound to a live implementer, whose stall retries are spent, and
// whose approval carries a guided escalation round.
func stalledEscalationItem(t *testing.T, s *FactoryStore, request string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Title = request
	req.Config.TargetBranch = "main"
	req.Config.Escalation = &FactoryEscalation{Rounds: 1}
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "implementer-" + request, SessionID: "session-" + request, Role: "implementer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-2", BaseSHA: "base", HeadSHA: "head", StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head", Worker: &w, CreatedAt: now, StallRetries: factoryStallRetryLimit},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestEscalationLadderSurvivesRestart: the escalated item is journalled and
// read back after the store is reopened, so the reopened store derives the
// same spent budget from its grants and history.
func TestEscalationLadderSurvivesRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	i := escalationAfterFallback(t)
	now := factoryConvergenceNow.Add(7 * time.Minute)
	got, _, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Grants) < 3 {
		t.Fatalf("grants = %d, want the ladder's grants journalled", len(got.Grants))
	}
	created, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		*dst = got
		dst.ID = created.ID
		dst.Version = created.Version
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	// The escalated item round-trips the store: its grants, its history events
	// and the approval its fallback appended are the only record kept, and the
	// ladder's state is derived from them.
	stored, err := reopened.Get(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Grants) != len(got.Grants) {
		t.Fatalf("reopened grants = %d, want %d", len(stored.Grants), len(got.Grants))
	}
	if len(stored.Approvals) != len(got.Approvals) {
		t.Fatalf("reopened approvals = %d, want %d", len(stored.Approvals), len(got.Approvals))
	}
	restore := false
	for _, e := range stored.History {
		if e.Kind == factoryEscalationRestoreKind && e.Auto {
			restore = true
		}
	}
	if !restore {
		t.Fatalf("the restore event did not round-trip the store: %+v", stored.History)
	}
	if acted, tried, err := factoryEscalate(&stored, "not_converging", now.Add(time.Minute)); err != nil || acted || len(tried) == 0 {
		t.Fatalf("after reopening, acted = %v, tried = %v, err = %v, want the spent budget", acted, tried, err)
	}
}

// TestEscalationRestoreSkipsAfterLaterRouteChange: a person's route change
// during the fallback window supersedes the rung, so the restore does not walk
// the person's choice back and the journal says so.
func TestEscalationRestoreSkipsAfterLaterRouteChange(t *testing.T) {
	i := escalationAfterFallback(t)
	personRoute := json.RawMessage(`{"model":"test/person"}`)
	personAt := factoryConvergenceNow.Add(6*time.Minute + 30*time.Second)
	cfg := i.Approvals[len(i.Approvals)-1].Config
	cfg.ImplementerRouting = personRoute
	i.Approvals = append(i.Approvals, FactoryApproval{
		Revision:   uint64(len(i.Approvals) + 1),
		Plan:       i.Approvals[0].Plan,
		Spec:       i.Approvals[0].Spec,
		PlanHash:   i.Approvals[0].PlanHash,
		Config:     cfg,
		ApprovedAt: personAt,
		RouteOnly:  true,
	})
	if !factoryEscalationRestoreDue(i) {
		t.Fatalf("the restore is not due after the fallback rounds: %+v", i.History)
	}
	got, _, err := AdvanceFactory(i, FactoryObservation{}, factoryConvergenceNow.Add(7*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Approvals) != 3 {
		t.Fatalf("approvals = %d, want no restore approval over the person's route", len(got.Approvals))
	}
	if latest := got.Approvals[len(got.Approvals)-1]; !bytes.Equal(latest.Config.ImplementerRouting, personRoute) {
		t.Fatalf("implementer route = %q, want the person's route left in force", latest.Config.ImplementerRouting)
	}
	skipped := false
	for _, e := range got.History {
		if e.Kind == factoryEscalationRestoreKind && e.Auto && strings.Contains(e.Message, "not restored") {
			skipped = true
		}
	}
	if !skipped {
		t.Fatalf("the journal does not say the restore was skipped: %+v", got.History)
	}
	if factoryEscalationRestoreDue(got) {
		t.Fatal("the restore is still due after it was skipped")
	}
}

// TestEscalationFallbackAlreadyInForceSaysSo: a fallback route that is already
// the route in force changes no approval, grants its fallback round, and the
// journal says the route stays rather than naming the same route twice.
func TestEscalationFallbackAlreadyInForceSaysSo(t *testing.T) {
	i := escalationItem(&FactoryEscalation{
		ImplementerFallback: escalationPreviousRoute,
		FallbackRounds:      1,
	}, 1, 1, 1)
	now := factoryConvergenceNow.Add(4 * time.Minute)
	got, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil || e != nil {
		t.Fatalf("decision = %+v, effect = %+v, want no decision until the granted round is derived", got.Decision, e)
	}
	if len(got.Approvals) != 1 {
		t.Fatalf("approvals = %d, want no route change when the fallback is already in force", len(got.Approvals))
	}
	if len(got.Grants) != 2 {
		t.Fatalf("grants = %d, want the fallback rounds granted", len(got.Grants))
	}
	event := got.History[len(got.History)-1]
	if event.Kind != factoryEscalationFallbackKind || !event.Auto {
		t.Fatalf("event = %+v, want an auto escalation fallback", event)
	}
	if !strings.Contains(event.Message, "already in force") || strings.Contains(event.Message, " -> ") {
		t.Fatalf("the fallback message %q does not say the route is already in force", event.Message)
	}
}

// stalledFallbackItem is a started item whose newest effect is a round-1
// implement that is dispatched to a live implementer, whose stall retries are
// spent, and whose approval carries only a fallback escalation rung and stands
// on the previous implementer route.
func stalledFallbackItem(t *testing.T, s *FactoryStore, request string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Title = request
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = escalationPreviousRoute
	req.Config.Escalation = &FactoryEscalation{
		ImplementerFallback: escalationFallbackRoute,
		FallbackRounds:      1,
	}
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "implementer-" + request, SessionID: "session-" + request, Role: "implementer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-2", BaseSHA: "base", HeadSHA: "head", StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head", Worker: &w, CreatedAt: now, StallRetries: factoryStallRetryLimit},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestStallFallbackSpawnsFreshImplementerOnFallbackRoute: when a step's stall
// budget is spent and the fallback rung moves the implementer route, the stalled
// turn is not re-dispatched on the worker that started under the previous
// route: it is settled as a failed turn and the next derive spawns a fresh
// implementer on the fallback route, which opens the fallback round there.
func TestStallFallbackSpawnsFreshImplementerOnFallbackRoute(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 18, 14, 50, 0, 0, time.UTC)}
	stall := stalledTurnError()
	fx := &stalledWorkerEffects{failure: stall, obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := stalledFallbackItem(t, s, "stall-fallback", clock.now())
	c.admitAfterRecovery()

	if err := c.dispatch(context.Background(), item, item.Effects[1]); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the spent stall to fall back", func() bool {
		cur := getItem(t, s, item.ID)
		return cur.Effects[1].Status != "dispatched"
	})
	got := getItem(t, s, item.ID)
	if got.Decision != nil {
		t.Fatalf("the fallback rung raised a decision: %+v", got.Decision)
	}
	if len(got.Approvals) != 2 {
		t.Fatalf("approvals = %d, want the fallback route change appended", len(got.Approvals))
	}
	if len(got.Grants) != 2 {
		t.Fatalf("grants = %d, want the fallback rounds granted", len(got.Grants))
	}
	if grant := got.Grants[len(got.Grants)-1]; grant.AdditionalRounds != 1 || !strings.Contains(grant.Reason, "no stream activity") {
		t.Fatalf("grant = %+v, want one fallback round whose reason names the stall cause", grant)
	}
	// The stalled turn is settled as a failed turn, not prepared again on the
	// pre-fallback worker: the next derive is what starts a fresh implementer
	// on the fallback route.
	if got.Effects[1].Status != "completed" {
		t.Fatalf("the stalled effect is %q, want completed so the derive spawns on the fallback route", got.Effects[1].Status)
	}
	if got.Effects[1].Outcome == nil || !strings.Contains(got.Effects[1].Outcome.Error, "no stream activity") {
		t.Fatalf("outcome = %+v, want the stall cause recorded", got.Effects[1].Outcome)
	}
	runs := 0
	for _, ran := range fx.executed() {
		if ran.ID == item.Effects[1].ID {
			runs++
		}
	}
	if runs != 1 {
		t.Fatalf("the stalled effect ran %d times, want only the dispatch the test sent: %+v", runs, fx.executed())
	}

	next, e, err := AdvanceFactory(got, fx.obs, clock.now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "spawn" || e.WorkerRole != "implementer" {
		t.Fatalf("derived %+v, want a fresh implementer spawned on the fallback route", e)
	}
	if e.ApprovalRevision != 2 {
		t.Fatalf("spawn approval revision = %d, want the fallback revision", e.ApprovalRevision)
	}
	if next.Approvals[len(next.Approvals)-1].Config.ImplementerRouting == nil ||
		!bytes.Equal(next.Approvals[len(next.Approvals)-1].Config.ImplementerRouting, escalationFallbackRoute) {
		t.Fatalf("implementer route = %q, want the fallback route in force", next.Approvals[len(next.Approvals)-1].Config.ImplementerRouting)
	}
	if next.State != "preparing" {
		t.Fatalf("state = %q, want preparing for the spawn", next.State)
	}
	if len(next.Rounds) != 1 {
		t.Fatalf("rounds = %d, want the fallback round after the spawn", len(next.Rounds))
	}
}
