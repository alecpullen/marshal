package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests pin what happens when the forge refuses the saved token with a
// 401: it is a fact about the repository's token, never about an item, so the
// repository's items stay where they are, one read every five minutes tries
// the forge again, and other repositories carry on.

func unauthorizedError() error {
	return &forgeAPIError{statusCode: 401, message: "Bad credentials"}
}

func TestARefusedTokenLeavesAReadyItemReady(t *testing.T) {
	x := newResilienceFixture(t, failFor(unauthorizedError()))
	i := readyResilienceItem(t, x.s, "plan")
	x.tick(t)
	got := x.item(t, i.ID)
	if got.State != "ready" || got.Decision != nil || got.Version != i.Version || itemHasEffectKind(got, "set_draft") {
		t.Fatalf("a 401 moved a ready item: state=%s decision=%+v version %d -> %d effects=%+v", got.State, got.Decision, i.Version, got.Version, got.Effects)
	}
	x.clock.advance(factoryTokenRecheckEvery + time.Minute)
	x.c.monitorReadyOnce(context.Background())
	got = x.item(t, i.ID)
	if got.State != "ready" || got.Decision != nil || got.Version != i.Version || itemHasEffectKind(got, "set_draft") {
		t.Fatalf("the ready monitor moved a ready item on a 401: state=%s decision=%+v version %d -> %d effects=%+v", got.State, got.Decision, i.Version, got.Version, got.Effects)
	}
}

