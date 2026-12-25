package bridge

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// handoverFixture is two checkouts of one repository, both on the item's
// branch and both owned by the item: the first worker's, parked and holding the
// unfinished work, and the new worker's, at the round's published head.
type handoverFixture struct {
	g        *factoryGit
	item     FactoryItem
	from, to FactoryWorker
	fromDir  string
	toDir    string
	base     string
}

func newHandoverFixture(t *testing.T) handoverFixture {
	t.Helper()
	bare := newBareRepoFixture(t)
	fromDir := filepath.Join(t.TempDir(), "from")
	toDir := filepath.Join(t.TempDir(), "to")
	gitText(t, "", "clone", bare, fromDir)
	gitText(t, "", "clone", bare, toDir)
	for _, dir := range []string{fromDir, toDir} {
		gitText(t, dir, "config", "user.email", "test@example.com")
		gitText(t, dir, "config", "user.name", "Test")
		gitText(t, dir, "checkout", "-B", "marshal/factory/item-1")
	}
	base := gitText(t, toDir, "rev-parse", "HEAD")
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	from := FactoryWorker{AgentID: "agent-from", SessionID: "s-from", Role: "implementer", SpawnEffectID: "spawn-from", Parked: true}
	to := FactoryWorker{AgentID: "agent-to", SessionID: "s-to", Role: "implementer", SpawnEffectID: "spawn-to"}
	for _, pair := range []struct {
		w      FactoryWorker
		dir    string
		parked bool
	}{{from, fromDir, true}, {to, toDir, false}} {
		if err := ws.PutAgent(Agent{
			ID: pair.w.AgentID, SessionID: pair.w.SessionID, Project: pair.dir,
			SourceKind: "git", SourceRef: "repo", FactoryItemID: "item-1",
			FactoryRole: "implementer", FactorySpawnEffectID: pair.w.SpawnEffectID,
			FactoryParked: pair.parked,
		}); err != nil {
			t.Fatal(err)
		}
	}
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	item := FactoryItem{ID: "item-1", RepoID: "repo", Branch: "marshal/factory/item-1", BaseSHA: base}
	return handoverFixture{g: newFactoryGit(f), item: item, from: from, to: to, fromDir: fromDir, toDir: toDir, base: base}
}

// status is the checkout's porcelain status, the part of its state a person
// reads as what is unfinished.
func handoverStatus(t *testing.T, dir string) string {
	t.Helper()
	return gitText(t, dir, "-c", "core.quotePath=false", "status", "--porcelain", "--untracked-files=all")
}

