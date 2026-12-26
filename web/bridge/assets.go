package bridge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"html"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The Studio is a directory of files beside the binaries, which `/` serves
// since F8's cutover retired the Svelte Studio. FindStudioDir is where those
// files are looked for, and the build writes them with
// `flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn` into app/'s output
// directory, whose asset URLs are rooted at `/`.
//
// `--no-web-resources-cdn` is not optional: without it the build fetches the
// CanvasKit engine from gstatic.com, and a private network that cannot reach
// that CDN never starts the Studio at all.
//
// Nothing is embedded, so `go build ./cmd/webbridge` needs no Studio build: a
// daemon with no files serves the page that says where it looked and how to
// build them (studioHandler).

// studioSubdir is where the Studio's files sit under a prefix or beside the
// binaries.
const studioSubdir = "share/marshal/studio"

// FindStudioDir answers the Studio directory for the webbridge at exe:
// <dir>/share/marshal/studio, then <dir>/../share/marshal/studio, the first
// holding an index.html. exe is made absolute and its symlinks are resolved
// first. looked lists every candidate, in order, for the no-files page and the
// log.
func FindStudioDir(exe string) (dir string, looked []string) {
	// A relative exe would leave every candidate cwd-relative, and os.DirFS
	// re-resolves a relative root on each request: the daemon would serve
	// whatever the working directory leads to then, not the tree it found at
	// startup.
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	binDir := filepath.Dir(exe)
	for _, candidate := range []string{
		filepath.Join(binDir, studioSubdir),
		filepath.Join(binDir, "..", studioSubdir),
	} {
		candidate = filepath.Clean(candidate)
		looked = append(looked, candidate)
		if dir == "" && hasIndex(candidate) {
			dir = candidate
		}
	}
	return dir, looked
}

// hasIndex reports whether dir is a Studio directory: one holding a regular
// index.html. A directory without one is not one, so the search moves on.
func hasIndex(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "index.html"))
	return err == nil && info.Mode().IsRegular()
}

// SetStudioDir makes the server serve the Studio from dir. With "", it serves
// the no-files page naming looked.
func (s *Server) SetStudioDir(dir string, looked []string) {
	s.studioDir = dir
	s.studioLooked = looked
}

// nextPrefix is where the Flutter Studio was served while the Svelte Studio
// held `/`. The cutover moved it to the root, so the prefix now only redirects
// an old link to the place it names.
const nextPrefix = "/next"

// isNextPath reports whether a request is for the retired /next/ prefix.
func isNextPath(p string) bool {
	return p == nextPrefix || strings.HasPrefix(p, nextPrefix+"/")
}

// nextRedirect is the permanent move off the retired prefix: /next and /next/
// open the Studio, and /next/inbox carries its path to /inbox. The query rides
// along, because a place may name its tab or filter there. The Studio's router
// reads the path, so every place the old prefix addressed still resolves.
func nextRedirect(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimPrefix(r.URL.Path, nextPrefix)
	if target == "" {
		target = "/"
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusPermanentRedirect)
}

// studioHandler serves the Flutter Studio at the root. A path that names no
// asset falls back to its index.html, so the Studio's own router renders the
// place (/inbox, /thread/local/a-1).
//
// The directory is read on each request, so a rebuilt Studio is served at once
// with no restart. With none set — a daemon that found no files — every non-API
// path answers the page that says where it looked.
func (s *Server) studioHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The bridge's API is the mux's: a static handler must never answer
		// for it.
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		if s.studioDir == "" {
			writeNoStudio(w, s.studioLooked)
			return
		}
		serveFrom(w, r, os.DirFS(s.studioDir), s.studioDir, &s.studioTags, r.URL.Path, "index.html not found in the Studio's directory")
	})
}

// writeNoStudio answers a daemon that has no Studio files: where they were
// looked for, and the one command that builds them. It is a 503 because the
// request is one this daemon cannot answer yet, and it is never cached, since
// a build or a reinstall fixes it without a restart.
func writeNoStudio(w http.ResponseWriter, looked []string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)

	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head><meta charset=\"utf-8\">")
	b.WriteString("<title>Marshal's Studio files are not installed</title></head>\n<body>\n")
	b.WriteString("<h1>Marshal's Studio files are not installed</h1>\n")
	// A server built without a search has no candidates to name: the sentence
	// and its list would claim a search that never ran.
	if len(looked) > 0 {
		b.WriteString("<p>They were looked for in:</p>\n<ul>\n")
		for _, dir := range looked {
			b.WriteString("<li><code>" + html.EscapeString(dir) + "</code></li>\n")
		}
		b.WriteString("</ul>\n")
	}
	b.WriteString("<p>Build them with ")
	b.WriteString("<code>cd app &amp;&amp; flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn " +
		"--output ../share/marshal/studio</code>, or reinstall Marshal.</p>\n")
	b.WriteString("</body>\n</html>\n")
	_, _ = io.WriteString(w, b.String())
}

