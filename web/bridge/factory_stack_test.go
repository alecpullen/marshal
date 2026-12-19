package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestFactoryIntegrationBranchDoesNotNestUnderTheItemBranch is git's ref
// namespace rule: refs/heads/marshal/factory/<id> and a branch beneath it cannot
// both exist, so a base named marshal/factory/<id>/base would stop a dependent
// item from ever pushing its own branch.
func TestFactoryIntegrationBranchDoesNotNestUnderTheItemBranch(t *testing.T) {
	id := "4af773a3289804fb40a970969e68001d"
	item := "marshal/factory/" + id
	base := factoryIntegrationBranch(id)
	if base == item || strings.HasPrefix(base, item+"/") || strings.HasPrefix(item, base+"/") {
		t.Fatalf("integration branch %q and item branch %q nest in git's ref namespace", base, item)
	}
}

// stackEffects is the controller's effect seam in the stack tests: the `stack`
// effect is the real adapter, so the base a test asserts is the base the factory
// makes, and every other effect is answered without a worker.
type stackEffects struct {
	stack FactoryEffects
	// observation is what every item's observation answers.
	observation FactoryObservation
	seen        []string
}

func (e *stackEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return e.observation, nil
}

func (e *stackEffects) Execute(ctx context.Context, i FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	e.seen = append(e.seen, effect.Kind)
	if effect.Kind == "stack" {
		return e.stack.Execute(ctx, i, effect)
	}
	out := FactoryOutcome{EffectID: effect.ID, Confirmed: true}
	if effect.Kind == "spawn" {
		out.Worker = &FactoryWorker{AgentID: "worker-" + effect.ID, SessionID: "session-" + effect.ID, Role: effect.WorkerRole, SpawnEffectID: effect.ID}
	}
	return out, nil
}

// stackFixture is a disposable repository, the journal the controller drives and
// the effects seam that runs the real stack effect against it.
type stackFixture struct {
	t     *testing.T
	fleet *Fleet
	store *FactoryStore
	ctrl  *FactoryController
	// work is a clone of the repository, where a need's branch is made and
	// pushed; base is the commit every need stands on.
	work string
	bare string
	base string
	now  time.Time
}

func newStackFixture(t *testing.T) *stackFixture {
	t.Helper()
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "checkout")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	base := gitText(t, work, "rev-parse", "HEAD")
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(func() { fleet.Close() })
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	effects := &stackEffects{stack: NewFactoryEffects(fleet), observation: FactoryObservation{BaseSHA: base, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	c := NewFactoryController(s, effects, func() time.Time { return now })
	c.admitAfterRecovery()
	t.Cleanup(func() { _ = c.Quiesce() })
	return &stackFixture{t: t, fleet: fleet, store: s, ctrl: c, work: work, bare: bare, base: base, now: now}
}

// queue creates and approves one item, which puts it at the bottom of the queue.
func (f *stackFixture) queue(name string, needs ...string) FactoryItem {
	f.t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	req.Needs = needs
	draft, err := f.store.Create(req, f.now)
	if err != nil {
		f.t.Fatalf("create %s: %v", name, err)
	}
	approved, err := f.ctrl.Command(context.Background(), draft.ID, FactoryCommand{RequestID: "approve-" + name, Kind: "approve", ExpectedVersion: draft.Version})
	if err != nil {
		f.t.Fatalf("approve %s: %v", name, err)
	}
	return approved
}

// branch writes one file on the item's own branch, pushes it, and answers the
// head the item's ready work stands on.
func (f *stackFixture) branch(item FactoryItem, path, content string) string {
	f.t.Helper()
	gitText(f.t, f.work, "checkout", "-B", item.Branch, "main")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(f.work, path)), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.work, path), []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
	gitText(f.t, f.work, "add", "--", path)
	gitText(f.t, f.work, "commit", "-m", "work for "+item.Title)
	gitText(f.t, f.work, "push", "origin", item.Branch)
	head := gitText(f.t, f.work, "rev-parse", "HEAD")
	gitText(f.t, f.work, "checkout", "main")
	return head
}

// ready shapes an item as a need its dependents may start on: the delivery PR
// is open on the item's own branch at head.
func (f *stackFixture) ready(item FactoryItem, head string) FactoryItem {
	f.t.Helper()
	saved, err := f.store.Update(item.ID, "ready-"+item.ID, item.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.BaseSHA = f.base
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", HeadSHA: head, BaseSHA: f.base, State: "open"}}
		return nil
	}, f.now)
	if err != nil {
		f.t.Fatalf("ready %s: %v", item.Title, err)
	}
	return saved
}

// merged shapes an item as a need that is already on the target branch.
func (f *stackFixture) merged(item FactoryItem, head string) FactoryItem {
	f.t.Helper()
	saved, err := f.store.Update(item.ID, "merged-"+item.ID, item.Version, json.RawMessage(`{"merged":true}`), func(dst *FactoryItem) error {
		dst.State = "closed"
		dst.BaseSHA = f.base
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", HeadSHA: head, BaseSHA: f.base, State: "merged"}}
		return nil
	}, f.now)
	if err != nil {
		f.t.Fatalf("merge %s: %v", item.Title, err)
	}
	return saved
}

// schedule advances one item through the scheduler and answers its record.
func (f *stackFixture) schedule(item FactoryItem) FactoryItem {
	f.t.Helper()
	return startScheduled(f.t, f.ctrl, f.store, item.ID)
}

