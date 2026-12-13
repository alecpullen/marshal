package agentregistry

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/app/config"
)

// goodAgent is one entry that holds to every rule of Parse. A test breaks one
// thing and watches the entry, or its target, fall out.
func goodAgent() wireAgent {
	return wireAgent{
		ID:          "goose",
		Name:        "Goose",
		Version:     "1.2.0",
		Description: "An agent.",
		Repository:  "https://github.com/block/goose",
		Website:     "https://block.github.io/goose",
		Authors:     []string{"Block"},
		License:     "Apache-2.0",
		LicenseURL:  "https://github.com/block/goose/blob/main/LICENSE",
		Distribution: wireDistribution{
			Binary: map[string]wireTarget{
				"linux-x86_64": goodTarget(),
			},
		},
	}
}

func goodTarget() wireTarget {
	return wireTarget{
		Archive: "https://example.com/goose-linux-x86_64.tar.gz",
		Cmd:     "goose",
		Args:    []string{"acp"},
		SHA256:  strings.Repeat("a", 64),
	}
}

// parseRegistry parses the entries as a registry of the given version.
func parseRegistry(t *testing.T, version string, agents ...wireAgent) (Registry, int) {
	t.Helper()
	data, err := json.Marshal(wireRegistry{Version: version, Agents: agents})
	if err != nil {
		t.Fatalf("marshal the fixture: %v", err)
	}
	r, skipped, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return r, skipped
}

// parseOne parses a registry of one entry.
func parseOne(t *testing.T, a wireAgent) (Registry, int) {
	t.Helper()
	return parseRegistry(t, "1.0.0", a)
}

// expectOnlyTheEntryWasDropped fails unless the registry is empty and one
// entry was counted as skipped.
func expectOnlyTheEntryWasDropped(t *testing.T, r Registry, skipped int) {
	t.Helper()
	if len(r.Agents) != 0 || skipped != 1 {
		t.Fatalf("parsed %d agents with %d skipped; want 0 agents and 1 skipped", len(r.Agents), skipped)
	}
}

// expectOnlyTheTargetWasDropped fails unless the entry is kept and none of its
// targets are: the entry is still listed, with nothing to install.
func expectOnlyTheTargetWasDropped(t *testing.T, r Registry, skipped int) {
	t.Helper()
	if skipped != 0 || len(r.Agents) != 1 {
		t.Fatalf("parsed %d agents with %d skipped; want the entry kept", len(r.Agents), skipped)
	}
	if n := len(r.Agents[0].Binary); n != 0 {
		t.Fatalf("kept %d targets; want none", n)
	}
}

func TestAnEntryWithABadIDIsDropped(t *testing.T) {
	for _, id := range []string{"", "Goose", "-goose", "goose_agent", "goose agent", strings.Repeat("a", 65)} {
		t.Run(id, func(t *testing.T) {
			a := goodAgent()
			a.ID = id
			r, skipped := parseOne(t, a)
			expectOnlyTheEntryWasDropped(t, r, skipped)
		})
	}
}

func TestAnEntryWithABadVersionIsDropped(t *testing.T) {
	for _, version := range []string{"", "/1.2.0", "-1.2.0", "1.2.0 beta", strings.Repeat("a", 65)} {
		t.Run(version, func(t *testing.T) {
			a := goodAgent()
			a.Version = version
			r, skipped := parseOne(t, a)
			expectOnlyTheEntryWasDropped(t, r, skipped)
		})
	}
}

func TestARepeatedIDIsDropped(t *testing.T) {
	first := goodAgent()
	second := goodAgent()
	second.Name = "Goose Again"
	second.Version = "2.0.0"
	r, skipped := parseRegistry(t, "1.0.0", first, second)
	if skipped != 1 || len(r.Agents) != 1 {
		t.Fatalf("parsed %d agents with %d skipped; want 1 agent and 1 skipped", len(r.Agents), skipped)
	}
	if r.Agents[0].Version != "1.2.0" {
		t.Fatalf("kept %q; want the first entry with that id", r.Agents[0].Version)
	}
}

