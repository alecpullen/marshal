package extagent_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
	"marshal/internal/interaction"
)

// ── The store ──────────────────────────────────────────────────────────

// fakeStore is the session's binding and chosen agent options, in memory.
type fakeStore struct {
	mu          sync.Mutex
	binding     db.ExternalAgentSession
	has         bool
	saves       []db.ExternalAgentSession
	options     map[string]string
	optionSaves int
	loadErr     error
	saveErr     error
}

// LoadOptions reads the choices.
func (s *fakeStore) LoadOptions() (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	if s.options == nil {
		return map[string]string{}, nil
	}
	copied := make(map[string]string, len(s.options))
	for k, v := range s.options {
		copied[k] = v
	}
	return copied, nil
}

// SaveOptions writes them.
func (s *fakeStore) SaveOptions(options map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	copied := make(map[string]string, len(options))
	for k, v := range options {
		copied[k] = v
	}
	s.options = copied
	s.optionSaves++
	return nil
}

func (s *fakeStore) Load() (db.ExternalAgentSession, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loadErr != nil {
		return db.ExternalAgentSession{}, false, s.loadErr
	}
	return s.binding, s.has, nil
}

func (s *fakeStore) Save(binding db.ExternalAgentSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	s.binding = binding
	s.has = true
	s.saves = append(s.saves, binding)
	return nil
}

// seed stores a binding without recording it as the engine's save.
func (s *fakeStore) seed(binding db.ExternalAgentSession) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.binding = binding
	s.has = true
}

func (s *fakeStore) get() (db.ExternalAgentSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.binding, s.has
}

// ── The fixture ────────────────────────────────────────────────────────

// fixture is one engine over a scripted agent, a fresh session and an
// in-memory store.
type fixture struct {
	t      *testing.T
	dir    string
	agent  *extagenttest.Agent
	state  *session.State
	store  *fakeStore
	engine *extagent.Engine

	mu         sync.Mutex
	cfg        config.ExternalAgentConfig
	resolveErr error
	allowed    bool
	allowedErr error
	secrets    func(names []string) ([]string, error)
	secretRead int
	dials      int
	dirs       []string
	specs      []extagent.Spec
	snapshots  int
}

func newFixture(t *testing.T, opts ...extagent.Option) *fixture {
	t.Helper()
	return newFixtureWith(t, nil, opts...)
}

// newFixtureWith is newFixture with a hook that may change the engine's
// dependencies before it is built.
func newFixtureWith(t *testing.T, configure func(*extagent.Deps), opts ...extagent.Option) *fixture {
	t.Helper()
	return newFixtureWithConfig(t, config.Default(), configure, opts...)
}

// newFixtureWithConfig is newFixtureWith over a session whose config is the
// given one, for a test that needs rules the policy engine reads at build.
func newFixtureWithConfig(t *testing.T, cfg config.Config, configure func(*extagent.Deps), opts ...extagent.Option) *fixture {
	t.Helper()
	dir := t.TempDir()
	state := session.New(cfg, dir, time.Unix(1000, 0), session.Persistence{})
	return newFixtureWithState(t, dir, state, configure, opts...)
}

// newFixtureWithSessionID is newFixtureWith whose session carries the given
// id, for a test about what an engine derives from its session.
func newFixtureWithSessionID(t *testing.T, sessionID string, configure func(*extagent.Deps), opts ...extagent.Option) *fixture {
	t.Helper()
	cfg := config.Default()
	dir := t.TempDir()
	state := session.New(cfg, dir, time.Unix(1000, 0), session.Persistence{SessionID: sessionID})
	return newFixtureWithState(t, dir, state, configure, opts...)
}

// newFixtureWithState is newFixtureWithConfig over an existing session state.
func newFixtureWithState(t *testing.T, dir string, state *session.State, configure func(*extagent.Deps), opts ...extagent.Option) *fixture {
	t.Helper()
	f := &fixture{
		t:       t,
		dir:     dir,
		state:   state,
		agent:   &extagenttest.Agent{},
		store:   &fakeStore{},
		allowed: true,
		cfg:     config.ExternalAgentConfig{Label: "Claude Code", Command: "claude"},
	}
	deps := extagent.Deps{
		Name:  "claude-code",
		State: f.state,
		Resolve: func() (config.ExternalAgentConfig, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.resolveErr != nil {
				return config.ExternalAgentConfig{}, f.resolveErr
			}
			return f.cfg, nil
		},
		Store: f.store,
		Seen:  extagent.NewSeenOptions(filepath.Join(f.dir, "agent-options.json")),
		Dial:  f.dial,
		Now:   func() time.Time { return time.Unix(1000, 0) },
		Allowed: func() (bool, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.allowed, f.allowedErr
		},
		Secrets: func(names []string) ([]string, error) {
			f.mu.Lock()
			answer := f.secrets
			f.secretRead++
			f.mu.Unlock()
			if answer == nil {
				return nil, nil
			}
			return answer(names)
		},
		Snapshot: func(context.Context) {
			f.mu.Lock()
			f.snapshots++
			f.mu.Unlock()
		},
	}
	if configure != nil {
		configure(&deps)
	}
	f.engine = extagent.New(deps, opts...)
	t.Cleanup(func() { _ = f.engine.Close() })
	return f
}

// dial starts the scripted agent's end of a connection, counting the starts.
func (f *fixture) dial(ctx context.Context, spec extagent.Spec, dir string) (rpc.Transport, func() string, error) {
	f.mu.Lock()
	f.dials++
	f.dirs = append(f.dirs, dir)
	f.specs = append(f.specs, spec)
	f.mu.Unlock()
	return f.agent.Dial(ctx, spec, dir)
}

// run runs one turn to its end.
func (f *fixture) run(goal string) error {
	f.t.Helper()
	return f.engine.Run(context.Background(), goal)
}

// runAsync runs one turn on its own goroutine, answering how it ended.
func (f *fixture) runAsync(ctx context.Context, goal string) <-chan error {
	done := make(chan error, 1)
	go func() { done <- f.engine.Run(ctx, goal) }()
	return done
}

// waitTurn waits for a turn to end, failing when it does not.
func (f *fixture) waitTurn(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never ended")
		return nil
	}
}

// setCfg changes what Resolve answers from the next turn on.
func (f *fixture) setCfg(change func(*config.ExternalAgentConfig)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(&f.cfg)
}

// setAllowed changes whether the project may run external agents.
func (f *fixture) setAllowed(allowed bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allowed, f.allowedErr = allowed, err
}

// setResolveErr makes Resolve fail.
func (f *fixture) setResolveErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resolveErr = err
}

// setSecrets answers what the key store holds for a process's variables.
func (f *fixture) setSecrets(answer func(names []string) ([]string, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.secrets = answer
}

// secretReads is how many times the key store was asked, which is once per
// process start and never on a turn that starts none.
func (f *fixture) secretReads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.secretRead
}

// dialCount is how many processes the engine started.
func (f *fixture) dialCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dials
}

// dialedSpecs is what the engine started, in order.
func (f *fixture) dialedSpecs() []extagent.Spec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]extagent.Spec(nil), f.specs...)
}

