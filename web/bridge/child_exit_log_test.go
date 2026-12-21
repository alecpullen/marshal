// web/bridge/child_exit_log_test.go — a child process that exits on its own
// is one WARN line naming whose process it was, its generation, how it exited
// and a bounded, masked tail of its stderr, so the next occurrence is
// diagnosable (factory worker exit, R1).
package bridge

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// exitingTransport is a fake transport whose first generation writes to its
// stderr and then exits on its own, as a `marshal acp` process that dies
// does, and whose replacement stays up until the bridge stops it. The first
// generation's Wait reports waitErr (or nil once the bridge signals it), and
// every Open after the first fails with openFail when the test set one.
//
// The first generation cannot exit until the test closes allow, and the test
// closes it only once the line it wrote is in the Child's stderr log, so the
// WARN line about the exit always carries the tail the test asserts on.
type exitingTransport struct {
	lines    string
	waitErr  error
	openFail error

	allow chan struct{} // closed by the test to let the dying generation exit
	exit  chan error    // the dying generation's Wait result
	done  chan struct{} // closed once by the bridge's signal or kill
	once  sync.Once

	mu    sync.Mutex
	opens int
	out   *io.PipeWriter
}

func newExitingTransport(lines string, waitErr error) *exitingTransport {
	return &exitingTransport{
		lines: lines, waitErr: waitErr,
		allow: make(chan struct{}), exit: make(chan error, 1), done: make(chan struct{}),
	}
}

func (t *exitingTransport) Open() (io.WriteCloser, io.ReadCloser, io.ReadCloser, error) {
	t.mu.Lock()
	opens := t.opens + 1
	if opens > 1 && t.openFail != nil {
		t.mu.Unlock()
		return nil, nil, nil, t.openFail
	}
	t.opens = opens
	t.mu.Unlock()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	if opens == 1 {
		// Written once the Child drains stderr: a pipe write blocks until
		// the read end reads.
		go func() {
			_, _ = io.WriteString(errW, t.lines)
			_ = errW.Close()
		}()
	} else {
		_ = errW.Close()
	}
	go func() { _, _ = io.Copy(io.Discard, inR) }()
	t.mu.Lock()
	t.out = outW
	t.mu.Unlock()
	if opens == 1 {
		// The process exited on its own: its stdout and stdin close with it,
		// and its Wait reports the exit once the test lets it.
		_ = outW.Close()
		_ = inW.Close()
		go func() {
			<-t.allow
			t.exit <- t.waitErr
		}()
	}
	return inW, outR, errR, nil
}

func (t *exitingTransport) Wait() error {
	select {
	case err := <-t.exit:
		return err
	case <-t.done:
		return nil
	}
}

func (t *exitingTransport) Signal(os.Signal) error {
	t.mu.Lock()
	out := t.out
	t.mu.Unlock()
	if out != nil {
		_ = out.Close()
	}
	t.once.Do(func() { close(t.done) })
	return nil
}

func (t *exitingTransport) Kill() error { return t.Signal(nil) }

func (t *exitingTransport) Detach() error { return t.Kill() }

func (t *exitingTransport) opensCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.opens
}

// captureChildLogs routes the bridge's WARN lines into a buffer a test reads
// while the bridge writes to it, and shrinks the respawn backoff so the
// replacement comes up at once.
func captureChildLogs(t *testing.T) *syncBuffer {
	t.Helper()
	sink := &syncBuffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	backoff := restartBackoff
	restartBackoff = time.Millisecond
	t.Cleanup(func() { restartBackoff = backoff })
	return sink
}

