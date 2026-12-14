package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The set_route command moves the routes of an approved item that is not
// waiting on a decision, without a retry, a grant of rounds or any change to
// the plan, the specification or their digest. The tests below pin what it
// writes, which items take it, that a running worker is left alone, that the
// next worker the factory starts reads the new route, and that the revision it
// appends never reads as a change to the approved work.

var (
	setRouteOldReviewer = json.RawMessage(`{"model":"test/old-review"}`)
	setRouteNewReviewer = json.RawMessage(`{"model":"test/new-review"}`)
	setRouteImplementer = json.RawMessage(`{"model":"test/impl"}`)
)

// setRouteItem is an approved item in the given state whose approval names a
// reviewer route the command can move.
func setRouteItem(state string) FactoryItem {
	i := loopItem()
	i.State = state
	i.Approvals[0].Config.ImplementerRouting = setRouteImplementer
	i.Approvals[0].Config.ReviewerRouting = setRouteOldReviewer
	return i
}

func setRouteCommand(routes ...json.RawMessage) FactoryCommand {
	cmd := FactoryCommand{RequestID: "route-1", Kind: "set_route", Reason: "the old reviewer burns the subscription"}
	if len(routes) > 0 {
		cmd.ReviewerRouting = routes[0]
	}
	if len(routes) > 1 {
		cmd.ImplementerRouting = routes[1]
	}
	return cmd
}

func TestFactorySetRouteAppendsARouteOnlyRevision(t *testing.T) {
	// Every state in which the factory may still start a worker takes the
	// change, with or without a decision to answer.
	for _, state := range []string{"queued", "preparing", "implementing", "reviewing", "checking", "repairing", "recovering", "ready", "needs_input"} {
		t.Run(state, func(t *testing.T) {
			i := setRouteItem(state)
			before := factoryCopy(i)
			if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), time.Now()); err != nil {
				t.Fatal(err)
			}
			if len(i.Approvals) != 2 {
				t.Fatalf("approvals = %d, want the route-only revision appended", len(i.Approvals))
			}
			prev, next := i.Approvals[0], i.Approvals[1]
			if next.Revision != 2 || !next.RouteOnly {
				t.Fatalf("revision = %+v, want revision 2 marked route-only", next)
			}
			if next.Plan != prev.Plan || next.Spec != prev.Spec || next.PlanHash != prev.PlanHash {
				t.Fatalf("the plan, specification or digest moved: %+v", next)
			}
			if !bytes.Equal(next.Config.ReviewerRouting, setRouteNewReviewer) || !bytes.Equal(next.Config.ImplementerRouting, setRouteImplementer) {
				t.Fatalf("routes = implementer %s, reviewer %s", next.Config.ImplementerRouting, next.Config.ReviewerRouting)
			}
			// A route change is not a retry: no rounds, no decision cleared, no
			// state change, nothing started.
			if !reflect.DeepEqual(i.Grants, before.Grants) || i.State != state || !reflect.DeepEqual(i.Effects, before.Effects) {
				t.Fatalf("a route change touched the grants, the state or the effects: %+v", i)
			}
			changed := i.History[len(i.History)-1]
			if changed.Kind != "route_changed" || !strings.Contains(changed.Message, "reviewer route test/old-review -> test/new-review") ||
				!strings.Contains(changed.Message, "burns the subscription") {
				t.Fatalf("history = %+v, want a route_changed event naming the change and the reason", changed)
			}
		})
	}
}

func TestFactorySetRouteKeepsTheDecisionTheItemWaitsOn(t *testing.T) {
	i := setRouteItem("needs_input")
	i.Decision = &FactoryDecision{ID: "d1", Kind: "conflict", Reason: "stalled"}
	if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), time.Now()); err != nil {
		t.Fatal(err)
	}
	if i.Decision == nil || i.Decision.ID != "d1" || i.State != "needs_input" {
		t.Fatalf("a route change answered the decision: %s %+v", i.State, i.Decision)
	}
}

