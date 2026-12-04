package trust

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// statusProject builds a project root with the config and workspace files a
// trust decision covers.
func statusProject(t *testing.T, config, workspace string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".marshal", "workspaces"), 0o700); err != nil {
		t.Fatal(err)
	}
	if config != "" {
		if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if workspace != "" {
		path := filepath.Join(root, ".marshal", "workspaces", "svc.toml")
		if err := os.WriteFile(path, []byte(workspace), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// TestStatusForACloneWithNoConfig reports nothing to trust: no config, no
// workspace template, no revision, and nothing to accept.
func TestStatusForACloneWithNoConfig(t *testing.T) {
	store := NewStore(t.TempDir())
	root := t.TempDir()

	st, err := StatusFor(store, root)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}
	if st.HasConfig || st.Trusted || st.NeedsPrompt {
		t.Fatalf("status = %+v, want nothing to trust", st)
	}
	if st.Fingerprint != "" || st.Reviewed != "" {
		t.Fatalf("fingerprints = %q/%q, want empty", st.Fingerprint, st.Reviewed)
	}
	if len(st.Files) != 0 {
		t.Fatalf("files = %+v, want none", st.Files)
	}
	if _, err := Accept(store, root, "anything"); err == nil {
		t.Fatal("Accept of a project with nothing to trust succeeded")
	}
}

// TestStatusForUsesTheCanonicalRootAndTheConfiguredDataDir: the root is the
// symlink-resolved path the store keys on, and DataDir is the directory the
// caller opened the store in — never an assumed default.
func TestStatusForUsesTheCanonicalRootAndTheConfiguredDataDir(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "marshal-data")
	store := NewStore(dataDir)
	root := statusProject(t, "# project config\n", "")

	st, err := StatusFor(store, root)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}
	if want := Canonicalize(root); st.Root != want {
		t.Fatalf("Root = %q, want the canonical %q", st.Root, want)
	}
	if st.DataDir != dataDir {
		t.Fatalf("DataDir = %q, want the configured %q", st.DataDir, dataDir)
	}
	if !st.HasConfig || st.Trusted || !st.NeedsPrompt {
		t.Fatalf("status = %+v, want config present and untrusted", st)
	}
	if len(st.Files) != 1 || st.Files[0].Kind != "config" || st.Files[0].Path != filepath.Join(".marshal", "config.toml") {
		t.Fatalf("files = %+v, want the project config alone", st.Files)
	}
	if st.Files[0].SHA256 == "" {
		t.Fatal("the config file has no digest")
	}
}

// TestAcceptBindsAndRechecksTheRevision covers config drift: a decision made
// against one revision records nothing once the content moved, and the new
// revision is accepted only when it is the one reviewed.
func TestAcceptBindsAndRechecksTheRevision(t *testing.T) {
	store := NewStore(t.TempDir())
	root := statusProject(t, "a = 1\n", "")

	first, err := StatusFor(store, root)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}

	// The config changes after the review.
	writeConfig(t, root, "a = 2\n")

	after, err := Accept(store, root, first.Fingerprint)
	if !errors.Is(err, ErrReviewChanged) {
		t.Fatalf("Accept with the stale revision = %v, want ErrReviewChanged", err)
	}
	if after.Trusted || after.Fingerprint == first.Fingerprint {
		t.Fatalf("status after the refused accept = %+v, want a new untrusted revision", after)
	}
	// Nothing was recorded against the old revision.
	stored, err := StatusFor(store, root)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}
	if stored.Trusted || stored.Reviewed != "" {
		t.Fatalf("store = %+v, want no record after the refusal", stored)
	}

	// The revision that is on disk now is accepted.
	accepted, err := Accept(store, root, after.Fingerprint)
	if err != nil {
		t.Fatalf("Accept of the reviewed revision: %v", err)
	}
	if !accepted.Trusted || accepted.Reviewed != after.Fingerprint {
		t.Fatalf("status = %+v, want trusted at the reviewed revision", accepted)
	}
}

