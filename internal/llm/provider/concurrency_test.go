package provider

// This file proves per backend that Marshal may hold two requests against one
// provider at the same time: the turn's main request and the conversation
// title (docs/latency-diagnostics/async-title-design.md, assumptions A1 and
// A2). It changes no adapter behaviour.
//
// Every case runs against an in-process httptest server that holds the first
// request mid-stream until a second one arrives, so "both are in flight at
// once" is established by ordering, never by a wall-clock measurement. Each
// hold is bounded by concurrencyHoldTimeout: a regression must fail the test,
// not hang CI.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/llm/schema"
)

const concurrencyHoldTimeout = 5 * time.Second

// wireFormat is one provider's streaming dialect: how to build the adapter
// under test, and how to write a valid stream split at the point where the
// server holds the first response. begin writes the headers and the frame
// carrying first; end writes the frame carrying second plus the format's
// terminal marker.
type wireFormat struct {
	name     string
	path     string
	tokenCap string // the wire field a title-shaped request sets
	begin    func(w http.ResponseWriter, first string)
	end      func(w http.ResponseWriter, second string)

	newProvider func(t *testing.T, baseURL string) Provider
}

var (
	openAICompatibleFormat = wireFormat{
		name:     "openai-compatible",
		path:     "/chat/completions",
		tokenCap: `"max_tokens":32`,
		newProvider: func(t *testing.T, baseURL string) Provider {
			return newTestProvider(t, baseURL)
		},
		begin: func(w http.ResponseWriter, first string) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", first)
		},
		end: func(w http.ResponseWriter, second string) {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", second)
			io.WriteString(w, "data: [DONE]\n\n")
		},
	}

	anthropicFormat = wireFormat{
		name:     "anthropic",
		path:     "/v1/messages",
		tokenCap: `"max_tokens":32`,
		newProvider: func(t *testing.T, baseURL string) Provider {
			return newTestAnthropic(t, baseURL)
		},
		begin: func(w http.ResponseWriter, first string) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":7,\"output_tokens\":0}}}\n\n")
			io.WriteString(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%q}}\n\n", first)
		},
		end: func(w http.ResponseWriter, second string) {
			fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%q}}\n\n", second)
			io.WriteString(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
			io.WriteString(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":4}}\n\n")
			io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		},
	}

	ollamaFormat = wireFormat{
		name:     "ollama-native",
		path:     "/api/chat",
		tokenCap: `"num_predict":32`,
		newProvider: func(t *testing.T, baseURL string) Provider {
			return newTestOllama(t, baseURL)
		},
		begin: func(w http.ResponseWriter, first string) {
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.WriteHeader(http.StatusOK)
			fmt.Fprintf(w, "{\"message\":{\"role\":\"assistant\",\"content\":%q}}\n", first)
		},
		end: func(w http.ResponseWriter, second string) {
			fmt.Fprintf(w, "{\"message\":{\"role\":\"assistant\",\"content\":%q}}\n", second)
			io.WriteString(w, "{\"done\":true,\"done_reason\":\"stop\",\"prompt_eval_count\":7,\"eval_count\":4}\n")
		},
	}

	concurrencyFormats = []wireFormat{
		openAICompatibleFormat,
		anthropicFormat,
		ollamaFormat,
	}
)

func flushResponse(w http.ResponseWriter) {
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
}

func concurrencyRequest(user string, maxTokens *int) schema.ChatRequest {
	return schema.ChatRequest{
		Model:     "test-model",
		Messages:  []schema.ChatMessage{{Role: schema.RoleUser, Content: user}},
		Stream:    true,
		MaxTokens: maxTokens,
	}
}

// recordedRequest is one request the test server saw, captured before the
// body is consumed.
type recordedRequest struct {
	path string
	body []byte
}