func TestARefusedTokenReachesTheItemsStatus(t *testing.T) {
	x := newResilienceFixture(t, failFor(unauthorizedError()))
	i := resilienceItem(t, x.s, "plan-status", nil)
	x.tick(t)
	api := &factoryAPI{store: x.s, controller: x.c}
	st, err := api.Status(context.Background(), i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.WaitingOn != contract.FactoryWaitingForge {
		t.Fatalf("waitingOn = %q, want forge for an item held by a refused token", st.WaitingOn)
	}
	want := tokenRefusedReason("The forge")
	if st.WaitingReason != want {
		t.Fatalf("waitingReason = %q, want %q", st.WaitingReason, want)
	}
	if st.WaitingSince.IsZero() {
		t.Fatal("waitingSince is zero for a refused token")
	}
	// The refusal is remembered against the repository: once the token is
	// accepted again the item no longer waits on the forge for it.
	x.f.setScript(func(_ int, it FactoryItem) (FactoryObservation, error) { return resilienceGoodObservation(it), nil })
	x.clock.advance(factoryTokenRecheckEvery)
	x.tick(t)
	st, err = api.Status(context.Background(), i.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.WaitingOn == contract.FactoryWaitingForge && st.WaitingReason == want {
		t.Fatalf("the status still names the refused token after it was accepted: %+v", st)
	}
}

// A refused token must not hide a question a person still has to answer: a
// pending plan change and a worker's ask both stay the person's move.
func TestARefusedTokenDoesNotHideAPendingPlanChange(t *testing.T) {
	api, store, c := revisionWaitingAPI(t)
	item := savedProposal(t, store, "plan-refusal-person", "awaiting_authorization", "assessed", api.statusNow())
	c.obsMu.Lock()
	c.noteTokenRefusalLocked(item.RepoID, "GitHub", api.statusNow())
	c.obsMu.Unlock()

	st, err := api.Status(context.Background(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.WaitingOn != contract.FactoryWaitingPerson {
		t.Fatalf("waitingOn = %q, want person: a pending plan change is the person's move despite a refused token", st.WaitingOn)
	}
	if want := item.Proposals[0].CreatedAt; !st.WaitingSince.Equal(want) {
		t.Fatalf("waitingSince = %s, want the proposal's %s", st.WaitingSince, want)
	}
	if st.PendingRevision == nil {
		t.Fatal("the status names no pending revision")
	}
	if st.WaitingReason == tokenRefusedReason("GitHub") {
		t.Fatal("the status names the refused token instead of the pending plan change")
	}
}

func TestARefusedTokenDoesNotHideAWorkersAsk(t *testing.T) {
	s := openVisibilityStore(t)
	now := time.Date(2026, 12, 13, 2, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	item := runningReviewer(t, s, "reviewer", "agent-refusal", now)
	c.admitAfterRecovery()
	asked := now.Add(-10 * time.Minute)
	c.SetWorkerAsk(func(agentID string) (FactoryWorkerAsk, bool) {
		if agentID != "agent-refusal" {
			return FactoryWorkerAsk{}, false
		}
		return FactoryWorkerAsk{Kind: contract.PendingApproval, RequestID: "req-refusal", Text: "Approve?", Since: asked}, true
	})
	c.obsMu.Lock()
	c.noteTokenRefusalLocked(item.RepoID, "GitHub", now)
	c.obsMu.Unlock()

	got, since := c.factoryWaitingOn(item, now)
	if got != contract.FactoryWaitingPerson || !since.Equal(asked) {
		t.Fatalf("waitingOn = %q since %s, want person since %s: a worker's ask stays the person's move despite a refused token", got, since, asked)
	}
}

func TestARefusedTokenIsTriedOncePerFiveMinutes(t *testing.T) {
	x := newResilienceFixture(t, failFor(unauthorizedError()))
	a := resilienceItem(t, x.s, "plan-a", nil)
	b := resilienceItem(t, x.s, "plan-b", nil)
	c := resilienceItem(t, x.s, "plan-c", nil)
	x.tick(t)
	if calls := x.f.observed(); calls != 1 {
		t.Fatalf("%d observations in the tick that met the refusal, want 1", calls)
	}
	x.clock.advance(factoryTokenRecheckEvery - time.Minute)
	x.tick(t)
	if calls := x.f.observed(); calls != 1 {
		t.Fatalf("the forge was asked %d times inside the five minutes, want 1", calls)
	}
	x.clock.advance(time.Minute)
	x.tick(t)
	if calls := x.f.observed(); calls != 2 {
		t.Fatalf("%d observations at five minutes for three items, want 2 (one recheck)", calls)
	}
	for _, id := range []string{a.ID, b.ID, c.ID} {
		if got := x.item(t, id); got.State != "checking" || got.Decision != nil {
			t.Fatalf("a refused token moved item %s: state=%s decision=%+v", id, got.State, got.Decision)
		}
	}
}

func TestARefusedTokenHoldsOnlyItsRepository(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		if it.RepoID == "repo-a" {
			return FactoryObservation{}, unauthorizedError()
		}
		return resilienceGoodObservation(it), nil
	})
	a := resilienceItem(t, x.s, "plan-a", func(dst *FactoryItem) { dst.RepoID = "repo-a" })
	resilienceItem(t, x.s, "plan-b", func(dst *FactoryItem) { dst.RepoID = "repo-b" })
	x.tick(t)
	if calls := x.f.observed(); calls != 2 {
		t.Fatalf("%d observations across two repositories, want 2", calls)
	}
	x.clock.advance(time.Minute)
	x.tick(t)
	// The other repository's item is read again while repo-a's token is
	// refused; what it derives from that read is its own business, so the
	// refusal's effect is pinned by the read count, repo-a's unchanged item and
	// repo-b having no refusal of its own.
	if calls := x.f.observed(); calls != 3 {
		t.Fatalf("%d observations after one minute: the other repository was not read", calls)
	}
	if got := x.item(t, a.ID); got.Decision != nil || got.State != "checking" {
		t.Fatalf("the refused repository moved: state=%s decision=%+v", got.State, got.Decision)
	}
	if _, ok := x.c.tokenRefusal("repo-b"); ok {
		t.Fatal("the refusal was recorded for the other repository too")
	}
}

func TestAnAcceptedTokenEndsTheRefusal(t *testing.T) {
	x := newResilienceFixture(t, failFor(unauthorizedError()))
	a := resilienceItem(t, x.s, "plan-a", nil)
	b := resilienceItem(t, x.s, "plan-b", nil)
	x.tick(t)
	if _, ok := x.c.tokenRefusal("repo"); !ok {
		t.Fatal("the refusal was not recorded")
	}
	x.f.setScript(func(_ int, it FactoryItem) (FactoryObservation, error) { return resilienceGoodObservation(it), nil })
	x.clock.advance(factoryTokenRecheckEvery)
	x.tick(t)
	if _, ok := x.c.tokenRefusal("repo"); ok {
		t.Fatal("an accepted token left the refusal in place")
	}
	if calls := x.f.observed(); calls < 3 {
		t.Fatalf("%d observations after the token was accepted, want the other item read too", calls)
	}
	for _, id := range []string{a.ID, b.ID} {
		if got := x.item(t, id); got.Decision != nil {
			t.Fatalf("item %s raised %+v after the token was accepted", id, got.Decision)
		}
	}
}

func TestARefusalIsOnlyA401(t *testing.T) {
	now := time.Now()
	if factoryForgeUnauthorized(nil) {
		t.Fatal("nil was read as a 401")
	}
	if factoryForgeUnauthorized(errors.New("Bad credentials")) {
		t.Fatal("a plain error was read as a 401")
	}
	if factoryForgeUnauthorized(&forgeAPIError{statusCode: 403, message: "denied"}) {
		t.Fatal("a 403 was read as a 401")
	}
	if factoryForgeUnauthorized(&forgeAPIError{statusCode: 404, message: "missing"}) {
		t.Fatal("a 404 was read as a 401")
	}
	if !factoryForgeUnauthorized(fmt.Errorf("wrapped: %w", unauthorizedError())) {
		t.Fatal("a wrapped 401 was not read as a 401")
	}
	for _, status := range []int{403, 404} {
		class, _ := classifyObservationFailure(context.Background(), &forgeAPIError{statusCode: status, message: "denied"}, now)
		if class != observePermanent {
			t.Errorf("%d classified as %d, want observePermanent", status, class)
		}
	}
}

func TestARefusedTokenDuringRecoveryRaisesNoQuestion(t *testing.T) {
	clock := newResilienceClock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := forgeWaitItem(t, s, "refusal-recovery", nil)
	effects := &forgeWaitTestEffects{name: "GitHub", observeErr: unauthorizedError()}
	c := NewFactoryController(s, effects, clock.now)
	if err := c.Recover(context.Background()); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Decision != nil {
		t.Fatalf("a 401 during recovery raised a question: %+v", got.Decision)
	}
	if got.State != item.State || got.Version != item.Version {
		t.Fatalf("a 401 changed the item: state %s -> %s, version %d -> %d", item.State, got.State, item.Version, got.Version)
	}
	if !c.isForgeWaiting(item.ID) {
		t.Fatal("the item was not recorded as waiting on the forge")
	}
	rec, ok := c.forgeWaitRecord(item.ID)
	if !ok {
		t.Fatal("the item's wait record is missing")
	}
	want := tokenRefusedReason("GitHub")
	if rec.reason != want {
		t.Fatalf("status reason = %q, want %q", rec.reason, want)
	}
}

func TestCheckAgainWithARefusedTokenSaysWhatToDo(t *testing.T) {
	clock := newResilienceClock()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	item := forgeWaitItem(t, s, "check-refused", func(dst *FactoryItem) {
		dst.State = "recovering"
		dst.Decision = &FactoryDecision{ID: "old-decision", Kind: "recovery", Reason: "the old question"}
	})
	effects := &forgeWaitTestEffects{name: "GitHub", observeErr: unauthorizedError()}
	c := NewFactoryController(s, effects, clock.now)
	_, err = c.Command(context.Background(), item.ID, FactoryCommand{Kind: "reconcile", RequestID: "check-refused-command", ExpectedVersion: item.Version})
	if err == nil {
		t.Fatal("Check again with a refused token succeeded")
	}
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("Check again error = %v, want a conflict (HTTP 409)", err)
	}
	want := tokenRefusedReason("GitHub")
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to say %q", err.Error(), want)
	}
	got, err := s.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != item.Version {
		t.Fatalf("item version = %d, want unchanged %d", got.Version, item.Version)
	}
	if got.Decision == nil || got.Decision.ID != "old-decision" || got.Decision.Reason != "the old question" {
		t.Fatalf("the decision changed during a refused check: %+v", got.Decision)
	}
}

func TestAnOldRefusedTokenRecoveryClearsItself(t *testing.T) {
	reasons := []string{
		"forge API returned 401: Bad credentials",
		"set_draft outcome or worker ownership unconfirmed: forge API returned 401: Bad credentials",
		"Checked again automatically at 2026-12-14T09:00:00Z: forge API returned 401: Bad credentials",
	}
	for _, reason := range reasons {
		t.Run(reason, func(t *testing.T) {
			clock := newResilienceClock()
			s, err := OpenFactoryStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			item := forgeWaitItem(t, s, "old-refused", func(dst *FactoryItem) {
				dst.PRs[0].Draft = false
				dst.Effects = []FactoryEffect{{ID: "ready", Kind: "set_ready", Status: "completed", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "ready", Confirmed: true}}}
				factoryDecision(dst, "recovery", reason, clock.now())
				dst.State = "recovering"
			})
			effects := &forgeWaitTestEffects{name: "GitHub", observation: resilienceGoodObservation(item)}
			c := NewFactoryController(s, effects, clock.now)
			clock.advance(time.Second)
			if err := c.autoSettleRecoveries(context.Background()); err != nil {
				t.Fatalf("pass failed: %v", err)
			}
			got, err := s.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Decision != nil {
				t.Fatalf("the old refused-token recovery did not clear: %+v", got.Decision)
			}
			if got.State == "recovering" {
				t.Fatalf("the item is still recovering")
			}
			if effects.observed() != 1 {
				t.Fatalf("observations = %d, want 1", effects.observed())
			}
		})
	}
}

