package bridge

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The admitted-actions fixtures. Each one is a journalled item in the state a
// stop card is drawn for, and the case below asserts the list the status serves
// for it: the command kinds the controller would accept now (factory-manager
// design D4, decision 1).

// actionStore opens a journal for the cases below and closes it with the test.
func actionStore(t *testing.T) *FactoryStore {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// actionWorker is the parked implementer a stopped item names.
func actionWorker(i FactoryItem) []FactoryWorker {
	return []FactoryWorker{{AgentID: "worker-" + i.ID, Role: "implementer", Parked: true}}
}

// recoveryItem is an item whose outcome is not known: the person may re-read it
// or attest that the worker stopped.
func recoveryItem(t *testing.T, s *FactoryStore, request string) FactoryItem {
	t.Helper()
	return statusItem(t, s, request, func(dst *FactoryItem) error {
		dst.State = "recovering"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "recovery", Reason: "implement outcome or worker ownership unconfirmed"}
		dst.Effects = []FactoryEffect{{
			ID: "implement-1", Kind: "implement", Status: "uncertain", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		}}
		dst.Workers = actionWorker(*dst)
		return nil
	})
}

// conflictItem is an item whose pull request's head is not the one the journal
// recorded: retry it, or adopt the head the forge reports as its own work.
func conflictItem(t *testing.T, s *FactoryStore, request string) FactoryItem {
	t.Helper()
	saved := statusItem(t, s, request, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "conflict", Reason: "the pull request's head is not the one the journal recorded"}
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec,
			PlanHash: factoryApprovalHash(dst.Draft.Plan, dst.Draft.Spec, dst.Draft.EditSnapshot), Config: dst.Draft.Config, ApprovedAt: time.Now().UTC(),
		}}
		dst.PRs = []FactoryPR{{Number: 7, NodeID: "node-7", HeadRef: dst.Branch, BaseRef: factoryPRBase(*dst), HeadSHA: "aaaa", State: "open"}}
		return nil
	})
	return saved
}

// questionItem is an item waiting on a reviewer's question, with the report
// that asked it.
func questionItem(t *testing.T, s *FactoryStore, request string) FactoryItem {
	t.Helper()
	return statusItem(t, s, request, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{
			ID: "decision-" + dst.ID, Kind: "question", Question: "is the design in the spec?",
			EffectID: "review-1",
		}
		dst.Effects = []FactoryEffect{{
			ID: "review-1", Kind: "review", Status: "completed", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "review-1", Report: &FactoryReport{Outcome: "needs_input", Question: dst.Decision.Question}},
		}}
		return nil
	})
}

// draftItem is a draft nothing has approved: it may be approved or thrown away.
func draftItem(t *testing.T, s *FactoryStore, request string) FactoryItem {
	t.Helper()
	return statusItem(t, s, request, nil)
}

// runningItem is an item with nothing stopped about it: the only run control
// that makes sense is to stop it.
func runningItem(t *testing.T, s *FactoryStore, request string) FactoryItem {
	t.Helper()
	return statusItem(t, s, request, func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Effects = []FactoryEffect{{
			ID: "implement-1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		}}
		return nil
	})
}

// TestActionsOfferDeliveryChoiceForADeliveryDecision proves the one item that
// admits a delivery choice is one stopped on the delivery decision a continued
// run raises, and that no other stop — a question, a recovery hold, a conflict,
// or no decision at all — offers it.
func TestActionsOfferDeliveryChoiceForADeliveryDecision(t *testing.T) {
	store := actionStore(t)
	delivery := statusItem(t, store, "delivery-decision", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-delivery", Kind: "delivery_decision", Reason: "the completion merged delivery pull request #12; decide what the continued run does next"}
		return nil
	})
	if got := actionsOf(t, store, delivery.ID); !factoryActionOffered(got, "delivery_choice") {
		t.Fatalf("a delivery decision offers %v, without the delivery choice", got)
	}
	for _, kind := range []string{"question", "recovery", "conflict"} {
		other := statusItem(t, store, "other-"+kind, func(dst *FactoryItem) error {
			dst.State = "needs_input"
			dst.Decision = &FactoryDecision{ID: "decision-" + kind, Kind: kind, Reason: "stopped"}
			return nil
		})
		if got := actionsOf(t, store, other.ID); factoryActionOffered(got, "delivery_choice") {
			t.Fatalf("a %s decision offers the delivery choice: %v", kind, got)
		}
	}
	plain := statusItem(t, store, "no-decision", func(dst *FactoryItem) error { return nil })
	if got := actionsOf(t, store, plain.ID); factoryActionOffered(got, "delivery_choice") {
		t.Fatalf("an item with no decision offers the delivery choice: %v", got)
	}
}

