// Package bridge supervises a `marshal acp` child process and speaks
// newline-delimited JSON-RPC 2.0 with it over stdio. Task 1 provides
// the process supervisor; later tasks add the session registry, event
// bus, and HTTP server on top.
package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// maxFrameBytes bounds one inbound JSON-RPC frame from the child. A long
// session's session/stack result, or the first stack_patch, passes 2 MiB
// (2,000 calls measured about 2.67 MB), so the cap sits well above that and
// matches the pipe P3 gives the ACP transport (p3-acp-transport.md, R2). It
// is a var so tests can shrink it, as restartBackoff is.
var maxFrameBytes = 64 << 20

// stopGrace is how long Stop and Recycle wait between SIGTERM and SIGKILL.
// It is a var so tests can shorten the escalation, as restartBackoff is.
var stopGrace = 2 * time.Second

// restartBackoff is the delay before respawning an unexpectedly exited
// child, so a crash-looping binary does not spin the CPU. It is a var so
// tests can widen the respawn window and land Stop inside it
// deterministically.
var restartBackoff = 100 * time.Millisecond

// reapGrace is how long supervise waits for a generation's stdout to reach
// EOF before reaping it anyway. It is a var so tests can shrink it.
//
// The wait is there because exec's Wait closes the parent end of the pipes
// as soon as the process exits, so reaping before the reads finish discards
// a reply written just before exit. It must be bounded, though: a child
// that leaves a grandchild holding its stdout open never closes that pipe,
// and a supervisor that waits for EOF before Wait therefore never reaps the
// child. The child stays a zombie for the daemon's whole lifetime, and a
// re-exec — which keeps the process id — inherits it with no *Child left
// that could reap it.
var reapGrace = 2 * time.Second

// stderrCap bounds the retained tail of the child's stderr stream.
const stderrCap = 64 << 10

// errStopped is returned by Request and Notify on a stopped Child, and
// delivered to every pending request when Stop runs.
var errStopped = errors.New("bridge: child stopped")

// errFrameTooLarge is returned by writeFrame when a frame is longer than
// maxFrameBytes: nothing is written, so the caller knows the message never
// left the bridge and can treat the step as refused rather than uncertain.
var errFrameTooLarge = errors.New("bridge: the message is too large to send")

// errRequestCancelled is the handler's error when the child cancelled the
// request; answerRequest answers it as JSON-RPC -32800.
var errRequestCancelled = errors.New("bridge: the child cancelled the request")

// cancelRequestMethod is JSON-RPC's $/cancel_request notification. It is a
// literal because everything under web/ is standard-library only and so may
// not import marshal/internal/acpwire.
const cancelRequestMethod = "$/cancel_request"

// progressMethod is JSON-RPC's $/progress notification, which names one
// pending request by its id in params.
const progressMethod = "$/progress"

// rpcError is a JSON-RPC error object returned by the child.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message) }

// childError is the child's error object with the data it carried. A config
// method names a refusal in that data — an acpwire.Error, written
// {"code": …, "message": …} — so a bridge route branches on the code and never
// on the sentence. It unwraps to the *rpcError every existing reader asks for.
type childError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *childError) Error() string {
	return (&rpcError{Code: e.Code, Message: e.Message}).Error()
}

// Unwrap is the rpcError this frame was, so errors.As still reaches one.
func (e *childError) Unwrap() error {
	return &rpcError{Code: e.Code, Message: e.Message}
}

// refusal answers the code and the words a method put in its error's data, and
// whether it named one. The coded words win over the error's, because they are
// the refusal's.
func (e *childError) refusal() (code, message string, ok bool) {
	if len(e.Data) == 0 {
		return "", "", false
	}
	var data struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(e.Data, &data) != nil || data.Code == "" {
		return "", "", false
	}
	if data.Message == "" {
		data.Message = e.Message
	}
	return data.Code, data.Message, true
}

// requestResult carries one inbound response frame to the Request
// caller waiting on it.
type requestResult struct {
	result json.RawMessage
	err    error
}

// inboundRequest is one child request registered in Child.inbound: the cancel
// func that ends it, behind a pointer whose identity tells a superseded
// registration from its successor when the child reuses an id.
type inboundRequest struct {
	cancel context.CancelFunc
}

