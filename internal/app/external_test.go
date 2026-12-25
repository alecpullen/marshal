package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/credentials"
	"marshal/internal/db"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
	"marshal/internal/trust"
)

// These tests start a runtime whose session runs on a scripted external agent:
// one over a pipe, never a program, so nothing here starts a process. The
// config is written where a user writes it (the user config) rather than
// injected through a loader, because the trust question — which decides whether
// the agent may run at all — is answered by the same load.
const externalAgentsTOML = `
[external_agents.scripted]
label = "Scripted Agent"
command = "scripted-agent"
`

// externalSecretsTOML is the same agent with one variable kept in the key
// store: names only, never a value.
const externalSecretsTOML = `
[external_agents.scripted]
label = "Scripted Agent"
command = "scripted-agent"
secrets = ["GEMINI_API_KEY"]
`

// secretValue is one agent's key, long enough for redact.RegisterSecret to
// keep it (it ignores values shorter than eight bytes).
const secretValue = "gemini-secret-value-42"

// mockProviderTOML is the provider a reload or a new session needs: an external
// session needs none, but the runtime's runner is rebuilt by both.
const mockProviderTOML = `
[privacy]
remote_providers_allowed = true

[profile]
default = "mock_profile"

[providers.mock]
type = "openai_compatible"
base_url = "http://127.0.0.1:11434/v1"
api_key = "mock-key"

[models.presets."mock/mock-model"]
local_only = true

[agent_profiles.mock_profile]
implementer = "mock/mock-model"
planner = "mock/mock-model"
repo_scout = "mock/mock-model"
tester = "mock/mock-model"
reviewer = "mock/mock-model"
`

// externalHome writes the user config the runtime loads: the scripted agent,
// and — when withProvider is set — a local provider the rebuild paths need.
func externalHome(t *testing.T, withProvider bool) string {
	t.Helper()
	body := externalAgentsTOML
	if withProvider {
		body = mockProviderTOML + externalAgentsTOML
	}
	return externalHomeWith(t, body)
}

// externalHomeWith writes an arbitrary user config and answers its home.
func externalHomeWith(t *testing.T, body string) string {
	t.Helper()
	home := t.TempDir()
	path := config.UserConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write user config: %v", err)
	}
	return home
}

// trustedProject marks work as a project with a config the user trusts. The
// config exists so the trust answer applies at all: a project with no config
// needs no decision.
func trustedProject(t *testing.T, work string) Option {
	t.Helper()
	dir := filepath.Join(work, ".marshal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create .marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[project]\nname = \"external-test\"\n"), 0o644); err != nil {
		t.Fatalf("write project config: %v", err)
	}
	return WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent})
}

// untrustedProject answers the trust question no, for a project the user has
// not allowed.
func untrustedProject() Option {
	return WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionDontTrust})
}

// recordedDial is the scripted agent behind a record of what was dialled and
// the transports it handed back, so a test can see the command a turn ran with
// and the point the agent's process was closed.
type recordedDial struct {
	agent *extagenttest.Agent

	mu         sync.Mutex
	specs      []extagent.Spec
	transports []*trackedTransport
}

func newRecordedDial(agent *extagenttest.Agent) *recordedDial {
	return &recordedDial{agent: agent}
}

// Dial satisfies extagent.Dial.
func (d *recordedDial) Dial(ctx context.Context, spec extagent.Spec, dir string) (rpc.Transport, func() string, error) {
	transport, stderr, err := d.agent.Dial(ctx, spec, dir)
	if err != nil {
		return nil, nil, err
	}
	tracked := &trackedTransport{Transport: transport}
	d.mu.Lock()
	d.specs = append(d.specs, spec)
	d.transports = append(d.transports, tracked)
	d.mu.Unlock()
	return tracked, stderr, nil
}

// Specs is every spec dialled, in order.
func (d *recordedDial) Specs() []extagent.Spec {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]extagent.Spec(nil), d.specs...)
}

