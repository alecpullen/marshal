package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// gitSucceeds reports whether git exited zero with these arguments in dir.
func gitSucceeds(dir string, args ...string) bool {
	c := exec.Command("git", args...)
	c.Dir = dir
	return c.Run() == nil
}

// retargetCall is one pull request base move a test forge was asked to make.
type retargetCall struct {
	Number int
	Base   string
}

// retargetForge is the forge the retargeting tests drive: it records the base
// moves and branch deletions it was asked for, and answers the factory forge
// read capability with "not this test's question".
type retargetForge struct {
	factoryForgeStubs
	mu         sync.Mutex
	moves      []retargetCall
	deleted    []string
	moveErr    error
	deletedErr error
}

func (f *retargetForge) ObserveFactoryCI(context.Context, Repo, string, Credential) (FactoryCI, error) {
	return FactoryCI{}, errors.New("retargeting reads no CI")
}

func (f *retargetForge) FindFactoryPR(context.Context, Repo, string, string, Credential) (*FactoryPR, error) {
	return nil, errors.New("retargeting finds no pull request")
}

func (f *retargetForge) GetFactoryPR(context.Context, Repo, int, Credential) (FactoryPR, error) {
	return FactoryPR{}, errors.New("retargeting reads no pull request")
}

func (f *retargetForge) SetFactoryDraft(context.Context, Repo, FactoryPR, bool, Credential) error {
	return errors.New("retargeting sets no draft")
}

func (f *retargetForge) SetFactoryPRBase(_ context.Context, _ Repo, number int, base string, _ Credential) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.moveErr != nil {
		return f.moveErr
	}
	f.moves = append(f.moves, retargetCall{Number: number, Base: base})
	return nil
}

func (f *retargetForge) DeleteFactoryBranch(_ context.Context, _ Repo, branch string, _ Credential) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deletedErr != nil {
		return f.deletedErr
	}
	f.deleted = append(f.deleted, branch)
	return nil
}

// moved is the base moves the forge was asked for.
func (f *retargetForge) moved() []retargetCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]retargetCall(nil), f.moves...)
}

// removed is the branches the forge was asked to delete.
func (f *retargetForge) removed() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.deleted...)
}

// retargetEffects is the restack fixture's effects seam with a forge opener
// pinned, so the retargeting pass reaches a test forge and the restack it
// triggers still runs the real adapter against the disposable repository.
type retargetEffects struct {
	*restackEffects
	repo     Repo
	base     Forge
	factory  FactoryForge
	cred     Credential
	retarget []string
}

func (e *retargetEffects) forge(context.Context, FactoryItem) (Repo, Forge, FactoryForge, Credential, error) {
	return e.repo, e.base, e.factory, e.cred, nil
}

// newRetargetFixture is the restack fixture with a forge the retargeting pass can
// move pull requests through. The forge answers every base move, so a refusal is
// only the one a test configured.
func newRetargetFixture(t *testing.T, forge Forge) (*restackFixture, *retargetEffects) {
	t.Helper()
	f := newRestackFixture(t)
	effects := &retargetEffects{
		restackEffects: f.effects,
		repo:           Repo{ID: "repo", URL: f.bare},
		base:           forge,
		cred:           Credential{},
	}
	if factory, ok := forge.(FactoryForge); ok {
		effects.factory = factory
	}
	f.ctrl.effects = effects
	return f, effects
}

// needNotReady takes the need out of ready without moving its head: the state a
// need is in when it takes another review or waits for its checks again.
func needNotReady(t *testing.T, f *restackFixture) FactoryItem {
	t.Helper()
	tag := fmt.Sprintf("need-not-ready-%d", f.need.Version)
	saved, err := f.store.Update(f.need.ID, tag, f.need.Version, json.RawMessage(`{"waiting":true}`), func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.PRs[0].State = "open"
		dst.PRs[0].Draft = true
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("take the need out of ready: %v", err)
	}
	f.need = saved
	return saved
}

