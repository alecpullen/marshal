package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// workerTempEnvValue reads one key out of a child's environment, which is a
// slice of "KEY=VALUE" strings: nil means the child inherits os.Environ().
func workerTempEnvValue(env []string, key string) (string, bool) {
	prefix := key + "="
	value := ""
	found := false
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			// os/exec keeps the last value of a duplicated key, so the last
			// one is what the child would see.
			value, found = strings.TrimPrefix(kv, prefix), true
		}
	}
	return value, found
}

// A factory worker's host child builds in a temp root of its own under the
// state directory (factory-worker-tmp, R1): every killed build's go-build
// directory stays there for the sweep to reclaim, and out of the shared system
// temp dir every other process uses.
func TestFactoryWorkerChildGetsTempRoot(t *testing.T) {
	f := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	a := Agent{ID: "worker-tmp", Project: t.TempDir(), FactoryItemID: "item-1", FactoryRole: "implementer"}
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	want := filepath.Join(f.stateDir, "tmp", a.ID)
	for _, key := range []string{"TMPDIR", "GOTMPDIR"} {
		got, ok := workerTempEnvValue(child.Env, key)
		if !ok || got != want {
			t.Fatalf("%s = %q (set %v), want %q", key, got, ok, want)
		}
	}
	info, err := os.Stat(want)
	if err != nil {
		t.Fatalf("the worker's temp root was not created: %v", err)
	}
	if !info.IsDir() {
		t.Fatalf("the worker's temp root is not a directory: %v", info.Mode())
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("the worker's temp root has mode %o, want 700", perm)
	}
	// The child runs in the checkout it serves: the acp server trusts its
	// working directory and its TMPDIR, and TMPDIR is the worker's temp root
	// now, so the session's cwd would be outside every trusted root.
	if child.Dir != a.Project {
		t.Fatalf("the worker's child runs in %q, want the checkout it serves %q", child.Dir, a.Project)
	}
}

// An agent that is not a factory worker keeps the environment it always had:
// nil, so it inherits os.Environ() and shares the system temp dir (R1).
func TestOrdinaryAgentChildKeepsEnv(t *testing.T) {
	f := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	a := Agent{ID: "ordinary", Project: t.TempDir()}
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	if child.Env != nil {
		t.Fatalf("an ordinary agent's child got an environment of its own: %v (TMPDIR set: %v)",
			len(child.Env), func() bool { _, ok := workerTempEnvValue(child.Env, "TMPDIR"); return ok }())
	}
	if _, err := os.Stat(filepath.Join(f.stateDir, "tmp", a.ID)); !os.IsNotExist(err) {
		t.Fatalf("an ordinary agent got a temp root of its own: %v", err)
	}
}

// Parking a worker stops its runtime for good, so its temp root goes with it
// (factory-worker-tmp, R2): a resumed worker starts a fresh one.
func TestParkRemovesWorkerTempRoot(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	dir := f.workerTmpDir(w.AgentID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatalf("park: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the parked worker's temp root outlived its runtime: %v", err)
	}
}

// Stopping an agent retires its runtime, so a worker's temp root goes with it
// (factory-worker-tmp, R2).
func TestStopAgentRemovesWorkerTempRoot(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	dir := f.workerTmpDir(w.AgentID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	f.stopAgent(w.AgentID)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the stopped worker's temp root outlived its runtime: %v", err)
	}
}

