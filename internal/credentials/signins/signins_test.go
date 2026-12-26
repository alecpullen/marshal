package signins_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/credentials"
	"marshal/internal/credentials/signins"
)

const testKey = "marshal:provider:codex"

func newDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "sign-ins")
}

func workingKeyring() (*credentials.MemStore, func() (credentials.Store, error)) {
	mem := credentials.NewMemStore()
	return mem, func() (credentials.Store, error) { return mem, nil }
}

// forgetful is a keyring that accepts a write and returns nothing for it.
type forgetful struct{}

func (forgetful) Get(key string) ([]byte, error) {
	return nil, fmt.Errorf("%w: %s", credentials.ErrNotFound, key)
}
func (forgetful) Set(string, []byte) error { return nil }
func (forgetful) Delete(string) error      { return nil }

// blocking is a keyring whose calls hang until release is closed.
type blocking struct{ release chan struct{} }

func (b *blocking) Get(string) ([]byte, error) { <-b.release; return nil, credentials.ErrNotFound }
func (b *blocking) Set(string, []byte) error   { <-b.release; return nil }
func (b *blocking) Delete(string) error        { <-b.release; return nil }

func TestAWorkingKeyringKeepsTheSignIn(t *testing.T) {
	dir := newDir(t)
	mem, open := workingKeyring()
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir, Keyring: open, Wait: time.Second, FileFallback: true,
	})

	if err := store.Set(testKey, []byte("token")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := store.Get(testKey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(got) != "token" {
		t.Fatalf("Get = %q, want token", got)
	}
	if _, err := mem.Get(testKey); err != nil {
		t.Fatalf("the token is not in the keyring: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a private file directory was created for a working keyring: %v", err)
	}
	place, err := store.Where(testKey)
	if err != nil || place != signins.Keychain {
		t.Fatalf("Where = %q, %v, want keychain", place, err)
	}
}

func TestAKeyringThatDoesNotOpenUsesTheFile(t *testing.T) {
	dir := newDir(t)
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir,
		Keyring:      func() (credentials.Store, error) { return nil, credentials.ErrKeyringUnavailable },
		Wait:         time.Second,
		FileFallback: true,
	})
	if err := store.Set(testKey, []byte("token")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := store.Get(testKey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(got) != "token" {
		t.Fatalf("Get = %q, want token", got)
	}
	place, err := store.Where(testKey)
	if err != nil || place != signins.File {
		t.Fatalf("Where = %q, %v, want file", place, err)
	}
}

func TestAKeyringThatForgetsUsesTheFile(t *testing.T) {
	dir := newDir(t)
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir,
		Keyring:      func() (credentials.Store, error) { return forgetful{}, nil },
		Wait:         time.Second,
		FileFallback: true,
	})
	if err := store.Set(testKey, []byte("token")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := store.Get(testKey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(got) != "token" {
		t.Fatalf("Get = %q, want token", got)
	}
	place, err := store.Where(testKey)
	if err != nil || place != signins.File {
		t.Fatalf("Where = %q, %v, want file", place, err)
	}
}

func TestAKeyringThatHangsUsesTheFileWithinTheWait(t *testing.T) {
	dir := newDir(t)
	release := make(chan struct{})
	defer close(release)
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir,
		Keyring:      func() (credentials.Store, error) { return &blocking{release: release}, nil },
		Wait:         50 * time.Millisecond,
		FileFallback: true,
	})

	start := time.Now()
	if err := store.Set(testKey, []byte("token")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("Set took %v, want it bounded by the wait", elapsed)
	}
	got, err := store.Get(testKey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(got) != "token" {
		t.Fatalf("Get = %q, want token", got)
	}
	place, err := store.Where(testKey)
	if err != nil || place != signins.File {
		t.Fatalf("Where = %q, %v, want file", place, err)
	}
}