func TestAnEntryWithoutANameIsDropped(t *testing.T) {
	for _, name := range []string{"", "   ", "\x00\x01"} {
		a := goodAgent()
		a.Name = name
		r, skipped := parseOne(t, a)
		expectOnlyTheEntryWasDropped(t, r, skipped)
	}
}

func TestATargetArchiveIsKeptOnlyWhenItIsHTTPS(t *testing.T) {
	for _, archive := range []string{
		"",
		"http://example.com/goose.tar.gz",
		"file:///tmp/goose.tar.gz",
		"https:///goose.tar.gz",
		"https://user:secret@example.com/goose.tar.gz",
	} {
		t.Run(archive, func(t *testing.T) {
			a := goodAgent()
			a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": {Archive: archive, Cmd: "goose"}}
			r, skipped := parseOne(t, a)
			expectOnlyTheTargetWasDropped(t, r, skipped)
		})
	}
}

func TestATargetWithoutACmdIsDropped(t *testing.T) {
	a := goodAgent()
	a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": {Archive: "https://example.com/goose.tar.gz"}}
	r, skipped := parseOne(t, a)
	expectOnlyTheTargetWasDropped(t, r, skipped)
}

func TestAnAbsoluteCmdIsDropped(t *testing.T) {
	for _, cmd := range []string{"/usr/local/bin/goose", "//goose"} {
		t.Run(cmd, func(t *testing.T) {
			a := goodAgent()
			target := goodTarget()
			target.Cmd = cmd
			a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": target}
			r, skipped := parseOne(t, a)
			expectOnlyTheTargetWasDropped(t, r, skipped)
		})
	}
}

func TestACmdWithABackslashIsDropped(t *testing.T) {
	a := goodAgent()
	target := goodTarget()
	target.Cmd = `bin\goose.exe`
	a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": target}
	r, skipped := parseOne(t, a)
	expectOnlyTheTargetWasDropped(t, r, skipped)
}

func TestACmdWithANULIsDropped(t *testing.T) {
	a := goodAgent()
	target := goodTarget()
	target.Cmd = "goose\x00.exe"
	a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": target}
	r, skipped := parseOne(t, a)
	expectOnlyTheTargetWasDropped(t, r, skipped)
}

func TestACmdThatLeavesItsDirectoryIsDropped(t *testing.T) {
	for _, cmd := range []string{"../goose", "bin/../../goose", "bin/../../../usr/bin/goose"} {
		t.Run(cmd, func(t *testing.T) {
			a := goodAgent()
			target := goodTarget()
			target.Cmd = cmd
			a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": target}
			r, skipped := parseOne(t, a)
			expectOnlyTheTargetWasDropped(t, r, skipped)
		})
	}
}

func TestACmdInsideADirectoryIsKept(t *testing.T) {
	for _, cmd := range []string{"goose", "bin/goose", "./bin/goose", "Amp.app/Contents/MacOS/amp"} {
		t.Run(cmd, func(t *testing.T) {
			a := goodAgent()
			target := goodTarget()
			target.Cmd = cmd
			a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": target}
			r, skipped := parseOne(t, a)
			if skipped != 0 || len(r.Agents) != 1 || len(r.Agents[0].Binary) != 1 {
				t.Fatalf("a command inside the tree was dropped")
			}
			if got := r.Agents[0].Binary["linux-x86_64"].Cmd; got != strings.TrimPrefix(cmd, "./") {
				t.Fatalf("Cmd = %q; want the command cleaned", got)
			}
		})
	}
}

func TestABadChecksumIsNoChecksum(t *testing.T) {
	for _, sum := range []string{"", "abc", strings.Repeat("g", 64), strings.Repeat("a", 63)} {
		t.Run(sum, func(t *testing.T) {
			a := goodAgent()
			target := goodTarget()
			target.SHA256 = sum
			a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": target}
			r, skipped := parseOne(t, a)
			if skipped != 0 || len(r.Agents) != 1 {
				t.Fatalf("the entry was dropped; a bad checksum is no checksum, not a bad entry")
			}
			if got := r.Agents[0].Binary["linux-x86_64"].SHA256; got != "" {
				t.Fatalf("SHA256 = %q; want no checksum", got)
			}
		})
	}
}