// logLines answers the logged lines that carry text, trimmed of their newline.
func logLines(sink *syncBuffer, text string) []string {
	var found []string
	for _, line := range strings.Split(sink.String(), "\n") {
		if line != "" && strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	return found
}

// TestChildUnexpectedExitIsLogged: a process that exits on its own logs one
// WARN line naming the owner it served, its generation, its exit status and
// the tail of its stderr with any credential masked, and then respawns.
func TestChildUnexpectedExitIsLogged(t *testing.T) {
	sink := captureChildLogs(t)

	const secret = "sk-live-0123456789abcdef"
	const tail = "last line before the exit"
	// The first line is older than the bounded tail, so it must be dropped;
	// the bearer line is inside the tail and must be masked.
	lines := "first line too old for the tail\n" +
		strings.Repeat("pad ", 700) + "\n" +
		tail + "\n" +
		"Authorization: Bearer " + secret + "\n"
	tr := newExitingTransport(lines, errors.New("exit status 2"))
	c := &Child{Transport: tr, Owner: "agent worker-7"}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop() })

	waitFor(t, 5*time.Second, "the dying generation's stderr", func() bool {
		return strings.Contains(c.StderrLog(), tail)
	})
	close(tr.allow)

	waitFor(t, 5*time.Second, "the unexpected exit to be logged", func() bool {
		return len(logLines(sink, "child exited unexpectedly")) == 1
	})
	waitFor(t, 5*time.Second, "the replacement generation", func() bool {
		return tr.opensCount() == 2
	})

	logged := logLines(sink, "child exited unexpectedly")
	if len(logged) != 1 {
		t.Fatalf("the unexpected exit logged %d WARN lines, want 1: %q", len(logged), sink.String())
	}
	line := logged[0]
	for _, want := range []string{
		`owner="agent worker-7"`,
		"generation=1",
		"exit status 2",
		tail,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("the WARN line does not carry %q: %q", want, line)
		}
	}
	if strings.Contains(line, secret) {
		t.Errorf("the WARN line carries the secret: %q", line)
	}
	if !strings.Contains(line, "[REDACTED]") {
		t.Errorf("the WARN line carries no masked credential: %q", line)
	}
	if strings.Contains(line, "first line too old") {
		t.Errorf("the WARN line carries stderr older than the bounded tail: %q", line)
	}
}

// TestChildStopIsNotLoggedAsExit: an exit the bridge asked for through Stop
// logs nothing as an unexpected exit.
func TestChildStopIsNotLoggedAsExit(t *testing.T) {
	sink := captureChildLogs(t)

	tr := newExitingTransport("helper ready\n", errors.New("exit status 2"))
	c := &Child{Transport: tr, Owner: "project /work/one"}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, 5*time.Second, "the generation's stderr", func() bool {
		return strings.Contains(c.StderrLog(), "helper ready")
	})
	c.Stop()

	if logged := logLines(sink, "child exited unexpectedly"); len(logged) != 0 {
		t.Fatalf("a deliberate stop logged an unexpected exit: %q", logged)
	}
	if logged := logLines(sink, "respawn failed"); len(logged) != 0 {
		t.Fatalf("a deliberate stop logged a respawn failure: %q", logged)
	}
}

// TestChildRespawnFailureIsLogged: a respawn that fails is logged as a WARN
// line naming the error, so a child that never comes back is reported.
func TestChildRespawnFailureIsLogged(t *testing.T) {
	sink := captureChildLogs(t)

	tr := newExitingTransport("helper ready\n", errors.New("exit status 2"))
	tr.openFail = errors.New("respawn refused")
	c := &Child{Transport: tr, Owner: "agent worker-8"}
	if err := c.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { c.Stop() })

	waitFor(t, 5*time.Second, "the generation's stderr", func() bool {
		return strings.Contains(c.StderrLog(), "helper ready")
	})
	close(tr.allow)

	waitFor(t, 5*time.Second, "the failed respawn to be logged", func() bool {
		return len(logLines(sink, "respawn failed")) == 1
	})
	logged := logLines(sink, "respawn failed")
	if !strings.Contains(logged[0], "respawn refused") {
		t.Fatalf("the respawn failure does not name its error: %q", logged[0])
	}
	if !strings.Contains(logged[0], `owner="agent worker-8"`) {
		t.Fatalf("the respawn failure does not name its owner: %q", logged[0])
	}
}
