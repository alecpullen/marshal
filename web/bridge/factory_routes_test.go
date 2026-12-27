package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// TestFactoryUnsettledEffectTextMatchesTheGate pins the sentence a bulk route
// change refuses an unsettled item with to the one the command gate gives for
// the same effect. The two are separate call sites — the controller's stays
// inline because that file belongs to another change — so this test is what
// keeps them from drifting.
func TestFactoryUnsettledEffectTextMatchesTheGate(t *testing.T) {
	store := actionStore(t)
	item := statusItem(t, store, "unsettled-route", func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Effects = []FactoryEffect{{
			ID: "implement-1", Kind: "implement", Status: "dispatched",
			WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		}}
		return nil
	})
	c := NewFactoryController(store, nil, nil)
	effect := item.Effects[len(item.Effects)-1]
	for _, verb := range []string{"retry", "accept"} {
		_, err := c.Command(context.Background(), item.ID, FactoryCommand{
			Kind: verb, RequestID: "gate-" + verb, ExpectedVersion: item.Version,
		})
		if !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("%s: error = %v, want the unsettled refusal", verb, err)
		}
		want := ErrFactoryConflict.Error() + ": " + factoryUnsettledEffectText(&effect, verb)
		if err.Error() != want {
			t.Fatalf("%s: error = %q, want %q", verb, err.Error(), want)
		}
	}
}

// routeChangeController is the controller the fixture's API serves, so the
// cases below drive the same object the surfaces reach.
func routeChangeController(t *testing.T, f *factoryDefaultsFixture) *FactoryController {
	t.Helper()
	api, ok := f.api.(*factoryAPI)
	if !ok || api.controller == nil {
		t.Fatalf("fixture API is %T with no controller", f.api)
	}
	return api.controller
}

// reviewerSelection is the one-role selection most cases make: the reviewer's
// route is replaced and the other two are left to the approvals.
func reviewerSelection(route string) factoryRouteSelection {
	return factoryRouteSelection{reviewer: json.RawMessage(route), hasReviewer: true}
}

