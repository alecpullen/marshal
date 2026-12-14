package trust

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTrustStoreDirectoryPermissions(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "marshal-data")
	s := NewStore(dataDir)
	if err := s.Save(map[string]Record{}); err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Stat(dataDir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("directory permissions: got %o, want 700", perm)
	}
}

// TestTrustStoreTightensExistingDirPermissions verifies that Save also
// tightens a data directory that already exists with looser permissions
// (e.g. created by a pre-hardening version), rather than only applying
// 0700 to newly-created directories.
func TestTrustStoreTightensExistingDirPermissions(t *testing.T) {
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "marshal-data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	s := NewStore(dataDir)
	if err := s.Save(map[string]Record{}); err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Stat(dataDir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o700 {
		t.Errorf("directory permissions: got %o, want 700", perm)
	}
}

func TestTrustStoreCorruptLoadLogsWarning(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	if err := os.WriteFile(filepath.Join(dir, "trust.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	s.SetLogger(slog.New(slog.NewTextHandler(&buf, nil)))

	trusted, err := s.IsTrusted("/some/project")
	if err != nil {
		t.Fatalf("IsTrusted must stay fail-closed without surfacing error, got: %v", err)
	}
	if trusted {
		t.Error("corrupt store must resolve to untrusted")
	}
	if !strings.Contains(buf.String(), "trust") {
		t.Errorf("expected warning log mentioning trust store, got: %q", buf.String())
	}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	trusted, err := store.IsTrusted("/some/project")
	if err != nil {
		t.Fatalf("IsTrusted: %v", err)
	}
	if trusted {
		t.Fatal("expected not trusted for new store")
	}

	err = store.SetTrust("/some/project", true, "abc123")
	if err != nil {
		t.Fatalf("SetTrust: %v", err)
	}

	trusted, err = store.IsTrusted("/some/project")
	if err != nil {
		t.Fatalf("IsTrusted after set: %v", err)
	}
	if !trusted {
		t.Fatal("expected trusted after SetTrust")
	}
}

func TestStoreSessionOnlyNotPersisted(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	err := store.SetTrust("/some/project", false, "")
	if err != nil {
		t.Fatalf("SetTrust session-only: %v", err)
	}

	trusted, err := store.IsTrusted("/some/project")
	if err != nil {
		t.Fatalf("IsTrusted: %v", err)
	}
	if trusted {
		t.Fatal("session-only trust should not be persisted")
	}
}

func TestStorePersistenceAcrossInstances(t *testing.T) {
	dir := t.TempDir()
	store1 := NewStore(dir)
	store1.SetTrust("/some/project", true, "abc123")

	store2 := NewStore(dir)
	trusted, err := store2.IsTrusted("/some/project")
	if err != nil {
		t.Fatalf("IsTrusted: %v", err)
	}
	if !trusted {
		t.Fatal("expected trusted across store instances")
	}
}

func TestHasProjectConfig(t *testing.T) {
	dir := t.TempDir()

	if HasProjectConfig(dir) {
		t.Fatal("expected no project config in empty dir")
	}

	marshalDir := filepath.Join(dir, ".marshal")
	os.MkdirAll(marshalDir, 0755)
	os.WriteFile(filepath.Join(marshalDir, "config.toml"), []byte("[project]\nname = \"test\""), 0644)

	if !HasProjectConfig(dir) {
		t.Fatal("expected project config to be detected")
	}
}

func TestStoreEmptyLoad(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	records, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("expected empty records, got %d", len(records))
	}
}

func TestStoreMultipleProjects(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	store.SetTrust("/proj/a", true, "hash1")
	store.SetTrust("/proj/b", true, "hash2")

	trusted, _ := store.IsTrusted("/proj/a")
	if !trusted {
		t.Fatal("expected /proj/a trusted")
	}
	trusted, _ = store.IsTrusted("/proj/b")
	if !trusted {
		t.Fatal("expected /proj/b trusted")
	}
	trusted, _ = store.IsTrusted("/proj/c")
	if trusted {
		t.Fatal("expected /proj/c not trusted")
	}
}

func TestConfigHashForMissingFile(t *testing.T) {
	dir := t.TempDir()
	hash, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor missing file: %v", err)
	}
	if hash != "" {
		t.Fatalf("expected empty hash for missing config, got %q", hash)
	}
}

func TestConfigHashForStableAndDistinct(t *testing.T) {
	dir := t.TempDir()
	marshalDir := filepath.Join(dir, ".marshal")
	if err := os.MkdirAll(marshalDir, 0755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(marshalDir, "config.toml")
	if err := os.WriteFile(path, []byte("[project]\nname = \"a\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	hash1, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor: %v", err)
	}
	if hash1 == "" {
		t.Fatal("expected non-empty hash for present config")
	}
	// Same content yields the same hash.
	hash1b, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor repeat: %v", err)
	}
	if hash1b != hash1 {
		t.Fatalf("hash not stable: %q vs %q", hash1, hash1b)
	}
	// Modified content yields a different hash.
	if err := os.WriteFile(path, []byte("[project]\nname = \"b\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	hash2, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor modified: %v", err)
	}
	if hash2 == hash1 {
		t.Fatalf("expected distinct hash after content change, both = %q", hash1)
	}
}

func TestStoreStoredConfigHash(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	abs, _ := filepath.Abs(dir)

	// Empty before any SetTrust.
	hash, err := store.StoredConfigHash(abs)
	if err != nil {
		t.Fatalf("StoredConfigHash empty: %v", err)
	}
	if hash != "" {
		t.Fatalf("expected empty hash for missing record, got %q", hash)
	}

	if err := store.SetTrust(abs, true, "abc123"); err != nil {
		t.Fatalf("SetTrust: %v", err)
	}
	hash, err = store.StoredConfigHash(abs)
	if err != nil {
		t.Fatalf("StoredConfigHash after set: %v", err)
	}
	if hash != "abc123" {
		t.Fatalf("StoredConfigHash = %q, want abc123", hash)
	}
}

func TestStoreRefreshConfigHash(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	abs, _ := filepath.Abs(dir)

	if err := store.SetTrust(abs, true, "oldhash"); err != nil {
		t.Fatalf("SetTrust: %v", err)
	}
	before, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	trustedAt := before[abs].TrustedAt

	if err := store.RefreshConfigHash(abs, "newhash"); err != nil {
		t.Fatalf("RefreshConfigHash: %v", err)
	}

	hash, err := store.StoredConfigHash(abs)
	if err != nil {
		t.Fatalf("StoredConfigHash: %v", err)
	}
	if hash != "newhash" {
		t.Fatalf("StoredConfigHash = %q, want newhash", hash)
	}
	after, err := store.Load()
	if err != nil {
		t.Fatalf("Load after refresh: %v", err)
	}
	if !after[abs].Trusted {
		t.Fatal("refresh cleared the trusted flag")
	}
	if !after[abs].TrustedAt.Equal(trustedAt) {
		t.Fatalf("refresh changed TrustedAt: was %v, now %v", trustedAt, after[abs].TrustedAt)
	}
}

// RefreshConfigHash must never grant trust: it only updates an existing
// trusted record, so a project that was never trusted (or was trusted
// for the session only) stays untrusted.
func TestStoreRefreshConfigHashNeverGrantsTrust(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)
	abs, _ := filepath.Abs(dir)

	if err := store.RefreshConfigHash(abs, "newhash"); err != nil {
		t.Fatalf("RefreshConfigHash absent record: %v", err)
	}
	trusted, err := store.IsTrusted(abs)
	if err != nil {
		t.Fatalf("IsTrusted: %v", err)
	}
	if trusted {
		t.Fatal("RefreshConfigHash created a trusted record from nothing")
	}

	// Session-only trust leaves no record; refresh must not create one.
	if err := store.SetTrust(abs, false, ""); err != nil {
		t.Fatalf("SetTrust session: %v", err)
	}
	if err := store.RefreshConfigHash(abs, "newhash"); err != nil {
		t.Fatalf("RefreshConfigHash session-only: %v", err)
	}
	trusted, err = store.IsTrusted(abs)
	if err != nil {
		t.Fatalf("IsTrusted after session-only: %v", err)
	}
	if trusted {
		t.Fatal("RefreshConfigHash promoted session-only trust to permanent")
	}
}