// A re-executed daemon reattaches to a worker that kept its turn, and the
// worker keeps the root it builds in (R2): the sweep runs before the reattach
// and must leave a worker record that is not parked alone.
func TestReattachKeepsWorkerTempRoot(t *testing.T) {
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	dir := f.workerTmpDir(w.AgentID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go-build123"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The previous image's runtimes are gone; its records and the worker's
	// root are what a re-executed daemon finds.
	f.dropRuntimesForTest()
	if _, err := f.runtimeForAgent(w.AgentID); err == nil {
		t.Fatal("a runtime survived the simulated re-exec; the test is not exercising reattach")
	}
	sweep := workerTmpSweep{
		roots:      f.workerTmpRoots(),
		sysTmp:     t.TempDir(),
		maxAge:     workerTmpGoBuildMaxAge,
		now:        time.Now,
		live:       f.workerTmpAgentLive,
		referenced: func(string) bool { return false },
	}
	if n, _ := sweep.run(); n != 0 {
		t.Fatalf("the start-up sweep reclaimed %d entr(ies) of a worker to reattach", n)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("the worker lost the temp root it is reattached with: %v", err)
	}
}

// workerTmpWriteFile writes one file under dir with the given contents.
func workerTmpWriteFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An orphaned temp root — a worker the fleet does not hold — is reclaimed at
// daemon start and hourly, and a live worker's root is kept (R3).
func TestSweepRemovesOrphanRoots(t *testing.T) {
	stateDir := t.TempDir()
	sysTmp := t.TempDir()
	live := filepath.Join(stateDir, "tmp", "live-worker")
	orphan := filepath.Join(stateDir, "tmp", "orphan-worker")
	workerTmpWriteFile(t, filepath.Join(live, "go-build1", "a.go"), "live")
	workerTmpWriteFile(t, filepath.Join(orphan, "go-build2", "b.go"), "orphaned")

	s := workerTmpSweep{
		roots:      []string{filepath.Join(stateDir, "tmp")},
		sysTmp:     sysTmp,
		maxAge:     workerTmpGoBuildMaxAge,
		now:        time.Now,
		live:       func(id string) bool { return id == "live-worker" },
		referenced: func(string) bool { return false },
	}
	removed, bytes := s.run()
	if removed != 1 {
		t.Fatalf("the sweep removed %d entr(ies), want the one orphaned root", removed)
	}
	if bytes <= 0 {
		t.Fatalf("the sweep reported %d bytes for a removed root with a file in it", bytes)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("the orphaned root outlived the sweep: %v", err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("the sweep reclaimed a live worker's root: %v", err)
	}
}

// A go-build directory under the system temp dir is reclaimed when it is old
// and referenced by no process, and a fresh one or one in use is kept (R3).
func TestSweepRemovesStaleUnreferencedGoBuild(t *testing.T) {
	stateDir := t.TempDir()
	sysTmp := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	old := filepath.Join(sysTmp, "go-build-old")
	fresh := filepath.Join(sysTmp, "go-build-fresh")
	used := filepath.Join(sysTmp, "go-build-used")
	for _, dir := range []string{old, fresh, used} {
		workerTmpWriteFile(t, filepath.Join(dir, "b001", "x.go"), "build output")
	}
	// The old ones are from a build that was killed hours ago.
	for _, dir := range []string{old, used} {
		at := now.Add(-7 * time.Hour)
		if err := os.Chtimes(dir, at, at); err != nil {
			t.Fatal(err)
		}
	}
	s := workerTmpSweep{
		roots:      []string{filepath.Join(stateDir, "tmp")},
		sysTmp:     sysTmp,
		maxAge:     workerTmpGoBuildMaxAge,
		now:        func() time.Time { return now },
		live:       func(string) bool { return false },
		referenced: func(path string) bool { return path == used },
	}
	removed, bytes := s.run()
	if removed != 1 {
		t.Fatalf("the sweep removed %d go-build dir(s), want the one old and unreferenced", removed)
	}
	if bytes <= 0 {
		t.Fatalf("the sweep reported %d bytes for a removed go-build dir", bytes)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("the old unreferenced go-build dir outlived the sweep: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("the sweep reclaimed a fresh go-build dir: %v", err)
	}
	if _, err := os.Stat(used); err != nil {
		t.Fatalf("the sweep reclaimed a go-build dir a process references: %v", err)
	}
}

// On a platform that cannot check whether a process holds a go-build directory
// the sweep leaves them all alone (R3).
func TestSweepSkipsGoBuildWhenReferencedNil(t *testing.T) {
	stateDir := t.TempDir()
	sysTmp := t.TempDir()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	old := filepath.Join(sysTmp, "go-build-old")
	workerTmpWriteFile(t, filepath.Join(old, "b001", "x.go"), "build output")
	at := now.Add(-7 * time.Hour)
	if err := os.Chtimes(old, at, at); err != nil {
		t.Fatal(err)
	}
	s := workerTmpSweep{
		roots:  []string{filepath.Join(stateDir, "tmp")},
		sysTmp: sysTmp,
		maxAge: workerTmpGoBuildMaxAge,
		now:    func() time.Time { return now },
		live:   func(string) bool { return false },
	}
	if removed, bytes := s.run(); removed != 0 || bytes != 0 {
		t.Fatalf("the sweep reclaimed %d dir(s) / %d bytes with no referenced predicate", removed, bytes)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("a go-build dir was reclaimed without a referenced predicate: %v", err)
	}
}

// diskFullEffects is a stalled-worker effects adapter whose implement turns
// fail because a filesystem is full, and which counts the temp sweeps the
// retry ran.
type diskFullEffects struct {
	*stalledWorkerEffects
	mu     sync.Mutex
	sweeps int
	agents []string
}

func (f *diskFullEffects) SweepWorkerTmpFor(agentID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sweeps++
	f.agents = append(f.agents, agentID)
}

func (f *diskFullEffects) swept() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sweeps, append([]string(nil), f.agents...)
}

// diskFullTurnError is what the bridge receives from a build that ran out of
// space: the ACP session/prompt error naming the write that failed.
func diskFullTurnError() error {
	return &rpcError{Code: -32000, Message: "server error: turn failed: synthesizer reported an incomplete turn: " +
		"re-running package verification after disk exhaustion broke the link step: " +
		"write /tmp/go-build123/b001/pkg.test: no space left on device"}
}

// A worker turn that failed because the disk was full is retried after the
// sweep, journalled as a stall retry with the disk-full cause, and no person
// is asked (factory-worker-tmp, R4).
func TestDiskFullResultIsRetriedAfterSweep(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 21, 11, 20, 0, 0, time.UTC)}
	fx := &diskFullEffects{stalledWorkerEffects: &stalledWorkerEffects{
		failure: diskFullTurnError(),
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
	}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := stalledItem(t, s, "diskfull", clock.now())
	c.admitAfterRecovery()

	first := item.Effects[1]
	if err := c.dispatch(context.Background(), item, first); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the disk-full turn to settle", func() bool {
		return getItem(t, s, item.ID).Effects[1].Status != "dispatched"
	})
	if n, agents := fx.swept(); n != 1 {
		t.Fatalf("the retry ran %d sweep(s) for %v, want the sweep once before it", n, agents)
	} else if len(agents) != 1 || agents[0] != first.Worker.AgentID {
		t.Fatalf("the sweep ran for %v, want the failed worker %q", agents, first.Worker.AgentID)
	}
	got := getItem(t, s, item.ID)
	if got.Decision != nil {
		t.Fatalf("a full disk raised a decision for a person: %+v", got.Decision)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("the full disk charged a repair round: %d rounds", len(got.Rounds))
	}
	retried := got.Effects[1]
	if retried.Status != "prepared" || retried.StallRetries != 1 || !strings.HasPrefix(retried.StallCause, factoryDiskFullCause) {
		t.Fatalf("the disk-full effect is %s with %d stall retries and cause %q, want it prepared for one retry",
			retried.Status, retried.StallRetries, retried.StallCause)
	}
	if msg, ok := factoryEventMessage(got, "stall_retry"); !ok || !strings.HasPrefix(msg, factoryDiskFullCause) {
		t.Fatalf("the disk-full retry is not journalled with its cause: %q (found %v)", msg, ok)
	}
}

