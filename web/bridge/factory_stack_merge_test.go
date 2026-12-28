package bridge

import (
	"encoding/json"
	"fmt"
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

// stackMergeFixture opens a store and a controller over it.
func stackMergeFixture(t *testing.T) (*FactoryStore, *FactoryController, time.Time) {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	c := batchController(s, &batchForge{prs: map[int]FactoryPR{}}, nil, func() time.Time { return now })
	c.admitAfterRecovery()
	return s, c, now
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