// Child supervises one `marshal acp` process. It owns the stdio pipes,
// correlates responses to outbound requests by JSON-RPC id, routes
// inbound notifications (and method-less child frames) to callbacks,
// and respawns the process when it exits unexpectedly.
//
// The zero value is ready for use; MarshalBin defaults to "marshal".
type Child struct {
	// MarshalBin is the binary to spawn. Empty means "marshal".
	MarshalBin string
	// Args are extra arguments after "acp".
	Args []string
	// Env is the child environment. Nil inherits os.Environ().
	Env []string
	// Dir is a local process's working directory. Empty means the bridge's
	// own.
	Dir string
	// Transport supplies each generation's streams and lifecycle. Nil
	// means a local process built from MarshalBin, Args, Dir, and Env.
	Transport agentTransport
	// Containerized reports whether this child runs in a container whose
	// filesystem view differs from the bridge's, so paths crossing the
	// boundary must be translated (see agentRuntime.agentPath). The
	// production newRuntime closure sets it wherever it sets a container
	// Transport.
	//
	// It is a field rather than a type assertion on Transport because a
	// type assertion no test transport can satisfy leaves every
	// translating call site untestable — which is how the primary
	// translation site shipped with only a tautological test.
	Containerized bool
	// ViewerSocket is a container's host-side viewer socket, set where
	// newRuntime sets a container Transport (decision 6); "" for a host
	// process, whose socket the runtime names itself.
	ViewerSocket string
	// Socket, when set, runs this child's agent on a control socket of its
	// own instead of over pipes, so it outlives the daemon (fast restart, R1).
	// Nil keeps the pipe transport, which is also the fallback on a platform
	// where the peer's process ID cannot be read.
	Socket *SocketServeOptions

	// Owner labels who this child serves — "agent <id>", "project <root>" or
	// "control agent" — so a WARN line about a process that exited says
	// whose process it was. It is a label for the log only; nothing routes
	// on it.
	Owner string

	// OnRestart is invoked after each unexpected exit, once the
	// replacement process has spawned. Intended for session resume.
	OnRestart func()
	// OnNotification is invoked for each inbound notification (a frame
	// with a method and no id). It runs on the read goroutine and must
	// not block.
	OnNotification func(method string, params json.RawMessage)
	// OnRequest handles a child-initiated request (a frame with both a method
	// and an id). ctx ends when the child cancels the request with
	// $/cancel_request, or when this generation's pipe closes. The handler's
	// result or error is answered with the request's own id.
	OnRequest func(ctx context.Context, method string, params json.RawMessage) (result any, err error)

	mu sync.Mutex // guards transport, stdin, stdout, stderrPipe, readDone, genCtx, genCancel, stopping, started
	// gen counts spawned generations, from 1. A caller keys a session to the
	// process that created it by reading it, and it is bumped in spawn, before
	// OnRestart runs, so a replacement is never mistaken for the old process.
	gen        uint64
	transport  agentTransport
	stdin      io.WriteCloser
	stdout     io.ReadCloser
	stderrPipe io.ReadCloser
	// readDone is closed by this generation's readLoop when the child's
	// stdout reaches EOF. supervise waits on it before reaping.
	readDone chan struct{}

	// genCtx is the current generation's parent context: every child
	// request's context derives from it, and failPending cancels it, so a
	// request in flight ends when its generation's pipe closes. genCancel
	// is that context's cancel func.
	genCtx    context.Context
	genCancel context.CancelFunc

	stopping bool
	started  bool
	done     chan struct{}

	writeMu sync.Mutex // serializes all writes to the child's stdin

	pendMu   sync.Mutex
	nextID   int
	pending  map[int]chan requestResult
	progress map[int]func(json.RawMessage)

	// inbound is each child request in flight, by its id's compact JSON, so a
	// $/cancel_request can end the one it names. Guarded by inboundMu. The
	// value is a registration, not a bare cancel func, because a child may
	// reuse an id while an earlier request is still in flight: the pointer
	// says which registration an entry belongs to, so a superseded request's
	// cleanup leaves its successor's entry alone.
	inboundMu sync.Mutex
	inbound   map[string]*inboundRequest

	stderrMu sync.Mutex
	stderr   bytes.Buffer // bounded tail of the child's stderr
}

// socketServed reports whether this child's agent serves its control channel on
// a socket of its own, so it can outlive the bridge (fast restart, R1). A
// container's agent also can, but by a different route: its Detach leaves the
// container running.
func (c *Child) socketServed() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	tr := c.transport
	c.mu.Unlock()
	if tr == nil {
		return c.Socket != nil && peerPIDSupported
	}
	_, ok := tr.(*socketTransport)
	return ok
}