func TestAHungKeyringIsNotAskedAgainAtOnce(t *testing.T) {
	dir := newDir(t)
	release := make(chan struct{})
	defer close(release)
	var opens int32
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir,
		Keyring: func() (credentials.Store, error) {
			atomic.AddInt32(&opens, 1)
			<-release
			return credentials.NewMemStore(), nil
		},
		Wait:         50 * time.Millisecond,
		FileFallback: true,
	})

	_, err := store.Get(testKey)
	if !errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("Get = %v, want ErrNotFound where the file is allowed", err)
	}
	if n := atomic.LoadInt32(&opens); n != 1 {
		t.Fatalf("the keyring was opened %d times, want 1", n)
	}
	start := time.Now()
	if err := store.Set(testKey, []byte("token")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Set after a hang took %v, want it not to wait again", elapsed)
	}
	if n := atomic.LoadInt32(&opens); n != 1 {
		t.Fatalf("the keyring was opened %d times within the cooldown, want 1", n)
	}
	place, err := store.Takes()
	if err != nil || place != signins.File {
		t.Fatalf("Takes = %q, %v, want file", place, err)
	}
	if n := atomic.LoadInt32(&opens); n != 1 {
		t.Fatalf("Takes opened the hung keyring again (%d calls)", n)
	}
}

func TestARenewalStaysInTheFile(t *testing.T) {
	dir := newDir(t)
	mem, _ := workingKeyring()
	calls := 0
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir,
		Keyring: func() (credentials.Store, error) {
			calls++
			if calls == 1 {
				return nil, credentials.ErrKeyringUnavailable
			}
			return mem, nil
		},
		Wait:         time.Second,
		FileFallback: true,
	})
	if err := store.Set(testKey, []byte("first")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	// ...and starts to work before the renewal, which must stay in the file.
	if err := store.Set(testKey, []byte("renewed")); err != nil {
		t.Fatalf("Set renewal: %v", err)
	}
	if _, err := mem.Get(testKey); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("the renewal moved the sign-in into the keyring: %v", err)
	}
	place, err := store.Where(testKey)
	if err != nil || place != signins.File {
		t.Fatalf("Where = %q, %v, want file", place, err)
	}
	got, err := store.Get(testKey)
	if err != nil || string(got) != "renewed" {
		t.Fatalf("Get = %q, %v, want renewed", got, err)
	}
}

func TestTheFileWinsOverAnOlderKeyringCopy(t *testing.T) {
	dir := newDir(t)
	mem, open := workingKeyring()
	if err := mem.Set(testKey, []byte("old-keyring")); err != nil {
		t.Fatal(err)
	}
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir, Keyring: open, Wait: time.Second, FileFallback: true,
	})
	// Write the file through another store in file mode.
	fileStore := signins.Open(signins.Options{Mode: "file", Dir: dir, Wait: time.Second})
	if err := fileStore.Set(testKey, []byte("new-file")); err != nil {
		t.Fatal(err)
	}

	got, err := store.Get(testKey)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if string(got) != "new-file" {
		t.Fatalf("Get = %q, want the file's value", got)
	}
	place, err := store.Where(testKey)
	if err != nil || place != signins.File {
		t.Fatalf("Where = %q, %v, want file", place, err)
	}
}

func TestNoFallbackWithoutFileFallback(t *testing.T) {
	dir := newDir(t)
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir,
		Keyring:      func() (credentials.Store, error) { return nil, credentials.ErrKeyringUnavailable },
		Wait:         time.Second,
		FileFallback: false,
	})
	err := store.Set(testKey, []byte("token"))
	if !errors.Is(err, credentials.ErrKeyringUnavailable) {
		t.Fatalf("Set = %v, want ErrKeyringUnavailable", err)
	}
	_, err = store.Get(testKey)
	if !errors.Is(err, credentials.ErrKeyringUnavailable) {
		t.Fatalf("Get = %v, want ErrKeyringUnavailable", err)
	}
	if _, err := os.Stat(filepath.Dir(dir)); !errors.Is(err, os.ErrNotExist) {
		// os.Stat on the file's parent may not exist; check the sign-ins dir.
		if _, statErr := os.Stat(dir); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("something was written to disk: %v", statErr)
		}
	}
	place, err := store.Takes()
	if place != signins.Nowhere || err == nil {
		t.Fatalf("Takes = %q, %v, want nowhere with an error", place, err)
	}
}

