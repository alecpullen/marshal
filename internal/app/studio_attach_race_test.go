package app

// This file is Studio attach 4: the cold-start race, end to end.
//
// The production failure it guards, in one sentence: a session whose enrollment
// lost a cold-start race ran for hours with no mcp.marshal-studio.* tools while
// the daemon answered enrollment normally for every session built after it.
//
// Studio attach 1 and Studio attach 2 test their pieces — the registry's
// concurrency and the worker's retry schedule. This file tests the composition:
// a real Runtime from the composition root, a real mcp.Manager, the runtime's
// own registry, and a daemon socket that refuses the first attempts. Assertions
// go through the Runtime, never into runStudioAttach: a fixture that had to
// reach into the worker would not be testing the thing that was broken.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/daemon"
	"marshal/internal/tools/mcp"
	"marshal/internal/tools/registry"
	"marshal/internal/trust"
)

// studioAttachFixtureProject and studioAttachFixtureGeneration are the project
// and generation the shared fixture daemon answers enrollment with
// (studioAttachFixture.enroll). A late attach must leave the session agreeing
// with exactly these.
const (
	studioAttachFixtureProject    = "proj-attach"
	studioAttachFixtureGeneration = "4242:1700000000000"
)

// studioAttachDeadline bounds every wait here. A regression fails the test
// rather than hanging it.
const studioAttachDeadline = 5 * time.Second

// TestStudioAttachRaceColdStartRecovers is the case this work exists for: the
// session is built while the daemon is not yet answering, and it ends the race
// holding the daemon's own tools with no restart.
func TestStudioAttachRaceColdStartRecovers(t *testing.T) {
	// The worker's retries run back to back, so the whole schedule costs
	// nothing; the enrollment bound stays generous enough for the parked
	// attempt below to be released well inside it.
	setStudioAttachSchedule(t, []time.Duration{0, 0, 0}, 2*time.Second)

	f := newStudioAttachFixture(t, studioFixtureConnected)
	// Close the build's one connection unanswered: a daemon whose socket exists
	// but is not serving yet, which is the race. The worker's retry then reaches
	// the daemon and is parked there, so what the session reports before the
	// daemon answers is observable instead of a matter of scheduling.
	arrived, release := f.holdEnrollments()
	f.serve(1)

	rt := studioAttachRaceRuntime(t, f.home)

	// 1. The pre-fix state, captured so the test cannot pass while proving
	// nothing: the build lost the race, so the session holds no built-in tool
	// and its status says why.
	assertNoStudioTools(t, rt, "immediately after the build")
	if got := studioAttachReportedStatus(rt).State; got != daemon.MarshalStateUnavailable {
		t.Fatalf("status immediately after the build = %q, want %q", got, daemon.MarshalStateUnavailable)
	}

	// The retry is now in flight and parked at the daemon. The session still
	// holds no tool while that attempt is unresolved.
	select {
	case <-arrived:
	case <-time.After(studioAttachDeadline):
		t.Fatal("the background attach never reached the daemon")
	}
	assertNoStudioTools(t, rt, "with the retry parked at the daemon")
	if got := studioAttachReportedStatus(rt).State; got != daemon.MarshalStateUnavailable {
		t.Fatalf("status while the retry is parked = %q, want %q", got, daemon.MarshalStateUnavailable)
	}

	// The daemon starts answering.
	release()

	// 2. The tool appears in the runtime's own registry, not a fake: this is the
	// name the fixture advertises, so the assertion proves discovery ran.
	toolName := "mcp." + mcp.MarshalStudioServerName + "." + studioAttachTool
	studioAttachWithin(t, "the built-in Studio tool "+toolName, func() bool {
		_, ok := rt.ToolRegistry.Lookup(toolName)
		return ok
	})

	// 3. The status the runtime reports tracks the late answer, and the
	// association the session's receipts bind to is the daemon's.
	if got := studioAttachReportedStatus(rt).State; got != daemon.MarshalStateConnected {
		t.Fatalf("status after the late attach = %q, want %q", got, daemon.MarshalStateConnected)
	}
	assoc := rt.State.MarshalSession()
	if assoc.ProjectID != studioAttachFixtureProject {
		t.Fatalf("recorded association project = %q, want %q", assoc.ProjectID, studioAttachFixtureProject)
	}
	if assoc.Generation != studioAttachFixtureGeneration {
		t.Fatalf("recorded association generation = %q, want %q", assoc.Generation, studioAttachFixtureGeneration)
	}
	if got := f.attachCount(); got != 1 {
		t.Fatalf("handshakes = %d, want exactly 1", got)
	}

	// 4. This session recovered, so nobody is warned about it.
	if notice, ok := rt.State.Notice(); ok {
		t.Fatalf("a recovered session posted a notice: %+v", notice)
	}
}