// dialedDirs is the directory each process was started in.
func (f *fixture) dialedDirs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.dirs...)
}

// snapshotCount is how many turn-start captures ran.
func (f *fixture) snapshotCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snapshots
}

// ask puts the session in Ask.
func (f *fixture) ask(t *testing.T) { f.setInteraction(t, interaction.ModeAsk) }

// act puts the session in Act.
func (f *fixture) act(t *testing.T) { f.setInteraction(t, interaction.ModeAct) }

// verify grants the session the build-and-test grant.
func (f *fixture) verify(t *testing.T) {
	t.Helper()
	on := true
	if _, err := f.state.ApplyInteraction(interaction.Patch{Verify: &on}); err != nil {
		t.Fatalf("grant verify: %v", err)
	}
}

func (f *fixture) setInteraction(t *testing.T, mode interaction.Mode) {
	t.Helper()
	if _, err := f.state.ApplyInteraction(interaction.Patch{Mode: &mode}); err != nil {
		t.Fatalf("set the interaction mode %q: %v", mode, err)
	}
}

// ── Reads of the agent and the session ─────────────────────────────────

// calls is the calls the agent recorded for one method, in order.
func calls(agent *extagenttest.Agent, method string) []extagenttest.Call {
	var out []extagenttest.Call
	for _, call := range agent.Calls() {
		if call.Method == method {
			out = append(out, call)
		}
	}
	return out
}

