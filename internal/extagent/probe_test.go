package extagent_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/app/config"
	"marshal/internal/extagent"
	"marshal/internal/extagent/extagenttest"
)

// probeConfig is an agent a test can probe: the scripted agent is dialled in
// by the test, so its command only has to be a name.
func probeConfig() config.ExternalAgentConfig {
	return config.ExternalAgentConfig{Command: "scripted-agent"}
}

// probeWith tests an agent through a dial that records what it was given.
func probeWith(t *testing.T, name string, cfg config.ExternalAgentConfig, secrets []string, agent *extagenttest.Agent) (extagent.ProbeResult, extagent.Spec) {
	t.Helper()

	var spec extagent.Spec
	dial := func(ctx context.Context, s extagent.Spec, dir string) (rpc.Transport, func() string, error) {
		spec = s
		return agent.Dial(ctx, s, dir)
	}
	result, err := extagent.Probe(context.Background(), name, cfg, secrets, dial)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	return result, spec
}

// callMethods is the methods the agent was called with, in order.
func callMethods(agent *extagenttest.Agent) []string {
	calls := agent.Calls()
	methods := make([]string, 0, len(calls))
	for _, call := range calls {
		methods = append(methods, call.Method)
	}
	return methods
}

// sessionIDOf is the sessionId of the one call with the given method.
func sessionIDOf(t *testing.T, agent *extagenttest.Agent, method string) string {
	t.Helper()

	var id string
	for _, call := range agent.Calls() {
		if call.Method != method {
			continue
		}
		var p struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(call.Params, &p); err != nil {
			t.Fatalf("%s's params do not decode: %v", method, err)
		}
		id = p.SessionID
	}
	return id
}

// TestAProbeReportsModesAndVersion checks the result is the agent's own answer:
// what it says it is, where it was found, and the modes it offers.
func TestAProbeReportsModesAndVersion(t *testing.T) {
	agent := &extagenttest.Agent{Modes: []string{"ask", "act"}, LoadSession: true}

	result, _ := probeWith(t, "scripted", probeConfig(), nil, agent)

	if result.Name != "extagenttest" || result.Version != "1" {
		t.Errorf("the probe reports %q %q, want the agent's own name and version", result.Name, result.Version)
	}
	want := []extagent.Mode{{ID: "ask", Name: "ask"}, {ID: "act", Name: "act"}}
	if !slices.Equal(result.Modes, want) {
		t.Errorf("the probe reports modes %v, want %v", result.Modes, want)
	}
	if !result.LoadSession {
		t.Error("the probe does not report that the agent can load a session")
	}
	if result.Error != "" || result.NeedsSignIn {
		t.Errorf("the probe reports failure %q (sign-in %v) for an agent that answered", result.Error, result.NeedsSignIn)
	}
}

// TestAProbeReportsModesFromAConfigOption checks an agent that offers its modes
// as a select is reported the same way as one that offers them itself.
func TestAProbeReportsModesFromAConfigOption(t *testing.T) {
	agent := &extagenttest.Agent{Modes: []string{"plan", "build"}, ModeOption: true}

	result, _ := probeWith(t, "scripted", probeConfig(), nil, agent)

	want := []extagent.Mode{{ID: "plan", Name: "plan"}, {ID: "build", Name: "build"}}
	if !slices.Equal(result.Modes, want) {
		t.Errorf("the probe reports modes %v, want %v", result.Modes, want)
	}
}

// TestAProbePassesSecrets checks the secrets are in the agent's environment,
// after what the config gives it and before the variable that names the
// agent's own program — where the engine puts it.
func TestAProbePassesSecrets(t *testing.T) {
	program, err := os.Executable()
	if err != nil {
		t.Fatalf("the test binary's path: %v", err)
	}

	cfg := probeConfig()
	cfg.Program = program
	cfg.ProgramEnv = "PROBE_PROGRAM_PATH"

	const secret = "PROBE_TOKEN=s3cret"
	result, spec := probeWith(t, "scripted", cfg, []string{secret}, &extagenttest.Agent{})

	if result.ProgramPath != program {
		t.Errorf("the probe reports the program %q, want %q", result.ProgramPath, program)
	}
	if !slices.Contains(spec.Env, secret) {
		t.Fatalf("the agent's environment holds no %q: %v", secret, spec.Env)
	}
	at := slices.Index(spec.Env, secret)
	programVar := cfg.ProgramEnv + "=" + program
	if len(spec.Env) == 0 || spec.Env[len(spec.Env)-1] != programVar {
		t.Errorf("the program's own path is not the last variable in %v", spec.Env)
	}
	if at >= len(spec.Env)-1 {
		t.Errorf("the secret goes after the program's own path: %v", spec.Env)
	}
}

