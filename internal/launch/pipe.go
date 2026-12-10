package launch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"marshal/internal/acp"
	"marshal/internal/acp/service"
	"marshal/internal/acpclient/rpc"
	"marshal/internal/app"
)

// serverStopTimeout bounds how long a close waits for the agent's server
// goroutine to return.
const serverStopTimeout = 5 * time.Second

// agentConn is one pass's connection: the embedding serving the runtime, the
// server's goroutine, and the client the TUI runs on.
type agentConn struct {
	emb  *acp.Embedding
	host *rpc.Host
	sess *rpc.Session
	rt   *app.Runtime

	cancel context.CancelFunc
	done   chan struct{}
	lostCh chan struct{}

	mu       sync.Mutex
	serveErr error
	closed   bool
	lostFlag bool
}

// loggerOf is the runtime's logger, or the default one when it has none.
func loggerOf(rt *app.Runtime) *slog.Logger {
	if rt != nil && rt.Logger != nil {
		return rt.Logger
	}
	return slog.Default()
}

// dialAgent adopts rt with the pair, serves it on the agent's end of a pipe
// (wrapped by wrap when it is not nil), dials the client's end and attaches
// rt's session.
func dialAgent(ctx context.Context, rt *app.Runtime, host *service.Host, sess *service.Session, wrap func(io.ReadWriteCloser) io.ReadWriteCloser) (*agentConn, error) {
	emb, err := acp.NewEmbedding(acp.EmbeddingConfig{Logger: loggerOf(rt), MaxFrameBytes: rpc.MaxFrameBytes})
	if err != nil {
		return nil, fmt.Errorf("launch: build the embedding: %w", err)
	}
	if err := emb.Adopt(rt, host, sess); err != nil {
		_ = emb.Close(context.Background())
		return nil, fmt.Errorf("launch: adopt the runtime: %w", err)
	}

	client, agent := rpc.Pipe()
	var agentEnd io.ReadWriteCloser = agent
	if wrap != nil {
		agentEnd = wrap(agent)
	}

	// The server's context does not end with the signal context: the TUI's own
	// shutdown still makes calls, and they must be answered (decision 7).
	serveCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	c := &agentConn{emb: emb, rt: rt, cancel: cancel, done: make(chan struct{}), lostCh: make(chan struct{})}
	go func() {
		defer close(c.done)
		serveErr := emb.Serve(serveCtx, agentEnd)
		c.mu.Lock()
		c.serveErr = serveErr
		c.mu.Unlock()
	}()

	// SecretPrompt: this process IS the TUI, so its front-end can raise the
	// masked sudo dialog. An embedded session's capability is actually stamped
	// in process (internal/app/embedded.go sets it directly, and no viewer
	// observer runs on this path), so this declaration is inert here today; it
	// is sent so the connection's answer is truthful and stays correct if this
	// path ever grows an observer. A client that cannot render the dialog never
	// sets it.
	clientHost, err := rpc.Dial(serveCtx, client, rpc.DialOptions{SharedFilesystem: true, AgentVersion: acp.AgentVersion, SecretPrompt: true})
	if err != nil {
		_ = c.close(context.Background())
		return nil, fmt.Errorf("launch: dial the agent: %w", err)
	}
	c.host = clientHost

	clientSess, err := clientHost.Attach(serveCtx, rt.SessionID)
	if err != nil {
		_ = c.close(context.Background())
		return nil, fmt.Errorf("launch: attach %q: %w", rt.SessionID, err)
	}
	c.sess = clientSess

	// lost closes when the connection ends on its own, before close claims the
	// shutdown. close records a loss that lands in the window between the
	// caller's last look and the claim (see markLost), so a connection that
	// dies just as the user quits is still reported.
	go c.watchLoss(clientHost.Done())
	return c, nil
}

// watchLoss marks the connection lost when either end of it ends, unless close
// claimed the shutdown first. Both ends have to be watched: the client's host
// reports the end once its reader reaches EOF, and the server's goroutine
// returns as soon as its own read fails, and those are separate goroutines
// either of which can be first. Recording the loss once, outside the select,
// is what keeps a connection whose server left first from going unnoticed: in
// run 48527458229 the server's goroutine returned before the client had seen
// its EOF, the watcher took the done arm and returned, and the program's
// context was never cancelled (R11).
func (c *agentConn) watchLoss(clientDone <-chan struct{}) {
	select {
	case <-clientDone:
	case <-c.done:
	}
	c.mu.Lock()
	claimed := c.closed
	c.mu.Unlock()
	if !claimed {
		c.markLost()
	}
}

// lost is closed when the connection ended before close claimed the shutdown.
func (c *agentConn) lost() <-chan struct{} { return c.lostCh }

// connectionLost reports whether the connection ended on its own. Read it
// after close: close records a loss that landed while it was claiming the
// shutdown, which a look beforehand would miss.
func (c *agentConn) connectionLost() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lostFlag
}

// markLost closes lostCh at most once, so the watcher and close can both
// record the same loss.
func (c *agentConn) markLost() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lostFlag {
		return
	}
	c.lostFlag = true
	close(c.lostCh)
}

// err is the agent's error once the connection is lost: the server's, or else
// the client's.
func (c *agentConn) err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.serveErr != nil {
		return c.serveErr
	}
	if c.host != nil {
		return c.host.Err()
	}
	return nil
}

// close closes the client, stops the server and waits for it, then closes the
// embedding. A service never outlives the runtime it reads: the embedding's
// Close releases the service, and launch closes the runtime only afterwards.
func (c *agentConn) close(ctx context.Context) error {
	c.mu.Lock()
	alreadyClosed := c.closed
	lostBefore := false
	if !alreadyClosed {
		c.closed = true
		// The connection may have died between the caller's last look at lost
		// and this claim, and host.Close below would then make it look like a
		// shutdown we asked for. Record it here, where the claim is made.
		if c.host != nil {
			select {
			case <-c.host.Done():
				lostBefore = true
			default:
			}
		}
	}
	c.mu.Unlock()
	if alreadyClosed {
		return nil
	}
	if lostBefore {
		c.markLost()
	}

	var errs []error
	if c.host != nil {
		if err := c.host.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	c.cancel()
	select {
	case <-c.done:
	case <-time.After(serverStopTimeout):
		loggerOf(c.rt).Warn("launch: the agent's server did not stop; closing anyway")
	}
	if err := c.emb.Close(ctx); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// withAgentConn wraps the agent's end of each pass's pipe.
func withAgentConn(wrap func(io.ReadWriteCloser) io.ReadWriteCloser) Option {
	return func(o *options) { o.agentConnWrap = wrap }
}

// withServed hands each pass's service pair to fn before the program runs.
func withServed(fn func(*service.Host, *service.Session)) Option {
	return func(o *options) { o.onServed = fn }
}
