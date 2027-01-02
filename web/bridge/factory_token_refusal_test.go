package bridge

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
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
	b := resilienceItem(t, x.s, "plan-b", func(dst *FactoryItem) { dst.RepoID = "repo-b" })
	x.tick(t)
	if calls := x.f.observed(); calls != 2 {
		t.Fatalf("%d observations across two repositories, want 2", calls)
	}
	x.clock.advance(time.Minute)
	x.tick(t)
	if calls := x.f.observed(); calls != 3 {
		t.Fatalf("%d observations after one minute: the other repository was not read (%d)", calls, calls)
	}
	if got := x.item(t, a.ID); got.Decision != nil {
		t.Fatalf("the refused repository raised %+v", got.Decision)
	}
	if got := x.item(t, b.ID); got.Decision != nil {
		t.Fatalf("the other repository raised %+v", got.Decision)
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
