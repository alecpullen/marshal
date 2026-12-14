package bridge

// This file pins plan 3 task 2: independent intake is held at its durable
// boundary while a drain is in flight.
//
// The intake surfaces it covers are the ones the design's "Work that gets to
// finish" table names: a scheduled and a manual run, an inbound MCP/HTTP
// submission, the issue poller's cursor and occurrence, and a retained agent
// the start-up recovery would restore. For each of them the gate is checked
// before the first side effect — before a cursor moves, before a slot is
// taken, before a dispatch is claimed — so a refused operation leaves nothing
// behind, and an accepted one is accounted for before it starts.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// drainIntakeFixture is the drain-owner fixture — fakes that answer the owner
// gate, a coordinator over a test journal, and a hook that parks a project
// child's creation — with the counters an intake assertion reads.
type drainIntakeFixture struct {
	*drainOwnerFixture
}

func newDrainIntakeFixture(t *testing.T) *drainIntakeFixture {
	t.Helper()
	x := &drainIntakeFixture{drainOwnerFixture: newDrainOwnerFixture(t)}
	t.Cleanup(func() {
		// A released submission finishes its prompt after the test body ends;
		// wait for the schedule bookkeeping it writes.
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			x.f.sched.mu.Lock()
			n := len(x.f.sched.inflight)
			x.f.sched.mu.Unlock()
			if n == 0 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return x
}

// projectChildren is how many project children the fleet has created: the
// spawn counter for everything that runs on a shared child.
func (x *drainIntakeFixture) projectChildren() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.byRoot)
}

// ownChildren is how many children an agent kept for itself: the spawn counter
// for a git or workspace agent.
func (x *drainIntakeFixture) ownChildren() int {
	x.mu.Lock()
	defer x.mu.Unlock()
	return len(x.byID)
}

// start closes admission with a drain request and returns its operation id.
func (x *drainIntakeFixture) start(t *testing.T) string {
	t.Helper()
	st, err := x.c.Start(drainOwnerInstance, drainTestPair("target-1"), drainRunningPair, 0)
	if err != nil {
		t.Fatalf("start the drain: %v", err)
	}
	if st.OperationID == "" || st.Phase == "" {
		t.Fatalf("drain request = %+v, want a committed operation", st)
	}
	return st.OperationID
}

// withdraw withdraws the drain and thaws its owners, which is what settles it
// and reopens admission.
func (x *drainIntakeFixture) withdraw(t *testing.T, opID string) {
	t.Helper()
	if _, err := x.c.Withdraw(drainOwnerInstance, opID); err != nil {
		t.Fatalf("withdraw the drain: %v", err)
	}
	x.f.ThawDrainGates(ctlContext(t))
	if x.f.intakeGateClosed() {
		t.Fatalf("the gate is still closed after the withdrawal settled: %+v", x.c.Status())
	}
}

// refusal reports the typed daemon_draining answer in err, failing when err is
// anything else. It returns the refusal so a caller can check what it names.
func refusalOf(t *testing.T, err error) *intakeRefusal {
	t.Helper()
	var refusal *intakeRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("got %v, want a typed daemon_draining refusal", err)
	}
	if refusal.Code != "daemon_draining" {
		t.Fatalf("refusal code = %q, want daemon_draining", refusal.Code)
	}
	if !errors.Is(err, ErrIntakeDraining) {
		t.Fatalf("%v is not ErrIntakeDraining", err)
	}
	return refusal
}

// heldRecords is every entry the gate is holding, as the durable journal has
// it.
func heldRecords(t *testing.T, f *Fleet) []heldIntake {
	t.Helper()
	recs, err := f.intakeHolds().snapshot()
	if err != nil {
		t.Fatalf("read the held intake journal: %v", err)
	}
	return recs
}