// requestLog records requests in arrival order and remembers whether a hold
// expired, which is how a broken adapter surfaces as a failure instead of a
// hang.
type requestLog struct {
	mu       sync.Mutex
	reqs     []recordedRequest
	timedOut bool
}

func (l *requestLog) add(r *http.Request) int {
	body, _ := io.ReadAll(r.Body)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reqs = append(l.reqs, recordedRequest{path: r.URL.Path, body: body})
	return len(l.reqs)
}

func (l *requestLog) snapshot() []recordedRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]recordedRequest(nil), l.reqs...)
}

func (l *requestLog) setTimedOut() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.timedOut = true
}

func (l *requestLog) didTimeOut() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.timedOut
}

// rendezvousServer holds the first request after its opening frame until a
// second request arrives. Only a concurrent second request can release it, so
// a completed round trip proves the adapter had both in flight.
type rendezvousServer struct {
	srv            *httptest.Server
	log            *requestLog
	firstStreaming chan struct{}
	bothArrived    chan struct{}
	releaseOnce    sync.Once
}

func (s *rendezvousServer) signalBothArrived() {
	s.releaseOnce.Do(func() { close(s.bothArrived) })
}

func newRendezvousServer(t *testing.T, f wireFormat, aFirst, aSecond, bFirst, bSecond string) *rendezvousServer {
	t.Helper()
	s := &rendezvousServer{
		log:            &requestLog{},
		firstStreaming: make(chan struct{}),
		bothArrived:    make(chan struct{}),
	}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != f.path {
			http.NotFound(w, r)
			return
		}
		switch s.log.add(r) {
		case 1:
			f.begin(w, aFirst)
			flushResponse(w)
			close(s.firstStreaming)
			select {
			case <-s.bothArrived:
			case <-time.After(concurrencyHoldTimeout):
				s.log.setTimedOut()
			case <-r.Context().Done():
				return
			}
			f.end(w, aSecond)
		default:
			// The second request releases the first before serving itself, so
			// the release proves the two were in flight together.
			s.signalBothArrived()
			f.begin(w, bFirst)
			flushResponse(w)
			f.end(w, bSecond)
		}
	}))
	t.Cleanup(func() {
		s.signalBothArrived()
		s.srv.Close()
	})
	return s
}

// streamResult is the outcome of draining one chat stream.
type streamResult struct {
	text string
	done *schema.ChatEvent
	err  error
}

// collectStream drains a stream to completion, joining answer deltas on top of
// prefix and recording the terminal event. Every read is bounded by
// recvEvent's timeout.
func collectStream(t *testing.T, events <-chan schema.ChatEvent, prefix string) streamResult {
	t.Helper()
	res := streamResult{text: prefix}
	for {
		ev, ok := recvEvent(t, events)
		if !ok {
			if res.done == nil && res.err == nil {
				res.err = errors.New("stream closed without a completion event")
			}
			return res
		}
		switch ev.Type {
		case schema.ChatEventDelta:
			if ev.Kind == schema.DeltaThinking {
				continue
			}
			res.text += ev.Delta
		case schema.ChatEventDone:
			done := ev
			res.done = &done
		case schema.ChatEventError, schema.ChatEventInterrupted:
			res.err = ev.Err
			if res.err == nil {
				res.err = fmt.Errorf("%v event carried no error", ev.Type)
			}
			return res
		}
	}
}