func TestKeychainModeNeverTouchesTheFile(t *testing.T) {
	dir := newDir(t)
	mem, open := workingKeyring()
	store := signins.Open(signins.Options{
		Mode: "keychain", Dir: dir, Keyring: open, Wait: time.Second, FileFallback: true,
	})
	if err := store.Set(testKey, []byte("token")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := store.Get(testKey)
	if err != nil || string(got) != "token" {
		t.Fatalf("Get = %q, %v, want token from the keyring", got, err)
	}
	if _, err := mem.Get(testKey); err != nil {
		t.Fatalf("the token is not in the keyring: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("keychain mode touched the file directory: %v", err)
	}

	// A keyring that cannot keep it is an error, not a file write.
	failing := signins.Open(signins.Options{
		Mode: "keychain", Dir: dir,
		Keyring:      func() (credentials.Store, error) { return nil, credentials.ErrKeyringUnavailable },
		Wait:         time.Second,
		FileFallback: true,
	})
	if err := failing.Set(testKey, []byte("token")); !errors.Is(err, credentials.ErrKeyringUnavailable) {
		t.Fatalf("Set = %v, want ErrKeyringUnavailable", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("keychain mode created a file: %v", err)
	}
}

func TestFileModeNeverOpensTheKeyring(t *testing.T) {
	dir := newDir(t)
	var opens int32
	store := signins.Open(signins.Options{
		Mode: "file", Dir: dir,
		Keyring: func() (credentials.Store, error) {
			atomic.AddInt32(&opens, 1)
			return nil, errors.New("must not be called")
		},
		Wait:         time.Second,
		FileFallback: true,
	})
	if err := store.Set(testKey, []byte("token")); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, err := store.Get(testKey)
	if err != nil || string(got) != "token" {
		t.Fatalf("Get = %q, %v", got, err)
	}
	place, err := store.Where(testKey)
	if err != nil || place != signins.File {
		t.Fatalf("Where = %q, %v, want file", place, err)
	}
	if err := store.Delete(testKey); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if place, err := store.Takes(); err != nil || place != signins.File {
		t.Fatalf("Takes = %q, %v, want file", place, err)
	}
	if n := atomic.LoadInt32(&opens); n != 0 {
		t.Fatalf("file mode opened the keyring %d times", n)
	}
}

func TestDeleteClearsBoth(t *testing.T) {
	dir := newDir(t)
	mem, open := workingKeyring()
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir, Keyring: open, Wait: time.Second, FileFallback: true,
	})
	// Put a copy in both places.
	if err := mem.Set(testKey, []byte("keyring")); err != nil {
		t.Fatal(err)
	}
	fileStore := signins.Open(signins.Options{Mode: "file", Dir: dir, Wait: time.Second})
	if err := fileStore.Set(testKey, []byte("file")); err != nil {
		t.Fatal(err)
	}

	if err := store.Delete(testKey); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := mem.Get(testKey); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("the keyring copy survived Delete: %v", err)
	}
	if _, err := store.Get(testKey); !errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("the file copy survived Delete: %v", err)
	}
	if err := store.Delete(testKey); err != nil {
		t.Fatalf("a second Delete = %v, want idempotent", err)
	}
}

