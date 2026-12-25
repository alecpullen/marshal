package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// restackEffects is the controller's effect seam in the restack tests: the
// restack effect is the real adapter, so the base a test asserts and the rebase
// it reads are the ones the factory makes against a disposable repository, and
// the steps around it are answered without a worker.
type restackEffects struct {
	t     *testing.T
	fleet *Fleet
	real  *factoryEffects
	// observedBase is the base SHA the forge reports for the delivery pull
	// request. A stacked pull request's base is its need's branch, so this is
	// the need's head as the forge last read it.
	observedBase string
	// fixedBase models a forge that reports a pull request's base as the branch
	// stood when the pull request was opened and never moves it
	// (factoryRoundPRBase): every answer keeps naming observedBase, whatever the
	// factory has moved the item onto since.
	fixedBase bool
	// mergeable is what the forge says about merging the delivery pull request.
	mergeable string
	seen      []string
	// done ends a worker's turn that is still running when the test is over.
	done chan struct{}
}

func (e *restackEffects) Observe(_ context.Context, i FactoryItem) (FactoryObservation, error) {
	o := FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, BaseSHA: i.BaseSHA}
	if len(i.PRs) > 0 {
		pr := i.PRs[len(i.PRs)-1]
		pr.BaseSHA = e.observedBase
		pr.Mergeable = e.mergeable
		o.PR = &pr
		o.HeadSHA = pr.HeadSHA
		o.RemoteHead = pr.HeadSHA
	}
	if len(i.Rounds) > 0 {
		head := i.Rounds[len(i.Rounds)-1].HeadSHA
		o.CI = &FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: head, Status: "completed", Conclusion: "success"}}}
		o.HeadSHA = head
		o.RemoteHead = head
	}
	return o, nil
}

func (e *restackEffects) Execute(ctx context.Context, i FactoryItem, effect FactoryEffect) (FactoryOutcome, error) {
	e.seen = append(e.seen, effect.Kind)
	switch effect.Kind {
	case "restack", "stack":
		return e.real.Execute(ctx, i, effect)
	case "park", "resume":
		a, ok := e.fleet.ws.Agent(effect.Worker.AgentID)
		if !ok {
			return FactoryOutcome{}, fmt.Errorf("unknown agent %s", effect.Worker.AgentID)
		}
		a.FactoryParked = effect.Kind == "park"
		if err := e.fleet.ws.PutAgent(a); err != nil {
			return FactoryOutcome{}, err
		}
		return FactoryOutcome{EffectID: effect.ID, Confirmed: true}, nil
	case "spawn":
		w := FactoryWorker{AgentID: effect.WorkerRole + "-" + effect.ID, SessionID: "session-" + effect.ID, Role: effect.WorkerRole, SpawnEffectID: effect.ID}
		return FactoryOutcome{EffectID: effect.ID, Confirmed: true, Worker: &w}, nil
	case "set_ready", "set_draft":
		if len(i.PRs) == 0 {
			return FactoryOutcome{}, fmt.Errorf("no delivery pull request")
		}
		pr := i.PRs[len(i.PRs)-1]
		pr.Draft = effect.Kind == "set_draft"
		pr.HeadSHA = effect.ExpectedHead
		pr.BaseSHA = effect.ExpectedBase
		if e.fixedBase {
			// The forge answers with the base it has always reported.
			pr.BaseSHA = e.observedBase
		}
		return FactoryOutcome{EffectID: effect.ID, Confirmed: true, PR: &pr}, nil
	case "implement", "review", "describe":
		// No worker runs here, so the turn has no report to give. It stays
		// under way: an answer without one is a recovery decision, and whether
		// a test saw that depended on how soon the answer landed.
		select {
		case <-ctx.Done():
		case <-e.done:
		}
		return FactoryOutcome{}, fmt.Errorf("the test ended while the %s turn was under way", effect.Kind)
	}
	return FactoryOutcome{EffectID: effect.ID, Confirmed: true}, nil
}

// restackFixture is a disposable repository, the journal a need and a dependent
// share, and the effects seam that runs the real restack against the
// implementer's checkout.
type restackFixture struct {
	t       *testing.T
	fleet   *Fleet
	store   *FactoryStore
	ctrl    *FactoryController
	effects *restackEffects
	// bare is the repository, work a clone where a need's branch is made and
	// pushed, and base the commit both sides start from.
	bare string
	work string
	base string
	now  time.Time
	// need is the ready item a dependent is built on, and dep the stacked item
	// the tests move; depWork is the implementer's checkout of its branch.
	need    FactoryItem
	dep     FactoryItem
	depWork string
	needAt  string
	depAt   string
}

// newRestackFixture builds the journal and the repositories one restack test
// needs: a ready need with one commit on a branch of its own, and a dependent
// stacked on that head, published, waiting for CI with a parked implementer.
//
// Both sides change f.txt, one line each, so a test says exactly which line the
// need moves next — which is what decides whether the rebase is clean, clean
// with different patches, or a conflict.
// newRestackJournal builds the repositories and the journal one restack test
// needs, with no items in it yet: a bare repository, a clone where a need's
// branch is made, a store, and the controller whose effects seam runs the real
// restack.
func newRestackJournal(t *testing.T) *restackFixture {
	t.Helper()
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "checkout")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	// Both sides change f.txt, one line each, so a test says exactly which line
	// the need moves next — which is what decides whether the rebase is clean,
	// clean with different patches, or a conflict.
	writeLines(t, work, "f.txt", numberedLines(20))
	gitText(t, work, "add", "f.txt")
	gitText(t, work, "commit", "-m", "the file both sides change")
	gitText(t, work, "push", "origin", "main")
	base := gitText(t, work, "rev-parse", "HEAD")

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(func() { fleet.Close() })
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	effects := &restackEffects{t: t, fleet: fleet, mergeable: "clean", done: make(chan struct{})}
	effects.real = NewFactoryEffects(fleet).(*factoryEffects)
	c := NewFactoryController(store, effects, func() time.Time { return now })
	c.admitAfterRecovery()
	t.Cleanup(func() { _ = c.Quiesce() })
	// Cleanups run last first, so a turn still under way ends before Quiesce
	// waits for it.
	t.Cleanup(func() { close(effects.done) })
	return &restackFixture{t: t, fleet: fleet, store: store, ctrl: c, effects: effects, bare: bare, work: work, base: base, now: now}
}