func TestFactorySetRouteRestatingTheRoutesInForceChangesNothing(t *testing.T) {
	i := setRouteItem("queued")
	before := factoryCopy(i)
	if err := factoryApplyCommand(&i, setRouteCommand(setRouteOldReviewer, setRouteImplementer), time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(i.Approvals) != 1 || len(i.History) != len(before.History) {
		t.Fatalf("a no-op route change appended an approval or an event: %d approvals, history %+v", len(i.Approvals), i.History)
	}
}

func TestFactorySetRouteIsRefused(t *testing.T) {
	for _, state := range []string{"draft", "stopping", "stopped", "closed", "discarded"} {
		t.Run(state, func(t *testing.T) {
			i := setRouteItem(state)
			err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), time.Now())
			if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), state) {
				t.Fatalf("err = %v, want a conflict naming %s", err, state)
			}
			if len(i.Approvals) != 1 {
				t.Fatalf("a refused change appended an approval")
			}
		})
	}

	t.Run("an authorized amendment waits for its safe boundary", func(t *testing.T) {
		i := setRouteItem("implementing")
		i.Proposals = []FactoryRevisionProposal{{ID: "p1", Status: "authorized", Routing: "amend", BaseRevision: 1, BaseHash: i.Approvals[0].PlanHash}}
		err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), time.Now())
		if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "p1") || !strings.Contains(err.Error(), "safe boundary") {
			t.Fatalf("err = %v, want a conflict naming proposal p1 and the safe boundary", err)
		}
		if len(i.Approvals) != 1 {
			t.Fatalf("a refused change appended an approval")
		}
	})

	t.Run("an item with no approval has no route to change", func(t *testing.T) {
		i := setRouteItem("queued")
		i.Approvals = nil
		if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), time.Now()); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("err = %v, want a conflict", err)
		}
	})

	t.Run("a command that names no route", func(t *testing.T) {
		i := setRouteItem("queued")
		if err := factoryApplyCommand(&i, setRouteCommand(), time.Now()); !errors.Is(err, errFactoryInput) {
			t.Fatalf("err = %v, want invalid input", err)
		}
	})

	t.Run("a null route is not a route", func(t *testing.T) {
		i := setRouteItem("queued")
		if err := factoryApplyCommand(&i, setRouteCommand(json.RawMessage(`null`)), time.Now()); !errors.Is(err, errFactoryInput) {
			t.Fatalf("err = %v, want invalid input", err)
		}
	})
}

// TestFactorySetRouteLeavesARunningWorkerAlone proves nothing is stopped, parked
// or restarted: the worker, its dispatched effect and the item's state are
// exactly as they were, and the factory has nothing new to start.
func TestFactorySetRouteLeavesARunningWorkerAlone(t *testing.T) {
	now := time.Now().UTC()
	i := setRouteItem("reviewing")
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head"}}
	i.Workers = []FactoryWorker{{AgentID: "reviewer-1", Role: "reviewer", ApprovalRevision: 1}}
	i.Effects = []FactoryEffect{{ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1, Worker: &i.Workers[0]}}
	before := factoryCopy(i)

	if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), now); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(i.Workers, before.Workers) || !reflect.DeepEqual(i.Effects, before.Effects) || i.State != "reviewing" {
		t.Fatalf("the running reviewer was disturbed: workers %+v effects %+v state %s", i.Workers, i.Effects, i.State)
	}
	next, e, err := AdvanceFactory(i, FactoryObservation{}, now)
	if err != nil || e != nil || next.State != "reviewing" {
		t.Fatalf("the factory started %+v (state %s, %v) beside a running worker", e, next.State, err)
	}
}