// SocketReattached reports whether this child's current generation reattached to
// a recorded socket-served process, rather than starting a new one. It is how a
// caller that must not claim an outcome for a killed turn distinguishes the
// agent that answered from a fresh process standing in for it: a record's
// process ID answers "alive" for a zombie the previous daemon image never
// reaped (fast restart, R1).
func (c *Child) SocketReattached() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	tr := c.transport
	c.mu.Unlock()
	st, ok := tr.(*socketTransport)
	return ok && st.reusedProcess()
}

// keepaliveInterval is how often the bridge pings a quiet child so the
// agent's idle deadline (internal/acp idleDeadlineConn, 10 min) never
// fires on a healthy connection. A ping is an unknown-method
// notification the child silently discards; its only job is to be
// bytes on the wire. It is a var so tests can shrink the interval.
var keepaliveInterval = 5 * time.Minute

// startKeepalive pings the child periodically until it is stopped. The
// agent's listen path closes connections idle for acpIdleTimeout
// without traffic in either direction (follow-ups doc item #2); a
// child waiting on a human approval for longer than that must not be
// churned through a reattach cycle, so the bridge keeps the wire warm.
func (c *Child) startKeepalive() {
	go func() {
		t := time.NewTicker(keepaliveInterval)
		defer t.Stop()
		for {
			select {
			case <-c.done:
				return
			case <-t.C:
				if err := c.Notify("ping", nil); err != nil {
					return
				}
			}
		}
	}()
}

// Start spawns the child process and its read and supervision
// goroutines. It is not idempotent; call it once per Child.
func (c *Child) Start() error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return errors.New("bridge: child already started")
	}
	c.started = true
	c.done = make(chan struct{})
	c.pendMu.Lock()
	c.pending = make(map[int]chan requestResult)
	c.pendMu.Unlock()
	c.inboundMu.Lock()
	c.inbound = make(map[string]*inboundRequest)
	c.inboundMu.Unlock()
	c.mu.Unlock()
	if err := c.spawn(); err != nil {
		// Leave the Child in its pre-Start state so a cleanup Stop()
		// does not block forever on done.
		c.mu.Lock()
		c.started = false
		close(c.done)
		c.mu.Unlock()
		return err
	}
	go c.supervise()
	c.startKeepalive()
	return nil
}

// Stop terminates the child and disables supervision: stdin is closed,
// then SIGTERM is sent, escalated to SIGKILL after a grace period. It
// is idempotent and safe to call before Start.
func (c *Child) Stop() {
	c.mu.Lock()
	if c.stopping || !c.started {
		c.mu.Unlock()
		return
	}
	c.stopping = true
	stdin := c.stdin
	c.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	c.signalCurrent(syscall.SIGTERM)
	kill := time.AfterFunc(stopGrace, c.killCurrent)
	defer kill.Stop()
	<-c.done
}

// Recycle ends the current generation as Stop does, without ending
// supervision: supervise respawns it from the binary on disk and OnRestart
// runs. It returns once that generation's output has closed. It fails when the
// Child is not running or is stopping.
func (c *Child) Recycle() error {
	c.mu.Lock()
	if !c.started {
		c.mu.Unlock()
		return errors.New("bridge: cannot recycle a child that is not running")
	}
	if c.stopping {
		c.mu.Unlock()
		return errors.New("bridge: cannot recycle a child that is stopping")
	}
	stdin := c.stdin
	readDone := c.readDone
	c.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if err := c.signalCurrentResult(syscall.SIGTERM); err != nil {
		return err
	}

	// Wait for this generation's output to close, escalating to SIGKILL only
	// if it outlives the grace period. The generation is reaped and
	// respawned by supervise; Recycle never waits on that, only on this
	// generation's own pipe.
	select {
	case <-readDone:
		return nil
	case <-time.After(stopGrace):
	}
	// The non-blocking check keeps the kill off a generation that exited on
	// the signal in the same moment the grace period expired: by then
	// supervise may already be respawning it.
	select {
	case <-readDone:
		return nil
	default:
		c.killCurrent()
	}
	<-readDone
	return nil
}