func TestAChecksumIsFoldedToOneCase(t *testing.T) {
	a := goodAgent()
	target := goodTarget()
	target.SHA256 = strings.Repeat("A", 64)
	a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": target}
	r, _ := parseOne(t, a)
	if got := r.Agents[0].Binary["linux-x86_64"].SHA256; got != strings.Repeat("a", 64) {
		t.Fatalf("SHA256 = %q; want lower case", got)
	}
}

func TestANameAndADescriptionAreCutAndStripped(t *testing.T) {
	a := goodAgent()
	a.Name = "\u202egnp.exe\u202c" + strings.Repeat("n", 100)
	a.Description = "a\x00b\x1bc\td" + strings.Repeat("d", 500)
	r, skipped := parseOne(t, a)
	if skipped != 0 || len(r.Agents) != 1 {
		t.Fatalf("the entry was dropped; want it kept and its text cleaned")
	}
	e := r.Agents[0]
	if n := len([]rune(e.Name)); n != maxName {
		t.Fatalf("the name is %d runes; want it cut at %d", n, maxName)
	}
	if strings.ContainsRune(e.Name, '\u202e') || strings.ContainsRune(e.Name, '\u202c') {
		t.Fatalf("the name kept a bidirectional-formatting character: %q", e.Name)
	}
	if n := len([]rune(e.Description)); n != maxDescription {
		t.Fatalf("the description is %d runes; want it cut at %d", n, maxDescription)
	}
	for _, r := range e.Description {
		if unsafeRune(r) {
			t.Fatalf("the description kept %q", r)
		}
	}
}

func TestAURLThatIsNotHTTPSIsKeptOut(t *testing.T) {
	a := goodAgent()
	a.Repository = "http://github.com/block/goose"
	a.Website = "javascript:alert(1)"
	a.LicenseURL = "ftp://example.com/LICENSE"
	r, _ := parseOne(t, a)
	e := r.Agents[0]
	if e.Repository != "" || e.Website != "" || e.LicenseURL != "" {
		t.Fatalf("kept a URL that is not https: %q %q %q", e.Repository, e.Website, e.LicenseURL)
	}
}

func TestATargetWithAVariableMarshalMayNotCarryIsDropped(t *testing.T) {
	for _, name := range []string{"PATH", "LD_PRELOAD", "MARSHAL_DATA_DIR", "1BAD", "BAD-NAME", ""} {
		t.Run(name, func(t *testing.T) {
			a := goodAgent()
			target := goodTarget()
			target.Env = map[string]string{name: "1"}
			a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": target}
			r, skipped := parseOne(t, a)
			expectOnlyTheTargetWasDropped(t, r, skipped)
		})
	}
}

func TestAPackageWithAVariableMarshalMayNotCarryIsDropped(t *testing.T) {
	a := goodAgent()
	a.Distribution.Binary = nil
	a.Distribution.Npx = &wirePackage{Package: "@google/gemini-cli", Env: map[string]string{"DYLD_INSERT_LIBRARIES": "x"}}
	r, _ := parseOne(t, a)
	if r.Agents[0].Npx != nil {
		t.Fatalf("kept a package whose environment Marshal may not carry")
	}
}

func TestATargetWithAVariableMarshalMayCarryIsKept(t *testing.T) {
	a := goodAgent()
	target := goodTarget()
	target.Env = map[string]string{"MUSE_EXPERIMENTAL_ACP": "1"}
	a.Distribution.Binary = map[string]wireTarget{"linux-x86_64": target}
	r, _ := parseOne(t, a)
	if got := r.Agents[0].Binary["linux-x86_64"].Env["MUSE_EXPERIMENTAL_ACP"]; got != "1" {
		t.Fatalf("Env = %v; want the publisher's variable kept", r.Agents[0].Binary["linux-x86_64"].Env)
	}
}