// routeChangeItem journals an approved work item, and lets the case state both
// the approval it starts from and where the item stands.
//
// The approval rides the append that creates it, as
// factory_routing_test.go's journal-built items do, because a stored approval is
// immutable: an edit snapshot and subagent settings it does not already carry
// could never be added afterwards. The root and the request id are named because
// a bulk change runs over several items, and several projects, of one journal.
func routeChangeItem(t *testing.T, f *factoryDefaultsFixture, root, requestID string, tweak func(*FactoryApproval, *FactoryItem)) FactoryItem {
	t.Helper()
	created, err := f.store.Create(f.handoff(requestID, root), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	item, err := f.store.Update(created.ID, requestID+"-approve", created.Version, json.RawMessage(`{"approve":true}`), func(dst *FactoryItem) error {
		conf := dst.Draft.Config
		conf.RepoID = "repo-1"
		conf.ProjectRoot = root
		conf.TargetBranch = "main"
		conf.Native = true
		conf.ImplementerRouting = factoryDefaultsRouting()
		conf.ReviewerRouting = factoryDefaultsRouting()
		approval := FactoryApproval{
			Revision:   1,
			Plan:       dst.Draft.Plan,
			Spec:       dst.Draft.Spec,
			Config:     conf,
			ApprovedAt: time.Now(),
		}
		if tweak != nil {
			tweak(&approval, dst)
		}
		// The digest binds the plan, the specification and the snapshot the
		// tweak may have given the approval, and the store checks it.
		approval.PlanHash = factoryApprovalHash(approval.Plan, approval.Spec, approval.EditSnapshot)
		dst.Approvals = []FactoryApproval{approval}
		dst.Grants = []FactoryGrant{{ID: "initial", Reason: "initial approval", AdditionalRounds: 5, At: time.Now()}}
		if dst.State == "" || dst.State == "draft" {
			dst.State = "queued"
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatalf("journal %s: %v", requestID, err)
	}
	return item
}

// TestFactoryChangeRoutesRecordsRequestIdentity: the accepted request id and
// reason cannot be dropped. The approved plan forbids adding them to an item's
// journal event, so the shared command records them in the bridge's log once,
// whichever surface called it.
func TestFactoryChangeRoutesRecordsRequestIdentity(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	f := newFactoryDefaultsFixture(t)
	item := routeChangeItem(t, f, f.root, "create-1", nil)
	api := f.api.(*factoryAPI)
	res, err := api.changeFactoryRoutes(context.Background(), contract.FactoryRouteChangeRequest{
		RequestID: "routes-1",
		Routes:    contract.FactoryRouteSet{Reviewer: json.RawMessage(`{"model":"test/alternate"}`)},
		Reason:    "reviewer model stalls",
	}, factoryRouteAutoMoved)
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed != 1 || routeChangeOf(t, res, item.ID).Outcome != contract.FactoryRouteChanged {
		t.Fatalf("the route did not change: %+v", res)
	}
	if got := logs.String(); !strings.Contains(got, "requestId=routes-1") || !strings.Contains(got, `reason="reviewer model stalls"`) {
		t.Fatalf("the bridge log did not record the request identity: %s", got)
	}
}

// routeChangeOf answers one item's entry from a result, and fails when the
// result does not mention it.
func routeChangeOf(t *testing.T, res contract.FactoryRouteChangeResult, itemID string) contract.FactoryRouteChange {
	t.Helper()
	for _, entry := range res.Results {
		if entry.ItemID == itemID {
			return entry
		}
	}
	t.Fatalf("the result names no entry for %s: %+v", itemID, res.Results)
	return contract.FactoryRouteChange{}
}

// sameSnapshot compares two edit snapshots by value: a route change carries the
// approval's snapshot into the new revision by cloning it, so the pointer is
// deliberately a different one.
func sameSnapshot(t *testing.T, got, want *EditSnapshot) {
	t.Helper()
	g, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	w, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(g, w) {
		t.Fatalf("edit snapshot = %s, want %s", g, w)
	}
}

// TestFactoryChangeRoutesMovesOnlyTheNamedRoles pins the narrowness of the
// command: the reviewer's route moves and everything else the approval holds —
// the implementer's route, the follow-up reviewer's, the plan, the
// specification, the plan hash, the edit snapshot and both subagent settings —
// is carried into the new revision unchanged.
func TestFactoryChangeRoutesMovesOnlyTheNamedRoles(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	snapshot := &EditSnapshot{
		BaseCommit: strings.Repeat("a", 40),
		Files:      []SelectedFile{{Path: "web/bridge/factory_routes.go", Operation: "create", ContentSHA256: strings.Repeat("b", 64)}},
	}
	digest, err := plannerSnapshotDigest(*snapshot)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.SHA256 = digest
	implementerSubagents := FactorySubagentSettings{Enabled: true, Model: "test/model", Concurrency: 2}
	reviewerSubagents := FactorySubagentSettings{Enabled: true, Concurrency: 1}
	item := routeChangeItem(t, f, f.root, "create-1", func(a *FactoryApproval, _ *FactoryItem) {
		a.EditSnapshot = snapshot
		a.ImplementerSubagents = implementerSubagents
		a.ReviewerSubagents = reviewerSubagents
	})
	before := item.Approvals[len(item.Approvals)-1]
	route := json.RawMessage(`{"model":"test/alternate"}`)
	res := routeChangeController(t, f).ChangeRoutes(reviewerSelection(string(route)), factoryRouteFilter{}, "req-1", "the reviewer model stalls")
	if res.Changed != 1 || res.Unchanged != 0 || res.Skipped != 0 || res.Refused != 0 {
		t.Fatalf("counts = %+v, want one changed item", res)
	}
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Approvals) != 2 {
		t.Fatalf("approvals = %d, want the route revision appended to 1", len(saved.Approvals))
	}
	after := saved.Approvals[1]
	if after.Revision != before.Revision+1 {
		t.Fatalf("revision = %d, want %d", after.Revision, before.Revision+1)
	}
	if !bytes.Equal(after.Config.ReviewerRouting, route) {
		t.Fatalf("reviewer route = %s, want %s", after.Config.ReviewerRouting, route)
	}
	if !bytes.Equal(after.Config.ImplementerRouting, before.Config.ImplementerRouting) {
		t.Fatalf("implementer route = %s, want the approval's %s", after.Config.ImplementerRouting, before.Config.ImplementerRouting)
	}
	if !bytes.Equal(after.Config.FollowUpReviewerRouting, before.Config.FollowUpReviewerRouting) {
		t.Fatalf("follow-up reviewer route = %s, want the approval's %s", after.Config.FollowUpReviewerRouting, before.Config.FollowUpReviewerRouting)
	}
	if after.Plan != before.Plan || after.Spec != before.Spec || after.PlanHash != before.PlanHash {
		t.Fatalf("approval = %+v, want the plan, specification and hash of %+v", after, before)
	}
	sameSnapshot(t, after.EditSnapshot, before.EditSnapshot)
	if after.ImplementerSubagents != implementerSubagents || after.ReviewerSubagents != reviewerSubagents {
		t.Fatalf("subagent settings = %+v/%+v, want the approval's", after.ImplementerSubagents, after.ReviewerSubagents)
	}
}

// TestFactoryChangeRoutesIsIdempotent pins that a second identical change is a
// report and not a write: every item is unchanged, no approval is appended and
// no event is journalled.
func TestFactoryChangeRoutesIsIdempotent(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	item := routeChangeItem(t, f, f.root, "create-1", nil)
	c := routeChangeController(t, f)
	sel := reviewerSelection(`{"model":"test/alternate"}`)
	if res := c.ChangeRoutes(sel, factoryRouteFilter{}, "req-1", "the reviewer model stalls"); res.Changed != 1 {
		t.Fatalf("first change = %+v, want one changed item", res)
	}
	once, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	again := c.ChangeRoutes(sel, factoryRouteFilter{}, "req-1", "the reviewer model stalls")
	if again.Unchanged != 1 || again.Changed != 0 || again.Skipped != 0 || again.Refused != 0 {
		t.Fatalf("counts = %+v, want the second call unchanged", again)
	}
	entry := routeChangeOf(t, again, item.ID)
	if entry.Outcome != contract.FactoryRouteUnchanged {
		t.Fatalf("outcome = %q, want unchanged", entry.Outcome)
	}
	inForce := once.Approvals[len(once.Approvals)-1].Revision
	if entry.Revision != inForce {
		t.Fatalf("revision = %d, want the revision in force %d", entry.Revision, inForce)
	}
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Approvals) != len(once.Approvals) {
		t.Fatalf("approvals = %d, want no approval appended to %d", len(saved.Approvals), len(once.Approvals))
	}
	if len(saved.History) != len(once.History) {
		t.Fatalf("history = %d entries, want no event appended to %d", len(saved.History), len(once.History))
	}
	if saved.Version != once.Version {
		t.Fatalf("version = %d, want %d", saved.Version, once.Version)
	}
}

// TestFactoryChangeRoutesKeepsAPendingDecision pins that a change does not
// answer what the person was asked: the item keeps the decision it is waiting
// on, with the same identity and kind.
func TestFactoryChangeRoutesKeepsAPendingDecision(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	item := routeChangeItem(t, f, f.root, "create-1", func(_ *FactoryApproval, dst *FactoryItem) {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "block-1", Kind: "conflict", Reason: "the run stalled"}
	})
	res := routeChangeController(t, f).ChangeRoutes(reviewerSelection(`{"model":"test/alternate"}`), factoryRouteFilter{}, "req-1", "the reviewer model stalls")
	if res.Changed != 1 {
		t.Fatalf("counts = %+v, want one changed item", res)
	}
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Decision == nil {
		t.Fatal("the route change answered the pending decision")
	}
	if saved.Decision.ID != "block-1" || saved.Decision.Kind != "conflict" {
		t.Fatalf("decision = %+v, want the pending conflict question", *saved.Decision)
	}
	if saved.State != "needs_input" {
		t.Fatalf("state = %q, want the item still waiting on its decision", saved.State)
	}
}