// TestDeliveryChoiceSummaryNamesTheChoice proves the confirmation a delivery
// choice asks for says what the person chose, beside the item it is chosen for.
func TestDeliveryChoiceSummaryNamesTheChoice(t *testing.T) {
	verb, noun := factoryActionWords("delivery_choice")
	if verb != "Choose what happens to the delivery for" || noun != "work items" {
		t.Fatalf("the delivery choice is said %q %q", verb, noun)
	}
	one := factoryActSummary("delivery_choice", []FactoryItem{{Title: "Retries"}}, factorySummaryArgs{Choice: "new_pr"})
	if !strings.Contains(one, "new_pr") || !strings.Contains(one, "*Retries*") {
		t.Fatalf("one item's summary = %q, want the choice and the item", one)
	}
	many := factoryActSummary("delivery_choice", []FactoryItem{{Title: "A"}, {Title: "B"}}, factorySummaryArgs{Choice: "finish"})
	if !strings.Contains(many, "2 work items") || !strings.Contains(many, "finish") {
		t.Fatalf("several items' summary = %q, want the count and the choice", many)
	}
}

// actionsOf is the list the status serves for one item, read through the
// interface a client reads it through rather than from the helper directly, so
// the test covers the route's own derivation.
func actionsOf(t *testing.T, store *FactoryStore, itemID string) []string {
	t.Helper()
	api := &factoryAPI{store: store}
	status, ok := api.Statuses(t.Context()).Statuses[itemID]
	if !ok {
		t.Fatalf("the status route serves no status for %s", itemID)
	}
	return status.Actions
}

func TestActionsForARecoveryDecision(t *testing.T) {
	store := actionStore(t)
	item := recoveryItem(t, store, "recovery")
	// An unknown outcome is re-read, the worker's stop can be attested, and the
	// item can be retried or stopped. It cannot be accepted (nothing is known
	// to accept), answered (nothing asked) or discarded (it ran). It can be
	// completed — declaring the outcome changes no run — and it has nothing to
	// merge, since it links no pull request.
	want := []string{"retry", "stop", "reconcile", "recover", "hold", "complete"}
	if got := actionsOf(t, store, item.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
}

func TestActionsForAConflictWithAPullRequest(t *testing.T) {
	store := actionStore(t)
	item := conflictItem(t, store, "conflict")
	want := []string{"retry", "stop", "close", "reconcile", "adopt_head", "set_route", "hold", "complete"}
	if got := actionsOf(t, store, item.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
	// A conflict with no pull request of the item's own has no head to adopt,
	// which is the one difference the pull request makes.
	other := statusItem(t, store, "conflict-no-pr", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "decision-" + dst.ID, Kind: "conflict", Reason: "the head is not the one the journal recorded"}
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec,
			PlanHash: factoryApprovalHash(dst.Draft.Plan, dst.Draft.Spec, dst.Draft.EditSnapshot), Config: dst.Draft.Config}}
		return nil
	})
	for _, action := range actionsOf(t, store, other.ID) {
		if action == "adopt_head" {
			t.Fatalf("a conflict with no pull request offered an adoption: %v", actionsOf(t, store, other.ID))
		}
	}
}

