// Package keyfile is a credentials.Store in one private file, for a machine
// whose user has no keyring Marshal can use.
//
// The store keeps one JSON object of key to value, rewritten whole on each
// write. The file is 0600, in a directory that is 0700. A file or a directory
// other users can read is refused, not repaired: a key that was exposed is
// the user's to move, and Marshal tightening the mode would hide that it was.
//
// Nothing here encrypts. A caller that keeps a secret in this file accepts that
// anything running as the user can read it, as it can the user's config.
package keyfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"marshal/internal/credentials"
)

// New returns a store in the file at path: 0600, in a directory that is 0700.
// Nothing is created until the first Set. A file or directory other users can
// read is refused, not repaired.
func New(path string) credentials.Store {
	return &fileStore{path: path}
}

// fileStore is one JSON object of key to value, rewritten whole on each write.
type fileStore struct {
	path string

	mu sync.Mutex
}

var _ credentials.Store = (*fileStore)(nil)

// Get returns the value stored under key, or an error wrapping
// credentials.ErrNotFound.
func (f *fileStore) Get(key string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	values, err := f.load()
	if err != nil {
		return nil, err
	}
	value, ok := values[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", credentials.ErrNotFound, key)
	}
	return []byte(value), nil
}

// Set stores value under key, replacing any existing value.
func (f *fileStore) Set(key string, value []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	values, err := f.load()
	if err != nil {
		return err
	}
	values[key] = string(value)
	return f.save(values)
}

// Delete removes key. It is idempotent: deleting a key that is not present is
// not an error, and does not create the file.
func (f *fileStore) Delete(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	values, err := f.load()
	if err != nil {
		return err
	}
	if _, ok := values[key]; !ok {
		return nil
	}
	delete(values, key)
	return f.save(values)
}

// load reads the file, and is where its permissions are checked: everything
// that reaches the file's contents goes through it.
func (f *fileStore) load() (map[string]string, error) {
	if err := f.checkDir(); err != nil {
		return nil, err
	}
	values := map[string]string{}
	data, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	if err := f.checkFile(); err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return values, nil
	}
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, fmt.Errorf("%s is not a key file Marshal can read: %v", f.path, err)
	}
	return values, nil
}

// save writes the whole file: a temporary file beside it, then a rename, so a
// crash leaves the old keys in place rather than half a file. The temporary
// file is synced before the rename and the directory after it, so a key that a
// server has already rotated is on disk before its replacement is discarded.
func (f *fileStore) save(values map[string]string) error {
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := f.checkDir(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".key-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), f.path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// checkDir refuses a directory other users can read.
func (f *fileStore) checkDir() error {
	dir := filepath.Dir(f.path)
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s can be read by other users.", dir)
	}
	return nil
}

// checkFile refuses a file other users can read.
func (f *fileStore) checkFile() error {
	info, err := os.Stat(f.path)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%s can be read by other users.", f.path)
	}
	return nil
}