// TestFactoryChangeRoutesLeavesARunningEffect pins that a change does not
// cancel a turn: the dispatched effect is still dispatched with the same
// identity, and the revision it appended is the one the next prepare reads.
func TestFactoryChangeRoutesLeavesARunningEffect(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	item := routeChangeItem(t, f, f.root, "create-1", func(_ *FactoryApproval, dst *FactoryItem) {
		dst.State = "implementing"
		dst.Effects = []FactoryEffect{{
			ID: "implement-1", Kind: "implement", Status: "dispatched",
			WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
		}}
	})
	route := json.RawMessage(`{"model":"test/alternate"}`)
	res := routeChangeController(t, f).ChangeRoutes(reviewerSelection(string(route)), factoryRouteFilter{}, "req-1", "the reviewer model stalls")
	if res.Changed != 1 {
		t.Fatalf("counts = %+v, want one changed item", res)
	}
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Effects) != 1 {
		t.Fatalf("effects = %+v, want the running turn left alone", saved.Effects)
	}
	if saved.Effects[0].ID != "implement-1" || saved.Effects[0].Status != "dispatched" {
		t.Fatalf("effect = %+v, want implement-1 still dispatched", saved.Effects[0])
	}
	last := saved.Approvals[len(saved.Approvals)-1]
	if last.Revision != 2 {
		t.Fatalf("revision = %d, want the appended revision 2", last.Revision)
	}
	if got := factoryReviewerRouteFor(saved, last.Revision, 0, last.Config); !bytes.Equal(got, route) {
		t.Fatalf("the route the next review prepares with = %s, want the appended %s", got, route)
	}
}

