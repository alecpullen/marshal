package extagent

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/app/config"
	"marshal/internal/redact"
)

func TestEnvironmentPassesOnlyTheList(t *testing.T) {
	const key = "ANTHROPIC_API_KEY"
	// A factory worker runs this repository's tests with the variable set.
	t.Setenv(agentEnvVar, "")
	t.Setenv(key, "sk-ant-a-key-marshal-keeps-for-itself")
	t.Setenv("MARSHAL_DATA_DIR", t.TempDir())

	env := Environment(config.ExternalAgentConfig{}, os.LookupEnv)
	allowed := make(map[string]bool, len(inheritedEnv))
	for _, name := range inheritedEnv {
		allowed[name] = true
	}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if !allowed[name] {
			t.Errorf("Environment passed %q, which is not on the list", entry)
		}
		if strings.HasPrefix(entry, key+"=") || strings.HasPrefix(entry, "MARSHAL_DATA_DIR=") {
			t.Errorf("Environment passed %q", entry)
		}
	}
	if want := "PATH=" + os.Getenv("PATH"); !slices.Contains(env, want) {
		t.Errorf("Environment does not pass %q; it answered %q", want, env)
	}

	// Both are passed once EnvPass names them.
	named := Environment(config.ExternalAgentConfig{EnvPass: []string{key, "MARSHAL_DATA_DIR"}}, os.LookupEnv)
	for _, want := range []string{key + "=" + os.Getenv(key), "MARSHAL_DATA_DIR=" + os.Getenv("MARSHAL_DATA_DIR")} {
		if !slices.Contains(named, want) {
			t.Errorf("Environment with EnvPass does not pass %q; it answered %q", want, named)
		}
	}
}

// Environment passes the variables a worker's environment lists for its agent,
// and never a MARSHAL_ name or the listing variable itself.
func TestEnvironmentPassesWhatTheWorkerWasGiven(t *testing.T) {
	t.Setenv(agentEnvVar, "GOFLAGS,GOTMPDIR,MARSHAL_DATA_DIR,,TMPDIR")
	t.Setenv("GOFLAGS", "-trimpath")
	t.Setenv("GOTMPDIR", "/tmp/worker-gotmp")
	t.Setenv("TMPDIR", "/tmp/worker-tmp")
	t.Setenv("MARSHAL_DATA_DIR", "/tmp/marshal-data")

	env := Environment(config.ExternalAgentConfig{}, os.LookupEnv)
	for _, want := range []string{"GOFLAGS=-trimpath", "GOTMPDIR=/tmp/worker-gotmp", "TMPDIR=/tmp/worker-tmp"} {
		if !slices.Contains(env, want) {
			t.Errorf("Environment does not pass %q; it answered %q", want, env)
		}
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "MARSHAL_") {
			t.Errorf("Environment passed a MARSHAL_ variable %q", entry)
		}
	}
}

// The agent's own configured settings beat what the worker was given.
func TestTheAgentsOwnSettingsBeatTheWorkers(t *testing.T) {
	t.Setenv(agentEnvVar, "GOFLAGS")
	t.Setenv("GOFLAGS", "-trimpath")
	cfg := config.ExternalAgentConfig{Env: map[string]string{"GOFLAGS": "-mod=vendor"}}
	env := Environment(cfg, os.LookupEnv)
	if !slices.Contains(env, "GOFLAGS=-mod=vendor") {
		t.Errorf("the agent's own GOFLAGS did not win; it answered %q", env)
	}
	if slices.Contains(env, "GOFLAGS=-trimpath") {
		t.Errorf("the worker's GOFLAGS was passed beside the agent's own")
	}
}

func TestEnvironmentValuesWin(t *testing.T) {
	lookup := func(name string) (string, bool) {
		switch name {
		case "PATH":
			return "/from/lookup/bin", true
		case "TERM":
			return "xterm-256color", true
		case "LANG":
			return "C", true
		}
		return "", false
	}
	cfg := config.ExternalAgentConfig{
		EnvPass: []string{"TERM", "LANG"},
		Env:     map[string]string{"PATH": "/from/env/bin", "TERM": "dumb"},
	}

	env := Environment(cfg, lookup)
	if len(env) != 3 {
		t.Fatalf("Environment answered %q, wanted the three names it was given", env)
	}
	// Env replaces EnvPass, which replaces the list.
	for _, want := range []string{"PATH=/from/env/bin", "TERM=dumb", "LANG=C"} {
		if !slices.Contains(env, want) {
			t.Errorf("Environment answered %q, which is missing %q", env, want)
		}
	}
	if !sort.StringsAreSorted(env) {
		t.Errorf("Environment answered %q, which is not sorted", env)
	}
}

func TestStartProcessRunsInTheDirectory(t *testing.T) {
	dir := t.TempDir()
	proc, _ := startProgram(t, dir, config.ExternalAgentConfig{}, "cwd")

	frames := readFrames(t, proc)
	if len(frames) != 1 {
		t.Fatalf("the program answered %q, wanted its directory", frames)
	}
	if got, want := resolvePath(t, frames[0]), resolvePath(t, dir); got != want {
		t.Errorf("the program ran in %q, wanted %q", got, want)
	}
}

