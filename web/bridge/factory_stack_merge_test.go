package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// stackMergeItem creates one approved, ready item with its own delivery pull
// request linked, so the stack merge rules can be exercised without a forge.
func stackMergeItem(t *testing.T, s *FactoryStore, now time.Time, title string, number int, rank string, needs ...string) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + title
	req.Title = title
	req.Config.TargetBranch = "main"
	req.Needs = needs
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	pr := reviewedPR(number)
	pr.HeadSHA = fmt.Sprintf("head-%s", title)
	pr.HeadRef = "marshal/factory/" + created.ID
	saved, err := s.Update(created.ID, "ready-"+title, created.Version, json.RawMessage(`{"kind":"ready"}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.ApprovedAt = now
		dst.Rank = rank
		dst.BaseSHA = "base"
		dst.State = "ready"
		dst.PRs = []FactoryPR{pr}
		completion := factoryCompletionOf(*dst)
		completion.Links = []FactoryPRLink{{RepoID: "repo", PR: pr, Origin: "factory", ObservedAt: now, Fresh: true}}
		dst.Completion = &completion
		return nil
	}, now)
	if err != nil {
		t.Fatalf("ready %s: %v", title, err)
	}
	return saved
}

// stackMergeStore opens an empty journal and its clock.
func stackMergeStore(t *testing.T) (*FactoryStore, time.Time) {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
}

// stackMergeController builds a controller over the store with the given forge.
func stackMergeController(s *FactoryStore, forge *batchForge, now time.Time) *FactoryController {
	c := batchController(s, forge, forge, func() time.Time { return now })
	c.admitAfterRecovery()
	return c
}

// stackMergeFixture opens a store and a controller over it.
func stackMergeFixture(t *testing.T) (*FactoryStore, *FactoryController, time.Time) {
	t.Helper()
	s, now := stackMergeStore(t)
	c := stackMergeController(s, &batchForge{prs: map[int]FactoryPR{}}, now)
	return s, c, now
}

// stackForge answers pull requests at the identity each ready item stands on.
func stackMergeForge(items ...FactoryItem) *batchForge {
	prs := map[int]FactoryPR{}
	for _, it := range items {
		pr := factoryStackItemPR(it)
		prs[pr.Number] = pr
	}
	return &batchForge{prs: prs}
}

// stackEffectsAfter seeds one item with an anchor step and the steps that
// followed a press, so the step rules can be exercised without a worker.
func stackEffectsAfter(t *testing.T, s *FactoryStore, id string, now time.Time, after ...FactoryEffect) FactoryItem {
	t.Helper()
	current := currentItem(t, s, id)
	effects := append([]FactoryEffect{{ID: "anchor", Kind: "set_ready", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true}}}, after...)
	saved, err := s.Update(id, fmt.Sprintf("effects-%s-%d", id, current.Version), current.Version, json.RawMessage(`{"effects":true}`), func(dst *FactoryItem) error {
		dst.Effects = effects
		if dst.Completion != nil && dst.Completion.Stack != nil {
			dst.Completion.Stack.AfterEffect = "anchor"
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// stackMergeRequest builds the request a press sends for the named items, in
// the order given, at their current versions and heads.
func stackMergeRequest(t *testing.T, s *FactoryStore, requestID string, items ...FactoryItem) FactoryStackMergeRequest {
	t.Helper()
	out := FactoryStackMergeRequest{RequestID: requestID, Strategy: "squash"}
	for _, it := range items {
		current, err := s.Get(it.ID)
		if err != nil {
			t.Fatal(err)
		}
		out.Items = append(out.Items, FactoryStackMergeEntry{
			ItemID:          current.ID,
			ExpectedVersion: current.Version,
			HeadSHA:         factoryStackItemPR(current).HeadSHA,
		})
	}
	return out
}

// previewIDs answers the preview's row ids in order.
func previewIDs(p FactoryStackPreview) []string {
	out := make([]string, 0, len(p.Rows))
	for _, r := range p.Rows {
		out = append(out, r.ItemID)
	}
	return out
}

func TestStackPreviewOrdersNeedsFirst(t *testing.T) {
	s, c, now := stackMergeFixture(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	d := stackMergeItem(t, s, now, "c", 3, "r3", b.ID)
	for name, root := range map[string]FactoryItem{"top": d, "middle": b, "bottom": a} {
		preview, err := c.factoryStackPreview(root.ID)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := []string{a.ID, b.ID, d.ID}
		got := previewIDs(preview)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("%s preview order = %v, want %v", name, got, want)
		}
		if preview.Blocked != "" {
			t.Fatalf("%s preview blocked: %q", name, preview.Blocked)
		}
	}
}

func TestStackPreviewNamesWhatBlocks(t *testing.T) {
	failure := &FactoryCI{HeadSHA: "head-a", Complete: true, ObservedAt: time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC), Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check"}, SHA: "head-a", Status: "completed", Conclusion: "failure"}}}
	cases := []struct {
		name   string
		mutate func(t *testing.T, s *FactoryStore, now time.Time, a, b FactoryItem)
		root   func(a, b FactoryItem) string
		want   string
	}{
		{
			name: "not ready",
			mutate: func(t *testing.T, s *FactoryStore, now time.Time, a, b FactoryItem) {
				mustUpdate(t, s, a.ID, now, func(dst *FactoryItem) { dst.State = "implementing" })
			},
			root: func(a, b FactoryItem) string { return b.ID },
			want: "not ready",
		},
		{
			name: "held",
			mutate: func(t *testing.T, s *FactoryStore, now time.Time, a, b FactoryItem) {
				mustUpdate(t, s, a.ID, now, func(dst *FactoryItem) {
					dst.Hold = &FactoryItemHold{ID: "h", State: contract.FactoryHoldInForce, Owner: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}, Reason: "busy", Since: now}
				})
			},
			root: func(a, b FactoryItem) string { return b.ID },
			want: "held",
		},
		{
			name: "decision",
			mutate: func(t *testing.T, s *FactoryStore, now time.Time, a, b FactoryItem) {
				mustUpdate(t, s, a.ID, now, func(dst *FactoryItem) {
					dst.Decision = &FactoryDecision{ID: "d", Kind: "question", Question: "why?", Reason: "why?", CreatedAt: now}
				})
			},
			root: func(a, b FactoryItem) string { return b.ID },
			want: "question",
		},
		{
			name: "active batch",
			mutate: func(t *testing.T, s *FactoryStore, now time.Time, a, b FactoryItem) {
				mustUpdate(t, s, a.ID, now, func(dst *FactoryItem) {
					completion := factoryCompletionOf(*dst)
					completion.Batch = &FactoryMergeBatch{ID: "batch", RequestID: "r", State: "active", Steps: []FactoryMergeStep{{RepoID: "repo", Number: 1, NodeID: "node-1", HeadSHA: "head-a", BaseRef: "main", Strategy: "squash", State: "unattempted"}}}
					dst.Completion = &completion
				})
			},
			root: func(a, b FactoryItem) string { return b.ID },
			want: "active merge",
		},
		{
			name: "open approval",
			mutate: func(t *testing.T, s *FactoryStore, now time.Time, a, b FactoryItem) {
				mustUpdate(t, s, a.ID, now, func(dst *FactoryItem) {
					completion := factoryCompletionOf(*dst)
					completion.Stack = &FactoryStackMerge{ID: "s", State: FactoryStackMergeWaiting}
					dst.Completion = &completion
				})
			},
			root: func(a, b FactoryItem) string { return b.ID },
			want: "stack merge",
		},
		{
			name: "failed check",
			mutate: func(t *testing.T, s *FactoryStore, now time.Time, a, b FactoryItem) {
				mustUpdate(t, s, a.ID, now, func(dst *FactoryItem) {
					dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-a", CI: failure}}
				})
			},
			root: func(a, b FactoryItem) string { return b.ID },
			want: "checks failed",
		},
		{
			name: "foreign link",
			mutate: func(t *testing.T, s *FactoryStore, now time.Time, a, b FactoryItem) {
				mustUpdate(t, s, a.ID, now, func(dst *FactoryItem) {
					completion := factoryCompletionOf(*dst)
					completion.Links = append(completion.Links, FactoryPRLink{RepoID: "repo", PR: reviewedPR(99), Origin: "user", ObservedAt: now, Fresh: true})
					dst.Completion = &completion
				})
			},
			root: func(a, b FactoryItem) string { return b.ID },
			want: "not its own",
		},
		{
			name: "another project",
			mutate: func(t *testing.T, s *FactoryStore, now time.Time, a, b FactoryItem) {
				mustUpdate(t, s, b.ID, now, func(dst *FactoryItem) { dst.ProjectRoot = "/other" })
			},
			root: func(a, b FactoryItem) string { return a.ID },
			want: "another project",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, c, now := stackMergeFixture(t)
			a := stackMergeItem(t, s, now, "a", 1, "r1")
			b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
			tc.mutate(t, s, now, a, b)
			preview, err := c.factoryStackPreview(tc.root(a, b))
			if err != nil {
				t.Fatal(err)
			}
			blocked := ""
			for _, r := range preview.Rows {
				if strings.Contains(r.Blocked, tc.want) {
					blocked = r.Blocked
				}
			}
			if blocked == "" {
				t.Fatalf("no row was blocked with %q: %+v", tc.want, preview.Rows)
			}
			if preview.Blocked == "" {
				t.Fatalf("the stack was not blocked: %+v", preview.Rows)
			}
		})
	}
}

func TestStackPreviewLeavesOutAnotherNeed(t *testing.T) {
	s, c, now := stackMergeFixture(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2")
	d := stackMergeItem(t, s, now, "c", 3, "r3", a.ID, b.ID)
	preview, err := c.factoryStackPreview(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := previewIDs(preview)
	if len(got) != 1 || got[0] != a.ID {
		t.Fatalf("preview from a included %v, want only a", got)
	}
	whole, err := c.factoryStackPreview(d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(whole.Rows) != 3 {
		t.Fatalf("preview from c had %d rows, want 3", len(whole.Rows))
	}
}

func TestStackApprovalWritesEveryItem(t *testing.T) {
	s, c, now := stackMergeFixture(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	req := stackMergeRequest(t, s, "req-1", a, b)
	answer, err := c.AuthorizeStackMerge(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	if answer.ID != "stack-req-1" || len(answer.Items) != 2 {
		t.Fatalf("answer = %+v", answer)
	}
	savedA := currentItem(t, s, a.ID)
	savedB := currentItem(t, s, b.ID)
	if savedA.Completion == nil || savedA.Completion.Batch == nil || savedA.Completion.Batch.State != "active" {
		t.Fatalf("first item has no active batch: %+v", savedA.Completion)
	}
	if savedA.Completion.Stack == nil || savedA.Completion.Stack.State != FactoryStackMergeMerging {
		t.Fatalf("first item's stack state = %+v", savedA.Completion.Stack)
	}
	if savedB.Completion.Batch != nil {
		t.Fatalf("second item has a batch of its own: %+v", savedB.Completion.Batch)
	}
	if savedB.Completion.Stack == nil || savedB.Completion.Stack.State != FactoryStackMergeWaiting {
		t.Fatalf("second item's stack state = %+v", savedB.Completion.Stack)
	}
	if savedA.Completion.Stack.ID != savedB.Completion.Stack.ID || len(savedB.Completion.Stack.Items) != 2 {
		t.Fatalf("the copies disagree: %+v %+v", savedA.Completion.Stack, savedB.Completion.Stack)
	}
	if !hasHistoryKind(savedA, factoryEventStackApproved) || !hasHistoryKind(savedB, factoryEventStackApproved) {
		t.Fatalf("the approval is not in both histories")
	}
	if len(savedA.Completion.Batch.Steps) != 1 || savedA.Completion.Batch.Steps[0].Number != 1 {
		t.Fatalf("the batch does not merge the first item's pull request: %+v", savedA.Completion.Batch)
	}
}

func TestStackApprovalRefusals(t *testing.T) {
	s, c, now := stackMergeFixture(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	d := stackMergeItem(t, s, now, "c", 3, "r3", b.ID)
	cases := []struct {
		name string
		req  FactoryStackMergeRequest
		want string
	}{
		{
			name: "one item",
			req:  stackMergeRequest(t, s, "r-one", a),
			want: "two items",
		},
		{
			name: "need left out",
			req:  stackMergeRequest(t, s, "r-left", a, d),
			want: "b",
		},
		{
			name: "wrong order",
			req:  stackMergeRequest(t, s, "r-order", b, a),
			want: "after its need",
		},
		{
			name: "old version",
			req: func() FactoryStackMergeRequest {
				r := stackMergeRequest(t, s, "r-version", a, b)
				r.Items[1].ExpectedVersion = 1
				return r
			}(),
			want: "b changed",
		},
		{
			name: "another head",
			req: func() FactoryStackMergeRequest {
				r := stackMergeRequest(t, s, "r-head", a, b)
				r.Items[1].HeadSHA = "some-other-head"
				return r
			}(),
			want: "b changed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.AuthorizeStackMerge(tc.req, nil)
			if err == nil {
				t.Fatalf("the approval was accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to name %q", err, tc.want)
			}
		})
	}
}

func TestStackApprovalThatFailsStartsNothing(t *testing.T) {
	s, c, now := stackMergeFixture(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	// The first item's links are gone, so its merge authorization fails after
	// the waiting item has already been written.
	mustUpdate(t, s, a.ID, now, func(dst *FactoryItem) {
		completion := factoryCompletionOf(*dst)
		completion.Links = nil
		dst.Completion = &completion
	})
	req := stackMergeRequest(t, s, "req-fail", a, b)
	if _, err := c.AuthorizeStackMerge(req, nil); err == nil {
		t.Fatal("the approval was accepted")
	}
	savedA := currentItem(t, s, a.ID)
	savedB := currentItem(t, s, b.ID)
	if savedA.Completion.Batch != nil {
		t.Fatalf("a batch exists after a failed start: %+v", savedA.Completion.Batch)
	}
	if savedB.Completion.Stack == nil || savedB.Completion.Stack.State != FactoryStackMergeStopped {
		t.Fatalf("the written item was not stopped: %+v", savedB.Completion.Stack)
	}
	if want := "The stack was not started: a changed."; savedB.Completion.Stack.Reason != want {
		t.Fatalf("stop reason = %q, want %q", savedB.Completion.Stack.Reason, want)
	}
}

func TestStackApprovalRepeated(t *testing.T) {
	s, c, now := stackMergeFixture(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	req := stackMergeRequest(t, s, "req-again", a, b)
	first, err := c.AuthorizeStackMerge(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	beforeA := currentItem(t, s, a.ID)
	beforeB := currentItem(t, s, b.ID)
	second, err := c.AuthorizeStackMerge(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	afterA := currentItem(t, s, a.ID)
	afterB := currentItem(t, s, b.ID)
	if first.ID != second.ID || len(second.Items) != 2 {
		t.Fatalf("second answer = %+v", second)
	}
	if afterA.Version != beforeA.Version || afterB.Version != beforeB.Version {
		t.Fatalf("the repeated request wrote: %d→%d, %d→%d", beforeA.Version, afterA.Version, beforeB.Version, afterB.Version)
	}
}

func TestStackApprovalRetryAfterAFailedStart(t *testing.T) {
	s, c, now := stackMergeFixture(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	req := stackMergeRequest(t, s, "req-retry", a, b)
	id := "stack-req-retry"
	// An earlier attempt wrote the waiting item and then failed before writing
	// the first item; its cleanup stopped the waiting item.
	raw, _ := json.Marshal(map[string]any{"kind": factoryEventStackApproved, "stack": id, "version": req.Items[1].ExpectedVersion})
	if _, err := s.UpdateWithView(b.ID, "req-retry-2", req.Items[1].ExpectedVersion, raw, func(dst *FactoryItem, _ factoryItemView, _ factoryItems) error {
		completion := factoryCompletionOf(*dst)
		completion.Stack = factoryStackMergeRecord(id, "tester", req.Strategy, factoryStackMergeItems([]FactoryItem{a, b}), factoryStackMergeRevision(*dst), factoryStackMergeAfterEffect(*dst), FactoryStackMergeWaiting, now)
		dst.Completion = &completion
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, s, b.ID, now, func(dst *FactoryItem) {
		completion := factoryCompletionOf(*dst)
		completion.Stack.State = FactoryStackMergeStopped
		completion.Stack.Reason = "The stack was not started: a changed."
		dst.Completion = &completion
	})
	if _, err := c.AuthorizeStackMerge(req, nil); err == nil {
		t.Fatal("the retried approval was accepted")
	} else if !strings.Contains(err.Error(), b.Title) {
		t.Fatalf("error = %q, want it to name %s", err, b.Title)
	}
	savedA := currentItem(t, s, a.ID)
	if savedA.Completion.Batch != nil {
		t.Fatalf("a batch exists after the refused retry: %+v", savedA.Completion.Batch)
	}
}

func mustUpdate(t *testing.T, s *FactoryStore, id string, now time.Time, mutate func(*FactoryItem)) FactoryItem {
	t.Helper()
	current := currentItem(t, s, id)
	saved, err := s.Update(id, fmt.Sprintf("mutate-%s-%d", id, current.Version), current.Version, json.RawMessage(`{"mutate":true}`), func(dst *FactoryItem) error {
		mutate(dst)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func hasHistoryKind(i FactoryItem, kind string) bool {
	for _, ev := range i.History {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

// stackStepItem builds an in-memory waiting item and its view, for the pure
// step rules.
func stackStepItem(item, prev FactoryItem) factoryItemView {
	return func(id string) (FactoryItem, bool) {
		if id == item.ID {
			return item, true
		}
		if id == prev.ID {
			return prev, true
		}
		return FactoryItem{}, false
	}
}

// waitingApproval shapes item as a waiting member of a stack whose previous
// item is prev, merged, with the same approval.
func waitingApproval(item, prev FactoryItem, id string) (FactoryItem, FactoryItem) {
	pr := reviewedPR(2)
	pr.HeadSHA = "head-b"
	item.PRs = []FactoryPR{pr}
	prevPR := reviewedPR(1)
	prevPR.HeadSHA = "head-a"
	prev.PRs = []FactoryPR{prevPR}
	prev.Stack = nil
	prevApprovals := []FactoryStackMergeItem{{ItemID: prev.ID, Title: prev.Title, Number: 1}, {ItemID: item.ID, Title: item.Title, Number: 2}}
	prev.Completion = &FactoryCompletion{Stack: &FactoryStackMerge{ID: id, Strategy: "squash", Items: prevApprovals, Revision: 1, State: FactoryStackMergeMerged}}
	item.Completion = &FactoryCompletion{Stack: &FactoryStackMerge{ID: id, Strategy: "squash", Items: prevApprovals, Revision: 1, State: FactoryStackMergeWaiting}}
	return item, prev
}

func TestStackMergeGoesOnAfterACleanRebase(t *testing.T) {
	s, now := stackMergeStore(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	forge := stackMergeForge(a, b)
	c := stackMergeController(s, forge, now)
	b = stackEffectsAfter(t, s, b.ID, now, FactoryEffect{ID: "restack", Kind: "restack", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true, HeadSHA: "head-b", Report: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-b"}}})
	if _, err := c.AuthorizeStackMerge(stackMergeRequest(t, s, "req-1", a, b), nil); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 6; n++ {
		if err := c.advanceStackMerges(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := c.advanceCompletionBatches(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(forge.merges) != 2 {
		t.Fatalf("merges = %d, want 2: %+v", len(forge.merges), forge.merges)
	}
	seen := map[int]int{}
	for _, m := range forge.merges {
		seen[m.Number]++
	}
	if seen[1] != 1 || seen[2] != 1 {
		t.Fatalf("each pull request should merge once: %v", seen)
	}
	if got := currentItem(t, s, a.ID).Completion.Stack.State; got != FactoryStackMergeMerged {
		t.Fatalf("first stack state = %s", got)
	}
	if got := currentItem(t, s, b.ID).Completion.Stack.State; got != FactoryStackMergeMerged {
		t.Fatalf("second stack state = %s", got)
	}
}

func TestStackMergeOfThree(t *testing.T) {
	s, now := stackMergeStore(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	d := stackMergeItem(t, s, now, "c", 3, "r3", b.ID)
	forge := stackMergeForge(a, b, d)
	c := stackMergeController(s, forge, now)
	if _, err := c.AuthorizeStackMerge(stackMergeRequest(t, s, "req-three", a, b, d), nil); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 12; n++ {
		if err := c.advanceStackMerges(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := c.advanceCompletionBatches(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(forge.merges) != 3 {
		t.Fatalf("merges = %d, want 3", len(forge.merges))
	}
	order := []int{forge.merges[0].Number, forge.merges[1].Number, forge.merges[2].Number}
	if strings.Trim(fmt.Sprint(order), "[]") != "1 2 3" {
		t.Fatalf("merge order = %v, want 1 2 3", order)
	}
}

func TestStackMergeWaitsForChecks(t *testing.T) {
	item := FactoryItem{ID: "b", Title: "b", State: "ready", Effects: []FactoryEffect{
		{ID: "anchor", Kind: "set_ready", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true}},
		{ID: "draft", Kind: "set_draft", Status: "dispatched"},
	}}
	prev := FactoryItem{ID: "a", Title: "a", State: "closed"}
	item, prev = waitingApproval(item, prev, "stack-1")
	item.Completion.Stack.AfterEffect = "anchor"
	item.Approvals = []FactoryApproval{{Revision: 1}}
	prev.Completion.Stack.Revision = 1
	head, ok, reason := factoryStackMergeStep(stackStepItem(item, prev), item)
	if head != "" || ok || reason != "" {
		t.Fatalf("an open step should wait, got head=%q ok=%v reason=%q", head, ok, reason)
	}
	item.Effects[1].Status = "completed"
	item.Effects[1].Outcome = &FactoryOutcome{Confirmed: true}
	head, ok, reason = factoryStackMergeStep(stackStepItem(item, prev), item)
	if !ok || head != "head-b" || reason != "" {
		t.Fatalf("after the rebase completed: head=%q ok=%v reason=%q", head, ok, reason)
	}
}

func TestStackMergeStops(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*FactoryItem, *FactoryItem)
		want   string
	}{
		{
			name: "changed rebase",
			mutate: func(item, prev *FactoryItem) {
				item.Effects = append(item.Effects, FactoryEffect{ID: "restack", Kind: "restack", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true, HeadSHA: "head-b"}})
			},
			want: "The rebase changed what was reviewed",
		},
		{
			name: "conflict",
			mutate: func(item, prev *FactoryItem) {
				item.Effects = append(item.Effects, FactoryEffect{ID: "restack", Kind: "restack", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true, Error: "merging main conflicts in a.go"}})
			},
			want: "It needed more work",
		},
		{
			name: "question",
			mutate: func(item, prev *FactoryItem) {
				item.Decision = &FactoryDecision{ID: "d", Kind: "question", Question: "why?", Reason: "why?"}
			},
			want: "question",
		},
		{
			name: "hold",
			mutate: func(item, prev *FactoryItem) {
				item.Hold = &FactoryItemHold{ID: "h", State: contract.FactoryHoldInForce, Owner: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}, Reason: "busy"}
			},
			want: "held",
		},
		{
			name: "new revision",
			mutate: func(item, prev *FactoryItem) {
				item.Approvals = []FactoryApproval{{Revision: 1}, {Revision: 2}}
				item.Completion.Stack.Revision = 1
			},
			want: "approved revision changed",
		},
		{
			name: "repair round",
			mutate: func(item, prev *FactoryItem) {
				item.Effects = append(item.Effects, FactoryEffect{ID: "review", Kind: "review", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true}})
			},
			want: "It needed more work",
		},
		{
			name: "scope lost",
			mutate: func(item, prev *FactoryItem) {
				item.Completion.Stack.AfterEffect = "gone"
			},
			want: "gone",
		},
		{
			name: "previous stopped",
			mutate: func(item, prev *FactoryItem) {
				prev.Completion.Stack.State = FactoryStackMergeStopped
				prev.Completion.Stack.Reason = "The rebase changed what was reviewed"
			},
			want: "a stopped",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := FactoryItem{ID: "b", Title: "b", State: "ready"}
			prev := FactoryItem{ID: "a", Title: "a", State: "closed"}
			item, prev = waitingApproval(item, prev, "stack-1")
			item.Approvals = []FactoryApproval{{Revision: 1}}
			prev.Approvals = []FactoryApproval{{Revision: 1}}
			item.Completion.Stack.AfterEffect = "anchor"
			item.Effects = []FactoryEffect{{ID: "anchor", Kind: "set_ready", Status: "completed", Outcome: &FactoryOutcome{Confirmed: true}}}
			tc.mutate(&item, &prev)
			_, ok, reason := factoryStackMergeStep(stackStepItem(item, prev), item)
			if ok || reason == "" {
				t.Fatalf("step = ok %v reason %q, want a stop", ok, reason)
			}
			if !strings.Contains(reason, tc.want) {
				t.Fatalf("reason = %q, want it to name %q", reason, tc.want)
			}
		})
	}
}

func TestStackMergeStopEndsTheRest(t *testing.T) {
	s, now := stackMergeStore(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	d := stackMergeItem(t, s, now, "c", 3, "r3", b.ID)
	forge := stackMergeForge(a, b, d)
	c := stackMergeController(s, forge, now)
	if _, err := c.AuthorizeStackMerge(stackMergeRequest(t, s, "req-stop", a, b, d), nil); err != nil {
		t.Fatal(err)
	}
	// Let the first merge complete, then hold the second so it stops.
	if err := c.advanceCompletionBatches(context.Background()); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, s, b.ID, now, func(dst *FactoryItem) {
		dst.Hold = &FactoryItemHold{ID: "h", State: contract.FactoryHoldInForce, Owner: contract.Actor{Kind: contract.ActorPerson, Name: "alice"}, Reason: "busy"}
	})
	if err := c.advanceStackMerges(context.Background()); err != nil {
		t.Fatal(err)
	}
	savedB := currentItem(t, s, b.ID)
	savedC := currentItem(t, s, d.ID)
	if savedB.Completion.Stack.State != FactoryStackMergeStopped {
		t.Fatalf("second item = %+v, want stopped", savedB.Completion.Stack)
	}
	if savedC.Completion.Stack.State != FactoryStackMergeStopped {
		t.Fatalf("third item = %+v, want stopped", savedC.Completion.Stack)
	}
	if !strings.Contains(savedC.Completion.Stack.Reason, savedB.Title) {
		t.Fatalf("third item's reason %q does not name %q", savedC.Completion.Stack.Reason, savedB.Title)
	}
}

func TestStackMergeSurvivesARestart(t *testing.T) {
	s, now := stackMergeStore(t)
	a := stackMergeItem(t, s, now, "a", 1, "r1")
	b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
	forge := stackMergeForge(a, b)
	c := stackMergeController(s, forge, now)
	if _, err := c.AuthorizeStackMerge(stackMergeRequest(t, s, "req-restart", a, b), nil); err != nil {
		t.Fatal(err)
	}
	if err := c.advanceCompletionBatches(context.Background()); err != nil {
		t.Fatal(err)
	}
	// A fresh controller over the same journal continues the approval.
	restarted := stackMergeController(s, forge, now)
	for n := 0; n < 8; n++ {
		if err := restarted.advanceStackMerges(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := restarted.advanceCompletionBatches(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[int]int{}
	for _, m := range forge.merges {
		seen[m.Number]++
	}
	if seen[1] != 1 || seen[2] != 1 {
		t.Fatalf("each pull request should merge once across a restart: %v", seen)
	}
}

func TestStackMergeUnfinishedApproval(t *testing.T) {
	item := FactoryItem{ID: "b", Title: "b", State: "ready", Approvals: []FactoryApproval{{Revision: 1}}}
	prev := FactoryItem{ID: "a", Title: "a", State: "ready"}
	item, prev = waitingApproval(item, prev, "stack-1")
	prev.Completion = nil // the first item's write never landed
	_, ok, reason := factoryStackMergeStep(stackStepItem(item, prev), item)
	if ok || reason == "" || !strings.Contains(reason, "a") {
		t.Fatalf("step = ok %v reason %q, want a stop naming a", ok, reason)
	}
}

func TestStackMergeCommandEndsIt(t *testing.T) {
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	item := FactoryItem{ID: "b", Title: "b", State: "ready"}
	prev := FactoryItem{ID: "a", Title: "a"}
	item, prev = waitingApproval(item, prev, "stack-1")
	factoryStopStackMerge(&item, "retry", now)
	if item.Completion.Stack.State != FactoryStackMergeStopped {
		t.Fatalf("retry left the stack %s", item.Completion.Stack.State)
	}
	if !strings.Contains(item.Completion.Stack.Reason, "retry, so the stack will not merge it by itself.") {
		t.Fatalf("retry reason = %q", item.Completion.Stack.Reason)
	}
	other := FactoryItem{ID: "c", Title: "c", State: "ready"}
	other, prev = waitingApproval(other, prev, "stack-1")
	factoryStopStackMerge(&other, "rank", now)
	if other.Completion.Stack.State != FactoryStackMergeWaiting {
		t.Fatalf("rank stopped the stack: %s", other.Completion.Stack.State)
	}
}

func TestStackMergeStopsWhenTheBatchStops(t *testing.T) {
	cases := []struct {
		name string
		ci   *FactoryCI
		merr error
	}{
		{name: "failed check", ci: &FactoryCI{HeadSHA: "head-a", Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check"}, SHA: "head-a", Status: "completed", Conclusion: "failure"}}}},
		{name: "forge refuses", merr: ErrFactoryMergeRejected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, now := stackMergeStore(t)
			a := stackMergeItem(t, s, now, "a", 1, "r1")
			b := stackMergeItem(t, s, now, "b", 2, "r2", a.ID)
			forge := stackMergeForge(a, b)
			forge.ci = tc.ci
			forge.mergeErr = tc.merr
			c := stackMergeController(s, forge, now)
			if _, err := c.AuthorizeStackMerge(stackMergeRequest(t, s, "req-batch-stop", a, b), nil); err != nil {
				t.Fatal(err)
			}
			if err := c.advanceCompletionBatches(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := c.advanceStackMerges(context.Background()); err != nil {
				t.Fatal(err)
			}
			savedA := currentItem(t, s, a.ID)
			savedB := currentItem(t, s, b.ID)
			if savedA.Completion.Stack.State != FactoryStackMergeStopped {
				t.Fatalf("first item = %+v, want stopped", savedA.Completion.Stack)
			}
			if savedA.Completion.Stack.Reason == "" {
				t.Fatalf("the stop carries no reason")
			}
			if savedB.Completion.Stack.State != FactoryStackMergeStopped {
				t.Fatalf("second item = %+v, want stopped", savedB.Completion.Stack)
			}
			if !strings.Contains(savedB.Completion.Stack.Reason, savedA.Title) {
				t.Fatalf("second reason %q does not name %q", savedB.Completion.Stack.Reason, savedA.Title)
			}
		})
	}
}

func TestStackMergeRoutes(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	a := stackMergeItem(t, f.store, now, "a", 1, "r1")
	b := stackMergeItem(t, f.store, now, "b", 2, "r2", a.ID)

	// Preview.
	rec := doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+a.ID+"/merge-stack", nil, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	var preview FactoryStackPreview
	decodeBody(t, rec, &preview)
	if len(preview.Rows) != 2 {
		t.Fatalf("preview rows = %d, want 2", len(preview.Rows))
	}

	// Press.
	req := stackMergeRequest(t, f.store, "req-route", a, b)
	rec = doReq(t, f.srv, http.MethodPost, "/api/factory/merge-stack", req, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("press: %d %s", rec.Code, rec.Body.String())
	}
	var answer FactoryStackMergeAnswer
	decodeBody(t, rec, &answer)
	if answer.ID != "stack-req-route" || len(answer.Items) != 2 {
		t.Fatalf("answer = %+v", answer)
	}
	savedA := currentItem(t, f.store, a.ID)
	if savedA.Completion == nil || savedA.Completion.Stack == nil || savedA.Completion.Stack.State != FactoryStackMergeMerging {
		t.Fatalf("first item after press = %+v", savedA.Completion)
	}

	// Stop.
	rec = doReq(t, f.srv, http.MethodPost, "/api/factory/merge-stack/stack-req-route/stop", nil, f.headers())
	if rec.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body.String())
	}
	savedB := currentItem(t, f.store, b.ID)
	if savedB.Completion.Stack.State != FactoryStackMergeStopped {
		t.Fatalf("second item after stop = %+v", savedB.Completion.Stack)
	}
}

func TestStackMergeRoutesRefuseAnAgent(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	a := stackMergeItem(t, f.store, now, "a", 1, "r1")
	b := stackMergeItem(t, f.store, now, "b", 2, "r2", a.ID)
	_, token := testAddClient(t, f.srv, MCPClient{ID: "agent-1"})
	agent := map[string]string{"Authorization": "Bearer " + token}

	// The preview is a person's read and an agent may still read it.
	rec := doReq(t, f.srv, http.MethodGet, "/api/factory/items/"+a.ID+"/merge-stack", nil, agent)
	if rec.Code != http.StatusOK {
		t.Fatalf("agent preview: %d %s", rec.Code, rec.Body.String())
	}
	req := stackMergeRequest(t, f.store, "req-agent", a, b)
	rec = doReq(t, f.srv, http.MethodPost, "/api/factory/merge-stack", req, agent)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("agent press: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, f.srv, http.MethodPost, "/api/factory/merge-stack/stack-1/stop", nil, agent)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("agent stop: %d %s", rec.Code, rec.Body.String())
	}
}

func TestStackMergeRouteErrors(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	a := stackMergeItem(t, f.store, now, "a", 1, "r1")
	b := stackMergeItem(t, f.store, now, "b", 2, "r2", a.ID)
	_ = b
	cases := []struct {
		name   string
		body   any
		status int
		want   string
	}{
		{
			name:   "one item",
			body:   stackMergeRequest(t, f.store, "r-one", a),
			status: http.StatusBadRequest,
			want:   "two items",
		},
		{
			name:   "no items",
			body:   FactoryStackMergeRequest{RequestID: "r-empty", Strategy: "squash", Items: []FactoryStackMergeEntry{}},
			status: http.StatusBadRequest,
			want:   "two items",
		},
		{
			name: "stale version",
			body: func() FactoryStackMergeRequest {
				r := stackMergeRequest(t, f.store, "r-stale", a, b)
				r.Items[1].ExpectedVersion = 1
				return r
			}(),
			status: http.StatusConflict,
			want:   "changed",
		},
		{
			name:   "malformed",
			body:   map[string]any{"requestId": "r-bad", "unknown": true},
			status: http.StatusBadRequest,
			want:   "malformed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doReq(t, f.srv, http.MethodPost, "/api/factory/merge-stack", tc.body, f.headers())
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			var body map[string]any
			decodeBody(t, rec, &body)
			errText, _ := body["error"].(string)
			if !strings.Contains(errText, tc.want) {
				t.Fatalf("error = %q, want it to name %q", errText, tc.want)
			}
		})
	}
}