// needReadyAgain returns the need to ready on the head it already published.
func needReadyAgain(t *testing.T, f *restackFixture) FactoryItem {
	t.Helper()
	tag := fmt.Sprintf("need-ready-again-%d", f.need.Version)
	saved, err := f.store.Update(f.need.ID, tag, f.need.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.PRs[0].Draft = false
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("ready the need again: %v", err)
	}
	f.need = saved
	return saved
}

// needMergedIntoMain journales the need's delivery pull request as merged, which
// is what the factory reads to know its work has landed.
func needMergedIntoMain(t *testing.T, f *restackFixture) FactoryItem {
	t.Helper()
	saved, err := f.store.Update(f.need.ID, "need-merged", f.need.Version, json.RawMessage(`{"merged":true}`), func(dst *FactoryItem) error {
		dst.State = "closed"
		dst.PRs[0].State = "merged"
		dst.PRs[0].BaseRef = "main"
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("merge the need: %v", err)
	}
	f.need = saved
	return saved
}

// landNeedInMain puts the need's work in the target branch the way a person
// merging its pull request does: "merge" keeps the need's commits and adds a
// merge commit, "squash" replaces them with one new commit.
func landNeedInMain(t *testing.T, f *restackFixture, strategy string) string {
	t.Helper()
	gitText(t, f.work, "checkout", "main")
	switch strategy {
	case "squash":
		gitText(t, f.work, "merge", "--squash", f.need.Branch)
		gitText(t, f.work, "commit", "-m", "the need, squashed")
	default:
		gitText(t, f.work, "merge", "--no-ff", "-m", "merge the need", f.need.Branch)
	}
	gitText(t, f.work, "push", "origin", "main")
	return gitText(t, f.work, "rev-parse", "HEAD")
}

// retarget runs one pass of the retargeting controller pass.
func (f *restackFixture) retarget(t *testing.T) {
	t.Helper()
	if err := f.ctrl.retargetMergedNeeds(context.Background()); err != nil {
		t.Fatalf("retarget: %v", err)
	}
}

// atReadyBoundary shapes the dependent as the position that would be marked
// ready: its newest round is reviewed clean and its checks passed, and the
// reviewer that made the review has parked.
func atReadyBoundary(t *testing.T, f *restackFixture) FactoryItem {
	t.Helper()
	reviewed := f.reviewed()
	saved, err := f.store.Update(f.dep.ID, "reviewer-parked", reviewed.Version, json.RawMessage(`{"parked":true}`), func(dst *FactoryItem) error {
		r := &dst.Rounds[len(dst.Rounds)-1]
		ci := FactoryCI{HeadSHA: r.HeadSHA, Complete: true, Checks: []FactoryCheck{{Key: conflictCheck, SHA: r.HeadSHA, Status: "completed", Conclusion: "success"}}}
		r.CI = &ci
		reviewer := FactoryWorker{AgentID: "agent-reviewer", SessionID: "session-reviewer", Role: "reviewer", SpawnEffectID: "spawn-reviewer", Parked: true}
		dst.Workers = append(dst.Workers, reviewer)
		dst.Effects = append(dst.Effects,
			FactoryEffect{ID: "spawn-reviewer", Kind: "spawn", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "spawn-reviewer", Confirmed: true, Worker: &reviewer}},
			FactoryEffect{ID: "review-1", Kind: "review", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "review-1", Confirmed: true, Report: r.Review}},
			FactoryEffect{ID: "park-reviewer", Kind: "park", Status: "completed", WorkerRole: "reviewer", ApprovalRevision: 1, Worker: &reviewer, Outcome: &FactoryOutcome{EffectID: "park-reviewer", Confirmed: true}},
		)
		dst.State = "checking"
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("shape the ready boundary: %v", err)
	}
	f.dep = saved
	return saved
}

// lastEvent is the newest journal entry of one kind, or the zero event.
func lastEvent(i FactoryItem, kind string) FactoryEvent {
	for n := len(i.History) - 1; n >= 0; n-- {
		if i.History[n].Kind == kind {
			return i.History[n]
		}
	}
	return FactoryEvent{}
}