// pushed answers the remote branch's head, or "" when the remote has no such
// branch.
func (f *stackFixture) pushed(branch string) string {
	f.t.Helper()
	out, err := exec.Command("git", "-C", f.bare, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// parents answers a commit's parents, which is how a test says a base is the
// merge of the needs' heads.
func (f *stackFixture) parents(sha string) []string {
	f.t.Helper()
	return strings.Fields(gitText(f.t, f.bare, "rev-list", "--parents", "-n", "1", sha))[1:]
}

// TestFactoryStackedItemStartsOnItsNeed proves a queued item with one unmerged
// need makes that need's branch and head its base (spec §4.2): its BaseSHA is
// the need's head and its delivery PR is created against the need's branch.
func TestFactoryStackedItemStartsOnItsNeed(t *testing.T) {
	f := newStackFixture(t)
	need := f.queue("need")
	dependent := f.queue("dependent", need.ID)
	needHead := f.branch(need, "docs/need.md", "the need\n")
	need = f.ready(need, needHead)

	stacked := f.schedule(dependent)
	if len(stacked.Effects) != 1 || stacked.Effects[0].Kind != "stack" || stacked.Effects[0].Status != "completed" {
		t.Fatalf("the dependent's first effect is not a completed stack: %+v", stacked.Effects)
	}
	if stacked.BaseSHA != needHead {
		t.Fatalf("base sha is %q, want the need's head %q", stacked.BaseSHA, needHead)
	}
	if stacked.Stack == nil {
		t.Fatal("the stack was not journalled")
	}
	if stacked.Stack.Kind != "need" || stacked.Stack.BaseBranch != need.Branch || stacked.Stack.State != "stacked" {
		t.Fatalf("stack is %+v, want a stacked need on %s", stacked.Stack, need.Branch)
	}
	if len(stacked.Stack.Needs) != 1 || stacked.Stack.Needs[0].ItemID != need.ID || stacked.Stack.Needs[0].HeadSHA != needHead || stacked.Stack.Needs[0].Merged {
		t.Fatalf("stack needs %+v, want %s at %s", stacked.Stack.Needs, need.ID, needHead)
	}

	// The base is the need's branch, so the delivery PR is created against it.
	forge := &stackForge{}
	effects := &factoryEffects{openForge: openForgeWith(forge, forge)}
	if _, err := effects.Execute(context.Background(), stacked, FactoryEffect{ID: "pr", Kind: "create_pr"}); err != nil {
		t.Fatalf("create_pr: %v", err)
	}
	if forge.findBase != need.Branch || forge.created.Base != need.Branch {
		t.Fatalf("the dependent's PR was created against %q (found %q), want the need's branch %s", forge.created.Base, forge.findBase, need.Branch)
	}
	if forge.created.Head != dependent.Branch {
		t.Fatalf("the PR head is %q, want %s", forge.created.Head, dependent.Branch)
	}
}

// stackForge records the base a delivery pull request is created against.
type stackForge struct {
	factoryForgeStubs
	findBase string
	created  PRRequest
	pr       *FactoryPR
}

func (f *stackForge) CreatePR(_ context.Context, _ Repo, req PRRequest, _ Credential) (PR, error) {
	f.created = req
	f.pr = &FactoryPR{Number: 1, URL: "https://forge/pull/1", NodeID: "node", HeadRef: req.Head, BaseRef: req.Base, HeadSHA: "pr-head", BaseSHA: "pr-base", State: "open", Draft: req.Draft}
	return PR{Number: 1, URL: f.pr.URL}, nil
}

func (f *stackForge) FindFactoryPR(_ context.Context, _ Repo, _, base string, _ Credential) (*FactoryPR, error) {
	f.findBase = base
	return f.pr, nil
}

func (f *stackForge) GetFactoryPR(_ context.Context, _ Repo, _ int, _ Credential) (FactoryPR, error) {
	if f.pr == nil {
		return FactoryPR{}, errors.New("no pull request")
	}
	return *f.pr, nil
}

func (f *stackForge) ObserveFactoryCI(context.Context, Repo, string, Credential) (FactoryCI, error) {
	return FactoryCI{Complete: true}, nil
}

func (f *stackForge) SetFactoryDraft(_ context.Context, _ Repo, _ FactoryPR, _ bool, _ Credential) error {
	return nil
}

// TestFactoryTwoNeedsMakeAnIntegrationBase proves several unmerged needs are
// merged, in rank order, into one commit on the item's integration branch, which
// is pushed and used as the base (spec §4.2).
func TestFactoryTwoNeedsMakeAnIntegrationBase(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	// The ranks decide the merge order, so this test says what they are.
	first = f.ready(first, f.branch(first, "docs/first.md", "the first need\n"))
	second = f.ready(second, f.branch(second, "docs/second.md", "the second need\n"))

	stacked := f.schedule(dependent)
	if stacked.Stack == nil || stacked.Stack.Kind != "integration" {
		t.Fatalf("stack is %+v, want an integration base", stacked.Stack)
	}
	branch := factoryIntegrationBranch(dependent.ID)
	if stacked.Stack.BaseBranch != branch {
		t.Fatalf("the integration base branch is %q, want %q", stacked.Stack.BaseBranch, branch)
	}
	if stacked.BaseSHA == "" || stacked.Stack.State != "stacked" {
		t.Fatalf("base sha is %q and state %q, want a stacked base", stacked.BaseSHA, stacked.Stack.State)
	}
	if got := f.pushed(branch); got != stacked.BaseSHA {
		t.Fatalf("the integration branch is at %q, want %q", got, stacked.BaseSHA)
	}
	parents := f.parents(stacked.BaseSHA)
	if len(parents) != 2 || parents[0] != first.PRs[0].HeadSHA || parents[1] != second.PRs[0].HeadSHA {
		t.Fatalf("the base %s has parents %v, want the two needs' heads %s and %s", stacked.BaseSHA, parents, first.PRs[0].HeadSHA, second.PRs[0].HeadSHA)
	}
	if len(stacked.Stack.Needs) != 2 || stacked.Stack.Needs[0].ItemID != first.ID || stacked.Stack.Needs[1].ItemID != second.ID {
		t.Fatalf("stack needs %+v, want %s then %s in rank order", stacked.Stack.Needs, first.ID, second.ID)
	}
	if factoryPRBase(stacked) != branch {
		t.Fatalf("the PR base is %q, want the integration branch %q", factoryPRBase(stacked), branch)
	}

	// The item starts on that commit once the stack is done.
	spawned := f.schedule(stacked)
	if len(spawned.Effects) != 2 || spawned.Effects[1].Kind != "spawn" || spawned.Effects[1].ExpectedBase != stacked.BaseSHA {
		t.Fatalf("the dependent did not start on its base: %+v", spawned.Effects)
	}
}

// TestFactoryConflictingNeedsAskThePerson proves a base the needs cannot share
// is a question, not a base: nothing is pushed and the item gets a need_conflict
// decision naming the two needs (spec §4.2).
func TestFactoryConflictingNeedsAskThePerson(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	first = f.ready(first, f.branch(first, "docs/notes.md", "the first need\n"))
	second = f.ready(second, f.branch(second, "docs/notes.md", "the second need\n"))

	asked := f.schedule(dependent)
	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
		t.Fatalf("conflicting needs raised no need_conflict decision: %+v", asked.Decision)
	}
	for _, need := range []FactoryItem{first, second} {
		if !strings.Contains(asked.Decision.Reason, need.Title) || !strings.Contains(asked.Decision.Reason, need.ID[:8]) {
			t.Fatalf("the decision reason %q does not name need %q (%s)", asked.Decision.Reason, need.Title, need.ID[:8])
		}
		if strings.Contains(asked.Decision.Reason, need.ID) {
			t.Fatalf("the decision reason %q prints the full id of need %s", asked.Decision.Reason, need.ID)
		}
	}
	if got := f.pushed(factoryIntegrationBranch(dependent.ID)); got != "" {
		t.Fatalf("a conflicting base was pushed at %q", got)
	}
	if asked.BaseSHA != "" || asked.Stack != nil {
		t.Fatalf("a conflicting stack left base %q and stack %+v, want neither", asked.BaseSHA, asked.Stack)
	}
	if asked.State != "needs_input" {
		t.Fatalf("the item is %q, want needs_input", asked.State)
	}
	for _, e := range asked.Effects {
		if e.Kind == "spawn" {
			t.Fatalf("the item started on a base that was never made: %+v", asked.Effects)
		}
	}

	// The question is raised once: a second pass writes nothing.
	if again := f.schedule(asked); again.Version != asked.Version {
		t.Fatalf("the question was raised twice: version %d, want %d", again.Version, asked.Version)
	}
}

// TestAnsweredNeedConflictStacksAgainOnceItsNeedsMerge is the live box's
// stuck item: two needs could not share a base, the person answered the
// need_conflict with a retry, and nothing stacked the item again although
// both needs have since merged. The first pass returns the item to the
// queue, the second stacks it on the target branch, and the third starts it
// there (factory-polish R1).
func TestAnsweredNeedConflictStacksAgainOnceItsNeedsMerge(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	first = f.ready(first, f.branch(first, "docs/notes.md", "the first need\n"))
	second = f.ready(second, f.branch(second, "docs/notes.md", "the second need\n"))
	asked := f.schedule(dependent)
	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
		t.Fatalf("conflicting needs raised no need_conflict decision: %+v", asked.Decision)
	}

	first = f.merged(first, first.PRs[0].HeadSHA)
	second = f.merged(second, second.PRs[0].HeadSHA)
	retried, err := f.ctrl.Command(context.Background(), asked.ID, FactoryCommand{Kind: "retry", RequestID: "retry-conflict", ExpectedVersion: asked.Version, DecisionID: asked.Decision.ID, AdditionalRounds: 1, Reason: "both needs have merged; stack the item again"})
	if err != nil {
		t.Fatal(err)
	}
	if retried.State != "repairing" || retried.Decision != nil {
		t.Fatalf("retry: state=%s decision=%+v", retried.State, retried.Decision)
	}

	queued := f.schedule(retried)
	if queued.State != "queued" || queued.Decision != nil || len(queued.Effects) != 1 || !historyHas(queued, "need_conflict_answered") {
		t.Fatalf("the answered conflict did not return the item to the queue: state=%s decision=%+v effects=%+v history=%+v", queued.State, queued.Decision, queued.Effects, queued.History)
	}
	restacked := f.schedule(queued)
	stacks := 0
	for _, e := range restacked.Effects {
		if e.Kind == "stack" {
			stacks++
		}
	}
	if stacks != 2 || restacked.Stack == nil || restacked.Stack.Kind != factoryStackTarget || restacked.Stack.BaseBranch != "main" || restacked.BaseSHA != f.base {
		t.Fatalf("the item was not stacked on the target: stacks=%d stack=%+v base=%q want %q effects=%+v", stacks, restacked.Stack, restacked.BaseSHA, f.base, restacked.Effects)
	}
	spawned := f.schedule(restacked)
	if len(spawned.Effects) != 3 || spawned.Effects[2].Kind != "spawn" || spawned.Effects[2].ExpectedBase != f.base {
		t.Fatalf("the item did not start on its new base: %+v", spawned.Effects)
	}
}