// Past the stall budget a continuously full disk confirms a worker failure
// whose reason names the full filesystem (factory-worker-tmp, R4).
func TestDiskFullExhaustsToWorkerFailed(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 21, 11, 20, 0, 0, time.UTC)}
	fx := &diskFullEffects{stalledWorkerEffects: &stalledWorkerEffects{
		failure: diskFullTurnError(),
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
	}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := stalledItem(t, s, "diskfull-budget", clock.now())
	c.admitAfterRecovery()

	for attempt := 1; attempt <= factoryStallRetryLimit+1; attempt++ {
		got := getItem(t, s, item.ID)
		if got.Decision != nil {
			t.Fatalf("attempt %d raised a decision before the budget was spent: %+v", attempt, got.Decision)
		}
		last := got.Effects[len(got.Effects)-1]
		if last.ID != item.Effects[1].ID || last.Status != "prepared" {
			t.Fatalf("attempt %d is effect %s %s, want the same step prepared", attempt, last.ID, last.Status)
		}
		if err := c.dispatch(context.Background(), got, last); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, "the disk-full turn to settle", func() bool {
			cur := getItem(t, s, item.ID)
			return cur.Effects[1].Status != "dispatched" || cur.Decision != nil
		})
	}
	got := getItem(t, s, item.ID)
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("after the budget the item has decision %+v, want worker_failed", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, factoryDiskFullCause) {
		t.Fatalf("the worker_failed reason %q does not name the full filesystem", got.Decision.Reason)
	}
	if !strings.Contains(got.Decision.Reason, "no space left on device") {
		t.Fatalf("the worker_failed reason %q does not carry what the failed turn reported", got.Decision.Reason)
	}
	if free := workerTmpFreeText(); free != "" && !strings.Contains(got.Decision.Reason, free) {
		t.Fatalf("the worker_failed reason %q does not carry the free space %q", got.Decision.Reason, free)
	}
	if got.Effects[1].StallRetries != factoryStallRetryLimit {
		t.Fatalf("the effect records %d stall retries, want the limit %d", got.Effects[1].StallRetries, factoryStallRetryLimit)
	}
	if n, _ := fx.swept(); n != factoryStallRetryLimit+1 {
		t.Fatalf("the sweeps ran %d times, want one per attempt (%d)", n, factoryStallRetryLimit+1)
	}
}

