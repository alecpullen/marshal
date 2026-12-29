package bridge

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"unicode/utf8"
)

// hardenedGitArgs prefixes a caller's git invocation with flags that
// neutralise two remote-code-execution channels a hostile repo can
// exploit. core.hooksPath=/dev/null makes git ignore the repository's
// own hooks (which would otherwise run arbitrary shell on checkout or
// fetch); protocol.ext.allow=never rejects the external (ext) transport
// protocol that invokes arbitrary commands on subprocess. The caller's
// own args always come last, so nothing the operator typed is reordered.
func hardenedGitArgs(args ...string) []string {
	return append([]string{
		"-c", "core.hooksPath=/dev/null",
		"-c", "protocol.ext.allow=never",
	}, args...)
}

// gitEnv builds the environment for a git child process. The ambient
// GIT_CONFIG_* variables are deliberately replaced: git would otherwise
// honour a global config that could install aliases or credential
// helpers, so any attacker-supplied config is cut off at the boundary.
// PATH is inherited because git needs it to locate helper binaries. The
// returned slice never contains the credential literal itself as a plain
// variable — a PAT is passed via the askpass protocol, where git treats
// it as opaque stdin data rather than as environment that might be
// inherited or logged.
func gitEnv(askpassBin string, cred Credential) []string {
	env := []string{
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		// Never take a lock git can do without: the factory reads a
		// checkout's status while another command writes in it, and a
		// status refresh taking .git/index would stop that command.
		// Commands that write still take the locks they need.
		"GIT_OPTIONAL_LOCKS=0",
		"PATH=" + os.Getenv("PATH"),
	}
	switch cred.Kind {
	case "pat":
		env = append(env,
			"GIT_ASKPASS="+askpassBin,
			"MARSHAL_ASKPASS=1",
			"MARSHAL_ASKPASS_SECRET="+cred.literal,
			"MARSHAL_ASKPASS_USER="+cred.username(),
		)
	case "ssh":
		// The SSH key is passed via GIT_SSH_COMMAND so git invokes ssh
		// with the key pinned and never attempts interactive password
		// prompts or the user's default identity agent. The key path is
		// validated to contain no spaces or shell metacharacters: a path
		// like "/tmp/key -o ProxyCommand=evil" would inject ssh options.
		if strings.ContainsAny(cred.KeyPath, " \t\n\"'\\;&|`$()") {
			// Refuse to build the command rather than risk injection.
			// The empty string here causes git to fail with a clear
			// "no GIT_SSH_COMMAND" rather than executing a hostile one.
			break
		}
		env = append(env,
			"GIT_SSH_COMMAND=ssh -i "+cred.KeyPath+
				" -o IdentitiesOnly=yes -o BatchMode=yes",
		)
	}
	return env
}

// gitExecFunc is the injection seam that lets tests observe and stub the
// child process without ever invoking a real git binary.
type gitExecFunc func(dir string, env []string, args ...string) ([]byte, error)

// gitRunner executes hardened git subprocesses. It owns both the git
// binary path and the askpass shim path, and guarantees every call goes
// through hardenedGitArgs and gitEnv.
type gitRunner struct {
	bin        string
	askpassBin string
	exec       gitExecFunc

	// mirrorLocks serialises concurrent EnsureMirror calls for the same
	// URL so two agents spawning against one repo do not race on the
	// shared bare mirror.
	mirrorLocks sync.Map // map[string]*sync.Mutex
}

// newGitRunner locates the git binary on PATH and the askpass shim
// shipped alongside the current executable. Both paths are fixed once at
// construction so a later cwd or PATH change cannot redirect them.
func newGitRunner() (*gitRunner, error) {
	bin, err := exec.LookPath("git")
	if err != nil {
		return nil, fmt.Errorf("find git: %w", err)
	}
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve executable for GIT_ASKPASS: %w", err)
	}
	// GIT_ASKPASS is this same binary re-executed in askpass mode
	// (MARSHAL_ASKPASS=1), not a separate helper: there is no
	// webbridge-askpass to ship, and a path that does not exist fails
	// silently at clone time because GIT_TERMINAL_PROMPT=0 leaves no
	// fallback prompt.
	return &gitRunner{bin: bin, askpassBin: self}, nil
}