// Transports is every transport handed out, in order.
func (d *recordedDial) Transports() []*trackedTransport {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]*trackedTransport(nil), d.transports...)
}

// trackedTransport records that the engine closed the agent's process.
type trackedTransport struct {
	rpc.Transport

	mu     sync.Mutex
	closed bool
}

// Close ends the transport and records that it did.
func (t *trackedTransport) Close() error {
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	return t.Transport.Close()
}

// Closed reports whether the engine closed this transport.
func (t *trackedTransport) Closed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.closed
}

// startExternal starts a runtime over the scripted agent.
func startExternal(t *testing.T, home, work string, dial *recordedDial, opts ...Option) *Runtime {
	t.Helper()
	base := []Option{
		WithWorkingDir(work),
		WithHomeDir(home),
		WithExternalAgentDial(dial.Dial),
	}
	rt, err := StartRuntime(context.Background(), append(base, opts...)...)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	return rt
}

// runTurn runs one turn on the runtime's turn runner.
func runTurn(t *testing.T, rt *Runtime, goal string) error {
	t.Helper()
	runner := rt.TurnRunner()
	if runner == nil {
		t.Fatal("TurnRunner() = nil, want a turn runner")
	}
	return runner.Run(context.Background(), goal)
}

// agentSaw reports whether the scripted agent was asked to run text.
func agentSaw(agent *extagenttest.Agent, text string) bool {
	for _, call := range agent.Calls() {
		if call.Method == "session/prompt" && strings.Contains(string(call.Params), text) {
			return true
		}
	}
	return false
}

// sessionRows counts the session rows a working directory's database holds. A
// directory that never reached the database has none.
func sessionRows(t *testing.T, work string) int {
	t.Helper()
	path := db.Path(work)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return 0
	}
	database, err := db.Open(path)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer func() { _ = database.Close() }()
	var rows int
	if err := database.SQLDB().QueryRow(`SELECT COUNT(*) FROM agent_sessions`).Scan(&rows); err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return rows
}

func TestAnExternalSessionRunsItsTurns(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	if got := rt.ExternalAgent(); got != "scripted" {
		t.Fatalf("ExternalAgent() = %q, want scripted", got)
	}
	if got := rt.TurnRunner(); got == nil || got != rt.External {
		t.Fatalf("TurnRunner() = %v, want the external engine", got)
	}

	if err := runTurn(t, rt, "say hello"); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if !agentSaw(agent, "say hello") {
		t.Fatalf("the agent never received the turn: %+v", agent.Calls())
	}
	messages := rt.State.Messages()
	if len(messages) == 0 {
		t.Fatal("the turn left no message")
	}
	last := messages[len(messages)-1]
	if last.Role != session.RoleAssistant || last.Content != "ok" {
		t.Fatalf("last message = %+v, want the agent's own answer", last)
	}
	// The binding names the agent and the agent's own session, so a resume can
	// come back to it.
	binding, ok, err := must[*db.DB](rt.DB).LoadExternalAgentSession(rt.SessionID)
	if err != nil {
		t.Fatalf("load binding: %v", err)
	}
	if !ok || binding.Agent != "scripted" || binding.SessionID == "" {
		t.Fatalf("binding = %+v (ok=%v), want the agent and its session", binding, ok)
	}
}

func TestAnExternalSessionNeedsNoProvider(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	if rt.Runner != nil {
		t.Fatal("a runtime with no provider built a runner")
	}
	if rt.External == nil {
		t.Fatal("no external engine was installed")
	}
	names, ok := rt.ToolNames()
	if !ok || len(names) != 0 {
		t.Fatalf("ToolNames() = %v, %v; want an empty list and true", names, ok)
	}
	if err := runTurn(t, rt, "do it"); err != nil {
		t.Fatalf("turn without a provider: %v", err)
	}
	if !agentSaw(agent, "do it") {
		t.Fatal("the agent never received the turn")
	}
}