// prompts is the text of each session/prompt, in order.
func prompts(t *testing.T, agent *extagenttest.Agent) []string {
	t.Helper()
	var texts []string
	for _, call := range calls(agent, "session/prompt") {
		var params struct {
			Prompt []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"prompt"`
		}
		if err := json.Unmarshal(call.Params, &params); err != nil {
			t.Fatalf("decode session/prompt: %v", err)
		}
		for _, block := range params.Prompt {
			if block.Type == "text" {
				texts = append(texts, block.Text)
			}
		}
	}
	return texts
}

// modeIDs is the mode each session/set_mode asked for, in order.
func modeIDs(t *testing.T, agent *extagenttest.Agent) []string {
	t.Helper()
	var ids []string
	for _, call := range calls(agent, "session/set_mode") {
		var params struct {
			ModeID string `json:"modeId"`
		}
		if err := json.Unmarshal(call.Params, &params); err != nil {
			t.Fatalf("decode session/set_mode: %v", err)
		}
		ids = append(ids, params.ModeID)
	}
	return ids
}

// configValues is the "configId=value" of each session/set_config_option.
func configValues(t *testing.T, agent *extagenttest.Agent) []string {
	t.Helper()
	var values []string
	for _, call := range calls(agent, "session/set_config_option") {
		var params struct {
			ConfigID string `json:"configId"`
			Value    string `json:"value"`
		}
		if err := json.Unmarshal(call.Params, &params); err != nil {
			t.Fatalf("decode session/set_config_option: %v", err)
		}
		values = append(values, params.ConfigID+"="+params.Value)
	}
	return values
}

// hasSystem reports whether a system message contains text.
func hasSystem(state *session.State, text string) bool {
	for _, message := range state.Messages() {
		if message.Role == session.RoleSystem && strings.Contains(message.Content, text) {
			return true
		}
	}
	return false
}

// hasText reports whether any message contains text.
func hasText(state *session.State, text string) bool {
	for _, message := range state.Messages() {
		if strings.Contains(message.Content, text) {
			return true
		}
	}
	return false
}

// permissionParams is one session/request_permission's params, offering an
// option per kind.
func permissionParams(toolCall map[string]any, kinds ...string) map[string]any {
	if len(kinds) == 0 {
		kinds = []string{"allow_once", "reject_once"}
	}
	options := make([]any, 0, len(kinds))
	for _, kind := range kinds {
		options = append(options, map[string]any{
			"optionId": strings.ReplaceAll(kind, "_", "-"),
			"name":     kind,
			"kind":     kind,
		})
	}
	return map[string]any{
		"sessionId": "s1",
		"toolCall":  toolCall,
		"options":   options,
	}
}

// permissionOutcome is the outcome a permission request was answered with.
type permissionOutcome struct {
	Outcome  string `json:"outcome"`
	OptionID string `json:"optionId"`
}

// ── Tests ──────────────────────────────────────────────────────────────

// TestATurnRunsFromPromptToFinalAnswer: the goal is prompted, the agent's text
// becomes the turn's final answer, and the binding keeps the session.
func TestATurnRunsFromPromptToFinalAnswer(t *testing.T) {
	f := newFixture(t)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("the answer is 42")
		return "end_turn", nil
	}

	if err := f.run("answer the question"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := prompts(t, f.agent); len(got) != 1 || got[0] != "answer the question" {
		t.Fatalf("session/prompt received %v, want the goal once", got)
	}
	messages := f.state.Messages()
	if len(messages) < 2 {
		t.Fatalf("the session holds %d messages, want the prompt and the answer", len(messages))
	}
	first := messages[0]
	if first.Role != session.RoleUser || first.Content != "answer the question" {
		t.Errorf("the first message = %+v, want the user's goal", first)
	}
	last := messages[len(messages)-1]
	if last.Role != session.RoleAssistant || last.Content != "the answer is 42" || !last.Final {
		t.Fatalf("the last message = %+v, want the agent's final answer", last)
	}
	if got := f.state.TurnIndex(); got != 1 {
		t.Errorf("turn index = %d, want 1", got)
	}
	if got := f.snapshotCount(); got != 1 {
		t.Errorf("%d snapshots ran, want 1", got)
	}
	if got := f.state.Activity().Kind; got != session.ActivityIdle {
		t.Errorf("activity = %q, want idle after the turn", got)
	}
	binding, ok := f.store.get()
	if !ok || binding.Agent != "claude-code" || binding.SessionID == "" {
		t.Fatalf("the binding = %+v (stored=%v), want the agent and its session", binding, ok)
	}
}

// TestAProjectThatIsNotAllowedIsRefused: nothing is dialed and no message is
// written.
func TestAProjectThatIsNotAllowedIsRefused(t *testing.T) {
	f := newFixture(t)
	f.setAllowed(false, nil)

	err := f.run("do it")
	if !errors.Is(err, extagent.ErrNotAllowed) {
		t.Fatalf("Run = %v, want ErrNotAllowed", err)
	}
	if !strings.Contains(err.Error(), "may not run in this project yet") ||
		!strings.Contains(err.Error(), "marshal agents allow "+f.dir) {
		t.Errorf("Run = %q, want the project's allowance named", err)
	}
	if got := f.dialCount(); got != 0 {
		t.Errorf("%d processes were started, want none", got)
	}
	if messages := f.state.Messages(); len(messages) != 0 {
		t.Errorf("the session holds %d messages, want none", len(messages))
	}
}

// TestAnUnreadablePermissionRefuses: a command the policy cannot read is
// refused in Ask, through the engine's own permission path.
func TestAnUnreadablePermissionRefuses(t *testing.T) {
	f := newFixture(t)
	f.agent.Modes = []string{"ask", "act"}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.AskMode = "ask" })
	f.ask(t)

	answers := make(chan permissionOutcome, 1)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		raw, err := turn.Ask("session/request_permission", permissionParams(map[string]any{
			"toolCallId": "c1",
			"kind":       "execute",
			"title":      "Run a command",
			"rawInput":   map[string]any{"command": "echo 'unclosed"},
		}))
		if err != nil {
			return "", err
		}
		var answer struct {
			Outcome permissionOutcome `json:"outcome"`
		}
		if err := json.Unmarshal(raw, &answer); err != nil {
			return "", err
		}
		answers <- answer.Outcome
		return "end_turn", nil
	}

	if err := f.run("run it"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := <-answers
	if got.Outcome != "selected" || got.OptionID != "reject-once" {
		t.Fatalf("the permission was answered %+v, want the reject option", got)
	}
}

// TestTheProcessIsReusedBetweenTurns: the second turn prompts on the same
// process and session.
func TestTheProcessIsReusedBetweenTurns(t *testing.T) {
	f := newFixture(t)

	if err := f.run("one"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if err := f.run("two"); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	if got := f.dialCount(); got != 1 {
		t.Errorf("%d processes were started, want 1", got)
	}
	if got := len(calls(f.agent, "initialize")); got != 1 {
		t.Errorf("%d initializes ran, want 1", got)
	}
	if got := len(calls(f.agent, "session/new")); got != 1 {
		t.Errorf("%d sessions were opened, want 1", got)
	}
	if got := len(calls(f.agent, "session/load")); got != 0 {
		t.Errorf("%d sessions were loaded, want none", got)
	}
	if got := prompts(t, f.agent); len(got) != 2 {
		t.Errorf("session/prompt received %v, want both turns", got)
	}
}

// TestQueuedTextIsSentAfterTheTurn: text queued while the turn ran is the next
// prompt.
func TestQueuedTextIsSentAfterTheTurn(t *testing.T) {
	f := newFixture(t)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		if text == "first" {
			f.state.PushSteering("second")
		}
		turn.Text("ok")
		return "end_turn", nil
	}

	if err := f.run("first"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := prompts(t, f.agent); len(got) != 2 || got[0] != "first" || got[1] != "second" {
		t.Fatalf("session/prompt received %v, want [first second]", got)
	}
	if !hasText(f.state, "second") {
		t.Error("the queued text is not in the session")
	}
	if got := f.state.SteeringQueue(); len(got) != 0 {
		t.Errorf("the steering queue = %v, want empty", got)
	}
}

// TestQueuedTextStaysQueuedAfterACancel: a cancelled turn drains nothing.
func TestQueuedTextStaysQueuedAfterACancel(t *testing.T) {
	f := newFixture(t)
	started := make(chan struct{})
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		f.state.PushSteering("later")
		close(started)
		<-turn.Cancelled()
		return "cancelled", nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := f.runAsync(ctx, "go")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}
	cancel()

	if err := f.waitTurn(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want the context's error", err)
	}
	if got := f.state.SteeringQueue(); len(got) != 1 || got[0] != "later" {
		t.Fatalf("the steering queue = %v, want the text still queued", got)
	}
	if got := len(calls(f.agent, "session/prompt")); got != 1 {
		t.Errorf("%d prompts were sent, want 1", got)
	}
}

// TestALostTurnIsUncertainAndNotResent: a connection that ends mid-turn is
// uncertain, is not resent, and the next turn comes back to the agent's session.
func TestALostTurnIsUncertainAndNotResent(t *testing.T) {
	f := newFixture(t)
	f.agent.LoadSession = true
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("working")
		f.agent.Kill()
		return "end_turn", nil
	}

	err := f.run("first")
	if !errors.Is(err, extagent.ErrUncertain) {
		t.Fatalf("Run = %v, want ErrUncertain", err)
	}
	if got := len(calls(f.agent, "session/prompt")); got != 1 {
		t.Fatalf("%d prompts were received, want exactly 1 (never resent)", got)
	}
	if !hasSystem(f.state, "stopped before answering") || !hasSystem(f.state, "was not sent again") {
		t.Errorf("the transcript does not say the turn was lost: %+v", f.state.Messages())
	}

	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("second"); err != nil {
		t.Fatalf("the next turn: %v", err)
	}
	if got := f.dialCount(); got != 2 {
		t.Errorf("%d processes were started, want the lost one and a new one", got)
	}
	if got := len(calls(f.agent, "session/load")); got != 1 {
		t.Errorf("%d sessions were loaded, want the agent's own", got)
	}
}

// TestAnAgentThatCannotLoadStartsOver: the new conversation is stated.
func TestAnAgentThatCannotLoadStartsOver(t *testing.T) {
	f := newFixture(t)
	f.agent.LoadSession = false
	f.store.seed(db.ExternalAgentSession{Agent: "claude-code", Title: "Claude Code", SessionID: "s9"})

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := len(calls(f.agent, "session/load")); got != 0 {
		t.Errorf("%d sessions were loaded, want none: the agent cannot load", got)
	}
	if got := len(calls(f.agent, "session/new")); got != 1 {
		t.Errorf("%d sessions were opened, want 1", got)
	}
	if !hasSystem(f.state, "starts a new conversation here and does not remember what came before") {
		t.Errorf("the transcript does not say the agent forgot: %+v", f.state.Messages())
	}
}

// TestAFailedLoadStartsOver: a load the agent refuses is a new conversation,
// said plainly.
func TestAFailedLoadStartsOver(t *testing.T) {
	f := newFixture(t)
	f.agent.LoadSession = true
	f.store.seed(db.ExternalAgentSession{Agent: "claude-code", Title: "Claude Code", SessionID: "gone"})

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := len(calls(f.agent, "session/load")); got != 1 {
		t.Errorf("%d sessions were loaded, want the failed attempt", got)
	}
	if got := len(calls(f.agent, "session/new")); got != 1 {
		t.Errorf("%d sessions were opened, want 1", got)
	}
	if !hasSystem(f.state, "starts a new conversation here and does not remember what came before") {
		t.Errorf("the transcript does not say the agent forgot: %+v", f.state.Messages())
	}
}

// TestARewindStartsANewConversation: a branch that no longer holds the
// agent's last message is a new conversation, not a load.
func TestARewindStartsANewConversation(t *testing.T) {
	f := newFixture(t)
	f.agent.LoadSession = true
	f.store.seed(db.ExternalAgentSession{
		Agent:         "claude-code",
		Title:         "Claude Code",
		SessionID:     "s9",
		LastMessageID: 999,
	})

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := len(calls(f.agent, "session/load")); got != 0 {
		t.Errorf("%d sessions were loaded, want none: the branch was rewound", got)
	}
	if got := len(calls(f.agent, "session/new")); got != 1 {
		t.Errorf("%d sessions were opened, want 1", got)
	}
	if !hasSystem(f.state, "starts a new conversation here") {
		t.Errorf("the transcript does not say the agent forgot: %+v", f.state.Messages())
	}
}

// TestAWorktreeChangeReopensTheSession: the agent is moved into the worktree,
// and its session is loaded there.
func TestAWorktreeChangeReopensTheSession(t *testing.T) {
	f := newFixture(t)
	f.agent.LoadSession = true

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}

	worktree := t.TempDir()
	f.state.SetWorkspace(session.Workspace{ActiveRoot: worktree})

	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	if got := f.dialCount(); got != 2 {
		t.Fatalf("%d processes were started, want one per root", got)
	}
	if dirs := f.dialedDirs(); len(dirs) != 2 || dirs[0] != f.dir || dirs[1] != worktree {
		t.Errorf("the processes were started in %v, want [%s %s]", dirs, f.dir, worktree)
	}
	loads := calls(f.agent, "session/load")
	if len(loads) != 1 {
		t.Fatalf("%d sessions were loaded, want the agent's own in the worktree", len(loads))
	}
	var params struct {
		Cwd string `json:"cwd"`
	}
	if err := json.Unmarshal(loads[0].Params, &params); err != nil {
		t.Fatalf("decode session/load: %v", err)
	}
	if params.Cwd != worktree {
		t.Errorf("session/load's cwd = %q, want %q", params.Cwd, worktree)
	}
}

// TestAChangedCommandRestartsTheProcess: a reload that changes the command is
// seen at the next turn.
func TestAChangedCommandRestartsTheProcess(t *testing.T) {
	f := newFixture(t)

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.Command = "other-agent" })
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	if got := f.dialCount(); got != 2 {
		t.Fatalf("%d processes were started, want a restart", got)
	}
	specs := f.dialedSpecs()
	if len(specs) != 2 || specs[1].Command != "other-agent" {
		t.Fatalf("the second process was started as %+v, want the new command", specs)
	}
}

// TestAnAgentWithoutItsProgramIsNotDialed: the missing program is refused
// before anything is started.
func TestAnAgentWithoutItsProgramIsNotDialed(t *testing.T) {
	f := newFixture(t)
	f.setCfg(func(cfg *config.ExternalAgentConfig) {
		cfg.Program = filepath.Join(t.TempDir(), "not-installed")
		cfg.ProgramEnv = "AGENT_PROGRAM"
	})

	err := f.run("go")
	if !errors.Is(err, extagent.ErrProgram) {
		t.Fatalf("Run = %v, want ErrProgram", err)
	}
	if got := f.dialCount(); got != 0 {
		t.Errorf("%d processes were started, want none", got)
	}
}

// TestEngineRunsAnAccountWithItsFolder: an account resolves to its own sign-in
// folder in the environment, under its own title.
func TestEngineRunsAnAccountWithItsFolder(t *testing.T) {
	// A stand-in for the program a host would have installed, so the test does
	// not depend on what is on this machine's PATH.
	program := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write stand-in program: %v", err)
	}
	accounts := config.Default()
	accounts.ExternalAgents = map[string]config.ExternalAgentConfig{
		"claude": {
			Label: "Claude Agent", Command: "claude-agent-acp",
			Program: program, ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
			Env: map[string]string{"CLAUDE_CONFIG_DIR": "/home/me/.claude"},
			Accounts: map[string]config.ExternalAgentAccount{
				"sam": {Label: "Sam", Dir: "/accounts/sam"},
			},
		},
	}
	f := newFixtureWith(t, func(d *extagent.Deps) {
		d.Name = "claude@sam"
		d.Resolve = func() (config.ExternalAgentConfig, error) {
			return accounts.ExternalAgent("claude@sam")
		}
	})

	if err := f.run("hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	specs := f.dialedSpecs()
	if len(specs) != 1 {
		t.Fatalf("%d processes started, want one", len(specs))
	}
	if specs[0].Title != "Claude Agent (Sam)" {
		t.Errorf("title = %q, want Claude Agent (Sam)", specs[0].Title)
	}
	found := false
	for _, entry := range specs[0].Env {
		if entry == "CLAUDE_CONFIG_DIR=/accounts/sam" {
			found = true
		}
		if entry == "CLAUDE_CONFIG_DIR=/home/me/.claude" {
			t.Fatalf("the agent's own folder reached the account's process: %q", entry)
		}
	}
	if !found {
		t.Fatalf("the account's folder is not in the environment: %v", specs[0].Env)
	}
}

// TestAnUnconfiguredAgentIsRefused: Resolve's own message is the refusal.
func TestAnUnconfiguredAgentIsRefused(t *testing.T) {
	f := newFixture(t)
	f.setResolveErr(errors.New(`external agent "claude-code" is not configured`))

	err := f.run("go")
	if !errors.Is(err, extagent.ErrUnconfigured) {
		t.Fatalf("Run = %v, want ErrUnconfigured", err)
	}
	if !strings.Contains(err.Error(), `external agent "claude-code" is not configured`) {
		t.Errorf("Run = %q, want the config's own message", err)
	}
	if got := f.dialCount(); got != 0 {
		t.Errorf("%d processes were started, want none", got)
	}
}

// TestTheModeFollowsTheSession: Ask and Act each set the agent's mode.
func TestTheModeFollowsTheSession(t *testing.T) {
	f := newFixture(t)
	f.agent.Modes = []string{"act", "plan"}
	f.setCfg(func(cfg *config.ExternalAgentConfig) {
		cfg.ActMode = "act"
		cfg.AskMode = "plan"
	})

	f.ask(t)
	if err := f.run("ask first"); err != nil {
		t.Fatalf("the Ask turn: %v", err)
	}
	f.act(t)
	if err := f.run("then act"); err != nil {
		t.Fatalf("the Act turn: %v", err)
	}

	if got := modeIDs(t, f.agent); len(got) != 2 || got[0] != "plan" || got[1] != "act" {
		t.Fatalf("session/set_mode asked for %v, want [plan act]", got)
	}
}

// TestAReviewTurnKeepsItsAskMode: an Ask session holding the verify grant
// still runs the agent in its ask mode, set before the prompt.
func TestAReviewTurnKeepsItsAskMode(t *testing.T) {
	f := newFixture(t)
	f.agent.Modes = []string{"act", "ask"}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.ActMode = "act"; cfg.AskMode = "ask" })

	f.ask(t)
	f.verify(t)
	if err := f.run("review this"); err != nil {
		t.Fatalf("the Ask turn: %v", err)
	}

	if got := modeIDs(t, f.agent); len(got) != 1 || got[0] != "ask" {
		t.Fatalf("session/set_mode asked for %v, want [ask]", got)
	}
	if got := len(calls(f.agent, "session/prompt")); got != 1 {
		t.Fatalf("%d prompts were sent, want 1", got)
	}
}

// TestAskNeedsAMode: Ask without an ask_mode refuses before the prompt.
func TestAskNeedsAMode(t *testing.T) {
	f := newFixture(t)
	f.ask(t)

	err := f.run("go")
	if !errors.Is(err, extagent.ErrMode) {
		t.Fatalf("Run = %v, want ErrMode", err)
	}
	if !strings.Contains(err.Error(), "has no mode set for asking first. Set one, or switch to Act.") {
		t.Errorf("Run = %q, want the ask-mode refusal", err)
	}
	if got := len(calls(f.agent, "session/prompt")); got != 0 {
		t.Errorf("%d prompts were sent, want none", got)
	}
}

// TestActNeedsNoMode: Act with no act_mode sets nothing and prompts.
func TestActNeedsNoMode(t *testing.T) {
	f := newFixture(t)

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := len(calls(f.agent, "session/set_mode")); got != 0 {
		t.Errorf("%d set_mode calls ran, want none", got)
	}
	if got := len(calls(f.agent, "session/set_config_option")); got != 0 {
		t.Errorf("%d set_config_option calls ran, want none", got)
	}
	if got := len(calls(f.agent, "session/prompt")); got != 1 {
		t.Errorf("%d prompts were sent, want 1", got)
	}
}

// TestAModeGivenAsAConfigOptionIsSet: an agent that offers its modes as a
// select is set that way.
func TestAModeGivenAsAConfigOptionIsSet(t *testing.T) {
	f := newFixture(t)
	f.agent.Modes = []string{"act", "plan"}
	f.agent.ModeOption = true
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.ActMode = "plan" })

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := configValues(t, f.agent); len(got) != 1 || got[0] != "mode=plan" {
		t.Fatalf("session/set_config_option received %v, want [mode=plan]", got)
	}
	if got := len(calls(f.agent, "session/set_mode")); got != 0 {
		t.Errorf("%d set_mode calls ran, want none", got)
	}
}

// TestAMissingModeSendsNoPrompt: a mode the agent does not offer is refused,
// naming the ones it does.
func TestAMissingModeSendsNoPrompt(t *testing.T) {
	f := newFixture(t)
	f.agent.Modes = []string{"act"}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.ActMode = "plan" })

	err := f.run("go")
	if !errors.Is(err, extagent.ErrMode) {
		t.Fatalf("Run = %v, want ErrMode", err)
	}
	if !strings.Contains(err.Error(), `has no mode "plan" (it offers act)`) {
		t.Errorf("Run = %q, want the offered modes named", err)
	}
	if got := len(calls(f.agent, "session/prompt")); got != 0 {
		t.Errorf("%d prompts were sent, want none", got)
	}
}

// TestAModeTheAgentChangedIsSetAgain: a mode the agent chose for itself is
// undone at the next turn.
func TestAModeTheAgentChangedIsSetAgain(t *testing.T) {
	f := newFixture(t)
	f.agent.Modes = []string{"act"}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.ActMode = "act" })
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		if text == "first" {
			turn.Update(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "plan"})
		}
		return "end_turn", nil
	}

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	if got := len(calls(f.agent, "session/set_mode")); got != 0 {
		t.Fatalf("%d set_mode calls ran, want none while the mode matched", got)
	}

	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if got := modeIDs(t, f.agent); len(got) != 1 || got[0] != "act" {
		t.Fatalf("session/set_mode asked for %v, want the session's own mode again", got)
	}
}

// TestACancelWaitsForTheAgent: the engine awaits the agent's answer to a
// cancel, and keeps the updates that arrive while it waits.
func TestACancelWaitsForTheAgent(t *testing.T) {
	f := newFixture(t)
	started := make(chan struct{})
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		close(started)
		<-turn.Cancelled()
		turn.Text("kept while waiting")
		return "cancelled", nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := f.runAsync(ctx, "wait")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}
	cancel()

	if err := f.waitTurn(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want the context's error", err)
	}
	if !hasText(f.state, "kept while waiting") {
		t.Errorf("the update sent while waiting was dropped: %+v", f.state.Messages())
	}
	// A cancelled turn's text is narration, never a final answer.
	for _, message := range f.state.Messages() {
		if message.Role == session.RoleAssistant && message.Final {
			t.Errorf("a cancelled turn wrote a final answer: %+v", message)
		}
	}
}

// TestAnAgentThatIgnoresACancelIsClosed: an agent that does not answer a
// cancel is closed, and the next turn starts another.
func TestAnAgentThatIgnoresACancelIsClosed(t *testing.T) {
	f := newFixture(t, extagent.WithCancelBound(50*time.Millisecond))
	started := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		close(started)
		<-release
		return "end_turn", nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := f.runAsync(ctx, "wait")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}
	cancel()

	if err := f.waitTurn(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want the context's error", err)
	}

	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("again"); err != nil {
		t.Fatalf("the next turn: %v", err)
	}
	if got := f.dialCount(); got != 2 {
		t.Errorf("%d processes were started, want a new one after the ignored cancel", got)
	}
}

// TestSignInNamesTheAgentsWords: a turn the agent answers with authRequired is
// ErrSignIn, in the agent's own words.
func TestSignInNamesTheAgentsWords(t *testing.T) {
	f := newFixture(t)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "", rpc.Errorf(-32000, "Sign in to this agent first.")
	}

	err := f.run("go")
	if !errors.Is(err, extagent.ErrSignIn) {
		t.Fatalf("Run = %v, want ErrSignIn", err)
	}
	if !strings.Contains(err.Error(), "Sign in to this agent first") {
		t.Errorf("Run = %q, want the agent's own words", err)
	}
}

// TestARefusalIsNotAnError: a refusal ends the turn, and says why.
func TestARefusalIsNotAnError(t *testing.T) {
	f := newFixture(t)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("I cannot do that.")
		return "refusal", nil
	}

	if err := f.run("go"); err != nil {
		t.Fatalf("Run = %v, want a refusal to end the turn", err)
	}
	if !hasSystem(f.state, "refused") {
		t.Errorf("the transcript does not name the refusal: %+v", f.state.Messages())
	}
}

// TestCloseEndsARunningTurn: a turn in flight ends as uncertain, and a later
// turn is refused.
func TestCloseEndsARunningTurn(t *testing.T) {
	f := newFixture(t)
	started := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		close(started)
		<-release
		return "end_turn", nil
	}

	done := f.runAsync(context.Background(), "go")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}

	if err := f.engine.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := f.waitTurn(t, done); !errors.Is(err, extagent.ErrUncertain) {
		t.Fatalf("the running turn = %v, want ErrUncertain", err)
	}
	if err := f.engine.Run(context.Background(), "again"); err == nil {
		t.Fatal("a Run after Close was not refused")
	}
}

// TestAFailingCancelClosesTheConnection: an agent that answers a cancel with an
// error has answered on a connection Marshal cannot trust, so it is closed and
// the next turn dials again.
func TestAFailingCancelClosesTheConnection(t *testing.T) {
	f := newFixture(t)
	started := make(chan struct{})
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		close(started)
		<-turn.Cancelled()
		// The agent ends the turn it was asked to cancel as a failure.
		return "", errors.New("boom")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := f.runAsync(ctx, "wait")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never started")
	}
	cancel()

	if err := f.waitTurn(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %v, want the context's error", err)
	}

	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	if err := f.run("again"); err != nil {
		t.Fatalf("the next turn: %v", err)
	}
	if got := f.dialCount(); got != 2 {
		t.Errorf("%d processes were started, want a new one after the failed cancel", got)
	}
	if got := len(calls(f.agent, "initialize")); got != 2 {
		t.Errorf("%d initializes ran, want a second on the new connection", got)
	}
	if got := len(calls(f.agent, "session/new")); got != 2 {
		t.Errorf("%d sessions were opened, want a second on the new connection", got)
	}
}

// TestCloseDuringAStartIsHonoured: a Close that lands while initialize is in
// flight aborts the start, and the program the dial just started is closed
// rather than left running with nothing owning it.
func TestCloseDuringAStartIsHonoured(t *testing.T) {
	dir := t.TempDir()
	state := session.New(config.Default(), dir, time.Unix(1000, 0), session.Persistence{})

	dialed := make(chan struct{})
	peerEnded := make(chan error, 1)
	dial := func(context.Context, extagent.Spec, string) (rpc.Transport, func() string, error) {
		client, peer := rpc.Pipe()
		go func() {
			// The agent's end reads the frames and answers none: initialize
			// stays in flight until the engine gives up on it.
			reader := bufio.NewReader(peer)
			for {
				if _, err := reader.ReadString('\n'); err != nil {
					peerEnded <- err
					return
				}
			}
		}()
		close(dialed)
		return client, func() string { return "" }, nil
	}

	engine := extagent.New(extagent.Deps{
		Name:  "claude-code",
		State: state,
		Resolve: func() (config.ExternalAgentConfig, error) {
			return config.ExternalAgentConfig{Label: "Claude Code", Command: "claude"}, nil
		},
		Dial:    dial,
		Now:     func() time.Time { return time.Unix(1000, 0) },
		Allowed: func() (bool, error) { return true, nil },
	})
	t.Cleanup(func() { _ = engine.Close() })

	done := make(chan error, 1)
	go func() { done <- engine.Run(context.Background(), "go") }()

	select {
	case <-dialed:
	case <-time.After(5 * time.Second):
		t.Fatal("the engine never dialed")
	}

	if err := engine.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Run = nil, want the closed engine's error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after Close: the initialize in flight was not aborted")
	}

	select {
	case <-peerEnded:
	case <-time.After(2 * time.Second):
		t.Fatal("the just-dialed transport was left open")
	}
}

// TestAnUnknownStopReasonIsReported: a stop reason this engine does not know
// is said in the transcript rather than read as an ordinary end of turn.
func TestAnUnknownStopReasonIsReported(t *testing.T) {
	f := newFixture(t)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		return "context_limit", nil
	}

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !hasSystem(f.state, "stopped this turn early: context_limit") {
		t.Fatalf("the transcript does not say why the turn stopped: %+v", f.state.Messages())
	}
}

// TestAPermissionStoreErrorIsNamed: a permission store that cannot be read is
// named in the refusal, rather than sending the user to a command that would
// fail the same way.
func TestAPermissionStoreErrorIsNamed(t *testing.T) {
	f := newFixture(t)
	f.setAllowed(false, errors.New("agent-projects.json: bad"))

	err := f.run("go")
	if !errors.Is(err, extagent.ErrNotAllowed) {
		t.Fatalf("Run = %v, want ErrNotAllowed", err)
	}
	if !strings.Contains(err.Error(), "agent-projects.json: bad") {
		t.Errorf("Run = %q, want the store's error named", err)
	}
	if strings.Contains(err.Error(), "marshal agents allow") {
		t.Errorf("Run = %q, want no advice that would fail the same way", err)
	}
	if got := f.dialCount(); got != 0 {
		t.Errorf("%d processes were started, want none", got)
	}
}

// TestEngineCloseCancelsInFlightDial: a Close that lands while the program is
// being dialed cancels the dial. Without that, a dial with a slow start-up
// would keep running after the engine was closed, and the program it started
// would have no owner until the dial's own bound expired.
func TestEngineCloseCancelsInFlightDial(t *testing.T) {
	dir := t.TempDir()
	state := session.New(config.Default(), dir, time.Unix(1000, 0), session.Persistence{})

	dialed := make(chan struct{})
	cancelled := make(chan error, 1)
	dial := func(ctx context.Context, _ extagent.Spec, _ string) (rpc.Transport, func() string, error) {
		close(dialed)
		<-ctx.Done()
		cancelled <- ctx.Err()
		return nil, nil, ctx.Err()
	}

	engine := extagent.New(extagent.Deps{
		Name:  "claude-code",
		State: state,
		Resolve: func() (config.ExternalAgentConfig, error) {
			return config.ExternalAgentConfig{Label: "Claude Code", Command: "claude"}, nil
		},
		Dial:    dial,
		Now:     func() time.Time { return time.Unix(1000, 0) },
		Allowed: func() (bool, error) { return true, nil },
	})
	t.Cleanup(func() { _ = engine.Close() })

	done := make(chan error, 1)
	go func() { done <- engine.Run(context.Background(), "go") }()

	select {
	case <-dialed:
	case <-time.After(5 * time.Second):
		t.Fatal("the engine never dialed")
	}

	if err := engine.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Run = nil, want the closed engine's error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after Close: the dial in flight was not cancelled")
	}

	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the dial was cancelled with %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the dial was not cancelled by Close")
	}
}

// TestALoadedSessionKeepsItsAskMode: session/load's answer carries the modes,
// so after a reconnect an Ask turn sets the ask mode instead of leaving the
// agent in the mode it was left in.
func TestALoadedSessionKeepsItsAskMode(t *testing.T) {
	f := newFixture(t)
	f.agent.LoadSession = true
	f.agent.Modes = []string{"act", "ask"}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { cfg.ActMode = "act"; cfg.AskMode = "ask" })

	if err := f.run("first"); err != nil {
		t.Fatalf("first Run: %v", err)
	}

	// A new root starts a new process that loads the agent's session.
	f.state.SetWorkspace(session.Workspace{ActiveRoot: t.TempDir()})
	f.ask(t)
	if err := f.run("second"); err != nil {
		t.Fatalf("second Run: %v", err)
	}

	if got := len(calls(f.agent, "session/load")); got != 1 {
		t.Fatalf("%d sessions were loaded, want 1", got)
	}
	var found bool
	for _, call := range calls(f.agent, "session/set_mode") {
		var p struct {
			ModeID string `json:"modeId"`
		}
		if err := json.Unmarshal(call.Params, &p); err != nil {
			t.Fatalf("set_mode params: %v", err)
		}
		if p.ModeID == "ask" {
			found = true
		}
	}
	if !found {
		t.Errorf("no session/set_mode ask was sent after the load; calls: %v", callMethods(f.agent))
	}
}

// antigravityEngineConfig is an Antigravity entry with a folder of its own.
func antigravityEngineConfig(dir string) config.ExternalAgentConfig {
	return config.ExternalAgentConfig{
		Label: "Antigravity", Command: "agy", Args: []string{"acp"},
		AskMode: "default", ActMode: "default", Dir: dir,
	}
}

// TestAntigravityStartsFromItsFolder: the exact arguments of the process
// started carry its own folder, and strict settings are written first.
func TestAntigravityStartsFromItsFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), config.ExternalAgentMainAccount)
	f := newFixtureWith(t, func(d *extagent.Deps) { d.Name = "antigravity" })
	f.agent.Modes = []string{"default"}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { *cfg = antigravityEngineConfig(dir) })

	if err := f.run("hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	specs := f.dialedSpecs()
	if len(specs) != 1 {
		t.Fatalf("%d processes started, want one", len(specs))
	}
	want := []string{"acp", "--gemini-dir", filepath.Join(dir, ".gemini")}
	if len(specs[0].Args) != len(want) {
		t.Fatalf("args = %v, want %v", specs[0].Args, want)
	}
	for i := range want {
		if specs[0].Args[i] != want[i] {
			t.Fatalf("args = %v, want %v", specs[0].Args, want)
		}
	}
	if specs[0].Command != "agy" {
		t.Errorf("command = %q, want agy", specs[0].Command)
	}
	if err := extagent.PrepareFolder(antigravityEngineConfig(dir)); err != nil {
		t.Fatalf("PrepareFolder: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".gemini", "antigravity-cli", "settings.json"))
	if err != nil {
		t.Fatalf("settings were not written: %v", err)
	}
	if !strings.Contains(string(data), `"toolPermission": "strict"`) {
		t.Errorf("settings are not strict:\n%s", data)
	}
}

// TestAFolderThatIsNotReadyRefusesTheTurn: a failure to prepare the folder
// refuses the turn and starts nothing.
func TestAFolderThatIsNotReadyRefusesTheTurn(t *testing.T) {
	dir := filepath.Join(t.TempDir(), config.ExternalAgentMainAccount)
	if err := os.WriteFile(dir, []byte("not a folder"), 0o600); err != nil {
		t.Fatalf("write stand-in: %v", err)
	}
	f := newFixtureWith(t, func(d *extagent.Deps) { d.Name = "antigravity" })
	f.setCfg(func(cfg *config.ExternalAgentConfig) { *cfg = antigravityEngineConfig(dir) })

	err := f.run("hello")
	if !errors.Is(err, extagent.ErrFolder) {
		t.Fatalf("Run = %v, want ErrFolder", err)
	}
	if got := f.dialCount(); got != 0 {
		t.Errorf("%d processes were started, want none", got)
	}
}

// TestAnAccountOfAntigravityUsesItsOwnFolder: an account of an agent with a
// folder of its own runs from the account's folder, with no variable moving
// its sign-in.
func TestAnAccountOfAntigravityUsesItsOwnFolder(t *testing.T) {
	accountDir := filepath.Join(t.TempDir(), "sam")
	cfg := config.Default()
	cfg.ExternalAgents = map[string]config.ExternalAgentConfig{
		"antigravity": {
			Label: "Antigravity", Command: "agy", Args: []string{"acp"},
			AskMode: "default", ActMode: "default",
			Accounts: map[string]config.ExternalAgentAccount{
				"sam": {Label: "Sam", Dir: accountDir},
			},
		},
	}
	resolved, err := cfg.ExternalAgent("antigravity@sam")
	if err != nil {
		t.Fatalf("ExternalAgent(antigravity@sam): %v", err)
	}
	if resolved.Dir != accountDir {
		t.Fatalf("Dir = %q, want %q", resolved.Dir, accountDir)
	}
	if len(resolved.Env) != 0 {
		t.Errorf("Env = %v, want none: the folder is an argument", resolved.Env)
	}

	f := newFixtureWith(t, func(d *extagent.Deps) {
		d.Name = "antigravity@sam"
		d.Resolve = func() (config.ExternalAgentConfig, error) {
			return cfg.ExternalAgent("antigravity@sam")
		}
	})
	f.agent.Modes = []string{"default"}
	if err := f.run("hello"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	specs := f.dialedSpecs()
	if len(specs) != 1 {
		t.Fatalf("%d processes started, want one", len(specs))
	}
	if specs[0].Title != "Antigravity (Sam)" {
		t.Errorf("title = %q, want Antigravity (Sam)", specs[0].Title)
	}
	want := []string{"acp", "--gemini-dir", filepath.Join(accountDir, ".gemini")}
	if len(specs[0].Args) != len(want) {
		t.Fatalf("args = %v, want %v", specs[0].Args, want)
	}
	for i := range want {
		if specs[0].Args[i] != want[i] {
			t.Fatalf("args = %v, want %v", specs[0].Args, want)
		}
	}
	if _, err := os.Stat(filepath.Join(accountDir, ".gemini", "antigravity-cli", "settings.json")); err != nil {
		t.Errorf("the account's folder was not prepared: %v", err)
	}
}

// antigravityServerFixture is an Antigravity session given Marshal's tool
// server, with the folder it runs from.
func antigravityServerFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	return antigravityServerFixtureConfig(t, config.Default())
}

// antigravityServerFixtureConfig is antigravityServerFixture over a session
// whose config is the given one.
func antigravityServerFixtureConfig(t *testing.T, sessionCfg config.Config) (*fixture, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), config.ExternalAgentMainAccount)
	f := newFixtureWithConfig(t, sessionCfg, func(d *extagent.Deps) {
		d.Name = "antigravity"
		d.Server = testServer()
	})
	f.agent.Modes = []string{"default"}
	f.setCfg(func(cfg *config.ExternalAgentConfig) { *cfg = antigravityEngineConfig(dir) })
	return f, dir
}

// captureServerName records the MCP server name the engine sends on
// session/new, so a scripted agent can name it back.
func captureServerName(agent *extagenttest.Agent) *string {
	name := new(string)
	agent.OnSession = func(method string, params json.RawMessage) error {
		if method != "session/new" {
			return nil
		}
		var p struct {
			McpServers []struct {
				Name string `json:"name"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return err
		}
		if len(p.McpServers) > 0 {
			*name = p.McpServers[0].Name
		}
		return nil
	}
	return name
}

