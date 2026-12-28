package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"marshal/internal/sandbox/envutil"
	"marshal/internal/tools/native"

	"mvdan.cc/sh/v3/syntax"
)

// hookCaptureLimit is the per-stream capture bound v1 sets for hook output.
const hookCaptureLimit = 65536

// hookContainerMount is the read-only mount point a pinned script snapshot
// lives at inside a container.
const hookContainerMount = "/marshal-hook"

// HookRequest is one external hook invocation over a sandbox backend. Script,
// when non-empty, names the direct script the hook command runs; ScriptBytes
// is that script's reviewed contents, snapshotted privately and substituted
// for the parsed script operand before launch.
type HookRequest struct {
	Command         string
	Dir             string
	RequiredBackend string
	Script          string
	ScriptBytes     []byte
	Input           []byte
	Environment     []string
	Stdout          io.Writer
	Stderr          io.Writer
}

// hookInvocation is the prepared transport handed to one backend.
type hookInvocation struct {
	command     string
	dir         string
	environment []string
	stdin       []byte
	req         native.CommandRequest
	// scriptSrc/scriptDst describe an optional read-only bind mount of the
	// immutable script snapshot (container backend only).
	scriptSrc string
	scriptDst string
}

// hookBackend is implemented by the sandbox backends that can carry a hook.
// A Sandbox of any other type is refused rather than run through a default
// runner.
type hookBackend interface {
	runHook(context.Context, hookInvocation) (native.CommandResult, error)
}

// hookStream captures the leading hookCaptureLimit bytes for the decision
// parser while forwarding the complete stream to an observer, so a caller can
// count the full stream and derive independent overflow flags.
type hookStream struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	overflow bool
	seen     int
	observer io.Writer
}

