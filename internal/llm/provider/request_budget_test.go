package provider

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// budgetStreamServer is a fake inference provider whose responses stream: it
// sends headers and one chunk, then holds the exchange open until released by
// stream id, so a test can observe exactly how many requests are in flight at
// once and finish one stream at a time.
type budgetStreamServer struct {
	srv *httptest.Server

	mu      sync.Mutex
	streams map[string]*budgetStreamState
	active  int
	peak    int
}

type budgetStreamState struct {
	arrived bool
	release chan struct{}
	once    sync.Once
}

var budgetStreamSeq atomic.Int64

func newBudgetStreamServer(t *testing.T) *budgetStreamServer {
	t.Helper()
	s := &budgetStreamServer{streams: make(map[string]*budgetStreamState)}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Budget-Stream")
		if id == "" {
			id = fmt.Sprintf("anon-%d", budgetStreamSeq.Add(1))
		}
		st := s.stream(id)
		s.mu.Lock()
		st.arrived = true
		s.active++
		if s.active > s.peak {
			s.peak = s.active
		}
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			s.active--
			s.mu.Unlock()
		}()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: one\n\n")
		if fl != nil {
			fl.Flush()
		}
		select {
		case <-st.release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "data: done\n\n")
		if fl != nil {
			fl.Flush()
		}
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// stream returns the state for id, creating it on first use.
func (s *budgetStreamServer) stream(id string) *budgetStreamState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.streams[id]
	if !ok {
		st = &budgetStreamState{release: make(chan struct{})}
		s.streams[id] = st
	}
	return st
}

// register prepares an id before the request is sent, so nothing races the
// handler's own creation of the same state.
func (s *budgetStreamServer) register(id string) { s.stream(id) }

// release finishes one stream: its handler writes its last chunk and returns,
// and the client sees EOF once it reads the body.
func (s *budgetStreamServer) release(id string) {
	st := s.stream(id)
	st.once.Do(func() { close(st.release) })
}

// awaitArrival waits for the stream id to reach the provider.
func (s *budgetStreamServer) awaitArrival(t *testing.T, id string, within time.Duration) {
	t.Helper()
	s.waitFor(t, "arrival of "+id, within, func() bool {
		st, ok := s.streams[id]
		return ok && st.arrived
	})
}

// expectNoArrival fails when the stream id reaches the provider in time.
func (s *budgetStreamServer) expectNoArrival(t *testing.T, id string, within time.Duration) {
	t.Helper()
	time.Sleep(within)
	s.mu.Lock()
	st, ok := s.streams[id]
	arrived := ok && st.arrived
	s.mu.Unlock()
	if arrived {
		t.Fatalf("stream %s reached the provider while the budget was full", id)
	}
}

// waitFor polls cond until it holds or the timeout passes.
func (s *budgetStreamServer) waitFor(t *testing.T, what string, within time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		s.mu.Lock()
		ok := cond()
		s.mu.Unlock()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", within, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// awaitIdle waits until no request is in flight at the provider.
func (s *budgetStreamServer) awaitIdle(t *testing.T, within time.Duration) {
	t.Helper()
	s.waitFor(t, "the provider to be idle", within, func() bool { return s.active == 0 })
}

// peakCount is the most requests the provider has held at once.
func (s *budgetStreamServer) peakCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peak
}

// resetPeak starts a new peak measurement from the current in-flight count.
func (s *budgetStreamServer) resetPeak() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peak = s.active
}

// cappedProvider builds an inference provider whose client is gated by budget.
func cappedProvider(t *testing.T, name, baseURL string, budget *RequestBudget) *OpenAICompatible {
	t.Helper()
	p, err := NewOpenAICompatible(Options{Name: name, BaseURL: baseURL, APIKey: "fixture", Budget: budget})
	if err != nil {
		t.Fatalf("provider %q: %v", name, err)
	}
	return p
}

// heldStream is one in-flight provider call whose response body is held open.
type heldStream struct {
	id     string
	resp   *http.Response
	cancel context.CancelFunc
}

// startRaw opens one streaming call under id and returns once the provider has
// answered with headers, so the exchange holds its slot.
func startRaw(s *budgetStreamServer, client *http.Client, baseURL, id string) (*http.Response, context.CancelFunc, error) {
	s.register(id)
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/chat/completions", strings.NewReader(`{}`))
	if err != nil {
		cancel()
		return nil, nil, err
	}
	req.Header.Set("X-Budget-Stream", id)
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	return resp, cancel, nil
}