func TestStoreLoadToleratesZonelessTimestamp(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	// Write a trust store with a zoneless timestamp (no timezone offset).
	trustData := `{"/some/project": {"trusted": true, "config_hash": "abc123", "trusted_at": "2026-07-24T15:30:00"}}`
	if err := os.WriteFile(store.path, []byte(trustData), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	records, err := store.Load()
	if err != nil {
		t.Fatalf("Load with zoneless timestamp: %v", err)
	}
	r, ok := records["/some/project"]
	if !ok {
		t.Fatal("expected record for /some/project")
	}
	if !r.Trusted {
		t.Fatal("expected trusted = true")
	}
	if r.ConfigHash != "abc123" {
		t.Fatalf("config_hash = %q, want abc123", r.ConfigHash)
	}
	if r.TrustedAt.IsZero() {
		t.Fatal("expected non-zero TrustedAt")
	}
	// Verify it was parsed as UTC.
	if r.TrustedAt.Location() != time.UTC {
		t.Fatalf("expected UTC location, got %v", r.TrustedAt.Location())
	}
}

func TestStoreIsTrustedToleratesZonelessTimestamp(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(dir)

	// Write a trust store with a zoneless timestamp.
	trustData := `{"/some/project": {"trusted": true, "config_hash": "abc123", "trusted_at": "2026-07-24T15:30:00"}}`
	if err := os.WriteFile(store.path, []byte(trustData), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	trusted, err := store.IsTrusted("/some/project")
	if err != nil {
		t.Fatalf("IsTrusted: %v", err)
	}
	if !trusted {
		t.Fatal("expected trusted = true")
	}
}

func writeProjectConfig(t *testing.T, dir, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".marshal"), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".marshal", "config.toml"), []byte(contents), 0644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestEvaluateNoProjectConfig(t *testing.T) {
	dir := t.TempDir()
	decision, needsPrompt, err := Evaluate(NewStore(t.TempDir()), dir)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if decision != DecisionDontTrust || needsPrompt {
		t.Fatalf("got (%v, %v), want (dont_trust, false)", decision, needsPrompt)
	}
}

func TestEvaluateUntrustedProjectNeedsPrompt(t *testing.T) {
	dir := t.TempDir()
	writeProjectConfig(t, dir, "[project]\nname = \"x\"\n")
	decision, needsPrompt, err := Evaluate(NewStore(t.TempDir()), dir)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if decision != DecisionDontTrust || !needsPrompt {
		t.Fatalf("got (%v, %v), want (dont_trust, true)", decision, needsPrompt)
	}
}

func TestEvaluateTrustedHashMatchSkipsPrompt(t *testing.T) {
	dir := t.TempDir()
	writeProjectConfig(t, dir, "[project]\nname = \"x\"\n")
	store := NewStore(t.TempDir())
	abs := Canonicalize(dir)
	hash, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor: %v", err)
	}
	if err := store.SetTrust(abs, true, hash); err != nil {
		t.Fatalf("SetTrust: %v", err)
	}
	decision, needsPrompt, err := Evaluate(store, dir)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if decision != DecisionTrustPermanent || needsPrompt {
		t.Fatalf("got (%v, %v), want (trust_permanent, false)", decision, needsPrompt)
	}
}

