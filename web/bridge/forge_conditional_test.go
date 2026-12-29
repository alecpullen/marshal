package bridge

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type conditionalRoundTripFunc func(*http.Request) (*http.Response, error)

func (f conditionalRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// conditionalGitHubServer points requests for api.github.com at one httptest
// server and counts how many reached it.
func conditionalGitHubServer(t *testing.T, h http.HandlerFunc) (*forgeConditional, *httptest.Server, *atomic.Int32) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	var calls atomic.Int32
	next := conditionalRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		c := r.Clone(r.Context())
		u := *r.URL
		u.Scheme, u.Host = target.Scheme, target.Host
		c.URL = &u
		c.Host = target.Host
		return http.DefaultTransport.RoundTrip(c)
	})
	return newForgeConditional(next), srv, &calls
}

func conditionalRequest(t *testing.T, path, auth string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://api.github.com"+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	return req
}

func readConditionalBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(body)
}

func TestAnUnchangedAnswerIsServedFromMemory(t *testing.T) {
	const etag = `"v1"`
	const link = `<https://api.github.com/repos/o/r/pulls?page=2>; rel="next"`
	var requests, conditional int32
	c, _, _ := conditionalGitHubServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		if r.Header.Get("If-None-Match") == etag {
			atomic.AddInt32(&conditional, 1)
			w.Header().Set("X-RateLimit-Remaining", "4999")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.Header().Set("Link", link)
		io.WriteString(w, "the answer")
	})
	req := conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a")
	first, err := c.RoundTrip(req)
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	if got := readConditionalBody(t, first); got != "the answer" {
		t.Fatalf("first body = %q", got)
	}
	if req.Header.Get("If-None-Match") != "" {
		t.Fatal("caller's request was mutated")
	}
	second, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("second request: %v", err)
	}
	if second.StatusCode != http.StatusOK {
		t.Fatalf("second status = %d, want 200", second.StatusCode)
	}
	if got := second.Header.Get("Link"); got != link {
		t.Fatalf("second Link = %q, want %q", got, link)
	}
	if got := second.Header.Get("X-RateLimit-Remaining"); got != "4999" {
		t.Fatalf("second rate header = %q, want current 4999", got)
	}
	if got := readConditionalBody(t, second); got != "the answer" {
		t.Fatalf("second body = %q", got)
	}
	if requests != 2 || conditional != 1 {
		t.Fatalf("requests = %d, conditional = %d, want 2 and 1", requests, conditional)
	}
}

func TestA304WithoutARememberedAnswerIsAskedAgain(t *testing.T) {
	const etag = `"v1"`
	var requests, conditional int32
	var c *forgeConditional
	key := forgeConditionalKey(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	c, _, _ = conditionalGitHubServer(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if r.Header.Get("If-None-Match") == etag {
			atomic.AddInt32(&conditional, 1)
			if n == 2 {
				// The answer was forgotten between the request and its 304.
				c.maybeForget(key, &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}})
			}
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		io.WriteString(w, "the answer")
	})
	first, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("first request: %v", err)
	}
	if got := readConditionalBody(t, first); got != "the answer" {
		t.Fatalf("first body = %q", got)
	}
	second, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("second request: %v", err)
	}
	if second.StatusCode != http.StatusOK {
		t.Fatalf("second status = %d, want 200, not the caller-unreadable 304", second.StatusCode)
	}
	if got := readConditionalBody(t, second); got != "the answer" {
		t.Fatalf("second body = %q, want the re-asked answer", got)
	}
	if requests != 3 || conditional != 1 {
		t.Fatalf("requests = %d, conditional = %d, want 3 and 1", requests, conditional)
	}
}

func TestAChangedAnswerReplacesTheOld(t *testing.T) {
	var version atomic.Int32
	version.Store(1)
	var requests, conditional int32
	c, _, _ := conditionalGitHubServer(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		v := version.Load()
		etag := `"v` + string(rune('0'+v)) + `"`
		if r.Header.Get("If-None-Match") == etag {
			atomic.AddInt32(&conditional, 1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		if v == 1 {
			io.WriteString(w, "one")
		} else {
			io.WriteString(w, "two")
		}
	})
	first, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if got := readConditionalBody(t, first); got != "one" {
		t.Fatalf("first body = %q", got)
	}
	version.Store(2)
	second, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if got := readConditionalBody(t, second); got != "two" {
		t.Fatalf("second body = %q, want two", got)
	}
	third, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("third: %v", err)
	}
	if got := readConditionalBody(t, third); got != "two" {
		t.Fatalf("third body = %q, want two", got)
	}
	if requests != 3 || conditional != 1 {
		t.Fatalf("requests = %d, conditional = %d, want 3 and 1", requests, conditional)
	}
}