// TestDropNeedAnswersANeedConflictDecision: the decision a conflicting stack
// raises names its needs, and dropping one of them answers it — the item
// returns to the queue on its remaining need and is stacked on it
// (factory-polish R2).
func TestDropNeedAnswersANeedConflictDecision(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	first = f.ready(first, f.branch(first, "docs/notes.md", "the first need\n"))
	second = f.ready(second, f.branch(second, "docs/notes.md", "the second need\n"))
	asked := f.schedule(dependent)
	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
		t.Fatalf("conflicting needs raised no need_conflict decision: %+v", asked.Decision)
	}
	if asked.Decision.NeedID != first.ID && asked.Decision.NeedID != second.ID {
		t.Fatalf("the decision's needId %q names neither need", asked.Decision.NeedID)
	}
	if len(asked.Decision.NeedIDs) != 2 {
		t.Fatalf("the decision does not name both needs: %+v", asked.Decision.NeedIDs)
	}
	for _, need := range []FactoryItem{first, second} {
		if asked.Decision.NeedIDs[0] != need.ID && asked.Decision.NeedIDs[1] != need.ID {
			t.Fatalf("the decision's needIds %v do not name %s", asked.Decision.NeedIDs, need.ID)
		}
	}

	dropped, err := f.ctrl.Command(context.Background(), asked.ID, FactoryCommand{Kind: "drop_need", RequestID: "drop-first", ExpectedVersion: asked.Version, DecisionID: asked.Decision.ID, Queue: &FactoryQueueCommand{ItemID: first.ID}})
	if err != nil {
		t.Fatalf("drop_need was refused for the decision it answers: %v", err)
	}
	if dropped.Decision != nil || dropped.State != "queued" || len(dropped.Needs) != 1 || dropped.Needs[0] != second.ID {
		t.Fatalf("the item did not return to the queue on its remaining need: state=%s decision=%+v needs=%v", dropped.State, dropped.Decision, dropped.Needs)
	}
	restacked := f.schedule(dropped)
	if restacked.Stack == nil || restacked.Stack.Kind != factoryStackNeed || restacked.Stack.BaseBranch != factoryNeedBranch(second) || restacked.BaseSHA == "" {
		t.Fatalf("the item was not stacked on its remaining need: stack=%+v base=%q", restacked.Stack, restacked.BaseSHA)
	}
}

