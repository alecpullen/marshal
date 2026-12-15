// Package agentregistry reads, bounds and caches the ACP agent registry: the
// list of agents a publisher says exist, where their files are and what their
// checksums are. It installs nothing; later files in this package download,
// unpack and keep what this one describes.
//
// Everything here is text a stranger wrote. An entry, a target or a URL that
// does not hold to the rules below is left out rather than repaired, so
// nothing downstream has to reason about a half-valid entry.
package agentregistry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

// URL is the ACP registry this package reads.
const URL = "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json"

const (
	// majorVersion is the only registry major version Marshal reads.
	majorVersion = "1."

	// fetchTimeout bounds one Fetch, and maxBytes one answer.
	fetchTimeout = 30 * time.Second
	maxBytes     = 4 << 20

	// maxName and maxDescription bound the display strings a person reads.
	maxName        = 80
	maxDescription = 400

	// cacheName is the file Fetch writes and Cached reads in the client's
	// directory.
	cacheName = "registry.json"
)

// Registry is a parsed registry.
type Registry struct {
	Version   string    `json:"version"`
	FetchedAt time.Time `json:"fetchedAt"`
	Agents    []Entry   `json:"agents"` // by name, case folded
}

// Entry is one agent the registry lists.
type Entry struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Description string            `json:"description,omitempty"`
	Repository  string            `json:"repository,omitempty"`
	Website     string            `json:"website,omitempty"`
	Authors     []string          `json:"authors,omitempty"`
	License     string            `json:"license,omitempty"`
	LicenseURL  string            `json:"licenseUrl,omitempty"`
	Binary      map[string]Target `json:"binary,omitempty"` // by platform
	Npx         *Package          `json:"npx,omitempty"`
	Uvx         *Package          `json:"uvx,omitempty"`
}

// Target is one platform's build of an entry.
type Target struct {
	Archive string            `json:"archive"`
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	SHA256  string            `json:"sha256,omitempty"` // empty: the registry gives none
}

// Package is an entry published to a package manager. Marshal lists it and
// never runs it.
type Package struct {
	Name string            `json:"name"`
	Args []string          `json:"args,omitempty"`
	Env  map[string]string `json:"env,omitempty"`
}

// The wire shapes. They are separate from the types above because the
// registry's names ("license_url", "distribution", "npx.package") are not
// Marshal's, and because an unreadable field has to be an absent one rather
// than a zero value that looks read.

type wireRegistry struct {
	Version string      `json:"version"`
	Agents  []wireAgent `json:"agents"`
}

type wireAgent struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Version      string           `json:"version"`
	Description  string           `json:"description"`
	Repository   string           `json:"repository"`
	Website      string           `json:"website"`
	Authors      []string         `json:"authors"`
	License      string           `json:"license"`
	LicenseURL   string           `json:"license_url"`
	Distribution wireDistribution `json:"distribution"`
}

type wireDistribution struct {
	Binary map[string]wireTarget `json:"binary"`
	Npx    *wirePackage          `json:"npx"`
	Uvx    *wirePackage          `json:"uvx"`
}

type wireTarget struct {
	Archive string            `json:"archive"`
	Cmd     string            `json:"cmd"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	SHA256  string            `json:"sha256"`
}

type wirePackage struct {
	Package string            `json:"package"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
}

