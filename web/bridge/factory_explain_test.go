package bridge

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// explainItem builds an item stopped on one decision, with the given history
// events after the decision was raised.
func explainItem(kind, reason string, history ...FactoryEvent) FactoryItem {
	i := loopItem()
	at := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	i.State = "needs_input"
	i.Decision = &FactoryDecision{ID: "decision-1", Kind: kind, Reason: reason, CreatedAt: at}
	i.History = append(i.History, FactoryEvent{At: at, Kind: kind, Message: reason})
	i.History = append(i.History, history...)
	return i
}

// explainView holds the given items as the journal a need_conflict decision
// reads its conflicting needs from.
func explainView(items ...FactoryItem) factoryItemView {
	return func(id string) (FactoryItem, bool) {
		for _, i := range items {
			if i.ID == id {
				return i, true
			}
		}
		return FactoryItem{}, false
	}
}

// explainKinds is each recommendation and alternative kind in the order given.
func explainKinds(actions []contract.FactoryExplainAction) []string {
	out := make([]string, 0, len(actions))
	for _, action := range actions {
		out = append(out, action.Kind)
	}
	return out
}

// TestFactoryExplain proves the stop told plainly for each decision kind: what
// happened, its cause, what the factory already tried, the one recommended
// action with the retry brief pre-filled, the alternatives with their
// consequences, and the raw reason kept as Detail. The 2026-12-21 reasons are
// the fixtures (disk exhaustion, request ceiling, a rebase's exit status and a
// need conflict with a moving need).
func TestFactoryExplain(t *testing.T) {
	need := FactoryItem{ID: "need-1", Title: "Parser rewrite", State: "implementing"}
	settled := FactoryItem{ID: "need-1", Title: "Parser rewrite", State: "ready"}
	moving := explainItem("need_conflict", "The need \"Parser rewrite\" (need-1) conflicts with this item's base. Drop the need or stop this item to go on.")
	moving.Decision.NeedIDs = []string{"need-1"}
	done := explainItem("need_conflict", "The need \"Parser rewrite\" (need-1) conflicts with this item's base. Drop the need or stop this item to go on.")
	done.Decision.NeedIDs = []string{"need-1"}
	recovery := explainItem("recovery", "factory effect outcome uncertain: the worker's report never arrived")
	converging := explainItem("not_converging", "should-fix and blocking per review: 1; still open: nil map dereference")
	converging.Rounds = []FactoryRound{reviewRound(1, []ReviewFinding{
		{Severity: "blocking", Title: "nil map dereference", Path: "web/bridge/a.go", Line: 42, Body: "dereference without a nil check"},
	}, nil)}

	cases := []struct {
		name        string
		item        FactoryItem
		actions     []string
		view        factoryItemView
		wantWhat    string
		wantCause   string
		wantRec     string
		wantWaiting string
		wantAlts    []string
		wantBrief   bool
		wantHistory []string
		wantConseq  map[string]string
	}{
		{
			name:      "disk exhaustion",
			item:      explainItem("worker_failed", "synthesizer reported an incomplete turn: no space left on device"),
			actions:   []string{"retry", "stop", "set_route"},
			wantWhat:  "The worker's turn ended without finishing.",
			wantCause: "environment",
			wantRec:   "retry",
			wantAlts:  []string{"stop", "set_route"},
			wantBrief: true,
			wantConseq: map[string]string{
				"stop":      "ends the item; its branch stays",
				"set_route": "changes the model for the next step",
			},
		},
		{
			name:      "request ceiling",
			item:      explainItem("worker_failed", "synthesizer reported an incomplete turn: request ceiling exceeded"),
			actions:   []string{"retry", "stop"},
			wantWhat:  "The worker's turn ended without finishing.",
			wantCause: "model",
			wantRec:   "retry",
			wantAlts:  []string{"stop"},
			wantBrief: true,
		},
		{
			name:      "rebase exit status",
			item:      explainItem("conflict", "rebase exited with status 1"),
			actions:   []string{"adopt_head", "retry", "stop"},
			wantWhat:  "The pull request changed outside the factory.",
			wantCause: "conflict",
			wantRec:   "adopt_head",
			wantAlts:  []string{"retry", "stop"},
		},
		{
			name:        "need conflict with a moving need",
			item:        moving,
			actions:     []string{"drop_need", "stop"},
			view:        explainView(need),
			wantWhat:    "Two of the work this item builds on conflict.",
			wantCause:   "conflict",
			wantWaiting: "waiting for Parser rewrite (implementing)",
			wantAlts:    []string{"drop_need", "stop"},
		},
		{
			name:      "need conflict whose need settled",
			item:      done,
			actions:   []string{"drop_need", "stop"},
			view:      explainView(settled),
			wantWhat:  "Two of the work this item builds on conflict.",
			wantCause: "conflict",
			wantRec:   "drop_need",
			wantAlts:  []string{"stop"},
		},
		{
			name:      "recovery",
			item:      recovery,
			actions:   []string{"reconcile", "stop", "recover"},
			wantWhat:  "A step's outcome couldn't be confirmed.",
			wantCause: "unknown",
			wantRec:   "reconcile",
			wantAlts:  []string{"stop", "recover"},
		},
		{
			name:      "not converging",
			item:      converging,
			actions:   []string{"retry", "stop", "set_route", "discard"},
			wantWhat:  "Reviews keep finding the same kind of problem.",
			wantCause: "code",
			wantRec:   "retry",
			wantAlts:  []string{"stop", "set_route", "discard"},
			wantBrief: true,
			wantConseq: map[string]string{
				"stop":      "ends the item; its branch stays",
				"set_route": "changes the model for the next step",
				"discard":   "throws the item away",
			},
		},
		{
			name:      "exhausted",
			item:      explainItem("exhausted", "implementation round allowance exhausted"),
			actions:   []string{"retry", "stop"},
			wantWhat:  "The item used all its rounds.",
			wantCause: "unknown",
			wantRec:   "retry",
			wantAlts:  []string{"stop"},
			wantBrief: true,
		},
		{
			name:      "question",
			item:      explainItem("question", "Which criteria should the plan meet?"),
			actions:   []string{"answer", "stop"},
			wantWhat:  "The worker asked a question.",
			wantCause: "plan",
			wantRec:   "answer",
			wantAlts:  []string{"stop"},
		},
		{
			name:      "disputed finding",
			item:      explainItem("finding_dispute", "The cache is bounded: the implementer says it is kept; the reviewer says it leaks"),
			actions:   []string{"answer", "stop"},
			wantWhat:  "The implementer and reviewer disagree about a finding.",
			wantCause: "conflict",
			wantRec:   "answer",
			wantAlts:  []string{"stop"},
		},
		{
			name:      "checks failed",
			item:      explainItem("ci_unavailable", "checks failed on the head it pushed"),
			actions:   []string{"retry", "stop", "accept"},
			wantWhat:  "The pull request's checks couldn't be confirmed.",
			wantCause: "code",
			wantRec:   "retry",
			wantAlts:  []string{"stop", "accept"},
			wantConseq: map[string]string{
				"stop":   "ends the item; its branch stays",
				"accept": "accepts the known findings and moves on",
			},
		},
		{
			name:      "merge cap",
			item:      explainItem("merge_cap", "main has moved 3 times; the conflict-merge cap is reached"),
			actions:   []string{"retry", "stop", "set_route"},
			wantWhat:  "The work used all the conflict merges it was allowed.",
			wantCause: "unknown",
			wantRec:   "retry",
			wantAlts:  []string{"stop", "set_route"},
		},
		{
			name:      "no progress",
			item:      explainItem("no_progress", "repair did not change the tracked tree"),
			actions:   []string{"retry", "stop"},
			wantWhat:  "A repair attempt changed nothing.",
			wantCause: "unknown",
			wantRec:   "retry",
			wantAlts:  []string{"stop"},
			wantBrief: true,
		},
		{
			name:      "need failed",
			item:      explainItem("need_failed", "the need Parser rewrite failed"),
			actions:   []string{"drop_need", "stop"},
			wantWhat:  "A need this item builds on failed.",
			wantCause: "unknown",
			wantRec:   "drop_need",
			wantAlts:  []string{"stop"},
		},
		{
			name:      "recommendation outside the admitted actions",
			item:      explainItem("worker_failed", "synthesizer reported an incomplete turn: no space left on device"),
			actions:   []string{"stop"},
			wantWhat:  "The worker's turn ended without finishing.",
			wantCause: "environment",
			wantAlts:  []string{"stop"},
		},
		{
			name:      "no admitted action",
			item:      explainItem("worker_failed", "synthesizer reported an incomplete turn: no space left on device"),
			actions:   nil,
			wantWhat:  "The worker's turn ended without finishing.",
			wantCause: "environment",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := factoryExplain(tc.item, tc.actions, tc.view)
			if got == nil {
				t.Fatalf("factoryExplain(%s) = nil, want an explain", tc.name)
			}
			if got.What != tc.wantWhat {
				t.Errorf("what = %q, want %q", got.What, tc.wantWhat)
			}
			if got.Cause != tc.wantCause {
				t.Errorf("cause = %q, want %q", got.Cause, tc.wantCause)
			}
			if got.Detail != tc.item.Decision.Reason {
				t.Errorf("detail = %q, want the raw reason %q", got.Detail, tc.item.Decision.Reason)
			}
			if got.Waiting != tc.wantWaiting {
				t.Errorf("waiting = %q, want %q", got.Waiting, tc.wantWaiting)
			}
			admitted := make(map[string]bool, len(tc.actions))
			for _, action := range tc.actions {
				admitted[action] = true
			}
			recommend := ""
			if got.Recommend != nil {
				recommend = got.Recommend.Kind
				if !admitted[recommend] {
					t.Errorf("recommend = %q, which the item does not admit (actions %v)", recommend, tc.actions)
				}
				if got.Recommend.Label == "" || got.Recommend.Consequence == "" {
					t.Errorf("recommend %q has no label or consequence: %+v", recommend, *got.Recommend)
				}
				if tc.wantBrief != (got.Recommend.Reason != "") {
					t.Errorf("recommend reason = %q, want a retry brief %v", got.Recommend.Reason, tc.wantBrief)
				}
				if tc.wantBrief && got.Recommend.Reason != factoryRetryBrief(tc.item) {
					t.Errorf("recommend reason = %q, want the retry brief %q", got.Recommend.Reason, factoryRetryBrief(tc.item))
				}
			}
			if recommend != tc.wantRec {
				t.Errorf("recommend = %q, want %q", recommend, tc.wantRec)
			}
			if got.Waiting != "" && got.Recommend != nil {
				t.Errorf("a waiting stop recommended %q", got.Recommend.Kind)
			}
			alts := explainKinds(got.Alternatives)
			if !reflect.DeepEqual(alts, tc.wantAlts) && !(len(alts) == 0 && len(tc.wantAlts) == 0) {
				t.Errorf("alternatives = %v, want %v", alts, tc.wantAlts)
			}
			for _, action := range got.Alternatives {
				if !admitted[action.Kind] {
					t.Errorf("alternative = %q, which the item does not admit (actions %v)", action.Kind, tc.actions)
				}
				if action.Kind == recommend {
					t.Errorf("alternative %q repeats the recommendation", action.Kind)
				}
				if action.Label == "" || action.Consequence == "" {
					t.Errorf("alternative %q has no label or consequence: %+v", action.Kind, action)
				}
			}
			for kind, want := range tc.wantConseq {
				found := false
				for _, action := range got.Alternatives {
					if action.Kind == kind {
						found = true
						if action.Consequence != want {
							t.Errorf("consequence of %s = %q, want %q", kind, action.Consequence, want)
						}
					}
				}
				if !found {
					t.Errorf("alternative %q is missing: %v", kind, alts)
				}
			}
			if len(tc.wantHistory) > 0 || tc.wantHistory == nil {
				// only checked where a case names the tried list
				if tc.wantHistory != nil && !reflect.DeepEqual(got.Tried, tc.wantHistory) {
					t.Errorf("tried = %v, want %v", got.Tried, tc.wantHistory)
				}
			}
		})
	}
}