// diskFullStalledTurnError is what the bridge receives when a full disk broke
// a turn and the model provider's stream was cut off too: a synthesis refusal
// wraps the worker's own turn error, which names both.
func diskFullStalledTurnError() error {
	return &rpcError{Code: -32000, Message: "server error: turn failed: synthesizer reported an incomplete turn: " +
		"no stream activity from the model provider for 5m0s; re-running package verification after disk exhaustion " +
		"broke the link step: write /tmp/go-build123/b001/pkg.test: no space left on device"}
}

// A result whose text names both a cut-off stream and a full disk takes the
// disk-full path: the sweep runs and the cause names the disk rather than the
// transport, and past the budget the worker_failed reason names the disk
// (factory-worker-tmp, R4).
func TestDiskFullWinsOverStreamStallMarker(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 21, 11, 20, 0, 0, time.UTC)}
	fx := &diskFullEffects{stalledWorkerEffects: &stalledWorkerEffects{
		failure: diskFullStalledTurnError(),
		obs:     FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
	}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := stalledItem(t, s, "diskfull-stalled", clock.now())
	c.admitAfterRecovery()

	for attempt := 1; attempt <= factoryStallRetryLimit+1; attempt++ {
		got := getItem(t, s, item.ID)
		if got.Decision != nil {
			t.Fatalf("attempt %d raised a decision before the budget was spent: %+v", attempt, got.Decision)
		}
		last := got.Effects[len(got.Effects)-1]
		if last.ID != item.Effects[1].ID || last.Status != "prepared" {
			t.Fatalf("attempt %d is effect %s %s, want the same step prepared", attempt, last.ID, last.Status)
		}
		if err := c.dispatch(context.Background(), got, last); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, "the disk-full turn to settle", func() bool {
			cur := getItem(t, s, item.ID)
			return cur.Effects[1].Status != "dispatched" || cur.Decision != nil
		})
		after := getItem(t, s, item.ID)
		if attempt <= factoryStallRetryLimit {
			cause := after.Effects[1].StallCause
			if !strings.HasPrefix(cause, factoryDiskFullCause) {
				t.Fatalf("attempt %d took cause %q, want the disk-full cause", attempt, cause)
			}
		}
		if n, _ := fx.swept(); n != attempt {
			t.Fatalf("attempt %d ran %d sweep(s), want the sweep before each attempt", attempt, n)
		}
	}
	got := getItem(t, s, item.ID)
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("after the budget the item has decision %+v, want worker_failed", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, factoryDiskFullCause) {
		t.Fatalf("the worker_failed reason %q does not name the full filesystem", got.Decision.Reason)
	}
}