// TestFactoryChangeRoutesSkipsEndedAndStopping pins the states the change does
// not reach: an item that has ended and one on its way out are skipped with a
// sentence, and neither is written.
func TestFactoryChangeRoutesSkipsEndedAndStopping(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	closed := routeChangeItem(t, f, f.root, "create-1", func(_ *FactoryApproval, dst *FactoryItem) { dst.State = "closed" })
	stopping := routeChangeItem(t, f, f.root, "create-2", func(_ *FactoryApproval, dst *FactoryItem) { dst.State = "stopping" })
	res := routeChangeController(t, f).ChangeRoutes(reviewerSelection(`{"model":"test/alternate"}`), factoryRouteFilter{}, "req-1", "the reviewer model stalls")
	if res.Skipped != 2 || res.Changed != 0 || res.Unchanged != 0 || res.Refused != 0 {
		t.Fatalf("counts = %+v, want both items skipped", res)
	}
	for _, item := range []FactoryItem{closed, stopping} {
		entry := routeChangeOf(t, res, item.ID)
		if entry.Outcome != contract.FactoryRouteSkipped || strings.TrimSpace(entry.Error) == "" {
			t.Fatalf("%s in state %q = %+v, want skipped with a sentence", item.ID, item.State, entry)
		}
		saved, err := f.store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved.Version != item.Version {
			t.Fatalf("%s version = %d, want %d", item.ID, saved.Version, item.Version)
		}
	}
}

