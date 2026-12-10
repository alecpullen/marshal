package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acp/service"
	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/pubsub"
	"marshal/internal/tools/native"
	"marshal/internal/watch"
)

// drainWorkCommand is a command runner that runs until the test releases it, so
// a detached command can outlive the turn that launched it — the window the
// drain has to stay blocked across.
type drainWorkCommand struct {
	started  chan struct{}
	released chan struct{}
	once     sync.Once
}

func newDrainWorkCommand() *drainWorkCommand {
	return &drainWorkCommand{started: make(chan struct{}), released: make(chan struct{})}
}

func (r *drainWorkCommand) Run(ctx context.Context, req native.CommandRequest) (native.CommandResult, error) {
	r.once.Do(func() { close(r.started) })
	select {
	case <-r.released:
		return native.CommandResult{ExitCode: 0}, nil
	case <-ctx.Done():
		return native.CommandResult{}, ctx.Err()
	}
}

// workGateRoots are the independent roots a drain must refuse once its gate is
// installed, and the parameters each submission needs. A slash or pipeline run
// is session/sdd_start (the root a /plan, /sdd or /review slash command starts),
// and session/new is both a new conversation and a replacement.
func workGateRoots() []struct {
	name   string
	method string
	params map[string]any
} {
	return []struct {
		name   string
		method string
		params map[string]any
	}{
		{"prompt", acpwire.MethodPrompt, drainTestPrompt("sess_a")},
		{"slash or pipeline", acpwire.MethodSDDStart, map[string]any{"sessionId": "sess_a", "planPath": "docs/plans/p.md"}},
		{"swarm", acpwire.MethodSwarmStart, map[string]any{"sessionId": "sess_a", "goal": "ship it"}},
		{"agent run", acpwire.MethodAgentRun, map[string]any{"sessionId": "sess_a", "agent": "reviewer", "goal": "look"}},
		{"review", acpwire.MethodReview, map[string]any{"sessionId": "sess_a"}},
		{"session creation", "session/new", map[string]any{"cwd": "/tmp"}},
		{"session replacement", "session/new", map[string]any{"replaces": "sess_a", "name": "next"}},
		// A slash command is a root too: its handler runs effectful work, so it
		// is fenced by name after the browser handlers install it.
		{"command", acpwire.MethodCommand, map[string]any{"sessionId": "sess_a", "name": "status"}},
	}
}