// stopConfirmed disables supervision and waits for the generation to exit.
// A failed stop signal is returned so callers retaining work never free a slot
// while the runtime may still be alive.
func (c *Child) stopConfirmed() error {
	c.mu.Lock()
	if !c.started || c.stopping {
		c.mu.Unlock()
		return errors.New("bridge: runtime state is not confirmable for parking")
	}
	c.stopping = true
	stdin := c.stdin
	c.mu.Unlock()
	if stdin != nil {
		_ = stdin.Close()
	}
	err := c.signalCurrentResult(syscall.SIGTERM)
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		// A missing transport, or one that refuses the signal, is not
		// confirmable. A process that has already exited is: the signal raced
		// the exit, and c.done closes on its own, so fall through and wait for
		// it rather than reporting a stop this runtime cannot confirm.
		return err
	}
	kill := time.AfterFunc(stopGrace, c.killCurrent)
	defer kill.Stop()
	<-c.done
	return nil
}

// Detach releases the agent without ending it: the container keeps
// running under its name so a later Open reattaches instead of starting
// a duplicate. Used when the bridge is going away and the agent is not.
//
// Unlike Stop it does not wait on c.done. supervise blocks in
// tr.Wait(), which for a container is `docker wait` — and the container
// is deliberately still running, so that never returns. The supervise
// goroutine stays parked; Detach runs only on the shutdown path, and
// the process exits immediately after.
func (c *Child) Detach() {
	c.mu.Lock()
	if c.stopping || !c.started {
		c.mu.Unlock()
		return
	}
	// Set before detaching: supervise checks this after Wait returns
	// and respawns when it is false.
	c.stopping = true
	stdin := c.stdin
	tr := c.transport
	c.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if tr != nil {
		_ = tr.Detach()
	}
}

// Request sends one JSON-RPC request and blocks until the matching
// response arrives, ctx is done, or the child stops. The returned
// RawMessage is the response's "result".
func (c *Child) Request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.RequestWithProgress(ctx, method, params, nil)
}