// TestANeedConflictResolvesItselfOnceEveryNeedMerges: a need_conflict question
// waits while any need it is about is unmerged, and once every one has merged
// the factory withdraws it, journals why, and stacks the item on the target
// (factory-polish R3).
func TestANeedConflictResolvesItselfOnceEveryNeedMerges(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	first = f.ready(first, f.branch(first, "docs/notes.md", "the first need\n"))
	second = f.ready(second, f.branch(second, "docs/notes.md", "the second need\n"))
	asked := f.schedule(dependent)
	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
		t.Fatalf("conflicting needs raised no need_conflict decision: %+v", asked.Decision)
	}

	first = f.merged(first, first.PRs[0].HeadSHA)
	if waiting := f.schedule(asked); waiting.Decision == nil || waiting.Decision.Kind != "need_conflict" || historyHas(waiting, "need_conflict_resolved") {
		t.Fatalf("the question was withdrawn while one need is unmerged: decision=%+v history=%+v", waiting.Decision, waiting.History)
	}

	second = f.merged(second, second.PRs[0].HeadSHA)
	resolved := f.schedule(asked)
	if resolved.Decision != nil || resolved.State != "queued" || !historyHas(resolved, "need_conflict_resolved") {
		t.Fatalf("the question was not withdrawn once every need merged: state=%s decision=%+v history=%+v", resolved.State, resolved.Decision, resolved.History)
	}
	restacked := f.schedule(resolved)
	if restacked.Stack == nil || restacked.Stack.Kind != factoryStackTarget || restacked.BaseSHA != f.base {
		t.Fatalf("the item was not stacked on the target: stack=%+v base=%q want %q", restacked.Stack, restacked.BaseSHA, f.base)
	}
}