// TestAcceptCoversWorkspaceFileOnlyChanges: a workspace template is part of
// what trust covers, so changing only it is drift too.
func TestAcceptCoversWorkspaceFileOnlyChanges(t *testing.T) {
	store := NewStore(t.TempDir())
	root := statusProject(t, "a = 1\n", "[workspace]\nname = \"svc\"\n")

	st, err := StatusFor(store, root)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}
	if len(st.Files) != 2 || st.Files[1].Kind != "workspace" {
		t.Fatalf("files = %+v, want the config and the template", st.Files)
	}
	if _, err := Accept(store, root, st.Fingerprint); err != nil {
		t.Fatalf("Accept: %v", err)
	}

	// Only the workspace template changes.
	if err := os.WriteFile(filepath.Join(root, ".marshal", "workspaces", "svc.toml"),
		[]byte("[workspace]\nname = \"svc\"\ntoolchains = [\"go\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	moved, err := StatusFor(store, root)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}
	if moved.Trusted || !moved.NeedsPrompt {
		t.Fatalf("status = %+v, want a template-only change to force a re-review", moved)
	}
	if moved.Fingerprint == st.Fingerprint {
		t.Fatal("the fingerprint did not change with the template")
	}
	if _, err := Accept(store, root, st.Fingerprint); !errors.Is(err, ErrReviewChanged) {
		t.Fatalf("Accept with the old revision = %v, want ErrReviewChanged", err)
	}
}

// TestAcceptUnderConcurrentDecisions: two decisions racing over one review end
// with one record, never a half-written store, and a read taken at any point
// agrees with it.
func TestAcceptUnderConcurrentDecisions(t *testing.T) {
	store := NewStore(t.TempDir())
	root := statusProject(t, "a = 1\n", "")

	st, err := StatusFor(store, root)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = Accept(store, root, st.Fingerprint)
		}(i)
	}
	// A reader runs beside them: it must never see a corrupt store.
	var readErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 4 {
			if _, err := StatusFor(store, root); err != nil {
				readErr = err
				return
			}
		}
	}()
	wg.Wait()

	if readErr != nil {
		t.Fatalf("StatusFor beside concurrent accepts: %v", readErr)
	}
	for i, err := range errs {
		if err != nil && !errors.Is(err, ErrReviewChanged) {
			t.Fatalf("Accept %d: %v", i, err)
		}
	}
	final, err := StatusFor(store, root)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}
	if !final.Trusted || final.Reviewed != st.Fingerprint {
		t.Fatalf("status = %+v, want trusted at the reviewed revision", final)
	}
}

// TestStatusForReportsAnUnreadableConfigAsUnavailable: a config the process
// may not read is an error, never "nothing to trust" and never "untrusted".
// Only "no config" is a decision.
func TestStatusForReportsAnUnreadableConfigAsUnavailable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a 0000 file, so the denial cannot be produced")
	}
	store := NewStore(t.TempDir())
	root := statusProject(t, "a = 1\n", "")
	path := filepath.Join(root, ".marshal", "config.toml")
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	if _, err := StatusFor(store, root); err == nil {
		t.Fatal("StatusFor of an unreadable config succeeded, want an error")
	}
	if _, err := Accept(store, root, "reviewed"); err == nil {
		t.Fatal("Accept of an unreadable config succeeded, want an error")
	}
}

// TestAcceptRefusesTheRevisionOfAnotherProject: a fingerprint is a digest of
// one project's content, and recording it against a different project would
// trust content nobody reviewed.
func TestAcceptRefusesTheRevisionOfAnotherProject(t *testing.T) {
	store := NewStore(t.TempDir())
	reviewed := statusProject(t, "a = 1\n", "")
	other := statusProject(t, "b = 2\n", "")

	st, err := StatusFor(store, reviewed)
	if err != nil {
		t.Fatalf("StatusFor: %v", err)
	}
	if _, err := Accept(store, other, st.Fingerprint); !errors.Is(err, ErrReviewChanged) {
		t.Fatalf("Accept of another project's revision = %v, want ErrReviewChanged", err)
	}
	if _, err := os.Stat(filepath.Join(store.DataDir(), "trust.json")); !os.IsNotExist(err) {
		t.Fatalf("a refused accept wrote the store: %v", err)
	}
}

// writeConfig replaces a project's config file.
func writeConfig(t *testing.T, root, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