// RequestWithProgress is Request with a handler for each $/progress value the
// child sends for this request. The handler runs on the read goroutine before
// the following response frame, so a value is delivered before the result.
func (c *Child) RequestWithProgress(ctx context.Context, method string, params any, progress func(json.RawMessage)) (json.RawMessage, error) {
	c.pendMu.Lock()
	if c.pending == nil {
		c.pendMu.Unlock()
		return nil, errStopped
	}
	id := c.nextID
	c.nextID++
	ch := make(chan requestResult, 1)
	c.pending[id] = ch
	if progress != nil {
		if c.progress == nil {
			c.progress = make(map[int]func(json.RawMessage))
		}
		c.progress[id] = progress
	}
	c.pendMu.Unlock()

	req := struct {
		JSONRPC string `json:"jsonrpc"`
		ID      int    `json:"id"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{JSONRPC: "2.0", ID: id, Method: method, Params: params}

	err := c.writeFrame(req)
	if err != nil {
		c.pendMu.Lock()
		delete(c.pending, id)
		delete(c.progress, id)
		c.pendMu.Unlock()
		return nil, err
	}

	select {
	case res := <-ch:
		return res.result, res.err
	case <-ctx.Done():
		c.pendMu.Lock()
		delete(c.pending, id)
		delete(c.progress, id)
		c.pendMu.Unlock()
		// Tell the child to end the request it can no longer answer, so a
		// cancelled or stopped turn does not keep an agent (or its OCR
		// subprocess) running. The waiter is gone, so this is best-effort
		// and runs on its own goroutine: a child busy in a handler must
		// never block the caller's return, and a stopped child's write
		// error is ignored.
		go func(id int) {
			_ = c.Notify(cancelRequestMethod, map[string]any{"id": id})
		}(id)
		return nil, ctx.Err()
	}
}

// Notify sends one JSON-RPC notification (no id, no response).
func (c *Child) Notify(method string, params any) error {
	frame := struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
		Params  any    `json:"params,omitempty"`
	}{JSONRPC: "2.0", Method: method, Params: params}
	return c.writeFrame(frame)
}

// StderrLog returns the bounded tail of everything the child has
// written to stderr so far.
func (c *Child) StderrLog() string {
	c.stderrMu.Lock()
	defer c.stderrMu.Unlock()
	return c.stderr.String()
}

// spawn starts one generation of the child process and its read and
// stderr-drain goroutines.
func (c *Child) spawn() error {
	c.mu.Lock()
	tr := c.transport
	c.mu.Unlock()
	if tr == nil {
		tr = c.Transport
		if tr == nil {
			args := append([]string{"acp"}, c.Args...)
			if c.Socket != nil && peerPIDSupported {
				tr = newSocketTransport(c.MarshalBin, c.Dir, args, c.Env, *c.Socket)
			} else {
				tr = newProcessTransport(c.MarshalBin, c.Dir, args, c.Env)
			}
		}
	}

	stdin, stdout, stderr, err := tr.Open()
	if err != nil {
		return err
	}

	readDone := make(chan struct{})
	// Each generation gets its own parent context, so a request in flight
	// ends when this generation's pipe closes (failPending cancels it).
	genCtx, genCancel := context.WithCancel(context.Background())

	c.mu.Lock()
	c.gen++
	c.transport = tr
	c.stdin = stdin
	c.stdout = stdout
	c.stderrPipe = stderr
	c.readDone = readDone
	c.genCtx = genCtx
	c.genCancel = genCancel
	c.mu.Unlock()

	go func() {
		defer close(readDone)
		c.readLoop(stdout)
	}()
	go c.drainStderr(stderr)
	return nil
}

// ended reports whether this Child's process is gone for good: it was started
// and its supervision has finished, because Stop ended it or because a respawn
// after an unexpected exit failed. A Child that has not been started, or whose
// supervisor is still restarting it, has not ended: a restart in flight is a
// process that is coming back, and what asks about it waits for the new
// generation rather than concluding anything.
func (c *Child) ended() bool {
	c.mu.Lock()
	done := c.done
	c.mu.Unlock()
	if done == nil {
		return false
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// Generation reports which spawned process is live, counting from 1, and 0
// before the first spawn. It is bumped inside spawn, before OnRestart is
// called, so a caller comparing it never sees a live replacement under the old
// generation's number.
func (c *Child) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

// signalCurrent sends sig to the generation that is live right now.
// Stop races with supervise respawning, so the process is re-read under
// the mutex instead of captured once: signalling a stale generation
// leaves the replacement running and nothing ever ends supervision.
func (c *Child) signalCurrent(sig os.Signal) {
	_ = c.signalCurrentResult(sig)
}

func (c *Child) signalCurrentResult(sig os.Signal) error {
	c.mu.Lock()
	tr := c.transport
	c.mu.Unlock()
	if tr != nil {
		// Racing with an already-exited generation is benign.
		return tr.Signal(sig)
	}
	return errors.New("bridge: missing runtime transport")
}

// killCurrent SIGKILLs the generation that is live right now. Kill is a
// no-op once Wait has reaped the process.
func (c *Child) killCurrent() {
	c.mu.Lock()
	tr := c.transport
	c.mu.Unlock()
	if tr != nil {
		_ = tr.Kill()
	}
}

// supervise waits for each child generation to exit and respawns it,
// unless Stop marked the Child as stopping. On respawn it fails all
// pending requests and invokes OnRestart.
func (c *Child) supervise() {
	defer close(c.done)
	for {
		c.mu.Lock()
		tr := c.transport
		readDone := c.readDone
		c.mu.Unlock()

		// Drain stdout before reaping. exec's Wait closes the pipes as
		// soon as the process exits, and calling it before all reads
		// have completed discards a reply written just before exit. The
		// drain is bounded, though: a pipe that outlives its process is
		// held open by a grandchild and may never reach EOF, and
		// blocking on it would mean never reaping the child at all. Give
		// it reapGrace, then reap regardless.
		if readDone != nil {
			select {
			case <-readDone:
			case <-time.After(reapGrace):
			}
		}
		// Reap unconditionally: every iteration of this loop owns one
		// generation's process, and only Wait releases it. Skipping this
		// — on a timeout, an error, or a stop — leaves the child a zombie
		// for the daemon's lifetime, unreachable by any later generation.
		//
		// Wait's error is kept rather than discarded: it is the exit status
		// or signal the WARN line below names, and without it the daemon's
		// log says only that the process was respawned (factory worker
		// exit, R1).
		waitErr := tr.Wait()

		// The generation is not over until its output has closed too:
		// Wait closed the read end when it reaped a local process (so the
		// reader is ending), but a transport that owns its streams — a
		// container's socket, or a fake whose Wait is a no-op — may still
		// be delivering frames this generation's callbacks belong to.
		// Joining here also keeps this generation's readLoop from running
		// against the replacement spawned below.
		if readDone != nil {
			<-readDone
		}

		c.mu.Lock()
		stopping := c.stopping
		gen := c.gen
		c.mu.Unlock()
		if stopping {
			// A stop the bridge asked for is not an unexpected exit:
			// nothing about it is logged here.
			c.failPending(errStopped)
			return
		}

		c.logChildExit(waitErr, gen)
		c.failPending(errors.New("bridge: child exited"))
		time.Sleep(restartBackoff)
		if err := c.spawn(); err != nil {
			// Respawn failure leaves the Child without a live process;
			// requests keep failing fast and no further restart is
			// attempted. It is logged the same way, so a child that never
			// comes back is found in the log rather than by the gap.
			slog.Default().Warn("webbridge: child respawn failed",
				"owner", c.ownerLabel(), "generation", gen, "err", err)
			c.failPending(fmt.Errorf("bridge: respawn: %w", err))
			return
		}
		// Stop may have begun while this generation was respawning, in
		// which case it signalled the previous one. Terminate the
		// replacement here; the next iteration reaps it and the stopping
		// check above ends supervision, releasing Stop's wait on done.
		c.mu.Lock()
		stopping = c.stopping
		c.mu.Unlock()
		if stopping {
			c.killCurrent()
			continue
		}
		if c.OnRestart != nil {
			c.OnRestart()
		}
	}
}

// childStderrTailBytes is how much of a dead child's stderr a WARN line
// carries: enough to see why it died, and no more.
const childStderrTailBytes = 2 << 10

// childStderrMask replaces a credential-shaped value in child output.
const childStderrMask = "[REDACTED]"

var (
	// childStderrBearer is a Bearer token, whatever its shape.
	childStderrBearer = regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/=-]{8,}`)
	// childStderrUserinfo is a URL's userinfo: a password echoed in a remote.
	childStderrUserinfo = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/\s@]+@`)
	// childStderrAssignment is the value of an assignment to a name that says
	// it is a credential: "API_KEY=…", "token=…", "authorization: …".
	childStderrAssignment = regexp.MustCompile(`(?i)\b([A-Za-z0-9_-]*(?:api[_-]?key|token|secret|password|passwd|authorization|credential)[A-Za-z0-9_-]*\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s"']+)`)
)

