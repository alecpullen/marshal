// Package extagent runs a user's ACP agent as a second Marshal runner: the
// program, the connection to it, and the engine that binds them to a session.
package extagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/app/config"
	"marshal/internal/redact"
)

// ErrProgram is the engine's answer when the program an agent needs is not
// installed. It is declared here until the engine's own file takes it.
var ErrProgram = errors.New("external agent: a program it needs is not installed")

// Spec is the program an engine runs. Env is the whole environment: the
// process inherits nothing that is not in it.
type Spec struct {
	Name    string
	Title   string
	Command string
	Args    []string
	Env     []string // the whole environment
}

// Dial starts a Spec's program in dir and returns its transport. stderr
// answers the newest 8 KiB the program wrote to it, with secrets redacted.
type Dial func(ctx context.Context, spec Spec, dir string) (t rpc.Transport, stderr func() string, err error)

// inheritedEnv is what a program is given from this process, in this order
// (D7): ordinary variables only. Nothing else is passed, so no MARSHAL_* name
// and no provider key reaches an agent unless EnvPass names it.
var inheritedEnv = []string{
	"PATH",
	"HOME",
	"USER",
	"LOGNAME",
	"SHELL",
	"LANG",
	"LC_ALL",
	"LC_CTYPE",
	"TMPDIR",
	"TERM",
	"SSH_AUTH_SOCK",
	"XDG_CONFIG_HOME",
	"XDG_DATA_HOME",
	"XDG_CACHE_HOME",
	"XDG_STATE_HOME",
	"XDG_RUNTIME_DIR",
}

// agentEnvVar names the variables a worker's environment carries for its
// agent, separated by commas. The bridge sets it (web/bridge/worker_env.go,
// which cannot import this package); an ordinary session has none.
const agentEnvVar = "MARSHAL_AGENT_ENV"

// stderrRingBytes is how much of a program's standard error is kept, so a
// failure can be reported in the program's own words.
const stderrRingBytes = 8 << 10

// grace is how long Close waits at each step: for the program to end when its
// input closes, and for SIGTERM to take it and everything it started.
const grace = 2 * time.Second

// Environment builds a program's environment from this process's, as D7 says:
// the ordinary variables, then each name in EnvPass, then each entry of Env,
// later entries replacing earlier ones. The result is sorted. The engine adds
// the program's own path last, from ResolveProgram.
func Environment(cfg config.ExternalAgentConfig, lookup func(string) (string, bool)) []string {
	values := make(map[string]string, len(inheritedEnv)+len(cfg.EnvPass)+len(cfg.Env))

	inherit := func(name string) {
		if value, ok := lookup(name); ok {
			values[name] = value
		}
	}
	for _, name := range inheritedEnv {
		inherit(name)
	}
	// The host's settings for a factory worker reach its agent through the
	// names the bridge lists in agentEnvVar. Nothing else is inherited: the
	// variable itself is not passed, and no MARSHAL_ name may be listed.
	for _, name := range agentEnvNames(lookup) {
		inherit(name)
	}
	for _, name := range cfg.EnvPass {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		inherit(name)
	}
	for _, name := range sortedNames(cfg.Env) {
		if name == "" {
			continue
		}
		values[name] = cfg.Env[name]
	}

	env := make([]string, 0, len(values))
	for name, value := range values {
		env = append(env, name+"="+value)
	}
	sort.Strings(env)
	return env
}

// agentEnvNames is the variables a worker's environment lists for its agent:
// empty names and MARSHAL_ names are skipped.
func agentEnvNames(lookup func(string) (string, bool)) []string {
	list, ok := lookup(agentEnvVar)
	if !ok || strings.TrimSpace(list) == "" {
		return nil
	}
	var names []string
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		if name == "" || strings.HasPrefix(name, "MARSHAL_") {
			continue
		}
		names = append(names, name)
	}
	return names
}

// sortedNames answers a map's keys in order, so a built environment does not
// depend on map iteration.
func sortedNames(m map[string]string) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ResolveProgram is the absolute path of the program cfg needs, "" when it
// needs none. A missing one is ErrProgram. The path is answered as it was
// found, not through its symlinks: an installer's own link is the program as it
// was published. There is no second place to look (D8).
func ResolveProgram(cfg config.ExternalAgentConfig, title string) (string, error) {
	if cfg.Program == "" {
		return "", nil
	}

	path := ""
	if filepath.IsAbs(cfg.Program) {
		if isExecutableFile(cfg.Program) {
			path = cfg.Program
		}
	} else if found, err := exec.LookPath(cfg.Program); err == nil {
		path = found
	}
	if path == "" {
		return "", &programError{title + " needs the " + cfg.Program + " program, which is not installed."}
	}
	return path, nil
}

// isExecutableFile reports whether path is a file this user can run. Stat
// follows a symlink, so a link to an executable is itself the program; the
// caller still answers the link's own path.
func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return info.Mode().Perm()&0o111 != 0
}

// programError is a missing program: it reads as the sentence a user needs and
// is ErrProgram to errors.Is.
type programError struct {
	message string
}

// Error returns the sentence.
func (e *programError) Error() string { return e.message }

// Unwrap makes it ErrProgram.
func (e *programError) Unwrap() error { return ErrProgram }