// TestFactorySetRouteNextReviewerStartsOnTheNewRoute proves the reviewer the
// factory starts after the change runs on the new model: the parked reviewer on
// the old route is not resumed, a fresh one is spawned on the new revision, and
// the spawn reads the latest approval's route. The implementer, whose route did
// not move, is resumed as it always was.
func TestFactorySetRouteNextReviewerStartsOnTheNewRoute(t *testing.T) {
	now := time.Now().UTC()
	reviewing := func() FactoryItem {
		i := setRouteItem("reviewing")
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head"}}
		i.Workers = []FactoryWorker{{AgentID: "reviewer-1", Role: "reviewer", ApprovalRevision: 1, Parked: true}}
		i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", ApprovalRevision: 1, ResumeTo: "review", Status: "completed"}}
		return i
	}

	t.Run("a parked reviewer on the old route is replaced", func(t *testing.T) {
		i := reviewing()
		if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), now); err != nil {
			t.Fatal(err)
		}
		_, e, err := AdvanceFactory(i, FactoryObservation{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if e == nil || e.Kind != "spawn" || e.WorkerRole != "reviewer" || e.ApprovalRevision != 2 {
			t.Fatalf("effect = %+v, want a fresh reviewer spawn on revision 2", e)
		}
	})

	t.Run("without the change the parked reviewer is resumed", func(t *testing.T) {
		_, e, err := AdvanceFactory(reviewing(), FactoryObservation{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if e == nil || e.Kind == "spawn" {
			t.Fatalf("effect = %+v, want the parked reviewer resumed", e)
		}
	})

	t.Run("a reviewer route change does not replace the implementer", func(t *testing.T) {
		i := setRouteItem("repairing")
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head"}}
		i.Workers = []FactoryWorker{{AgentID: "impl-1", Role: "implementer", ApprovalRevision: 1, Parked: true}}
		i.Effects = []FactoryEffect{{ID: "resume-1", Kind: "resume", WorkerRole: "implementer", ApprovalRevision: 1, Status: "completed"}}
		if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), now); err != nil {
			t.Fatal(err)
		}
		if factoryImplementerRouteChanged(i) {
			t.Fatal("a reviewer-only change reads as a changed implementer route")
		}
	})

	t.Run("the spawn reads the latest approval's route", func(t *testing.T) {
		bare := newBareRepoFixture(t)
		base := gitText(t, bare, "rev-parse", "main")
		i := reviewing()
		i.ID, i.RepoID, i.BaseSHA = "item-1", "repo-1", base
		i.Approvals[0].Config.RepoID = "repo-1"
		i.Approvals[0].Config.ProjectRoot = t.TempDir()
		i.Rounds[0].HeadSHA = base
		if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), now); err != nil {
			t.Fatal(err)
		}
		ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
		if _, err := ws.Load(); err != nil {
			t.Fatal(err)
		}
		if err := ws.PutRepo(Repo{ID: "repo-1", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
			t.Fatal(err)
		}
		f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
		tr := &captureTransport{}
		f.newRuntime = func(Agent) (*Child, error) { return &Child{Transport: tr}, nil }
		t.Cleanup(f.Close)
		w, err := f.SpawnFactoryWorker(context.Background(), i, "reviewer", "spawn-2")
		if err != nil {
			t.Fatal(err)
		}
		assertCanonicalWorkerRoute(t, sentRouting(t, tr, "session/new"), "reviewer", "test/new-review")
		if w.ApprovalRevision != 2 {
			t.Fatalf("the worker was recorded under revision %d, want 2", w.ApprovalRevision)
		}
	})
}

// TestFactorySetRouteKeepsAReviewValid proves the revision a route change
// appends is not a change to the approved work: a review that already cleared
// the round's head still marks the item ready, rather than being read as the
// review of an older approval and sending the item back into a repair. A
// revision that is not marked route-only — a retry's — is read as the new
// approval it is, which is what the contrast below pins.
func TestFactorySetRouteKeepsAReviewValid(t *testing.T) {
	now := time.Now().UTC()
	reviewed := func() (FactoryItem, FactoryObservation) {
		i := setRouteItem("reviewing")
		i.PRs = []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
		i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true}, Review: &FactoryReport{Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head", Findings: []ReviewFinding{}}}}
		i.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "reviewer", Status: "completed", ApprovalRevision: 1}}
		p := i.PRs[0]
		ci := FactoryCI{HeadSHA: "head", Complete: true}
		return i, FactoryObservation{PR: &p, CI: &ci}
	}

	i, obs := reviewed()
	if _, e, err := AdvanceFactory(i, obs, now); err != nil || e == nil || e.Kind != "set_ready" {
		t.Fatalf("before the change: %+v, %v, want set_ready", e, err)
	}

	if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), now); err != nil {
		t.Fatal(err)
	}
	next, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "set_ready" || next.Decision != nil {
		t.Fatalf("after the change: effect %+v decision %+v (%v), want the review to stand and set_ready", e, next.Decision, err)
	}
	if len(next.Rounds) != 1 {
		t.Fatalf("a route change started a round: %d rounds", len(next.Rounds))
	}

	// The same configuration reached by an approval that is not route-only
	// (what a retry appends) is a new approval, and the review of the old one
	// does not stand for it.
	retried, obs := reviewed()
	retried.Approvals = append(retried.Approvals, retried.Approvals[0])
	retried.Approvals[1].Revision = 2
	retried.Approvals[1].Config.ReviewerRouting = setRouteNewReviewer
	if _, e, err := AdvanceFactory(retried, obs, now); err != nil || e == nil || e.Kind == "set_ready" {
		t.Fatalf("an approval that is not route-only: %+v, %v, want no ready mark on the old approval's review", e, err)
	}
}