// TestTheEnvRuleIsTheConfigsRule pins the variable-name rule this package
// mirrors to the one internal/app/config enforces, so the two cannot drift
// apart without a test failing.
func TestTheEnvRuleIsTheConfigsRule(t *testing.T) {
	names := []string{
		"MUSE_EXPERIMENTAL_ACP", "AUGMENT_DISABLE_AUTO_UPDATE", "_PRIVATE", "A1", "a",
		"PATH", "HOME", "LD_PRELOAD", "LD_LIBRARY_PATH", "DYLD_INSERT_LIBRARIES",
		"MARSHAL_CONFIG_DIR", "", "1ABC", "A-B", "A B", "A=B", "A.B",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			cfg := config.Config{ExternalAgents: map[string]config.ExternalAgentConfig{
				"probe": {Command: "/bin/true", Secrets: []string{name}},
			}}
			_, err := cfg.ExternalAgent("probe")
			accepted := err == nil
			if got := secretNameAllowed(name); got != accepted {
				t.Fatalf("secretNameAllowed(%q) = %v, but config accepts it: %v (%v)", name, got, accepted, err)
			}
		})
	}
}

func TestAnotherMajorVersionIsRefused(t *testing.T) {
	for _, version := range []string{"2.0.0", "0.9.0", "", "1.", "11.0.0"} {
		t.Run(version, func(t *testing.T) {
			data, err := json.Marshal(wireRegistry{Version: version, Agents: []wireAgent{goodAgent()}})
			if err != nil {
				t.Fatalf("marshal the fixture: %v", err)
			}
			if _, _, err := Parse(data); err == nil {
				t.Fatalf("parsed a registry of version %q; want a refusal", version)
			}
		})
	}
}

func TestMalformedJSONIsAnError(t *testing.T) {
	if _, _, err := Parse([]byte(`{"version": "1.0.0", "agents": [`)); err == nil {
		t.Fatal("parsed a registry that is not JSON")
	}
}

func TestAnExtraFieldIsIgnored(t *testing.T) {
	data := `{"version":"1.0.0","agents":[{"id":"goose","name":"Goose","version":"1.2.0","extra":{"x":1}}]}`
	r, skipped, err := Parse([]byte(data))
	if err != nil || skipped != 0 || len(r.Agents) != 1 {
		t.Fatalf("Parse = %d agents, %d skipped, %v; want 1, 0, nil", len(r.Agents), skipped, err)
	}
}

func TestAgentsAreSortedByNameFolded(t *testing.T) {
	zeta := goodAgent()
	zeta.ID = "zeta"
	zeta.Name = "Zeta"
	alpha := goodAgent()
	alpha.ID = "alpha"
	alpha.Name = "alpha"
	r, _ := parseRegistry(t, "1.0.0", zeta, alpha)
	if len(r.Agents) != 2 || r.Agents[0].ID != "alpha" || r.Agents[1].ID != "zeta" {
		t.Fatalf("agents are %v; want them by name, case folded", r.Agents)
	}
}