// TestFactoryExplainTried proves the tried list: the automatic events a day
// before the decision are named, the newest five kept, an event older than that
// is left out, an event not marked automatic is left out, and a journal
// written before the Auto field still counts the kinds the factory
// auto-settle wrote.
func TestFactoryExplainTried(t *testing.T) {
	at := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	i := explainItem("worker_failed", "synthesizer reported an incomplete turn: no space left on device")
	i.Decision.CreatedAt = at
	old := FactoryEvent{At: at.Add(-25 * time.Hour), Kind: "stall_retry", Auto: true}
	person := FactoryEvent{At: at.Add(-time.Hour), Kind: "paused", Message: "held by a person"}
	i.History = append(i.History,
		old,
		FactoryEvent{At: at.Add(-3 * time.Hour), Kind: "stall_retry", Auto: true},
		FactoryEvent{At: at.Add(-2 * time.Hour), Kind: "auto_reconcile", Message: "checked again automatically", Auto: true},
		FactoryEvent{At: at.Add(-90 * time.Minute), Kind: "need_conflict_resolved"},
		person,
		FactoryEvent{At: at.Add(-30 * time.Minute), Kind: "escalation_grant", Auto: true},
		FactoryEvent{At: at.Add(-10 * time.Minute), Kind: "escalation_fallback", Auto: true},
		FactoryEvent{At: at.Add(-5 * time.Minute), Kind: "custom_followup", Message: "a later event", Auto: true},
	)
	got := factoryExplain(i, []string{"retry", "stop"}, nil).Tried
	want := []string{
		"checked again automatically",
		"the conflicting needs merged, so the question withdrew itself",
		"granted a guided round",
		"switched to the fallback route",
		"a later event",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tried = %v, want %v", got, want)
	}
}