func runConcurrentChat(t *testing.T, f wireFormat) {
	t.Helper()
	srv := newRendezvousServer(t, f, "alpha-", "start", "beta-", "title")
	p := f.newProvider(t, srv.srv.URL)
	ctx := context.Background()

	eventsA, err := p.Chat(ctx, concurrencyRequest("alpha request", nil))
	if err != nil {
		t.Fatalf("Chat(A) returned error: %v", err)
	}
	firstA, ok := recvEvent(t, eventsA)
	if !ok || firstA.Type != schema.ChatEventDelta || firstA.Delta != "alpha-" {
		t.Fatalf("A's first event = %+v ok=%v, want Delta %q", firstA, ok, "alpha-")
	}

	select {
	case <-srv.firstStreaming:
	case <-time.After(concurrencyHoldTimeout):
		t.Fatal("the server never flushed A's opening frame")
	}

	// The server is holding A after its opening frame. Nothing may follow
	// yet: if A had already finished, B would not be concurrent with it.
	select {
	case ev := <-eventsA:
		t.Fatalf("A yielded %+v while the server held it; the streams are not independent", ev)
	default:
	}

	// B is the title-shaped request: different messages, small max_tokens.
	eventsB, err := p.Chat(ctx, concurrencyRequest("beta request", intPtr(32)))
	if err != nil {
		t.Fatalf("Chat(B) returned error while A was streaming: %v", err)
	}
	firstB, ok := recvEvent(t, eventsB)
	if !ok || firstB.Type != schema.ChatEventDelta || firstB.Delta != "beta-" {
		t.Fatalf("B's first event = %+v ok=%v, want Delta %q", firstB, ok, "beta-")
	}

	resA := collectStream(t, eventsA, "alpha-")
	resB := collectStream(t, eventsB, "beta-")

	for _, tc := range []struct {
		name string
		got  streamResult
		want string
	}{
		{"A", resA, "alpha-start"},
		{"B", resB, "beta-title"},
	} {
		if tc.got.err != nil {
			t.Fatalf("%s stream failed: %v", tc.name, tc.got.err)
		}
		if tc.got.done == nil {
			t.Fatalf("%s stream produced no completion event", tc.name)
		}
		if tc.got.text != tc.want {
			t.Fatalf("%s text = %q, want %q (a crossed stream)", tc.name, tc.got.text, tc.want)
		}
	}
	if strings.Contains(resA.text, "beta") {
		t.Fatalf("A's stream carried B's text: %q", resA.text)
	}
	if strings.Contains(resB.text, "alpha") {
		t.Fatalf("B's stream carried A's text: %q", resB.text)
	}

	if srv.log.didTimeOut() {
		t.Fatal("the first request was never joined by a second; the adapter did not run them concurrently")
	}
	recs := srv.log.snapshot()
	if len(recs) != 2 {
		t.Fatalf("server saw %d requests, want 2", len(recs))
	}
	for i, rec := range recs {
		if rec.path != f.path {
			t.Fatalf("request %d went to %q, want %q", i+1, rec.path, f.path)
		}
	}

	// Building B must not mutate A's request: the two bodies differ exactly
	// where this test made them differ.
	if !strings.Contains(string(recs[0].body), "alpha request") || strings.Contains(string(recs[0].body), "beta request") {
		t.Fatalf("A's recorded body is not A's: %s", recs[0].body)
	}
	if !strings.Contains(string(recs[1].body), "beta request") || strings.Contains(string(recs[1].body), "alpha request") {
		t.Fatalf("B's recorded body is not B's: %s", recs[1].body)
	}
	if string(recs[0].body) == string(recs[1].body) {
		t.Fatal("A and B were sent identical bodies; the differing fields were lost")
	}
	if !strings.Contains(string(recs[1].body), f.tokenCap) {
		t.Fatalf("B's body is missing the title-sized cap %s: %s", f.tokenCap, recs[1].body)
	}
}

// TestConcurrentChatOpenAICompatible proves two /chat/completions streams run
// at once without sharing state.
func TestConcurrentChatOpenAICompatible(t *testing.T) {
	runConcurrentChat(t, openAICompatibleFormat)
}

// TestConcurrentChatAnthropic proves two /v1/messages streams run at once
// without sharing state.
func TestConcurrentChatAnthropic(t *testing.T) {
	runConcurrentChat(t, anthropicFormat)
}

// TestConcurrentChatOllamaNative proves two /api/chat streams run at once
// without sharing state.
func TestConcurrentChatOllamaNative(t *testing.T) {
	runConcurrentChat(t, ollamaFormat)
}