// TestDrainIntake holds every independent intake surface at its durable
// boundary: the gate refuses fresh starts before their first side effect, keeps
// the work waiting for a human waiting for a human, keeps the work the gate did
// accept accounted for, and releases what it deferred exactly once through the
// dispatcher that was refused.
func TestDrainIntake(t *testing.T) {
	t.Run("a scheduled run keeps its due occurrence", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		scheduleRecipe(t, f)
		putSchedule(t, f, Schedule{ID: "s1", Project: t.TempDir(), Cron: "*/5 * * * *", Enabled: true})
		f.sched.lastTick = utc("2026-03-02 12:03")

		opID := x.start(t)
		f.schedulerTick(utc("2026-03-02 12:05"))

		// Nothing started, nothing consumed, and the fire is still due: the
		// window did not move past the occurrence the gate refused.
		if n := len(scheduleAgents(f)); n != 0 {
			t.Fatalf("%d scheduled runs started while the gate was closed", n)
		}
		if n := x.projectChildren(); n != 0 {
			t.Fatalf("%d project children were spawned for a refused run", n)
		}
		if s, _ := f.ws.Schedule("s1"); !s.LastRun.IsZero() || s.LastRunAgent != "" {
			t.Fatalf("the refused run advanced the schedule's cursor: %+v", s)
		}
		f.sched.mu.Lock()
		last := f.sched.lastTick
		f.sched.mu.Unlock()
		if !last.Equal(utc("2026-03-02 12:03")) {
			t.Fatalf("lastTick advanced to %s while the gate was closed", last)
		}

		// The withdrawal releases the occurrence once, through the dispatcher
		// that was refused.
		x.withdraw(t, opID)
		f.schedulerTick(utc("2026-03-02 12:05"))
		// A due run is dispatched on its own goroutine, so the released
		// occurrence starts asynchronously.
		waitFor(t, 5*time.Second, "the released run to start", func() bool {
			return len(scheduleAgents(f)) == 1
		})
		waitFor(t, 5*time.Second, "the released run to finish", func() bool {
			s, _ := f.ws.Schedule("s1")
			return s.LastResult == "ok"
		})
		// The released occurrence prompted its agent once: one run, one turn.
		if got := fakeCalls(x.fake(scheduleAgents(f)[0].ID), "session/prompt"); got != 1 {
			t.Fatalf("%d prompts on the released run's agent, want 1", got)
		}
		// The next window is not due again until 12:10, so the occurrence was
		// released once rather than repeated.
		f.schedulerTick(utc("2026-03-02 12:06"))
		if n := len(scheduleAgents(f)); n != 1 {
			t.Fatalf("%d runs, want the released occurrence once", n)
		}
	})

	t.Run("a manual run is refused with zero side effects", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		scheduleRecipe(t, f)
		putSchedule(t, f, Schedule{ID: "s1", Project: t.TempDir(), Cron: "*/5 * * * *", Enabled: true})

		opID := x.start(t)
		id, err := f.runSchedule(context.Background(), "s1", f.now())
		if id != "" {
			t.Fatalf("a refused manual run named agent %q", id)
		}
		refusal := refusalOf(t, err)
		if refusal.DrainID != opID || refusal.InstanceID != drainOwnerInstance {
			t.Fatalf("refusal = %+v, want drain %q on instance %q", refusal, opID, drainOwnerInstance)
		}
		if refusal.Surface != intakeSurfaceSchedule {
			t.Fatalf("refusal surface = %q, want the schedule", refusal.Surface)
		}
		if n := len(scheduleAgents(f)); n != 0 {
			t.Fatalf("%d runs started for a refused manual run", n)
		}
		if s, _ := f.ws.Schedule("s1"); !s.LastRun.IsZero() || s.LastResult != "" {
			t.Fatalf("the refusal wrote a result on the schedule: %+v", s)
		}
		f.sched.mu.Lock()
		inflight := len(f.sched.inflight)
		f.sched.mu.Unlock()
		if inflight != 0 {
			t.Fatalf("the refusal claimed a dispatch slot (%d in flight)", inflight)
		}
	})

	t.Run("an autonomous submission is held durably and released once", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
			t.Fatal(err)
		}
		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "held work", Prompt: "do it", RequestID: "req-held-1"}

		opID := x.start(t)
		res, err := f.Submit(context.Background(), req)
		if err != nil {
			t.Fatalf("Submit while draining: %v", err)
		}
		if res.Status != intakeHeldStatus || res.PendingID == "" {
			t.Fatalf("submit while draining = %+v, want a held entry with its id", res)
		}
		if res.DrainID != opID {
			t.Fatalf("held receipt names drain %q, want %q", res.DrainID, opID)
		}
		// Zero side effects: no agent, no child, no capacity, and the entry is
		// not a submission awaiting a human either.
		if n := x.ownChildren() + x.projectChildren(); n != 0 {
			t.Fatalf("%d children were spawned for a held submission", n)
		}
		if n := len(f.Snapshot()); n != 0 {
			t.Fatalf("%d agents were created for a held submission", n)
		}
		if _, ok := f.ws.PendingByID(res.PendingID); ok {
			t.Fatal("a held entry was queued as a submission awaiting approval")
		}
		if running, _ := f.slots.stats(); running != 0 {
			t.Fatalf("a held submission consumed %d slot(s)", running)
		}
		// The record is durable before the receipt: it is on disk, under the
		// instance's private state, and it survives this process's memory.
		path := filepath.Join(f.stateDir, intakeHoldName)
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatalf("the held entry is not durable: %v", rerr)
		}
		if !strings.Contains(string(data), "req-held-1") {
			t.Fatalf("the held journal does not carry the request id: %s", data)
		}
		if held := heldRecords(t, f); len(held) != 1 || held[0].ID != res.PendingID {
			t.Fatalf("held journal = %+v, want one entry with id %q", held, res.PendingID)
		}

		// A repeated submit under the same request id resolves to the entry
		// that is already recorded rather than holding a second copy.
		again, err := f.Submit(context.Background(), req)
		if err != nil {
			t.Fatalf("repeated Submit while draining: %v", err)
		}
		if again.PendingID != res.PendingID {
			t.Fatalf("repeated submit = %q, want the held id %q", again.PendingID, res.PendingID)
		}
		if held := heldRecords(t, f); len(held) != 1 {
			t.Fatalf("the repeated submit held %d entries, want 1", len(held))
		}

		// The withdrawal releases it through the dispatcher that refused it:
		// one agent, one prompt, and nothing left held.
		x.withdraw(t, opID)
		if held := heldRecords(t, f); len(held) != 0 {
			t.Fatalf("the settled drain left %d entries held", len(held))
		}
		if n := x.ownChildren(); n != 1 {
			t.Fatalf("%d children after the release, want 1", n)
		}
		agents := f.ws.Agents()
		if len(agents) != 1 || agents[0].Name != "held work" {
			t.Fatalf("agents = %+v, want the released submission", agents)
		}
		// The released submission carries the request it was held with: the
		// replay resumed that work rather than starting something else.
		if agents[0].Prompt != "do it" {
			t.Fatalf("the released agent's prompt = %q, want the held request's", agents[0].Prompt)
		}
		// Releasing again is a no-op: each accepted action appears once.
		if n := f.releaseHeldIntake(context.Background()); n != 0 {
			t.Fatalf("a second release resumed %d entries, want none", n)
		}
		if n := x.ownChildren(); n != 1 {
			t.Fatalf("%d children after a second release, want 1", n)
		}
	})

	t.Run("a held entry that cannot be saved is not acknowledged", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
			t.Fatal(err)
		}
		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "storage", Prompt: "do it", RequestID: "req-storage-1"}

		x.start(t)
		store := f.intakeHolds()
		store.mu.Lock()
		store.write = func(string, []byte, os.FileMode) error { return errors.New("disk is on fire") }
		store.mu.Unlock()

		res, err := f.Submit(context.Background(), req)
		if err == nil {
			t.Fatalf("Submit answered %+v although the held entry could not be saved", res)
		}
		if res.PendingID != "" {
			t.Fatalf("a receipt was handed out for an entry that was not saved: %+v", res)
		}
		if n := x.ownChildren(); n != 0 {
			t.Fatalf("%d children were spawned after a failed hold", n)
		}

		// The same request id retried, once the journal can write, is one
		// entry: the failure left nothing to duplicate.
		store.mu.Lock()
		store.write = nil
		store.loaded, store.loadErr = false, nil
		store.mu.Unlock()
		res, err = f.Submit(context.Background(), req)
		if err != nil {
			t.Fatalf("retried Submit: %v", err)
		}
		if res.Status != intakeHeldStatus {
			t.Fatalf("retried submit = %+v, want a held entry", res)
		}
		if held := heldRecords(t, f); len(held) != 1 {
			t.Fatalf("the retry left %d held entries, want 1", len(held))
		}
	})

	t.Run("the hold journal is flushed before its receipt is answered", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
			t.Fatal(err)
		}
		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "durable", Prompt: "do it", RequestID: "req-durable-1"}

		// The journal's own write, watched at its two durability steps: the
		// temporary file is flushed while the destination is still the previous
		// document, and the directory is flushed once the rename has published
		// the record. A receipt answered between the two would name a record
		// that a crash can still lose.
		store := f.intakeHolds()
		path := filepath.Join(f.stateDir, intakeHoldName)
		read := func() string {
			data, err := os.ReadFile(path)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(data))
		}
		var mu sync.Mutex
		var steps []string
		store.mu.Lock()
		store.syncs = fileSyncs{
			syncFile: func(fh *os.File) error {
				mu.Lock()
				steps = append(steps, "file:"+read())
				mu.Unlock()
				return fh.Sync()
			},
			syncDir: func(dir string) error {
				mu.Lock()
				steps = append(steps, "dir:"+dir+":"+read())
				mu.Unlock()
				return syncDir(dir)
			},
		}
		store.mu.Unlock()

		opID := x.start(t)
		res, err := f.Submit(context.Background(), req)
		if err != nil {
			t.Fatalf("Submit while draining: %v", err)
		}
		if res.Status != intakeHeldStatus {
			t.Fatalf("submit = %+v, want the work held durably", res)
		}

		mu.Lock()
		got := append([]string(nil), steps...)
		mu.Unlock()
		if len(got) != 2 {
			t.Fatalf("the journal took %d durability steps %q, want a file flush and a directory flush", len(got), got)
		}
		if strings.Contains(got[0], "req-durable-1") {
			t.Fatalf("the temporary file was flushed after it had already been renamed into place: %q", got[0])
		}
		if !strings.HasPrefix(got[0], "file:") {
			t.Fatalf("the first durability step was %q, want the temporary file's flush", got[0])
		}
		want := "dir:" + f.stateDir
		if !strings.HasPrefix(got[1], want) {
			t.Fatalf("the second durability step was %q, want the journal's directory (%q) synced after the rename", got[1], want)
		}
		if !strings.Contains(got[1], "req-durable-1") {
			t.Fatalf("the directory was flushed before the record was renamed into place: %q", got[1])
		}

		// A flush that fails leaves nothing to acknowledge and nothing behind:
		// the record is not on the disk, so no receipt is handed out, and the
		// temporary file a failed write leaves is removed.
		store.mu.Lock()
		store.syncs = fileSyncs{
			syncFile: func(*os.File) error { return errors.New("the disk would not flush") },
			syncDir:  syncDir,
		}
		store.mu.Unlock()
		res, err = f.Submit(context.Background(), SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "unflushed", Prompt: "do it", RequestID: "req-durable-2"})
		if err == nil {
			t.Fatalf("Submit answered %+v although the record could not be flushed", res)
		}
		if res.PendingID != "" {
			t.Fatalf("a receipt was handed out for a record that was not flushed: %+v", res)
		}
		if n := x.ownChildren(); n != 0 {
			t.Fatalf("%d children were spawned by a submission that was not saved", n)
		}
		entries, rerr := os.ReadDir(f.stateDir)
		if rerr != nil {
			t.Fatalf("read the state directory: %v", rerr)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".tmp-") {
				t.Fatalf("a failed write left %q behind", entry.Name())
			}
		}
		if n := len(heldRecords(t, f)); n != 1 {
			t.Fatalf("%d held entries, want only the flushed one", n)
		}

		// The flushed record is the one the receipt named, and it is on disk.
		if !strings.Contains(read(), res.PendingID) && !strings.Contains(read(), "req-durable-1") {
			t.Fatalf("the journal does not have the acknowledged record: %s", read())
		}
		x.withdraw(t, opID)
	})

	t.Run("a submission awaiting approval stays pending and gated", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		// A client that is not autonomous: intake stores the work for a
		// human, and starting it is the human's decision.
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID}); err != nil {
			t.Fatal(err)
		}

		opID := x.start(t)
		res, err := f.Submit(context.Background(), SpawnRequest{
			Origin: OriginMCP, ClientID: "c1", RepoID: "r1", Title: "ask first", Prompt: "do it",
		})
		if err != nil {
			t.Fatalf("Submit while draining: %v", err)
		}
		if res.Status != "pending" || res.PendingID == "" {
			t.Fatalf("submit while draining = %+v, want the submission awaiting approval", res)
		}
		if n := len(heldRecords(t, f)); n != 0 {
			t.Fatalf("%d held entries for work awaiting a human, want 0", n)
		}
		// Approval is a fresh start, so the drain refuses it and the record
		// stays for the human to approve once admission is open again.
		if id, err := f.Approve(context.Background(), res.PendingID); id != "" || err == nil {
			t.Fatalf("Approve answered %q, %v while draining", id, err)
		} else if refusalOf(t, err).DrainID != opID {
			t.Fatalf("Approve refusal = %v, want drain %q", err, opID)
		}
		if _, ok := f.ws.PendingByID(res.PendingID); !ok {
			t.Fatal("the refusal discarded the submission awaiting approval")
		}
		if n := x.ownChildren(); n != 0 {
			t.Fatalf("%d children were spawned by a refused approval", n)
		}

		// Human approval is still required after the drain settles: the record
		// is not started by the release.
		x.withdraw(t, opID)
		if n := len(f.Snapshot()); n != 0 {
			t.Fatalf("%d agents were started without an approval", n)
		}
		id, err := f.Approve(context.Background(), res.PendingID)
		if err != nil {
			t.Fatalf("Approve after the drain settled: %v", err)
		}
		if id == "" {
			t.Fatal("Approve started nothing after the drain settled")
		}
		if n := x.ownChildren(); n != 1 {
			t.Fatalf("%d children after the approval, want 1", n)
		}
	})

	t.Run("the poller keeps its cursor and occurrence", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			if strings.HasSuffix(r.URL.Path, "/issues/42") {
				_, _ = w.Write([]byte(`{"number":42,"title":"fix it","body":"please","html_url":"https://github.com/you/r/issues/42","labels":[{"name":"marshal"}]}`))
				return
			}
			_, _ = w.Write([]byte(`[{"number":42,"title":"fix it","body":"please","html_url":"https://github.com/you/r/issues/42","labels":[{"name":"marshal"}]}]`))
		}))
		defer srv.Close()
		registerWatchingRepo(t, f, "r1", "marshal")
		repo, _ := f.ws.Repo("r1")
		repo.APIBase = srv.URL
		if err := f.ws.PutRepo(repo); err != nil {
			t.Fatal(err)
		}

		opID := x.start(t)
		f.pollOnce(context.Background())
		if got := atomic.LoadInt32(&calls); got != 0 {
			t.Fatalf("the forge was asked %d times while the gate was closed", got)
		}
		if n := len(f.ws.Pending()); n != 0 {
			t.Fatalf("%d submissions were stored by a refused poll", n)
		}
		if r, _ := f.ws.Repo("r1"); !r.LastPolled.IsZero() {
			t.Fatalf("a refused poll advanced the cursor to %s", r.LastPolled)
		}
		if got := f.ws.SubmittedIssues("r1"); len(got) != 0 {
			t.Fatalf("a refused poll recorded issue submission %v", got)
		}

		// The cursor was the occurrence: once the gate opens the next poll
		// submits the issue, exactly once.
		x.withdraw(t, opID)
		f.pollOnce(context.Background())
		if n := len(f.ws.Pending()); n != 1 {
			t.Fatalf("%d submissions after the drain settled, want 1", n)
		}
		if got := f.ws.SubmittedIssues("r1"); len(got) != 1 || got[0] != 42 {
			t.Fatalf("submitted issues = %v, want [42]", got)
		}
		if r, _ := f.ws.Repo("r1"); r.LastPolled.IsZero() {
			t.Fatal("the released poll left the cursor where it was")
		}
		f.pollOnce(context.Background())
		if n := len(f.ws.Pending()); n != 1 {
			t.Fatalf("%d submissions after a second poll, want 1 — the issue was resubmitted", n)
		}
	})

	t.Run("a queued agent is restored after the drain settles", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		rec := retainedRecord("a1")
		rec.Project, rec.Workspace, rec.SourceKind = t.TempDir(), nil, "local"
		if err := f.ws.PutAgent(rec); err != nil {
			t.Fatal(err)
		}

		opID := x.start(t)
		// The start-up recovery reconciles its retained records and gives this
		// one its place, exactly as a daemon that comes up during a drain does.
		f.StartRecovery(ctlContext(t))
		f.RecoverQueued()
		if n := x.projectChildren(); n != 0 {
			t.Fatalf("%d agents were restored while the gate was closed", n)
		}
		if state := f.Recovery("a1"); state != RecoveryWaiting {
			t.Fatalf("recovery state = %q, want the record still waiting", state)
		}
		if running, _ := f.slots.stats(); running != 0 {
			t.Fatalf("a deferred restore consumed %d slot(s)", running)
		}
		if q := f.RecoveryQueue(); len(q) != 1 || q[0] != "a1" {
			t.Fatalf("recovery queue = %v, want the record still queued", q)
		}

		// The release wakes the queue, so the retained record is restored
		// once, without waiting for the next daemon start.
		x.withdraw(t, opID)
		waitFor(t, 5*time.Second, "the retained agent to be restored", func() bool {
			return f.Recovery("a1") == RecoveryReady
		})
		if n := x.projectChildren(); n != 1 {
			t.Fatalf("%d restores after the drain settled, want 1", n)
		}
	})

	t.Run("activation holds fresh starts and the next daemon releases held work once", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
			t.Fatal(err)
		}
		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "after the restart", Prompt: "do it", RequestID: "req-held-2"}

		opID := x.start(t)
		if _, err := f.Submit(context.Background(), req); err != nil {
			t.Fatalf("Submit while draining: %v", err)
		}
		// Activation commits with nothing outstanding, and admission stays
		// shut through teardown: the held work is not replayed behind the
		// barrier. Owner discovery found nobody to register and says so: a
		// silence of the same shape is not an owner set.
		sealOwners(t, x.c, drainOwnerInstance)
		if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); err != nil {
			t.Fatalf("activate: %v", err)
		}
		if n := f.releaseHeldIntake(context.Background()); n != 0 {
			t.Fatalf("%d entries were resumed after activation committed", n)
		}
		if n := len(heldRecords(t, f)); n != 1 {
			t.Fatalf("%d held entries after activation, want the work to survive it", n)
		}
		if n := x.ownChildren(); n != 0 {
			t.Fatalf("%d agents started behind the activation barrier", n)
		}

		// The next generation comes up with no drain in flight and releases
		// the entry through its original dispatcher.
		f.SetDrainCoordinator(nil)
		if n := f.releaseHeldIntake(context.Background()); n != 1 {
			t.Fatalf("the next daemon resumed %d entries, want 1", n)
		}
		if n := x.ownChildren(); n != 1 {
			t.Fatalf("%d agents after the restart, want 1", n)
		}
		if n := len(heldRecords(t, f)); n != 0 {
			t.Fatalf("%d entries left held after the release", n)
		}
	})

	t.Run("an account that cannot reserve refuses every start", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
			t.Fatal(err)
		}
		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "unreserved", Prompt: "do it", RequestID: "req-unreserved-1"}

		// The account is installed and open, and it cannot mint a reservation:
		// a coordinator whose journal is not answering, which is not the same
		// thing as a fleet that has no coordinator at all.
		x.c.mu.Lock()
		x.c.newID = func() string { return "" }
		x.c.mu.Unlock()

		// The gate answers with the refusal, and the admission it hands back
		// does not read as admitted: there is no reservation under it to be
		// released, and no caller could mistake it for one.
		if admission, aerr := f.admitIntake(intakeKey{Surface: intakeSurfaceSchedule, ID: "s-unreserved"}); aerr == nil {
			t.Fatalf("admission on an account that cannot reserve = %+v, want the typed refusal", admission)
		} else if admission.started() {
			t.Fatalf("an admission with no reservation reads as admitted: %+v", admission)
		}

		// The queue cannot save the work either, so the client is answered with
		// the typed refusal — the same document a closed gate produces — and no
		// receipt for anything.
		store := f.intakeHolds()
		store.mu.Lock()
		store.write = func(string, []byte, os.FileMode) error { return errors.New("the journal is not answering") }
		store.mu.Unlock()

		res, err := f.Submit(context.Background(), req)
		if refusal := refusalOf(t, err); refusal.Surface != intakeSurfaceSubmission {
			t.Fatalf("refusal surface = %q, want the submission", refusal.Surface)
		}
		if res.PendingID != "" || res.AgentID != "" {
			t.Fatalf("an unreserved start was acknowledged: %+v", res)
		}
		if n := x.ownChildren() + x.projectChildren(); n != 0 {
			t.Fatalf("%d children were spawned for an unreserved start", n)
		}
		if n := len(f.Snapshot()); n != 0 {
			t.Fatalf("%d agents were created for an unreserved start", n)
		}

		// Once the queue answers again the same request is held durably, and it
		// is still not run: held work is queued, never admitted without an
		// account.
		store.mu.Lock()
		store.write = nil
		store.mu.Unlock()
		held, err := f.Submit(context.Background(), req)
		if err != nil {
			t.Fatalf("Submit once the queue answers: %v", err)
		}
		if held.Status != intakeHeldStatus || held.PendingID == "" {
			t.Fatalf("submit = %+v, want the work held durably", held)
		}
		if n := x.ownChildren(); n != 0 {
			t.Fatalf("%d children were spawned for work the account does not hold", n)
		}
		if n := len(heldRecords(t, f)); n != 1 {
			t.Fatalf("%d held entries, want the refused start queued", n)
		}

		// A release while the account still answers nothing re-holds the same
		// record and starts nothing.
		if n := f.releaseHeldIntake(context.Background()); n != 0 {
			t.Fatalf("a release without an account resumed %d entries", n)
		}
		if n := x.ownChildren(); n != 0 {
			t.Fatalf("%d children were spawned for a start the account refused", n)
		}
		recs := heldRecords(t, f)
		if len(recs) != 1 || recs[0].ID != held.PendingID {
			t.Fatalf("held journal = %+v, want the record the client holds (%q)", recs, held.PendingID)
		}

		// With the account answering, the release runs the work once.
		x.c.mu.Lock()
		x.c.newID = drainTestIDs()
		x.c.mu.Unlock()
		if n := f.releaseHeldIntake(context.Background()); n != 1 {
			t.Fatalf("the release resumed %d entries, want 1", n)
		}
		if n := x.ownChildren(); n != 1 {
			t.Fatalf("%d children after the release, want 1", n)
		}
		if n := len(heldRecords(t, f)); n != 0 {
			t.Fatalf("%d entries left held after the release", n)
		}
	})

	t.Run("a replay that fails keeps its record and a resumed one is never resumed twice", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		client := MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}
		if err := f.ws.PutClient(client); err != nil {
			t.Fatal(err)
		}
		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "retried", Prompt: "do it", RequestID: "req-retry-1"}
		key := intakeKey{Surface: intakeSurfaceSubmission, ID: "req-retry-1"}

		opID := x.start(t)
		held, err := f.Submit(context.Background(), req)
		if err != nil || held.Status != intakeHeldStatus {
			t.Fatalf("Submit while draining = %+v, %v", held, err)
		}

		// The dispatcher that was refused cannot resume the work yet: its client
		// is gone, so the replay fails for a reason that is not the drain. The
		// record stays, and the receipt the client holds still names it.
		if err := f.ws.DeleteClient("c1"); err != nil {
			t.Fatal(err)
		}
		x.withdraw(t, opID)

		recs := heldRecords(t, f)
		if len(recs) != 1 {
			t.Fatalf("a failed replay left %d records, want the one it could not resume", len(recs))
		}
		if recs[0].ID != held.PendingID || recs[0].Key != key.String() {
			t.Fatalf("held journal = %+v, want the record %q under %q", recs, held.PendingID, key)
		}
		if n := x.ownChildren(); n != 0 {
			t.Fatalf("%d children after a failed replay, want none", n)
		}

		// The client comes back: the next release resumes that record, once.
		if err := f.ws.PutClient(client); err != nil {
			t.Fatal(err)
		}
		if n := f.releaseHeldIntake(context.Background()); n != 1 {
			t.Fatalf("the retry resumed %d entries, want 1", n)
		}
		if n := x.ownChildren(); n != 1 {
			t.Fatalf("%d children after the retry, want 1", n)
		}
		if n := len(heldRecords(t, f)); n != 0 {
			t.Fatalf("%d entries left held after the retry", n)
		}
		// Never twice: the resumed entry is gone, and a later release has
		// nothing left to hand to a dispatcher.
		if n := f.releaseHeldIntake(context.Background()); n != 0 {
			t.Fatalf("a second release resumed %d entries, want none", n)
		}
		if n := x.ownChildren(); n != 1 {
			t.Fatalf("%d children after a second release, want 1", n)
		}
		agents := f.ws.Agents()
		if len(agents) != 1 || agents[0].Name != "retried" {
			t.Fatalf("agents = %+v, want the one released submission", agents)
		}
	})

	t.Run("a dispatch racing the drain is accounted for", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		root := t.TempDir()

		// Park the spawn between its admission and its registration, which is
		// the window the drain must not lose work in.
		at, release := x.holdCreation(root)
		spawned := make(chan error, 1)
		go func() {
			_, err := f.Spawn(context.Background(), root, SpawnOptions{Name: "raced"})
			spawned <- err
		}()
		<-at
		opID := x.start(t)

		// The in-flight spawn holds activation: it is not invisible work.
		sealOwners(t, x.c, drainOwnerInstance)
		if _, err := x.c.TryActivate(drainOwnerInstance, opID, "target-1"); !errors.Is(err, ErrDrainNotReady) {
			t.Fatalf("activation during a spawning owner = %v, want ErrDrainNotReady", err)
		}
		release()
		if err := <-spawned; err != nil {
			t.Fatalf("the raced spawn failed: %v", err)
		}
		if n := x.projectChildren(); n != 1 {
			t.Fatalf("%d children, want the one admitted spawn", n)
		}

		// Every admitted operation is accounted for at its owner once it has
		// arrived: no reservation is left behind by the race.
		f.InstallDrainGates(ctlContext(t))
		x.c.mu.Lock()
		outstanding := len(x.c.reservations)
		x.c.mu.Unlock()
		if outstanding != 0 {
			t.Fatalf("%d admission reservations are still outstanding after dispatch", outstanding)
		}
	})
}