// attachImplementer registers the worker whose checkout the dependent's restack
// runs in: the journal's agent, its checkout, and the runtime both name.
func (f *restackFixture) attachImplementer(t *testing.T) {
	t.Helper()
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
	if err := f.fleet.ws.PutAgent(Agent{ID: worker.AgentID, SessionID: worker.SessionID, Project: f.depWork, SourceKind: "git", SourceRef: "repo", FactoryItemID: f.dep.ID, FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}); err != nil {
		t.Fatal(err)
	}
	// The runtime is planted rather than started, so it carries a registry of
	// its own: the fleet's inbox reads it on its next pass, and a runtime without
	// one is not a shape production ever builds.
	child := &Child{Transport: newFakeAgent()}
	f.fleet.runtimes[worker.AgentID] = &agentRuntime{id: worker.AgentID, root: f.depWork, reg: NewRegistry(child), sessionID: worker.SessionID, sourceKind: "git"}
	f.fleet.sessionAgent[worker.SessionID] = worker.AgentID
}

// stackJournal is the journal a published first round leaves: the spawn, the
// implement, the publish and the park of one implementer.
func stackJournal(worker FactoryWorker, head, tree string) []FactoryEffect {
	return []FactoryEffect{
		{ID: "spawn-dep", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-dep", Confirmed: true, Worker: &worker}},
		{ID: "implement-1", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "implement-1", Confirmed: true}},
		{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "publish-1", Confirmed: true, HeadSHA: head, TreeSHA: tree}},
		{ID: "park-1", Kind: "park", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, Worker: &worker, Outcome: &FactoryOutcome{EffectID: "park-1", Confirmed: true}},
	}
}

func newRestackFixture(t *testing.T) *restackFixture {
	t.Helper()
	f := newRestackJournal(t)

	f.need = f.queue("need")
	f.dep = f.queue("dependent")

	// The need's ready work: one line changed on a branch of its own.
	gitText(t, f.work, "checkout", "-b", f.need.Branch, "main")
	setLine(t, f.work, "line 12", "line 12 need")
	gitText(t, f.work, "add", "-A")
	gitText(t, f.work, "commit", "-m", "need work")
	gitText(t, f.work, "push", "origin", f.need.Branch)
	f.needAt = gitText(t, f.work, "rev-parse", "HEAD")
	gitText(t, f.work, "checkout", "main")
	f.need = f.readyNeed(f.needAt)

	// The dependent's own work: one commit on top of the need's head, published
	// to its own branch, in the checkout its implementer holds.
	depWork := filepath.Join(t.TempDir(), "dependent")
	gitText(t, "", "clone", f.bare, depWork)
	gitText(t, depWork, "config", "user.email", "test@example.com")
	gitText(t, depWork, "config", "user.name", "Test")
	gitText(t, depWork, "checkout", "-B", f.dep.Branch, f.needAt)
	setLine(t, depWork, "line 10", "line 10 dependent")
	gitText(t, depWork, "add", "f.txt")
	gitText(t, depWork, "commit", "-m", "the dependent's work")
	gitText(t, depWork, "push", "origin", f.dep.Branch)
	f.depWork = depWork
	f.depAt = gitText(t, depWork, "rev-parse", "HEAD")
	tree := gitText(t, depWork, "rev-parse", "HEAD^{tree}")
	f.dep = f.stackedDependent(f.depAt, tree)
	f.attachImplementer(t)

	f.effects.observedBase = f.needAt
	return f
}

// queue creates and approves one item, which puts it at the bottom of the queue.
func (f *restackFixture) queue(name string) FactoryItem {
	f.t.Helper()
	return f.queueNeeding(name)
}

// queueNeeding creates and approves one item that needs the given items.
func (f *restackFixture) queueNeeding(name string, needs ...string) FactoryItem {
	f.t.Helper()
	req := factoryReq()
	req.RequestID = "create-" + name
	req.Title = name
	req.Config.TargetBranch = "main"
	req.Needs = needs
	// One round of allowance, so a round derived past it is one the allowance
	// would otherwise refuse: the conflicted-restack test rests on that.
	req.Config.MaxRounds = 1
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

// onNeedBranch makes one commit on the need's branch, pushes it, and answers the
// new head. It is how a test moves the need: the branch only ever grows, so the
// commit a dependent was built on stays in its history.
func (f *restackFixture) onNeedBranch(edit func()) string {
	f.t.Helper()
	return f.commitOnBranch(f.need, edit)
}

// commitOnBranch makes one commit on the item's branch, pushes it, and answers
// the new head.
func (f *restackFixture) commitOnBranch(item FactoryItem, edit func()) string {
	f.t.Helper()
	gitText(f.t, f.work, "checkout", item.Branch)
	edit()
	gitText(f.t, f.work, "add", "-A")
	gitText(f.t, f.work, "commit", "-m", "work for "+item.Title)
	gitText(f.t, f.work, "push", "origin", item.Branch)
	head := gitText(f.t, f.work, "rev-parse", "HEAD")
	gitText(f.t, f.work, "checkout", "main")
	return head
}

// repairNeed moves the need the way a repair round does: a new commit on its
// branch and the need ready again at the new head.
func (f *restackFixture) repairNeed(edit func()) string {
	f.t.Helper()
	head := f.onNeedBranch(edit)
	f.need = f.readyNeed(head)
	f.effects.observedBase = head
	return head
}

// repairNeedOnAFixedBase moves the need the way a repair round does on a forge
// that reports a pull request's base as the branch stood when the pull request
// was opened and never moves it (factoryRoundPRBase): the observation keeps
// naming the head the pull request was opened with, so only the journal's own
// record of the need's head can say the need moved.
func (f *restackFixture) repairNeedOnAFixedBase(edit func()) string {
	f.t.Helper()
	head := f.onNeedBranch(edit)
	f.need = f.readyNeed(head)
	return head
}

// readyNeed records the need as ready on head: the state that lets a dependent
// be built on its work.
func (f *restackFixture) readyNeed(head string) FactoryItem {
	f.t.Helper()
	saved, err := f.store.Update(f.need.ID, "ready-"+head, f.need.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.BaseSHA = f.base
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-need", HeadRef: dst.Branch, BaseRef: "main", HeadSHA: head, BaseSHA: f.base, State: "open", Mergeable: "clean"}}
		return nil
	}, f.now)
	if err != nil {
		f.t.Fatalf("ready need: %v", err)
	}
	return saved
}