// TestStoppingAnItemIsNotUndoneByTheConflictItAnswered: a person pressed Stop
// on an item whose need_conflict question the merged needs have since answered.
// The stop owns the item, so the scheduler neither withdraws the question nor
// stacks the item again: the item stops with no base made (factory-polish R1,
// R3).
func TestStoppingAnItemIsNotUndoneByTheConflictItAnswered(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	first = f.ready(first, f.branch(first, "docs/notes.md", "the first need\n"))
	second = f.ready(second, f.branch(second, "docs/notes.md", "the second need\n"))
	asked := f.schedule(dependent)
	if asked.Decision == nil || asked.Decision.Kind != "need_conflict" {
		t.Fatalf("conflicting needs raised no need_conflict decision: %+v", asked.Decision)
	}

	first = f.merged(first, first.PRs[0].HeadSHA)
	second = f.merged(second, second.PRs[0].HeadSHA)
	stopped, err := f.ctrl.Command(context.Background(), asked.ID, FactoryCommand{Kind: "stop", RequestID: "stop-conflict", ExpectedVersion: asked.Version})
	if err != nil {
		t.Fatal(err)
	}
	if stopped.State != "stopping" {
		t.Fatalf("stop: state=%s", stopped.State)
	}

	waited := f.schedule(stopped)
	if waited.State == "queued" || historyHas(waited, "need_conflict_resolved") || historyHas(waited, "need_conflict_answered") {
		t.Fatalf("the scheduler undid the stop: state=%s decision=%+v history=%+v", waited.State, waited.Decision, waited.History)
	}
	if waited.BaseSHA != "" || waited.Stack != nil {
		t.Fatalf("the stopped item was given base %q and stack %+v", waited.BaseSHA, waited.Stack)
	}
	stacks := 0
	for _, e := range waited.Effects {
		if e.Kind == "stack" {
			stacks++
		}
	}
	if stacks != 1 {
		t.Fatalf("the stopped item was stacked again: %+v", waited.Effects)
	}
}

// TestFactoryMergedNeedsStartFromTheTarget proves an item whose needs have all
// merged starts on the target branch's head, as an item with no needs does
// (spec §4.2).
func TestFactoryMergedNeedsStartFromTheTarget(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	first = f.merged(first, f.branch(first, "docs/first.md", "the first need\n"))
	second = f.merged(second, f.branch(second, "docs/second.md", "the second need\n"))

	stacked := f.schedule(dependent)
	if stacked.Stack == nil || stacked.Stack.Kind != "target" || stacked.Stack.BaseBranch != "main" {
		t.Fatalf("stack is %+v, want the target branch", stacked.Stack)
	}
	target := gitText(t, f.bare, "rev-parse", "refs/heads/main")
	if stacked.BaseSHA != target {
		t.Fatalf("base sha is %q, want the target head %q", stacked.BaseSHA, target)
	}
	if len(stacked.Stack.Needs) != 2 {
		t.Fatalf("stack needs %+v, want both needs", stacked.Stack.Needs)
	}
	for _, need := range stacked.Stack.Needs {
		if !need.Merged {
			t.Fatalf("need %+v is not recorded as merged", need)
		}
	}
	if factoryPRBase(stacked) != "main" {
		t.Fatalf("the PR base is %q, want the target branch", factoryPRBase(stacked))
	}
	if got := f.pushed(factoryIntegrationBranch(dependent.ID)); got != "" {
		t.Fatalf("a target-branch base made an integration branch at %q", got)
	}
}

// TestFactoryMergedAndUnmergedNeedsStandOnTheTarget covers spec §4.3: a merged
// need contributes the target branch's head, because its work is only there. A
// dependent waiting on one merged need and one unmerged need therefore stands on
// an integration of the unmerged head on the target's, not on the surviving
// need's branch — which would leave the merged need's work out of its base.
func TestFactoryMergedAndUnmergedNeedsStandOnTheTarget(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	firstHead := f.branch(first, "docs/first.md", "the first need\n")
	secondHead := f.branch(second, "docs/second.md", "the second need\n")
	// The person merges the first need's pull request into the target branch.
	gitText(t, f.work, "checkout", "main")
	gitText(t, f.work, "merge", "--no-ff", "-m", "merge the first need", firstHead)
	gitText(t, f.work, "push", "origin", "main")
	target := gitText(t, f.work, "rev-parse", "HEAD")
	first = f.merged(first, firstHead)
	second = f.ready(second, secondHead)

	stacked := f.schedule(dependent)
	branch := factoryIntegrationBranch(dependent.ID)
	if stacked.Stack == nil || stacked.Stack.Kind != factoryStackIntegration || stacked.Stack.BaseBranch != branch {
		t.Fatalf("stack is %+v, want an integration base on %s", stacked.Stack, branch)
	}
	// The base contains the merged need's work: it stands on the target head,
	// and the file the merged need added is in it.
	if !gitSucceeds(f.bare, "merge-base", "--is-ancestor", target, stacked.BaseSHA) {
		t.Fatalf("the base %s does not descend from the target head %s", stacked.BaseSHA, target)
	}
	if out, err := exec.Command("git", "-C", f.bare, "cat-file", "-e", stacked.BaseSHA+":docs/first.md").CombinedOutput(); err != nil {
		t.Fatalf("the base lacks the merged need's work: %v: %s", err, out)
	}
	parents := f.parents(stacked.BaseSHA)
	if len(parents) != 2 || parents[0] != target || parents[1] != secondHead {
		t.Fatalf("the base %s has parents %v, want the target head %s and the unmerged need %s", stacked.BaseSHA, parents, target, secondHead)
	}
	// The stack's recorded needs carry each contribution: the merged need says
	// so, and the unmerged one names its head.
	if len(stacked.Stack.Needs) != 2 || !stacked.Stack.Needs[0].Merged || stacked.Stack.Needs[1].Merged || stacked.Stack.Needs[1].HeadSHA != secondHead {
		t.Fatalf("stack needs %+v, want %s merged and %s at %s", stacked.Stack.Needs, first.ID, second.ID, secondHead)
	}
	if factoryPRBase(stacked) != branch {
		t.Fatalf("the PR base is %q, want the integration branch %q", factoryPRBase(stacked), branch)
	}
	if got := f.pushed(branch); got != stacked.BaseSHA {
		t.Fatalf("the integration branch is at %q, want %q", got, stacked.BaseSHA)
	}

	// The dependent's delivery pull request is created against that branch.
	forge := &stackForge{}
	effects := &factoryEffects{openForge: openForgeWith(forge, forge)}
	if _, err := effects.Execute(context.Background(), stacked, FactoryEffect{ID: "pr", Kind: "create_pr"}); err != nil {
		t.Fatalf("create_pr: %v", err)
	}
	if forge.created.Base != branch || forge.findBase != branch {
		t.Fatalf("the PR was created against %q (found %q), want %s", forge.created.Base, forge.findBase, branch)
	}
}