// serveFrom writes the file [urlPath] names in [root], falling back to the
// tree's index.html so a client-side route renders.
func serveFrom(w http.ResponseWriter, r *http.Request, root fs.FS, dir string, tags *studioTags, urlPath, missing string) {
	p := path.Clean("/" + urlPath)[1:]
	if p == "" || p == "." {
		p = "index.html"
	}
	if f, err := root.Open(p); err == nil {
		// A directory is not an asset. It opens, so the *os.File satisfies
		// io.ReadSeeker and ServeContent would set a Content-Length from
		// Seek(End) and then fail its first Read with EISDIR mid-copy: a 200
		// whose body never arrives. It is a miss like any other unknown path,
		// so the index answers below.
		info, statErr := f.Stat()
		if statErr == nil && info.Mode().IsRegular() {
			serveFile(w, r, root, dir, tags, p, f)
			return
		}
		f.Close()
	}
	f, err := root.Open("index.html")
	if err != nil {
		http.Error(w, missing, http.StatusInternalServerError)
		return
	}
	serveFile(w, r, root, dir, tags, "index.html", f)
}

// studioTagKey names one version of a file on disk.
type studioTagKey struct {
	dir, name string
	size      int64
	modTime   time.Time
}

// studioTags remembers the content tag of each Studio file the server has read,
// keyed by file and version, so a file is hashed once for each build. It is
// safe for concurrent use.
type studioTags struct {
	mu   sync.Mutex
	tags map[studioTagKey]string
	// current names the version a file had when it was last tagged, so adding
	// a version forgets the previous one without scanning the whole cache.
	current map[string]studioTagKey
}

// tag answers the content tag of the file name in root: the first 32
// hexadecimal characters of its SHA-256. dir is root's directory. Adding a
// version forgets the other versions of the same file. A file that cannot be
// read has the tag "".
func (t *studioTags) tag(dir string, root fs.FS, name string, info fs.FileInfo) string {
	key := studioTagKey{dir: dir, name: name, size: info.Size(), modTime: info.ModTime()}
	t.mu.Lock()
	if t.tags != nil {
		if tag, ok := t.tags[key]; ok {
			t.mu.Unlock()
			return tag
		}
	}
	t.mu.Unlock()

	tag := ""
	if f, err := root.Open(name); err == nil {
		h := sha256.New()
		if _, err := io.Copy(h, f); err == nil {
			tag = hex.EncodeToString(h.Sum(nil))[:32]
		}
		f.Close()
	}

	slot := dir + "\x00" + name
	t.mu.Lock()
	if t.tags == nil {
		t.tags = make(map[studioTagKey]string)
		t.current = make(map[string]studioTagKey)
	}
	if previous, ok := t.current[slot]; ok && previous != key {
		delete(t.tags, previous)
	}
	t.tags[key] = tag
	t.current[slot] = key
	t.mu.Unlock()
	return tag
}

