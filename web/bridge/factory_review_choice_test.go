package bridge

import (
	"errors"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func setReviewCommand(requestID string, skip bool) FactoryCommand {
	return FactoryCommand{
		Kind: "set_review", RequestID: requestID,
		Review: &FactoryReviewCommand{SkipIfClean: skip},
	}
}

func TestSetReviewRecordsThePersonsChoice(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "item", Title: "the item", State: "queued"}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}

	i := item
	if err := factoryApplyCommandFrom(&i, setReviewCommand("r1", true), p, false, nil, nil, nil, now); err != nil {
		t.Fatalf("set_review: %v", err)
	}
	if i.ReviewChoice == nil || !i.ReviewChoice.SkipIfClean {
		t.Fatalf("review choice = %+v, want skip if clean", i.ReviewChoice)
	}
	if i.ReviewChoice.By == nil || i.ReviewChoice.By.Name != "sam" {
		t.Fatalf("review choice by = %+v, want the person who chose", i.ReviewChoice.By)
	}
	if !i.ReviewChoice.At.Equal(now) {
		t.Fatalf("review choice at = %v, want %v", i.ReviewChoice.At, now)
	}
	last := i.History[len(i.History)-1]
	if last.Kind != "review_choice" {
		t.Fatalf("history kind = %q, want review_choice", last.Kind)
	}
}

func TestSetReviewRefusesAnAgent(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		p    *factoryPrincipal
	}{
		{"a client", &factoryPrincipal{ClientID: "c1", Action: "operate"}},
		{"a session", &factoryPrincipal{SessionID: "s1", Action: "operate"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			i := FactoryItem{ID: "item", Title: "the item", State: "queued"}
			err := factoryApplyCommandFrom(&i, setReviewCommand("r", true), tc.p, false, nil, nil, nil, now)
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("set_review by %s = %v, want a conflict", tc.name, err)
			}
			if i.ReviewChoice != nil {
				t.Fatalf("the refused command changed the item: %+v", i.ReviewChoice)
			}
		})
	}
}

func TestSetReviewRefusesAReadyItem(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	i := FactoryItem{ID: "item", Title: "the item", State: "ready"}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
	err := factoryApplyCommandFrom(&i, setReviewCommand("r", true), p, false, nil, nil, nil, now)
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("set_review on a ready item = %v, want a conflict", err)
	}
	if i.ReviewChoice != nil {
		t.Fatalf("the refused command changed the item: %+v", i.ReviewChoice)
	}
}

func TestSetReviewSurvivesAPlanChange(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	i := FactoryItem{ID: "item", Title: "the item", State: "draft"}
	p := &factoryPrincipal{Actor: contract.Actor{Kind: contract.ActorPerson, Name: "sam"}}
	if err := factoryApplyCommandFrom(&i, setReviewCommand("r1", true), p, false, nil, nil, nil, now); err != nil {
		t.Fatalf("set_review: %v", err)
	}
	if err := factoryApplyCommandFrom(&i, FactoryCommand{RequestID: "approve", Kind: "approve", ExpectedVersion: i.Version}, p, false, nil, nil, nil, now); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if len(i.Approvals) != 1 {
		t.Fatalf("approvals = %d, want one", len(i.Approvals))
	}
	if i.ReviewChoice == nil || !i.ReviewChoice.SkipIfClean {
		t.Fatalf("review choice after the new approval = %+v, want it kept", i.ReviewChoice)
	}
}