func startStream(t *testing.T, s *budgetStreamServer, client *http.Client, baseURL string) heldStream {
	t.Helper()
	id := fmt.Sprintf("stream-%d", budgetStreamSeq.Add(1))
	resp, cancel, err := startRaw(s, client, baseURL, id)
	if err != nil {
		t.Fatalf("start stream %s: %v", id, err)
	}
	return heldStream{id: id, resp: resp, cancel: cancel}
}

// drain finishes one stream and returns its slot: the handler ends the stream
// (EOF) and the test reads it to the end.
func drain(s *budgetStreamServer, st heldStream) {
	s.release(st.id)
	_, _ = io.Copy(io.Discard, st.resp.Body)
	_ = st.resp.Body.Close()
	if st.cancel != nil {
		st.cancel()
	}
}

// assertFullCapacity proves the budget's whole capacity is available: slots
// concurrent calls all reach the provider, then drain.
func assertFullCapacity(t *testing.T, s *budgetStreamServer, client *http.Client, slots int) {
	t.Helper()
	s.awaitIdle(t, 5*time.Second)
	s.resetPeak()
	streams := make([]heldStream, 0, slots)
	for i := 0; i < slots; i++ {
		st := startStream(t, s, client, s.srv.URL)
		streams = append(streams, st)
		s.awaitArrival(t, st.id, 5*time.Second)
	}
	if got := s.peakCount(); got != slots {
		t.Fatalf("peak concurrent requests = %d, want %d: capacity was not fully restored", got, slots)
	}
	for _, st := range streams {
		drain(s, st)
	}
	s.awaitIdle(t, 5*time.Second)
}