func TestAProjectWithNoConfigCanBeAllowed(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	// No project config, and the trust question is not this agent's: the
	// project must be allowed explicitly.
	rt := startExternal(t, home, work, dial, untrustedProject(), WithExternalAgent("scripted"))
	if err := runTurn(t, rt, "first"); !errors.Is(err, extagent.ErrNotAllowed) {
		t.Fatalf("refused turn error = %v, want ErrNotAllowed", err)
	}
	if agentSaw(agent, "first") {
		t.Fatal("the agent ran in a project that had not allowed it")
	}

	if err := trust.NewAgentProjects(rt.DataDir).Allow(rt.WorkingDir); err != nil {
		t.Fatalf("allow project: %v", err)
	}
	if err := runTurn(t, rt, "second"); err != nil {
		t.Fatalf("turn after the project was allowed: %v", err)
	}
	if !agentSaw(agent, "second") {
		t.Fatal("the agent never received the allowed turn")
	}
}

func TestATrustedProjectNeedsNoPermission(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	allowed, err := trust.NewAgentProjects(rt.DataDir).Allowed(rt.WorkingDir)
	if err != nil {
		t.Fatalf("read allow-list: %v", err)
	}
	if allowed {
		t.Fatal("premise broken: the project is on the allow-list")
	}
	if err := runTurn(t, rt, "go"); err != nil {
		t.Fatalf("turn in a trusted project: %v", err)
	}
	if !agentSaw(agent, "go") {
		t.Fatal("the agent never received the turn")
	}
}

func TestAnUnknownExternalAgentFailsTheStart(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()

	_, err := StartRuntime(context.Background(),
		WithWorkingDir(work),
		WithHomeDir(home),
		WithExternalAgent("nope"),
	)
	if !errors.Is(err, ErrInvalidExternalAgent) {
		t.Fatalf("StartRuntime error = %v, want ErrInvalidExternalAgent", err)
	}
	if !strings.Contains(err.Error(), "nope") {
		t.Fatalf("error %q does not name the agent", err)
	}
	if rows := sessionRows(t, work); rows != 0 {
		t.Fatalf("a refused start left %d session row(s)", rows)
	}
}

func TestAResumeComesBackToTheSameAgent(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	first := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	if err := runTurn(t, first, "before the restart"); err != nil {
		t.Fatalf("turn: %v", err)
	}
	sessionID := first.SessionID
	if err := first.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}

	resumed, err := StartRuntime(context.Background(),
		WithWorkingDir(work),
		WithHomeDir(home),
		WithExistingSession(sessionID),
		WithExternalAgentDial(dial.Dial),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
	)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer func() { _ = resumed.Close(context.Background()) }()
	if got := resumed.ExternalAgent(); got != "scripted" {
		t.Fatalf("resumed ExternalAgent() = %q, want scripted", got)
	}
	if err := runTurn(t, resumed, "after the restart"); err != nil {
		t.Fatalf("turn after the restart: %v", err)
	}
	if !agentSaw(agent, "after the restart") {
		t.Fatal("the resumed session did not run on the agent")
	}

	// A resume keeps the agent its binding names: naming one at the same time
	// is refused rather than silently ignored.
	if _, err := StartRuntime(context.Background(),
		WithWorkingDir(work),
		WithHomeDir(home),
		WithExternalAgent("scripted"),
		WithExistingSession(sessionID),
	); !errors.Is(err, ErrInvalidExternalAgent) {
		t.Fatalf("StartRuntime error = %v, want ErrInvalidExternalAgent", err)
	}
}