// TestAProbeNamesMissingVariables checks the probe names the env_pass
// variables this process does not have, and only those.
func TestAProbeNamesMissingVariables(t *testing.T) {
	const set = "PROBE_ENV_SET_FOR_TEST"
	const unset = "PROBE_ENV_NOT_SET_FOR_TEST"

	t.Setenv(set, "value")
	was, had := os.LookupEnv(unset)
	if err := os.Unsetenv(unset); err != nil {
		t.Fatalf("unset %s: %v", unset, err)
	}
	t.Cleanup(func() {
		if had {
			_ = os.Setenv(unset, was)
		}
	})

	cfg := probeConfig()
	cfg.EnvPass = []string{set, unset}

	result, _ := probeWith(t, "scripted", cfg, nil, &extagenttest.Agent{})

	if want := []string{unset}; !slices.Equal(result.MissingEnv, want) {
		t.Errorf("the probe names %v as missing, want %v", result.MissingEnv, want)
	}
}

// TestAProbeSendsNoPrompt checks a probe opens a session and stops there: a
// test of an agent does not pay for a turn.
func TestAProbeSendsNoPrompt(t *testing.T) {
	agent := &extagenttest.Agent{Turn: func(turn *extagenttest.Turn, text string) (string, error) {
		t.Errorf("a probe sent a prompt: %q", text)
		return "end_turn", nil
	}}

	probeWith(t, "scripted", probeConfig(), nil, agent)

	if methods := callMethods(agent); slices.Contains(methods, "session/prompt") {
		t.Errorf("a probe sent session/prompt: %v", methods)
	}
	if !slices.Contains(callMethods(agent), "session/new") {
		t.Error("a probe opened no session")
	}
}

// TestAProbeDeletesItsSession checks an agent that offers session/delete has
// its session deleted, not closed.
func TestAProbeDeletesItsSession(t *testing.T) {
	agent := &extagenttest.Agent{Capabilities: map[string]bool{"delete": true}}

	probeWith(t, "scripted", probeConfig(), nil, agent)

	methods := callMethods(agent)
	if !slices.Contains(methods, "session/delete") {
		t.Errorf("a probe of an agent that deletes left no session/delete: %v", methods)
	}
	if slices.Contains(methods, "session/close") {
		t.Errorf("a probe deleted and closed its session: %v", methods)
	}
	if id := sessionIDOf(t, agent, "session/delete"); id == "" {
		t.Error("session/delete named no session")
	}
}

// TestAProbeClosesWhenItCannotDelete checks an agent that cannot delete has
// its session closed instead.
func TestAProbeClosesWhenItCannotDelete(t *testing.T) {
	agent := &extagenttest.Agent{Capabilities: map[string]bool{"close": true}}

	probeWith(t, "scripted", probeConfig(), nil, agent)

	methods := callMethods(agent)
	if !slices.Contains(methods, "session/close") {
		t.Errorf("a probe of an agent that only closes left no session/close: %v", methods)
	}
	if slices.Contains(methods, "session/delete") {
		t.Errorf("a probe deleted a session its agent cannot delete: %v", methods)
	}
	if id := sessionIDOf(t, agent, "session/close"); id == "" {
		t.Error("session/close named no session")
	}
}

// TestAProbeReportsSignIn checks an agent that wants its user to sign in first
// is reported as such, in its own words, and not as a failure.
func TestAProbeReportsSignIn(t *testing.T) {
	agent := &extagenttest.Agent{NeedsSignIn: true}

	result, _ := probeWith(t, "scripted", probeConfig(), nil, agent)

	if !result.NeedsSignIn {
		t.Fatalf("the probe does not report the sign-in: %q", result.Error)
	}
	if !strings.Contains(result.Error, "Sign in to this agent first") {
		t.Errorf("the probe reports %q, want the agent's own words", result.Error)
	}
}