// TestFactoryDependentReadyOnlyWithItsNeeds is step 1 of spec §4.4: a dependent
// reaches ready only while every need is met, and a ready dependent whose need
// leaves ready returns its pull request to draft and waits.
func TestFactoryDependentReadyOnlyWithItsNeeds(t *testing.T) {
	f := newRestackFixture(t)
	reviewed := atReadyBoundary(t, f)
	// The dependent's own work is reviewed and green: with its need ready this
	// is the position that derives set_ready.
	needNotReady(t, f)

	waiting := f.schedule()
	if waiting.State == "ready" {
		t.Fatalf("a dependent became ready with its need out of ready: %+v", waiting)
	}
	for _, e := range waiting.Effects {
		if e.Kind == "set_ready" {
			t.Fatalf("a dependent derived set_ready with its need out of ready: %+v", waiting.Effects)
		}
	}
	if waiting.Decision != nil {
		t.Fatalf("a need that left ready raised %+v, want a wait", waiting.Decision)
	}

	// The same need becoming ready again is what lets it go ready.
	needReadyAgain(t, f)
	f.dep = waiting
	ready := f.schedule()
	if e := f.lastEffect(ready); e.Kind != "set_ready" {
		t.Fatalf("the dependent derived %+v once its need was ready again (decision %+v)", e, ready.Decision)
	}
	ready = f.schedule()
	if ready.State != "ready" {
		t.Fatalf("state is %q, want the dependent ready with its needs", ready.State)
	}

	// A ready dependent whose need leaves ready returns to draft through
	// set_draft, and that draft is a wait: no conflict decision, no revocation.
	f.dep = ready
	needNotReady(t, f)
	drafted := f.schedule()
	e := f.lastEffect(drafted)
	if e.Kind != "set_draft" || e.Status != "completed" {
		t.Fatalf("a ready dependent whose need left ready derived %+v, want set_draft", e)
	}
	if drafted.Decision != nil {
		t.Fatalf("the needs draft raised %+v, want a wait", drafted.Decision)
	}
	if drafted.State == "ready" {
		t.Fatalf("the item is still ready with its need out of ready: %+v", drafted)
	}
	if ev := lastEvent(drafted, "needs_pending"); ev.Message == "" || !strings.Contains(ev.Message, f.need.ID) {
		t.Fatalf("the needs draft names %+v, want the need %s", ev, f.need.ID)
	}
	// The draft is journalled as the needs' wait, not as a revocation: the round
	// and its review are untouched.
	if drafted.PRs[len(drafted.PRs)-1].Draft != true {
		t.Fatalf("the delivery pull request is not a draft: %+v", drafted.PRs[len(drafted.PRs)-1])
	}
	if len(drafted.Rounds) != len(reviewed.Rounds) || drafted.Rounds[0].Review == nil {
		t.Fatalf("the needs draft discarded the round's review: %+v", drafted.Rounds)
	}

	// With the need ready again, the waiting draft goes ready once more.
	needReadyAgain(t, f)
	f.dep = drafted
	again := f.schedule()
	again = f.schedule()
	if again.State != "ready" {
		t.Fatalf("state is %q, want the dependent ready again once its need is (decision %+v)", again.State, again.Decision)
	}
}

