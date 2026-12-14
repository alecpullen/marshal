package bridge

import (
	"bufio"
	"compress/gzip"
	"errors"
	"mime"
	"net"
	"net/http"
	"strings"
)

// The web listener gzips the API's JSON answers for a client that admits it.
// The Studio's first factory request is tens of megabytes of JSON, and over a
// slow relayed link the browser drops an uncompressed transfer of that size,
// which reaches the page as a bare "Failed to fetch". JSON compresses an order
// of magnitude, so the transfer finishes.
//
// Only the web listener wraps the mux (ServeHTTP). The local socket's clients
// are on this machine, where the bytes are cheap and the CPU is not, and the
// socket's attach upgrades and restart progress stream never pass through it.
//
// What is never compressed: an event stream or anything else that is not JSON
// (the response's Content-Type decides, once its headers are written), a
// response that already names a Content-Encoding (a host forward relaying a
// compressed answer), a partial or empty-bodied status, a HEAD, and a
// connection that is hijacked for an upgrade.

// gzipAPI answers next's /api/ responses gzipped when the request asks for it.
// Other paths (the Studio's assets, /mcp, previews) pass through untouched.
func gzipAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.Method == http.MethodHead || !acceptsGzip(r) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer gw.finish()
		next.ServeHTTP(gw, r)
	})
}

// acceptsGzip reports whether the request prefers gzip to the identity coding,
// by the reading the Studio's assets use (studioEncodingQuality).
func acceptsGzip(r *http.Request) bool {
	gzipQuality, identityQuality := studioEncodingQuality(r.Header.Values("Accept-Encoding"))
	return gzipQuality > 0 && gzipQuality >= identityQuality
}

// gzipResponseWriter decides, when the handler commits its headers (the first
// WriteHeader, Write or Flush), whether the body goes through gzip, and then
// holds to that decision.
type gzipResponseWriter struct {
	http.ResponseWriter
	decided  bool
	gz       *gzip.Writer
	hijacked bool
}

// jsonContentType reports whether a Content-Type names a JSON document.
func jsonContentType(contentType string) bool {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return false
	}
	return media == "application/json" || strings.HasSuffix(media, "+json")
}

// decide runs once, with the status the handler is about to send.
func (g *gzipResponseWriter) decide(status int) {
	if g.decided {
		return
	}
	g.decided = true
	h := g.Header()
	// Vary names what the answer depends on whether or not this one is
	// compressed, so a cache never serves a gzipped body to a client that did
	// not ask. Only the responses this wrapper may compress carry it.
	if jsonContentType(h.Get("Content-Type")) {
		h.Add("Vary", "Accept-Encoding")
	}
	switch {
	case status == http.StatusNotModified:
		// A 304 has no body to compress, but its validator must be the one the
		// full answer sends: that answer's ETag is weakened below, and the
		// client revalidates with whichever it last saw.
		if etag := h.Get("ETag"); etag != "" && !strings.HasPrefix(etag, "W/") && jsonContentType(h.Get("Content-Type")) {
			h.Set("ETag", "W/"+etag)
		}
		return
	case status < 200, status == http.StatusNoContent, status == http.StatusPartialContent:
		return
	case h.Get("Content-Encoding") != "" || !jsonContentType(h.Get("Content-Type")):
		return
	}
	h.Set("Content-Encoding", "gzip")
	// The length is the plain body's, which this response no longer carries.
	h.Del("Content-Length")
	if etag := h.Get("ETag"); etag != "" && !strings.HasPrefix(etag, "W/") {
		h.Set("ETag", "W/"+etag)
	}
	g.gz = gzip.NewWriter(g.ResponseWriter)
}

func (g *gzipResponseWriter) WriteHeader(status int) {
	if !g.hijacked {
		g.decide(status)
	}
	g.ResponseWriter.WriteHeader(status)
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if !g.decided {
		g.WriteHeader(http.StatusOK)
	}
	if g.gz != nil {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

// Flush pushes what has been written to the client: a compressed stream is
// flushed to a block boundary first, so a handler that flushes incrementally
// still delivers each piece when it says.
func (g *gzipResponseWriter) Flush() {
	if !g.decided {
		g.WriteHeader(http.StatusOK)
	}
	if g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Hijack hands the connection over untouched: an upgraded connection speaks
// its own protocol, and nothing this wrapper wrote would belong in it.
func (g *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hj, ok := g.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("bridge: the response writer does not support hijacking")
	}
	conn, rw, err := hj.Hijack()
	if err == nil {
		g.hijacked = true
		g.decided = true
	}
	return conn, rw, err
}

// Unwrap lets http.ResponseController reach the writer underneath for the
// controls this wrapper does not intercept (deadlines, full duplex).
func (g *gzipResponseWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

// finish writes the gzip trailer once the handler has returned. A handler that
// wrote nothing still gets its implicit 200, as net/http would send.
func (g *gzipResponseWriter) finish() {
	if g.gz != nil {
		_ = g.gz.Close()
	}
}