// childStderrCredentialName reports whether an environment variable's name is
// one whose value is a credential, so its value is masked wherever the child
// echoed it.
func childStderrCredentialName(name string) bool {
	upper := strings.ToUpper(name)
	if upper == "AUTHORIZATION" {
		return true
	}
	for _, suffix := range []string{"_KEY", "_TOKEN", "_SECRET", "_PASSWORD", "_PASSWD", "_CREDENTIAL"} {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	return false
}

// logChildExit logs one WARN line about a child process that exited on its
// own, before its pending requests are failed and a replacement is spawned:
// whose process it was, which generation, how it exited and a bounded, masked
// tail of its stderr, so the next occurrence is diagnosable and the line
// carries no secret (factory worker exit, R1).
func (c *Child) logChildExit(waitErr error, gen uint64) {
	slog.Default().Warn("webbridge: child exited unexpectedly",
		"owner", c.ownerLabel(), "generation", gen,
		"status", exitStatus(waitErr), "stderr", c.childStderrTail())
}

// ownerLabel is who this child serves, as a WARN line names it.
func (c *Child) ownerLabel() string {
	if c.Owner == "" {
		return "unknown owner"
	}
	return c.Owner
}

// childStderrTail prepares a dead child's stderr for a WARN line. Every value
// the child's own environment holds under a credential's name is masked, then
// the credential-shaped values a program can print; the text is then cut to
// its last childStderrTailBytes on a rune boundary, with control bytes
// replaced so a terminal escape never reaches the log.
//
// Masking runs before the cut: a value the cut would have left half in the
// clear is masked whole.
func (c *Child) childStderrTail() string {
	c.mu.Lock()
	env := c.Env
	c.mu.Unlock()
	if env == nil {
		env = os.Environ()
	}
	// The longest values first, so a value that contains another is masked
	// whole.
	var values []string
	for _, entry := range env {
		name, value, ok := strings.Cut(entry, "=")
		if ok && len(value) >= 8 && childStderrCredentialName(name) {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	s := c.StderrLog()
	for _, v := range values {
		s = strings.ReplaceAll(s, v, childStderrMask)
	}
	s = childStderrBearer.ReplaceAllString(s, "${1}"+childStderrMask)
	s = childStderrUserinfo.ReplaceAllString(s, "${1}"+childStderrMask+"@")
	s = childStderrAssignment.ReplaceAllStringFunc(s, func(match string) string {
		sub := childStderrAssignment.FindStringSubmatch(match)
		if sub[2] == childStderrMask || sub[2] == "Bearer" || sub[2] == "bearer" {
			// The scheme's own token follows and the bearer pattern
			// already masked it, and nothing else is masked twice.
			return match
		}
		return sub[1] + childStderrMask
	})
	if len(s) > childStderrTailBytes {
		s = s[len(s)-childStderrTailBytes:]
		// Drop a broken leading rune, so the tail starts at a rune boundary.
		for len(s) > 0 && !utf8.RuneStart(s[0]) {
			s = s[1:]
		}
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f:
			return -1
		default:
			return r
		}
	}, s)
}

// failPending delivers err to every pending request and clears the
// correlation map. It also cancels the generation's parent context, so a
// child request still in flight ends instead of waiting on a pipe that is
// already gone. Every dead generation runs this, whether it stopped, exited,
// or failed to respawn.
func (c *Child) failPending(err error) {
	c.mu.Lock()
	genCancel := c.genCancel
	c.mu.Unlock()
	if genCancel != nil {
		genCancel()
	}

	c.pendMu.Lock()
	defer c.pendMu.Unlock()
	for id, ch := range c.pending {
		ch <- requestResult{err: err}
		delete(c.pending, id)
		delete(c.progress, id)
	}
}

// generationContext returns the current generation's parent context, which a
// child request's context derives from. It is read under c.mu so readLoop
// never races a respawn replacing the generation.
func (c *Child) generationContext() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.genCtx == nil {
		return context.Background()
	}
	return c.genCtx
}