func TestSavingATokenChecksOldRecoveriesAtOnce(t *testing.T) {
	f := newOldLimitFixture(t, "forge API returned 401: Bad credentials", unauthorizedError())
	if err := f.settle(f.now.Add(time.Second)); err != nil {
		t.Fatalf("first pass failed: %v", err)
	}
	if entries := recommendationHistory(f.current(), factoryAutoReconcileKind); len(entries) != 1 {
		t.Fatalf("automatic checks after the first pass = %d, want 1", len(entries))
	}
	observed := f.fx.observed()
	if err := f.settle(f.now.Add(time.Minute)); err != nil {
		t.Fatalf("second pass failed: %v", err)
	}
	if got := f.fx.observed(); got != observed {
		t.Fatalf("the item was checked again within five minutes while refused: %d observes, want %d", got, observed)
	}
	f.now = f.now.Add(time.Minute)
	f.ctl.RetryRefusedTokens()
	f.fx.mu.Lock()
	f.fx.observeErr = nil
	f.fx.mu.Unlock()
	if err := f.settle(f.now); err != nil {
		t.Fatalf("third pass failed: %v", err)
	}
	if got := f.fx.observed(); got != observed+1 {
		t.Fatalf("saving a token did not check the old recovery at once: %d observes, want %d", got, observed+1)
	}
	got := f.current()
	if got.Decision != nil {
		t.Fatalf("the old recovery did not clear after saving a token: %+v", got.Decision)
	}
}