// branchFromMain creates the item's branch from the target branch, commits what
// edit wrote, pushes it, and answers the head the item's ready work stands on.
func (f *restackFixture) branchFromMain(item FactoryItem, edit func()) string {
	f.t.Helper()
	gitText(f.t, f.work, "checkout", "-B", item.Branch, "main")
	edit()
	gitText(f.t, f.work, "add", "-A")
	gitText(f.t, f.work, "commit", "-m", "work for "+item.Title)
	gitText(f.t, f.work, "push", "origin", item.Branch)
	head := gitText(f.t, f.work, "rev-parse", "HEAD")
	gitText(f.t, f.work, "checkout", "main")
	return head
}

// stackedDependent shapes the dependent as the journal holds it once its first
// round is published: stacked on the need, the delivery pull request open on the
// need's branch, the implementer parked and the item waiting for CI.
func (f *restackFixture) stackedDependent(head, tree string) FactoryItem {
	f.t.Helper()
	return f.stackedOn(f.needAt, &FactoryStack{BaseBranch: f.need.Branch, Kind: factoryStackNeed, State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: f.need.ID, HeadSHA: f.needAt}}}, head, tree)
}

// stackedOn shapes the dependent as the journal holds it once its first round is
// published on base, with the stack the plan recorded and its delivery pull
// request open on that stack's branch.
func (f *restackFixture) stackedOn(base string, stack *FactoryStack, head, tree string) FactoryItem {
	f.t.Helper()
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}
	needs := make([]string, 0, len(stack.Needs))
	for _, need := range stack.Needs {
		needs = append(needs, need.ItemID)
	}
	saved, err := f.store.Update(f.dep.ID, "stacked", f.dep.Version, json.RawMessage(`{"stacked":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.BaseSHA = base
		dst.Needs = needs
		dst.Stack = stack
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: head, TreeSHA: tree, StartedAt: f.now}}
		dst.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: dst.Branch, BaseRef: stack.BaseBranch, HeadSHA: head, BaseSHA: base, State: "open", Draft: true}}
		dst.Workers = []FactoryWorker{worker}
		dst.Effects = stackJournal(worker, head, tree)
		return nil
	}, f.now)
	if err != nil {
		f.t.Fatalf("stack the dependent: %v", err)
	}
	return saved
}

// reviewed makes the dependent's newest round carry a clean review of its head:
// the state a ready item is in.
func (f *restackFixture) reviewed() FactoryItem {
	f.t.Helper()
	saved, err := f.store.Update(f.dep.ID, "reviewed", f.dep.Version, json.RawMessage(`{"reviewed":true}`), func(dst *FactoryItem) error {
		r := &dst.Rounds[len(dst.Rounds)-1]
		r.Review = &FactoryReport{OperationID: "review-1", Outcome: "complete", Summary: "fine", InputsAccessible: true, BaseSHA: r.BaseSHA, HeadSHA: r.HeadSHA, Findings: []ReviewFinding{}}
		r.FinishedAt = f.now
		return nil
	}, f.now)
	if err != nil {
		f.t.Fatalf("review the dependent: %v", err)
	}
	f.dep = saved
	return saved
}

// ready makes the dependent a ready item: the review is clean and the delivery
// pull request is no longer a draft.
func (f *restackFixture) ready() FactoryItem {
	f.t.Helper()
	f.reviewed()
	saved, err := f.store.Update(f.dep.ID, "ready", f.dep.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.PRs[len(dst.PRs)-1].Draft = false
		return nil
	}, f.now)
	if err != nil {
		f.t.Fatalf("ready the dependent: %v", err)
	}
	f.dep = saved
	return saved
}

// schedule advances the dependent one step through the scheduler.
func (f *restackFixture) schedule() FactoryItem {
	f.t.Helper()
	f.dep = startScheduled(f.t, f.ctrl, f.store, f.dep.ID)
	return f.dep
}

// scheduledUntil runs the scheduler until the dependent's effects stop moving,
// and answers the item as the journal holds it. A decision ends the walk: it is
// the person's turn, and nothing further is derived.
func (f *restackFixture) scheduledUntil() FactoryItem {
	f.t.Helper()
	for n := 0; n < 8; n++ {
		before := len(f.dep.Effects)
		item := f.schedule()
		if item.Decision != nil {
			return item
		}
		if len(item.Effects) == before {
			return item
		}
	}
	return f.dep
}

// restacked runs the scheduler until the dependent's restack has completed.
func (f *restackFixture) restacked() FactoryItem {
	f.t.Helper()
	for n := 0; n < 8; n++ {
		item := f.schedule()
		for _, e := range item.Effects {
			if e.Kind == "restack" && e.Status == "completed" {
				return item
			}
		}
		if item.Decision != nil {
			f.t.Fatalf("the item stopped for the person: %+v", item.Decision)
		}
	}
	f.t.Fatalf("no restack was dispatched: %+v", f.dep.Effects)
	return FactoryItem{}
}

// pushed answers the remote branch's head, or "" when the remote has no such
// branch.
func (f *restackFixture) pushed(branch string) string {
	f.t.Helper()
	out, err := exec.Command("git", "-C", f.bare, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// lastEffect answers the dependent's newest effect.
func (f *restackFixture) lastEffect(item FactoryItem) FactoryEffect {
	f.t.Helper()
	if len(item.Effects) == 0 {
		f.t.Fatal("the item has no effects")
	}
	return item.Effects[len(item.Effects)-1]
}

// numberedLines is the body of a file long enough that two changes far apart
// merge cleanly and two changes on one line conflict.
func numberedLines(n int) []string {
	lines := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	return lines
}

func writeLines(t *testing.T, dir, name string, lines []string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setLine replaces the one line of f.txt that reads old with want, so a test
// changes exactly the line it names.
func setLine(t *testing.T, dir, old, want string) {
	t.Helper()
	path := filepath.Join(dir, "f.txt")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	found := false
	for n, line := range lines {
		if line == old {
			lines[n] = want
			found = true
		}
	}
	if !found {
		t.Fatalf("%s holds no line %q", path, old)
	}
	writeLines(t, dir, "f.txt", lines)
}

// TestFactoryNeedRepairRestacksItsDependent is the goal of the step: a need
// takes a repair round and becomes ready at a new head, and the dependent
// stacked on the old one is rebased onto the new head and published — with no
// conflict decision, and on a base its own delivery pull request now records.
func TestFactoryNeedRepairRestacksItsDependent(t *testing.T) {
	f := newRestackFixture(t)
	oldHead := f.needAt
	newHead := f.repairNeed(func() { setLine(t, f.work, "line 12 need", "line 12 need repaired") })
	if newHead == oldHead {
		t.Fatal("the need did not move")
	}

	item := f.restacked()
	if item.Decision != nil {
		t.Fatalf("a moved need raised %+v", item.Decision)
	}
	for _, ev := range item.History {
		if ev.Kind == "conflict" {
			t.Fatalf("a moved need raised a conflict: %+v", item.History)
		}
	}
	if item.Stack == nil || len(item.Stack.Needs) != 1 {
		t.Fatalf("stack is %+v", item.Stack)
	}
	if item.Stack.Needs[0].HeadSHA != newHead || item.Stack.State != factoryStackStacked {
		t.Fatalf("the stack still records %+v, want the need at %s", item.Stack, newHead)
	}
	if item.BaseSHA != newHead {
		t.Fatalf("base sha is %q, want the need's new head %q", item.BaseSHA, newHead)
	}
	r := item.Rounds[len(item.Rounds)-1]
	if r.BaseSHA != newHead {
		t.Fatalf("round base is %q, want the new base", r.BaseSHA)
	}
	if r.HeadSHA == f.depAt {
		t.Fatal("the round still stands on the head it published before the restack")
	}
	if got := f.pushed(item.Branch); got != r.HeadSHA {
		t.Fatalf("the remote branch is at %q, want the rebased head %q", got, r.HeadSHA)
	}
	// The item's own commit sits directly on the new base: the rebase replayed
	// it and nothing else.
	if parents := strings.Fields(gitText(t, f.bare, "rev-list", "--parents", "-n", "1", r.HeadSHA)); len(parents) != 2 || parents[1] != newHead {
		t.Fatalf("the rebased head %s has parents %v, want %s alone", r.HeadSHA, parents, newHead)
	}
	if item.PRs[len(item.PRs)-1].HeadSHA != r.HeadSHA || item.PRs[len(item.PRs)-1].BaseSHA != newHead {
		t.Fatalf("the delivery pull request records %+v", item.PRs[len(item.PRs)-1])
	}
	if item.State != "checking" {
		t.Fatalf("state is %q, want the item waiting for CI", item.State)
	}
}

// TestFactoryConflictedRestackBecomesATurn proves a rebase git cannot apply is
// not a decision and not a wasted round: the item stands on the new base, an
// implementer turn names that base and the paths, and the turn is the round
// that resolves them.
func TestFactoryConflictedRestackBecomesATurn(t *testing.T) {
	f := newRestackFixture(t)
	// The need moves the very line the dependent changed.
	newHead := f.repairNeed(func() { setLine(t, f.work, "line 10", "line 10 need") })

	item := f.restacked()
	if item.Decision != nil {
		t.Fatalf("a conflicted rebase raised a decision: %+v", item.Decision)
	}
	if !factoryHistoryHas(item, "restack_conflict") {
		t.Fatalf("no restack_conflict event: %+v", item.History)
	}
	if got := f.pushed(item.Branch); got != f.depAt {
		t.Fatalf("a conflicted restack published %q, want the remote left at %q", got, f.depAt)
	}
	item = f.schedule()
	e := f.lastEffect(item)
	if e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("the conflicted restack derived %+v (decision %+v)", e, item.Decision)
	}
	if e.Round != 2 {
		t.Fatalf("the turn is round %d, want the repair round", e.Round)
	}
	// The allowance is spent: the item was granted no additional rounds. A turn
	// that resolves a rebase conflict does not consume one (spec §4.3).
	if factoryAllowance(item) >= 2 {
		t.Fatalf("the fixture granted %d rounds, so the allowance proves nothing", factoryAllowance(item))
	}
	if item.Decision != nil {
		t.Fatalf("the exhausted allowance decided instead of deriving the turn: %+v", item.Decision)
	}
	if item.BaseSHA != newHead || item.Rounds[len(item.Rounds)-1].BaseSHA != newHead {
		t.Fatalf("the item stands on %q and the new round on %q, want %q", item.BaseSHA, item.Rounds[len(item.Rounds)-1].BaseSHA, newHead)
	}
	prompt, err := BuildFactoryPrompt(item, e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{newHead, "conflicts in", "f.txt", "git merge " + newHead, "never rebase", "never force-push"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the turn's prompt lacks %q:\n%s", want, prompt)
		}
	}
}

// TestFactoryReadyDependentReturnsToDraftToRestack proves a ready dependent is
// returned to draft before it is rebased: a ready pull request must not be
// rewritten under its reviewer or its checks, and the draft is not a conflict.
func TestFactoryReadyDependentReturnsToDraftToRestack(t *testing.T) {
	f := newRestackFixture(t)
	f.ready()
	f.repairNeed(func() { setLine(t, f.work, "line 12 need", "line 12 need repaired") })

	first := f.schedule()
	e := f.lastEffect(first)
	if e.Kind != "set_draft" || e.Status != "completed" {
		t.Fatalf("a ready dependent derived %+v, want the draft first", e)
	}
	if first.Decision != nil {
		t.Fatalf("the draft raised %+v", first.Decision)
	}
	if !factoryHistoryHas(first, "restack_pending") {
		t.Fatalf("the draft did not record the restack it precedes: %+v", first.History)
	}
	item := f.restacked()
	if item.Decision != nil {
		t.Fatalf("the restack after the draft raised %+v", item.Decision)
	}
	if item.Stack == nil || item.Stack.Needs[0].HeadSHA != f.need.PRs[0].HeadSHA {
		t.Fatalf("the stack is %+v, want the need's new head", item.Stack)
	}
	if item.State != "checking" {
		t.Fatalf("state is %q, want the item waiting for CI on the rebased head", item.State)
	}
}

// TestFactoryUnrelatedBaseChangeIsStillAConflict proves the restack is not a way
// around ownership: a base change the needs do not explain is the conflict it
// always was, and no rebase is attempted.
func TestFactoryUnrelatedBaseChangeIsStillAConflict(t *testing.T) {
	f := newRestackFixture(t)
	// The forge reports a base nobody moved: the need still stands where the
	// stack recorded it.
	f.effects.observedBase = "0123456789abcdef0123456789abcdef01234567"

	item := f.scheduledUntil()
	if item.Decision == nil || item.Decision.Kind != "conflict" {
		t.Fatalf("an unexplained base change raised %+v, want a conflict", item.Decision)
	}
	for _, e := range item.Effects {
		if e.Kind == "restack" {
			t.Fatalf("an unexplained base change was restacked: %+v", item.Effects)
		}
	}
	if got := f.pushed(item.Branch); got != f.depAt {
		t.Fatalf("the remote branch moved to %q", got)
	}
}

// TestFactoryRestackPushesWithALease proves the one force-push the factory makes
// is leased: the item's own published head is replaced, and a branch someone
// else moved is refused rather than overwritten.
func TestFactoryRestackPushesWithALease(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}

	// The item's own next commit, unpublished: the head a restack publishes.
	setLine(t, f.depWork, "line 11", "line 11 dependent")
	gitText(t, f.depWork, "add", "f.txt")
	gitText(t, f.depWork, "commit", "-m", "the dependent's next work")
	rebased := gitText(t, f.depWork, "rev-parse", "HEAD")

	head, tree, err := g.PublishLease(ctx, f.dep, worker, f.depAt)
	if err != nil {
		t.Fatalf("a lease on the item's own head was refused: %v", err)
	}
	if head != rebased || tree == "" {
		t.Fatalf("published %q/%q, want the rebased head %q", head, tree, rebased)
	}
	if got := f.pushed(f.dep.Branch); got != rebased {
		t.Fatalf("the remote branch is at %q, want %q", got, rebased)
	}

	// Someone else pushes over the branch after the item published.
	other := filepath.Join(t.TempDir(), "someone")
	gitText(t, "", "clone", f.bare, other)
	gitText(t, other, "config", "user.email", "other@example.com")
	gitText(t, other, "config", "user.name", "Other")
	gitText(t, other, "checkout", "-B", f.dep.Branch, "origin/"+f.dep.Branch)
	writeLines(t, other, "someone.txt", []string{"someone else's work"})
	gitText(t, other, "add", "someone.txt")
	gitText(t, other, "commit", "-m", "someone else's work")
	gitText(t, other, "push", "origin", f.dep.Branch)
	theirs := gitText(t, other, "rev-parse", "HEAD")

	setLine(t, f.depWork, "line 13", "line 13 dependent")
	gitText(t, f.depWork, "add", "f.txt")
	gitText(t, f.depWork, "commit", "-m", "the dependent's later work")
	if _, _, err := g.PublishLease(ctx, f.dep, worker, rebased); err == nil {
		t.Fatal("a lease over someone else's push succeeded")
	}
	if got := f.pushed(f.dep.Branch); got != theirs {
		t.Fatalf("the remote branch is at %q, want the other person's %q", got, theirs)
	}
}

// TestFactoryCleanRestackCarriesTheReview proves a rebase that replayed the same
// patches does not buy a second review: the round records the head the review
// saw, the ready check accepts it, and the item goes to set_ready after its
// checks pass on the rebased head.
func TestFactoryCleanRestackCarriesTheReview(t *testing.T) {
	f := newRestackFixture(t)
	reviewed := f.reviewed()
	oldHead := reviewed.Rounds[len(reviewed.Rounds)-1].HeadSHA
	// The need moves a file the dependent never touched, so the item's own patch
	// is replayed unchanged.
	f.repairNeed(func() {
		writeLines(t, f.work, "notes.md", []string{"the need's own notes"})
	})

	item := f.restacked()
	if item.Decision != nil {
		t.Fatalf("a clean rebase raised %+v", item.Decision)
	}
	r := item.Rounds[len(item.Rounds)-1]
	if r.CarriedReviewFrom != oldHead {
		t.Fatalf("carried review is %q, want the head the review saw %q", r.CarriedReviewFrom, oldHead)
	}
	if r.Review == nil || r.Review.HeadSHA != oldHead {
		t.Fatalf("the review was replaced: %+v", r.Review)
	}
	// The item waits for CI on the rebased head, and then goes straight to ready:
	// the carried review satisfies the ready check, so no reviewer is spawned.
	item = f.schedule()
	if f.lastEffect(item).Kind == "park" {
		item = f.schedule()
	}
	e := f.lastEffect(item)
	if e.Kind != "set_ready" || e.Status != "completed" {
		t.Fatalf("a carried review derived %+v (decision %+v), want set_ready", e, item.Decision)
	}
	if item.State != "ready" {
		t.Fatalf("state is %q, want the carried review to have reached ready", item.State)
	}
	for _, effect := range item.Effects {
		if effect.Kind == "spawn" && effect.WorkerRole == "reviewer" && effect.CreatedAt.After(r.StartedAt) {
			t.Fatalf("a carried review spawned a reviewer: %+v", item.Effects)
		}
	}
	if item.Decision != nil {
		t.Fatalf("a carried review was conflicted: %+v", item.Decision)
	}
}

// TestFactoryChangedPatchIsReviewedAgain proves the carrying rule is about the
// patches, not the base: a rebase that applies cleanly but changes what the
// item's commit looks like is reviewed again.
func TestFactoryChangedPatchIsReviewedAgain(t *testing.T) {
	f := newRestackFixture(t)
	reviewed := f.reviewed()
	oldHead := reviewed.Rounds[len(reviewed.Rounds)-1].HeadSHA
	// The need changes a line inside the dependent's own diff context, which
	// rebases cleanly and leaves a different patch.
	f.repairNeed(func() { setLine(t, f.work, "line 12 need", "line 12 need repaired") })

	item := f.restacked()
	if item.Decision != nil {
		t.Fatalf("a clean rebase raised %+v", item.Decision)
	}
	r := item.Rounds[len(item.Rounds)-1]
	if r.CarriedReviewFrom != "" {
		t.Fatalf("a changed patch carried the review of %s", r.CarriedReviewFrom)
	}
	if r.HeadSHA == oldHead {
		t.Fatal("the round was not rebased")
	}
	// The next step with the checks passed is a reviewer, not ready.
	item = f.advancePastPark()
	e := f.lastEffect(item)
	if e.Kind != "spawn" || e.WorkerRole != "reviewer" {
		t.Fatalf("a changed patch derived %+v (decision %+v), want a reviewer", e, item.Decision)
	}
}

// advancePastPark runs the scheduler until it derives something after the park
// that follows a restack.
func (f *restackFixture) advancePastPark() FactoryItem {
	f.t.Helper()
	item := f.schedule()
	if f.lastEffect(item).Kind == "park" {
		item = f.schedule()
	}
	return item
}

// TestFactoryNeedRepairRestacksItsDependentOnAFixedBaseForge is the same goal as
// TestFactoryNeedRepairRestacksItsDependent on the forge factoryRoundPRBase
// describes and factory_conflict_test.go's fixed-base observation models: one
// that reports a pull request's base as the branch stood when the pull request
// was opened and never moves it. The need still moved, and the stack's own
// record of its head is what says so — the forge's report is not the trigger.
func TestFactoryNeedRepairRestacksItsDependentOnAFixedBaseForge(t *testing.T) {
	f := newRestackFixture(t)
	f.effects.fixedBase = true
	oldHead := f.needAt
	newHead := f.repairNeedOnAFixedBase(func() { setLine(t, f.work, "line 12 need", "line 12 need repaired") })
	if newHead == oldHead {
		t.Fatal("the need did not move")
	}
	// The forge keeps naming the base the pull request was opened with.
	if f.effects.observedBase != oldHead {
		t.Fatalf("the observation reports base %q, want the one the pull request was opened with %q", f.effects.observedBase, oldHead)
	}

	item := f.restacked()
	if item.Decision != nil {
		t.Fatalf("a moved need raised %+v", item.Decision)
	}
	if item.Stack == nil || len(item.Stack.Needs) != 1 || item.Stack.Needs[0].HeadSHA != newHead || item.Stack.State != factoryStackStacked {
		t.Fatalf("the stack records %+v, want the need at %s", item.Stack, newHead)
	}
	if item.BaseSHA != newHead {
		t.Fatalf("base sha is %q, want the need's new head %q", item.BaseSHA, newHead)
	}
	r := item.Rounds[len(item.Rounds)-1]
	if r.BaseSHA != newHead || r.HeadSHA == f.depAt {
		t.Fatalf("the round stands on base %q and head %q, want the rebased work on %q", r.BaseSHA, r.HeadSHA, newHead)
	}
	if parents := strings.Fields(gitText(t, f.bare, "rev-list", "--parents", "-n", "1", r.HeadSHA)); len(parents) != 2 || parents[1] != newHead {
		t.Fatalf("the rebased head %s has parents %v, want %s alone", r.HeadSHA, parents, newHead)
	}
	if got := f.pushed(item.Branch); got != r.HeadSHA {
		t.Fatalf("the remote branch is at %q, want the rebased head %q", got, r.HeadSHA)
	}
}

// TestFactoryCleanRestackOnAFixedBaseForgeReachesReady covers the bookkeeping the
// restack leaves behind: the journal now records the new base, while the forge
// keeps reporting the base the pull request was opened on. That difference is
// the stack's own history, not a revision somebody else made, so it must raise
// no conflict — and the carried review still takes the item to ready.
func TestFactoryCleanRestackOnAFixedBaseForgeReachesReady(t *testing.T) {
	f := newRestackFixture(t)
	f.effects.fixedBase = true
	reviewed := f.reviewed()
	oldHead := reviewed.Rounds[len(reviewed.Rounds)-1].HeadSHA
	// The need moves a file the dependent never touched, so the item's own patch
	// is replayed unchanged and its review is carried.
	newHead := f.repairNeedOnAFixedBase(func() {
		writeLines(t, f.work, "notes.md", []string{"the need's own notes"})
	})

	item := f.restacked()
	if item.Decision != nil {
		t.Fatalf("the restack raised %+v", item.Decision)
	}
	if got := item.Rounds[len(item.Rounds)-1].CarriedReviewFrom; got != oldHead {
		t.Fatalf("carried review is %q, want the head the review saw %q", got, oldHead)
	}
	// The tick after the restack must not read the forge's unchanged base as a
	// change outside factory ownership.
	item = f.schedule()
	if f.lastEffect(item).Kind == "park" {
		item = f.schedule()
	}
	if item.Decision != nil {
		t.Fatalf("the tick after a clean restack raised %+v, want the stack's move read as its own", item.Decision)
	}
	for _, ev := range item.History {
		if ev.Kind == "conflict" {
			t.Fatalf("a clean restack on a fixed-base forge raised a conflict: %+v", item.History)
		}
	}
	e := f.lastEffect(item)
	if e.Kind != "set_ready" || e.Status != "completed" {
		t.Fatalf("the carried review derived %+v (decision %+v), want set_ready", e, item.Decision)
	}
	if item.State != "ready" {
		t.Fatalf("state is %q, want the carried review to have reached ready", item.State)
	}
	if item.BaseSHA != newHead {
		t.Fatalf("base sha is %q, want the restacked base %q", item.BaseSHA, newHead)
	}
}

// TestFactoryIntegrationBaseRestacksOntoNewNeedHeads covers the other half of
// spec §4.3: an integration base is a branch of the item's own, and a restack
// makes a commit that does not descend from the one it published before. The
// re-publish must therefore be leased rather than refused as a non-fast-forward,
// and the item must follow the base it made.
func TestFactoryIntegrationBaseRestacksOntoNewNeedHeads(t *testing.T) {
	ctx := context.Background()
	f := newRestackJournal(t)
	first := f.queue("need")
	second := f.queue("second-need")
	f.dep = f.queueNeeding("dependent", first.ID, second.ID)

	// Two needs, each ready on a branch of its own and changing a different file,
	// so their heads merge into one base cleanly.
	firstHead := f.branchFromMain(first, func() { writeLines(t, f.work, "one.md", []string{"the first need"}) })
	secondHead := f.branchFromMain(second, func() { writeLines(t, f.work, "two.md", []string{"the second need"}) })
	first = readyAs(t, f, first, 1, firstHead)
	second = readyAs(t, f, second, 3, secondHead)

	integration := factoryIntegrationBranch(f.dep.ID)
	plan := &FactoryStack{
		BaseBranch: integration,
		Kind:       factoryStackIntegration,
		State:      factoryStackStacked,
		Needs:      []FactoryStackNeed{{ItemID: first.ID, HeadSHA: firstHead}, {ItemID: second.ID, HeadSHA: secondHead}},
	}
	stacked := f.dep
	stacked.Needs = []string{first.ID, second.ID}
	stacked.Stack = plan
	stacked.PRs = []FactoryPR{{Number: 2, NodeID: "node-dep", HeadRef: stacked.Branch, BaseRef: integration, HeadSHA: "head", BaseSHA: firstHead, State: "open", Draft: true}}

	g := newFactoryGit(f.fleet)
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}

	// The stack the factory makes of them, published to the integration branch.
	oldBase, conflict, err := g.MakeIntegrationBase(ctx, stacked, worker, []string{firstHead, secondHead})
	if err != nil || len(conflict) > 0 {
		t.Fatalf("the integration base: %v (conflict %v)", err, conflict)
	}
	if got := f.pushed(integration); got != oldBase {
		t.Fatalf("the integration branch is at %q, want the base the stack recorded %q", got, oldBase)
	}
	stacked.BaseSHA = oldBase
	stacked.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: oldBase, HeadSHA: "head", TreeSHA: "tree", StartedAt: f.now}}

	// The first need takes a repair round: the base has to be made again on its
	// new head, and the push that publishes it must not be refused as a
	// non-fast-forward over the base this item published before.
	newFirstHead := f.commitOnBranch(first, func() { writeLines(t, f.work, "one.md", []string{"the first need, repaired"}) })
	first = readyAs(t, f, first, 1, newFirstHead)
	restackPlan := &FactoryStack{
		BaseBranch: integration,
		Kind:       factoryStackIntegration,
		State:      factoryStackRestacking,
		Needs:      []FactoryStackNeed{{ItemID: first.ID, HeadSHA: newFirstHead}, {ItemID: second.ID, HeadSHA: secondHead}},
	}
	restacking := stacked
	restacking.Stack = restackPlan

	newBase, conflict, err := f.effects.real.stackBase(ctx, restacking)
	if err != nil {
		t.Fatalf("the restack's integration base was not published: %v", err)
	}
	if len(conflict) > 0 {
		t.Fatalf("the needs conflicted into %v", conflict)
	}
	if newBase == oldBase {
		t.Fatal("the restack made no new base")
	}
	if got := f.pushed(integration); got != newBase {
		t.Fatalf("the integration branch is at %q, want the restacked base %q", got, newBase)
	}
	// The new base is the merge of the moved need's head and the other need's.
	parents := strings.Fields(gitText(t, f.bare, "rev-list", "--parents", "-n", "1", newBase))[1:]
	if len(parents) != 2 || parents[0] != newFirstHead || parents[1] != secondHead {
		t.Fatalf("the base %s has parents %v, want %s and %s", newBase, parents, newFirstHead, secondHead)
	}

	// The item follows it: completing the restack journals the new base as the
	// one it stands on and the one its delivery pull request merges into.
	restacking.Effects = append(restacking.Effects, FactoryEffect{ID: "restack-1", Kind: "restack", Status: "dispatched", WorkerRole: "implementer"})
	item, err := CompleteFactoryEffect(restacking, "restack-1", FactoryOutcome{EffectID: "restack-1", Confirmed: true, BaseSHA: newBase, HeadSHA: "rebased", TreeSHA: "tree"}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	if item.BaseSHA != newBase {
		t.Fatalf("base sha is %q, want the restacked base %q", item.BaseSHA, newBase)
	}
	if r := item.Rounds[len(item.Rounds)-1]; r.BaseSHA != newBase || r.HeadSHA != "rebased" {
		t.Fatalf("the round stands on base %q and head %q, want %q and the rebased head", r.BaseSHA, r.HeadSHA, newBase)
	}
	if p := item.PRs[len(item.PRs)-1]; p.BaseSHA != newBase || p.BaseRef != integration {
		t.Fatalf("the delivery pull request records %+v, want base %s at %q", p, newBase, integration)
	}
}

// TestFactoryRestackReportsPathWithASpace proves a conflicting path is reported
// whole: a name with a space in it is one file the implementer must resolve, not
// two the rebase never mentioned.
func TestFactoryRestackReportsPathWithASpace(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}

	// The dependent's own work adds a file whose name holds a space.
	spaced := filepath.Join(f.depWork, "with space.txt")
	if err := os.WriteFile(spaced, []byte("the dependent's line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, f.depWork, "add", "with space.txt")
	gitText(t, f.depWork, "commit", "-m", "the dependent's file")

	// The need adds the same file with other content, so the rebase conflicts on
	// it.
	newBase := f.onNeedBranch(func() {
		if err := os.WriteFile(filepath.Join(f.work, "with space.txt"), []byte("the need's line\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})

	head, tree, conflicts, err := g.Restack(ctx, f.dep, worker, f.needAt, newBase)
	if err != nil {
		t.Fatalf("a conflicted rebase: %v", err)
	}
	if head != "" || tree != "" {
		t.Fatalf("a conflicted rebase published %q/%q", head, tree)
	}
	if len(conflicts) != 1 || conflicts[0] != "with space.txt" {
		t.Fatalf("conflicts are %q, want the one path %q", conflicts, "with space.txt")
	}
}

// TestFactoryRestackSucceedsWithoutLocalGitIdentity proves Restack replays
// commits even when the worker checkout has no local user.name or user.email
// in .git/config and gitEnv isolates the subprocess from global/system config.
func TestFactoryRestackSucceedsWithoutLocalGitIdentity(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	g := newFactoryGit(f.fleet)
	worker := FactoryWorker{AgentID: "agent-dep", SessionID: "session-dep", Role: "implementer", SpawnEffectID: "spawn-dep"}

	// Production worker clones have no local user.name or user.email in
	// .git/config, and gitEnv isolates the subprocess from system/global config.
	for _, key := range []string{"user.name", "user.email"} {
		_ = exec.Command("git", "-C", f.depWork, "config", "--local", "--unset-all", key).Run()
		if out, err := exec.Command("git", "-C", f.depWork, "config", "--local", "--get", key).CombinedOutput(); err == nil {
			t.Fatalf("expected %s to be unset in %s, got %q", key, f.depWork, out)
		}
	}

	newBase := f.onNeedBranch(func() {
		setLine(t, f.work, "line 2", "line 2 need")
	})

	head, tree, conflicts, err := g.Restack(ctx, f.dep, worker, f.needAt, newBase)
	if err != nil {
		t.Fatalf("Restack failed without local git identity: %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %v", conflicts)
	}
	if head == "" || tree == "" || head == f.depAt {
		t.Fatalf("Restack returned head=%q tree=%q (old=%q), want new rebased commit", head, tree, f.depAt)
	}
	if got := gitText(t, f.depWork, "rev-parse", "HEAD"); got != head {
		t.Fatalf("checkout HEAD is %q, want %q", got, head)
	}
	if got := gitText(t, f.depWork, "rev-parse", "HEAD^{tree}"); got != tree {
		t.Fatalf("checkout tree is %q, want %q", got, tree)
	}
	if status := gitText(t, f.depWork, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("checkout is not clean after Restack: %q", status)
	}
	if _, err := exec.Command("git", "-C", f.depWork, "merge-base", "--is-ancestor", newBase, head).CombinedOutput(); err != nil {
		t.Fatalf("rebased head %s does not descend from newBase %s: %v", head, newBase, err)
	}
	if count := gitText(t, f.depWork, "rev-list", "--count", newBase+".."+head); count != "1" {
		t.Fatalf("rebased commit count on top of newBase is %s, want 1", count)
	}
	if subject := gitText(t, f.depWork, "log", "-1", "--format=%s", head); subject != "the dependent's work" {
		t.Fatalf("rebased commit subject is %q, want %q", subject, "the dependent's work")
	}
	if body := gitText(t, f.depWork, "show", head+":f.txt"); !strings.Contains(body, "line 2 need") || !strings.Contains(body, "line 10 dependent") {
		t.Fatalf("rebased tree missing expected lines:\n%s", body)
	}
	if committer := gitText(t, f.depWork, "log", "-1", "--format=%cn <%ce>", head); committer != "Marshal Factory <factory@marshal.invalid>" {
		t.Fatalf("committer is %q, want Marshal Factory <factory@marshal.invalid>", committer)
	}
}

// TestFactoryNeedRepairingIsAWaitNotAConflict is the December 14 case on
// strix: a need left ready for a repair round and pushed a new head, and its
// dependents, whose pull requests merge into the need's branch, raised "PR
// identity, branch, base, or remote head changed outside factory ownership".
// The restack onto the new head is owed but waits for the need to be ready
// again (errFactoryNeedPending), and the base the forge reports moved because
// the need moved it. That is a wait, not a conflict; once the need is ready
// again the dependent restacks onto its head.
func TestFactoryNeedRepairingIsAWaitNotAConflict(t *testing.T) {
	f := newRestackFixture(t)
	newHead := f.onNeedBranch(func() { setLine(t, f.work, "line 12 need", "line 12 need repaired") })
	f.need = f.readyNeed(newHead)
	needNotReady(t, f)
	f.effects.observedBase = newHead

	waiting := f.schedule()
	if waiting.Decision != nil {
		t.Fatalf("a need in repair raised %+v, want a wait", waiting.Decision)
	}
	for _, ev := range waiting.History {
		if ev.Kind == "conflict" {
			t.Fatalf("a need in repair raised a conflict: %+v", ev)
		}
	}
	for _, e := range waiting.Effects {
		if e.Kind == "restack" {
			t.Fatalf("the dependent restacked onto a need that is not ready: %+v", e)
		}
	}

	needReadyAgain(t, f)
	item := f.restacked()
	if item.Decision != nil {
		t.Fatalf("the restack after the need's repair raised %+v", item.Decision)
	}
	if item.BaseSHA != newHead {
		t.Fatalf("base sha is %q, want the need's new head %q", item.BaseSHA, newHead)
	}
}