// TestDrainWorkContinuations pins the work-ownership half of the drain (durable
// restart, plan 2 task 2): every root operation a process admits keeps its
// admission across the continuations it starts, so a drain stays blocked until
// the last of them crosses a safe boundary — including a detached command that
// outlives the turn that launched it. Work submitted on a closed gate is
// refused with the typed retryable code, and no caller-supplied session or
// parent field can mint membership.
func TestDrainWorkContinuations(t *testing.T) {
	h := drainTestHost(t, false)
	control := drainTestConn(t, h, false)
	viewer := drainTestConn(t, h, true)
	drainTestInitialize(t, control)
	drainTestInitialize(t, viewer)

	// The conversation the admitted work belongs to. Its command service is the
	// production one: every command is admitted through the conversation's end
	// gate, which is what a continuation registers itself with.
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{SessionID: "sess_a"})
	command := newDrainWorkCommand()
	jobs := native.NewJobManager(context.Background(), command, t.TempDir(), 8, time.Hour, 1<<20)
	jobs.SetWorkAdmission(state.WorkAdmission())
	t.Cleanup(func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = jobs.Shutdown(shutdownCtx)
	})

	// A prompt admitted BEFORE the fence, on a connection of its own, is the root
	// the drain has to let finish.
	root, err := h.drain.admit("a turn", "sess_a")
	if err != nil {
		t.Fatalf("admit a turn before the fence: %v", err)
	}
	// The turn's registration adopts the admission, exactly as the runtime's
	// BeginWork does with the reservation the transport carried on the context.
	workCtx := session.WithWorkReservation(context.Background(), root)
	if err := state.BeginRootWorkCancelable(session.WorkReservationFromContext(workCtx), nil); err != nil {
		t.Fatalf("register the admitted turn: %v", err)
	}
	// A subagent and a detached command are the turn's continuations: they are
	// registered while the turn holds its admission, and each holds one of its
	// own, so finishing the turn does not release them.
	childID, err := state.EnterSubagentWork()
	if err != nil {
		t.Fatalf("register a subagent: %v", err)
	}
	detached, err := jobs.Launch(context.Background(), native.LaunchSpec{
		Command:  "sleep 60",
		Dir:      t.TempDir(),
		Detached: true,
		Runner:   command,
		Origin:   native.CommandOrigin{ConversationID: "sess_a"},
	})
	if err != nil {
		t.Fatalf("launch a detached command: %v", err)
	}
	admitted := state.WorkMembership()
	if len(admitted.Items) != 3 {
		t.Fatalf("work membership = %+v, want the turn, its subagent and its command", admitted.Items)
	}

	// The fence goes in. Everything admitted above is in the drain's membership;
	// nothing submitted after it is admitted at all.
	drainID := "drain-work"
	if installed := callDrainInstall(t, control, drainID); len(installed.Members) < 3 {
		t.Fatalf("drain_install reported %+v, want the three admitted operations", installed)
	}
	for _, root := range workGateRoots() {
		if err := viewer.Call(context.Background(), root.method, root.params, nil); !drainRefusal(err) {
			t.Fatalf("a %s submitted on a closed gate = %v, want the typed daemon_draining refusal", root.name, err)
		}
	}

	// A viewer cannot mint membership by naming a session or a parent: the
	// identity is the owner's, so a forged field changes nothing.
	forged := drainTestPrompt("sess_a")
	forged["parentId"] = "work-parent-1"
	forged["reservation"] = drainID
	if err := viewer.Call(context.Background(), acpwire.MethodPrompt, forged, nil); !drainRefusal(err) {
		t.Fatalf("a prompt with forged session/parent fields = %v, want the typed refusal", err)
	}

	// Answers and steering are operations on existing work, so they stay
	// available: the drain must let an admitted turn be answered and steered.
	for _, request := range []struct {
		name   string
		method string
		params map[string]any
	}{
		{"a permission response", acpwire.MethodAnswerApproval, map[string]any{"sessionId": "sess_a", "requestId": "r1", "decision": "allow"}},
		{"steering", acpwire.MethodSteer, map[string]any{"sessionId": "sess_a", "text": "also fix the lint"}},
	} {
		if err := viewer.Call(context.Background(), request.method, request.params, nil); drainRefusal(err) {
			t.Fatalf("%s during the drain = %v, want it still available", request.name, err)
		}
	}

	// The turn finishes while the command runs: PAUSE here. The turn's own
	// admission is released, but the process must stay blocked on the command the
	// turn left running until its exit is recorded.
	state.EndWork()
	paused := callDrainState(t, control)
	if paused.Empty || paused.Gate != acpwire.DrainGateDraining {
		t.Fatalf("drain_state after the turn finished = %+v, want the drain still blocked", paused)
	}
	if !drainStateNames(paused, "a command in sess_a") {
		t.Fatalf("drain_state blockers after the turn finished = %v, want the detached command", paused.Blockers)
	}
	if drainStateNames(paused, "a turn in sess_a") {
		t.Fatalf("drain_state blockers = %v, want the finished turn released", paused.Blockers)
	}

	// The subagent's exit releases its own admission and nothing else.
	state.ExitSubagentWork(childID)
	if blocked := callDrainState(t, control); !drainStateNames(blocked, "a command in sess_a") {
		t.Fatalf("drain_state after the subagent exited = %v, want the command still blocking", blocked.Blockers)
	}

	// Only now does the command exit. The lease is released after the completion
	// has been reported, so the drain's final acknowledgement follows the exit
	// being recorded.
	close(command.released)
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	if _, err := jobs.Wait(waitCtx, detached.ID); err != nil {
		t.Fatalf("wait for the detached command: %v", err)
	}
	final := waitForDrainEmpty(t, h, control)
	if final.DrainID != drainID {
		t.Fatalf("drain_state DrainID = %q after the last continuation finished, want %q still installed", final.DrainID, drainID)
	}

	// The gate stays closed: a submission after the final acknowledgement is
	// still refused until the drain is withdrawn.
	if err := viewer.Call(context.Background(), acpwire.MethodPrompt, drainTestPrompt("sess_a"), nil); !drainRefusal(err) {
		t.Fatalf("a prompt after the final acknowledgement = %v, want the typed refusal", err)
	}
	thawed := callDrainThaw(t, control, drainID)
	if !thawed.Thawed || thawed.State.Gate != acpwire.DrainGateOpen {
		t.Fatalf("daemon/drain_thaw answered %+v, want the gate open", thawed)
	}
}