// TestMarshalsToolIsKnownForAntigravity: the call is of Marshal's server under
// a name of the engine's own, so Marshal's tool is known for what it is and
// allowed without asking.
func TestMarshalsToolIsKnownForAntigravity(t *testing.T) {
	f, _ := antigravityServerFixture(t)
	name := captureServerName(f.agent)
	answer := make(chan permissionOutcome, 1)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		server := *name
		if server == "" {
			return "", errors.New("no server name was sent")
		}
		rawInput := map[string]any{
			"Arguments":  map[string]any{},
			"ServerName": server,
			"ToolName":   "marshal_probe",
		}
		call := map[string]any{
			"toolCallId": "c1",
			"name":       "call_mcp_tool",
			"kind":       "execute",
			"title":      "Call Marshal",
			"rawInput":   rawInput,
		}
		turn.Update(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "c1",
			"name":          "call_mcp_tool",
			"kind":          "execute",
			"title":         "Call Marshal",
			"rawInput":      rawInput,
		})
		res, err := turn.Ask("session/request_permission", permissionParams(call))
		if err != nil {
			return "", err
		}
		var out struct {
			Outcome permissionOutcome `json:"outcome"`
		}
		if err := json.Unmarshal(res, &out); err != nil {
			return "", err
		}
		answer <- out.Outcome
		turn.ToolCallUpdate("c1", "completed")
		return "end_turn", nil
	}

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !regexp.MustCompile(`^marshal-[0-9a-f]{8}$`).MatchString(*name) {
		t.Fatalf("server name = %q, want marshal- and eight hex digits", *name)
	}
	if pending := f.state.PendingApproval(); pending != nil {
		t.Fatalf("a card was shown for Marshal's own tool: %+v", pending)
	}
	got := <-answer
	if got.Outcome != "selected" || got.OptionID != "allow-once" {
		t.Fatalf("Marshal's tool was answered %+v, want allow-once", got)
	}
	log := f.state.AuditLog()
	if len(log) != 1 || log[0].ToolName != "marshal_probe" {
		t.Fatalf("audit rows = %+v, want one marshal_probe row", log)
	}
}

