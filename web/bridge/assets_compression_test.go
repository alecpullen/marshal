package bridge

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStudioGzipNegotiation(t *testing.T) {
	dir, srv := writeStudio(t)
	body := strings.Repeat("Flutter studio asset\n", 4096)
	for _, name := range []string{"main.dart.js", "canvaskit.wasm"} {
		t.Run(name, func(t *testing.T) {
			source := filepath.Join(dir, name)
			if err := os.WriteFile(source, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			var encoded bytes.Buffer
			gz := gzip.NewWriter(&encoded)
			if _, err := io.WriteString(gz, body); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(source+".gz", encoded.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}

			request := func(method string, headers http.Header) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, "/"+name, nil)
				req.Header = headers
				rec := httptest.NewRecorder()
				srv.studioHandler().ServeHTTP(rec, req)
				return rec
			}

			for _, test := range []struct {
				name     string
				accept   []string
				encoding string
				status   int
			}{
				{"no header", nil, "", 200},
				{"empty header", []string{""}, "", 200},
				{"common browser header", []string{"gzip, deflate, br"}, "gzip", 200},
				{"case and weights", []string{" GZIP ; Q=0.5 "}, "gzip", 200},
				{"wildcard", []string{"br, *;q=0.2"}, "gzip", 200},
				{"explicit override", []string{"*;q=0.7", "gzip;q=0"}, "", 200},
				{"prefer identity", []string{"gzip;q=0.5, identity;q=0.8"}, "", 200},
				{"identity excluded", []string{"gzip;q=0.5, *;q=0"}, "gzip", 200},
				{"no acceptable coding", []string{"gzip;q=0, identity;q=0"}, "", 406},
			} {
				t.Run(test.name, func(t *testing.T) {
					rec := request(http.MethodGet, http.Header{"Accept-Encoding": test.accept})
					if rec.Code != test.status || rec.Header().Get("Content-Encoding") != test.encoding || rec.Header().Get("Vary") != "Accept-Encoding" {
						t.Fatalf("status = %d, headers = %v", rec.Code, rec.Header())
					}
					if rec.Code != http.StatusOK {
						return
					}
					if got, want := rec.Header().Get("Content-Type"), mime.TypeByExtension(path.Ext(name)); got != want {
						t.Errorf("Content-Type = %q, want %q", got, want)
					}
					wantBody := []byte(body)
					if test.encoding == "gzip" {
						wantBody = encoded.Bytes()
					}
					if !bytes.Equal(rec.Body.Bytes(), wantBody) {
						t.Errorf("received %d bytes, want %d", rec.Body.Len(), len(wantBody))
					}
				})
			}

			headers := http.Header{"Accept-Encoding": {"gzip"}}
			rec := request(http.MethodHead, headers)
			if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "gzip" || rec.Body.Len() != 0 {
				t.Fatalf("HEAD status = %d, headers = %v, body length = %d", rec.Code, rec.Header(), rec.Body.Len())
			}
			if rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("Last-Modified") == "" {
				t.Fatalf("HEAD revalidation headers = %v", rec.Header())
			}
			headers.Set("If-Modified-Since", rec.Header().Get("Last-Modified"))
			rec = request(http.MethodGet, headers)
			if rec.Code != 304 || rec.Body.Len() != 0 || rec.Header().Get("Vary") != "Accept-Encoding" {
				t.Fatalf("conditional status = %d, headers = %v, body length = %d", rec.Code, rec.Header(), rec.Body.Len())
			}
			headers.Del("If-Modified-Since")
			headers.Set("Range", "bytes=0-19")
			rec = request(http.MethodGet, headers)
			if rec.Code != 206 || rec.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(rec.Body.Bytes(), encoded.Bytes()[:20]) {
				t.Fatalf("range status = %d, headers = %v, body length = %d", rec.Code, rec.Header(), rec.Body.Len())
			}
			headers.Set("Range", "bytes=0-19,30-39")
			rec = request(http.MethodGet, headers)
			if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(rec.Body.Bytes(), encoded.Bytes()) {
				t.Fatalf("multi-range status = %d, headers = %v, body length = %d", rec.Code, rec.Header(), rec.Body.Len())
			}
			headers.Del("Range")

			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(source+".gz", old, old); err != nil {
				t.Fatal(err)
			}
			rec = request(http.MethodGet, headers)
			if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != body {
				t.Fatalf("stale sidecar status = %d, headers = %v, body length = %d", rec.Code, rec.Header(), rec.Body.Len())
			}

			if err := os.Remove(source + ".gz"); err != nil {
				t.Fatal(err)
			}
			rec = request(http.MethodGet, headers)
			if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != body {
				t.Fatalf("missing sidecar status = %d, headers = %v, body length = %d", rec.Code, rec.Header(), rec.Body.Len())
			}
		})
	}
}