// drainStateNames reports whether the drain's blockers name want.
func drainStateNames(state acpwire.DrainState, want string) bool {
	for _, blocker := range state.Blockers {
		if strings.Contains(blocker, want) {
			return true
		}
	}
	return false
}

// waitForDrainEmpty polls the gate until it reports its final-empty
// acknowledgement, or fails the test. The acknowledgement is the process's own
// statement that every admitted operation crossed a safe boundary, so it can
// only appear once the last continuation's exit is recorded.
func waitForDrainEmpty(t *testing.T, h *agentHost, control *rpc.Conn) acpwire.DrainState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state := callDrainState(t, control)
		if state.Empty {
			return state
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("the drain never reported its final-empty acknowledgement: %+v", h.drain.state())
	return acpwire.DrainState{}
}

// TestDrainRefusalKeepsTheDraft is the pipe-client regression for the normal
// submit path: a submission on a closed gate is answered with the typed,
// retryable daemon_draining error, so the client keeps the user's text instead of
// losing it to an opaque failure — and after the drain is withdrawn the same text
// submits unchanged.
func TestDrainRefusalKeepsTheDraft(t *testing.T) {
	h := drainTestHost(t, false)
	control := drainTestConn(t, h, false)
	client := drainTestConn(t, h, true)
	drainTestInitialize(t, control)
	drainTestInitialize(t, client)

	const draft = "fix the failing build"
	prompt := map[string]any{
		"sessionId": "sess_a",
		"prompt":    []map[string]any{{"type": "text", "text": draft}},
	}

	callDrainInstall(t, control, "drain-draft")
	err := client.Call(context.Background(), acpwire.MethodPrompt, prompt, nil)
	var wired *acpwire.Error
	if !errors.As(err, &wired) || wired.Code != acpwire.CodeDraining {
		t.Fatalf("a submission on a closed gate = %v, want the typed daemon_draining error", err)
	}
	var refusal acpwire.DrainRefusal
	if err := json.Unmarshal(wired.Data, &refusal); err != nil {
		t.Fatalf("decode the refusal's data: %v", err)
	}
	if !refusal.Retryable {
		t.Fatalf("the refusal = %+v, want it marked retryable so the client keeps the draft", refusal)
	}
	if refusal.DrainID != "drain-draft" {
		t.Fatalf("the refusal names drain %q, want %q", refusal.DrainID, "drain-draft")
	}

	callDrainThaw(t, control, "drain-draft")
	if err := client.Call(context.Background(), acpwire.MethodPrompt, prompt, nil); drainRefusal(err) {
		t.Fatalf("the same draft resubmitted after the thaw = %v, want ordinary admission", err)
	}
}

// watchDrainRunner records the goals the fixture's session runs and holds each
// one until the test releases it, so a delivery's run can be read while it is
// still in flight.
type watchDrainRunner struct {
	mu    sync.Mutex
	goals []string
	hold  chan struct{}
	once  sync.Once
}

func newWatchDrainRunner() *watchDrainRunner {
	return &watchDrainRunner{hold: make(chan struct{})}
}

func (r *watchDrainRunner) Run(ctx context.Context, goal string) error {
	r.mu.Lock()
	r.goals = append(r.goals, goal)
	r.mu.Unlock()
	select {
	case <-r.hold:
	case <-ctx.Done():
	}
	return nil
}

// runs is how many runs the fixture's session started.
func (r *watchDrainRunner) runs() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.goals)
}

// release lets every run the fixture holds finish.
func (r *watchDrainRunner) release() { r.once.Do(func() { close(r.hold) }) }

// watchDrainSession is the session every watch-delivery case serves.
const watchDrainSession = "sess_a"