// abortServer streams the first request until the test releases it and never
// answers any later request. That lets a test abort a second request without
// disturbing the first: the hold does not depend on the aborted request.
type abortServer struct {
	srv        *httptest.Server
	log        *requestLog
	aStreaming chan struct{}
	startOne   sync.Once
	releaseACh chan struct{}
	releaseOne sync.Once
	stop       chan struct{}
	stopOnce   sync.Once
}

func (s *abortServer) releaseA() { s.releaseOne.Do(func() { close(s.releaseACh) }) }
func (s *abortServer) halt()     { s.stopOnce.Do(func() { close(s.stop) }) }

func newAbortServer(t *testing.T, f wireFormat) *abortServer {
	t.Helper()
	s := &abortServer{
		log:        &requestLog{},
		aStreaming: make(chan struct{}),
		releaseACh: make(chan struct{}),
		stop:       make(chan struct{}),
	}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != f.path {
			http.NotFound(w, r)
			return
		}
		switch s.log.add(r) {
		case 1:
			f.begin(w, "alpha-")
			flushResponse(w)
			s.startOne.Do(func() { close(s.aStreaming) })
			select {
			case <-s.releaseACh:
			case <-s.stop:
				return
			case <-time.After(concurrencyHoldTimeout):
			}
			f.end(w, "start")
		default:
			// Hold the aborted request open with no response at all, so only
			// the client-side abort can end it.
			select {
			case <-s.stop:
			case <-time.After(concurrencyHoldTimeout):
			}
		}
	}))
	t.Cleanup(func() {
		s.halt()
		s.releaseA()
		s.srv.Close()
	})
	return s
}

// chatWithTimeout calls Chat on its own goroutine so an adapter that never
// returns fails the test instead of hanging it.
func chatWithTimeout(t *testing.T, p Provider, ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	t.Helper()
	type result struct {
		events <-chan schema.ChatEvent
		err    error
	}
	ch := make(chan result, 1)
	go func() {
		events, err := p.Chat(ctx, req)
		ch <- result{events: events, err: err}
	}()
	select {
	case r := <-ch:
		return r.events, r.err
	case <-time.After(concurrencyHoldTimeout):
		t.Fatalf("Chat did not return within %s", concurrencyHoldTimeout)
		return nil, nil
	}
}

// abortError reports why an aborted request ended, whether the adapter
// surfaced it synchronously or as a stream event.
func abortError(t *testing.T, events <-chan schema.ChatEvent, err error) error {
	t.Helper()
	if err != nil {
		return err
	}
	if events == nil {
		return errors.New("Chat returned neither an error nor a stream")
	}
	for {
		ev, ok := recvEvent(t, events)
		if !ok {
			return errors.New("the aborted stream closed without an error")
		}
		if ev.Type == schema.ChatEventError || ev.Type == schema.ChatEventInterrupted {
			if ev.Err == nil {
				return fmt.Errorf("%v event carried no error", ev.Type)
			}
			return ev.Err
		}
	}
}