func (s *hookStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if remaining := hookCaptureLimit - s.buf.Len(); remaining > 0 {
		n := len(p)
		if n > remaining {
			n = remaining
		}
		_, _ = s.buf.Write(p[:n])
	}
	s.seen += len(p)
	if s.seen > hookCaptureLimit {
		s.overflow = true
	}
	if s.observer != nil {
		if _, err := s.observer.Write(p); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (s *hookStream) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func (s *hookStream) Overflow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.overflow
}

// RunHook runs one external hook through the required sandbox backend. It
// never falls back to another backend or to the default runner: the backend
// must report the exact RequiredBackend and the isolation that backend
// promises before anything starts.
func RunHook(ctx context.Context, backend Sandbox, req HookRequest) (native.CommandResult, error) {
	if backend == nil {
		return native.CommandResult{}, errors.New("sandbox: hook requires an execution backend")
	}
	if strings.TrimSpace(req.RequiredBackend) == "" {
		return native.CommandResult{}, errors.New("sandbox: hook requires an explicit backend requirement")
	}
	caps := backend.Capabilities()
	if caps.Backend != req.RequiredBackend {
		return native.CommandResult{}, fmt.Errorf("sandbox: hook requires the %q backend, refusing to run in %q", req.RequiredBackend, caps.Backend)
	}
	switch caps.Backend {
	case "container":
		if !caps.FilesystemIsolation {
			return native.CommandResult{}, errors.New("sandbox: container backend does not report filesystem isolation")
		}
	case "restricted", "passthrough":
		// These are the only local backends; an unknown one below is refused.
	default:
		return native.CommandResult{}, fmt.Errorf("sandbox: unsupported hook backend %q", caps.Backend)
	}
	runner, ok := backend.(hookBackend)
	if !ok {
		return native.CommandResult{}, fmt.Errorf("sandbox: backend %T cannot execute hooks", backend)
	}
	if strings.TrimSpace(req.Command) == "" {
		return native.CommandResult{Meta: metaFor(caps, Config{})}, errEmptyCommand
	}
	if strings.TrimSpace(req.Dir) == "" {
		return native.CommandResult{Meta: metaFor(caps, Config{})}, errEmptyDir
	}

	env := sanitizeHookEnvironment(req.Environment)

	command := req.Command
	var snapDir, snapFile, mountSrc, mountDst string
	if req.Script != "" {
		if req.ScriptBytes == nil {
			return native.CommandResult{Meta: metaFor(caps, Config{})}, fmt.Errorf("sandbox: no reviewed script contents for %s", req.Script)
		}
		executable := false
		if info, err := os.Stat(req.Script); err == nil && info.Mode()&0o111 != 0 {
			executable = true
		}
		var err error
		snapDir, snapFile, err = snapshotHookScript(req.Script, req.ScriptBytes, executable, caps.Backend == "container")
		if err != nil {
			return native.CommandResult{Meta: metaFor(caps, Config{})}, err
		}
		defer os.RemoveAll(snapDir)
		replacement := snapFile
		if caps.Backend == "container" {
			mountSrc = snapDir
			mountDst = hookContainerMount
			replacement = hookContainerMount + "/" + filepath.Base(snapFile)
		}
		command, err = pinHookScript(command, req.Dir, req.Script, replacement)
		if err != nil {
			return native.CommandResult{Meta: metaFor(caps, Config{})}, err
		}
	}

	stdout := &hookStream{observer: req.Stdout}
	stderr := &hookStream{observer: req.Stderr}

	creq := native.CommandRequest{
		Command:          command,
		Dir:              req.Dir,
		Environment:      env,
		MaxOutputBytes:   hookCaptureLimit,
		RetainOutputTail: true,
		Stdout:           stdout,
		Stderr:           stderr,
	}
	inv := hookInvocation{
		command:     command,
		dir:         req.Dir,
		environment: env,
		stdin:       append([]byte(nil), req.Input...),
		req:         creq,
		scriptSrc:   mountSrc,
		scriptDst:   mountDst,
	}
	result, err := runner.runHook(ctx, inv)
	result.Stdout = stdout.String()
	result.Stderr = stderr.String()
	result.Meta.OutputTruncated = stdout.Overflow() || stderr.Overflow()
	return result, err
}

// sanitizeHookEnvironment returns the hook's explicit environment with
// secret-bearing and dangerous keys removed. PATH is preserved when the
// caller supplied it (the hook gate passes a trusted PATH). A nil call uses
// the safe host allowlist as a base.
func sanitizeHookEnvironment(supplied []string) []string {
	base := supplied
	if base == nil {
		base = envutil.AllowList(os.Environ())
	}
	out := make([]string, 0, len(base))
	seen := map[string]bool{}
	for _, kv := range base {
		key := envutil.EnvKey(kv)
		if key == "" || !strings.Contains(kv, "=") {
			continue
		}
		if envutil.IsSecretKey(key) {
			continue
		}
		if key != "PATH" && envutil.IsDangerousKey(key) {
			continue
		}
		if seen[key] {
			// Last value wins without duplicating the key.
			for i, existing := range out {
				if envutil.EnvKey(existing) == key {
					out[i] = kv
					break
				}
			}
			continue
		}
		seen[key] = true
		out = append(out, kv)
	}
	return out
}

// snapshotHookScript writes content to an immutable, private snapshot file in
// its own private directory. Local backends keep the directory 0700 and the
// file read-only; a container snapshot is readable by the container's
// unprivileged user and mounted read-only.
func snapshotHookScript(script string, content []byte, executable, forContainer bool) (string, string, error) {
	dir, err := os.MkdirTemp("", "marshal-hook-script-")
	if err != nil {
		return "", "", fmt.Errorf("sandbox: create hook script snapshot directory: %w", err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	dirMode := os.FileMode(0o700)
	fileMode := os.FileMode(0o400)
	if forContainer {
		dirMode = 0o755
		fileMode = 0o444
	}
	if executable {
		fileMode |= 0o111
	}
	if !forContainer {
		fileMode = fileMode & 0o555
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		return "", "", err
	}
	name := filepath.Base(script)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "hook"
	}
	file := filepath.Join(dir, name)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if err != nil {
		return "", "", fmt.Errorf("sandbox: create hook script snapshot: %w", err)
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return "", "", err
	}
	if err := f.Close(); err != nil {
		return "", "", err
	}
	if err := os.Chmod(file, fileMode); err != nil {
		return "", "", err
	}
	ok = true
	return dir, file, nil
}

// pinHookScript replaces only the parsed literal script operand in command
// with replacement, preserving the interpreter, arguments, redirections and
// working directory. A command with substitutions, compound structure or an
// ambiguous script reference is refused rather than rewritten.
func pinHookScript(command, dir, script, replacement string) (string, error) {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return "", fmt.Errorf("sandbox: parse hook command for script pinning: %w", err)
	}
	if len(file.Stmts) != 1 {
		return "", errors.New("sandbox: cannot pin a script in a compound hook command")
	}
	stmt := file.Stmts[0]
	if stmt.Background {
		return "", errors.New("sandbox: cannot pin a script in a background hook command")
	}
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 {
		return "", errors.New("sandbox: cannot pin a script in a non-call hook command")
	}
	if _, lit := literalWord(call.Args[0]); !lit {
		return "", errors.New("sandbox: hook executable is not a literal word")
	}
	want := canonicalPath(script)
	matched := -1
	for i, arg := range call.Args {
		value, lit := literalWord(arg)
		if !lit {
			continue
		}
		if canonicalPath(joinDir(dir, value)) == want {
			if matched >= 0 {
				return "", fmt.Errorf("sandbox: hook command references script %s more than once", script)
			}
			matched = i
		}
	}
	if matched < 0 {
		return "", fmt.Errorf("sandbox: hook command does not reference script %s as a literal operand", script)
	}
	call.Args[matched] = &syntax.Word{Parts: []syntax.WordPart{&syntax.SglQuoted{Value: replacement}}}
	var buf bytes.Buffer
	if err := syntax.NewPrinter().Print(&buf, file); err != nil {
		return "", fmt.Errorf("sandbox: render pinned hook command: %w", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func literalWord(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				return "", false
			}
			for _, pp := range p.Parts {
				lit, ok := pp.(*syntax.Lit)
				if !ok {
					return "", false
				}
				b.WriteString(lit.Value)
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

func joinDir(dir, value string) string {
	if filepath.IsAbs(value) {
		return value
	}
	return filepath.Join(dir, value)
}

func canonicalPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return filepath.Clean(abs)
}

// runHook carries a hook through the restricted backend.
func (r *Restricted) runHook(ctx context.Context, inv hookInvocation) (native.CommandResult, error) {
	dir, err := resolveConfinedDir(inv.dir)
	if err != nil {
		return native.CommandResult{Meta: metaFor(r.Capabilities(), r.cfg)}, err
	}
	cmd := shellCommand(restrictedWrapCommand(inv.command, r.cfg))
	cmd.Dir = dir
	cmd.Env = cloneEnvStrings(inv.environment)
	if inv.stdin != nil {
		cmd.Stdin = bytes.NewReader(inv.stdin)
	}
	req := inv.req
	runCtx, cancel := runWithTimeout(ctx, req)
	defer cancel()
	return executeCommand(runCtx, cmd, req, metaFor(r.Capabilities(), r.cfg))
}

// runHook carries a hook through the passthrough backend.
func (p *Passthrough) runHook(ctx context.Context, inv hookInvocation) (native.CommandResult, error) {
	dir, err := resolveConfinedDir(inv.dir)
	if err != nil {
		return native.CommandResult{Meta: metaFor(p.Capabilities(), Config{})}, err
	}
	cmd := shellCommand(inv.command)
	cmd.Dir = dir
	cmd.Env = cloneEnvStrings(inv.environment)
	if inv.stdin != nil {
		cmd.Stdin = bytes.NewReader(inv.stdin)
	}
	meta := metaFor(p.Capabilities(), Config{})
	req := inv.req
	runCtx, cancel := runWithTimeout(ctx, req)
	defer cancel()
	return executeCommand(runCtx, cmd, req, meta)
}