// TestFactoryExplainWithoutDecision proves an item that holds no decision has
// nothing to explain.
func TestFactoryExplainWithoutDecision(t *testing.T) {
	i := loopItem()
	if got := factoryExplain(i, []string{"retry"}, nil); got != nil {
		t.Fatalf("an item with no decision explained %+v", *got)
	}
}

// TestFactoryCauseOf proves each cause is classified from its reason's words,
// and each conflict kind is a conflict whatever its reason says.
func TestFactoryCauseOf(t *testing.T) {
	cases := []struct {
		kind, reason, want string
	}{
		{"worker_failed", "synthesizer reported an incomplete turn: no space left on device", "environment"},
		{"worker_failed", "the worker reported ENOSPC", "environment"},
		{"worker_failed", "permission denied: /tmp/x", "environment"},
		{"worker_failed", "dial tcp: connection refused", "environment"},
		{"worker_failed", "lookup example.com: no such host", "environment"},
		{"worker_failed", "synthesizer reported an incomplete turn: request ceiling exceeded", "model"},
		{"worker_failed", "no stream activity from the provider for 5m", "model"},
		{"worker_failed", "provider's response was interrupted", "model"},
		{"worker_failed", "synthesizer reported an incomplete turn: rate limit", "model"},
		{"ci_unavailable", "forge api returned 503", "external"},
		{"ci_unavailable", "github is unreachable", "external"},
		{"ci_unavailable", "checks failed on the head", "code"},
		{"ci_unavailable", "ci failed on the pushed head", "code"},
		{"worker_failed", "the build failed: [build failed]", "code"},
		{"question", "Which criteria should the plan meet?", "plan"},
		{"question", "Which plan should the factory follow?", "plan"},
		{"worker_failed", "a provider quota was exceeded", "model"},
		// The bridge's own real reasons, which used to read as unknown.
		{"not_converging", "should-fix and blocking per review: 1; still open: nil map dereference", "code"},
		{"ci_unavailable", "CI evidence unavailable or blocked", "code"},
		{"worker_failed", "factory: malformed report: bad json", "model"},
		{"worker_failed", "read stream: context deadline exceeded", "model"},
		{"host_lost_pinned", "host box-1 is unreachable since 2026-12-21T09:00:00Z; the item is pinned to it, so it waits for a person to move or stop it", "environment"},
		{"worker_failed", "implement failed 3 times in a row with the same error", "code"},
		{"worker_failed", "round 1 has been resumed 4 times in a row without publishing anything", "code"},
		// The code a check reported wins over the forge it ran through and
		// over a plan word later in the sentence; a bare "plan" is no cause.
		{"ci_unavailable", "checks failed on github", "code"},
		{"question", "checks failed before the plan question", "code"},
		{"worker_failed", "the deployment plan was not applied", "unknown"},
		{"worker_failed", "something went wrong", "unknown"},
		{"worker_failed", "", "unknown"},
		{"need_conflict", "rebase exited with status 1", "conflict"},
		{"conflict", "rebase exited with status 1", "conflict"},
		{"finding_dispute", "the two sides disagree", "conflict"},
	}
	for _, tc := range cases {
		if got := factoryCauseOf(tc.kind, tc.reason); got != tc.want {
			t.Errorf("factoryCauseOf(%q, %q) = %q, want %q", tc.kind, tc.reason, got, tc.want)
		}
	}
}

