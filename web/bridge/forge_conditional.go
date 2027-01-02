package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"sync"
)

// forgeConditional is a RoundTripper that asks GitHub for a resource only when
// it changed. It remembers the last 200 answer to each GET that carried an
// ETag, sends that ETag, and answers a 304 with the remembered body as a 200.
type forgeConditional struct {
	next http.RoundTripper
	// mu guards what is remembered. It is never held during a request.
	mu sync.Mutex
	// entries and order are the remembered answers, the least used last.
	entries map[string]*forgeConditionalEntry
	order   []string
	total   int
}

// The bounds on what is remembered. An answer over the first is not kept.
const (
	forgeConditionalMaxBody    = 1 << 20
	forgeConditionalMaxTotal   = 32 << 20
	forgeConditionalMaxEntries = 1024
)

type forgeConditionalEntry struct {
	etag   string
	body   []byte
	header http.Header
}

func newForgeConditional(next http.RoundTripper) *forgeConditional {
	return &forgeConditional{next: next, entries: map[string]*forgeConditionalEntry{}}
}

// forgeConditionalEligible reports whether req is a GitHub API GET this
// transport may make conditional: a GET without a body to api.github.com or
// under an Enterprise API's /api/v3 root, and one that does not already set a
// conditional or range header.
func forgeConditionalEligible(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodGet {
		return false
	}
	if req.Body != nil && req.Body != http.NoBody {
		return false
	}
	if req.Header.Get("If-None-Match") != "" || req.Header.Get("Range") != "" {
		return false
	}
	if req.URL.Hostname() == "api.github.com" {
		return true
	}
	return strings.HasPrefix(req.URL.Path, "/api/v3")
}

// forgeConditionalKey names one remembered answer: the full URL, the Accept
// header and a digest of the Authorization header. The credential itself is
// never stored, and one account is never served another's answer.
func forgeConditionalKey(req *http.Request) string {
	digest := sha256.Sum256([]byte(req.Header.Get("Authorization")))
	return req.URL.String() + "\x00" + req.Header.Get("Accept") + "\x00" + hex.EncodeToString(digest[:])
}

func (f *forgeConditional) RoundTrip(req *http.Request) (*http.Response, error) {
	if !forgeConditionalEligible(req) {
		return f.next.RoundTrip(req)
	}
	key := forgeConditionalKey(req)
	if etag := f.rememberedETag(key); etag != "" {
		// Do not change the caller's request: clone it before adding the header.
		clone := req.Clone(req.Context())
		clone.Header.Set("If-None-Match", etag)
		req = clone
	}
	resp, err := f.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusNotModified:
		return f.fromRemembered(req, key, resp)
	case resp.StatusCode == http.StatusOK:
		return f.remember(key, resp)
	}
	f.maybeForget(key, resp)
	return resp, nil
}

func (f *forgeConditional) rememberedETag(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	entry, ok := f.entries[key]
	if !ok {
		return ""
	}
	f.touchLocked(key)
	return entry.etag
}

// remember reads a 200's body, keeps it when it carries an ETag and fits the
// bound, and hands the caller a body with the same bytes. A body over the
// bound is passed on whole and not remembered.
func (f *forgeConditional) remember(key string, resp *http.Response) (*http.Response, error) {
	buf, err := io.ReadAll(io.LimitReader(resp.Body, forgeConditionalMaxBody+1))
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	var whole io.ReadCloser
	if len(buf) > forgeConditionalMaxBody {
		// Over the bound: pass the caller every byte, reading the rest from the
		// original body as it goes.
		whole = &forgeConditionalJoinedBody{Reader: io.MultiReader(bytes.NewReader(buf), resp.Body), closer: resp.Body}
	} else {
		resp.Body.Close()
		whole = io.NopCloser(bytes.NewReader(buf))
	}
	resp.Body = whole
	if etag := resp.Header.Get("ETag"); etag != "" && len(buf) <= forgeConditionalMaxBody {
		f.store(key, etag, buf, resp.Header)
	}
	return resp, nil
}

type forgeConditionalJoinedBody struct {
	io.Reader
	closer io.Closer
}

func (b *forgeConditionalJoinedBody) Close() error { return b.closer.Close() }

func (f *forgeConditional) store(key, etag string, body []byte, header http.Header) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if old, ok := f.entries[key]; ok {
		f.total -= len(old.body)
	}
	f.entries[key] = &forgeConditionalEntry{etag: etag, body: append([]byte(nil), body...), header: header.Clone()}
	f.total += len(body)
	f.touchLocked(key)
	for len(f.entries) > forgeConditionalMaxEntries || f.total > forgeConditionalMaxTotal {
		if len(f.order) == 0 {
			break
		}
		oldest := f.order[len(f.order)-1]
		f.order = f.order[:len(f.order)-1]
		if e, ok := f.entries[oldest]; ok {
			f.total -= len(e.body)
			delete(f.entries, oldest)
		}
	}
}

// touchLocked moves key to the front of order, so the least used entry is
// last and the first dropped.
func (f *forgeConditional) touchLocked(key string) {
	for n, k := range f.order {
		if k == key {
			f.order = append(f.order[:n], f.order[n+1:]...)
			break
		}
	}
	f.order = append([]string{key}, f.order...)
}

func (f *forgeConditional) fromRemembered(req *http.Request, key string, resp *http.Response) (*http.Response, error) {
	f.mu.Lock()
	entry, ok := f.entries[key]
	var etag string
	var body []byte
	var header http.Header
	if ok {
		f.touchLocked(key)
		etag, body, header = entry.etag, entry.body, entry.header.Clone()
	}
	f.mu.Unlock()
	resp.Body.Close()
	if !ok {
		// The remembered answer was evicted or forgotten between the request
		// and its 304. The caller never set If-None-Match, so it cannot read a
		// 304: ask again unconditionally and pass on what comes back.
		unconditional := req.Clone(req.Context())
		unconditional.Header.Del("If-None-Match")
		retried, err := f.next.RoundTrip(unconditional)
		if err != nil {
			return nil, err
		}
		if retried.StatusCode == http.StatusOK {
			return f.remember(key, retried)
		}
		return retried, nil
	}
	resp.StatusCode = http.StatusOK
	resp.Status = "200 OK"
	resp.ContentLength = int64(len(body))
	if header == nil {
		header = http.Header{}
	}
	// The remembered headers stay, with those the 304 carries put over them,
	// so Link stays and the rate limit headers are current.
	for k, values := range resp.Header {
		header[k] = append([]string(nil), values...)
	}
	resp.Header = header
	resp.Header.Set("ETag", etag)
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

// maybeForget drops a remembered answer when the forge refused it, except for
// a 403 that is only a rate limit, which leaves the answer valid.
func (f *forgeConditional) maybeForget(key string, resp *http.Response) {
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
	default:
		return
	}
	if resp.StatusCode == http.StatusForbidden && forgeConditionalRateLimited(resp) {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if e, ok := f.entries[key]; ok {
		f.total -= len(e.body)
		delete(f.entries, key)
	}
	for n, k := range f.order {
		if k == key {
			f.order = append(f.order[:n], f.order[n+1:]...)
			break
		}
	}
}

func forgeConditionalRateLimited(resp *http.Response) bool {
	return strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0" ||
		resp.Header.Get("Retry-After") != ""
}