// TestFactoryRouteOnlyRevisionsAreAlike pins the rule every comparison of a
// round, a review or an amendment base against the approved revision reads.
func TestFactoryRouteOnlyRevisionsAreAlike(t *testing.T) {
	now := time.Now().UTC()
	i := setRouteItem("queued")
	if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), now); err != nil {
		t.Fatal(err)
	}
	cmd := setRouteCommand(setRouteImplementer, json.RawMessage(`{"model":"test/impl-2"}`))
	cmd.RequestID = "route-2"
	if err := factoryApplyCommand(&i, cmd, now); err != nil {
		t.Fatal(err)
	}
	if len(i.Approvals) != 3 {
		t.Fatalf("approvals = %d, want 3", len(i.Approvals))
	}
	for _, rev := range []uint64{1, 2, 3} {
		if !factoryRevisionCurrent(i, rev) {
			t.Fatalf("revision %d is not current across two route-only changes", rev)
		}
	}
	if factoryRevisionCurrent(i, 0) || factoryRevisionCurrent(i, 4) {
		t.Fatal("a revision the item does not have reads as current")
	}
	if got := factoryLatestWorkApproval(i); got.Revision != 1 {
		t.Fatalf("the latest approval that changed the work is revision %d, want 1", got.Revision)
	}

	// An approval of different work, or one a retry appended, ends the chain.
	i.Approvals = append(i.Approvals, i.Approvals[2])
	i.Approvals[3].Revision = 4
	i.Approvals[3].Plan, i.Approvals[3].PlanHash = "another plan", "other"
	if factoryRevisionCurrent(i, 3) || !factoryRevisionCurrent(i, 4) {
		t.Fatal("an approval of different work did not end the chain")
	}
	i.Approvals[3] = i.Approvals[2]
	i.Approvals[3].Revision = 4
	i.Approvals[3].RouteOnly = false
	if factoryRevisionCurrent(i, 3) {
		t.Fatal("a revision a retry appended reads as route-only")
	}
}

// TestFactorySetRouteDoesNotStaleAnAmendment proves a proposal written against
// the revision before a route change is still written against the approved
// work: it can be proposed after the change and authorized after it.
func TestFactorySetRouteDoesNotStaleAnAmendment(t *testing.T) {
	now := time.Now().UTC()
	i := setRouteItem("implementing")
	base := i.Approvals[0]
	i.Proposals = []FactoryRevisionProposal{{ID: "p1", Version: 1, Status: "proposed", Routing: "amend", BaseRevision: 1, BaseHash: base.PlanHash}}
	if err := factoryApplyCommand(&i, setRouteCommand(setRouteNewReviewer), now); err != nil {
		t.Fatal(err)
	}
	active := i.Approvals[len(i.Approvals)-1]
	if !factoryRevisionsAlike(i, i.Proposals[0].BaseRevision, active.Revision) || i.Proposals[0].BaseHash != active.PlanHash {
		t.Fatal("a route change made the proposal's base stale")
	}
}

// --- through the transports -------------------------------------------------

// approvedRoutedItem is a queued item approved through the real surface.
func approvedRoutedItem(t *testing.T, f *factoryDefaultsFixture) FactoryItem {
	t.Helper()
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:       "main",
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}})
	item := f.created(t, f.handoff("create-"+t.Name(), f.root))
	approved, err := f.api.Command(context.Background(), item.ID, FactoryCommand{RequestID: "approve-" + t.Name(), Kind: "approve", ExpectedVersion: item.Version})
	if err != nil {
		t.Fatal(err)
	}
	return approved
}