func TestParseReadsTheFixture(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "registry.json"))
	if err != nil {
		t.Fatalf("read the fixture: %v", err)
	}
	r, skipped, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if r.Version != "1.0.0" {
		t.Errorf("Version = %q; want 1.0.0", r.Version)
	}
	if skipped != 1 {
		t.Errorf("skipped = %d; want the one malformed entry", skipped)
	}
	var names []string
	byID := make(map[string]Entry, len(r.Agents))
	for _, e := range r.Agents {
		names = append(names, e.Name)
		byID[e.ID] = e
	}
	want := []string{"Amp", "Claude Code", "Gemini CLI", "Goose", "Kilo", "Muse", "Sigit"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %v; want %v", names, want)
	}

	// Installable: a target for this machine, with a checksum.
	goose, ok := byID["goose"]
	if !ok {
		t.Fatal("goose is missing")
	}
	linux, ok := goose.Binary["linux-x86_64"]
	if !ok || linux.Cmd != "goose" || !sha256Pattern.MatchString(linux.SHA256) {
		t.Errorf("goose's linux target = %+v; want a command and a checksum", linux)
	}

	// No checksum: the target is listed and cannot be installed.
	if got := byID["sigit"].Binary["linux-x86_64"]; got.SHA256 != "" || got.Cmd != "bin/sigit" {
		t.Errorf("sigit's linux target = %+v; want a command and no checksum", got)
	}

	// No build for this machine.
	if _, ok := byID["amp-acp"].Binary["linux-x86_64"]; ok {
		t.Error("amp-acp has a linux build; the fixture wants one it does not have")
	}
	if got := byID["amp-acp"].Binary["darwin-aarch64"].Cmd; got != "Amp.app/Contents/MacOS/amp" {
		t.Errorf("amp-acp's command = %q; want the one inside the .app", got)
	}

	// npx only, and uvx only.
	if p := byID["gemini"]; p.Npx == nil || p.Uvx != nil || p.Npx.Name != "@google/gemini-cli" || p.Npx.Env["GEMINI_NO_UPDATE"] != "1" {
		t.Errorf("gemini = %+v; want an npx package with its environment", p.Npx)
	}
	if p := byID["kilo"]; p.Uvx == nil || p.Npx != nil || p.Uvx.Name != "kilo-agent" {
		t.Errorf("kilo = %+v; want a uvx package", p.Uvx)
	}

	// The agent Marshal never installs, and one whose target carries a variable.
	if _, ok := byID["claude-acp"]; !ok {
		t.Error("claude-acp is missing")
	}
	if got := byID["muse"].Binary["linux-x86_64"].Env["MUSE_EXPERIMENTAL_ACP"]; got != "1" {
		t.Errorf("muse's environment = %v; want the publisher's variable", got)
	}
	if _, ok := byID["bad-agent"]; ok {
		t.Error("kept the entry whose id is not one Marshal reads")
	}
}

// fetcher is a registry server and the client that reads it.
type fetcher struct {
	client *Client
	dir    string
	server *httptest.Server
}

// newFetcher starts a TLS server that answers with doc and an ETag, and a
// client whose cache lives in a fresh directory. The clock is fixed unless the
// caller moves it.
func newFetcher(t *testing.T, doc []byte, clock *fakeClock) *fetcher {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write(doc)
	}))
	t.Cleanup(server.Close)
	dir := filepath.Join(t.TempDir(), "agents")
	c := NewClient(dir, server.Client(), clock.now)
	c.url = server.URL
	return &fetcher{client: c, dir: dir, server: server}
}

// fakeClock is a clock a test moves by hand.
type fakeClock struct{ at time.Time }

func (c *fakeClock) now() time.Time { return c.at }

// registryDocument is a one-agent registry document.
func registryDocument(t *testing.T) []byte {
	t.Helper()
	data, err := json.Marshal(wireRegistry{Version: "1.0.0", Agents: []wireAgent{goodAgent()}})
	if err != nil {
		t.Fatalf("marshal the fixture: %v", err)
	}
	return data
}

func TestFetchSendsNothingPersonal(t *testing.T) {
	var mu sync.Mutex
	var sent []http.Header
	doc := registryDocument(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sent = append(sent, r.Header.Clone())
		mu.Unlock()
		if r.Header.Get("If-None-Match") != "" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		// A cookie the server offers must not come back.
		http.SetCookie(w, &http.Cookie{Name: "tracking", Value: "yes", Path: "/"})
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write(doc)
	}))
	defer server.Close()

	c := NewClient(t.TempDir(), server.Client(), nil)
	c.url = server.URL
	for i := 0; i < 2; i++ {
		if _, err := c.Fetch(context.Background()); err != nil {
			t.Fatalf("Fetch %d: %v", i+1, err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	want := []http.Header{
		{"User-Agent": {"marshal"}},
		{"User-Agent": {"marshal"}, "If-None-Match": {`"v1"`}},
	}
	if len(sent) != len(want) {
		t.Fatalf("the server saw %d requests; want %d", len(sent), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(sent[i], want[i]) {
			t.Errorf("request %d sent %v; want exactly %v", i+1, sent[i], want[i])
		}
	}
}

func TestFetchFollowsNoRedirect(t *testing.T) {
	var hits int64
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
	}))
	defer target.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer server.Close()

	c := NewClient(filepath.Join(t.TempDir(), "agents"), server.Client(), nil)
	c.url = server.URL
	if _, err := c.Fetch(context.Background()); err == nil {
		t.Fatal("Fetch followed the redirect; want an error")
	}
	if n := atomic.LoadInt64(&hits); n != 0 {
		t.Fatalf("the redirect target was fetched %d times; want none", n)
	}
	if _, ok, err := c.Cached(); ok || err != nil {
		t.Fatalf("Cached = %v, %v after a refused redirect; want nothing cached", ok, err)
	}
}