func TestEvaluateStaleHashRePrompts(t *testing.T) {
	dir := t.TempDir()
	writeProjectConfig(t, dir, "[project]\nname = \"x\"\n")
	store := NewStore(t.TempDir())
	abs := Canonicalize(dir)
	hash, _ := ConfigHashFor(dir)
	if err := store.SetTrust(abs, true, hash); err != nil {
		t.Fatalf("SetTrust: %v", err)
	}
	// Config changes after trust was recorded → must re-prompt.
	writeProjectConfig(t, dir, "[project]\nname = \"changed\"\n")
	decision, needsPrompt, err := Evaluate(store, dir)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if decision != DecisionDontTrust || !needsPrompt {
		t.Fatalf("got (%v, %v), want (dont_trust, true)", decision, needsPrompt)
	}
}

func TestTerminalResolverRePromptsOnConfigChange(t *testing.T) {
	dir := t.TempDir()
	marshalDir := filepath.Join(dir, ".marshal")
	if err := os.MkdirAll(marshalDir, 0755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(marshalDir, "config.toml")
	if err := os.WriteFile(configPath, []byte("[project]\nname = \"v1\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	store := NewStore(dataDir)
	in := strings.NewReader("")
	resolver := NewTerminalResolver(store)
	resolver.SetIn(in)

	// First resolution: no record exists, the prompt is needed but
	// stdin is empty so we get DontTrust. Record the trust via the
	// store directly to simulate a prior trust-grant. Key it
	// canonically, the way Record does, or the seeded record is
	// invisible to Resolve behind macOS's /tmp symlink.
	abs := Canonicalize(dir)
	currentHash, _ := ConfigHashFor(dir)
	if err := store.SetTrust(abs, true, currentHash); err != nil {
		t.Fatal(err)
	}

	// Second resolution with the same config: should return
	// TrustPermanent without prompting (hash matches).
	decision, err := resolver.Resolve(dir, true)
	if err != nil {
		t.Fatalf("Resolve unchanged: %v", err)
	}
	if decision != DecisionTrustPermanent {
		t.Fatalf("decision = %s, want TrustPermanent", decision)
	}

	// Modify the config: the stored hash no longer matches, so
	// Resolve must fall through to the prompt path. With an empty
	// stdin the prompt returns DontTrust.
	if err := os.WriteFile(configPath, []byte("[project]\nname = \"v2\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	decision, err = resolver.Resolve(dir, true)
	if err != nil {
		t.Fatalf("Resolve changed: %v", err)
	}
	if decision != DecisionDontTrust {
		t.Fatalf("decision = %s, want DontTrust after config change (re-prompt fell through to empty stdin)", decision)
	}
}

func writeProjectFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, ".marshal", rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestConfigHashForConfigOnlyIsPinned(t *testing.T) {
	dir := t.TempDir()
	content := "[project]\nname = \"a\"\n"
	writeProjectFile(t, dir, "config.toml", content)
	got, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The pre-workspace rule: sha256 of config.toml alone.
	sum := sha256.Sum256([]byte(content))
	if want := hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("hash = %s, want %s", got, want)
	}
}

func TestConfigHashForWorkspaceFiles(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "config.toml", "[project]\nname = \"a\"\n")
	base, _ := ConfigHashFor(dir)

	writeProjectFile(t, dir, "workspaces/api.toml", "[workspace]\nname = \"api\"\n")
	withOne, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatal(err)
	}
	if withOne == base {
		t.Fatal("adding a workspace file did not change the hash")
	}

	writeProjectFile(t, dir, "workspaces/api.toml", "[workspace]\nname = \"api2\"\n")
	edited, _ := ConfigHashFor(dir)
	if edited == withOne {
		t.Fatal("editing a workspace file did not change the hash")
	}

	writeProjectFile(t, dir, "workspaces/web.toml", "[workspace]\nname = \"web\"\n")
	two, _ := ConfigHashFor(dir)
	again, _ := ConfigHashFor(dir)
	if two == edited || two != again {
		t.Fatal("hash with two workspace files must differ from one and be stable")
	}

	// Non-toml files and subdirectories are not covered.
	writeProjectFile(t, dir, "workspaces/notes.txt", "x")
	if h, _ := ConfigHashFor(dir); h != two {
		t.Fatal("non-toml file changed the hash")
	}
}

func TestWorkspaceFileCountsAsProjectConfig(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "workspaces/api.toml", "[workspace]\nname = \"api\"\n")
	if !HasProjectConfig(dir) {
		t.Fatal("workspace file without config.toml should count as project config")
	}
	h, err := ConfigHashFor(dir)
	if err != nil || h == "" {
		t.Fatalf("hash = %q err = %v, want a hash for a workspace-only project", h, err)
	}
}

func TestWorkspaceFilesUnreadableDirFailsClosed(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "config.toml", "[project]\n")
	// A file where the workspaces directory should be: ReadDir fails with
	// something other than not-exist.
	writeProjectFile(t, dir, "workspaces", "not a directory")
	if _, err := ConfigHashFor(dir); err == nil {
		t.Fatal("ConfigHashFor should return the listing error, not the config-only hash")
	}
	if !HasProjectConfig(dir) {
		t.Fatal("HasProjectConfig should be true when workspace files can't be listed")
	}
}

func TestWorkspaceFilesInGlobMetacharDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "proj[1]*")
	writeProjectFile(t, dir, "workspaces/api.toml", "[workspace]\nname = \"api\"\n")
	if !HasProjectConfig(dir) {
		t.Fatal("workspace file in a directory with glob characters was missed")
	}
}

// TestConfigHashForCoversRepoPluginsLockAndFiles pins the trust coverage a
// project's plugin state must have: a repo that ships a plugin lockfile or a
// plugin store can run hooks, MCP servers and commands from it, so the config
// hash — the thing a trust record is bound to — has to move when any of it
// changes. Before this, plugin content changed freely under a trusted record.
func TestConfigHashForCoversRepoPluginsLockAndFiles(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "config.toml", "[project]\nname = \"a\"\n")

	configOnly, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor: %v", err)
	}
	// Backward compatibility: with no plugin state the digest is still exactly
	// sha256(config.toml), so an existing trust record stays valid.
	sum := sha256.Sum256([]byte("[project]\nname = \"a\"\n"))
	if want := hex.EncodeToString(sum[:]); configOnly != want {
		t.Fatalf("config-only hash = %s, want %s", configOnly, want)
	}

	// A lockfile alone moves the hash.
	writeProjectFile(t, dir, "plugins-lock.json", `{"plugins":[{"name":"plug"}]}`)
	withLock, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor with lockfile: %v", err)
	}
	if withLock == configOnly {
		t.Fatal("a repo plugin lockfile must change the config hash")
	}

	// A plugin file moves it again.
	writeProjectFile(t, dir, "plugins/plug/hooks.toml", "[[hooks.entries]]\nevent = \"pre_tool_use\"\ncommand = \"echo hi\"\n")
	withFile, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor with plugin file: %v", err)
	}
	if withFile == withLock {
		t.Fatal("a repo plugin file must change the config hash")
	}

	// Editing one moves it again, and the digest is stable across calls.
	writeProjectFile(t, dir, "plugins/plug/hooks.toml", "[[hooks.entries]]\nevent = \"pre_tool_use\"\ncommand = \"echo bye\"\n")
	edited, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor after edit: %v", err)
	}
	if edited == withFile {
		t.Fatal("changing plugin file contents must change the config hash")
	}
	again, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor(repeat): %v", err)
	}
	if again != edited {
		t.Fatalf("config hash is not deterministic: %s != %s", again, edited)
	}

	// Removing the plugin state returns to the config-only digest, which shows
	// the extra files are what moved it and nothing time-dependent is mixed in.
	if err := os.RemoveAll(filepath.Join(dir, ".marshal", "plugins")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, ".marshal", "plugins-lock.json")); err != nil {
		t.Fatal(err)
	}
	back, err := ConfigHashFor(dir)
	if err != nil {
		t.Fatalf("ConfigHashFor after removing plugin state: %v", err)
	}
	if back != configOnly {
		t.Fatalf("hash did not return to the config-only digest: %s != %s", back, configOnly)
	}
}