func runAbortCase(t *testing.T, f wireFormat, want error, makeCtx func(context.Context) (context.Context, context.CancelFunc)) {
	t.Helper()
	srv := newAbortServer(t, f)
	p := f.newProvider(t, srv.srv.URL)

	eventsA, err := p.Chat(context.Background(), concurrencyRequest("alpha request", nil))
	if err != nil {
		t.Fatalf("Chat(A) returned error: %v", err)
	}
	firstA, ok := recvEvent(t, eventsA)
	if !ok || firstA.Type != schema.ChatEventDelta || firstA.Delta != "alpha-" {
		t.Fatalf("A's first event = %+v ok=%v, want Delta %q", firstA, ok, "alpha-")
	}
	select {
	case <-srv.aStreaming:
	case <-time.After(concurrencyHoldTimeout):
		t.Fatal("the server never started A's stream")
	}

	ctxB, cancelB := makeCtx(context.Background())
	defer cancelB()
	eventsB, errB := chatWithTimeout(t, p, ctxB, concurrencyRequest("beta request", intPtr(32)))
	if got := abortError(t, eventsB, errB); !errors.Is(got, want) {
		t.Fatalf("B did not abort as expected: err = %v, want %v", got, want)
	}

	// A must be untouched by B's abort.
	srv.releaseA()
	resA := collectStream(t, eventsA, "alpha-")
	if resA.err != nil {
		t.Fatalf("A failed after B aborted: %v", resA.err)
	}
	if resA.text != "alpha-start" {
		t.Fatalf("A text = %q after B aborted, want %q", resA.text, "alpha-start")
	}
	if resA.done == nil {
		t.Fatal("A produced no completion event after B aborted")
	}
}

// TestConcurrentChatAbortIsPerRequest pins the behaviour a call-time title
// budget relies on: cancelling or timing out one request leaves the other
// streaming to completion.
func TestConcurrentChatAbortIsPerRequest(t *testing.T) {
	for _, f := range concurrencyFormats {
		t.Run(f.name, func(t *testing.T) {
			t.Run("cancel", func(t *testing.T) {
				runAbortCase(t, f, context.Canceled, func(parent context.Context) (context.Context, context.CancelFunc) {
					ctx, cancel := context.WithCancel(parent)
					cancel() // cancelled before the request is made
					return ctx, func() {}
				})
			})
			t.Run("deadline", func(t *testing.T) {
				runAbortCase(t, f, context.DeadlineExceeded, func(parent context.Context) (context.Context, context.CancelFunc) {
					return context.WithTimeout(parent, 100*time.Millisecond)
				})
			})
		})
	}
}

// serializingServer models a backend with num_parallel = 1: the first request
// streams to completion, and the second is accepted but parked without a
// response until the first one finishes.
type serializingServer struct {
	srv         *httptest.Server
	log         *requestLog
	aStreaming  chan struct{}
	startOne    sync.Once
	bArrived    chan struct{}
	bArrivedOne sync.Once
	releaseACh  chan struct{}
	releaseOne  sync.Once
	stop        chan struct{}
	stopOnce    sync.Once

	mu            sync.Mutex
	aFinished     bool
	bSawAFinished bool
}

func (s *serializingServer) releaseA() { s.releaseOne.Do(func() { close(s.releaseACh) }) }
func (s *serializingServer) halt()     { s.stopOnce.Do(func() { close(s.stop) }) }

func (s *serializingServer) sawAFinishedBeforeB() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bSawAFinished
}

func newSerializingServer(t *testing.T, f wireFormat) *serializingServer {
	t.Helper()
	s := &serializingServer{
		log:        &requestLog{},
		aStreaming: make(chan struct{}),
		bArrived:   make(chan struct{}),
		releaseACh: make(chan struct{}),
		stop:       make(chan struct{}),
	}
	aDone := make(chan struct{})
	var aDoneOnce sync.Once
	closeADone := func() { aDoneOnce.Do(func() { close(aDone) }) }

	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != f.path {
			http.NotFound(w, r)
			return
		}
		switch s.log.add(r) {
		case 1:
			f.begin(w, "alpha-")
			flushResponse(w)
			s.startOne.Do(func() { close(s.aStreaming) })
			select {
			case <-s.releaseACh:
			case <-s.stop:
				closeADone()
				return
			case <-time.After(concurrencyHoldTimeout):
			}
			f.end(w, "start")
			s.mu.Lock()
			s.aFinished = true
			s.mu.Unlock()
			closeADone()
		default:
			s.bArrivedOne.Do(func() { close(s.bArrived) })
			select {
			case <-aDone:
			case <-s.stop:
				return
			case <-time.After(concurrencyHoldTimeout):
			}
			s.mu.Lock()
			s.bSawAFinished = s.aFinished
			s.mu.Unlock()
			f.begin(w, "beta-")
			flushResponse(w)
			f.end(w, "title")
		}
	}))
	t.Cleanup(func() {
		s.halt()
		s.releaseA()
		s.srv.Close()
	})
	return s
}