// TestStudioBrotliNegotiation pins R2's serving half: with both a .br and a
// .gz sidecar present, the client's own weights decide, and Brotli wins a tie.
func TestStudioBrotliNegotiation(t *testing.T) {
	dir, srv := writeStudio(t)
	const name = "main.dart.js"
	body := strings.Repeat("Flutter studio asset\n", 4096)
	source := filepath.Join(dir, name)
	if err := os.WriteFile(source, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	brBody := []byte(strings.Repeat("brotli bytes ", 100))
	var encoded bytes.Buffer
	gz := gzip.NewWriter(&encoded)
	if _, err := io.WriteString(gz, body); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source+".br", brBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source+".gz", encoded.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name     string
		accept   []string
		encoding string
		status   int
	}{
		{"brotli preferred", []string{"gzip, deflate, br"}, "br", 200},
		{"gzip only", []string{"gzip"}, "gzip", 200},
		{"brotli refused", []string{"br;q=0, gzip"}, "gzip", 200},
		{"gzip weighted higher", []string{"br;q=0.5, gzip;q=0.9"}, "gzip", 200},
		{"wildcard", []string{"*"}, "br", 200},
		{"no header", nil, "", 200},
		{"nothing acceptable", []string{"identity;q=0, br;q=0, gzip;q=0"}, "", 406},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
			if test.accept != nil {
				req.Header.Set("Accept-Encoding", strings.Join(test.accept, ", "))
			}
			rec := httptest.NewRecorder()
			srv.studioHandler().ServeHTTP(rec, req)

			if rec.Code != test.status || rec.Header().Get("Content-Encoding") != test.encoding {
				t.Fatalf("status = %d, Content-Encoding = %q; want %d and %q", rec.Code, rec.Header().Get("Content-Encoding"), test.status, test.encoding)
			}
			if rec.Header().Get("Vary") != "Accept-Encoding" {
				t.Errorf("Vary = %q, want Accept-Encoding", rec.Header().Get("Vary"))
			}
			if rec.Code != http.StatusOK {
				return
			}
			wantBody := []byte(body)
			switch test.encoding {
			case "br":
				wantBody = brBody
			case "gzip":
				wantBody = encoded.Bytes()
			}
			if !bytes.Equal(rec.Body.Bytes(), wantBody) {
				t.Errorf("received %d bytes, want %d", rec.Body.Len(), len(wantBody))
			}
		})
	}
}

// TestStudioStaleBrotliFallsBackToGzip pins that an older sidecar is passed
// over for a current one of another encoding.
func TestStudioStaleBrotliFallsBackToGzip(t *testing.T) {
	dir, srv := writeStudio(t)
	const name = "main.dart.js"
	body := strings.Repeat("Flutter studio asset\n", 4096)
	source := filepath.Join(dir, name)
	if err := os.WriteFile(source, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	gz := gzip.NewWriter(&encoded)
	if _, err := io.WriteString(gz, body); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source+".br", []byte(strings.Repeat("old brotli ", 100)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source+".gz", encoded.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(source+".br", old, old); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	rec := httptest.NewRecorder()
	srv.studioHandler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(rec.Body.Bytes(), encoded.Bytes()) {
		t.Fatalf("status = %d, Content-Encoding = %q, body length = %d", rec.Code, rec.Header().Get("Content-Encoding"), rec.Body.Len())
	}
}

// TestStudioFontIsServedCompressed pins R3: a font gets a compressed copy
// served with its own content type and the immutable policy of a hashed name.
func TestStudioFontIsServedCompressed(t *testing.T) {
	dir, srv := writeStudio(t)
	const name = "assets/fonts/Geist.abcdefab.ttf"
	body := strings.Repeat("font bytes\n", 4096)
	source := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	gz := gzip.NewWriter(&encoded)
	if _, err := io.WriteString(gz, body); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source+".gz", encoded.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	srv.studioHandler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("status = %d, Content-Encoding = %q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
	if got, want := rec.Header().Get("Content-Type"), mime.TypeByExtension(path.Ext(name)); got != want {
		t.Errorf("Content-Type = %q, want %q", got, want)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q, want the immutable policy", cc)
	}
	if !bytes.Equal(rec.Body.Bytes(), encoded.Bytes()) {
		t.Errorf("received %d bytes, want the gzip sidecar's %d", rec.Body.Len(), encoded.Len())
	}
}

// TestAStudioSidecarHasItsOwnTag pins that two encodings of one file do not
// share a content tag: each answers its own conditional request with a 304.
func TestAStudioSidecarHasItsOwnTag(t *testing.T) {
	dir, srv := writeStudio(t)
	const name = "main.dart.js"
	body := strings.Repeat("Flutter studio asset\n", 4096)
	source := filepath.Join(dir, name)
	if err := os.WriteFile(source, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	gz := gzip.NewWriter(&encoded)
	if _, err := io.WriteString(gz, body); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source+".gz", encoded.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	request := func(headers http.Header) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
		req.Header = headers
		rec := httptest.NewRecorder()
		srv.studioHandler().ServeHTTP(rec, req)
		return rec
	}

	plain := request(http.Header{})
	gzipped := request(http.Header{"Accept-Encoding": {"gzip"}})
	if plain.Code != http.StatusOK || gzipped.Code != http.StatusOK {
		t.Fatalf("status = %d and %d, want 200 and 200", plain.Code, gzipped.Code)
	}
	plainTag, gzipTag := plain.Header().Get("ETag"), gzipped.Header().Get("ETag")
	if plainTag == "" || gzipTag == "" {
		t.Fatalf("ETag = %q plain, %q gzip; want both", plainTag, gzipTag)
	}
	if plainTag == gzipTag {
		t.Fatalf("both encodings share the tag %q", plainTag)
	}

	if rec := request(http.Header{"If-None-Match": {plainTag}}); rec.Code != http.StatusNotModified {
		t.Errorf("plain conditional: status = %d, want 304", rec.Code)
	}
	if rec := request(http.Header{"Accept-Encoding": {"gzip"}, "If-None-Match": {gzipTag}}); rec.Code != http.StatusNotModified {
		t.Errorf("gzip conditional: status = %d, want 304", rec.Code)
	}
}