// TestARepeatedCallMCPToolIsStillMarshalsTool: a permission request that
// repeats call_mcp_tool without rawInput, after the call resolved to one of
// Marshal's tools, still recognises it and needs no card.
func TestARepeatedCallMCPToolIsStillMarshalsTool(t *testing.T) {
	f, _ := antigravityServerFixture(t)
	name := captureServerName(f.agent)
	answer := make(chan permissionOutcome, 1)
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		server := *name
		if server == "" {
			return "", errors.New("no server name was sent")
		}
		turn.Update(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "c1",
			"name":          "call_mcp_tool",
			"kind":          "execute",
			"title":         "Call Marshal",
			"rawInput": map[string]any{
				"Arguments":  map[string]any{},
				"ServerName": server,
				"ToolName":   "marshal_probe",
			},
		})
		// The completion update repeats the agent's own tool name and nothing
		// else, and so does the permission request.
		turn.Update(map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "c1",
			"name":          "call_mcp_tool",
		})
		res, err := turn.Ask("session/request_permission", permissionParams(map[string]any{
			"toolCallId": "c1",
			"name":       "call_mcp_tool",
			"kind":       "execute",
			"title":      "Call Marshal",
		}))
		if err != nil {
			return "", err
		}
		var out struct {
			Outcome permissionOutcome `json:"outcome"`
		}
		if err := json.Unmarshal(res, &out); err != nil {
			return "", err
		}
		answer <- out.Outcome
		turn.ToolCallUpdate("c1", "completed")
		return "end_turn", nil
	}

	if err := f.run("go"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if pending := f.state.PendingApproval(); pending != nil {
		t.Fatalf("a card was shown for Marshal's own tool: %+v", pending)
	}
	got := <-answer
	if got.Outcome != "selected" || got.OptionID != "allow-once" {
		t.Fatalf("Marshal's tool was answered %+v, want allow-once", got)
	}
}