// TestFactoryLegacyItemNeverStacks proves an item with no needs starts exactly
// as it always did: it derives a spawn, never a stack, and the journal it writes
// carries no stack field, so a record written before stacks existed replays byte
// for byte (spec §4.2).
func TestFactoryLegacyItemNeverStacks(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	effects := &loopEffects{store: s, observation: FactoryObservation{BaseSHA: "base"}}
	c := NewFactoryController(s, effects, func() time.Time { return now })
	defer c.Quiesce()
	item := queueItem(t, c, s, "legacy", now)
	c.admitAfterRecovery()

	started := startScheduled(t, c, s, item.ID)
	if len(started.Effects) != 1 || started.Effects[0].Kind != "spawn" {
		t.Fatalf("a legacy item did not derive a spawn: %+v", started.Effects)
	}
	if started.Stack != nil {
		t.Fatalf("a legacy item was stacked: %+v", started.Stack)
	}

	b, err := json.Marshal(started)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"stack"`, `"carriedReviewFrom"`} {
		if strings.Contains(string(b), key) {
			t.Fatalf("the journalled item carries %s: %s", key, b)
		}
	}
	// The recorded bytes are what a replay reads back, so the item has to
	// re-marshal to exactly the same bytes.
	var round FactoryItem
	if err := json.Unmarshal(b, &round); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(round)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(b) {
		t.Fatalf("the item does not replay byte for byte:\n%s\n%s", b, again)
	}
}

// TestRestackBaseFailureRePlansAndNamesNeeds proves a restack whose new base
// could not be made does not freeze the plan (factory-polish D5): the effect
// clears the plan, names the conflicting needs on the need_conflict decision,
// drop_need answers that decision, and the derivation re-plans the restack from
// the needs the journal holds now.
func TestRestackBaseFailureRePlansAndNamesNeeds(t *testing.T) {
	f := newStackFixture(t)
	first := f.queue("first")
	second := f.queue("second")
	dependent := f.queue("dependent", first.ID, second.ID)
	firstHead := f.branch(first, "docs/notes.md", "the first need\n")
	secondHead := f.branch(second, "docs/notes.md", "the second need\n")
	first = f.ready(first, firstHead)
	second = f.ready(second, secondHead)

	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
	stacked, err := f.store.Update(dependent.ID, "stacked", dependent.Version, json.RawMessage(`{"stacked":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.BaseSHA = "old-base"
		dst.Needs = []string{first.ID, second.ID}
		dst.Stack = &FactoryStack{
			BaseBranch: factoryIntegrationBranch(dst.ID), Kind: factoryStackIntegration, State: factoryStackRestacking,
			Needs: []FactoryStackNeed{{ItemID: first.ID, HeadSHA: firstHead}, {ItemID: second.ID, HeadSHA: secondHead}},
		}
		dst.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: dst.Branch, BaseRef: factoryIntegrationBranch(dst.ID), HeadSHA: "head", BaseSHA: "old-base", State: "open", Draft: true}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "old-base", HeadSHA: "head", TreeSHA: "tree", StartedAt: f.now}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = []FactoryEffect{
			{ID: "spawn-dep", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-dep", Confirmed: true, Worker: &worker}},
			{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true}},
			{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "publish-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}},
			{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &worker, Outcome: &FactoryOutcome{EffectID: "park-1", Confirmed: true}},
		}
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	view := func(id string) (FactoryItem, bool) {
		for _, item := range f.store.List() {
			if item.ID == id {
				return item, true
			}
		}
		return FactoryItem{}, false
	}
	obs := FactoryObservation{BaseSHA: f.base, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}
	got, e, err := advanceFactory(view, stacked, obs, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "restack" {
		t.Fatalf("a restacking item derived %+v (decision %+v), want a restack", e, got.Decision)
	}

	// The base could not be made: the two heads conflict and no base is named.
	failed, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Error: "conflict", StackConflict: []string{firstHead, secondHead}}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if failed.Stack == nil || failed.Stack.BaseBranch != factoryIntegrationBranch(failed.ID) {
		t.Fatalf("the failed restack left the plan %+v, want the plan it could not make, on the integration branch", failed.Stack)
	}
	if failed.Decision == nil || failed.Decision.Kind != "need_conflict" {
		t.Fatalf("the failed restack raised %+v, want a need_conflict decision", failed.Decision)
	}
	named := failed.Decision.NeedID
	if named != first.ID && named != second.ID {
		t.Fatalf("the decision names need %q, want one of %s or %s", named, first.ID, second.ID)
	}
	// The journal holds what the effect completed with, as the scheduler would
	// have written it.
	failed, err = f.store.Update(failed.ID, "restack-failed", failed.Version, json.RawMessage(`{"restack_failed":true}`), func(dst *FactoryItem) error {
		*dst = failed
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}

	dropped, err := f.ctrl.Command(context.Background(), failed.ID, FactoryCommand{
		RequestID: "drop-named", Kind: "drop_need", ExpectedVersion: failed.Version,
		Queue: &FactoryQueueCommand{ItemID: named},
	})
	if err != nil {
		t.Fatalf("drop_need for the named need: %v", err)
	}
	if dropped.Decision != nil {
		t.Fatalf("drop_need left the decision %+v", dropped.Decision)
	}
	remaining := second
	if named == second.ID {
		remaining = first
	}

	// The item re-plans from the needs the journal holds now: its new plan
	// names the remaining need alone, which is another base branch than the
	// integration branch the delivery pull request records, so the restack
	// follows the retarget the controller's pass makes (spec §4.5).
	deferred, e, err := advanceFactory(view, dropped, obs, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if deferred.Decision != nil || e != nil {
		t.Fatalf("after dropping the conflicting need the item raised %+v and derived %+v, want the retarget it owes", deferred.Decision, e)
	}
	plan, _, err := factoryStackPlan(view, dropped)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Kind != factoryStackNeed || len(plan.Needs) != 1 || plan.Needs[0].ItemID != remaining.ID || plan.BaseBranch != remaining.Branch {
		t.Fatalf("the re-planned plan is %+v, want a restack onto %s alone", plan, remaining.ID)
	}
	retargeted, err := f.store.Update(dropped.ID, "retarget", dropped.Version, json.RawMessage(`{"retargeted":true}`), func(dst *FactoryItem) error {
		plan.State = factoryStackRestacking
		dst.Stack = &plan
		dst.PRs[len(dst.PRs)-1].BaseRef = plan.BaseBranch
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}

	again, e2, err := advanceFactory(view, retargeted, obs, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if e2 == nil || e2.Kind != "restack" {
		t.Fatalf("after the retarget the item derived %+v (decision %+v), want a restack onto the remaining need", e2, again.Decision)
	}
	if again.Stack == nil || again.Stack.Kind != factoryStackNeed || len(again.Stack.Needs) != 1 || again.Stack.Needs[0].ItemID != remaining.ID || again.Stack.State != factoryStackRestacking {
		t.Fatalf("the re-planned stack is %+v, want a restack onto %s alone", again.Stack, remaining.ID)
	}

	// The needs still conflict: the same failure raises the decision again,
	// naming the only remaining need, rather than looping silently.
	failedAgain, err := CompleteFactoryEffect(again, e2.ID, FactoryOutcome{EffectID: e2.ID, Confirmed: true, Error: "conflict", StackConflict: []string{firstHead, secondHead}}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if failedAgain.Stack == nil || failedAgain.Stack.BaseBranch != remaining.Branch {
		t.Fatalf("the repeated failure left the plan %+v, want the plan it could not make, on %s", failedAgain.Stack, remaining.Branch)
	}
	if failedAgain.Decision == nil || failedAgain.Decision.Kind != "need_conflict" || failedAgain.Decision.NeedID != remaining.ID {
		t.Fatalf("the repeated conflicting needs raised %+v, want need_conflict naming %s", failedAgain.Decision, remaining.ID)
	}
}

// TestRestackBaseFailureRePlansWithALiveDeliveryPR proves the re-plan of a
// restack that could not make its base reaches an integration stack and a need
// stack whose delivery pull request the scheduler observes (factory-polish D5).
// The plan that failed keeps the pull request's recorded base readable through
// the ownership check; the question it raised names the conflicting need;
// drop_need answers it; and the next pass derives no conflict outside factory
// ownership, because the new plan stands on another base branch and the restack
// follows the retarget that moves the pull request onto it.
func TestRestackBaseFailureRePlansWithALiveDeliveryPR(t *testing.T) {
	for _, kind := range []string{factoryStackIntegration, factoryStackNeed} {
		t.Run(kind, func(t *testing.T) {
			f := newStackFixture(t)
			first := f.queue("first")
			second := f.queue("second")
			firstHead := f.branch(first, "docs/notes.md", "the first need\n")
			secondHead := f.branch(second, "docs/notes.md", "the second need\n")
			first = f.ready(first, firstHead)
			second = f.ready(second, secondHead)

			needs := []string{first.ID, second.ID}
			conflict := []string{firstHead, secondHead}
			recorded := []FactoryStackNeed{{ItemID: first.ID, HeadSHA: firstHead}, {ItemID: second.ID, HeadSHA: secondHead}}
			baseBranch, stackKind := factoryIntegrationBranch("dependent"), factoryStackIntegration
			if kind == factoryStackNeed {
				needs, conflict, recorded = needs[:1], conflict[:1], recorded[:1]
				baseBranch, stackKind = first.Branch, factoryStackNeed
			}
			dependent := f.queue("dependent", needs...)
			worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
			stacked, err := f.store.Update(dependent.ID, "stacked", dependent.Version, json.RawMessage(`{"stacked":true}`), func(dst *FactoryItem) error {
				dst.State = "checking"
				dst.BaseSHA = "old-base"
				dst.Needs = needs
				dst.Stack = &FactoryStack{BaseBranch: baseBranch, Kind: stackKind, State: factoryStackRestacking, Needs: recorded}
				dst.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: dst.Branch, BaseRef: baseBranch, HeadSHA: "head", BaseSHA: "old-base", State: "open", Draft: true}}
				dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "old-base", HeadSHA: "head", TreeSHA: "tree", StartedAt: f.now}}
				dst.Workers = []FactoryWorker{worker}
				dst.Effects = []FactoryEffect{
					{ID: "spawn-dep", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-dep", Confirmed: true, Worker: &worker}},
					{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true}},
					{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "publish-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}},
					{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &worker, Outcome: &FactoryOutcome{EffectID: "park-1", Confirmed: true}},
				}
				return nil
			}, f.now)
			if err != nil {
				t.Fatal(err)
			}
			view := func(id string) (FactoryItem, bool) {
				for _, item := range f.store.List() {
					if item.ID == id {
						return item, true
					}
				}
				return FactoryItem{}, false
			}
			pr := stacked.PRs[len(stacked.PRs)-1]
			obs := FactoryObservation{
				BaseSHA: f.base, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
				PR: &pr, CI: &FactoryCI{HeadSHA: "head", Complete: true},
			}

			got, e, err := advanceFactory(view, stacked, obs, f.now)
			if err != nil {
				t.Fatal(err)
			}
			if e == nil || e.Kind != "restack" {
				t.Fatalf("a restacking item derived %+v (decision %+v), want a restack", e, got.Decision)
			}

			// The base could not be made: the heads conflict and no base is named.
			failed, err := CompleteFactoryEffect(got, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true, Error: "conflict", StackConflict: conflict}, f.now)
			if err != nil {
				t.Fatal(err)
			}
			if failed.Stack == nil || failed.Stack.BaseBranch != baseBranch {
				t.Fatalf("the failed restack left the plan %+v, want the plan it could not make, on %s", failed.Stack, baseBranch)
			}
			if failed.Decision == nil || failed.Decision.Kind != "need_conflict" {
				t.Fatalf("the failed restack raised %+v, want a need_conflict decision", failed.Decision)
			}
			named := failed.Decision.NeedID
			if named != first.ID && (kind != factoryStackIntegration || named != second.ID) {
				t.Fatalf("the decision names need %q, want one of the conflicting needs", named)
			}
			failed, err = f.store.Update(failed.ID, "restack-failed", failed.Version, json.RawMessage(`{"restack_failed":true}`), func(dst *FactoryItem) error {
				*dst = failed
				return nil
			}, f.now)
			if err != nil {
				t.Fatal(err)
			}

			dropped, err := f.ctrl.Command(context.Background(), failed.ID, FactoryCommand{
				RequestID: "drop-named", Kind: "drop_need", ExpectedVersion: failed.Version,
				Queue: &FactoryQueueCommand{ItemID: named},
			})
			if err != nil {
				t.Fatalf("drop_need for the named need: %v", err)
			}
			if dropped.Decision != nil {
				t.Fatalf("drop_need left the decision %+v", dropped.Decision)
			}

			// The scheduler observes the delivery pull request: the item must not
			// stop on a change outside factory ownership. Its new plan stands on
			// another base branch, so the restack follows the retarget.
			next, e2, err := advanceFactory(view, dropped, obs, f.now)
			if err != nil {
				t.Fatal(err)
			}
			if next.Decision != nil {
				t.Fatalf("after dropping the named need the item raised %+v, want the retarget it owes", next.Decision)
			}
			if e2 != nil {
				t.Fatalf("after dropping the named need the item derived %+v, want nothing until its pull request is retargeted", e2)
			}

			// The controller's retarget pass moves the pull request onto the
			// base branch the new plan names and journals the plan it stands on
			// (retargetDependent).
			plan, _, err := factoryStackPlan(view, dropped)
			if err != nil {
				t.Fatal(err)
			}
			retargeted, err := f.store.Update(dropped.ID, "retarget", dropped.Version, json.RawMessage(`{"retargeted":true}`), func(dst *FactoryItem) error {
				plan.State = factoryStackRestacking
				dst.Stack = &plan
				dst.PRs[len(dst.PRs)-1].BaseRef = plan.BaseBranch
				return nil
			}, f.now)
			if err != nil {
				t.Fatal(err)
			}
			retargetObs := obs
			moved := retargeted.PRs[len(retargeted.PRs)-1]
			retargetObs.PR = &moved

			restacking, e3, err := advanceFactory(view, retargeted, retargetObs, f.now)
			if err != nil {
				t.Fatal(err)
			}
			if e3 == nil || e3.Kind != "restack" {
				t.Fatalf("after the retarget the item derived %+v (decision %+v), want a restack onto the remaining plan", e3, restacking.Decision)
			}
			wantKind, wantBase := factoryStackNeed, second.Branch
			if kind == factoryStackNeed {
				wantKind, wantBase = factoryStackTarget, "main"
			}
			if restacking.Stack == nil || restacking.Stack.Kind != wantKind || restacking.Stack.BaseBranch != wantBase || restacking.Stack.State != factoryStackRestacking {
				t.Fatalf("the re-planned stack is %+v, want a %s stack on %s", restacking.Stack, wantKind, wantBase)
			}
		})
	}
}