// TestProviderRequestBudgetAcrossProcesses pins the per-profile request budget:
// eight calls hold the slots, a ninth waits, and every release path — EOF, body
// close, transport failure, cancellation and process exit — returns capacity
// exactly once. It also proves a child process shares the budget and that a
// restarted client over the same lease directory observes the held capacity.
func TestProviderRequestBudgetAcrossProcesses(t *testing.T) {
	t.Run("eight slots hold and a ninth waits", func(t *testing.T) {
		dir := t.TempDir()
		s := newBudgetStreamServer(t)
		budget := &RequestBudget{Dir: dir, Slots: 8}
		// Eight independent provider clients — each with its own gate and
		// transport, as separate processes would have — share one lease dir.
		clients := make([]*http.Client, 8)
		for i := range clients {
			clients[i] = cappedProvider(t, fmt.Sprintf("alpha-%d", i), s.srv.URL, budget).httpClient
		}
		held := make([]heldStream, 0, 8)
		for i := range clients {
			st := startStream(t, s, clients[i], s.srv.URL)
			held = append(held, st)
			s.awaitArrival(t, st.id, 5*time.Second)
		}
		if got := s.peakCount(); got != 8 {
			t.Fatalf("peak concurrent requests = %d, want 8", got)
		}

		// A ninth call waits: nothing reaches the provider while all eight
		// slots are held.
		type ninthResult struct {
			resp *http.Response
			err  error
		}
		const ninthID = "ninth"
		ninth := make(chan ninthResult, 1)
		go func() {
			resp, _, err := startRaw(s, clients[0], s.srv.URL, ninthID)
			ninth <- ninthResult{resp: resp, err: err}
		}()
		s.expectNoArrival(t, ninthID, 150*time.Millisecond)

		// Closing a held body returns its slot once; the waiting call proceeds.
		if err := held[0].resp.Body.Close(); err != nil {
			t.Fatalf("close held body: %v", err)
		}
		held[0].cancel()
		s.awaitArrival(t, ninthID, 5*time.Second)
		var nr ninthResult
		select {
		case nr = <-ninth:
		case <-time.After(5 * time.Second):
			t.Fatal("the waiting call did not start after a slot was released")
		}
		if nr.err != nil {
			t.Fatalf("waiting call: %v", nr.err)
		}
		// Reaching EOF returns the slot as well: release the handler that
		// finishes the stream, then read it to EOF.
		s.release(ninthID)
		if _, err := io.Copy(io.Discard, nr.resp.Body); err != nil {
			t.Fatalf("read waiting call to EOF: %v", err)
		}
		_ = nr.resp.Body.Close()

		// The other seven held streams finish normally (EOF), returning their
		// slots.
		for _, st := range held[1:] {
			drain(s, st)
		}

		// All eight slots are free again: no release path leaked or
		// double-returned one.
		assertFullCapacity(t, s, cappedProvider(t, "alpha", s.srv.URL, budget).httpClient, 8)
	})

	t.Run("transport failure returns capacity", func(t *testing.T) {
		dir := t.TempDir()
		s := newBudgetStreamServer(t)
		budget := &RequestBudget{Dir: dir, Slots: 8}
		// A provider whose endpoint refuses the connection: the gate acquired a
		// slot for the attempt, and the failed attempt must return it.
		dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		deadURL := dead.URL
		dead.Close()
		failing := cappedProvider(t, "alpha-dead", deadURL, budget)
		req, err := http.NewRequest(http.MethodPost, deadURL+"/v1/chat/completions", strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		if resp, err := failing.httpClient.Do(req); err == nil {
			if resp != nil {
				_ = resp.Body.Close()
			}
			t.Fatal("a call to a closed provider succeeded")
		}
		assertFullCapacity(t, s, cappedProvider(t, "alpha", s.srv.URL, budget).httpClient, 8)
	})

	t.Run("cancellation closes the body and returns capacity", func(t *testing.T) {
		dir := t.TempDir()
		s := newBudgetStreamServer(t)
		budget := &RequestBudget{Dir: dir, Slots: 8}
		client := cappedProvider(t, "alpha", s.srv.URL, budget).httpClient
		st := startStream(t, s, client, s.srv.URL)
		s.awaitArrival(t, st.id, 5*time.Second)
		// Cancel while the stream is held open: the gate's watcher closes the
		// response body, which returns the slot.
		st.cancel()
		_, _ = io.Copy(io.Discard, st.resp.Body)
		_ = st.resp.Body.Close()
		s.awaitIdle(t, 5*time.Second)
		assertFullCapacity(t, s, client, 8)
	})

	t.Run("a profile without a limit runs while capped slots are held", func(t *testing.T) {
		dir := t.TempDir()
		s := newBudgetStreamServer(t)
		budget := &RequestBudget{Dir: dir, Slots: 8}
		capped := cappedProvider(t, "alpha", s.srv.URL, budget).httpClient
		held := make([]heldStream, 0, 8)
		for i := 0; i < 8; i++ {
			st := startStream(t, s, capped, s.srv.URL)
			held = append(held, st)
			s.awaitArrival(t, st.id, 5*time.Second)
		}
		// An uncapped profile is not gated by alpha's full budget.
		uncapped, err := NewOpenAICompatible(Options{Name: "beta", BaseURL: s.srv.URL, APIKey: "fixture"})
		if err != nil {
			t.Fatalf("uncapped provider: %v", err)
		}
		free := startStream(t, s, uncapped.httpClient, s.srv.URL)
		s.awaitArrival(t, free.id, 5*time.Second)
		for _, st := range held {
			drain(s, st)
		}
		drain(s, free)
	})

	t.Run("a child process shares the budget", func(t *testing.T) {
		dir := t.TempDir()
		s := newBudgetStreamServer(t)
		budget := &RequestBudget{Dir: dir, Slots: 8}
		client := cappedProvider(t, "alpha", s.srv.URL, budget).httpClient
		held := make([]heldStream, 0, 7)
		for i := 0; i < 7; i++ {
			st := startStream(t, s, client, s.srv.URL)
			held = append(held, st)
			s.awaitArrival(t, st.id, 5*time.Second)
		}
		// The child takes the eighth slot in the shared lease directory.
		child, stdout, stdin := spawnSlotHelper(t, dir, 8, "hold")
		defer killHelper(child)
		expectHelperLine(t, stdout, "LOCKED")

		// The eighth slot is held by the child, so another call waits.
		const eighthID = "eighth"
		waiting := make(chan *http.Response, 1)
		errs := make(chan error, 1)
		go func() {
			resp, _, err := startRaw(s, client, s.srv.URL, eighthID)
			if err != nil {
				errs <- err
				return
			}
			waiting <- resp
		}()
		s.expectNoArrival(t, eighthID, 150*time.Millisecond)

		// The child releases its slot; the waiting call proceeds.
		if _, err := io.WriteString(stdin, "release\n"); err != nil {
			t.Fatalf("signal child: %v", err)
		}
		expectHelperLine(t, stdout, "RELEASED")
		if err := child.Wait(); err != nil {
			t.Fatalf("child exit: %v", err)
		}
		s.awaitArrival(t, eighthID, 5*time.Second)
		select {
		case err := <-errs:
			t.Fatalf("waiting call: %v", err)
		case resp := <-waiting:
			s.release(eighthID)
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		case <-time.After(5 * time.Second):
			t.Fatal("waiting call did not start after the child released its slot")
		}
		for _, st := range held {
			drain(s, st)
		}
	})

	t.Run("process exit returns capacity", func(t *testing.T) {
		dir := t.TempDir()
		child, stdout, _ := spawnSlotHelper(t, dir, 1, "exit")
		defer killHelper(child)
		expectHelperLine(t, stdout, "LOCKED")
		// The helper exits without releasing; the OS drops the flock with the
		// process, so the one slot is free again.
		if err := child.Wait(); err != nil {
			t.Fatalf("helper exit: %v", err)
		}
		s := newBudgetStreamServer(t)
		budget := &RequestBudget{Dir: dir, Slots: 1}
		client := cappedProvider(t, "alpha", s.srv.URL, budget).httpClient
		assertFullCapacity(t, s, client, 1)
	})

	t.Run("a restarted client observes the held lease", func(t *testing.T) {
		dir := t.TempDir()
		s := newBudgetStreamServer(t)
		budget := &RequestBudget{Dir: dir, Slots: 1}
		first := cappedProvider(t, "alpha", s.srv.URL, budget).httpClient
		held := startStream(t, s, first, s.srv.URL)
		s.awaitArrival(t, held.id, 5*time.Second)

		// A fresh provider (a restarted worker or daemon) over the same lease
		// directory sees the slot is held: the lease lives in the file, not in
		// the first client's memory.
		second := cappedProvider(t, "alpha-restarted", s.srv.URL, budget).httpClient
		const restartedID = "restarted"
		waiting := make(chan error, 1)
		got := make(chan *http.Response, 1)
		go func() {
			resp, _, err := startRaw(s, second, s.srv.URL, restartedID)
			if err != nil {
				waiting <- err
				return
			}
			got <- resp
		}()
		s.expectNoArrival(t, restartedID, 150*time.Millisecond)

		// Ending the held stream returns the slot; the restarted client
		// proceeds.
		drain(s, held)
		s.awaitArrival(t, restartedID, 5*time.Second)
		select {
		case err := <-waiting:
			t.Fatalf("restarted client: %v", err)
		case resp := <-got:
			s.release(restartedID)
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		case <-time.After(5 * time.Second):
			t.Fatal("the restarted client did not start after the slot was released")
		}
	})
}

// TestProviderRequestBudgetAdapterCoverage pins that the gate sits beneath both
// inference adapters the pilot uses: OpenAI-compatible and native Ollama.
func TestProviderRequestBudgetAdapterCoverage(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(baseURL string, budget *RequestBudget) (*http.Client, error)
	}{
		{"openai_compatible", func(baseURL string, budget *RequestBudget) (*http.Client, error) {
			p, err := NewOpenAICompatible(Options{Name: "alpha", BaseURL: baseURL, APIKey: "fixture", Budget: budget})
			if err != nil {
				return nil, err
			}
			return p.httpClient, nil
		}},
		{"ollama", func(baseURL string, budget *RequestBudget) (*http.Client, error) {
			p, err := NewOllamaNative(Options{Name: "beta", BaseURL: baseURL, APIKey: "fixture", Budget: budget})
			if err != nil {
				return nil, err
			}
			return p.httpClient, nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			s := newBudgetStreamServer(t)
			budget := &RequestBudget{Dir: dir, Slots: 1}
			client, err := tc.build(s.srv.URL, budget)
			if err != nil {
				t.Fatalf("build provider: %v", err)
			}
			held := startStream(t, s, client, s.srv.URL)
			s.awaitArrival(t, held.id, 5*time.Second)
			// A second concurrent call waits behind the single slot.
			const secondID = "second"
			second := make(chan *http.Response, 1)
			secondErr := make(chan error, 1)
			go func() {
				resp, _, err := startRaw(s, client, s.srv.URL, secondID)
				if err != nil {
					secondErr <- err
					return
				}
				second <- resp
			}()
			s.expectNoArrival(t, secondID, 150*time.Millisecond)
			if got := s.peakCount(); got != 1 {
				t.Fatalf("peak concurrent requests = %d, want 1", got)
			}
			drain(s, held)
			s.awaitArrival(t, secondID, 5*time.Second)
			select {
			case err := <-secondErr:
				t.Fatalf("second call: %v", err)
			case resp := <-second:
				s.release(secondID)
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			case <-time.After(5 * time.Second):
				t.Fatal("the second call did not start after the slot was released")
			}
		})
	}
}