// TestStudioAttachRaceExhaustedNotices is design D4's first half: a daemon is
// installed here (its socket exists) and never answers, so the exhausted
// retries are reported once — and the notice names no credential, no path and
// no project.
func TestStudioAttachRaceExhaustedNotices(t *testing.T) {
	setStudioAttachSchedule(t, []time.Duration{0, 0, 0}, 250*time.Millisecond)

	f := newStudioAttachFixture(t, studioFixtureConnected)
	// Every connection is refused: the socket exists, and nothing answers on it.
	f.serve(1 << 20)

	rt := studioAttachRaceRuntime(t, f.home)
	studioAttachWaitForWorker(t, rt)

	// The registry never learned a built-in tool, so a model in this session has
	// none to call.
	assertNoStudioTools(t, rt, "after the retries were exhausted")

	// Exactly one notice, and it is the warn a person can act on.
	notice, ok := rt.State.Notice()
	if !ok {
		t.Fatal("exhausted retries against an installed daemon posted no notice")
	}
	if notice.Source != "mcp" || notice.Severity != session.SeverityWarn || notice.Category != session.NoticeConfig {
		t.Fatalf("notice = %+v, want a config warning from mcp", notice)
	}
	if !strings.Contains(notice.Message, daemon.MarshalStateUnavailable) {
		t.Fatalf("notice message %q does not name the state it reached", notice.Message)
	}
	// The credential the daemon would have minted is named by its fixture
	// prefix; none of these belong in a banner.
	for _, secret := range []string{
		"studio-credential", // the fixture's token prefix
		f.home,
		f.socket,
		studioAttachFixtureProject,
		rt.SessionID,
		"token",
	} {
		if secret != "" && strings.Contains(notice.Message, secret) {
			t.Fatalf("notice message %q carries %q", notice.Message, secret)
		}
	}

	// Quiesce returns, and the runtime holds no worker afterwards.
	quiesced := make(chan error, 1)
	go func() { quiesced <- rt.Quiesce(context.Background()) }()
	select {
	case err := <-quiesced:
		if err != nil {
			t.Fatalf("Quiesce: %v", err)
		}
	case <-time.After(studioAttachDeadline):
		t.Fatal("Quiesce did not return")
	}
	rt.mu.Lock()
	cancel, join := rt.studioAttachCancel, rt.studioAttachJoin
	rt.mu.Unlock()
	if cancel != nil || join != nil {
		t.Fatal("a quiesced runtime still holds a Studio attach worker")
	}
}

// TestStudioAttachRaceNoSocketStaysSilent is design D4's other half, and the
// reason the pair exists: a machine that runs no daemon is the ordinary
// embedded session, and a warning about a Studio it never asked for would be
// noise on every plain session.
func TestStudioAttachRaceNoSocketStaysSilent(t *testing.T) {
	setStudioAttachSchedule(t, []time.Duration{0, 0, 0}, 250*time.Millisecond)

	home := t.TempDir() // no daemon directory, and so no socket
	if _, err := os.Stat(daemon.PathsFor(home).Socket); err == nil {
		t.Fatal("the temporary home has a daemon socket; the assertion would be vacuous")
	}

	rt := studioAttachRaceRuntime(t, home)
	studioAttachWaitForWorker(t, rt)

	assertNoStudioTools(t, rt, "after the retries were exhausted with no daemon installed")
	if notice, ok := rt.State.Notice(); ok {
		t.Fatalf("a session with no daemon socket posted a notice: %+v", notice)
	}
}

// studioAttachRaceRuntime builds a runtime the way every host builds one: the
// same composition root an embedded session, a daemon child and the CLI use,
// with the fixture's home so daemon.PathsFor(homeDir).Socket is the fixture, and
// a project directory of its own.
func studioAttachRaceRuntime(t *testing.T, home string) *Runtime {
	t.Helper()
	resolver, _ := memoryAuthResolver(t)
	rt, err := StartRuntime(context.Background(),
		WithWorkingDir(t.TempDir()),
		WithHomeDir(home),
		WithAuthResolver(resolver),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
		WithConfigLoader(func(config.LoadOptions) (config.Config, error) {
			// A configured provider and no MCP servers: the manager this
			// session's late attach goes through exists only because the
			// enrollment outcome is retryable (design D5).
			return nativeToolAgentConfig("race-provider"), nil
		}),
	)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	t.Cleanup(func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = rt.Close(closeCtx)
	})
	return rt
}

// studioAttachReportedStatus is the status the runtime reports, read under the
// same lock the worker records it with: a surface reads a status that may be
// updated beside it.
func studioAttachReportedStatus(rt *Runtime) daemon.MarshalStatus {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.MarshalStatus
}

// studioAttachToolNames lists the built-in Studio tools a registry holds, so a
// failure names them.
func studioAttachToolNames(reg *registry.Registry) string {
	if reg == nil {
		return ""
	}
	prefix := "mcp." + mcp.MarshalStudioServerName + "."
	var names []string
	for _, tool := range reg.List() {
		if strings.HasPrefix(tool.Name, prefix) {
			names = append(names, tool.Name)
		}
	}
	return strings.Join(names, ", ")
}

// assertNoStudioTools fails when the runtime's registry holds a built-in Studio
// tool at a point where the session must not have one yet, or at all.
func assertNoStudioTools(t *testing.T, rt *Runtime, when string) {
	t.Helper()
	if names := studioAttachToolNames(rt.ToolRegistry); names != "" {
		t.Fatalf("%s: the registry holds %s, want no built-in Studio tool", when, names)
	}
}

// studioAttachWaitForWorker blocks until the session's background attach worker
// has finished its schedule, so what the session ended with is observable
// rather than a race against the worker.
func studioAttachWaitForWorker(t *testing.T, rt *Runtime) {
	t.Helper()
	rt.mu.Lock()
	join := rt.studioAttachJoin
	rt.mu.Unlock()
	if join == nil {
		t.Fatal("the refused build attempt armed no background attach worker")
	}
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		join()
	}()
	select {
	case <-joined:
	case <-time.After(studioAttachDeadline):
		t.Fatal("the background attach worker never finished its schedule")
	}
}

// studioAttachWithin polls cond until it holds, failing after the deadline.
func studioAttachWithin(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(studioAttachDeadline)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", studioAttachDeadline, what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}