// watchDrainFixture is one process's watch ownership: the host's own drain gate,
// a real watch manager whose events reach the host's forwarder, and the
// session's service, so a delivery is a real session/prompt on the session it
// belongs to.
type watchDrainFixture struct {
	h       *agentHost
	control *rpc.Conn
	viewer  *rpc.Conn
	state   *session.State
	rt      *app.Runtime
	sess    *service.Session
	wm      *watch.Manager
	broker  *pubsub.Broker[watch.Event]
	runner  *watchDrainRunner
}

// newWatchDrainFixture builds the fixture and adopts its session on the host, so
// the host's handlers resolve it exactly as they resolve a session the daemon
// started.
func newWatchDrainFixture(t *testing.T) *watchDrainFixture {
	t.Helper()
	h := drainTestHost(t, false)
	control := drainTestConn(t, h, false)
	viewer := drainTestConn(t, h, true)
	drainTestInitialize(t, control)
	drainTestInitialize(t, viewer)

	broker := pubsub.NewBroker[watch.Event]()
	hook := &app.WatchResumeHook{}
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0),
		session.Persistence{SessionID: watchDrainSession})
	runner := newWatchDrainRunner()
	wm := watch.NewManager(context.Background(), watch.Deps{
		DirFn:     func() string { return t.TempDir() },
		RunSample: func(context.Context, string, string) (string, int, error) { return "", 0, nil },
		// Every job these watches look up is already terminal, so a job watch
		// fires as it is registered — the one-shot case is deterministic.
		JobLookup: func(id string) (native.JobInfo, bool) {
			return native.JobInfo{ID: id, Status: native.StatusCompleted}, true
		},
		OnEvent: func(ev watch.Event) { broker.Publish("watch", ev) },
		OnFire: func(r watch.Report) {
			if r.Resume {
				hook.Invoke(r)
			}
		},
	})
	rt := &app.Runtime{
		SessionID:    watchDrainSession,
		State:        state,
		WatchBroker:  broker,
		WatchManager: wm,
		WatchResume:  hook,
	}
	svcHost, sess := service.New(service.Deps{
		State:   state,
		Watches: broker,
		Runner:  func() service.Runner { return runner },
	})
	if err := h.manager.adopt(rt, svcHost, sess); err != nil {
		t.Fatalf("adopt the fixture's session: %v", err)
	}
	t.Cleanup(func() {
		runner.release()
		sess.Release()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = wm.Close(ctx)
		broker.Close()
	})
	return &watchDrainFixture{
		h: h, control: control, viewer: viewer, state: state, rt: rt, sess: sess,
		wm: wm, broker: broker, runner: runner,
	}
}

// startWatch arms one watch through the session/watch_start handler and returns
// the ID the manager assigned it.
func (f *watchDrainFixture) startWatch(t *testing.T, spec map[string]any) string {
	t.Helper()
	var res struct {
		ID string `json:"id"`
	}
	params := map[string]any{"sessionId": watchDrainSession, "spec": spec}
	if err := f.viewer.Call(context.Background(), "session/watch_start", params, &res); err != nil {
		t.Fatalf("session/watch_start: %v", err)
	}
	return res.ID
}

// stopWatch stops one watch through the ordinary stop control.
func (f *watchDrainFixture) stopWatch(t *testing.T, id string) {
	t.Helper()
	params := map[string]any{"sessionId": watchDrainSession, "id": id}
	if err := f.viewer.Call(context.Background(), "session/watch_stop", params, nil); err != nil {
		t.Fatalf("session/watch_stop: %v", err)
	}
}

// deliver submits the viewer's resume prompt for one watch: the attached watch
// consumer's delivery.
func (f *watchDrainFixture) deliver(name string) error {
	return f.viewer.Call(context.Background(), acpwire.MethodPrompt, map[string]any{
		"sessionId":   watchDrainSession,
		"prompt":      []map[string]any{},
		"watchResume": map[string]any{"name": name},
	}, nil)
}