// serveFile writes a single file with a sensible content type and cache
// policy. index.html is never cached; hashed asset filenames are cached
// immutably.
func serveFile(w http.ResponseWriter, r *http.Request, root fs.FS, dir string, tags *studioTags, name string, f fs.File) {
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)

	switch {
	case name == "index.html":
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	case hasFlutterContentHash(name) || looksHashed(name):
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("Expires", time.Now().Add(365*24*time.Hour).Format(http.TimeFormat))
	default:
		// A file whose name does not change with its contents (Flutter's
		// main.dart.js and flutter_bootstrap.js) is revalidated on every use.
		// With no policy a browser chooses its own freshness, and kept a
		// rebuilt Studio's old code for hours after a redeploy, past a plain
		// reload. Last-Modified makes the check a 304 when nothing changed.
		w.Header().Set("Cache-Control", "no-cache")
		// A build gives every file a new date without changing most of them, so
		// a date alone makes the browser download the whole Studio again. The
		// content tag makes an unchanged file a 304 after a rebuild.
		if tag := tags.tag(dir, root, name, info); tag != "" {
			w.Header().Set("ETag", `"`+tag+`"`)
		}
	}

	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && studioCompressible(name) {
		w.Header().Add("Vary", "Accept-Encoding")
		encodings, identity := studioEncodings(r.Header.Values("Accept-Encoding"))
		for _, enc := range encodings {
			if serveStudioSidecar(w, r, root, name, info, enc) {
				return
			}
		}
		if !identity {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Del("Expires")
			http.Error(w, "no acceptable Studio asset encoding", http.StatusNotAcceptable)
			return
		}
	}

	// A file opened from a directory is an *os.File, which seeks and is
	// served in place. An embedded file need not support that, so it is read
	// whole into memory. Static assets are small enough for that too.
	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, name, info.ModTime(), rs)
		return
	}
	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.ServeContent(w, r, name, info.ModTime(), bytes.NewReader(data))
}

func studioCompressible(name string) bool {
	ext := path.Ext(name)
	return ext == ".js" || ext == ".wasm" || ext == ".ttf" || ext == ".otf"
}

// studioEncoding is one representation the client accepts, best first.
type studioEncoding struct {
	Name   string // the Content-Encoding: "br" or "gzip"
	Suffix string // the sidecar's suffix: ".br" or ".gz"
}

// studioEncodings answers the compressed representations to try, in order, and
// whether the plain file is acceptable. A coding is tried when its quality is
// above zero and at least the plain file's. Brotli comes before gzip at equal
// quality.
func studioEncodings(accept []string) (try []studioEncoding, identity bool) {
	brQuality, gzipQuality, identityQuality := studioCodingQualities(accept)

	candidates := []struct {
		enc     studioEncoding
		quality float64
	}{
		{studioEncoding{Name: "br", Suffix: ".br"}, brQuality},
		{studioEncoding{Name: "gzip", Suffix: ".gz"}, gzipQuality},
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].quality > candidates[j].quality
	})
	for _, c := range candidates {
		if c.quality > 0 && c.quality >= identityQuality {
			try = append(try, c.enc)
		}
	}
	return try, identityQuality > 0
}

// studioCodingQualities answers the effective quality of each coding this
// server knows, an unspecified one from the wildcard. An unnamed identity is
// the fallback: available unless the wildcard refuses it, at the lowest
// accepted compressed coding's quality so every accepted coding can still be
// tried, or 1 when none is accepted.
func studioCodingQualities(accept []string) (brQuality, gzipQuality, identityQuality float64) {
	explicit := studioAcceptedQualities(accept)
	quality := func(name string) float64 {
		if q, ok := explicit[name]; ok {
			return q
		}
		return explicit["*"] // zero when absent
	}
	brQuality, gzipQuality = quality("br"), quality("gzip")
	var ok bool
	identityQuality, ok = explicit["identity"]
	if !ok {
		if wildcard, hasWildcard := explicit["*"]; !hasWildcard || wildcard != 0 {
			for _, q := range []float64{brQuality, gzipQuality} {
				if q > 0 && (identityQuality == 0 || q < identityQuality) {
					identityQuality = q
				}
			}
			if identityQuality == 0 {
				identityQuality = 1
			}
		}
	}
	return brQuality, gzipQuality, identityQuality
}

// A sidecar is useful only alongside the matching build asset. An older
// sidecar can remain on disk while a local Flutter rebuild replaces its source.
func serveStudioSidecar(w http.ResponseWriter, r *http.Request, root fs.FS, name string, source fs.FileInfo, enc studioEncoding) bool {
	f, err := root.Open(name + enc.Suffix)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() < 20 || info.Size() >= source.Size() || info.ModTime().Before(source.ModTime()) {
		return false
	}
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		return false
	}

	// ServeContent would label the whole multipart body as gzip, including
	// its uncompressed boundary and part headers. Return the full encoding
	// for a multi-range request.
	if strings.Contains(r.Header.Get("Range"), ",") {
		r = r.Clone(r.Context())
		r.Header.Del("Range")
	}
	w.Header().Set("Content-Encoding", enc.Name)
	// Two encodings of one file must not share a tag, and the plain tag was
	// set before the sidecar was known to be usable.
	if etag := w.Header().Get("ETag"); etag != "" {
		w.Header().Set("ETag", `"`+strings.Trim(etag, `"`)+`-`+enc.Name+`"`)
	}
	http.ServeContent(w, r, name, info.ModTime(), rs)
	return true
}