// factoryDiskFullNamesDiskFull: the classifier matches every wording a worker
// result uses for a full filesystem, and nothing else.
func TestFactoryDiskFullNamesDiskFull(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"build write past the disk", errors.New("write /tmp/go-build1/b001/x.test: no space left on device"), true},
		{"errno name", errors.New("write failed: ENOSPC"), true},
		{"synthesizer reason", errors.New("synthesizer reported an incomplete turn: re-running package verification after disk exhaustion broke the link step"), true},
		{"plain wording", errors.New("disk full while copying the tree"), true},
		{"nothing to do with the disk", errors.New("factory: missing final JSON report"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := factoryDiskFull(tc.err); got != tc.want {
				t.Fatalf("factoryDiskFull(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// A worker's temp path under /var/tmp fits a unix socket's limit (S1): the
// folder name and the agent id together stay well inside about 107 characters.
func TestWorkerTmpRootIsShort(t *testing.T) {
	root := workerTmpRootFor("/var/tmp", 1234, "/home/someone/.local/share/marshal/state/daemon")
	dir := filepath.Join(root, "a1b2c3d4e5f6g7h8")
	if len(dir) > 50 {
		t.Fatalf("a worker's temp path is %d characters, want at most 50: %s", len(dir), dir)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("workerTmpRootFor created something: %v", err)
	}
}

// Two daemons never share the folder above the workers' roots (S3).
func TestTwoDaemonsHaveTheirOwnTmpRoot(t *testing.T) {
	base := t.TempDir()
	a := workerTmpRootFor(base, os.Getuid(), filepath.Join(t.TempDir(), "one"))
	b := workerTmpRootFor(base, os.Getuid(), filepath.Join(t.TempDir(), "two"))
	if a == b {
		t.Fatalf("two daemons share the worker temp root %s", a)
	}
}

// A worker builds in the short root when the fleet was told to use one, with
// TMPDIR and GOTMPDIR pointing there and the root private to the user (S1, S2).
func TestAWorkerBuildsInTheShortRoot(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("owner checks are not available on this system")
	}
	base := t.TempDir()
	f := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	f.UseShortWorkerTmp(base)
	if f.workerTmpRoot == "" {
		t.Fatalf("UseShortWorkerTmp(%s) did not set a short root", base)
	}
	a := Agent{ID: "worker-short", Project: t.TempDir(), FactoryItemID: "item-1", FactoryRole: "implementer"}
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	want := filepath.Join(f.workerTmpRoot, a.ID)
	if !strings.HasPrefix(want, base+string(filepath.Separator)) {
		t.Fatalf("the worker's temp root %q is not under the base %q", want, base)
	}
	for _, key := range []string{"TMPDIR", "GOTMPDIR"} {
		got, ok := workerTempEnvValue(child.Env, key)
		if !ok || got != want {
			t.Fatalf("%s = %q (set %v), want %q", key, got, ok, want)
		}
	}
	info, err := os.Stat(want)
	if err != nil {
		t.Fatalf("the worker's temp root was not created: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("the worker's temp root has mode %o, want 700", perm)
	}
}

// A folder above the workers' roots that is a link is refused, and the workers
// keep the old place under the state directory (S2).
func TestALinkedTmpRootIsRefused(t *testing.T) {
	base := t.TempDir()
	stateDir := t.TempDir()
	root := workerTmpRootFor(base, os.Getuid(), stateDir)
	target := t.TempDir()
	if err := os.Symlink(target, root); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, stateDir, Limits{MaxConcurrent: 1}, "")
	f.UseShortWorkerTmp(base)
	if f.workerTmpRoot != "" {
		t.Fatalf("a linked temp root %s was accepted", root)
	}
	a := Agent{ID: "worker-linked", Project: t.TempDir(), FactoryItemID: "item-1", FactoryRole: "implementer"}
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	want := filepath.Join(stateDir, "tmp", a.ID)
	got, ok := workerTempEnvValue(child.Env, "TMPDIR")
	if !ok || got != want {
		t.Fatalf("TMPDIR = %q (set %v), want the old place %q", got, ok, want)
	}
}

// A temp root that only has permissions too open is tightened to 0700 (S2).
func TestAnOpenTmpRootIsTightened(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("owner checks are not available on this system")
	}
	root := filepath.Join(t.TempDir(), "marshal-root")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := openWorkerTmpRoot(root, os.Getuid()); err != nil {
		t.Fatalf("openWorkerTmpRoot tightened a merely open root: %v", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("the temp root has mode %o, want 700", perm)
	}
}

// A root the owner cannot enter — mode 0500, which a umask on the owner bits
// or a chmod leaves behind — is tightened to 0700 too; otherwise every worker
// would fail to make its own root under it, with no fallback (S2).
func TestAnUnwritableTmpRootIsTightened(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("owner checks are not available on this system")
	}
	root := filepath.Join(t.TempDir(), "marshal-root")
	if err := os.Mkdir(root, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := openWorkerTmpRoot(root, os.Getuid()); err != nil {
		t.Fatalf("openWorkerTmpRoot refused a root it can tighten: %v", err)
	}
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Fatalf("the temp root has mode %o, want 700", perm)
	}
	if err := os.Mkdir(filepath.Join(root, "worker"), 0o700); err != nil {
		t.Fatalf("a worker cannot make its root under the tightened root: %v", err)
	}
}

// A fleet that was not told to use a short root keeps the old place under the
// state directory (S2, S4).
func TestAFleetKeepsTheOldRootUnlessTold(t *testing.T) {
	f := NewFleet(NewWorkspace(filepath.Join(t.TempDir(), "fleet.json")), "", nil, t.TempDir(), Limits{MaxConcurrent: 1}, "")
	a := Agent{ID: "worker-old", Project: t.TempDir(), FactoryItemID: "item-1", FactoryRole: "implementer"}
	child, err := f.newRuntime(a)
	if err != nil {
		t.Fatalf("newRuntime: %v", err)
	}
	want := filepath.Join(f.stateDir, "tmp", a.ID)
	got, ok := workerTempEnvValue(child.Env, "TMPDIR")
	if !ok || got != want {
		t.Fatalf("TMPDIR = %q (set %v), want %q", got, ok, want)
	}
}

// Clean-up covers both the short root and the old place under the state
// directory (S4): an orphan is reclaimed wherever it is.
func TestTheSweepClearsAnOrphanInEitherPlace(t *testing.T) {
	shortRoot := filepath.Join(t.TempDir(), "short")
	oldRoot := filepath.Join(t.TempDir(), "state", "tmp")
	shortOrphan := filepath.Join(shortRoot, "orphan-short")
	oldOrphan := filepath.Join(oldRoot, "orphan-old")
	workerTmpWriteFile(t, filepath.Join(shortOrphan, "a.go"), "orphaned")
	workerTmpWriteFile(t, filepath.Join(oldOrphan, "b.go"), "orphaned")

	s := workerTmpSweep{
		roots:      []string{shortRoot, oldRoot},
		sysTmp:     t.TempDir(),
		maxAge:     workerTmpGoBuildMaxAge,
		now:        time.Now,
		live:       func(string) bool { return false },
		referenced: func(string) bool { return false },
	}
	removed, _ := s.run()
	if removed != 2 {
		t.Fatalf("the sweep removed %d entr(ies), want the orphan in each place", removed)
	}
	for _, dir := range []string{shortOrphan, oldOrphan} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("an orphaned root outlived the sweep: %s (%v)", dir, err)
		}
	}
}

