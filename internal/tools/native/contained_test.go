package native

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
	"marshal/internal/worktree"
)

// containingTestRunner is a runner that can contain (or says it can) and
// records every request it receives.
type containingTestRunner struct {
	mu     sync.Mutex
	can    bool
	refuse bool
	result CommandResult
	runErr error
	reqs   []CommandRequest
}

func (r *containingTestRunner) CanContain(string) bool { return r.can }

func (r *containingTestRunner) CaptureCommandEnvironment(dir string) ([]string, map[string]string, error) {
	return []string{"PATH=/fixture/bin", "PWD=" + dir}, map[string]string{"PATH": "/fixture/bin", "PWD": dir}, nil
}

func (r *containingTestRunner) Run(ctx context.Context, req CommandRequest) (CommandResult, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	if r.refuse && req.Contain != nil {
		return CommandResult{}, ErrCannotContain
	}
	if req.OnStart != nil {
		req.OnStart(4242)
	}
	if req.Stdout != nil && r.result.Stdout != "" {
		req.Stdout.Write([]byte(r.result.Stdout))
	}
	if req.Stderr != nil && r.result.Stderr != "" {
		req.Stderr.Write([]byte(r.result.Stderr))
	}
	return r.result, r.runErr
}

func (r *containingTestRunner) requests() []CommandRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]CommandRequest(nil), r.reqs...)
}

type containedFixture struct {
	root       string
	state      *session.State
	runner     *containingTestRunner
	jobs       *JobManager
	authorizer *policy.Authorizer
	reg        *registry.Registry
	tool       registry.Tool
}

func newContainedFixture(t *testing.T, runner *containingTestRunner, mode interaction.Mode, verify bool) *containedFixture {
	t.Helper()
	root := t.TempDir()
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = nil
	state := session.New(cfg, root, time.Unix(100, 0), session.Persistence{})
	if _, err := state.ApplyInteraction(interaction.Patch{Mode: &mode, Verify: &verify}); err != nil {
		t.Fatalf("ApplyInteraction: %v", err)
	}
	authorizer := policy.NewAuthorizer(policy.NewEngine(&cfg, nil), state.InteractionAuthority())
	jobs := newTestCommandService(t, runner, root, state, nil)
	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:    root,
		CommandRunner:    runner,
		JobManager:       jobs,
		SessionState:     state,
		Config:           cfg,
		CommandAdmission: authorizer.BeginCommand,
		SetupAuthorizer:  authorizer,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	tool, ok := reg.Lookup("shell.run")
	if !ok {
		t.Fatal("shell.run is not registered")
	}
	return &containedFixture{root: root, state: state, runner: runner, jobs: jobs, authorizer: authorizer, reg: reg, tool: tool}
}

func (f *containedFixture) invoke(t *testing.T, command string, extraArgs string) (registry.ToolResult, error) {
	t.Helper()
	args := `{"command":"` + command + `"` + extraArgs + `}`
	facts, err := f.tool.PrepareCommand(context.Background(), registry.ToolCall{
		ID: "inv-contained", Name: "shell.run", Args: []byte(args),
	})
	if err != nil {
		t.Fatalf("PrepareCommand: %v", err)
	}
	proof, ev, err := f.authorizer.Evaluate(context.Background(), policy.Call{
		InvocationID: "inv-contained", ToolName: "shell.run", Shell: &facts,
	})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if ev.Decision != policy.DecisionAllow || !ev.Contained {
		t.Fatalf("evaluation = %s (contained=%v, reasons=%+v), want allow contained", ev.Decision, ev.Contained, ev.Reasons)
	}
	return f.tool.Handler(policy.WithAuthorization(context.Background(), proof), registry.ToolCall{
		ID: "inv-contained", Name: "shell.run", Args: []byte(args),
	})
}

// TestContainedCommandNeverRunsOutside: a runner that says it can contain and
// then refuses answers ErrCannotContain; the command is never run uncontained.
func TestContainedCommandNeverRunsOutside(t *testing.T) {
	runner := &containingTestRunner{can: true, refuse: true}
	f := newContainedFixture(t, runner, interaction.ModeAsk, true)
	_, err := f.invoke(t, "sed -i s/a/b/ f.go", "")
	if !errors.Is(err, ErrCannotContain) {
		t.Fatalf("err = %v, want ErrCannotContain", err)
	}
	reqs := runner.requests()
	if len(reqs) != 1 {
		t.Fatalf("runner requests = %d, want exactly 1 contained attempt", len(reqs))
	}
	if reqs[0].Contain == nil {
		t.Fatal("the command was launched outside the sandbox")
	}
}