// handleCancelRequest ends the child request the $/cancel_request names. A
// cancel for an id that names nothing in flight is ignored. Runs on the read
// goroutine, in arrival order, so a cancel that follows its request always
// finds it registered.
func (c *Child) handleCancelRequest(params json.RawMessage) {
	var p struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(params, &p); err != nil || len(p.ID) == 0 {
		return
	}
	key := compactID(p.ID)
	c.inboundMu.Lock()
	req, ok := c.inbound[key]
	c.inboundMu.Unlock()
	if ok {
		req.cancel()
	}
}

// writeFrame marshals v as one JSON object and writes it plus a
// trailing newline to the child's stdin. Concurrent callers are
// serialized so frames never interleave mid-line. A frame over
// maxFrameBytes is refused before anything is written: the agent's own
// scanner could not read it back, and it would hang up on the frame.
func (c *Child) writeFrame(v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	body = append(body, '\n')
	if len(body) > maxFrameBytes {
		return fmt.Errorf("%w: %d bytes, and the limit is %d", errFrameTooLarge, len(body), maxFrameBytes)
	}

	c.mu.Lock()
	stdin := c.stdin
	stopping := c.stopping
	c.mu.Unlock()
	if stopping || stdin == nil {
		return errStopped
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = stdin.Write(body)
	return err
}

// readLoop demuxes inbound frames: responses (id, no method) go to the
// pending request, frames with a method go to OnNotification. It
// returns when the child's stdout closes or a frame cannot be read; the
// supervision goroutine handles the exit. A read failure that is not a
// shutdown also fails every pending request and kills the generation, so
// an oversized frame surfaces to its caller instead of wedging the pipe.
func (c *Child) readLoop(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxFrameBytes)
	for sc.Scan() {
		line := sc.Bytes()
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(line, &probe); err != nil {
			continue
		}
		methodRaw, hasMethod := probe["method"]
		idRaw, hasID := probe["id"]

		if hasMethod {
			var method string
			if err := json.Unmarshal(methodRaw, &method); err != nil {
				continue
			}
			if method == cancelRequestMethod && !hasID {
				// $/cancel_request is the protocol's own notification,
				// handled here on the read goroutine and in arrival order,
				// so a cancel that follows its request is never missed. It
				// never reaches OnNotification.
				c.handleCancelRequest(probe["params"])
				continue
			}
			if method == progressMethod && !hasID {
				// $/progress belongs to one pending request by its id. Deliver
				// it here, in arrival order before the following response, so
				// a caller's progress callback sees it before the result.
				var p struct {
					ID    json.RawMessage `json:"id"`
					Value json.RawMessage `json:"value"`
				}
				var id int
				if json.Unmarshal(probe["params"], &p) == nil && json.Unmarshal(p.ID, &id) == nil {
					c.pendMu.Lock()
					handler := c.progress[id]
					c.pendMu.Unlock()
					if handler != nil {
						handler(p.Value)
						continue
					}
				}
			}
			if hasID && c.OnRequest != nil {
				// Child-initiated request (e.g. session/request_permission).
				// Register its cancel func before the handler goroutine
				// starts, so a $/cancel_request read next finds it. The
				// raw id is answered back unchanged.
				key := compactID(idRaw)
				ctx, cancel := context.WithCancel(c.generationContext())
				req := &inboundRequest{cancel: cancel}
				c.inboundMu.Lock()
				prior := c.inbound[key]
				c.inbound[key] = req
				c.inboundMu.Unlock()
				if prior != nil {
					// The child reused an id while the earlier request was
					// still in flight: end the one being superseded rather
					// than leave it running until the generation does.
					prior.cancel()
				}
				go c.answerRequest(ctx, req, key, idRaw, method, probe["params"])
				continue
			}
			if c.OnNotification == nil {
				continue
			}
			c.OnNotification(method, probe["params"])
			continue
		}
		if !hasID {
			continue // neither response nor notification: ignore
		}
		var id int
		if err := json.Unmarshal(idRaw, &id); err != nil {
			continue // non-integer id we never assigned
		}

		var resp struct {
			Result json.RawMessage `json:"result"`
			Error  *childError     `json:"error"`
		}
		res := requestResult{}
		if err := json.Unmarshal(line, &resp); err != nil {
			res.err = err
		} else if resp.Error != nil {
			res.err = resp.Error
		} else {
			res.result = resp.Result
		}

		c.pendMu.Lock()
		ch, ok := c.pending[id]
		if ok {
			delete(c.pending, id)
		}
		delete(c.progress, id)
		c.pendMu.Unlock()
		if ok {
			ch <- res
		}
	}

	// A scan error that is not a shutdown means the pipe is unusable: the
	// frame was too long, or the read failed. Fail the pending requests so
	// the caller waiting on this frame sees it, then kill the generation so
	// supervise reaps it and respawns, as it does for any exit. On a
	// shutdown Stop and Detach close the pipe themselves and hand their
	// pending requests errStopped.
	//
	// A closed pipe is not a fault: exec's Wait closes the read end when it
	// reaps a generation whose stdout outlived it (a grandchild holds it),
	// and supervise has already reaped this one. Report nothing and kill
	// nothing — the supervisor's own exit path fails the pending requests.
	if err := sc.Err(); err != nil {
		if errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
			return
		}
		c.mu.Lock()
		stopping := c.stopping
		c.mu.Unlock()
		if !stopping {
			c.failPending(fmt.Errorf("bridge: read child output: %w", err))
			c.killCurrent()
		}
	}
}