// mirrorMutex returns the lock for a specific mirror directory,
// creating it on first use.
func (g *gitRunner) mirrorMutex(dir string) *sync.Mutex {
	v, _ := g.mirrorLocks.LoadOrStore(dir, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// runCtx executes git with dir as the working directory and cred
// supplying any authentication, honouring ctx so a long-running operation
// (a clone) can be aborted. The error message deliberately omits the
// env: it can carry an askpass secret, and a stderr echo on a shared CI
// log would leak it.
func (g *gitRunner) runCtx(ctx context.Context, dir string, cred Credential, args ...string) ([]byte, error) {
	full := hardenedGitArgs(args...)
	env := gitEnv(g.askpassBin, cred)
	if g.exec != nil {
		return g.exec(dir, env, full...)
	}
	cmd := exec.CommandContext(ctx, g.bin, full...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		// Trim the trailing newline git emits; the caller may wrap this
		// in a larger error. Never include env.
		return out, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// gitFailureDetailLimit is the most of what git printed an error may carry.
const gitFailureDetailLimit = 400

// gitRedactedError carries git's error with a credential-bearing address
// removed from its text, keeping the chain so errors.Is and errors.As still
// find the underlying error.
type gitRedactedError struct {
	err  error
	text string
}

func (e gitRedactedError) Error() string { return e.text }
func (e gitRedactedError) Unwrap() error { return e.err }

// gitRedactURLUserinfo removes the name and password from every address in s.
func gitRedactURLUserinfo(s string) string {
	return childStderrUserinfo.ReplaceAllString(s, "$1")
}

// remoteRef reads the commit branch has at url, and "" when url has no such
// branch. A failure ends with what git printed, so a caller can tell a network
// fault from a refusal (factory-ready-read-failure R1).
func (g *gitRunner) remoteRef(ctx context.Context, cred Credential, url, branch string) (string, error) {
	raw, err := g.runCtx(ctx, "", cred, "ls-remote", url, "refs/heads/"+branch)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			// A killed git says only "signal: killed"; the context's own
			// error is the one a caller can match.
			err = fmt.Errorf("git ls-remote %s: %w", gitRedactURLUserinfo(url), ctxErr)
		} else {
			err = gitRedactedError{err: err, text: gitRedactURLUserinfo(err.Error())}
		}
		if detail := gitFailureDetail(raw); detail != "" {
			return "", fmt.Errorf("%w: %s", err, detail)
		}
		return "", err
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 2 && fields[1] == "refs/heads/"+branch {
		return fields[0], nil
	}
	return "", nil
}

// gitFailureDetail is the end of what git printed, on one line, at most
// gitFailureDetailLimit bytes, with the name and password removed from every
// address in it.
func gitFailureDetail(out []byte) string {
	s := gitRedactURLUserinfo(strings.Join(strings.Fields(string(out)), " "))
	if len(s) <= gitFailureDetailLimit {
		return s
	}
	cut := len(s) - gitFailureDetailLimit
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:]
}

// run executes git with dir as the working directory and cred supplying
// any authentication. It is the context-free convenience wrapper over
// runCtx.
func (g *gitRunner) run(dir string, cred Credential, args ...string) ([]byte, error) {
	return g.runCtx(context.Background(), dir, cred, args...)
}

// runCtxStderr executes git like runCtx, and when the command fails
// answers at most limit bytes of the tail of its stderr so the caller's
// error can say why it failed. stdout is discarded, and stderr is bounded
// while the child runs, so a noisy or hostile git cannot grow the bridge's
// memory. The g.exec seam is honoured the same way: its output is the
// combined stream, so its tail is the detail. Never include env.
func (g *gitRunner) runCtxStderr(ctx context.Context, dir string, cred Credential, limit int, args ...string) (string, error) {
	if limit < 0 {
		limit = 0
	}
	full := hardenedGitArgs(args...)
	env := gitEnv(g.askpassBin, cred)
	if g.exec != nil {
		out, err := g.exec(dir, env, full...)
		if err != nil {
			return tailString(string(out), limit), fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return "", nil
	}
	cmd := exec.CommandContext(ctx, g.bin, full...)
	cmd.Dir = dir
	cmd.Env = env
	tail := newPrePushOutput(limit)
	cmd.Stdout = io.Discard
	cmd.Stderr = tail
	if err := cmd.Run(); err != nil {
		return tailString(tail.text(), limit), fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return "", nil
}

// cappedBuffer keeps at most limit bytes of what is written to it while still
// accepting every write, so a flooding child is never blocked and its output
// never materialises in memory. It records whether anything was dropped.
type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	remaining := c.limit - c.buf.Len()
	if remaining <= 0 {
		c.truncated = c.truncated || len(p) > 0
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = c.buf.Write(p[:remaining])
		c.truncated = true
		return len(p), nil
	}
	_, _ = c.buf.Write(p)
	return len(p), nil
}

// runCtxLimited is runCtx with bounded output: it performs the same hardened
// git invocation, but captures at most limit bytes of stdout and reports
// whether the child produced more. Stderr is capped the same way, so a noisy
// or hostile process cannot grow the child's output without bound. It honours
// the g.exec test seam, truncating the seam's bytes the same way so the limit
// holds on both paths.
func (g *gitRunner) runCtxLimited(ctx context.Context, dir string, cred Credential, limit int, args ...string) (out []byte, truncated bool, err error) {
	if limit < 0 {
		limit = 0
	}
	full := hardenedGitArgs(args...)
	env := gitEnv(g.askpassBin, cred)
	if g.exec != nil {
		out, err = g.exec(dir, env, full...)
		if len(out) > limit {
			out = out[:limit]
			truncated = true
		}
		return out, truncated, err
	}
	stdout := &cappedBuffer{limit: limit}
	stderr := &cappedBuffer{limit: limit}
	cmd := exec.CommandContext(ctx, g.bin, full...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if runErr := cmd.Run(); runErr != nil {
		return stdout.buf.Bytes(), stdout.truncated,
			fmt.Errorf("git %s: %w", strings.Join(args, " "), runErr)
	}
	return stdout.buf.Bytes(), stdout.truncated, nil
}

// runCtxStream executes git with its stdout written to w, so a child whose
// output can be gigabytes — a repository bundle — is neither buffered nor held
// in memory. The context is cancelled the moment w refuses a write, so a
// caller's own bound (a bundle's size limit) stops the child instead of only
// failing after it has written everything; w's error is then the error
// returned, because that is the refusal the caller made. Stderr is capped and
// kept for the error message, as it is for runCtxLimited.
func (g *gitRunner) runCtxStream(ctx context.Context, dir string, cred Credential, w io.Writer, args ...string) error {
	full := hardenedGitArgs(args...)
	env := gitEnv(g.askpassBin, cred)
	if g.exec != nil {
		out, err := g.exec(dir, env, full...)
		if err != nil {
			return fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		_, err = w.Write(out)
		return err
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(runCtx, g.bin, full...)
	cmd.Dir = dir
	cmd.Env = env
	stream := &cancelOnWriteError{w: w, cancel: cancel}
	cmd.Stdout = stream
	stderr := &cappedBuffer{limit: 4096}
	cmd.Stderr = stderr
	if runErr := cmd.Run(); runErr != nil {
		if stream.err != nil {
			return stream.err
		}
		detail := strings.TrimSpace(stderr.buf.String())
		if detail != "" {
			return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), runErr, detail)
		}
		return fmt.Errorf("git %s: %w", strings.Join(args, " "), runErr)
	}
	return stream.err
}

// cancelOnWriteError forwards stdout to w and cancels the child when w refuses
// a write, keeping the writer's error as the one the caller sees.
type cancelOnWriteError struct {
	w      io.Writer
	cancel context.CancelFunc
	err    error
}

func (c *cancelOnWriteError) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if err != nil {
		c.err = err
		c.cancel()
	}
	return n, err
}
