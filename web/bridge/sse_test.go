package bridge

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// sseEvent is one parsed SSE frame.
type sseEvent struct {
	id   string
	data string
}

// sseReadTimeout bounds one event's read. Without it a stream that is open but
// silent blocks until the package's own test timeout, which is exactly how a
// lost event presented itself: a 20-minute hang that named no event. The bound
// turns that into a failure in seconds.
const sseReadTimeout = 10 * time.Second

// readSSEEvent reads one event frame (id/data lines up to the blank
// separator). Comment lines (": ...") are skipped and reading
// continues, so heartbeats do not satisfy a test waiting for an event.
func readSSEEvent(t *testing.T, rd *bufio.Reader) sseEvent {
	t.Helper()
	type read struct {
		ev  sseEvent
		err error
	}
	done := make(chan read, 1)
	go func() {
		ev, err := readSSEEventBlocking(rd)
		done <- read{ev: ev, err: err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("read SSE line: %v", r.err)
		}
		return r.ev
	case <-time.After(sseReadTimeout):
		t.Fatalf("no SSE event within %s: the stream is open and silent", sseReadTimeout)
		return sseEvent{}
	}
}

// readSSEEventBlocking is readSSEEvent's body, off the test's goroutine so a
// silent stream cannot hold it. It must not touch t: the test's cleanup closes
// the response body, and that is what releases it after a timeout.
func readSSEEventBlocking(rd *bufio.Reader) (sseEvent, error) {
	var ev sseEvent
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			return sseEvent{}, err
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if ev.data != "" {
				return ev, nil
			}
		case strings.HasPrefix(line, ":"):
			// heartbeat comment: skip
		case strings.HasPrefix(line, "id: "):
			ev.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "data: "):
			ev.data = strings.TrimPrefix(line, "data: ")
		}
	}
}

// startSSE issues a GET against the handler and returns the response
// plus a reader positioned at the body. The caller cancels the request
// context when done.
func startSSE(t *testing.T, l *EventLog, target string) (*http.Response, *bufio.Reader, context.CancelFunc) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(l.ServeSSE))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+target, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: status %d", target, resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	return resp, bufio.NewReader(resp.Body), cancel
}