// A worker still running in the old place after an update keeps its root: the
// start-up sweep leaves a live worker alone wherever its root is (S4).
func TestTheSweepKeepsALiveWorkerInTheOldPlace(t *testing.T) {
	shortRoot := filepath.Join(t.TempDir(), "short")
	oldRoot := filepath.Join(t.TempDir(), "state", "tmp")
	liveOld := filepath.Join(oldRoot, "live-worker")
	orphanShort := filepath.Join(shortRoot, "orphan-worker")
	workerTmpWriteFile(t, filepath.Join(liveOld, "go-build1", "a.go"), "live")
	workerTmpWriteFile(t, filepath.Join(orphanShort, "go-build2", "b.go"), "orphaned")

	s := workerTmpSweep{
		roots:      []string{shortRoot, oldRoot},
		sysTmp:     t.TempDir(),
		maxAge:     workerTmpGoBuildMaxAge,
		now:        time.Now,
		live:       func(id string) bool { return id == "live-worker" },
		referenced: func(string) bool { return false },
	}
	removed, _ := s.run()
	if removed != 1 {
		t.Fatalf("the sweep removed %d entr(ies), want only the orphan", removed)
	}
	if _, err := os.Stat(liveOld); err != nil {
		t.Fatalf("the sweep reclaimed a live worker's root in the old place: %v", err)
	}
	if _, err := os.Stat(orphanShort); !os.IsNotExist(err) {
		t.Fatalf("the orphaned root outlived the sweep: %v", err)
	}
}