// TestFactoryChangeRoutesRefusesAnUnsettledItem pins the per-item refusal: an
// item whose last effect has no settled outcome is refused with the sentence
// the command gate gives, while its neighbour still changes.
func TestFactoryChangeRoutesRefusesAnUnsettledItem(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	effect := FactoryEffect{
		ID: "review-1", Kind: "review", Status: "uncertain",
		WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1,
	}
	unsettled := routeChangeItem(t, f, f.root, "create-1", func(_ *FactoryApproval, dst *FactoryItem) {
		dst.State = "recovering"
		dst.Effects = []FactoryEffect{effect}
	})
	neighbour := routeChangeItem(t, f, f.root, "create-2", nil)
	res := routeChangeController(t, f).ChangeRoutes(reviewerSelection(`{"model":"test/alternate"}`), factoryRouteFilter{}, "req-1", "the reviewer model stalls")
	if res.Refused != 1 || res.Changed != 1 || res.Skipped != 0 || res.Unchanged != 0 {
		t.Fatalf("counts = %+v, want one refusal and one change", res)
	}
	entry := routeChangeOf(t, res, unsettled.ID)
	if entry.Outcome != contract.FactoryRouteRefused {
		t.Fatalf("%s = %+v, want refused", unsettled.ID, entry)
	}
	if want := factoryUnsettledEffectText(&effect, "retry"); entry.Error != want {
		t.Fatalf("error = %q, want %q", entry.Error, want)
	}
	saved, err := f.store.Get(unsettled.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Approvals) != 1 || saved.Version != unsettled.Version {
		t.Fatalf("the refused item was written: %d approvals at version %d, want 1 at %d", len(saved.Approvals), saved.Version, unsettled.Version)
	}
	if got := routeChangeOf(t, res, neighbour.ID); got.Outcome != contract.FactoryRouteChanged {
		t.Fatalf("the neighbour = %+v, want changed", got)
	}
}

