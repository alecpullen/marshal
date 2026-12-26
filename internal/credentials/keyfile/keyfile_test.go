package keyfile_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/credentials"
	"marshal/internal/credentials/keyfile"
)

func TestKeyfileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal", "keys.json")
	store := keyfile.New(path)

	if err := store.Set("marshal:provider:codex", []byte("first")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := store.Set("marshal:provider:other", []byte("second")); err != nil {
		t.Fatalf("Set a second key: %v", err)
	}
	got, err := store.Get("marshal:provider:codex")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(got) != "first" {
		t.Fatalf("Get = %q, want %q", got, "first")
	}

	if err := store.Set("marshal:provider:codex", []byte("replaced")); err != nil {
		t.Fatalf("replace: %v", err)
	}
	got, err = store.Get("marshal:provider:codex")
	if err != nil {
		t.Fatalf("Get after replace: %v", err)
	}
	if string(got) != "replaced" {
		t.Fatalf("Get after replace = %q, want %q", got, "replaced")
	}
}

func TestKeyfileIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "marshal")
	path := filepath.Join(dir, "keys.json")
	if err := keyfile.New(path).Set("k", []byte("v")); err != nil {
		t.Fatalf("Set: %v", err)
	}

	fileInfo, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat the key file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("key file mode = %o, want 600", got)
	}
	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat the key directory: %v", err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("key directory mode = %o, want 700", got)
	}
}

func TestKeyfileRefusesAFileOthersCanRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal", "keys.json")
	store := keyfile.New(path)
	if err := store.Set("k", []byte("secret")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("chmod the key file: %v", err)
	}

	_, err := store.Get("k")
	if err == nil {
		t.Fatal("Get on a readable-by-others file returned no error")
	}
	if want := path + " can be read by other users."; err.Error() != want {
		t.Fatalf("Get = %q, want %q", err.Error(), want)
	}
	if err := store.Set("k", []byte("another")); err == nil {
		t.Fatal("Set on a readable-by-others file returned no error")
	}
	if info, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("stat: %v", statErr)
	} else if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("the refused file was repaired to %o, want it left as it was", got)
	}
}

func TestKeyfileRefusesADirectoryOthersCanRead(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "marshal")
	path := filepath.Join(dir, "keys.json")
	store := keyfile.New(path)
	if err := store.Set("k", []byte("secret")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatalf("chmod the key directory: %v", err)
	}

	_, err := store.Get("k")
	if err == nil {
		t.Fatal("Get under a readable-by-others directory returned no error")
	}
	if want := dir + " can be read by other users."; err.Error() != want {
		t.Fatalf("Get = %q, want %q", err.Error(), want)
	}
	if err := store.Set("k", []byte("another")); err == nil {
		t.Fatal("Set under a readable-by-others directory returned no error")
	}
}

func TestKeyfileMissingKeyIsNotFound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "marshal", "keys.json")
	_, err := keyfile.New(path).Get("missing")
	if !errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("Get = %v, want ErrNotFound", err)
	}
}

func TestKeyfileDeleteCreatesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "marshal")
	path := filepath.Join(dir, "keys.json")
	store := keyfile.New(path)
	if err := store.Delete("missing"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Delete created the file: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Delete created the directory: %v", err)
	}

	if err := store.Set("k", []byte("v")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := store.Delete("k"); err != nil {
		t.Fatalf("Delete present key: %v", err)
	}
	if _, err := store.Get("k"); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("Get after Delete = %v, want ErrNotFound", err)
	}
}

func TestKeyfileLeavesNoTemporaryFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "marshal")
	path := filepath.Join(dir, "keys.json")
	if err := keyfile.New(path).Set("k", []byte("v")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".key-") {
			t.Fatalf("temporary file %s was left behind", e.Name())
		}
	}
}