func TestSSERequiresSessionID(t *testing.T) {
	l := NewEventLog()
	req := httptest.NewRequest(http.MethodGet, "/api/events", nil)
	rec := httptest.NewRecorder()
	l.ServeSSE(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestSSEFreshConnectStreamsLiveEvents(t *testing.T) {
	l := NewEventLog()
	_, rd, _ := startSSE(t, l, "/api/events?sessionId=s1")

	if _, err := l.Append("s1", map[string]any{"n": 1}); err != nil {
		t.Fatalf("append: %v", err)
	}
	ev := readSSEEvent(t, rd)
	if ev.id != "1" || ev.data != `{"n":1}` {
		t.Fatalf("first event = %+v, want id 1 data {\"n\":1}", ev)
	}
}

func TestSSEReplaysAfterLastEventID(t *testing.T) {
	l := NewEventLog()
	for i := 1; i <= 3; i++ {
		if _, err := l.Append("s1", map[string]any{"n": i}); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	_, rd, _ := startSSE(t, l, "/api/events?sessionId=s1&lastEventId=1")
	ev := readSSEEvent(t, rd)
	if ev.id != "2" {
		t.Fatalf("first replayed id = %q, want 2", ev.id)
	}
	ev = readSSEEvent(t, rd)
	if ev.id != "3" {
		t.Fatalf("second replayed id = %q, want 3", ev.id)
	}

	// Live events continue after the replayed window.
	if _, err := l.Append("s1", map[string]any{"n": 4}); err != nil {
		t.Fatalf("append 4: %v", err)
	}
	ev = readSSEEvent(t, rd)
	if ev.id != "4" {
		t.Fatalf("live event id = %q, want 4", ev.id)
	}
}

func TestSSEOverflowSendsNudge(t *testing.T) {
	l := NewEventLog()
	for i := 1; i <= ringCap+5; i++ {
		if _, err := l.Append("s1", map[string]any{"n": i}); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	// lastEventId 2 is evicted (oldest retained is 6): nudge first,
	// then the retained tail.
	_, rd, _ := startSSE(t, l, "/api/events?sessionId=s1&lastEventId=2")
	ev := readSSEEvent(t, rd)
	if ev.id != "" || ev.data != `{"type":"replay_overflow"}` {
		t.Fatalf("nudge = %+v, want no id, replay_overflow data", ev)
	}
	ev = readSSEEvent(t, rd)
	if ev.id != fmt.Sprintf("%d", 6) {
		t.Fatalf("first retained id = %q, want 6", ev.id)
	}
}

// A daemon that restarted numbers its stream afresh. A page that comes back
// with its old position must be told to start over, and must then get every
// live event, although their ids are lower than the position it brought.
func TestSSEPositionAheadOfTheLogStartsOver(t *testing.T) {
	l := NewEventLog()
	if _, err := l.Append("s1", map[string]any{"n": 1}); err != nil {
		t.Fatalf("append: %v", err)
	}
	_, rd, _ := startSSE(t, l, "/api/events?sessionId=s1&lastEventId=5000")
	if ev := readSSEEvent(t, rd); ev.data != `{"type":"replay_overflow"}` {
		t.Fatalf("first event = %+v, want the nudge", ev)
	}
	if _, err := l.Append("s1", map[string]any{"n": 2}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if ev := readSSEEvent(t, rd); ev.id != "2" {
		t.Fatalf("live event = %+v, want id 2", ev)
	}
}

func TestSSEHeartbeat(t *testing.T) {
	l := NewEventLog()
	l.HeartbeatInterval = 20 * time.Millisecond
	_, rd, cancel := startSSE(t, l, "/api/events?sessionId=s1")
	defer cancel()

	// The connect line comes first, then the heartbeat's own comment.
	if line, err := rd.ReadString('\n'); err != nil || line != ": connected\n" {
		t.Fatalf("first line = %q (err %v), want the connect line", line, err)
	}
	if line, err := rd.ReadString('\n'); err != nil || line != "\n" {
		t.Fatalf("second line = %q (err %v), want the connect frame's blank line", line, err)
	}

	deadline := time.After(2 * time.Second)
	got := make(chan string, 1)
	go func() {
		line, err := rd.ReadString('\n')
		if err != nil {
			got <- "err: " + err.Error()
			return
		}
		got <- line
	}()
	select {
	case line := <-got:
		if !strings.HasPrefix(line, ":") {
			t.Fatalf("first line = %q, want heartbeat comment", line)
		}
	case <-deadline:
		t.Fatal("no heartbeat within 2s")
	}
}

// TestSSEAnnouncesItselfOnConnect pins the comment line a client reads as
// contact. Without it a fresh stream is silent until its first heartbeat
// (25s), and a client that counts lines as contact calls the host unreachable
// meanwhile (app/lib/src/client/event_stream.dart).
func TestSSEAnnouncesItselfOnConnect(t *testing.T) {
	l := NewEventLog()
	l.HeartbeatInterval = time.Hour
	_, rd, cancel := startSSE(t, l, "/api/events?sessionId=s1")
	defer cancel()

	line, err := rd.ReadString('\n')
	if err != nil {
		t.Fatalf("read connect line: %v", err)
	}
	if line != ": connected\n" {
		t.Fatalf("first line = %q, want %q", line, ": connected\n")
	}
}

func TestSSEDisconnectCleansUp(t *testing.T) {
	l := NewEventLog()
	_, _, cancel := startSSE(t, l, "/api/events?sessionId=s1")
	cancel()

	// The handler should notice the cancelled context and unsubscribe.
	waitFor(t, 2*time.Second, "subscriber cleanup", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.subs) == 0
	})
}

func readSSELineWithDeadline(t *testing.T, rd *bufio.Reader) string {
	t.Helper()
	type read struct {
		line string
		err  error
	}
	done := make(chan read, 1)
	go func() {
		line, err := rd.ReadString('\n')
		done <- read{line: line, err: err}
	}()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("read SSE line: %v", got.err)
		}
		return got.line
	case <-time.After(2 * time.Second):
		t.Fatal("no SSE line within the test deadline")
		return ""
	}
}

func assertSSEEOF(t *testing.T, rd *bufio.Reader) {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, rd)
		done <- err
	}()
	select {
	case err := <-done:
		// A canceled upstream can end a chunked response without a final
		// zero chunk; both EOF values mean the downstream stream has ended.
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			t.Fatalf("read stream to EOF: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the stream did not end within the test deadline")
	}
}

// TestShutdownContextClosesEventStream proves a local stream ends when the
// service context is canceled, while a finite request on the same server is
// left to finish on its own.
func TestShutdownContextClosesEventStream(t *testing.T) {
	shutdownCtx, stop := context.WithCancel(context.Background())
	log := NewEventLog()
	s := NewServer(&Registry{}, log, "https://studio.example.com")
	s.SetStreamShutdown(shutdownCtx)

	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	s.mux.HandleFunc("GET /api/finite", func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	t.Cleanup(stop)
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })

	finiteDone := make(chan int, 1)
	go func() {
		resp, err := ts.Client().Get(ts.URL + "/api/finite")
		if err != nil {
			finiteDone <- -1
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		finiteDone <- resp.StatusCode
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the finite request did not enter its handler")
	}

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/events?sessionId=s1", nil)
	if err != nil {
		t.Fatalf("new stream request: %v", err)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", resp.StatusCode)
	}
	rd := bufio.NewReader(resp.Body)
	if got := readSSELineWithDeadline(t, rd); got != ": connected\n" {
		t.Fatalf("first line = %q, want %q", got, ": connected\n")
	}

	stop()
	assertSSEEOF(t, rd)
	waitFor(t, 2*time.Second, "stream unsubscribed", func() bool {
		log.mu.Lock()
		defer log.mu.Unlock()
		return len(log.subs) == 0
	})

	select {
	case code := <-finiteDone:
		t.Fatalf("finite request ended before release with %d", code)
	default:
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case code := <-finiteDone:
		if code != http.StatusOK {
			t.Fatalf("finite request after shutdown = %d, want 200", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the finite request did not finish after release")
	}
}