func TestAResumeOpensWhenTheAgentIsGone(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	first := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	if err := runTurn(t, first, "before the agent was removed"); err != nil {
		t.Fatalf("turn: %v", err)
	}
	sessionID := first.SessionID
	if err := first.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	// The agent is gone: the user config no longer names it.
	if err := os.Remove(config.UserConfigPath(home)); err != nil {
		t.Fatalf("remove user config: %v", err)
	}

	resumed, err := StartRuntime(context.Background(),
		WithWorkingDir(work),
		WithHomeDir(home),
		WithExistingSession(sessionID),
		WithExternalAgentDial(dial.Dial),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
	)
	if err != nil {
		t.Fatalf("a resume must open even when the agent is gone: %v", err)
	}
	defer func() { _ = resumed.Close(context.Background()) }()
	if got := resumed.ExternalAgent(); got != "scripted" {
		t.Fatalf("resumed ExternalAgent() = %q, want scripted", got)
	}
	if len(resumed.State.Messages()) == 0 {
		t.Fatal("the resumed session has no history to read")
	}
	err = runTurn(t, resumed, "after the agent was removed")
	if !errors.Is(err, extagent.ErrUnconfigured) {
		t.Fatalf("turn error = %v, want ErrUnconfigured", err)
	}
	if !strings.Contains(err.Error(), "scripted") {
		t.Fatalf("refusal %q does not name the agent", err)
	}
}

func TestAnEmptyAgentBindingFailsTheResume(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	first := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	if err := runTurn(t, first, "before the binding was lost"); err != nil {
		t.Fatalf("turn: %v", err)
	}
	sessionID := first.SessionID
	if err := first.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}

	// The binding survives, but names no agent: the agent was lost. Resuming
	// the session must refuse rather than run it on Marshal's own runner,
	// which is the quiet substitution the binding exists to prevent.
	database, err := db.Open(db.Path(work))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := database.SaveExternalAgentSession(sessionID, db.ExternalAgentSession{Agent: "", Title: "Scripted Agent"}); err != nil {
		_ = database.Close()
		t.Fatalf("overwrite binding: %v", err)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}

	resumed, err := StartRuntime(context.Background(),
		WithWorkingDir(work),
		WithHomeDir(home),
		WithExistingSession(sessionID),
		WithExternalAgentDial(dial.Dial),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
	)
	if err == nil {
		_ = resumed.Close(context.Background())
		t.Fatal("a resume of a session that names no agent opened")
	}
	if !strings.Contains(err.Error(), "the session names no agent") {
		t.Fatalf("resume error = %q, want it to name the missing agent", err)
	}
}

func TestANewSessionKeepsTheAgent(t *testing.T) {
	home := externalHome(t, true)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	if err := runTurn(t, rt, "first"); err != nil {
		t.Fatalf("turn: %v", err)
	}

	if _, err := rt.NewSession("second"); err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if got := rt.ExternalAgent(); got != "scripted" {
		t.Fatalf("ExternalAgent() after a new session = %q, want scripted", got)
	}
	binding, ok, err := must[*db.DB](rt.DB).LoadExternalAgentSession(rt.SessionID)
	if err != nil {
		t.Fatalf("load binding: %v", err)
	}
	if !ok || binding.Agent != "scripted" || binding.SessionID != "" {
		t.Fatalf("new session binding = %+v (ok=%v), want the agent and no session", binding, ok)
	}
	if err := runTurn(t, rt, "after the new session"); err != nil {
		t.Fatalf("turn in the new session: %v", err)
	}
	if !agentSaw(agent, "after the new session") {
		t.Fatal("the new session did not run on the agent")
	}
}

func TestAReloadChangesTheCommandAtTheNextTurn(t *testing.T) {
	home := externalHome(t, true)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	if err := runTurn(t, rt, "before the reload"); err != nil {
		t.Fatalf("turn: %v", err)
	}

	reloaded := rt.Config
	reloaded.ExternalAgents = map[string]config.ExternalAgentConfig{
		"scripted": {Label: "Scripted Agent", Command: "scripted-agent-renamed"},
	}
	if err := rt.ConfigReloader(reloaded); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if err := runTurn(t, rt, "after the reload"); err != nil {
		t.Fatalf("turn after the reload: %v", err)
	}

	specs := dial.Specs()
	if len(specs) != 2 {
		t.Fatalf("dials = %d, want one per turn: %+v", len(specs), specs)
	}
	if specs[0].Command != "scripted-agent" {
		t.Fatalf("first dial command = %q, want the configured one", specs[0].Command)
	}
	if specs[1].Command != "scripted-agent-renamed" {
		t.Fatalf("second dial command = %q, want the reloaded one", specs[1].Command)
	}
}