// waitWatchBlocker polls the gate until its blockers name want.
func (f *watchDrainFixture) waitWatchBlocker(t *testing.T, want string) acpwire.DrainState {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		state := callDrainState(t, f.control)
		if drainStateNames(state, want) {
			return state
		}
		if time.Now().After(deadline) {
			t.Fatalf("drain_state never named %q: blockers %v", want, state.Blockers)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitWatchRuns polls until the fixture's session has started want runs.
func (f *watchDrainFixture) waitWatchRuns(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for f.runner.runs() < want {
		if time.Now().After(deadline) {
			t.Fatalf("the delivery started %d runs, want %d", f.runner.runs(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestDrainWatchDelivery pins the watch half of the drain (durable restart, plan
// 2 task 3): an armed watch and the wake it issues are both members of the
// process's membership, so a drain waits for a pre-existing watch and for the run
// its wake starts — and each delivery runs exactly once.
func TestDrainWatchDelivery(t *testing.T) {
	t.Run("a one-shot watch's wake delivers one run", func(t *testing.T) {
		f := newWatchDrainFixture(t)
		// The watch fires as it is registered, so its wake is pending before the
		// fence goes in.
		f.startWatch(t, map[string]any{
			"name": "ci", "kind": "job", "jobId": "job-1", "mode": "once", "resume": true,
		})
		if got := f.waitWatchBlocker(t, "a watch wake in sess_a"); got.Empty {
			t.Fatalf("drain_state = %+v, want the wake to block while it is undelivered", got)
		}

		drainID := "drain-watch"
		callDrainInstall(t, f.control, drainID)

		// A new independent watch is refused on the closed gate — for the session
		// this process serves, and for a session it does not know, because the
		// fence decides before the session lookup runs.
		for _, sessionID := range []string{watchDrainSession, "sess_never_created"} {
			err := f.viewer.Call(context.Background(), "session/watch_start", map[string]any{
				"sessionId": sessionID,
				"spec":      map[string]any{"name": "new", "kind": "job", "jobId": "job-2", "resume": true},
			}, nil)
			if !drainRefusal(err) {
				t.Fatalf("a watch started on the closed gate for %q = %v, want the typed refusal", sessionID, err)
			}
		}
		// Reads and the ordinary stop control stay available.
		if err := f.viewer.Call(context.Background(), "session/watch_list",
			map[string]any{"sessionId": watchDrainSession}, nil); drainRefusal(err) {
			t.Fatalf("session/watch_list during the drain = %v, want it still available", err)
		}

		// The viewer delivers the wake. The run it starts holds the wake's own
		// admission, so the drain stays blocked until the run ends.
		delivered := make(chan error, 1)
		go func() { delivered <- f.deliver("ci") }()
		f.waitWatchRuns(t, 1)
		if blocked := callDrainState(t, f.control); blocked.Empty {
			t.Fatalf("drain_state = %+v, want the delivering run to block it", blocked)
		}

		f.runner.release()
		if err := <-delivered; err != nil {
			t.Fatalf("the delivery = %v, want it to run the wake", err)
		}
		final := waitForDrainEmpty(t, f.h, f.control)
		if final.DrainID != drainID {
			t.Fatalf("drain_state DrainID = %q, want %q still installed", final.DrainID, drainID)
		}
		if got := f.runner.runs(); got != 1 {
			t.Fatalf("the delivery ran %d turns, want exactly one", got)
		}
	})

	t.Run("a repeat watch blocks until it is explicitly stopped", func(t *testing.T) {
		f := newWatchDrainFixture(t)
		id := f.startWatch(t, map[string]any{
			"name": "build", "kind": "command", "command": "true",
			"condition": "exit_code 0", "mode": "repeat", "resume": true,
			"intervalMs": 2000,
		})
		callDrainInstall(t, f.control, "drain-repeat")
		// The armed watch is a blocker before it ever fires.
		f.waitWatchBlocker(t, "a watch in sess_a")
		f.waitWatchBlocker(t, "a watch wake in sess_a")

		delivered := make(chan error, 1)
		go func() { delivered <- f.deliver("build") }()
		f.waitWatchRuns(t, 1)
		f.runner.release()
		if err := <-delivered; err != nil {
			t.Fatalf("the delivery = %v, want it to run the wake", err)
		}

		// The run settled, but the repeat watch still holds the process open.
		state := callDrainState(t, f.control)
		if state.Empty || !drainStateNames(state, "a watch in sess_a") {
			t.Fatalf("drain_state = %+v, want the repeat watch still blocking", state)
		}
		f.stopWatch(t, id)
		waitForDrainEmpty(t, f.h, f.control)
		if got := f.runner.runs(); got != 1 {
			t.Fatalf("the repeat watch ran %d turns, want exactly one delivery", got)
		}
	})

	t.Run("a taken wake that is never submitted stays visible", func(t *testing.T) {
		f := newWatchDrainFixture(t)
		f.startWatch(t, map[string]any{
			"name": "ci", "kind": "job", "jobId": "job-1", "mode": "once", "resume": true,
		})
		callDrainInstall(t, f.control, "drain-orphan")
		f.waitWatchBlocker(t, "a watch wake in sess_a")

		// The viewer takes the wake and disconnects before submitting it.
		f.state.SetWatchResume("ci", false)
		var take acpwire.WatchResumeTakeResult
		if err := f.viewer.Call(context.Background(), acpwire.MethodWatchResumeTake,
			map[string]any{"sessionId": watchDrainSession}, &take); err != nil {
			t.Fatalf("session/watch_resume_take: %v", err)
		}
		if !take.OK {
			t.Fatal("watch_resume_take answered without the wake the service armed")
		}
		_ = f.viewer.Close()

		// Nothing was delivered, so the wake is still the owner's and still
		// visible: it stays an unresolved blocker rather than an empty gate.
		state := callDrainState(t, f.control)
		if state.Empty || !drainStateNames(state, "a watch wake in sess_a") {
			t.Fatalf("drain_state after the take = %+v, want the unresolved wake still visible", state)
		}
		if got := f.runner.runs(); got != 0 {
			t.Fatalf("the take alone started %d runs, want none", got)
		}

		// A reconnecting viewer claims the same wake and delivers it.
		f.viewer = drainTestConn(t, f.h, true)
		drainTestInitialize(t, f.viewer)
		delivered := make(chan error, 1)
		go func() { delivered <- f.deliver("ci") }()
		f.waitWatchRuns(t, 1)
		f.runner.release()
		if err := <-delivered; err != nil {
			t.Fatalf("the reconnected viewer's delivery = %v, want it to run the wake", err)
		}
		waitForDrainEmpty(t, f.h, f.control)
		if got := f.runner.runs(); got != 1 {
			t.Fatalf("the reconciled delivery ran %d turns, want exactly one", got)
		}
	})

	t.Run("attached and detached handlers deliver once", func(t *testing.T) {
		f := newWatchDrainFixture(t)
		id := f.startWatch(t, map[string]any{
			"name": "ci", "kind": "job", "jobId": "job-1", "mode": "once", "resume": true,
		})
		callDrainInstall(t, f.control, "drain-race")
		f.waitWatchBlocker(t, "a watch wake in sess_a")

		// Both delivery paths are live: the session's own detached binding, and
		// the attached viewer's resume prompt.
		bindDetachedResume(f.rt, f.sess, watchDrainSession, f.h.viewers, f.h.drain)
		delivered := make(chan error, 1)
		go func() { delivered <- f.deliver("ci") }()
		f.rt.WatchResume.Invoke(watch.Report{
			WatchID: id, Name: "ci", Mode: watch.ModeOnce, Resume: true,
		})

		f.waitWatchRuns(t, 1)
		f.runner.release()
		var deliverErr error
		select {
		case deliverErr = <-delivered:
		case <-time.After(5 * time.Second):
			t.Fatal("the attached delivery did not return")
		}
		// The loser is refused exactly as any other submission on a closed gate:
		// the wake is consumed by whichever handler claimed it first.
		if deliverErr != nil && !drainRefusal(deliverErr) {
			t.Fatalf("the attached delivery = %v, want it to run the wake or be refused", deliverErr)
		}
		waitForDrainEmpty(t, f.h, f.control)
		if got := f.runner.runs(); got != 1 {
			t.Fatalf("the two handlers ran %d turns, want exactly one delivery", got)
		}
	})
}

// rpcConn is an alias so the test's helper interface stays readable.
type rpcConn = struct{}

var _ = fmt.Sprintf