// TestFactoryExplainNamesAnUnreadableRepository proves a repository_unreadable
// stop says the repository couldn't be read, not that a pull request's checks
// couldn't be confirmed: there is no pull request yet.
func TestFactoryExplainNamesAnUnreadableRepository(t *testing.T) {
	i := explainItem("ci_unavailable", factoryRepositoryUnreadablePrefix+"forge API returned 404")
	got := factoryExplain(i, []string{"retry", "stop"}, nil)
	if got == nil {
		t.Fatal("an unreadable repository explained nothing")
	}
	if got.What != "The item's repository couldn't be read." {
		t.Fatalf("what = %q", got.What)
	}
	if strings.Contains(strings.ToLower(got.What), "pull request") {
		t.Fatalf("what mentions a pull request: %q", got.What)
	}
}

// TestFactoryExplainConflictKindsOnlyFromActions proves every recommendation
// and alternative is an admitted action and the raw reason is never rewritten:
// the Detail is the decision's own words, unchanged.
func TestFactoryExplainConflictKindsOnlyFromActions(t *testing.T) {
	for _, kind := range []string{"recovery", "worker_failed", "not_converging", "exhausted", "need_conflict", "question", "conflict", "finding_dispute"} {
		i := explainItem(kind, "the item stopped")
		if got := factoryExplain(i, []string{"retry", "stop", "reconcile", "answer", "adopt_head", "drop_need"}, nil); got == nil {
			t.Fatalf("%s explained nothing", kind)
		} else if got.Detail != i.Decision.Reason {
			t.Errorf("%s detail = %q, want %q", kind, got.Detail, i.Decision.Reason)
		}
	}
}