// TestDrainSubmitDeliveryIsCovered pins finding 2: a submission's first turn is
// handed over under the admission that admitted it, so work the owner's gate
// refuses is kept durably rather than lost behind a "running" receipt.
//
// The defect this holds shut is the window between admitting a submission and
// its prompt reaching the owner. A drain that starts inside that window fences
// the child the spawn just created, and the child refuses the prompt with the
// typed daemon_draining: without this the agent stayed idle and the client held
// a receipt for work that was neither owned nor held.
func TestDrainSubmitDeliveryIsCovered(t *testing.T) {
	t.Run("a first turn the owner refuses is held, not lost", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
			t.Fatal(err)
		}
		// The child refuses the prompt the way a fenced owner does, for the agent
		// the spawn creates.
		inner := f.newRuntime
		f.newRuntime = func(a Agent) (*Child, error) {
			child, err := inner(a)
			if err == nil {
				if fa := x.fake(a.ID); fa != nil {
					fa.mu.Lock()
					fa.refusals = map[string]*childError{"session/prompt": {
						Code: -32000, Message: "the process is draining",
						Data: json.RawMessage(`{"code":"daemon_draining","retryable":true}`),
					}}
					fa.mu.Unlock()
				}
			}
			return child, err
		}

		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "racing", Prompt: "do it", RequestID: "req-racing-1"}
		res, err := f.Submit(context.Background(), req)
		if err != nil {
			t.Fatalf("Submit: %v", err)
		}
		if res.AgentID == "" {
			t.Fatalf("Submit started no agent: %+v", res)
		}

		// Either the turn was delivered exactly once, or it is durably held for
		// the agent that was started. Never an idle agent with a running receipt
		// and no record.
		fa := x.fake(res.AgentID)
		waitFor(t, 5*time.Second, "the refused first turn to be held", func() bool {
			held := heldRecords(t, f)
			return fakeCalls(fa, "session/prompt") > 0 || len(held) == 1
		})
		held := heldRecords(t, f)
		if len(held) != 1 {
			t.Fatalf("%d held entries, want the refused turn kept: %+v", len(held), held)
		}
		if held[0].AgentID != res.AgentID {
			t.Fatalf("held entry names agent %q, want the started %q", held[0].AgentID, res.AgentID)
		}

		// The release delivers the turn to that same agent, once, rather than
		// starting a second one for the same submission.
		fa.mu.Lock()
		fa.refusals = nil
		fa.mu.Unlock()
		if n := f.releaseHeldIntake(context.Background()); n != 1 {
			t.Fatalf("the release resumed %d entries, want 1", n)
		}
		if n := len(f.ws.Agents()); n != 1 {
			t.Fatalf("%d agents after the release, want the one the submission started", n)
		}
	})
}