func TestActionsForAQuestion(t *testing.T) {
	store := actionStore(t)
	item := questionItem(t, store, "question")
	want := []string{"retry", "stop", "close", "reconcile", "hold", "answer", "complete"}
	if got := actionsOf(t, store, item.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
}

// TestActionsForAPausedItem proves a paused item is offered Resume and Close
// (factory pause and close D1, D3): the close is probed with the reason its
// command demands, so a client that offers only the served actions can offer
// both, and the paused item is not offered Close alone.
func TestActionsForAPausedItem(t *testing.T) {
	store := actionStore(t)
	item := openPRItem(t, store, "paused-actions")
	got := actionsOf(t, store, item.ID)
	for _, kind := range []string{"resume", "close"} {
		named := false
		for _, action := range got {
			if action == kind {
				named = true
			}
		}
		if !named {
			t.Fatalf("a paused item's actions = %v, without %q", got, kind)
		}
	}
}

func TestActionsForADraft(t *testing.T) {
	store := actionStore(t)
	item := draftItem(t, store, "draft")
	// A draft may be thrown away, approved, or completed on the person's
	// decision.
	want := []string{"discard", "hold", "approve", "complete"}
	if got := actionsOf(t, store, item.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
}

func TestActionsForARunningItem(t *testing.T) {
	store := actionStore(t)
	item := runningItem(t, store, "running")
	// A running item can be stopped, and its outcome declared complete without
	// touching the run.
	want := []string{"stop", "hold", "complete"}
	if got := actionsOf(t, store, item.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("actions = %v, want %v", got, want)
	}
}

// TestActionsForAClosedMergedItemOfferOnlyReopen proves a closed item whose
// reviewed pull request merged offers no merge of its own: the outcome landed,
// and the list that still named it put a merge control on the card of work that
// already has its result (factory reliability, finding 3).
//
// The journal's bytes are the evidence: the batch stays confirmed with its
// outcome, and only the offered list stops naming the merge.
func TestActionsForAClosedMergedItemOfferOnlyReopen(t *testing.T) {
	store := actionStore(t)
	mergedItem := func(t *testing.T, request, state string) FactoryItem {
		t.Helper()
		now := time.Now().UTC()
		return statusItem(t, store, request, func(dst *FactoryItem) error {
			dst.State = state
			dst.Decision = nil
			pr := FactoryPR{
				Number: 617, NodeID: "node-617", HeadRef: dst.Branch, BaseRef: "main",
				HeadSHA: "head-617", BaseSHA: "base-1", State: "merged",
			}
			dst.PRs = []FactoryPR{pr}
			dst.Completion = &FactoryCompletion{
				Status: "complete",
				Links: []FactoryPRLink{{
					RepoID: dst.RepoID, PR: pr, Origin: "factory", ObservedAt: now, Fresh: true,
				}},
				Batch: &FactoryMergeBatch{
					ID: "batch-" + request, RequestID: "merge-" + request, State: "complete",
					CompleteAfter: true,
					Steps: []FactoryMergeStep{{
						RepoID: dst.RepoID, Number: 617, NodeID: "node-617",
						HeadSHA: "head-617", BaseRef: "main", Strategy: "squash",
						State: "confirmed", Result: "merged",
					}},
				},
			}
			return nil
		})
	}
	for _, state := range []string{"closed", "ready"} {
		item := mergedItem(t, "merged-"+state, state)
		got := actionsOf(t, store, item.ID)
		if !factoryActionOffered(got, "reopen") {
			t.Fatalf("a %s item whose merge landed offers %v, without reopen", state, got)
		}
		for _, kind := range []string{"merge_pr", "merge_and_complete"} {
			if factoryActionOffered(got, kind) {
				t.Fatalf("a %s item whose merge landed offers %s: %v", state, kind, got)
			}
		}
		saved := currentItem(t, store, item.ID)
		if saved.Completion == nil || saved.Completion.Batch == nil || len(saved.Completion.Batch.Steps) != 1 {
			t.Fatalf("the %s item's batch was rewritten: %+v", state, saved.Completion)
		}
		if step := saved.Completion.Batch.Steps[0]; step.State != "confirmed" || step.Result != "merged" {
			t.Fatalf("the %s item's confirmed merge was rewritten: %+v", state, step)
		}
	}
}

// TestActionsProbeDoesNotTouchTheStore proves deriving the list writes nothing:
// a status read is a read, and the journal's bytes after it are the bytes
// before it.
func TestActionsProbeDoesNotTouchTheStore(t *testing.T) {
	store := actionStore(t)
	recoveryItem(t, store, "recovery")
	conflictItem(t, store, "conflict")
	questionItem(t, store, "question")
	draftItem(t, store, "draft")
	runningItem(t, store, "running")

	path := filepath.Join(store.dir, "journal.jsonl")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	versions := make(map[string]uint64)
	for _, item := range store.List() {
		versions[item.ID] = item.Version
	}

	api := &factoryAPI{store: store}
	served := api.Statuses(t.Context()).Statuses
	for id := range versions {
		if len(served[id].Actions) == 0 {
			t.Fatalf("item %s offered no action, so the fixture proves nothing", id)
		}
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("deriving the admitted actions wrote to the journal")
	}
	for _, item := range store.List() {
		if item.Version != versions[item.ID] {
			t.Fatalf("item %s moved from version %d to %d while its actions were derived", item.ID, versions[item.ID], item.Version)
		}
	}
}

// TestEveryOfferedActionIsAccepted applies each offered action for real, with
// the arguments a client sends rather than the ones the probe sends, and
// requires that none is refused for the item's state. It is the promise the
// served list makes: a client never draws a control the bridge then refuses.
func TestEveryOfferedActionIsAccepted(t *testing.T) {
	store := actionStore(t)
	items := []FactoryItem{
		recoveryItem(t, store, "recovery"),
		conflictItem(t, store, "conflict"),
		questionItem(t, store, "question"),
		draftItem(t, store, "draft"),
		runningItem(t, store, "running"),
	}
	now := time.Now().UTC()
	all := func() []FactoryItem { return store.List() }
	for _, item := range items {
		offered := actionsOf(t, store, item.ID)
		if len(offered) == 0 {
			t.Fatalf("item %s in state %q offered no action", item.ID, item.State)
		}
		for _, action := range offered {
			if err := applyOfferedAction(item, action, all, now); err != nil {
				t.Fatalf("item %s in state %q offered %q, which was refused: %v", item.ID, item.State, action, err)
			}
		}
	}
}

// applyOfferedAction runs one offered action the way its client sends it, and
// reports the refusal if the item does not take it.
//
// The three kinds settled before the journal's apply are checked by their own
// admission rule: reconcile and recover are handed to the controller's recovery
// pass, and an adoption is answered from the forge, which no test reaches.
func applyOfferedAction(item FactoryItem, action string, items factoryItems, now time.Time) error {
	switch action {
	case "reconcile", "recover", "stop_worker", "adopt_head":
		if action == "adopt_head" {
			// The adoption is applied for real against evidence carrying a head
			// the journal has not recorded, which is what the forge reports for
			// a pull request rebased by hand. It carries the principal a client
			// sends — one admitted under operate — so this exercises the path
			// the tool takes rather than the Studio's own (design D4).
			probe := factoryCopy(item)
			pr := probe.PRs[len(probe.PRs)-1]
			pr.HeadSHA = "bbbb"
			cmd := FactoryCommand{Kind: "adopt_head", DecisionID: probe.Decision.ID, Reason: "rebased by hand", Head: pr.HeadSHA}
			p := &factoryPrincipal{ClientID: "act-test", ProjectID: probe.ProjectRoot, Action: factoryCapabilityOperate, RequestID: "act-offered"}
			return factoryApplyCommandFrom(&probe, cmd, p, true, &factoryCompletionEvidence{RepoID: probe.RepoID, Link: pr}, nil, items, now)
		}
		if !factoryActionOutsideApply(action, item) {
			return ErrFactoryConflict
		}
		return nil
	}
	cmd, ok := factoryActionProbe(action, item, now)
	if !ok {
		return ErrFactoryConflict
	}
	// A client sends the arguments it has, not the probe's placeholder: a retry
	// grants a round even where none is needed, an answer carries the person's
	// words, and a drop names the need the decision asked about.
	switch action {
	case "retry":
		cmd.AdditionalRounds = 1
		cmd.Reason = "continue"
	case "answer":
		cmd.Answer = "the design doc is in the spec"
	case "accept":
		cmd.Reason = "the findings are known and stand"
	}
	probe := factoryCopy(item)
	return factoryApplyCommandFrom(&probe, cmd, nil, true, nil, nil, items, now)
}

// TestFactoryActionProbeGrantsTheMergesNeededPastTheCap proves the retry the
// status offers carries every merge it needs: a journal already past the cap by
// more than one merge is granted what factoryResumeTo simulates, not a single
// merge that would leave the cap spent and raise merge_cap again.
func TestFactoryActionProbeGrantsTheMergesNeededPastTheCap(t *testing.T) {
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	i, _ := parkedDeliveryItem(60)
	i.Rounds = conflictRounds(8)
	i.Decision = &FactoryDecision{ID: "d1", Kind: "merge_cap", Reason: "main moved faster than the work"}

	cmd, ok := factoryActionProbe("retry", i, now)
	if !ok {
		t.Fatal("a retry past the merge cap was not admitted")
	}
	if cmd.AdditionalMerges != factoryRetryMergesNeeded(i) {
		t.Fatalf("probe granted %d merges, want the %d the retry needs", cmd.AdditionalMerges, factoryRetryMergesNeeded(i))
	}
	if cmd.AdditionalMerges < 2 {
		t.Fatalf("probe granted %d merges, want more than one for a journal already past the cap", cmd.AdditionalMerges)
	}
}

// TestFactoryActionsOfferAMergeWithoutANodeID proves an item ready to merge
// offers its merge actions on a forge that gives no node id: the forge id is
// the identity the bridge merges by.
func TestFactoryActionsOfferAMergeWithoutANodeID(t *testing.T) {
	store := actionStore(t)
	item := seedMergeableItemWith(t, store, statusItem(t, store, "forge-merge", nil), func(dst *FactoryItem) {
		dst.Completion.Links[0].RepoID = dst.RepoID
		dst.Completion.Links[0].PR.NodeID = ""
		dst.Completion.Links[0].PR.ForgeID = "847"
	}, 1)
	got := actionsOf(t, store, item.ID)
	for _, kind := range []string{"merge_pr", "merge_and_complete"} {
		if !factoryActionOffered(got, kind) {
			t.Fatalf("a ready item with only a forge id offers %v, without %s", got, kind)
		}
	}
}

// TestFactoryActionsOfferNoMergeWithoutAnIdentity proves a pull request that
// names neither a forge id nor a node id is offered for no merge.
func TestFactoryActionsOfferNoMergeWithoutAnIdentity(t *testing.T) {
	store := actionStore(t)
	item := seedMergeableItemWith(t, store, statusItem(t, store, "no-identity", nil), func(dst *FactoryItem) {
		dst.Completion.Links[0].RepoID = dst.RepoID
	}, 1)
	// The store refuses a link with neither id, so the item is judged as one
	// read from a journal that carries neither.
	item.Completion.Links[0].PR.NodeID = ""
	item.Completion.Links[0].PR.ForgeID = ""
	got := factoryAdmittedActions(item, nil, nil, time.Now().UTC())
	for _, kind := range []string{"merge_pr", "merge_and_complete"} {
		if factoryActionOffered(got, kind) {
			t.Fatalf("an item whose pull request names no identity offers %s: %v", kind, got)
		}
	}
}