// TestCarryUnfinishedWork pins that the first worker's commits and every kind of
// uncommitted change reach the new checkout: the commits on its branch and the
// rest uncommitted, while the first checkout keeps exactly what it had.
func TestCarryUnfinishedWork(t *testing.T) {
	fx := newHandoverFixture(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(fx.fromDir, "work.txt"), []byte("committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, fx.fromDir, "add", "work.txt")
	gitText(t, fx.fromDir, "commit", "-m", "the first worker's commit")
	if err := os.WriteFile(filepath.Join(fx.fromDir, "work.txt"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(fx.fromDir, "README.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.fromDir, "new.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fromHead := gitText(t, fx.fromDir, "rev-parse", "HEAD")
	fromStatus := handoverStatus(t, fx.fromDir)

	carried, err := fx.g.carryUnfinishedWork(ctx, fx.item, fx.from, fx.to, fx.to.SpawnEffectID)
	if err != nil || !carried {
		t.Fatalf("carry = %v, %v; want the work carried", carried, err)
	}
	if head := gitText(t, fx.toDir, "rev-parse", "HEAD"); head != fromHead {
		t.Fatalf("the new checkout's head = %s, want the first worker's commit %s", head, fromHead)
	}
	if staged := gitText(t, fx.toDir, "diff", "--cached", "--name-only"); staged != "" {
		t.Fatalf("the carried changes are staged: %q", staged)
	}
	got := handoverStatus(t, fx.toDir)
	// gitText trims the whole output, so the first line loses its leading space.
	for _, want := range []string{"M work.txt", "D README.md", "?? new.txt"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the new checkout's status %q does not carry %q", got, want)
		}
	}
	if content, _ := os.ReadFile(filepath.Join(fx.toDir, "work.txt")); string(content) != "edited\n" {
		t.Fatalf("the carried edit reads %q", content)
	}

	// The first checkout is as it was: same head, same uncommitted state, and no
	// handover ref left behind.
	if head := gitText(t, fx.fromDir, "rev-parse", "HEAD"); head != fromHead {
		t.Fatalf("the first checkout's head moved to %s", head)
	}
	if status := handoverStatus(t, fx.fromDir); status != fromStatus {
		t.Fatalf("the first checkout's status changed from %q to %q", fromStatus, status)
	}
	if refs := gitText(t, fx.fromDir, "for-each-ref", "refs/marshal/factory-handover/"); refs != "" {
		t.Fatalf("a handover ref was left behind: %s", refs)
	}
}

// TestCarryNothingFromACleanCheckout pins that a first worker with nothing to
// carry hands over nothing, and changes nothing.
func TestCarryNothingFromACleanCheckout(t *testing.T) {
	fx := newHandoverFixture(t)
	carried, err := fx.g.carryUnfinishedWork(context.Background(), fx.item, fx.from, fx.to, fx.to.SpawnEffectID)
	if err != nil || carried {
		t.Fatalf("carry = %v, %v; want nothing carried", carried, err)
	}
	if head := gitText(t, fx.toDir, "rev-parse", "HEAD"); head != fx.base {
		t.Fatalf("the new checkout moved to %s", head)
	}
}

// TestCarryRefusesAnUnrelatedCheckout pins that a first worker whose head does
// not descend from the new worker's head is refused, and the new checkout is
// left as it was.
func TestCarryRefusesAnUnrelatedCheckout(t *testing.T) {
	fx := newHandoverFixture(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(fx.fromDir, "work.txt"), []byte("first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, fx.fromDir, "add", "work.txt")
	gitText(t, fx.fromDir, "commit", "-m", "the first worker")
	if err := os.WriteFile(filepath.Join(fx.toDir, "other.txt"), []byte("ahead\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, fx.toDir, "add", "other.txt")
	gitText(t, fx.toDir, "commit", "-m", "the new worker is ahead")
	toHead := gitText(t, fx.toDir, "rev-parse", "HEAD")

	carried, err := fx.g.carryUnfinishedWork(ctx, fx.item, fx.from, fx.to, fx.to.SpawnEffectID)
	if err == nil || carried {
		t.Fatalf("carry = %v, %v; want a refusal", carried, err)
	}
	if head := gitText(t, fx.toDir, "rev-parse", "HEAD"); head != toHead {
		t.Fatalf("a refused carry moved the new checkout to %s", head)
	}
	if status := handoverStatus(t, fx.toDir); status != "" {
		t.Fatalf("a refused carry left changes in the new checkout: %q", status)
	}
}

// TestAHandoverIsOnlyFromAPoolsAgent pins which implementer's unfinished work a
// new implementer takes: the newest other implementer, when it is parked and the
// pool started it on an agent.
func TestAHandoverIsOnlyFromAPoolsAgent(t *testing.T) {
	seat := FactoryProviderPoolRoute{Model: "agent:claude/haiku", Thinking: "low"}
	model := FactoryProviderPoolRoute{Model: "beta/model"}
	worker := func(id, spawn string, parked bool) FactoryWorker {
		return FactoryWorker{AgentID: id, SessionID: "s-" + id, Role: "implementer", SpawnEffectID: spawn, Parked: parked}
	}
	item := func(route *FactoryProviderPoolRoute, parked bool, workers ...FactoryWorker) FactoryItem {
		effects := []FactoryEffect{}
		for _, w := range workers {
			effects = append(effects, FactoryEffect{ID: w.SpawnEffectID, Kind: "spawn", Status: "completed", WorkerRole: "implementer", PoolRoute: route})
		}
		return FactoryItem{ID: "item-1", Workers: workers, Effects: effects}
	}
	parkedAgent := worker("old", "spawn-old", true)
	cases := []struct {
		name string
		i    FactoryItem
		id   string
		want string
	}{
		{"a parked agent's worker is taken over", item(&seat, true, parkedAgent), "spawn-new", "old"},
		{"a parked model worker is not", item(&model, true, worker("old", "spawn-old", true)), "spawn-new", ""},
		{"a live agent worker is not", item(&seat, false, worker("old", "spawn-old", false)), "spawn-new", ""},
		{"the worker's own spawn is not", item(&seat, true, parkedAgent), "spawn-old", ""},
		{"the newest other implementer decides", item(&seat, true, parkedAgent, worker("new", "spawn-new", false)), "spawn-next", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := factoryHandoverFrom(tc.i, tc.id)
			switch {
			case tc.want == "" && got != nil:
				t.Fatalf("handover from %+v, want none", got)
			case tc.want != "" && (got == nil || got.AgentID != tc.want):
				t.Fatalf("handover from %+v, want %s", got, tc.want)
			}
		})
	}
}

// TestTheNewWorkerIsToldOfTheUnfinishedWork pins that the sentence is given only
// when a carry was recorded in the new worker's checkout, and only to its first
// implement turn: a turn after a completed one, a checkout that was carried
// nothing into, and a worker that was not handed the work are all told nothing.
func TestTheNewWorkerIsToldOfTheUnfinishedWork(t *testing.T) {
	fx := newHandoverFixture(t)
	ctx := context.Background()
	g := fx.g
	if err := os.WriteFile(filepath.Join(fx.fromDir, "work.txt"), []byte("first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, fx.fromDir, "add", "work.txt")
	gitText(t, fx.fromDir, "commit", "-m", "the first worker")
	item := fx.item
	item.Workers = []FactoryWorker{fx.from, fx.to}
	firstTurn := FactoryEffect{ID: "implement-to", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Worker: &fx.to}

	// Before any carry the worker is told nothing, even on its first turn.
	item.Effects = []FactoryEffect{firstTurn}
	if got := g.handedOverPrompt(ctx, item, fx.to); got != "" {
		t.Fatalf("a worker with no carry was told of a handover: %q", got)
	}
	if carried, err := g.carryUnfinishedWork(ctx, item, fx.from, fx.to, fx.to.SpawnEffectID); err != nil || !carried {
		t.Fatalf("carry = %v, %v; want the work carried", carried, err)
	}
	if got := g.handedOverPrompt(ctx, item, fx.to); got != factoryHandedOverSection {
		t.Fatalf("the new worker's first turn = %q, want the unfinished-work sentence", got)
	}
	// The first worker is not the new worker, and a worker never handed the work
	// is not told of it.
	if got := g.handedOverPrompt(ctx, item, fx.from); got != "" {
		t.Fatalf("the first worker was told of a handover: %q", got)
	}
	// A completed implement turn of the new worker means it has already been
	// told: later turns are not told again.
	done := firstTurn
	done.Status = "completed"
	item.Effects = []FactoryEffect{done}
	if got := g.handedOverPrompt(ctx, item, fx.to); got != "" {
		t.Fatalf("a later turn was told of the handover again: %q", got)
	}
}

// TestACleanCheckoutIsNotTold pins that a new worker whose checkout had nothing
// to carry is not told of a handover, even when its checkout is behind.
func TestACleanCheckoutIsNotTold(t *testing.T) {
	fx := newHandoverFixture(t)
	ctx := context.Background()
	item := fx.item
	item.Workers = []FactoryWorker{fx.from, fx.to}
	item.Effects = []FactoryEffect{{ID: "implement-to", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Worker: &fx.to}}
	if carried, err := fx.g.carryUnfinishedWork(ctx, item, fx.from, fx.to, fx.to.SpawnEffectID); err != nil || carried {
		t.Fatalf("carry = %v, %v; want nothing carried", carried, err)
	}
	if got := fx.g.handedOverPrompt(ctx, item, fx.to); got != "" {
		t.Fatalf("a checkout with nothing carried was told of a handover: %q", got)
	}
}

// TestAFailedCarryDoesNotFailTheSpawn pins that a handover which is refused is
// reported as the refusal it is, moves nothing in the new checkout, records no
// carry, and does not fail the spawn: the new worker starts from the last
// published commit.
func TestAFailedCarryDoesNotFailTheSpawn(t *testing.T) {
	fx := newHandoverFixture(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(fx.fromDir, "work.txt"), []byte("first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, fx.fromDir, "add", "work.txt")
	gitText(t, fx.fromDir, "commit", "-m", "the first worker")
	// The first worker's record no longer names its session, so its checkout is
	// not the item's: the carry is refused for that reason.
	stale := fx.from
	stale.SessionID = "s-stale"
	item := fx.item
	item.Workers = []FactoryWorker{stale}
	_, err := fx.g.carryUnfinishedWork(ctx, item, stale, fx.to, fx.to.SpawnEffectID)
	if err == nil || !strings.Contains(err.Error(), "ownership mismatch") {
		t.Fatalf("carry error = %v, want the ownership refusal", err)
	}
	if head := gitText(t, fx.toDir, "rev-parse", "HEAD"); head != fx.base {
		t.Fatalf("a refused carry moved the new checkout to %s", head)
	}
	if status := handoverStatus(t, fx.toDir); status != "" {
		t.Fatalf("a refused carry left changes in the new checkout: %q", status)
	}
	if cfg := gitText(t, fx.toDir, "config", "--local", "--list"); strings.Contains(cfg, factoryCarriedConfigKey+"=") {
		t.Fatalf("a refused carry recorded a carry:\n%s", cfg)
	}
	// The spawn hook logs the refusal and returns: it cannot fail the spawn.
	fx.g.fleet.handOverUnfinishedWork(ctx, item, fx.to)
	if head := gitText(t, fx.toDir, "rev-parse", "HEAD"); head != fx.base {
		t.Fatalf("the spawn hook moved the new checkout to %s", head)
	}
}

// TestAFailedSecondResetPutsTheBranchBack pins that a carry which fails after
// the new checkout's branch has moved onto the snapshot puts that branch back on
// its own head, so the caller's "starts from the last published commit" is what
// the checkout holds. The first worker keeps its index and its ref.
func TestAFailedSecondResetPutsTheBranchBack(t *testing.T) {
	fx := newHandoverFixture(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(fx.fromDir, "work.txt"), []byte("committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, fx.fromDir, "add", "work.txt")
	gitText(t, fx.fromDir, "commit", "-m", "the first worker")
	if err := os.WriteFile(filepath.Join(fx.fromDir, "work.txt"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fromStatus := handoverStatus(t, fx.fromDir)

	// Fail, once, the reset that moves the new checkout onto the first worker's
	// head. Every other git call runs for real.
	injected := false
	fx.g.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		if !injected && dir == fx.toDir && hasArg(args, "reset") && hasArg(args, "--quiet") {
			injected = true
			return nil, errors.New("injected failure of the second reset")
		}
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = env
		return cmd.CombinedOutput()
	}

	carried, err := fx.g.carryUnfinishedWork(ctx, fx.item, fx.from, fx.to, fx.to.SpawnEffectID)
	if !injected {
		t.Fatal("the second reset was never reached, so the failure was not exercised")
	}
	if err == nil || carried {
		t.Fatalf("carry = %v, %v; want the failure reported", carried, err)
	}
	if head := gitText(t, fx.toDir, "rev-parse", "HEAD"); head != fx.base {
		t.Fatalf("the new branch was left on %s after a failed carry, want its own head %s", head, fx.base)
	}
	if status := handoverStatus(t, fx.toDir); status != "" {
		t.Fatalf("the new checkout holds changes after a failed carry: %q", status)
	}
	if cfg := gitText(t, fx.toDir, "config", "--local", "--list"); strings.Contains(cfg, factoryCarriedConfigKey+"=") {
		t.Fatalf("a failed carry recorded a carry:\n%s", cfg)
	}
	if status := handoverStatus(t, fx.fromDir); status != fromStatus {
		t.Fatalf("the first checkout's status changed from %q to %q", fromStatus, status)
	}
	if refs := gitText(t, fx.fromDir, "for-each-ref", "refs/marshal/factory-handover/"); refs != "" {
		t.Fatalf("a handover ref was left behind: %s", refs)
	}
}

// hasArg reports whether args contains want.
func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