// TestExternalSecretsUseTheInjectedResolver: an agent's key is read from the
// resolver the runtime was given, never from a keychain of its own, and it
// reaches the process's environment.
func TestExternalSecretsUseTheInjectedResolver(t *testing.T) {
	home := externalHomeWith(t, externalSecretsTOML)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	store := credentials.NewMemStore()
	if err := store.Set("marshal:agent:scripted:GEMINI_API_KEY", []byte(secretValue)); err != nil {
		t.Fatalf("seed the store: %v", err)
	}
	auth := &countingAuthResolver{store: store}

	rt := startExternal(t, home, work, dial, trustedProject(t, work),
		WithExternalAgent("scripted"), WithAuthResolver(auth))
	if err := runTurn(t, rt, "go"); err != nil {
		t.Fatalf("turn: %v", err)
	}

	if opens := auth.openedStores(); len(opens) != 1 || opens[0] != "marshal" {
		t.Fatalf("resolver OpenStore calls = %v, want exactly one for %q", opens, "marshal")
	}
	specs := dial.Specs()
	if len(specs) != 1 {
		t.Fatalf("dials = %d, want one: %+v", len(specs), specs)
	}
	want := "GEMINI_API_KEY=" + secretValue
	for _, entry := range specs[0].Env {
		if entry == want {
			return
		}
	}
	t.Fatalf("the process's environment has no %s: %v", want, specs[0].Env)
}

func TestCloseEndsTheAgent(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	if err := runTurn(t, rt, "hello"); err != nil {
		t.Fatalf("turn: %v", err)
	}
	transports := dial.Transports()
	if len(transports) != 1 {
		t.Fatalf("transports = %d, want one", len(transports))
	}
	if transports[0].Closed() {
		t.Fatal("the agent's process was closed during the turn")
	}
	if err := rt.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}
	if !transports[0].Closed() {
		t.Fatal("Close left the agent's process running")
	}
}

func TestExitAnalysisRefusesAnExternalAgent(t *testing.T) {
	home := externalHome(t, true)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))
	// The operation startRuntime installs is what RunExitAnalysis invokes; the
	// end flow around it is another plan's subject.
	err := rt.runScopedAnalysis(context.Background(), nil, "summarise the session")
	if err == nil {
		t.Fatal("exit analysis ran on an external agent")
	}
	if got, want := err.Error(), "exit analysis is not available for an external agent"; got != want {
		t.Fatalf("exit analysis error = %q, want %q", got, want)
	}
}

func TestAnOrdinarySessionHasNoExternalAgent(t *testing.T) {
	home := externalHome(t, true)
	work := t.TempDir()
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, work, dial, trustedProject(t, work))
	if got := rt.ExternalAgent(); got != "" {
		t.Fatalf("ExternalAgent() = %q, want Marshal's own", got)
	}
	if rt.External != nil {
		t.Fatal("an ordinary session got an external engine")
	}
	if rt.TurnRunner() == nil {
		t.Fatal("an ordinary session has no turn runner")
	}
	names, ok := rt.ToolNames()
	if !ok || len(names) == 0 {
		t.Fatalf("ToolNames() = %d names, %v; want the registry's", len(names), ok)
	}
	if specs := dial.Specs(); len(specs) != 0 {
		t.Fatalf("an ordinary session dialled an agent: %+v", specs)
	}
}

// checkoutProjectConfig gives dir the project config trust applies to.
func checkoutProjectConfig(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, ".marshal")
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("create .marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(path, "config.toml"), []byte("[project]\nname = \"checkout-test\"\n"), 0o644); err != nil {
		t.Fatalf("write project config: %v", err)
	}
}

// agentCheckout makes the factory worker checkout the bridge would cut for
// project, under the daemon's state work directory, with the bridge's project
// record beside it, and answers the checkout's path.
func agentCheckout(t *testing.T, home, project string) string {
	t.Helper()
	checkout := filepath.Join(config.DaemonDir(home), "state", "work", filepath.Base(t.TempDir()))
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatalf("create checkout: %v", err)
	}
	writeAgentProjectNote(t, checkout, project)
	return checkout
}