func TestSavingASecretRetriesTheForge(t *testing.T) {
	s, f := testSecretsServer(t)
	x := newResilienceFixture(t, failFor(unauthorizedError()))
	resilienceItem(t, x.s, "plan", nil)
	x.tick(t)
	if _, ok := x.c.tokenRefusal("repo"); !ok {
		t.Fatal("the refusal was not recorded")
	}
	f.factory = x.c
	rec := doReq(t, s, http.MethodPut, "/api/secrets/vault:git/github", map[string]string{"value": "ghp_new"}, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if _, ok := x.c.tokenRefusal("repo"); ok {
		t.Fatal("saving a secret left the refusal in place")
	}
}

func TestRegisteringARepositoryRetriesTheForge(t *testing.T) {
	s, f := testCredServer(t)
	x := newResilienceFixture(t, failFor(unauthorizedError()))
	resilienceItem(t, x.s, "plan", nil)
	x.tick(t)
	if _, ok := x.c.tokenRefusal("repo"); !ok {
		t.Fatal("the refusal was not recorded")
	}
	f.factory = x.c
	rec := doReq(t, s, http.MethodPost, "/api/repos", map[string]any{"id": "r1", "url": "https://github.com/a/b.git", "forge": "github"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/repos = %d %s", rec.Code, rec.Body)
	}
	if _, ok := x.c.tokenRefusal("repo"); ok {
		t.Fatal("registering a repository left the refusal in place")
	}
}