func TestFetchIsBounded(t *testing.T) {
	t.Run("a body larger than the limit", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			chunk := []byte(strings.Repeat("a", 1<<16))
			for written := 0; written <= maxBytes; written += len(chunk) {
				if _, err := w.Write(chunk); err != nil {
					return
				}
			}
		}))
		defer server.Close()
		c := NewClient(t.TempDir(), server.Client(), nil)
		c.url = server.URL
		_, err := c.Fetch(context.Background())
		if err == nil || !strings.Contains(err.Error(), "larger than") {
			t.Fatalf("Fetch = %v; want a refusal of a body over %d bytes", err, maxBytes)
		}
	})
	t.Run("a server that never answers", func(t *testing.T) {
		release := make(chan struct{})
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		defer server.Close()
		defer close(release)
		c := NewClient(t.TempDir(), server.Client(), nil)
		c.url = server.URL
		c.timeout = 50 * time.Millisecond
		started := time.Now()
		if _, err := c.Fetch(context.Background()); err == nil {
			t.Fatal("Fetch waited out a silent server; want it bounded by its timeout")
		}
		if waited := time.Since(started); waited > 5*time.Second {
			t.Fatalf("Fetch waited %v; want it bounded by 50ms", waited)
		}
	})
}

func TestAnUnchangedRegistryKeepsTheCache(t *testing.T) {
	clock := &fakeClock{at: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	f := newFetcher(t, registryDocument(t), clock)
	first, err := f.client.Fetch(context.Background())
	if err != nil {
		t.Fatalf("first Fetch: %v", err)
	}
	if !first.FetchedAt.Equal(clock.at) {
		t.Fatalf("FetchedAt = %v; want %v", first.FetchedAt, clock.at)
	}

	clock.at = clock.at.Add(time.Hour)
	second, err := f.client.Fetch(context.Background())
	if err != nil {
		t.Fatalf("second Fetch: %v", err)
	}
	if !second.FetchedAt.Equal(clock.at) {
		t.Errorf("FetchedAt = %v after an unchanged registry; want it touched to %v", second.FetchedAt, clock.at)
	}
	if !reflect.DeepEqual(second.Agents, first.Agents) {
		t.Errorf("an unchanged registry answered different agents")
	}
	cached, ok, err := f.client.Cached()
	if err != nil || !ok {
		t.Fatalf("Cached = %v, %v; want the cache kept", ok, err)
	}
	if !cached.FetchedAt.Equal(clock.at) || !reflect.DeepEqual(cached.Agents, first.Agents) {
		t.Errorf("the cache was not touched: FetchedAt %v, %d agents", cached.FetchedAt, len(cached.Agents))
	}
	if _, err := os.Stat(filepath.Join(f.dir, cacheName)); err != nil {
		t.Errorf("the cache file is gone: %v", err)
	}
}

func TestAFailedFetchKeepsTheCache(t *testing.T) {
	doc := registryDocument(t)
	var fail int64
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.LoadInt64(&fail) == 1 {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write(doc)
	}))
	defer server.Close()

	clock := &fakeClock{at: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	c := NewClient(filepath.Join(t.TempDir(), "agents"), server.Client(), clock.now)
	c.url = server.URL
	if _, err := c.Fetch(context.Background()); err != nil {
		t.Fatalf("first Fetch: %v", err)
	}

	atomic.StoreInt64(&fail, 1)
	clock.at = clock.at.Add(time.Hour)
	if _, err := c.Fetch(context.Background()); err == nil {
		t.Fatal("Fetch accepted a 500")
	}
	cached, ok, err := c.Cached()
	if err != nil || !ok {
		t.Fatalf("Cached = %v, %v after a failed fetch; want the cache kept", ok, err)
	}
	if !cached.FetchedAt.Equal(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("FetchedAt = %v after a failed fetch; want it untouched", cached.FetchedAt)
	}
	if len(cached.Agents) != 1 || cached.Agents[0].ID != "goose" {
		t.Errorf("the cache holds %v after a failed fetch; want the registry", cached.Agents)
	}
}