// Parking a worker removes its root from both the short folder and the old
// place (S4).
func TestParkingRemovesTheRootInBothPlaces(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("owner checks are not available on this system")
	}
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	f.UseShortWorkerTmp(t.TempDir())
	if f.workerTmpRoot == "" {
		t.Fatal("UseShortWorkerTmp did not set a short root")
	}
	roots := f.workerTmpRoots()
	if len(roots) != 2 {
		t.Fatalf("the fleet holds %d temp root folders, want the short one and the old place", len(roots))
	}
	for _, root := range roots {
		dir := filepath.Join(root, w.AgentID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.ParkFactoryWorker(context.Background(), w); err != nil {
		t.Fatalf("park: %v", err)
	}
	for _, root := range roots {
		if _, err := os.Stat(filepath.Join(root, w.AgentID)); !os.IsNotExist(err) {
			t.Fatalf("the parked worker's temp root in %s outlived its runtime: %v", root, err)
		}
	}
}

// A worker whose turn failed because a filesystem was full is swept in its own
// root wherever that root is (S4, R4): a worker still building in the old place
// after an update gets its stale go-build directories reclaimed too, so the
// retry does not re-dispatch into the still-full filesystem.
func TestSweepWorkerTmpForCoversTheOldPlace(t *testing.T) {
	if procReferencedPaths() == nil {
		t.Skip("cannot check whether a process holds a go-build directory on this system")
	}
	f, w, _, _ := parkedFixture(t, json.RawMessage(`{}`), nil)
	f.UseShortWorkerTmp(t.TempDir())
	if f.workerTmpRoot == "" {
		t.Fatal("UseShortWorkerTmp did not set a short root")
	}
	at := time.Now().Add(-7 * time.Hour)
	stale := map[string]string{}
	for _, root := range f.workerTmpRoots() {
		dir := filepath.Join(root, w.AgentID, "go-build-stale", "b001")
		stale[root] = filepath.Join(root, w.AgentID, "go-build-stale")
		workerTmpWriteFile(t, filepath.Join(dir, "x.go"), "failed build output")
		if err := os.Chtimes(stale[root], at, at); err != nil {
			t.Fatal(err)
		}
	}
	removed, bytes := f.SweepWorkerTmpFor(w.AgentID)
	if removed != len(stale) || bytes <= 0 {
		t.Fatalf("SweepWorkerTmpFor removed %d dir(s) / %d bytes, want the stale go-build directory in each place", removed, bytes)
	}
	for root, dir := range stale {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("the stale go-build directory under %s outlived the sweep: %v", root, err)
		}
	}
}