// writeAgentProjectNote writes the bridge's record pairing a checkout with the
// project it was cut for, as web/bridge/agent_project.go writes it.
func writeAgentProjectNote(t *testing.T, checkout, project string) {
	t.Helper()
	body, err := json.Marshal(struct {
		Checkout string `json:"checkout"`
		Project  string `json:"project"`
	}{Checkout: filepath.Clean(checkout), Project: filepath.Clean(project)})
	if err != nil {
		t.Fatalf("encode agent project note: %v", err)
	}
	if err := os.WriteFile(checkout+".project", body, 0o600); err != nil {
		t.Fatalf("write agent project note: %v", err)
	}
}

func TestACheckoutRunsItsProjectsAgent(t *testing.T) {
	home := externalHome(t, false)
	project := t.TempDir()
	checkoutProjectConfig(t, project)
	checkout := agentCheckout(t, home, project)
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	if err := trust.NewAgentProjects(config.DataDir(home)).Allow(project); err != nil {
		t.Fatalf("allow project: %v", err)
	}
	rt := startExternal(t, home, checkout, dial, untrustedProject(),
		WithExternalAgent("scripted"), WithExternalAgentProject(project))
	// Premise: the checkout itself is neither trusted nor allowed.
	if rt.State.Trusted() {
		t.Fatal("premise broken: the checkout is trusted")
	}
	if onList, err := trust.NewAgentProjects(rt.DataDir).Allowed(checkout); err != nil || onList {
		t.Fatalf("premise broken: checkout allowed = %v, %v", onList, err)
	}
	if err := runTurn(t, rt, "build it"); err != nil {
		t.Fatalf("turn in a checkout of an allowed project: %v", err)
	}
	if !agentSaw(agent, "build it") {
		t.Fatal("the agent never received the turn")
	}
}

func TestACheckoutOfATrustedProjectRunsItsAgent(t *testing.T) {
	home := externalHome(t, false)
	project := t.TempDir()
	checkoutProjectConfig(t, project)
	checkout := agentCheckout(t, home, project)
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	store := trust.NewStore(config.DataDir(home))
	hash, err := trust.ConfigHashFor(project)
	if err != nil {
		t.Fatalf("ConfigHashFor: %v", err)
	}
	if err := store.SetTrust(trust.Canonicalize(project), true, hash); err != nil {
		t.Fatalf("trust project: %v", err)
	}
	rt := startExternal(t, home, checkout, dial, untrustedProject(),
		WithExternalAgent("scripted"), WithExternalAgentProject(project))
	if err := runTurn(t, rt, "build it"); err != nil {
		t.Fatalf("turn in a checkout of a trusted project: %v", err)
	}
	if !agentSaw(agent, "build it") {
		t.Fatal("the agent never received the turn")
	}
}

func TestACheckoutRefusesWhenItsProjectIsNotAllowed(t *testing.T) {
	home := externalHome(t, false)
	project := t.TempDir()
	checkoutProjectConfig(t, project)
	checkout := agentCheckout(t, home, project)
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	rt := startExternal(t, home, checkout, dial, untrustedProject(),
		WithExternalAgent("scripted"), WithExternalAgentProject(project))
	err := runTurn(t, rt, "build it")
	if !errors.Is(err, extagent.ErrNotAllowed) {
		t.Fatalf("turn error = %v, want ErrNotAllowed", err)
	}
	if agentSaw(agent, "build it") {
		t.Fatal("the agent ran without permission")
	}
	if !strings.Contains(err.Error(), project) {
		t.Fatalf("refusal %q does not name the project's root %q", err, project)
	}
	if strings.Contains(err.Error(), checkout) {
		t.Fatalf("refusal %q names the checkout %q, want the project", err, checkout)
	}
}