// TestAProbeReportsAMissingProgram checks a missing program is the result's
// error, and that nothing is started.
func TestAProbeReportsAMissingProgram(t *testing.T) {
	dialled := false
	dial := func(context.Context, extagent.Spec, string) (rpc.Transport, func() string, error) {
		dialled = true
		return nil, nil, nil
	}
	cfg := config.ExternalAgentConfig{Command: "scripted-agent", Program: "marshal-probe-no-such-program"}

	result, err := extagent.Probe(context.Background(), "scripted", cfg, nil, dial)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}

	if dialled {
		t.Error("a probe dialled an agent whose program is not installed")
	}
	if result.ProgramPath != "" {
		t.Errorf("the probe reports the missing program as found at %q", result.ProgramPath)
	}
	if !strings.Contains(result.Error, "marshal-probe-no-such-program") || !strings.Contains(result.Error, "not installed") {
		t.Errorf("the probe reports %q, want the missing program named", result.Error)
	}
}

// hanging is a transport whose agent never answers: only its Close ends it.
type hanging struct {
	done chan struct{}
	once sync.Once
}

func newHanging() *hanging { return &hanging{done: make(chan struct{})} }

func (h *hanging) Send([]byte) error { return nil }

func (h *hanging) Recv() ([]byte, error) {
	<-h.done
	return nil, io.EOF
}

func (h *hanging) Close() error {
	h.once.Do(func() { close(h.done) })
	return nil
}

// TestAProbeThatHangsIsBounded checks a probe of an agent that never answers
// ends at its bound, with the sentence a user reads, rather than waiting out
// the 45 seconds a person would.
func TestAProbeThatHangsIsBounded(t *testing.T) {
	restore := extagent.SetProbeBoundsForTest(150*time.Millisecond, 500*time.Millisecond)
	defer restore()

	dial := func(context.Context, extagent.Spec, string) (rpc.Transport, func() string, error) {
		return newHanging(), nil, nil
	}

	started := time.Now()
	result, err := extagent.Probe(context.Background(), "hanging", config.ExternalAgentConfig{Command: "hangs"}, nil, dial)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}

	if want := "hanging did not answer within 0.15 seconds"; result.Error != want {
		t.Errorf("the probe reports %q, want %q", result.Error, want)
	}
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Errorf("a probe that ran out took %v", elapsed)
	}
}

// TestAProbeLeavesNoDirectory checks the directory a probe made for the agent
// is gone when it answers, whatever the agent said.
func TestAProbeLeavesNoDirectory(t *testing.T) {
	agent := &extagenttest.Agent{NeedsSignIn: true}

	var dir string
	dial := func(ctx context.Context, spec extagent.Spec, d string) (rpc.Transport, func() string, error) {
		dir = d
		return agent.Dial(ctx, spec, d)
	}
	if _, err := extagent.Probe(context.Background(), "scripted", probeConfig(), nil, dial); err != nil {
		t.Fatalf("Probe: %v", err)
	}

	if dir == "" {
		t.Fatal("the probe dialled no directory")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the probe's directory %q is still there: %v", dir, err)
	}
}

// TestAProbeRunsInAnEmptyDirectory checks the agent is started in a directory
// of its own, empty, and opens its session there.
func TestAProbeRunsInAnEmptyDirectory(t *testing.T) {
	agent := &extagenttest.Agent{}

	var dir string
	dial := func(ctx context.Context, spec extagent.Spec, d string) (rpc.Transport, func() string, error) {
		dir = d
		entries, err := os.ReadDir(d)
		if err != nil {
			t.Errorf("the probe's directory: %v", err)
		}
		if len(entries) != 0 {
			t.Errorf("the probe runs in a directory holding %d entries", len(entries))
		}
		return agent.Dial(ctx, spec, d)
	}
	if _, err := extagent.Probe(context.Background(), "scripted", probeConfig(), nil, dial); err != nil {
		t.Fatalf("Probe: %v", err)
	}

	var cwd string
	for _, call := range agent.Calls() {
		if call.Method != "session/new" {
			continue
		}
		var p struct {
			Cwd string `json:"cwd"`
		}
		if err := json.Unmarshal(call.Params, &p); err != nil {
			t.Fatalf("session/new's params do not decode: %v", err)
		}
		cwd = p.Cwd
	}
	if cwd != dir {
		t.Errorf("the session was opened in %q, want the probe's directory %q", cwd, dir)
	}
	if !strings.HasPrefix(dir, os.TempDir()) {
		t.Errorf("the probe's directory %q is not under %q", dir, os.TempDir())
	}
}