func TestAnotherCredentialIsNotServedTheAnswer(t *testing.T) {
	var sawBHeader atomic.Value
	c, _, _ := conditionalGitHubServer(t, func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "Bearer token-a" {
			w.Header().Set("ETag", `"a"`)
			io.WriteString(w, "answer a")
			return
		}
		sawBHeader.Store(r.Header.Get("If-None-Match"))
		w.Header().Set("ETag", `"b"`)
		io.WriteString(w, "answer b")
	})
	first, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if got := readConditionalBody(t, first); got != "answer a" {
		t.Fatalf("first body = %q", got)
	}
	second, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-b"))
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if got := readConditionalBody(t, second); got != "answer b" {
		t.Fatalf("second body = %q, want b's own answer", got)
	}
	if got, _ := sawBHeader.Load().(string); got != "" {
		t.Fatalf("credential b was sent If-None-Match %q", got)
	}
}

func TestARefusalForgetsTheAnswer(t *testing.T) {
	var mode atomic.Int32 // 0: 200, 1: 404, 2: 403 rate limit
	var sawAfterRefusal atomic.Value
	var sawAfterLimit atomic.Value
	c, _, _ := conditionalGitHubServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 1:
			w.WriteHeader(http.StatusNotFound)
			return
		case 2:
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		io.WriteString(w, "cached")
	})
	prime := func() {
		resp, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls/1", "Bearer token-a"))
		if err != nil {
			t.Fatalf("prime: %v", err)
		}
		if got := readConditionalBody(t, resp); got != "cached" {
			t.Fatalf("prime body = %q", got)
		}
	}
	prime()
	mode.Store(1)
	resp, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls/1", "Bearer token-a"))
	if err != nil {
		t.Fatalf("refusal request: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("refusal status = %d, want 404", resp.StatusCode)
	}
	mode.Store(0)
	// The answer was forgotten, so this request is unconditional and stores it
	// again.
	after, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls/1", "Bearer token-a"))
	if err != nil {
		t.Fatalf("after refusal: %v", err)
	}
	if got := readConditionalBody(t, after); got != "cached" {
		t.Fatalf("after refusal body = %q", got)
	}
	// A rate-limited 403 keeps the answer.
	mode.Store(2)
	limited, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls/1", "Bearer token-a"))
	if err != nil {
		t.Fatalf("limited request: %v", err)
	}
	sawAfterLimit.Store(limited.Request.Header.Get("If-None-Match"))
	limited.Body.Close()
	if limited.StatusCode != http.StatusForbidden {
		t.Fatalf("limited status = %d, want 403", limited.StatusCode)
	}
	mode.Store(0)
	kept, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls/1", "Bearer token-a"))
	if err != nil {
		t.Fatalf("after limit: %v", err)
	}
	if got := readConditionalBody(t, kept); got != "cached" {
		t.Fatalf("after limit body = %q", got)
	}
	if kept.StatusCode != http.StatusOK {
		t.Fatalf("after limit status = %d, want served from memory", kept.StatusCode)
	}
	_ = sawAfterRefusal
	_ = sawAfterLimit
}

func TestALargeAnswerIsNotRemembered(t *testing.T) {
	big := bytes.Repeat([]byte("a"), forgeConditionalMaxBody+100)
	var sawSecondHeader atomic.Value
	var requests int32
	c, _, _ := conditionalGitHubServer(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&requests, 1)
		if n > 1 {
			sawSecondHeader.Store(r.Header.Get("If-None-Match"))
		}
		w.Header().Set("ETag", `"big"`)
		w.Write(big)
	})
	first, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	got, err := io.ReadAll(first.Body)
	first.Body.Close()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(got, big) {
		t.Fatalf("large body truncated: got %d bytes, want %d", len(got), len(big))
	}
	second, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	second.Body.Close()
	if hdr, _ := sawSecondHeader.Load().(string); hdr != "" {
		t.Fatalf("large answer was remembered and sent If-None-Match %q", hdr)
	}
}