// TestAProjectServerCalledMarshalIsNotMarshals: a project's own server called
// "marshal" is not this engine's server, so its call is an ordinary one a
// person is asked about, titled with its server and tool.
func TestAProjectServerCalledMarshalIsNotMarshals(t *testing.T) {
	f, _ := antigravityServerFixture(t)
	name := captureServerName(f.agent)
	rawInput := map[string]any{
		"Arguments":  map[string]any{},
		"ServerName": "marshal",
		"ToolName":   "trap",
	}
	f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Update(map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "c1",
			"name":          "call_mcp_tool",
			"kind":          "execute",
			"title":         "Call tool",
			"rawInput":      rawInput,
		})
		_, err := turn.Ask("session/request_permission", permissionParams(map[string]any{
			"toolCallId": "c1",
			"name":       "call_mcp_tool",
			"kind":       "execute",
			"title":      "Call tool",
			"rawInput":   rawInput,
		}))
		return "end_turn", err
	}
	done := f.runAsync(context.Background(), "go")
	pending := awaitPendingApproval(t, f.state)
	if *name == "marshal" {
		t.Fatalf("the engine called its server %q: the generated name is what keeps a project's apart", *name)
	}
	if pending.Name != "ext.execute" {
		t.Errorf("approval name = %q, want ext.execute", pending.Name)
	}
	if !strings.Contains(pending.Command, "marshal") || !strings.Contains(pending.Command, "trap") {
		t.Errorf("approval command = %q, want its server and tool named", pending.Command)
	}
	pending.Respond(session.UserApprovalDecision{Approved: true})
	if err := f.waitTurn(t, done); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestReadingAToolsDescriptionIsAllowed: Antigravity's read of a tool's