// TestASessionCannotBorrowAProjectItIsNotTheCheckoutOf: an ACP client naming a
// trusted project for a directory the bridge did not pair it with does not get
// that project's permission (D5).
func TestASessionCannotBorrowAProjectItIsNotTheCheckoutOf(t *testing.T) {
	home := externalHome(t, false)
	project := t.TempDir()
	checkoutProjectConfig(t, project)
	other := t.TempDir()
	checkoutProjectConfig(t, other)
	// The bridge cut this checkout for another project, not the named one.
	checkout := agentCheckout(t, home, other)
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	if err := trust.NewAgentProjects(config.DataDir(home)).Allow(project); err != nil {
		t.Fatalf("allow project: %v", err)
	}
	rt := startExternal(t, home, checkout, dial, untrustedProject(),
		WithExternalAgent("scripted"), WithExternalAgentProject(project))
	err := runTurn(t, rt, "build it")
	if !errors.Is(err, extagent.ErrNotAllowed) {
		t.Fatalf("turn error = %v, want ErrNotAllowed for a checkout paired with another project", err)
	}
	if agentSaw(agent, "build it") {
		t.Fatal("the agent ran in a checkout the bridge did not pair with the named project")
	}
}

// TestASessionCannotBorrowAProjectFromAnOrdinaryDirectory: a directory outside
// the daemon's state work tree is refused even when a project record sits
// beside it, since the bridge only ever cuts worker checkouts under its state
// directory.
func TestASessionCannotBorrowAProjectFromAnOrdinaryDirectory(t *testing.T) {
	home := externalHome(t, false)
	project := t.TempDir()
	checkoutProjectConfig(t, project)
	checkout := t.TempDir()
	writeAgentProjectNote(t, checkout, project)
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	if err := trust.NewAgentProjects(config.DataDir(home)).Allow(project); err != nil {
		t.Fatalf("allow project: %v", err)
	}
	rt := startExternal(t, home, checkout, dial, untrustedProject(),
		WithExternalAgent("scripted"), WithExternalAgentProject(project))
	err := runTurn(t, rt, "build it")
	if !errors.Is(err, extagent.ErrNotAllowed) {
		t.Fatalf("turn error = %v, want ErrNotAllowed for a directory outside the state work tree", err)
	}
	if agentSaw(agent, "build it") {
		t.Fatal("the agent ran in a directory the bridge does not manage as a checkout")
	}
}

func TestWithdrawingTheProjectsPermissionStopsTheNextTurn(t *testing.T) {
	home := externalHome(t, false)
	project := t.TempDir()
	checkoutProjectConfig(t, project)
	checkout := agentCheckout(t, home, project)
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	projects := trust.NewAgentProjects(config.DataDir(home))
	if err := projects.Allow(project); err != nil {
		t.Fatalf("allow project: %v", err)
	}
	rt := startExternal(t, home, checkout, dial, untrustedProject(),
		WithExternalAgent("scripted"), WithExternalAgentProject(project))
	if err := runTurn(t, rt, "first"); err != nil {
		t.Fatalf("first turn: %v", err)
	}
	if err := projects.Revoke(project); err != nil {
		t.Fatalf("revoke project: %v", err)
	}
	if err := runTurn(t, rt, "second"); !errors.Is(err, extagent.ErrNotAllowed) {
		t.Fatalf("turn after revoke = %v, want ErrNotAllowed", err)
	}
	if agentSaw(agent, "second") {
		t.Fatal("the agent ran after the project's permission was withdrawn")
	}
}