// TestDrainHeldReplayIsExactlyOnce pins finding 3: a held entry is replayed under
// the key it was recorded with, so a replay starts one agent, a re-held replay
// adds no second record, and a journal nobody can read refuses rather than
// starting the work again.
func TestDrainHeldReplayIsExactlyOnce(t *testing.T) {
	t.Run("a replay after a crash between the spawn and its record starts one agent", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
			t.Fatal(err)
		}
		// This submission names no request id, so its gate key is minted at hold
		// time and must be the one the replay re-enters the gate under.
		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "no id", Prompt: "do it"}

		opID := x.start(t)
		if res, err := f.Submit(context.Background(), req); err != nil {
			t.Fatalf("Submit while draining: %v", err)
		} else if res.Status != intakeHeldStatus {
			t.Fatalf("submit = %+v, want a held entry", res)
		}
		held := heldRecords(t, f)
		if len(held) != 1 || held[0].Key == "" {
			t.Fatalf("held journal = %+v, want one entry carrying its key", held)
		}
		key, kerr := held[0].intakeKey()
		if kerr != nil {
			t.Fatalf("the held entry carries no usable key: %v", kerr)
		}

		// The withdrawal releases it: one agent, and the entry leaves the journal.
		x.withdraw(t, opID)
		if n := len(f.ws.Agents()); n != 1 {
			t.Fatalf("%d agents after the release, want 1", n)
		}

		// The release spawned that agent and then stopped before settling its
		// record. A fresh process finds the entry in the journal and no claim.
		store := f.intakeHolds()
		store.mu.Lock()
		delete(store.claimed, key.String())
		store.mu.Unlock()
		if _, err := store.put(held[0]); err != nil {
			t.Fatalf("restore the unsettled record: %v", err)
		}

		// The replay resolves to the agent the first attempt started, so the
		// daemon is not left with two agents for one submission.
		if n := f.releaseHeldIntake(context.Background()); n != 1 {
			t.Fatalf("the replay resumed %d entries, want 1", n)
		}
		if n := len(f.ws.Agents()); n != 1 {
			t.Fatalf("%d agents after the replay, want exactly the one it resolved to", n)
		}
		if n := len(heldRecords(t, f)); n != 0 {
			t.Fatalf("%d entries left held after the replay, want 0", n)
		}
	})

	t.Run("a replay the gate holds again adds no second record", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
			t.Fatal(err)
		}
		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "twice", Prompt: "do it"}
		x.start(t)
		if _, err := f.Submit(context.Background(), req); err != nil {
			t.Fatalf("Submit while draining: %v", err)
		}
		held := heldRecords(t, f)
		if len(held) != 1 {
			t.Fatalf("%d held entries, want 1", len(held))
		}
		key, kerr := held[0].intakeKey()
		if kerr != nil {
			t.Fatalf("the held entry carries no usable key: %v", kerr)
		}

		// The recorded key resolves to the record it was held as, not to a fresh
		// operation, so a replay that is held again re-saves the same one.
		res, err := f.submit(context.Background(), req, key)
		if err != nil {
			t.Fatalf("replay under the recorded key: %v", err)
		}
		if res.Status != intakeHeldStatus || res.PendingID != held[0].ID {
			t.Fatalf("replay = %+v, want the same held entry %q", res, held[0].ID)
		}
		if n := len(heldRecords(t, f)); n != 1 {
			t.Fatalf("%d held entries after the replay, want the same one", n)
		}
		if n := x.ownChildren() + x.projectChildren(); n != 0 {
			t.Fatalf("%d children were spawned by a held replay", n)
		}
	})

	t.Run("a journal nobody can read refuses rather than starting", func(t *testing.T) {
		x := newDrainIntakeFixture(t)
		f := x.f
		registerGitRepo(t, f, "r1")
		if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(f.stateDir, intakeHoldName)
		if err := os.MkdirAll(f.stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{ this is not a journal"), 0o600); err != nil {
			t.Fatal(err)
		}
		store := f.intakeHolds()
		store.mu.Lock()
		store.loaded, store.loadErr = false, nil
		store.mu.Unlock()

		req := SpawnRequest{Origin: OriginMCP, ClientID: "c1", RepoID: "r1",
			Title: "unreadable", Prompt: "do it", RequestID: "req-unreadable-1"}
		if res, err := f.Submit(context.Background(), req); err == nil {
			t.Fatalf("Submit answered %+v from a journal nobody could read", res)
		}
		// Nothing was started on that silence: a request the daemon cannot prove
		// is not already queued must not become a second copy of it.
		if n := x.ownChildren() + x.projectChildren(); n != 0 {
			t.Fatalf("%d children were spawned from an unreadable journal", n)
		}
		if n := len(f.Snapshot()); n != 0 {
			t.Fatalf("%d agents were created from an unreadable journal", n)
		}
	})
}

// fakeCalls counts how many frames of one method the fake transport saw.
func fakeCalls(fa *fakeAgent, method string) int {
	if fa == nil {
		return 0
	}
	fa.mu.Lock()
	defer fa.mu.Unlock()
	n := 0
	for _, frame := range fa.frames {
		if frame.method == method {
			n++
		}
	}
	return n
}