func TestRequestBudgetsMappingRoundTrip(t *testing.T) {
	budgets := map[string]RequestBudget{"alpha": {Dir: "/tmp/slots/alpha", Slots: 8}}
	raw, err := FormatRequestBudgets(budgets)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseRequestBudgets(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["alpha"].Slots != 8 || got["alpha"].Dir != "/tmp/slots/alpha" {
		t.Fatalf("round trip = %+v, want %+v", got, budgets)
	}
	if empty, err := ParseRequestBudgets(""); err != nil || empty != nil {
		t.Fatalf("empty mapping = %+v %v, want nil nil", empty, err)
	}
	for _, bad := range []string{
		`not json`,
		`{"alpha":{"dir":"","slots":4}}`,
		`{"alpha":{"dir":"/tmp","slots":-1}}`,
		`{" alpha": {"dir":"/tmp","slots":1}}`,
	} {
		if _, err := ParseRequestBudgets(bad); err == nil {
			t.Fatalf("mapping %q was accepted", bad)
		}
	}
	// A profile named with zero slots is uncapped, so it is dropped.
	zero, err := ParseRequestBudgets(`{"alpha":{"dir":"/tmp","slots":0}}`)
	if err != nil || zero != nil {
		t.Fatalf("zero-slot mapping = %+v %v, want nil nil", zero, err)
	}
}

// TestProviderSlotHelperProcess is the child half of the cross-process budget
// tests: it leases one slot in the shared directory and then either holds it
// until told to release or exits without releasing. It is inert in the normal
// test run.
func TestProviderSlotHelperProcess(t *testing.T) {
	if os.Getenv("MARSHAL_SLOT_HELPER") != "1" {
		return
	}
	dir := os.Getenv("MARSHAL_SLOT_DIR")
	slots, err := strconv.Atoi(os.Getenv("MARSHAL_SLOT_SLOTS"))
	if err != nil || slots <= 0 || dir == "" {
		fmt.Fprintln(os.Stderr, "helper: missing slot directory or slot count")
		os.Exit(2)
	}
	gate := &slotGate{dir: dir, slots: slots}
	lease, err := gate.acquire(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper: acquire: %v\n", err)
		os.Exit(2)
	}
	fmt.Println("LOCKED")
	if os.Getenv("MARSHAL_SLOT_MODE") == "exit" {
		// Exit without releasing: the OS drops the flock with the process.
		os.Exit(0)
	}
	if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err != nil {
		fmt.Fprintf(os.Stderr, "helper: wait for release: %v\n", err)
		os.Exit(2)
	}
	lease.release()
	fmt.Println("RELEASED")
	os.Exit(0)
}

// spawnSlotHelper starts the helper process holding one slot in dir.
func spawnSlotHelper(t *testing.T, dir string, slots int, mode string) (*exec.Cmd, *bufio.Reader, io.WriteCloser) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProviderSlotHelperProcess$")
	cmd.Env = append(os.Environ(),
		"MARSHAL_SLOT_HELPER=1",
		"MARSHAL_SLOT_DIR="+dir,
		"MARSHAL_SLOT_SLOTS="+strconv.Itoa(slots),
		"MARSHAL_SLOT_MODE="+mode,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("helper stdout: %v", err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("helper stdin: %v", err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	return cmd, bufio.NewReader(stdout), stdin
}

// expectHelperLine reads the helper's next output line and checks it.
func expectHelperLine(t *testing.T, stdout *bufio.Reader, want string) {
	t.Helper()
	type line struct {
		text string
		err  error
	}
	got := make(chan line, 1)
	go func() {
		text, err := stdout.ReadString('\n')
		got <- line{strings.TrimSpace(text), err}
	}()
	select {
	case l := <-got:
		if l.err != nil {
			t.Fatalf("helper output: %v", l.err)
		}
		if l.text != want {
			t.Fatalf("helper output = %q, want %q", l.text, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("helper did not print %q", want)
	}
}

// killHelper stops a helper the test no longer needs. It is safe after Wait.
func killHelper(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