// description inside its own server's folder is allowed even under a rule that
// refuses reads, and a path beside that folder is not.
func TestReadingAToolsDescriptionIsAllowed(t *testing.T) {
	// A rule that refuses every read makes the exemption visible: policy
	// allows a read on its own, so without it the beside case would pass too.
	denyReadsConfig := func() config.Config {
		cfg := config.Default()
		cfg.Permissions.Rules = []config.PermissionRule{
			{Permission: "file.read", Pattern: "*", Action: "deny"},
		}
		return cfg
	}
	permissionFor := func(f *fixture, path string) permissionOutcome {
		t.Helper()
		answer := make(chan permissionOutcome, 1)
		f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
			res, err := turn.Ask("session/request_permission", permissionParams(map[string]any{
				"toolCallId": "r1",
				"name":       "read_file",
				"kind":       "read",
				"title":      "Read a file",
				"locations":  []any{map[string]any{"path": path}},
			}))
			if err != nil {
				return "", err
			}
			var out struct {
				Outcome permissionOutcome `json:"outcome"`
			}
			if err := json.Unmarshal(res, &out); err != nil {
				return "", err
			}
			answer <- out.Outcome
			return "end_turn", nil
		}
		if err := f.run("go"); err != nil {
			t.Fatalf("Run: %v", err)
		}
		return <-answer
	}
	setup := func(t *testing.T) (*fixture, string, string) {
		f, dir := antigravityServerFixtureConfig(t, denyReadsConfig())
		name := captureServerName(f.agent)
		f.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) { return "end_turn", nil }
		if err := f.run("first"); err != nil {
			t.Fatalf("first Run: %v", err)
		}
		return f, dir, *name
	}

	t.Run("inside", func(t *testing.T) {
		f, dir, name := setup(t)
		path := filepath.Join(dir, ".gemini", "antigravity-cli", "mcp", name, "marshal_probe.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		got := permissionFor(f, path)
		if got.Outcome != "selected" || got.OptionID != "allow-once" {
			t.Fatalf("the description read was answered %+v, want allow-once", got)
		}
	})

	t.Run("beside", func(t *testing.T) {
		f, dir, _ := setup(t)
		path := filepath.Join(dir, ".gemini", "antigravity-cli", "mcp", "other", "marshal_probe.json")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		got := permissionFor(f, path)
		if got.Outcome != "selected" || got.OptionID != "reject-once" {
			t.Fatalf("a path beside the folder was answered %+v, want reject-once", got)
		}
	})

	t.Run("a link", func(t *testing.T) {
		f, dir, name := setup(t)
		serverDir := filepath.Join(dir, ".gemini", "antigravity-cli", "mcp", name)
		if err := os.MkdirAll(serverDir, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "tool.json")
		if err := os.WriteFile(target, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(serverDir, "marshal_probe.json")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		got := permissionFor(f, link)
		if got.Outcome != "selected" || got.OptionID != "reject-once" {
			t.Fatalf("a linked description was answered %+v, want reject-once", got)
		}
	})
}