func runSerializingProvider(t *testing.T, f wireFormat) {
	t.Helper()
	srv := newSerializingServer(t, f)
	p := f.newProvider(t, srv.srv.URL)

	eventsA, err := p.Chat(context.Background(), concurrencyRequest("alpha request", nil))
	if err != nil {
		t.Fatalf("Chat(A) returned error: %v", err)
	}
	firstA, ok := recvEvent(t, eventsA)
	if !ok || firstA.Type != schema.ChatEventDelta || firstA.Delta != "alpha-" {
		t.Fatalf("A's first event = %+v ok=%v, want Delta %q", firstA, ok, "alpha-")
	}
	select {
	case <-srv.aStreaming:
	case <-time.After(concurrencyHoldTimeout):
		t.Fatal("the server never started A's stream")
	}

	type result struct {
		events <-chan schema.ChatEvent
		err    error
	}
	bResult := make(chan result, 1)
	go func() {
		events, err := p.Chat(context.Background(), concurrencyRequest("beta request", intPtr(32)))
		bResult <- result{events: events, err: err}
	}()

	select {
	case <-srv.bArrived:
	case <-time.After(concurrencyHoldTimeout):
		t.Fatal("B never reached the backend while A was streaming")
	}

	// B is parked. The adapter must wait for the backend rather than fail,
	// apply a client-side timeout, or drop the stream.
	select {
	case r := <-bResult:
		if r.err != nil {
			t.Fatalf("B failed while the backend was serializing: %v", r.err)
		}
		t.Fatal("B produced a stream while the backend was still serving A")
	case <-time.After(150 * time.Millisecond):
	}

	// Completing A must release B.
	srv.releaseA()
	resA := collectStream(t, eventsA, "alpha-")
	if resA.err != nil {
		t.Fatalf("A failed: %v", resA.err)
	}
	if resA.text != "alpha-start" {
		t.Fatalf("A text = %q, want %q", resA.text, "alpha-start")
	}
	if resA.done == nil {
		t.Fatal("A produced no completion event")
	}

	var res result
	select {
	case res = <-bResult:
	case <-time.After(concurrencyHoldTimeout):
		t.Fatal("B's Chat never returned after A completed")
	}
	if res.err != nil {
		t.Fatalf("Chat(B) returned error: %v", res.err)
	}
	firstB, ok := recvEvent(t, res.events)
	if !ok || firstB.Type != schema.ChatEventDelta || firstB.Delta != "beta-" {
		t.Fatalf("B's first event = %+v ok=%v, want Delta %q", firstB, ok, "beta-")
	}
	resB := collectStream(t, res.events, "beta-")
	if resB.err != nil {
		t.Fatalf("B failed: %v", resB.err)
	}
	if resB.text != "beta-title" {
		t.Fatalf("B text = %q, want %q", resB.text, "beta-title")
	}
	if resB.done == nil {
		t.Fatal("B produced no completion event")
	}
	if !srv.sawAFinishedBeforeB() {
		t.Fatal("B was served before A completed; the server did not model a serializing backend")
	}
}

// TestConcurrentChatSerializingProvider documents the shape item 1 relies on
// when the join grace expires: a backend that serves one request at a time
// accepts the second and answers it once the first completes. A client-side
// timeout the adapter cannot be configured out of would fail here.
func TestConcurrentChatSerializingProvider(t *testing.T) {
	for _, f := range concurrencyFormats {
		t.Run(f.name, func(t *testing.T) {
			runSerializingProvider(t, f)
		})
	}
}