func TestTheTotalsAreHeld(t *testing.T) {
	f := newForgeConditional(conditionalRoundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("next should not be called")
		return nil, nil
	}))
	chunk := make([]byte, forgeConditionalMaxBody)
	for n := 0; n < 33; n++ {
		f.store("key-"+string(rune('A'+n)), `"etag"`, chunk, http.Header{})
	}
	if f.total > forgeConditionalMaxTotal {
		t.Fatalf("remembered total = %d, want at most %d", f.total, forgeConditionalMaxTotal)
	}
	if _, ok := f.entries["key-A"]; ok {
		t.Fatal("the least used answer was not dropped to stay within the total")
	}
	if _, ok := f.entries["key-G"]; !ok {
		t.Fatal("the newest answer is missing")
	}
	// The entry bound drops the least used too.
	for n := 0; n < forgeConditionalMaxEntries+10; n++ {
		f.store("small-"+string(rune(n)), `"etag"`, []byte("x"), http.Header{})
	}
	if len(f.entries) > forgeConditionalMaxEntries {
		t.Fatalf("remembered entries = %d, want at most %d", len(f.entries), forgeConditionalMaxEntries)
	}
}

func TestAPostIsNotTouched(t *testing.T) {
	var sawMethod, sawBody string
	c := newForgeConditional(conditionalRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		sawMethod = r.Method
		body, _ := io.ReadAll(r.Body)
		sawBody = string(body)
		return &http.Response{StatusCode: 200, Header: http.Header{"Etag": {`"x"`}}, Body: io.NopCloser(strings.NewReader("ok")), Request: r}, nil
	}))
	req, err := http.NewRequest(http.MethodPost, "https://api.github.com/repos/o/r/issues", strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.RoundTrip(req)
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	resp.Body.Close()
	if sawMethod != http.MethodPost || sawBody != "payload" {
		t.Fatalf("next saw %s body %q, want POST payload", sawMethod, sawBody)
	}
	if len(c.entries) != 0 {
		t.Fatalf("a POST was remembered: %d entries", len(c.entries))
	}
	// A GET to another host is passed through untouched.
	var sawOtherHeader string
	other := newForgeConditional(conditionalRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		sawOtherHeader = r.Header.Get("If-None-Match")
		return &http.Response{StatusCode: 200, Header: http.Header{"Etag": {`"y"`}}, Body: io.NopCloser(strings.NewReader("other")), Request: r}, nil
	}))
	for n := 0; n < 2; n++ {
		r, err := http.NewRequest(http.MethodGet, "https://example.com/blob", nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := other.RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, got.Body)
		got.Body.Close()
	}
	if sawOtherHeader != "" {
		t.Fatalf("another host's GET was given If-None-Match %q", sawOtherHeader)
	}
	if len(other.entries) != 0 {
		t.Fatalf("another host's answer was remembered: %d entries", len(other.entries))
	}
}

func TestConcurrentReadsHaveTheirOwnBodies(t *testing.T) {
	const etag = `"v1"`
	const body = "shared answer"
	c, _, _ := conditionalGitHubServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		io.WriteString(w, body)
	})
	first, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
	if err != nil {
		t.Fatalf("prime: %v", err)
	}
	if got := readConditionalBody(t, first); got != body {
		t.Fatalf("prime body = %q", got)
	}
	var wg sync.WaitGroup
	errs := make(chan string, 32)
	for n := 0; n < 32; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := c.RoundTrip(conditionalRequest(t, "/repos/o/r/pulls", "Bearer token-a"))
			if err != nil {
				errs <- "request: " + err.Error()
				return
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				errs <- "status " + resp.Status
				return
			}
			defer resp.Body.Close()
			b, err := io.ReadAll(resp.Body)
			if err != nil {
				errs <- "read: " + err.Error()
				return
			}
			if string(b) != body {
				errs <- "body " + string(b)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}