// TestFactoryChangeRoutesFiltersByProjectAndItem pins the filters: projectRoot
// and itemIds intersect, and an itemIds entry that names nothing is neither an
// error nor an invented result.
func TestFactoryChangeRoutesFiltersByProjectAndItem(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	other := t.TempDir()
	if err := f.fleet.ws.AddProject(other); err != nil {
		t.Fatal(err)
	}
	first := routeChangeItem(t, f, f.root, "create-1", nil)
	second := routeChangeItem(t, f, f.root, "create-2", nil)
	elsewhere := routeChangeItem(t, f, other, "create-3", nil)
	res := routeChangeController(t, f).ChangeRoutes(reviewerSelection(`{"model":"test/alternate"}`),
		factoryRouteFilter{ProjectRoot: f.root, ItemIDs: []string{first.ID, elsewhere.ID, "ghost"}}, "req-1", "only the first")
	if res.Changed != 1 || res.Skipped != 2 || res.Unchanged != 0 || res.Refused != 0 {
		t.Fatalf("counts = %+v, want one change and two skips", res)
	}
	if got := routeChangeOf(t, res, first.ID); got.Outcome != contract.FactoryRouteChanged {
		t.Fatalf("the named item = %+v, want changed", got)
	}
	if got := routeChangeOf(t, res, second.ID); got.Outcome != contract.FactoryRouteSkipped || strings.TrimSpace(got.Error) == "" {
		t.Fatalf("the unnamed item = %+v, want skipped with a sentence", got)
	}
	if got := routeChangeOf(t, res, elsewhere.ID); got.Outcome != contract.FactoryRouteSkipped || !strings.Contains(got.Error, "another project") {
		t.Fatalf("the other project's item = %+v, want skipped for its project", got)
	}
	for _, entry := range res.Results {
		if entry.ItemID == "ghost" {
			t.Fatalf("the result invented an entry for an id that names no item: %+v", entry)
		}
		if entry.Outcome == contract.FactoryRouteRefused {
			t.Fatalf("an unknown id was refused rather than skipped: %+v", entry)
		}
	}
	saved, err := f.store.Get(elsewhere.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Version != elsewhere.Version || len(saved.Approvals) != 1 {
		t.Fatalf("the other project's item was written: %d approvals at version %d", len(saved.Approvals), saved.Version)
	}
}

// TestFactoryChangeRoutesReportsRoleLabels pins the result's role table: a
// two-role request reports both roles by the labels a person reads, and an
// unchanged item reports no role as having moved.
func TestFactoryChangeRoutesReportsRoleLabels(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	item := routeChangeItem(t, f, f.root, "create-1", nil)
	c := routeChangeController(t, f)
	sel := factoryRouteSelection{
		reviewer:            json.RawMessage(`{"model":"test/alternate"}`),
		hasReviewer:         true,
		followUpReviewer:    json.RawMessage(`{"model":"test/fast"}`),
		hasFollowUpReviewer: true,
	}
	res := c.ChangeRoutes(sel, factoryRouteFilter{}, "req-1", "the reviewer and its follow-up move")
	changed := routeChangeOf(t, res, item.ID)
	if changed.Outcome != contract.FactoryRouteChanged {
		t.Fatalf("outcome = %q, want changed", changed.Outcome)
	}
	want := []contract.FactoryRouteRoleChange{
		{Role: "reviewer", From: "test/model", To: "test/alternate"},
		{Role: "followUpReviewer", From: "-", To: "test/fast"},
	}
	if len(changed.Roles) != len(want) {
		t.Fatalf("roles = %+v, want %+v", changed.Roles, want)
	}
	for n := range want {
		if changed.Roles[n] != want[n] {
			t.Fatalf("role %d = %+v, want %+v", n, changed.Roles[n], want[n])
		}
	}
	// Every role a changed entry names states a move. An unchanged entry names
	// the same roles with `from == to`, which is how it says "nothing to
	// change" while still reporting what was asked about.
	for _, r := range changed.Roles {
		if r.From == r.To {
			t.Fatalf("the changed entry names %+v, a role whose route did not move", r)
		}
	}
	again := c.ChangeRoutes(sel, factoryRouteFilter{}, "req-2", "the same change again")
	unchanged := routeChangeOf(t, again, item.ID)
	if unchanged.Outcome != contract.FactoryRouteUnchanged {
		t.Fatalf("outcome = %q, want unchanged", unchanged.Outcome)
	}
	wantSame := []contract.FactoryRouteRoleChange{
		{Role: "reviewer", From: "test/alternate", To: "test/alternate"},
		{Role: "followUpReviewer", From: "test/fast", To: "test/fast"},
	}
	if len(unchanged.Roles) != len(wantSame) {
		t.Fatalf("roles = %+v, want %+v", unchanged.Roles, wantSame)
	}
	for n := range wantSame {
		if unchanged.Roles[n] != wantSame[n] {
			t.Fatalf("role %d = %+v, want %+v", n, unchanged.Roles[n], wantSame[n])
		}
	}
}

// TestAFactoryRouteChangeCarriesItsPictures: a route change moves the routes
// and nothing else, the approved pictures included — they are part of what the
// carried-over plan hash binds, so dropping them would leave a revision whose
// hash names pictures it no longer holds (pictures P1).
func TestAFactoryRouteChangeCarriesItsPictures(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	png := testPNG(4)
	sha, err := f.store.pictures.put(png)
	if err != nil {
		t.Fatal(err)
	}
	picture := FactoryPicture{Name: "shot.png", About: "a shot", SHA256: sha, Bytes: len(png)}
	created, err := f.store.Create(f.handoff("create-pics-route", f.root), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	item, err := f.store.Update(created.ID, "approve-pics-route", created.Version, json.RawMessage(`{"approve":true}`), func(dst *FactoryItem) error {
		conf := dst.Draft.Config
		conf.RepoID = "repo-1"
		conf.ProjectRoot = f.root
		conf.TargetBranch = "main"
		conf.Native = true
		conf.ImplementerRouting = factoryDefaultsRouting()
		conf.ReviewerRouting = factoryDefaultsRouting()
		approval := FactoryApproval{
			Revision:   1,
			Plan:       dst.Draft.Plan,
			Spec:       dst.Draft.Spec,
			Pictures:   []FactoryPicture{picture},
			Config:     conf,
			ApprovedAt: time.Now(),
		}
		approval.PlanHash = factoryApprovalHashFor(approval.Plan, approval.Spec, approval.EditSnapshot, approval.AcceptanceCriteriaDigest, approval.Pictures)
		dst.Approvals = []FactoryApproval{approval}
		dst.Grants = []FactoryGrant{{ID: "initial", Reason: "initial approval", AdditionalRounds: 5, At: time.Now()}}
		dst.State = "queued"
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	before := item.Approvals[len(item.Approvals)-1]
	res := routeChangeController(t, f).ChangeRoutes(reviewerSelection(`{"model":"test/alternate"}`), factoryRouteFilter{}, "req-pics-route", "the reviewer model stalls")
	if res.Changed != 1 {
		t.Fatalf("route change = %+v, want one changed item", res)
	}
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(saved.Approvals))
	}
	after := saved.Approvals[1]
	if len(after.Pictures) != 1 || after.Pictures[0] != before.Pictures[0] {
		t.Fatalf("route change pictures = %+v, want the approval's %+v", after.Pictures, before.Pictures)
	}
	if after.PlanHash != factoryApprovalHashFor(after.Plan, after.Spec, after.EditSnapshot, after.AcceptanceCriteriaDigest, after.Pictures) {
		t.Fatalf("the route revision's hash does not bind the pictures it holds")
	}
}

// TestFactoryChangeRoutesKeepsTheEvidence proves a bulk route change leaves the
// reviews and checks written against the revision before it standing, and
// carries what that revision froze.
func TestFactoryChangeRoutesKeepsTheEvidence(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	source := &FactorySource{Path: "docs/plan.md"}
	item := routeChangeItem(t, f, f.root, "create-1", func(a *FactoryApproval, _ *FactoryItem) { a.PlanFrom = source })
	c := routeChangeController(t, f)
	for n, route := range []string{`{"model":"test/alternate"}`, `{"model":"test/another"}`} {
		if res := c.ChangeRoutes(reviewerSelection(route), factoryRouteFilter{}, "req", "moving"); res.Changed != 1 {
			t.Fatalf("change %d = %+v, want one changed item", n, res)
		}
	}
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Approvals) != 3 || !factoryRevisionCurrent(saved, 1) || !factoryRevisionCurrent(saved, 2) {
		t.Fatalf("revisions = %d, want 1 and 2 still current after two bulk changes", len(saved.Approvals))
	}
	last := saved.Approvals[2]
	if !last.RouteOnly || last.PlanFrom == nil || last.PlanFrom.Path != source.Path {
		t.Fatalf("approval = %+v, want it marked route-only with its plan's source", last)
	}
}

// TestUnmarkedBulkRouteChangeStaysCurrent proves an item a bulk change moved
// before those were marked route-only keeps its evidence, and that a retry's
// revision, unmarked on purpose, does not.
func TestUnmarkedBulkRouteChangeStaysCurrent(t *testing.T) {
	at := time.Date(2026, 12, 25, 15, 38, 24, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		events  []time.Duration
		message string
		change  func(*FactoryApproval)
		want    bool
	}{
		{name: "a bulk change", events: []time.Duration{98 * time.Millisecond}, want: true},
		{name: "a retry", events: []time.Duration{0}},
		{name: "a retry, then the same move again", events: []time.Duration{0, time.Second}},
		{name: "an event long after", events: []time.Duration{2 * time.Minute}},
		{name: "another move's event", events: []time.Duration{time.Second}, message: "reviewer route - -> x"},
		{name: "no event"},
		{name: "a bulk change's event and another plan", events: []time.Duration{time.Second}, change: func(a *FactoryApproval) { a.Plan = "another plan" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := setRouteItem("checking")
			next := i.Approvals[0]
			next.Revision, next.ApprovedAt = 2, at
			next.Config.ReviewerRouting = json.RawMessage(setRouteNewReviewer)
			message := tc.message
			if message == "" {
				message = factoryRouteChangeMessage(i.Approvals[0].Config, next.Config)
			}
			if tc.change != nil {
				tc.change(&next)
			}
			i.Approvals = append(i.Approvals, next)
			for _, after := range tc.events {
				i.History = append(i.History, FactoryEvent{At: at.Add(after), Kind: "route_changed", Message: message})
			}
			if got := factoryRevisionCurrent(i, 1); got != tc.want {
				t.Fatalf("revision 1 current = %v, want %v", got, tc.want)
			}
		})
	}
}