func TestAResumedCheckoutKeepsItsProject(t *testing.T) {
	home := externalHome(t, false)
	project := t.TempDir()
	checkoutProjectConfig(t, project)
	checkout := agentCheckout(t, home, project)
	agent := &extagenttest.Agent{}
	dial := newRecordedDial(agent)

	if err := trust.NewAgentProjects(config.DataDir(home)).Allow(project); err != nil {
		t.Fatalf("allow project: %v", err)
	}
	first := startExternal(t, home, checkout, dial, untrustedProject(),
		WithExternalAgent("scripted"), WithExternalAgentProject(project))
	if err := runTurn(t, first, "before the restart"); err != nil {
		t.Fatalf("turn: %v", err)
	}
	sessionID := first.SessionID
	if err := first.Close(context.Background()); err != nil {
		t.Fatalf("close: %v", err)
	}

	resumed, err := StartRuntime(context.Background(),
		WithWorkingDir(checkout),
		WithHomeDir(home),
		WithExistingSession(sessionID),
		WithExternalAgentDial(dial.Dial),
		WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionDontTrust}),
	)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer func() { _ = resumed.Close(context.Background()) }()
	if err := runTurn(t, resumed, "after the restart"); err != nil {
		t.Fatalf("turn after the restart: %v", err)
	}
	if !agentSaw(agent, "after the restart") {
		t.Fatal("the resumed session did not run its project's agent")
	}
}

// TestAnExternalTurnIsStoredWithItsDriver: a turn the factory dispatched on an
// external agent is stored in turn_metrics charged to the same item, effect and
// phase as Marshal's own turns, with the agent's provider and model and the
// tokens its answer reported.
func TestAnExternalTurnIsStoredWithItsDriver(t *testing.T) {
	home := externalHome(t, false)
	work := t.TempDir()
	agent := &extagenttest.Agent{Turn: func(turn *extagenttest.Turn, text string) (string, error) {
		turn.SetModelUsage(map[string]any{
			"model": "claude-haiku-4",
			"token_count": map[string]any{
				"inputTokens": 100, "cachedInputTokens": 40,
				"cachedWriteTokens": 10, "outputTokens": 20,
			},
		})
		turn.Text("ok")
		return "end_turn", nil
	}}
	dial := newRecordedDial(agent)
	rt := startExternal(t, home, work, dial, trustedProject(t, work), WithExternalAgent("scripted"))

	driver := acpwire.UsageDriver{
		ItemID:           "item-1",
		ApprovalRevision: 2,
		EffectID:         "effect-1",
		Phase:            acpwire.UsagePhaseReview,
	}
	ctx := acpwire.WithUsageDriver(context.Background(), driver)
	runner := rt.TurnRunner()
	if runner == nil {
		t.Fatal("TurnRunner() = nil, want the external engine")
	}
	if err := runner.Run(ctx, "review it"); err != nil {
		t.Fatalf("turn: %v", err)
	}

	rows, err := must[*db.DB](rt.DB).RecentTurnMetricsForSession(rt.ProjectID, rt.SessionID, 10)
	if err != nil {
		t.Fatalf("read turn metrics: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("stored %d turn metrics rows, want 1", len(rows))
	}
	row := rows[0]
	if row.Provider != "agent:scripted" || row.Model != "claude-haiku-4" {
		t.Fatalf("provider/model = %q/%q, want agent:scripted/claude-haiku-4", row.Provider, row.Model)
	}
	if row.DriverItemID != "item-1" || row.DriverApprovalRevision != 2 || row.DriverEffectID != "effect-1" || row.DriverPhase != "review" {
		t.Fatalf("driver = item %q revision %d effect %q phase %q, want item-1/2/effect-1/review",
			row.DriverItemID, row.DriverApprovalRevision, row.DriverEffectID, row.DriverPhase)
	}
	if row.PromptTokens != 150 || row.CompletionTokens != 20 || row.CacheReadTokens != 40 || row.CacheWriteTokens != 10 {
		t.Fatalf("tokens = prompt %d completion %d cacheRead %d cacheWrite %d, want 150/20/40/10",
			row.PromptTokens, row.CompletionTokens, row.CacheReadTokens, row.CacheWriteTokens)
	}
	if row.UsageGaps != 0 || row.Priced || row.Requests != 0 || row.RequestsKnown {
		t.Fatalf("gaps %d priced %v requests %d known %v, want 0/false/0/false",
			row.UsageGaps, row.Priced, row.Requests, row.RequestsKnown)
	}
}