// answerRequest invokes OnRequest for one child-initiated request and writes
// the JSON-RPC response back under the request's own raw id, byte for byte.
// Runs on its own goroutine. It removes its own inbound entry when the
// handler returns, so a later cancel for this id names nothing — but only
// the entry it registered: a child that reused the id while this request was
// superseded must keep its successor's registration, or a later
// $/cancel_request would miss a live request.
//
// The request's own cancel func is deferred here for the same reason: readLoop
// registers it for a later $/cancel_request, and nothing else ever releases it,
// so without this every answered request leaks its context until the child
// stops.
func (c *Child) answerRequest(ctx context.Context, req *inboundRequest, key string, id json.RawMessage, method string, params json.RawMessage) {
	defer req.cancel()
	defer func() {
		c.inboundMu.Lock()
		if c.inbound[key] == req {
			delete(c.inbound, key)
		}
		c.inboundMu.Unlock()
	}()
	result, err := c.OnRequest(ctx, method, params)
	if err != nil {
		code, message := -32000, err.Error()
		if errors.Is(err, errRequestCancelled) {
			// The child ended this request itself (P5 R2).
			code, message = -32800, "request cancelled"
		}
		_ = c.writeFrame(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"error":   map[string]any{"code": code, "message": message},
		})
		return
	}
	_ = c.writeFrame(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

// drainStderr copies the child's stderr into the bounded log buffer
// until the pipe closes.
func (c *Child) drainStderr(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			c.appendStderr(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// appendStderr appends p to the stderr tail, dropping the oldest bytes
// once the buffer exceeds stderrCap.
func (c *Child) appendStderr(p []byte) {
	c.stderrMu.Lock()
	defer c.stderrMu.Unlock()
	if len(p) >= stderrCap {
		c.stderr.Reset()
		_, _ = c.stderr.Write(p[len(p)-stderrCap:])
		return
	}
	_, _ = c.stderr.Write(p)
	if c.stderr.Len() > stderrCap {
		tail := c.stderr.Bytes()[c.stderr.Len()-stderrCap:]
		keep := make([]byte, len(tail))
		copy(keep, tail)
		c.stderr.Reset()
		_, _ = c.stderr.Write(keep)
	}
}