// StartProcess is the production Dial. It resolves spec's command, starts it in
// dir with spec's environment, and frames its standard input and output. The
// context bounds the start, not the program's life: the program ends when the
// transport is closed.
func StartProcess(ctx context.Context, spec Spec, dir string) (rpc.Transport, func() string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	command := spec.Command
	if !strings.ContainsRune(command, filepath.Separator) {
		found, err := exec.LookPath(command)
		if err != nil {
			return nil, nil, fmt.Errorf("%s was not found: %s", spec.Title, command)
		}
		command = found
	}

	// The pipes are made here rather than taken from exec.Cmd's StdoutPipe, so
	// that the ends the child holds are closed by this process's timing and not
	// by Wait.
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, nil, fmt.Errorf("%s could not be started: %w", spec.Title, err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW)
		return nil, nil, fmt.Errorf("%s could not be started: %w", spec.Title, err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW)
		return nil, nil, fmt.Errorf("%s could not be started: %w", spec.Title, err)
	}

	cmd := exec.Command(command, spec.Args...)
	cmd.Dir = dir
	cmd.Env = spec.Env
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW
	setProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		closeAll(stdinR, stdinW, stdoutR, stdoutW, stderrR, stderrW)
		return nil, nil, fmt.Errorf("%s could not be started: %w", spec.Title, err)
	}
	// The program holds those ends now; this process keeps its own.
	closeAll(stdinR, stdoutW, stderrW)

	p := &process{
		cmd:        cmd,
		stdin:      stdinW,
		stdout:     stdoutR,
		stderr:     stderrR,
		stream:     rpc.NewStream(stdoutR, stdinW, rpc.MaxFrameBytes),
		stderrRing: &stderrRing{},
		exited:     make(chan struct{}),
		stderrEnd:  make(chan struct{}),
	}
	go func() {
		defer close(p.exited)
		_ = cmd.Wait()
	}()
	go func() {
		defer close(p.stderrEnd)
		_, _ = io.Copy(p.stderrRing, stderrR)
		p.closeStderr()
	}()

	// The context has no say in the program's life once it is started, but a
	// context that ended while it was starting leaves it with no owner.
	if err := ctx.Err(); err != nil {
		_ = p.Close()
		return nil, nil, err
	}
	return p, p.stderrRing.String, nil
}

// closeAll closes every file, ignoring the errors: a pipe that is already
// closed is not a failure.
func closeAll(files ...*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

// process is a program started by StartProcess: the frames over its standard
// input and output, and the stderr it is reported by.
type process struct {
	cmd    *exec.Cmd
	stdin  *os.File
	stdout *os.File
	// stderr is the read end the stderr copy drains. Close keeps it so the copy
	// can be unblocked when a descendant that inherited the write end outlives
	// the program; the copy closes it as well, so both go through stderrClose.
	stderr *os.File
	stream rpc.Transport

	stderrRing *stderrRing

	exited    chan struct{} // closed when the program has exited
	stderrEnd chan struct{} // closed when its stderr has been read

	closeOnce   sync.Once
	stderrClose sync.Once
}

// closeStderr ends the read end of the program's standard error. Closing it
// unblocks a copy still waiting on a write end a descendant holds, which is the
// only way that copy ends when the program itself is already gone.
func (p *process) closeStderr() {
	p.stderrClose.Do(func() {
		if p.stderr != nil {
			_ = p.stderr.Close()
		}
	})
}

// Send writes one frame to the program's standard input.
func (p *process) Send(frame []byte) error { return p.stream.Send(frame) }

// Recv returns the next frame from the program's standard output.
func (p *process) Recv() ([]byte, error) { return p.stream.Recv() }

// Close ends the program with everything it started. It closes the program's
// input and waits up to two seconds for it to end, then asks its process group
// to end, waits two seconds, and ends the group. It runs once, and waits for
// the exit.
func (p *process) Close() error {
	p.closeOnce.Do(func() {
		// A program that ends with its input has now.
		_ = p.stdin.Close()
		if !p.waited(grace) {
			_ = terminateGroup(p.cmd)
			if !p.waited(grace) {
				_ = killGroup(p.cmd)
				<-p.exited
			}
		}
		// Ending the read end unblocks a Recv waiting on the frames.
		_ = p.stdout.Close()
		// The stderr copy ends with the program. Give it a moment to drain, so
		// a failure's own words are all there when the caller asks for them.
		select {
		case <-p.stderrEnd:
		case <-time.After(grace):
			// A descendant that inherited the write end keeps the copy blocked
			// after the program itself is gone. Closing the read end unblocks
			// it, so neither the goroutine nor the descriptor outlives Close.
			p.closeStderr()
			select {
			case <-p.stderrEnd:
			case <-time.After(grace):
			}
		}
	})
	return nil
}

// waited reports whether the program exited within d.
func (p *process) waited(d time.Duration) bool {
	select {
	case <-p.exited:
		return true
	case <-time.After(d):
		return false
	}
}

// stderrRing keeps the newest stderrRingBytes a program wrote to its standard
// error, dropping the oldest.
type stderrRing struct {
	mu  sync.Mutex
	buf []byte
}

// Write appends p, keeping only the newest bytes.
func (r *stderrRing) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > stderrRingBytes {
		copy(r.buf, r.buf[len(r.buf)-stderrRingBytes:])
		r.buf = r.buf[:stderrRingBytes]
	}
	return len(p), nil
}

// String is the ring's text with secrets redacted.
func (r *stderrRing) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return redact.Secrets(string(r.buf))
}