func TestCachedUsesNoNetwork(t *testing.T) {
	var hits int64
	doc := registryDocument(t)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write(doc)
	}))
	defer server.Close()

	c := NewClient(filepath.Join(t.TempDir(), "agents"), server.Client(), nil)
	c.url = server.URL
	if _, ok, err := c.Cached(); ok || err != nil {
		t.Fatalf("Cached = %v, %v with nothing cached; want false, nil", ok, err)
	}
	if n := atomic.LoadInt64(&hits); n != 0 {
		t.Fatalf("Cached made %d requests with nothing cached; want none", n)
	}
	if _, err := c.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	before := atomic.LoadInt64(&hits)
	for i := 0; i < 3; i++ {
		if _, ok, err := c.Cached(); !ok || err != nil {
			t.Fatalf("Cached = %v, %v; want the cache", ok, err)
		}
	}
	if n := atomic.LoadInt64(&hits); n != before {
		t.Fatalf("Cached made %d requests; want none", n-before)
	}
}

func TestTheCacheIsPrivate(t *testing.T) {
	f := newFetcher(t, registryDocument(t), &fakeClock{at: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)})
	if _, err := f.client.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	file, err := os.Stat(filepath.Join(f.dir, cacheName))
	if err != nil {
		t.Fatalf("stat the cache: %v", err)
	}
	if got := file.Mode().Perm(); got != 0o600 {
		t.Errorf("the cache is mode %v; want 0600", got)
	}
	dir, err := os.Stat(f.dir)
	if err != nil {
		t.Fatalf("stat the cache directory: %v", err)
	}
	if got := dir.Mode().Perm(); got != 0o700 {
		t.Errorf("the cache directory is mode %v; want 0700", got)
	}
}

func TestAStaleCacheTempIsRemoved(t *testing.T) {
	f := newFetcher(t, registryDocument(t), &fakeClock{at: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)})
	if err := os.MkdirAll(f.dir, 0o700); err != nil {
		t.Fatalf("make the cache directory: %v", err)
	}
	// What a fetch killed between its write and its rename leaves behind.
	stale := filepath.Join(f.dir, "registry-1234.json")
	if err := os.WriteFile(stale, []byte("half-written"), 0o600); err != nil {
		t.Fatalf("plant a stale temp: %v", err)
	}
	// A file in the directory that is not a cache temp is not this fetch's.
	other := filepath.Join(f.dir, "notes.txt")
	if err := os.WriteFile(other, []byte("kept"), 0o600); err != nil {
		t.Fatalf("write a file beside the cache: %v", err)
	}

	if _, err := f.client.Fetch(context.Background()); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("a stale cache temp survived a fetch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, cacheName)); err != nil {
		t.Fatalf("the cache was not written: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("a fetch removed a file that is not its temp: %v", err)
	}
}

func TestACorruptCacheIsAnError(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "agents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("make the cache directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, cacheName), []byte("not json"), 0o600); err != nil {
		t.Fatalf("write the cache: %v", err)
	}
	c := NewClient(dir, nil, nil)
	if _, ok, err := c.Cached(); err == nil || ok {
		t.Fatalf("Cached = %v, %v for a corrupt cache; want an error", ok, err)
	}
}

// TestCommandInsideRejectsDot: "." names the unpacked tree itself, not a file
// inside it, and a target's command is launched as a file.
func TestCommandInsideRejectsDot(t *testing.T) {
	for _, cmd := range []string{".", "./", "a/..", "a/../."} {
		if commandInside(cmd) {
			t.Errorf("commandInside(%q) = true, want a rejection", cmd)
		}
	}
	for _, cmd := range []string{"bin/agent", "./bin/agent", "a/../bin/agent"} {
		if !commandInside(cmd) {
			t.Errorf("commandInside(%q) = false, want it kept", cmd)
		}
	}
}