// TestFactoryEarlyMergeIsRefused is step 2 of spec §4.5: an item whose delivery
// pull request still merges into a need's branch cannot be merged, and the
// refusal names the merges that come first. It is the journal's own answer, so
// every surface is refused alike.
func TestFactoryEarlyMergeIsRefused(t *testing.T) {
	now := time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC)
	s, item := batchJournal(t, now, 12)
	needBranch := "marshal/factory/need-a"
	stacked, err := s.Update(item.ID, "stacked", item.Version, json.RawMessage(`{"stacked":true}`), func(dst *FactoryItem) error {
		dst.Needs = []string{"need-a", "need-b"}
		dst.Stack = &FactoryStack{
			BaseBranch: needBranch,
			Kind:       factoryStackNeed,
			State:      factoryStackStacked,
			Needs:      []FactoryStackNeed{{ItemID: "need-a", HeadSHA: "heada"}, {ItemID: "need-b", HeadSHA: "headb", Merged: true}},
		}
		dst.PRs = []FactoryPR{{Number: 12, NodeID: "node-12", HeadRef: "marshal/factory/item", BaseRef: needBranch, HeadSHA: "head-12", BaseSHA: "base", State: "open"}}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	forge := &batchForge{prs: map[int]FactoryPR{12: reviewedPR(12)}}
	c := batchController(s, forge, forge, func() time.Time { return now })

	_, err = c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID:       "merge-early",
		Kind:            "merge_pr",
		ExpectedVersion: stacked.Version,
		Completion:      mergeCommand("merge_pr", "squash", "", 12),
	})
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("early merge = %v, want ErrFactoryConflict", err)
	}
	// The refusal names the need whose merge comes first, and does not name the
	// one that has already merged.
	if !strings.Contains(err.Error(), "need-a") {
		t.Fatalf("refusal does not name the need to merge first: %v", err)
	}
	if strings.Contains(err.Error(), "need-b") {
		t.Fatalf("refusal names a need that has already merged: %v", err)
	}
	if !strings.Contains(err.Error(), needBranch) || !strings.Contains(err.Error(), "main") {
		t.Fatalf("refusal does not name the two bases: %v", err)
	}
	// Nothing was written and nothing was merged.
	after := currentItem(t, s, item.ID)
	if after.Version != stacked.Version || after.Completion.Batch != nil {
		t.Fatalf("a refused merge wrote: %+v", after.Completion)
	}
	if len(forge.merges) != 0 {
		t.Fatalf("a refused merge reached the forge: %v", forge.merges)
	}

	// With every need merged the stack stands on the target branch, and the
	// same merge is accepted.
	lands, err := s.Update(item.ID, "lands", stacked.Version, json.RawMessage(`{"lands":true}`), func(dst *FactoryItem) error {
		dst.Stack = &FactoryStack{BaseBranch: "main", Kind: factoryStackTarget, State: factoryStackStacked, Needs: []FactoryStackNeed{{ItemID: "need-a", HeadSHA: "heada", Merged: true}}}
		dst.PRs[len(dst.PRs)-1].BaseRef = "main"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Command(context.Background(), item.ID, FactoryCommand{
		RequestID:       "merge-late",
		Kind:            "merge_pr",
		ExpectedVersion: lands.Version,
		Completion:      mergeCommand("merge_pr", "squash", "", 12),
	}); err != nil {
		t.Fatalf("a dependent standing on the target branch was refused: %v", err)
	}
}

// TestFactoryMergedNeedRetargets is the goal of the step for a merge commit: the
// need's pull request merges into the target, and its dependent's pull request is
// moved onto the target branch and restacked onto the commit the merge made.
func TestFactoryMergedNeedRetargets(t *testing.T) {
	forge := &retargetForge{}
	f, _ := newRetargetFixture(t, forge)
	target := landNeedInMain(t, f, "merge")
	needMergedIntoMain(t, f)
	f.effects.observedBase = target

	f.retarget(t)
	item := currentItem(t, f.store, f.dep.ID)
	if item.Stack == nil || item.Stack.BaseBranch != "main" || item.Stack.Kind != factoryStackTarget {
		t.Fatalf("the stack after the retarget is %+v, want the target branch", item.Stack)
	}
	if got := item.PRs[len(item.PRs)-1].BaseRef; got != "main" {
		t.Fatalf("the delivery pull request's base is %q, want main", got)
	}
	if got := lastEvent(item, "pr_retargeted"); got.Message == "" || !strings.Contains(got.Message, f.need.Branch) || !strings.Contains(got.Message, "main") {
		t.Fatalf("the retarget journalled %+v, want the two branches", got)
	}
	if got := forge.moved(); len(got) != 1 || got[0].Number != 2 || got[0].Base != "main" {
		t.Fatalf("the forge was asked for %+v, want pull request 2 onto main", got)
	}

	// The restack onto the merged target follows the retarget at the item's next
	// boundary.
	item = f.restacked()
	if item.Decision != nil {
		t.Fatalf("the retargeted dependent raised %+v", item.Decision)
	}
	if item.BaseSHA != target {
		t.Fatalf("base sha is %q, want the merge commit %q", item.BaseSHA, target)
	}
	if item.PRs[len(item.PRs)-1].BaseRef != "main" || item.PRs[len(item.PRs)-1].BaseSHA != target {
		t.Fatalf("the delivery pull request records %+v, want base main at %s", item.PRs[len(item.PRs)-1], factorySeedShortSHA(target))
	}
	r := item.Rounds[len(item.Rounds)-1]
	if parents := strings.Fields(gitText(t, f.bare, "rev-list", "--parents", "-n", "1", r.HeadSHA)); len(parents) != 2 || parents[1] != target {
		t.Fatalf("the restacked head %s has parents %v, want %s alone", r.HeadSHA, parents, factorySeedShortSHA(target))
	}
	if item.State != "checking" {
		t.Fatalf("state is %q, want the item waiting for CI on the restacked head", item.State)
	}
}

// TestFactorySquashedNeedRestacksOntoTheTarget covers decision 5: a need merged
// by squash leaves no commit in the target for the dependent to stand on, so the
// retarget is followed by a restack that replays the dependent's own commits onto
// the target.
func TestFactorySquashedNeedRestacksOntoTheTarget(t *testing.T) {
	forge := &retargetForge{}
	f, _ := newRetargetFixture(t, forge)
	target := landNeedInMain(t, f, "squash")
	if target == f.needAt {
		t.Fatal("the squash merge did not move the target branch")
	}
	// The need's own commit is not an ancestor of the squashed target: the
	// dependent cannot stand on it, which is why the restack matters.
	if gitSucceeds(f.bare, "merge-base", "--is-ancestor", f.needAt, target) {
		t.Fatal("the squashed target still contains the need's commit")
	}
	needMergedIntoMain(t, f)
	f.effects.observedBase = target

	f.retarget(t)
	item := f.restacked()
	if item.Decision != nil {
		t.Fatalf("a squashed need raised %+v", item.Decision)
	}
	if got := forge.moved(); len(got) != 1 || got[0].Base != "main" {
		t.Fatalf("the forge was asked for %+v, want pull request 2 onto main", got)
	}
	if item.BaseSHA != target {
		t.Fatalf("base sha is %q, want the squash commit %q", item.BaseSHA, factorySeedShortSHA(target))
	}
	r := item.Rounds[len(item.Rounds)-1]
	if parents := strings.Fields(gitText(t, f.bare, "rev-list", "--parents", "-n", "1", r.HeadSHA)); len(parents) != 2 || parents[1] != target {
		t.Fatalf("the restacked head %s has parents %v, want the squash commit %s alone", r.HeadSHA, parents, factorySeedShortSHA(target))
	}
	if got := f.pushed(item.Branch); got != r.HeadSHA {
		t.Fatalf("the remote branch is at %q, want the restacked head %q", got, r.HeadSHA)
	}
	// The needs draft rule did not fire: this item never was ready.
	for _, ev := range item.History {
		if ev.Kind == "needs_pending" {
			t.Fatalf("a working dependent took a needs draft: %+v", item.History)
		}
	}
}

// readyAs marks any item ready on head with the delivery pull request a ready
// item carries. The fixture's own helper targets the first need, and this test
// readies a second one.
func readyAs(t *testing.T, f *restackFixture, i FactoryItem, number int, head string) FactoryItem {
	t.Helper()
	saved, err := f.store.Update(i.ID, "ready-"+head, i.Version, json.RawMessage(`{"ready":true}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.BaseSHA = f.base
		dst.PRs = []FactoryPR{{Number: number, NodeID: "node-" + dst.ID, HeadRef: dst.Branch, BaseRef: "main", HeadSHA: head, BaseSHA: f.base, State: "open", Mergeable: "clean"}}
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("ready item %s: %v", i.Title, err)
	}
	return saved
}

// mergeAs journales an item's delivery pull request as merged into the target.
func mergeAs(t *testing.T, f *restackFixture, i FactoryItem) FactoryItem {
	t.Helper()
	saved, err := f.store.Update(i.ID, "merged", i.Version, json.RawMessage(`{"merged":true}`), func(dst *FactoryItem) error {
		dst.State = "closed"
		dst.PRs[len(dst.PRs)-1].State = "merged"
		dst.PRs[len(dst.PRs)-1].BaseRef = "main"
		return nil
	}, f.now)
	if err != nil {
		t.Fatalf("merge item %s: %v", i.Title, err)
	}
	return saved
}

// TestFactoryIntegrationBranchIsDeletedAfterTheLastNeed covers the second half of
// spec §4.5: once an integration base's last need merges, the dependent moves
// onto the target branch and the integration branch is deleted.
func TestFactoryIntegrationBranchIsDeletedAfterTheLastNeed(t *testing.T) {
	forge := &retargetForge{}
	f, _ := newRetargetFixture(t, forge)
	target := landNeedInMain(t, f, "merge")

	// A second need, so the stack really is an integration base.
	second := f.queue("second-need")
	gitText(t, f.work, "checkout", "-b", second.Branch, "main")
	setLine(t, f.work, "line 9", "line 9 second need")
	gitText(t, f.work, "add", "-A")
	gitText(t, f.work, "commit", "-m", "the second need's work")
	gitText(t, f.work, "push", "origin", second.Branch)
	secondHead := gitText(t, f.work, "rev-parse", "HEAD")
	gitText(t, f.work, "checkout", "main")
	second = readyAs(t, f, second, 3, secondHead)

	integration := factoryIntegrationBranch(f.dep.ID)
	stacked, err := f.store.Update(f.dep.ID, "integration", f.dep.Version, json.RawMessage(`{"integration":true}`), func(dst *FactoryItem) error {
		dst.Needs = []string{f.need.ID, second.ID}
		dst.Stack = &FactoryStack{
			BaseBranch: integration,
			Kind:       factoryStackIntegration,
			State:      factoryStackStacked,
			Needs:      []FactoryStackNeed{{ItemID: f.need.ID, HeadSHA: f.needAt}, {ItemID: second.ID, HeadSHA: secondHead}},
		}
		dst.PRs[len(dst.PRs)-1].BaseRef = integration
		return nil
	}, f.now)
	if err != nil {
		t.Fatal(err)
	}
	f.dep = stacked

	// While nothing has merged the dependent stands on its integration base and
	// nothing is moved or deleted.
	f.effects.observedBase = target
	f.retarget(t)
	item := currentItem(t, f.store, f.dep.ID)
	if item.Stack.BaseBranch != integration {
		t.Fatalf("the stack moved to %q with both needs unmerged", item.Stack.BaseBranch)
	}
	if got := forge.moved(); len(got) != 0 {
		t.Fatalf("a dependent on an integration base was retargeted early: %+v", got)
	}
	if got := forge.removed(); len(got) != 0 {
		t.Fatalf("the integration branch was deleted early: %+v", got)
	}

	// The last need merges: the dependent moves onto the target branch and the
	// integration branch it was built on is deleted.
	f.need = needMergedIntoMain(t, f)
	second = mergeAs(t, f, second)
	f.retarget(t)
	item = currentItem(t, f.store, f.dep.ID)
	if item.Stack == nil || item.Stack.BaseBranch != "main" || item.Stack.Kind != factoryStackTarget {
		t.Fatalf("the stack after the last need merged is %+v, want the target branch", item.Stack)
	}
	if got := item.PRs[len(item.PRs)-1].BaseRef; got != "main" {
		t.Fatalf("the delivery pull request's base is %q, want main", got)
	}
	if got := forge.moved(); len(got) != 1 || got[0].Base != "main" {
		t.Fatalf("the forge was asked for %+v, want pull request 2 onto main", got)
	}
	if got := forge.removed(); len(got) != 1 || got[0] != integration {
		t.Fatalf("the forge was asked to delete %+v, want %s", got, integration)
	}
	if ev := lastEvent(item, "integration_branch_deleted"); ev.Message != integration {
		t.Fatalf("the deletion journalled %+v, want %s", ev, integration)
	}
}

// TestFactoryRetargetUnavailableAsks covers decision 3 for a forge that cannot
// move a pull request: the dependent asks the person instead of pretending the
// move happened.
func TestFactoryRetargetUnavailableAsks(t *testing.T) {
	forge := &retargetForge{}
	f, _ := newRetargetFixture(t, forge)
	target := landNeedInMain(t, f, "merge")
	needMergedIntoMain(t, f)
	f.effects.observedBase = target
	// A forge that carries the factory read capability but not the retargeting
	// one: the capability is genuinely absent, not failing.
	f.ctrl.effects.(*retargetEffects).base = struct{ Forge }{forge}

	f.retarget(t)
	item := currentItem(t, f.store, f.dep.ID)
	if item.Decision == nil || item.Decision.Kind != "retarget_unavailable" {
		t.Fatalf("a forge without retargeting raised %+v, want a retarget_unavailable decision", item.Decision)
	}
	if !strings.Contains(item.Decision.Reason, "main") || !strings.Contains(item.Decision.Reason, fmt.Sprintf("#%d", item.PRs[len(item.PRs)-1].Number)) {
		t.Fatalf("the question does not name the move: %q", item.Decision.Reason)
	}
	// Nothing was moved and nothing was restacked onto a base the pull request
	// does not record.
	if got := forge.moved(); len(got) != 0 {
		t.Fatalf("a forge without retargeting was asked for %+v", got)
	}
	if item.Stack.BaseBranch != f.need.Branch {
		t.Fatalf("the stack moved to %q without a retarget", item.Stack.BaseBranch)
	}
	for _, e := range item.Effects {
		if e.Kind == "restack" {
			t.Fatalf("the dependent was restacked without a retarget: %+v", item.Effects)
		}
	}
	// The question is asked once: the item waits for the person.
	before := item.Version
	f.retarget(t)
	if after := currentItem(t, f.store, f.dep.ID); after.Version != before {
		t.Fatalf("the question was asked again: %+v", after.Decision)
	}
}

// TestGitHubFactorySetsPRBase pins the one forge call the retargeting makes: a
// PATCH of the pull request's base, confirmed by the answer GitHub gives back.
func TestGitHubFactorySetsPRBase(t *testing.T) {
	var method, path, auth string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path, auth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&body)
		fmt.Fprint(w, factoryMergePRJSON("open", "headsha", "main"))
	}))
	defer srv.Close()
	g := &githubForge{client: srv.Client()}
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	if err := g.SetFactoryPRBase(context.Background(), repo, 7, "main", Credential{Kind: "pat", literal: "tok"}); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPatch {
		t.Fatalf("method = %s, want PATCH", method)
	}
	if path != "/repos/o/r/pulls/7" {
		t.Fatalf("path = %s, want /repos/o/r/pulls/7", path)
	}
	if auth != "Bearer tok" {
		t.Fatalf("authorization = %q", auth)
	}
	if len(body) != 1 || body["base"] != "main" {
		t.Fatalf("body = %v, want only the base", body)
	}

	// A confirmation that names another base is not a retarget: the forge did
	// not do what it was asked.
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, factoryMergePRJSON("open", "headsha", "release"))
	}))
	defer other.Close()
	if err := (&githubForge{client: other.Client()}).SetFactoryPRBase(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: other.URL}, 7, "main", Credential{}); err == nil {
		t.Fatal("a mismatched retarget confirmation was accepted")
	}
}