func TestWhereNamesThePlace(t *testing.T) {
	dir := newDir(t)
	mem, open := workingKeyring()
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir, Keyring: open, Wait: time.Second, FileFallback: true,
	})

	place, err := store.Where(testKey)
	if err != nil || place != signins.Nowhere {
		t.Fatalf("Where on an empty store = %q, %v, want nowhere", place, err)
	}
	fileStore := signins.Open(signins.Options{Mode: "file", Dir: dir, Wait: time.Second})
	if err := fileStore.Set(testKey, []byte("on-disk")); err != nil {
		t.Fatal(err)
	}
	place, err = store.Where(testKey)
	if err != nil || place != signins.File {
		t.Fatalf("Where with a file = %q, %v, want file", place, err)
	}

	key := "marshal:provider:other"
	if err := mem.Set(key, []byte("in-keyring")); err != nil {
		t.Fatal(err)
	}
	place, err = store.Where(key)
	if err != nil || place != signins.Keychain {
		t.Fatalf("Where with a keyring copy = %q, %v, want keychain", place, err)
	}
}

func TestTakesSaysWhereANewOneGoes(t *testing.T) {
	dir := newDir(t)
	_, working := workingKeyring()
	failing := func() (credentials.Store, error) { return nil, credentials.ErrKeyringUnavailable }

	cases := []struct {
		name string
		opts signins.Options
		want signins.Place
		fail bool
	}{
		{"file mode", signins.Options{Mode: "file", Dir: dir, Wait: time.Second, Keyring: working, FileFallback: true}, signins.File, false},
		{"keychain works", signins.Options{Mode: "keychain", Dir: dir, Wait: time.Second, Keyring: working, FileFallback: true}, signins.Keychain, false},
		{"keychain fails", signins.Options{Mode: "keychain", Dir: dir, Wait: time.Second, Keyring: failing, FileFallback: true}, signins.Nowhere, true},
		{"auto fallback keyring works", signins.Options{Mode: "auto", Dir: dir, Wait: time.Second, Keyring: working, FileFallback: true}, signins.Keychain, false},
		{"auto fallback keyring fails", signins.Options{Mode: "auto", Dir: dir, Wait: time.Second, Keyring: failing, FileFallback: true}, signins.File, false},
		{"auto no fallback keyring works", signins.Options{Mode: "auto", Dir: dir, Wait: time.Second, Keyring: working, FileFallback: false}, signins.Keychain, false},
		{"auto no fallback keyring fails", signins.Options{Mode: "auto", Dir: dir, Wait: time.Second, Keyring: failing, FileFallback: false}, signins.Nowhere, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			place, err := signins.Open(tc.opts).Takes()
			if place != tc.want {
				t.Fatalf("Takes = %q, want %q (err %v)", place, tc.want, err)
			}
			if tc.fail != (err != nil) {
				t.Fatalf("Takes error = %v, want failure=%v", err, tc.fail)
			}
		})
	}
}

func TestAnUnreadableFileIsAnErrorNotMissing(t *testing.T) {
	dir := newDir(t)
	fileStore := signins.Open(signins.Options{Mode: "file", Dir: dir, Wait: time.Second})
	if err := fileStore.Set(testKey, []byte("token")); err != nil {
		t.Fatal(err)
	}
	mem, open := workingKeyring()
	store := signins.Open(signins.Options{
		Mode: "auto", Dir: dir, Keyring: open, Wait: time.Second, FileFallback: true,
	})
	// Find the key's file and make it readable by others.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("want one file in %s, found %d", dir, len(entries))
	}
	path := filepath.Join(dir, entries[0].Name())
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	// A keyring copy must not hide the file's refusal either.
	if err := mem.Set(testKey, []byte("keyring-copy")); err != nil {
		t.Fatal(err)
	}

	_, err = store.Get(testKey)
	if err == nil {
		t.Fatal("Get on an unreadable file returned no error")
	}
	if errors.Is(err, credentials.ErrNotFound) {
		t.Fatalf("an unreadable file looked like a missing key: %v", err)
	}
	if _, err := store.Where(testKey); err == nil {
		t.Fatal("Where on an unreadable file returned no error")
	}
}