var (
	// idPattern and versionPattern are the registry's own shapes: an id is a
	// lower-case name, a version is what a publisher tags a release with.
	idPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	versionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,63}$`)

	// sha256Pattern is a checksum's shape. The registry publishes lower-case
	// hex; upper-case is accepted and folded, so every hash Marshal compares
	// downstream is in one case.
	sha256Pattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

	// secretPattern is a variable's name, as internal/app/config accepts one.
	secretPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// Parse reads a registry. An entry it cannot read is left out and counted; a
// registry of another major version is an error.
func Parse(data []byte) (r Registry, skipped int, err error) {
	var wire wireRegistry
	if err := json.Unmarshal(data, &wire); err != nil {
		return Registry{}, 0, fmt.Errorf("agent registry: read: %w", err)
	}
	if !strings.HasPrefix(wire.Version, majorVersion) || len(wire.Version) <= len(majorVersion) {
		return Registry{}, 0, fmt.Errorf("agent registry: version %q is not a version this Marshal reads", wire.Version)
	}
	r = Registry{Version: wire.Version}
	seen := make(map[string]bool, len(wire.Agents))
	for _, w := range wire.Agents {
		e, ok := readEntry(w)
		if !ok || seen[e.ID] {
			skipped++
			continue
		}
		seen[e.ID] = true
		r.Agents = append(r.Agents, e)
	}
	sort.SliceStable(r.Agents, func(i, j int) bool {
		a, b := strings.ToLower(r.Agents[i].Name), strings.ToLower(r.Agents[j].Name)
		if a != b {
			return a < b
		}
		return r.Agents[i].ID < r.Agents[j].ID
	})
	return r, skipped, nil
}

// readEntry reads one entry, and reports whether it holds to the rules. An
// entry that repeats an id is dropped by Parse, not here.
func readEntry(w wireAgent) (Entry, bool) {
	if !idPattern.MatchString(w.ID) || !versionPattern.MatchString(w.Version) {
		return Entry{}, false
	}
	name := text(w.Name, maxName)
	if name == "" {
		return Entry{}, false
	}
	e := Entry{
		ID:          w.ID,
		Name:        name,
		Version:     w.Version,
		Description: text(w.Description, maxDescription),
		Repository:  webURL(w.Repository),
		Website:     webURL(w.Website),
		License:     text(w.License, maxName),
		LicenseURL:  webURL(w.LicenseURL),
	}
	for _, author := range w.Authors {
		if author := text(author, maxName); author != "" {
			e.Authors = append(e.Authors, author)
		}
	}
	for name, target := range w.Distribution.Binary {
		t, ok := readTarget(target)
		if !ok {
			continue
		}
		if e.Binary == nil {
			e.Binary = make(map[string]Target, len(w.Distribution.Binary))
		}
		e.Binary[name] = t
	}
	e.Npx = readPackage(w.Distribution.Npx)
	e.Uvx = readPackage(w.Distribution.Uvx)
	return e, true
}

// readTarget reads one platform's build. A target whose archive, command or
// environment is not what Marshal can use is left out: the entry is still
// listed, with what it can run.
func readTarget(w wireTarget) (Target, bool) {
	archive, ok := archiveURL(w.Archive)
	if !ok {
		return Target{}, false
	}
	if !commandInside(w.Cmd) {
		return Target{}, false
	}
	env, ok := readEnv(w.Env)
	if !ok {
		return Target{}, false
	}
	return Target{
		Archive: archive,
		Cmd:     path.Clean(w.Cmd),
		Args:    w.Args,
		Env:     env,
		SHA256:  checksum(w.SHA256),
	}, true
}

// readPackage reads an npx or uvx distribution. It is left out when its
// environment names a variable Marshal may not carry, for the same reason a
// target is: it would not start as its publisher meant.
func readPackage(w *wirePackage) *Package {
	if w == nil || w.Package == "" {
		return nil
	}
	env, ok := readEnv(w.Env)
	if !ok {
		return nil
	}
	return &Package{Name: w.Package, Args: w.Args, Env: env}
}

// readEnv keeps the variables Marshal may carry to a program. A name it may
// not carry fails the whole environment: a target that silently lost a
// variable would not start as its publisher meant.
func readEnv(in map[string]string) (map[string]string, bool) {
	if len(in) == 0 {
		return nil, true
	}
	out := make(map[string]string, len(in))
	for name, value := range in {
		if !secretNameAllowed(name) {
			return nil, false
		}
		out[name] = value
	}
	return out, true
}

// secretNameAllowed reports whether a variable name is one plan 2's
// Config.ExternalAgent accepts as a secret: a name an environment can carry,
// and not one that decides how a program is loaded or where Marshal is.
//
// internal/app/config keeps that rule in an unexported function and this
// package must not widen its API for it, so the rule is mirrored here.
// TestTheEnvRuleIsTheConfigsRule pins the two together.
func secretNameAllowed(name string) bool {
	if !secretPattern.MatchString(name) {
		return false
	}
	if name == "PATH" || name == "HOME" {
		return false
	}
	return !strings.HasPrefix(name, "LD_") && !strings.HasPrefix(name, "DYLD_") &&
		!strings.HasPrefix(name, "MARSHAL_")
}

// commandInside reports whether a target's command is a path inside the
// unpacked tree, taken as a file: not empty, not absolute, and not leaving the
// directory once cleaned.
func commandInside(cmd string) bool {
	if cmd == "" || path.IsAbs(cmd) {
		return false
	}
	if strings.ContainsAny(cmd, "\\\x00") {
		return false
	}
	clean := path.Clean(cmd)
	// "." names the unpacked tree itself, not a file inside it, which is what a
	// target's command has to be; unpack.go rejects it for the same reason.
	return clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}

// archiveURL keeps an archive address only when it is one: https, with a host
// and with no user information. Marshal downloads this, so nothing else is
// worth keeping.
func archiveURL(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", false
	}
	return s, true
}

// webURL keeps an address a person reads or copies only when it is https. A
// dropped one is absent rather than repaired.
func webURL(s string) string {
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	return s
}

// checksum keeps a checksum only when it is one. A bad one is no checksum:
// the target is still listed, and cannot be installed.
func checksum(s string) string {
	if !sha256Pattern.MatchString(s) {
		return ""
	}
	return strings.ToLower(s)
}

// text makes a string safe to show: control and bidirectional-formatting
// characters are dropped (they can rewrite what a person sees), the rest is
// cut at limit runes, and the ends are trimmed.
func text(s string, limit int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unsafeRune(r) {
			continue
		}
		if n == limit {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// unsafeRune reports whether a rune may not reach a person's screen: a
// control character, or one of the formatting characters that reorder text
// around it.
func unsafeRune(r rune) bool {
	if unicode.IsControl(r) {
		return true
	}
	switch {
	case r == '\u061c', r == '\u200e', r == '\u200f': // ALM, LRM, RLM
		return true
	case r >= '\u202a' && r <= '\u202e': // LRE, RLE, PDF, LRO, RLO
		return true
	case r >= '\u2066' && r <= '\u2069': // LRI, RLI, FSI, PDI
		return true
	}
	return false
}

// Client fetches and caches the registry.
type Client struct {
	dir     string
	http    *http.Client
	now     func() time.Time
	maxSize int64

	// url is the address Fetch reads. It is a field rather than the constant
	// so a test can point the client at its own server.
	url string
	// timeout bounds one Fetch. It is a field for the same reason, so a test
	// can watch the bound without waiting 30 seconds.
	timeout time.Duration
}

// NewClient is a client that caches in dir, fetches through httpClient (a
// nil one is a plain client) and reads the clock through now (a nil one is
// time.Now).
func NewClient(dir string, httpClient *http.Client, now func() time.Time) *Client {
	if now == nil {
		now = time.Now
	}
	return &Client{
		dir:     dir,
		http:    httpClient,
		now:     now,
		maxSize: maxBytes,
		url:     URL,
		timeout: fetchTimeout,
	}
}

// Cached is the last registry fetched; ok is false when there is none.
func (c *Client) Cached() (r Registry, ok bool, err error) {
	cached, err := c.readCache()
	if err != nil {
		return Registry{}, false, err
	}
	if cached == nil {
		return Registry{}, false, nil
	}
	return cached.Registry, true, nil
}

// Fetch asks for a newer one and answers it, or the cached one unchanged.
//
// The request carries nothing but its user agent and, when the cache has one,
// the checksum that says which answer it already has, and it follows no
// redirect. A 200 is parsed and written to the cache, a 304 keeps the cached
// registry and only moves its timestamp, and anything else is an error that
// leaves the cache as it was.
func (c *Client) Fetch(ctx context.Context) (Registry, error) {
	cached, err := c.readCache()
	if err != nil {
		return Registry{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return Registry{}, fmt.Errorf("agent registry: fetch: %w", err)
	}
	req.Header.Set("User-Agent", "marshal")
	if cached != nil && cached.ETag != "" {
		req.Header.Set("If-None-Match", cached.ETag)
	}
	client := c.client()
	// The client's transport is built for this fetch alone, so its idle
	// connections are closed with it rather than left for a process that has
	// already fetched what it wanted.
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return Registry{}, fmt.Errorf("agent registry: fetch: %w", err)
	}
	defer resp.Body.Close()

	switch code := resp.StatusCode; {
	case code == http.StatusNotModified:
		if cached == nil {
			return Registry{}, errors.New("agent registry: the registry is unchanged, but nothing is cached")
		}
		cached.Registry.FetchedAt = c.now()
		if err := c.writeCache(cached); err != nil {
			return Registry{}, err
		}
		return cached.Registry, nil
	case code == http.StatusOK:
	case code >= 300 && code < 400:
		return Registry{}, fmt.Errorf("agent registry: the registry redirected to %s", resp.Header.Get("Location"))
	default:
		return Registry{}, fmt.Errorf("agent registry: fetch: %s", resp.Status)
	}

	max := c.maxSize
	if max <= 0 {
		max = maxBytes
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return Registry{}, fmt.Errorf("agent registry: fetch: %w", err)
	}
	if int64(len(body)) > max {
		return Registry{}, fmt.Errorf("agent registry: the registry is larger than %d bytes", max)
	}
	r, _, err := Parse(body)
	if err != nil {
		return Registry{}, err
	}
	r.FetchedAt = c.now()
	if err := c.writeCache(&cacheFile{ETag: resp.Header.Get("ETag"), Registry: r}); err != nil {
		return Registry{}, err
	}
	return r, nil
}

// client is the http.Client one Fetch uses: no cookie jar, no compression
// (net/http would otherwise add Accept-Encoding, and the request carries only
// what Fetch set), and no redirect followed.
func (c *Client) client() *http.Client {
	base := c.http
	if base == nil {
		base = &http.Client{}
	}
	clone := *base
	clone.Jar = nil
	switch t := clone.Transport.(type) {
	case *http.Transport:
		ct := t.Clone()
		ct.DisableCompression = true
		clone.Transport = ct
	case nil:
		clone.Transport = &http.Transport{DisableCompression: true}
	}
	clone.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	if clone.Timeout == 0 {
		clone.Timeout = c.timeout
	}
	return &clone
}

// cacheFile is what dir/registry.json holds: the registry, and the ETag that
// says whether a later fetch would bring a different one.
type cacheFile struct {
	ETag     string   `json:"etag"`
	Registry Registry `json:"registry"`
}

// readCache reads the cache, and answers nil when there is none. It never
// touches the network.
func (c *Client) readCache() (*cacheFile, error) {
	data, err := os.ReadFile(filepath.Join(c.dir, cacheName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("agent registry: read cache: %w", err)
	}
	var f cacheFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("agent registry: read cache: %w", err)
	}
	return &f, nil
}

// writeCache replaces the cache atomically: a temporary file beside it, then
// a rename, so a reader sees the old cache or the new one and never half of
// either. The file is private; the directory is created 0700 when it is not
// there.
func (c *Client) writeCache(f *cacheFile) error {
	data, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("agent registry: write cache: %w", err)
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return fmt.Errorf("agent registry: write cache: %w", err)
	}
	tmp, err := os.CreateTemp(c.dir, "registry-*.json")
	if err != nil {
		return fmt.Errorf("agent registry: write cache: %w", err)
	}
	name := tmp.Name()
	defer func() {
		if name != "" {
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("agent registry: write cache: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("agent registry: write cache: %w", err)
	}
	if err := os.Rename(name, filepath.Join(c.dir, cacheName)); err != nil {
		return fmt.Errorf("agent registry: write cache: %w", err)
	}
	name = ""
	// A temp file a fetch that was killed left behind is never read and never
	// renamed: it is cleared here so one cannot sit in the directory forever.
	c.sweepCacheTemps()
	return nil
}

// sweepCacheTemps removes the registry-*.json files in dir that are not the
// cache. A fetch writes its answer to one of them and renames it, so one that
// is still there after a successful write is what a fetch that was killed
// left. It is best effort: a directory that cannot be read, or a file that
// cannot be removed, changes nothing about the cache that was just written.
func (c *Client) sweepCacheTemps() {
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == cacheName || !strings.HasPrefix(name, "registry-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		_ = os.Remove(filepath.Join(c.dir, name))
	}
}