// studioAcceptedQualities parses Accept-Encoding into the explicit quality of
// each coding this server knows, the wildcard included. A malformed weight
// leaves the coding out, as if it had not been named.
func studioAcceptedQualities(values []string) map[string]float64 {
	explicit := make(map[string]float64, 4)
	for _, value := range values {
		for item := range strings.SplitSeq(value, ",") {
			name, parameter, weighted := strings.Cut(item, ";")
			name = strings.ToLower(strings.TrimSpace(name))
			if name != "br" && name != "gzip" && name != "identity" && name != "*" {
				continue
			}
			quality := 1.0
			if weighted {
				key, weight, ok := strings.Cut(strings.TrimSpace(parameter), "=")
				q, err := strconv.ParseFloat(strings.TrimSpace(weight), 64)
				if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") || err != nil || !(q >= 0 && q <= 1) {
					continue
				}
				quality = q
			}
			explicit[name] = quality
		}
	}
	return explicit
}

// An implicit identity coding is the fallback. An explicit identity quality
// can outrank gzip, and an explicit gzip quality overrides the wildcard.
func studioEncodingQuality(values []string) (gzipQuality, identityQuality float64) {
	_, gzipQuality, identityQuality = studioCodingQualities(values)
	return gzipQuality, identityQuality
}

// Flutter appends eight lowercase hexadecimal characters to the stem, or
// to the whole name for an extensionless asset such as assets/NOTICES.
func hasFlutterContentHash(name string) bool {
	if !strings.HasPrefix(name, "assets/") && !strings.HasPrefix(name, "main.dart.") {
		return false
	}
	base := strings.TrimSuffix(path.Base(name), ".map")
	stem := strings.TrimSuffix(base, path.Ext(base))
	for _, candidate := range []string{stem, base} {
		if dot := strings.LastIndexByte(candidate, '.'); dot >= 0 {
			suffix := candidate[dot+1:]
			if len(suffix) == 8 && strings.Trim(suffix, "0123456789abcdef") == "" {
				return true
			}
		}
	}
	return false
}

// looksHashed reports whether a filename appears to contain a content hash
// (e.g. assets/index-a3f1c2.js). Hashed assets can be cached forever.
//
// Vite's hashes are base64url, so they carry upper-case letters, digits and
// the URL-safe "-"/"_" (index-CPIn_Y0W.js, index-zKuPc3MY.css). An earlier
// version accepted only a run of [a-f0-9] and therefore matched none of the
// assets Vite actually emits: every chunk fell to the revalidate branch, so
// the immutable cache was never set and browsers re-requested the whole
// bundle on every load.
func looksHashed(name string) bool {
	base := path.Base(name)
	// The extension carries no hash; drop it so the dot convention
	// (main.a1b2c3d4.js) does not mistake the suffix for one.
	stem := base
	if i := strings.LastIndex(base, "."); i > 0 {
		stem = base[:i]
	}
	for _, sep := range []string{"-", "."} {
		// The tail after the last separator is the usual form:
		// index-CPIn_Y0W, main.a1b2c3d4.
		if i := strings.LastIndex(stem, sep); i >= 0 && isHashTail(stem[i+1:]) {
			return true
		}
		// A hash may itself contain "-" (go-C27-OAKa), so the tail after
		// the first separator is a candidate too. It is looser — a
		// descriptive name like "some-long-name" tails here — so it must
		// carry a digit to qualify.
		if i := strings.Index(stem, sep); i >= 0 && isHashWithDigit(stem[i+1:]) {
			return true
		}
	}
	return false
}

// isHashTail reports whether s is shaped like a Vite hash: 8+ base64url
// characters that are not all lower-case letters. "BgDaEnEv" qualifies (a
// real Vite hash need not contain a digit) while a word like "documentation"
// does not.
func isHashTail(s string) bool {
	if len(s) < 8 || !base64url(s) {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z') {
			return true
		}
	}
	return false
}

// isHashWithDigit reports whether s could be a hash containing separators.
func isHashWithDigit(s string) bool {
	return len(s) >= 8 && base64url(s) && strings.ContainsAny(s, "0123456789")
}

// base64url reports whether s is drawn from the base64url alphabet.
func base64url(s string) bool {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}