// TestFactoryExplainWaitingForMissingNeed proves a need_conflict whose
// conflicting need the view no longer holds is the person's question: it
// recommends dropping the need rather than waiting for one it cannot name.
func TestFactoryExplainWaitingForMissingNeed(t *testing.T) {
	i := explainItem("need_conflict", "The needs conflict")
	i.Decision.NeedIDs = []string{"gone"}
	got := factoryExplain(i, []string{"drop_need", "stop"}, explainView())
	if got.Waiting != "" {
		t.Fatalf("waiting = %q, want none for a missing need", got.Waiting)
	}
	if got.Recommend == nil || got.Recommend.Kind != "drop_need" {
		t.Fatalf("recommend = %+v, want drop_need", got.Recommend)
	}
	if !strings.HasPrefix(got.What, "Two of the work") {
		t.Fatalf("what = %q", got.What)
	}
}

// TestStatusServesExplainForStoppedItem proves the status route carries the
// explain: a stopped item says what happened, its cause and the retry brief it
// recommends, the raw reason stays as Detail, and the recommendation is one of
// the actions the same status serves.
func TestStatusServesExplainForStoppedItem(t *testing.T) {
	srv, store := newStatusRouteServer(t)
	item := statusItem(t, store, "stopped", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "worker_failed", Reason: "synthesizer reported an incomplete turn: no space left on device"}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{{AgentID: "impl-" + dst.ID, Role: "implementer"}}
		dst.Effects = []FactoryEffect{{
			ID: "effect-implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "effect-implement"},
		}}
		return nil
	})
	resp := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("statuses answered %d %s", resp.Code, resp.Body.String())
	}
	var got FactoryStatuses
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, resp.Body.String())
	}
	st := got.Statuses[item.ID]
	if st.Explain == nil {
		t.Fatalf("a stopped item served no explain: %+v", st)
	}
	if st.Explain.What != "The worker's turn ended without finishing." {
		t.Errorf("what = %q", st.Explain.What)
	}
	if st.Explain.Cause != "environment" {
		t.Errorf("cause = %q, want environment", st.Explain.Cause)
	}
	if st.Explain.Detail != "synthesizer reported an incomplete turn: no space left on device" {
		t.Errorf("detail = %q, want the raw reason", st.Explain.Detail)
	}
	if st.Explain.Recommend == nil || st.Explain.Recommend.Kind != "retry" {
		t.Fatalf("recommend = %+v, want retry", st.Explain.Recommend)
	}
	if st.Explain.Recommend.Reason == "" {
		t.Errorf("the retry carried no brief: %+v", *st.Explain.Recommend)
	}
	admitted := false
	for _, action := range st.Actions {
		if action == st.Explain.Recommend.Kind {
			admitted = true
		}
	}
	if !admitted {
		t.Errorf("recommended %q is not among the status actions %v", st.Explain.Recommend.Kind, st.Actions)
	}
}

// TestStatusOmitsExplainWithoutDecision proves a running item has nothing to
// explain: its status carries no explain at all, not an empty one.
func TestStatusOmitsExplainWithoutDecision(t *testing.T) {
	srv, store := newStatusRouteServer(t)
	item := statusItem(t, store, "queued", func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	})
	resp := doReq(t, srv, http.MethodGet, "/api/factory/statuses", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("statuses answered %d %s", resp.Code, resp.Body.String())
	}
	var got FactoryStatuses
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode statuses: %v\n%s", err, resp.Body.String())
	}
	st, ok := got.Statuses[item.ID]
	if !ok {
		t.Fatalf("no status was served for the queued item: %+v", got)
	}
	if st.Explain != nil {
		t.Fatalf("an item with no decision served explain %+v", *st.Explain)
	}
	if strings.Contains(resp.Body.String(), `"explain"`) {
		t.Fatalf("the statuses body carried an explain: %s", resp.Body.String())
	}
}