func TestCloseEndsTheProcessGroup(t *testing.T) {
	proc, _ := startProgram(t, t.TempDir(), config.ExternalAgentConfig{}, "child")

	frame, err := proc.Recv()
	if err != nil {
		t.Fatalf("recv: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(string(frame)))
	if err != nil {
		t.Fatalf("the program answered %q, wanted its child's pid: %v", frame, err)
	}
	if !alive(proc.cmd.Process.Pid) || !alive(childPID) {
		t.Fatalf("the program %d or its child %d was already gone", proc.cmd.Process.Pid, childPID)
	}

	if err := proc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if alive(proc.cmd.Process.Pid) {
		t.Errorf("the program %d is still running after Close", proc.cmd.Process.Pid)
	}
	waitGone(t, childPID, 10*time.Second)
}

func TestCloseEscalatesWhenTheProgramIgnoresStdin(t *testing.T) {
	proc, _ := startProgram(t, t.TempDir(), config.ExternalAgentConfig{}, "ignorestdin")
	pid := proc.cmd.Process.Pid

	start := time.Now()
	if err := proc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(start); elapsed < grace {
		t.Errorf("Close answered after %v: closing the program's input alone ended it, so nothing escalated", elapsed)
	}
	if alive(pid) {
		t.Errorf("the program %d is still running after Close", pid)
	}
}

func TestAMissingCommandNamesItself(t *testing.T) {
	const command = "extagent-no-such-command"
	_, _, err := StartProcess(context.Background(), Spec{
		Name:    "claude",
		Title:   "Claude Agent",
		Command: command,
	}, t.TempDir())

	want := "Claude Agent was not found: " + command
	if err == nil || err.Error() != want {
		t.Fatalf("StartProcess answered %v, wanted %q", err, want)
	}
}

func TestAProgramsPathReachesTheCommand(t *testing.T) {
	dir := t.TempDir()
	program := writeExecutable(t, filepath.Join(dir, "claude"), "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	cfg := config.ExternalAgentConfig{Program: "claude", ProgramEnv: "CLAUDE_CODE_EXECUTABLE"}
	path, err := ResolveProgram(cfg, "Claude Agent")
	if err != nil {
		t.Fatalf("ResolveProgram: %v", err)
	}
	if path != program {
		t.Fatalf("ResolveProgram answered %q, wanted %q", path, program)
	}

	// The engine adds the program's path last, so nothing in the environment
	// can replace it.
	spec := Spec{
		Name:    "claude",
		Title:   "Claude Agent",
		Command: testBinary(t),
		Env:     append(Environment(cfg, os.LookupEnv), cfg.ProgramEnv+"="+path, programEnv+"=env"),
	}
	frames, _ := runProgram(t, spec, dir)
	if want := cfg.ProgramEnv + "=" + program; !slices.Contains(frames, want) {
		t.Errorf("the program did not see %q; it saw %q", want, frames)
	}
}

func TestAMissingProgramIsRefused(t *testing.T) {
	// An adapter's release carries a program beside it; that copy is never used.
	release := t.TempDir()
	// The adapter's own program is beside a command that could be searched: a
	// resolver that looked beside the command would find this copy, and must
	// not.
	command := writeExecutable(t, filepath.Join(release, "claude-agent-acp"), "#!/bin/sh\nexit 0\n")
	beside := writeExecutable(t, filepath.Join(release, "claude"), "#!/bin/sh\nexit 0\n")
	t.Setenv("PATH", t.TempDir())

	cfg := config.ExternalAgentConfig{
		Command:    command,
		Program:    "claude",
		ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
	}
	path, err := ResolveProgram(cfg, "Claude Agent")
	if err == nil {
		t.Fatalf("ResolveProgram answered %q, wanted a refusal", path)
	}
	if path != "" {
		t.Errorf("ResolveProgram answered %q, wanted no program", path)
	}
	if path == beside {
		t.Errorf("ResolveProgram used the program beside the command")
	}
	if !errors.Is(err, ErrProgram) {
		t.Errorf("ResolveProgram answered %v, which is not ErrProgram", err)
	}
	want := "Claude Agent needs the claude program, which is not installed."
	if err.Error() != want {
		t.Errorf("ResolveProgram answered %q, wanted %q", err.Error(), want)
	}
}

func TestAProgramIsNotResolvedThroughItsLink(t *testing.T) {

	dir := t.TempDir()
	real := writeExecutable(t, filepath.Join(dir, "claude-1.2.3"), "#!/bin/sh\nexit 0\n")
	link := filepath.Join(dir, "claude")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks are unavailable here: %v", err)
	}

	cfg := config.ExternalAgentConfig{Program: link, ProgramEnv: "CLAUDE_CODE_EXECUTABLE"}
	path, err := ResolveProgram(cfg, "Claude Agent")
	if err != nil {
		t.Fatalf("ResolveProgram: %v", err)
	}
	if path != link {
		t.Errorf("ResolveProgram answered %q, wanted the link %q", path, link)
	}
}

func TestStderrIsBoundedAndRedacted(t *testing.T) {
	proc, stderrText := startProgram(t, t.TempDir(), config.ExternalAgentConfig{}, "stderr")

	// The program says nothing on standard output, and ends by itself.
	if frame, err := proc.Recv(); err != io.EOF {
		t.Fatalf("the program answered %q on stdout, wanted its end: %v", frame, err)
	}
	if err := proc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	text := stderrText()
	if len(text) > stderrRingBytes {
		t.Errorf("stderr answered %d bytes, more than the ring's %d", len(text), stderrRingBytes)
	}
	if strings.Contains(text, testSecret) {
		t.Errorf("stderr answered the secret: %q", text)
	}
	if !strings.Contains(text, redact.MaskToken) {
		t.Errorf("stderr answered no redaction: %q", text)
	}
	if !strings.Contains(text, "last line") {
		t.Errorf("stderr dropped the newest bytes: %q", text)
	}
	if strings.Contains(text, "first line") {
		t.Errorf("stderr kept bytes older than the ring: %q", text)
	}
}

// startProgram starts the test binary as script in dir, with cfg's
// environment, and ends it when the test does.
func startProgram(t *testing.T, dir string, cfg config.ExternalAgentConfig, script string) (*process, func() string) {
	t.Helper()
	spec := Spec{
		Name:    "test-agent",
		Title:   "Test Agent",
		Command: testBinary(t),
		Env:     append(Environment(cfg, os.LookupEnv), programEnv+"="+script),
	}
	tr, stderrText, err := StartProcess(context.Background(), spec, dir)
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	proc, ok := tr.(*process)
	if !ok {
		t.Fatalf("StartProcess answered %T, wanted a *process", tr)
	}
	t.Cleanup(func() { _ = proc.Close() })
	return proc, stderrText
}

// TestProcessCloseUnblocksStderrReaderOnOrphanedGrandchild: the program ends by
// itself, but a descendant it left behind still holds the write end of the
// stderr pipe. Close has to end the copy and release the read end, rather than
// leave a goroutine and a descriptor waiting on a process nothing owns.
func TestProcessCloseUnblocksStderrReaderOnOrphanedGrandchild(t *testing.T) {
	proc, _ := startProgram(t, t.TempDir(), config.ExternalAgentConfig{}, "orphanstderr")

	frame, err := proc.Recv()
	if err != nil {
		t.Fatalf("recv: %v", err)
	}
	descendant, err := strconv.Atoi(strings.TrimSpace(string(frame)))
	if err != nil {
		t.Fatalf("the program answered %q, wanted its descendant's pid: %v", frame, err)
	}
	t.Cleanup(func() {
		if p, err := os.FindProcess(descendant); err == nil {
			_ = p.Kill()
		}
	})

	select {
	case <-proc.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the program did not end by itself")
	}
	// The descendant, not the program, is what holds the pipe open now. If it
	// were gone there would be nothing for Close to unblock.
	if !alive(descendant) {
		t.Fatalf("the descendant %d was already gone, so nothing was holding the stderr pipe", descendant)
	}

	start := time.Now()
	if err := proc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*grace {
		t.Errorf("Close took %v, more than the two grace periods it waits", elapsed)
	}

	select {
	case <-proc.stderrEnd:
	case <-time.After(2 * time.Second):
		t.Fatal("Close returned with the stderr copy still waiting on the descendant")
	}
	// The read end is the descriptor the leak kept alive.
	if _, err := proc.stderr.Stat(); err == nil {
		t.Error("the stderr read end is still open after Close")
	}
}

// runProgram starts the test binary as spec says, reads every frame it answers,
// and gives its stderr back.
func runProgram(t *testing.T, spec Spec, dir string) ([]string, func() string) {
	t.Helper()
	tr, stderrText, err := StartProcess(context.Background(), spec, dir)
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	return readFrames(t, tr), stderrText
}

// readFrames reads the program's frames until it ends its output.
func readFrames(t *testing.T, tr rpc.Transport) []string {
	t.Helper()
	var frames []string
	for {
		frame, err := tr.Recv()
		if err == io.EOF {
			return frames
		}
		if err != nil {
			t.Fatalf("recv: %v", err)
		}
		frames = append(frames, string(frame))
	}
}

// testBinary is the test binary's own path: the tests start it as their
// program.
func testBinary(t *testing.T) string {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	return path
}

// writeExecutable writes a script at path that this user can run.
func writeExecutable(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// resolvePath is path with its symlinks followed, so a temporary directory
// written one way compares to the same directory printed the other.
func resolvePath(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("resolve %s: %v", path, err)
	}
	return resolved
}

// alive reports whether pid is still running.
func alive(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

// waitGone waits for a process this one did not start to be reaped.
func waitGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d was still there %v after Close", pid, timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