// TestContainedResultSaysSo: a contained command's result says it ran in the
// throwaway sandbox, and a settled background job says so too.
func TestContainedResultSaysSo(t *testing.T) {
	runner := &containingTestRunner{
		can: true,
		result: CommandResult{
			Stdout: "ok\n",
			Meta:   registry.SandboxMeta{Backend: "throwaway", Enabled: true, NetworkIsolated: true, FilesystemIsolated: true},
		},
	}
	f := newContainedFixture(t, runner, interaction.ModeAsk, true)
	res, err := f.invoke(t, "sed -i s/a/b/ f.go", "")
	if err != nil {
		t.Fatalf("shell.run: %v", err)
	}
	if !strings.Contains(res.Content, containedResultNote) {
		t.Fatalf("contained result = %q, want the contained note", res.Content)
	}

	// A background job's settled result carries the same note.
	settled := make(chan string, 1)
	f.jobs.SetOnExit(func(info JobInfo, ran time.Duration, output string) error {
		settled <- output
		return nil
	})
	if _, err := f.invoke(t, "sed -i s/a/b/ f.go", `,"background":true`); err != nil {
		t.Fatalf("background shell.run: %v", err)
	}
	select {
	case output := <-settled:
		if !strings.Contains(output, containedResultNote) {
			t.Fatalf("background settled output = %q, want the contained note", output)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the background job did not settle")
	}
}

// TestContainedOutputCarriesNote: a contained background job read through
// JobManager.Output (await and peek) carries the contained note too.
func TestContainedOutputCarriesNote(t *testing.T) {
	runner := &containingTestRunner{
		can: true,
		result: CommandResult{
			Stdout: "ok\n",
			Meta:   registry.SandboxMeta{Backend: "throwaway", Enabled: true, NetworkIsolated: true, FilesystemIsolated: true},
		},
	}
	f := newContainedFixture(t, runner, interaction.ModeAsk, true)
	settled := make(chan struct{}, 1)
	f.jobs.SetOnExit(func(JobInfo, time.Duration, string) error {
		settled <- struct{}{}
		return nil
	})
	res, err := f.invoke(t, "sed -i s/a/b/ f.go", `,"background":true`)
	if err != nil {
		t.Fatalf("background shell.run: %v", err)
	}
	var jobID string
	for _, line := range strings.Split(res.Content, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "job_id: "); ok {
			jobID = v
		}
	}
	if jobID == "" {
		t.Fatalf("no job id in %q", res.Content)
	}
	select {
	case <-settled:
	case <-time.After(5 * time.Second):
		t.Fatal("the background job did not settle")
	}
	_, output, err := f.jobs.Output(jobID, 100)
	if err != nil {
		t.Fatalf("Output: %v", err)
	}
	if !strings.Contains(output, containedResultNote) {
		t.Fatalf("background Output = %q, want the contained note", output)
	}
}

// TestAdmittedVerifyCommandWritesNothingIntoCheckout: an admitted verify
// command prepares containment facts but leaves the checkout untouched; the
// ignored ui-shots folder is created only for a command that runs contained.
func TestAdmittedVerifyCommandWritesNothingIntoCheckout(t *testing.T) {
	runner := &containingTestRunner{can: true}
	f := newContainedFixture(t, runner, interaction.ModeAsk, true)
	if err := os.WriteFile(filepath.Join(f.root, ".gitignore"), []byte(".marshal/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	args := `{"command":"go test ./x"}`
	facts, err := f.tool.PrepareCommand(context.Background(), registry.ToolCall{
		ID: "inv-admitted", Name: "shell.run", Args: []byte(args),
	})
	if err != nil {
		t.Fatalf("PrepareCommand: %v", err)
	}
	proof, ev, err := f.authorizer.Evaluate(context.Background(), policy.Call{
		InvocationID: "inv-admitted", ToolName: "shell.run", Shell: &facts,
	})
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if ev.Decision != policy.DecisionAllow || ev.Contained {
		t.Fatalf("evaluation = %s (contained=%v), want an uncontained allow", ev.Decision, ev.Contained)
	}
	if _, err := f.tool.Handler(policy.WithAuthorization(context.Background(), proof), registry.ToolCall{
		ID: "inv-admitted", Name: "shell.run", Args: []byte(args),
	}); err != nil {
		t.Fatalf("shell.run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.root, ".marshal", "ui-shots")); !os.IsNotExist(err) {
		t.Fatalf("ui-shots was created for an uncontained command: %v", err)
	}
}

// TestActIsNeverContained: an Act session's prepared facts never ask for the
// sandbox, even when the runner could contain.
func TestActIsNeverContained(t *testing.T) {
	runner := &containingTestRunner{can: true}
	f := newContainedFixture(t, runner, interaction.ModeAct, true)
	facts, err := f.tool.PrepareCommand(context.Background(), registry.ToolCall{
		ID: "inv-act", Name: "shell.run", Args: []byte(`{"command":"sed -i s/a/b/ f.go"}`),
	})
	if err != nil {
		t.Fatalf("PrepareCommand: %v", err)
	}
	if facts.Contain {
		t.Fatal("Act prepared a contained command")
	}
}

// TestSetupHookRefusalStaysUncontained: a setup hook the verify grant refuses
// is refused with today's verify answer, not offered the throwaway sandbox
// (whose changes would be discarded, leaving the fresh worktree unset up).
func TestSetupHookRefusalStaysUncontained(t *testing.T) {
	runner := &containingTestRunner{can: true}
	f := newContainedFixture(t, runner, interaction.ModeAsk, true)
	plan := worktree.SetupPlan{Hooks: []config.WorktreeSetupHook{
		{Command: "sed -i s/a/b/ f.go", TimeoutSeconds: 30},
	}}
	warnings, err := RunSetupPlan(context.Background(), plan, f.reg, f.authorizer, f.jobs, nil)
	if err == nil {
		t.Fatalf("RunSetupPlan = nil, want the verify refusal (warnings %v)", warnings)
	}
	if errors.Is(err, ErrCannotContain) {
		t.Fatalf("setup hook failed with ErrCannotContain instead of the verify refusal: %v", err)
	}
	if !strings.Contains(err.Error(), "was not run") {
		t.Fatalf("err = %v, want a refusal that names the hook", err)
	}
	if got := len(runner.requests()); got != 0 {
		t.Fatalf("runner requests = %d, want none: a refused hook launches nothing", got)
	}
}

// TestExecRunnerRefusesContain: the default runner cannot contain and starts
// nothing for a contained request.
func TestExecRunnerRefusesContain(t *testing.T) {
	_, err := execRunner{}.Run(context.Background(), CommandRequest{
		Command: "echo hi",
		Dir:     t.TempDir(),
		Contain: &Containment{Workspace: t.TempDir()},
	})
	if !errors.Is(err, ErrCannotContain) {
		t.Fatalf("err = %v, want ErrCannotContain", err)
	}
}