func TestFactorySetRouteOverHTTP(t *testing.T) {
	f := routingFixture(t)
	item := approvedRoutedItem(t, f)
	if item.State != "queued" {
		t.Fatalf("state = %s", item.State)
	}

	t.Run("a valid route is appended without a retry", func(t *testing.T) {
		rec := retryCommand(t, f, item, map[string]any{
			"requestId": "route-http-1", "kind": "set_route", "expectedVersion": item.Version, "reason": "cheaper reviewer",
			"reviewerRouting": json.RawMessage(`{"model":"test/alternate"}`),
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Item FactoryItem `json:"item"`
		}
		decodeBody(t, rec, &body)
		got := body.Item
		if len(got.Approvals) != 2 || !got.Approvals[1].RouteOnly || got.State != "queued" || len(got.Grants) != len(item.Grants) {
			t.Fatalf("item = state %s, %d approvals, %d grants", got.State, len(got.Approvals), len(got.Grants))
		}
		if string(got.Approvals[1].Config.ReviewerRouting) != `{"model":"test/alternate"}` {
			t.Fatalf("reviewer route = %s", got.Approvals[1].Config.ReviewerRouting)
		}
	})

	t.Run("a route the rules refuse is refused before anything is written", func(t *testing.T) {
		current, err := f.store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		rec := retryCommand(t, f, current, map[string]any{
			"requestId": "route-http-2", "kind": "set_route", "expectedVersion": current.Version,
			"reviewerRouting": json.RawMessage(`{"model":"ghost/model"}`),
		})
		if rec.Code == http.StatusOK {
			t.Fatalf("a route naming an unconfigured provider was accepted: %s", rec.Body.String())
		}
		saved, _ := f.store.Get(item.ID)
		if saved.Version != current.Version || len(saved.Approvals) != len(current.Approvals) {
			t.Fatal("a refused route change was journalled")
		}
	})

	t.Run("an item that is over is refused with the reason", func(t *testing.T) {
		current, _ := f.store.Get(item.ID)
		closed, err := f.store.Update(current.ID, "close", current.Version, json.RawMessage(`{"close":true}`), func(dst *FactoryItem) error {
			dst.State = "closed"
			return nil
		}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		rec := retryCommand(t, f, closed, map[string]any{
			"requestId": "route-http-3", "kind": "set_route", "expectedVersion": closed.Version,
			"reviewerRouting": json.RawMessage(`{"model":"test/alternate-2"}`),
		})
		if rec.Code != http.StatusConflict {
			t.Fatalf("status %d, body %s, want a conflict", rec.Code, rec.Body.String())
		}
		if _, message := commandError(t, rec); !strings.Contains(message, "closed") {
			t.Fatalf("message %q does not say the item is closed", message)
		}
	})
}

// routedActItem seeds an approved item for the MCP tool.
func routedActItem(t *testing.T, f *mcpFactoryToolFixture, name, state string, reviewer ...json.RawMessage) FactoryItem {
	t.Helper()
	return f.seedItem(t, name, func(dst *FactoryItem) error {
		dst.State = state
		dst.Branch = "marshal/factory/" + dst.ID
		conf := dst.Draft.Config
		if len(reviewer) > 0 {
			conf.ReviewerRouting = reviewer[0]
		}
		dst.Approvals = []FactoryApproval{{
			Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec,
			PlanHash: factoryApprovalHash(dst.Draft.Plan, dst.Draft.Spec, dst.Draft.EditSnapshot), Config: conf, ApprovedAt: time.Now().UTC(),
		}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		return nil
	})
}

// TestFactoryActSetRouteMovesManyItemsInOneCall is the bulk use: one call names
// the new route once and lists every item to move, all of them are checked
// before any is written, and an item already on the route is left as it is.
func TestFactoryActSetRouteMovesManyItemsInOneCall(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityUserDirected))
	setFactoryModelConfig(f.factoryDefaultsFixture, factoryRoutingModelConfig())
	target := json.RawMessage(`{"model":"test/alternate"}`)

	queued := routedActItem(t, f, "route-queued", "queued")
	reviewing := routedActItem(t, f, "route-reviewing", "reviewing")
	onRoute := routedActItem(t, f, "route-onroute", "checking", target)

	args := actArgs(f.projectID, "act-route", "set_route",
		actItem(queued.ID, queued.Version, nil), actItem(reviewing.ID, reviewing.Version, nil), actItem(onRoute.ID, onRoute.Version, nil))
	args["reviewerRouting"] = target
	args["reason"] = "glm-5.4 burned the subscription"
	out := factoryToolOK(t, f.srv, f.token, factoryToolAct, args)
	if items, _ := out["items"].([]any); len(items) != 3 {
		t.Fatalf("the call answered %v", out)
	}
	for _, id := range []string{queued.ID, reviewing.ID} {
		saved, _ := f.store.Get(id)
		if len(saved.Approvals) != 2 || !saved.Approvals[1].RouteOnly || !bytes.Equal(saved.Approvals[1].Config.ReviewerRouting, target) {
			t.Fatalf("item %s approvals = %+v", id, saved.Approvals)
		}
		if saved.State != map[string]string{queued.ID: "queued", reviewing.ID: "reviewing"}[id] {
			t.Fatalf("item %s moved to %s", id, saved.State)
		}
	}
	if saved, _ := f.store.Get(onRoute.ID); len(saved.Approvals) != 1 {
		t.Fatalf("an item already on the route got a revision: %d approvals", len(saved.Approvals))
	}
}

func TestFactoryActSetRouteRefusals(t *testing.T) {
	f := newMCPFactoryToolFixture(t, operateGrant(factoryAuthorityUserDirected))
	setFactoryModelConfig(f.factoryDefaultsFixture, factoryRoutingModelConfig())
	target := json.RawMessage(`{"model":"test/alternate"}`)
	live := routedActItem(t, f, "route-live", "queued")
	over := routedActItem(t, f, "route-over", "closed")

	t.Run("one item that is over refuses the whole call", func(t *testing.T) {
		args := actArgs(f.projectID, "act-route-over", "set_route", actItem(live.ID, live.Version, nil), actItem(over.ID, over.Version, nil))
		args["reviewerRouting"] = target
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolAct, args); code != factoryCodeConflict {
			t.Fatalf("code = %s, want a conflict", code)
		}
		if saved, _ := f.store.Get(live.ID); len(saved.Approvals) != 1 || saved.Version != live.Version {
			t.Fatal("the live item was written although the call was refused")
		}
	})

	t.Run("a route is required", func(t *testing.T) {
		args := actArgs(f.projectID, "act-route-none", "set_route", actItem(live.ID, live.Version, nil))
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolAct, args); code != factoryCodeInvalidInput {
			t.Fatalf("code = %s, want invalid input", code)
		}
	})

	t.Run("a route belongs to set_route alone", func(t *testing.T) {
		args := actArgs(f.projectID, "act-route-retry", "retry", actItem(live.ID, live.Version, nil))
		args["reviewerRouting"] = target
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolAct, args); code != factoryCodeInvalidInput {
			t.Fatalf("code = %s, want invalid input", code)
		}
	})

	t.Run("a route the model configuration refuses", func(t *testing.T) {
		args := actArgs(f.projectID, "act-route-ghost", "set_route", actItem(live.ID, live.Version, nil))
		args["reviewerRouting"] = json.RawMessage(`{"model":"ghost/model"}`)
		if code := factoryToolErrorCode(t, f.srv, f.token, factoryToolAct, args); code == "" {
			t.Fatal("a route naming an unconfigured provider was accepted")
		}
		if saved, _ := f.store.Get(live.ID); len(saved.Approvals) != 1 {
			t.Fatal("a refused route was journalled")
		}
	})
}

func TestFactoryActSetRouteIsOfferedWhereItIsAdmitted(t *testing.T) {
	store := actionStore(t)
	routed := func(state string) FactoryItem {
		return statusItem(t, store, "offer-"+state, func(dst *FactoryItem) error {
			dst.State = state
			dst.Approvals = []FactoryApproval{{
				Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec,
				PlanHash: factoryApprovalHash(dst.Draft.Plan, dst.Draft.Spec, dst.Draft.EditSnapshot), Config: dst.Draft.Config, ApprovedAt: time.Now().UTC(),
			}}
			return nil
		})
	}
	for state, want := range map[string]bool{"queued": true, "reviewing": true, "checking": true, "ready": true, "closed": false, "stopped": false} {
		if got := factoryActionOffered(actionsOf(t, store, routed(state).ID), "set_route"); got != want {
			t.Fatalf("a %s item offers set_route = %v, want %v", state, got, want)
		}
	}
	if factoryActionOffered(actionsOf(t, store, draftItem(t, store, "offer-draft").ID), "set_route") {
		t.Fatal("a draft offers set_route")
	}
}