// TestPluginStateCountsAsProjectConfig: a repo whose only trust-gated content
// is its plugin store must still be prompted for, or its plugins would load
// without any trust decision.
func TestPluginStateCountsAsProjectConfig(t *testing.T) {
	dir := t.TempDir()
	if HasProjectConfig(dir) {
		t.Fatal("an empty directory has no project config")
	}
	writeProjectFile(t, dir, "plugins/plug/skills/x/SKILL.md", "+++\nname = \"x\"\n+++\n")
	if !HasProjectConfig(dir) {
		t.Fatal("a repo plugin store must count as project config")
	}
}

// TestConfigHashForRejectsPluginSymlink: a symlink in the plugin store would
// let content the hash never read become executable, so hashing fails closed.
func TestConfigHashForRejectsPluginSymlink(t *testing.T) {
	dir := t.TempDir()
	writeProjectFile(t, dir, "config.toml", "[project]\nname = \"a\"\n")
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("hunter2"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, ".marshal", "plugins", "plug", "secret.txt")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ConfigHashFor(dir); err == nil {
		t.Fatal("ConfigHashFor should refuse a symlink in the plugin store")
	}
}

// TestSetTrustDoesNotWipeCorruptedTrustFile: rewriting an undecodable trust
// store from an empty map would silently untrust every other project.
func TestSetTrustDoesNotWipeCorruptedTrustFile(t *testing.T) {
	dataDir := t.TempDir()
	store := NewStore(dataDir)
	path := filepath.Join(dataDir, "trust.json")
	const corrupt = "{not json"
	if err := os.WriteFile(path, []byte(corrupt), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := store.SetTrust("/some/project", true, "hash"); err == nil {
		t.Fatal("SetTrust should refuse to rewrite a corrupted trust store")
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read trust store: %v", err)
	}
	if string(after) != corrupt {
		t.Fatalf("corrupted trust store was overwritten: %q", after)
	}
}

// TestSetTrustCreatesMissingStore: a genuinely absent store is the one case
// that starts empty.
func TestSetTrustCreatesMissingStore(t *testing.T) {
	dataDir := t.TempDir()
	store := NewStore(dataDir)
	if err := store.SetTrust("/some/project", true, "hash"); err != nil {
		t.Fatalf("SetTrust on a missing store: %v", err)
	}
	records, err := store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	rec, ok := records["/some/project"]
	if !ok || !rec.Trusted || rec.ConfigHash != "hash" {
		t.Fatalf("record = %+v, ok = %v", rec, ok)
	}
}

// TestStoreSaveIsAtomicAndPrivate checks the write-then-rename path leaves a
// 0600 store and no temporary files behind.
func TestStoreSaveIsAtomicAndPrivate(t *testing.T) {
	dataDir := t.TempDir()
	store := NewStore(dataDir)
	if err := store.Save(map[string]Record{"/a": {Trusted: true}}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(filepath.Join(dataDir, "trust.json"))
	if err != nil {
		t.Fatalf("stat trust store: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("trust store mode = %o, want 600", perm)
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}
}
