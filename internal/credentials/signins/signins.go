// Package signins decides where a subscription's sign-in is kept: the OS
// keyring, or a private file on a machine where the keyring cannot keep it.
//
// It is the one store a subscription's OAuth engine uses. A read takes the
// file first, so every Marshal process agrees on which copy is current; a
// write keeps a sign-in where it already is. A keyring that cannot open, save
// or read back its value, or that hangs past its wait, counts as unable, and
// the file takes over where it is allowed.
package signins

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"marshal/internal/credentials"
	"marshal/internal/credentials/keyfile"
)

// Place is where a sign-in is kept.
type Place string

const (
	Nowhere  Place = ""         // nothing is stored under the key
	Keychain Place = "keychain" // the OS keyring
	File     Place = "file"     // a private file in the data directory
)

// The values Options.Mode accepts. The config package writes the same
// strings under [credentials] sign_ins.
const (
	modeAuto     = "auto"
	modeKeychain = "keychain"
	modeFile     = "file"
)

// defaultWait bounds one keyring call when Options.Wait is zero.
const defaultWait = 5 * time.Second

// hungFor is how long a Store that waited out a keyring call leaves it alone,
// so one stuck prompt costs one wait rather than one per read.
const hungFor = time.Minute

// Options configures a Store.
type Options struct {
	// Mode is config.SignInsAuto, SignInsKeychain or SignInsFile. "" is auto.
	Mode string
	// Dir holds the files: <data dir>/sign-ins. One file for each key, so two
	// sign-ins never rewrite each other's.
	Dir string
	// Keyring opens the OS keyring. It is called again after a failure.
	Keyring func() (credentials.Store, error)
	// Wait bounds one keyring call; zero is five seconds.
	Wait time.Duration
	// FileFallback says whether auto may use the file: true on Linux only.
	FileFallback bool
}

// Store is a credentials.Store over both places. It is safe for concurrent use.
type Store struct {
	mode         string
	dir          string
	keyringOpen  func() (credentials.Store, error)
	wait         time.Duration
	fileFallback bool

	// mu guards the keyring's state and serializes keyring calls, including
	// their wait, so a hung keyring holds at most one caller for the wait.
	mu        sync.Mutex
	keyring   credentials.Store
	downUntil time.Time

	// fmu serializes this Store's read-modify-write of a key's file.
	fmu sync.Mutex
}

var _ credentials.Store = (*Store)(nil)

// Open returns the store. It touches neither place.
func Open(o Options) *Store {
	mode := modeAuto
	switch o.Mode {
	case modeKeychain:
		mode = modeKeychain
	case modeFile:
		mode = modeFile
	case modeAuto, "":
		mode = modeAuto
	default:
		// The config refuses unknown values; anything else reads as auto.
		mode = modeAuto
	}
	wait := o.Wait
	if wait <= 0 {
		wait = defaultWait
	}
	return &Store{
		mode:         mode,
		dir:          o.Dir,
		keyringOpen:  o.Keyring,
		wait:         wait,
		fileFallback: o.FileFallback,
	}
}

// fileAllowed reports whether this store may read and write the file: always
// in file mode, and in auto only where the platform allows the fallback.
func (s *Store) fileAllowed() bool {
	switch s.mode {
	case modeFile:
		return true
	case modeKeychain:
		return false
	default:
		return s.fileFallback
	}
}

// keyringAllowed reports whether this store may open the keyring. In file mode
// it does not.
func (s *Store) keyringAllowed() bool {
	return s.mode != modeFile
}

// filePath is the private file for one key: the first 32 hex digits of its
// sha256, so no key material is in the name and two keys cannot collide.
func (s *Store) filePath(key string) string {
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:])[:32] + ".json"
	return filepath.Join(s.dir, name)
}

func (s *Store) fileStore(key string) credentials.Store {
	return keyfile.New(s.filePath(key))
}

// withKeyring runs fn against the keyring, opening it first when needed.
// Every call, the opening included, runs in a goroutine and is given up after
// the configured wait as credentials.ErrKeyringUnavailable. After a timeout
// the keyring is left alone for hungFor. A keyring that fails to open is tried
// again on the next call.
func (s *Store) withKeyring(fn func(credentials.Store) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if time.Now().Before(s.downUntil) {
		return credentials.ErrKeyringUnavailable
	}
	store := s.keyring
	if store == nil {
		if s.keyringOpen == nil {
			return credentials.ErrKeyringUnavailable
		}
		type opened struct {
			store credentials.Store
			err   error
		}
		ch := make(chan opened, 1)
		go func() {
			st, err := s.keyringOpen()
			ch <- opened{store: st, err: err}
		}()
		select {
		case r := <-ch:
			if r.err != nil || r.store == nil {
				return keyringUnavailable(r.err)
			}
			store = r.store
			s.keyring = store
		case <-time.After(s.wait):
			s.downUntil = time.Now().Add(hungFor)
			return credentials.ErrKeyringUnavailable
		}
	}
	done := make(chan error, 1)
	go func() { done <- fn(store) }()
	select {
	case err := <-done:
		return err
	case <-time.After(s.wait):
		s.keyring = nil
		s.downUntil = time.Now().Add(hungFor)
		return credentials.ErrKeyringUnavailable
	}
}

// keyringUnavailable normalizes a keyring failure so callers can detect it
// with errors.Is, keeping the original text.
func keyringUnavailable(err error) error {
	if err == nil {
		return credentials.ErrKeyringUnavailable
	}
	if errors.Is(err, credentials.ErrKeyringUnavailable) {
		return err
	}
	return fmt.Errorf("%w: %v", credentials.ErrKeyringUnavailable, err)
}

// Get returns the file's value when there is one, else the keyring's. With
// neither it is credentials.ErrNotFound. A keyring that cannot be opened also
// counts as not found where the file is allowed, and is
// credentials.ErrKeyringUnavailable where it is not.
func (s *Store) Get(key string) ([]byte, error) {
	if s.fileAllowed() {
		s.fmu.Lock()
		value, err := s.fileStore(key).Get(key)
		s.fmu.Unlock()
		if err == nil {
			return value, nil
		}
		if !errors.Is(err, credentials.ErrNotFound) {
			return nil, fmt.Errorf("sign-in %s (private file): %w", key, err)
		}
	}
	if s.keyringAllowed() {
		var value []byte
		err := s.withKeyring(func(st credentials.Store) error {
			v, getErr := st.Get(key)
			if getErr != nil {
				return getErr
			}
			value = append([]byte(nil), v...)
			return nil
		})
		if err == nil {
			return value, nil
		}
		if errors.Is(err, credentials.ErrNotFound) {
			return nil, fmt.Errorf("%w: %s", credentials.ErrNotFound, key)
		}
		if errors.Is(err, credentials.ErrKeyringUnavailable) && s.fileAllowed() {
			return nil, fmt.Errorf("%w: %s", credentials.ErrNotFound, key)
		}
		return nil, fmt.Errorf("sign-in %s (keyring): %w", key, err)
	}
	return nil, fmt.Errorf("%w: %s", credentials.ErrNotFound, key)
}

// Set keeps value where the key already is in the file; else in the keyring
// when that saves it and reads it back; else in the file, where allowed.
func (s *Store) Set(key string, value []byte) error {
	if s.fileAllowed() {
		s.fmu.Lock()
		_, err := s.fileStore(key).Get(key)
		s.fmu.Unlock()
		switch {
		case err == nil:
			// A sign-in stays where it is: a renewal of one kept in the file
			// never moves it back to the keyring.
			return s.fileSet(key, value)
		case errors.Is(err, credentials.ErrNotFound):
			// Not in the file yet; try the keyring first, unless the file is
			// the only place this mode allows.
			if !s.keyringAllowed() {
				return s.fileSet(key, value)
			}
		default:
			return fmt.Errorf("sign-in %s (private file): %w", key, err)
		}
	}
	if s.keyringAllowed() {
		err := s.withKeyring(func(st credentials.Store) error {
			if setErr := st.Set(key, value); setErr != nil {
				return setErr
			}
			got, getErr := st.Get(key)
			if getErr != nil {
				return keyringUnavailable(getErr)
			}
			if string(got) != string(value) {
				return fmt.Errorf("%w: keyring did not read back the value it saved", credentials.ErrKeyringUnavailable)
			}
			return nil
		})
		if err == nil {
			return nil
		}
		if !s.fileAllowed() {
			return fmt.Errorf("sign-in %s (keyring): %w", key, keyringUnavailable(err))
		}
		// Fall back to the file. Write it first, then remove the keyring's
		// copy ignoring failure: the file already wins every read, and the
		// other order could lose both.
		if writeErr := s.fileSet(key, value); writeErr != nil {
			return writeErr
		}
		_ = s.withKeyring(func(st credentials.Store) error { return st.Delete(key) })
		return nil
	}
	// Keyring is not allowed and the file is not either: nothing would take it.
	return fmt.Errorf("%w: sign-in %s: no place takes it", credentials.ErrKeyringUnavailable, key)
}

// fileSet writes value into the key's private file.
func (s *Store) fileSet(key string, value []byte) error {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	if err := s.fileStore(key).Set(key, value); err != nil {
		return fmt.Errorf("sign-in %s (private file): %w", key, err)
	}
	return nil
}

// Delete removes the key from both places. It is idempotent.
func (s *Store) Delete(key string) error {
	if s.fileAllowed() {
		s.fmu.Lock()
		err := s.fileStore(key).Delete(key)
		s.fmu.Unlock()
		if err != nil {
			return fmt.Errorf("sign-in %s (private file): %w", key, err)
		}
	}
	if s.keyringAllowed() {
		err := s.withKeyring(func(st credentials.Store) error { return st.Delete(key) })
		if err != nil && !errors.Is(err, credentials.ErrNotFound) {
			if s.fileAllowed() && errors.Is(err, credentials.ErrKeyringUnavailable) {
				return nil
			}
			return fmt.Errorf("sign-in %s (keyring): %w", key, err)
		}
	}
	return nil
}

// Where says which place answers for key now. An unreadable place is an error.
func (s *Store) Where(key string) (Place, error) {
	if s.fileAllowed() {
		s.fmu.Lock()
		_, err := s.fileStore(key).Get(key)
		s.fmu.Unlock()
		switch {
		case err == nil:
			return File, nil
		case errors.Is(err, credentials.ErrNotFound):
			// Look in the keyring.
		default:
			return Nowhere, fmt.Errorf("sign-in %s (private file): %w", key, err)
		}
	}
	if s.keyringAllowed() {
		err := s.withKeyring(func(st credentials.Store) error {
			_, getErr := st.Get(key)
			return getErr
		})
		switch {
		case err == nil:
			return Keychain, nil
		case errors.Is(err, credentials.ErrNotFound):
			return Nowhere, nil
		case errors.Is(err, credentials.ErrKeyringUnavailable) && s.fileAllowed():
			return Nowhere, nil
		default:
			return Nowhere, fmt.Errorf("sign-in %s (keyring): %w", key, err)
		}
	}
	return Nowhere, nil
}

// Takes says where a new sign-in would go, without saving one: File when the
// file is chosen, Keychain when only the keyring is allowed and it opens, and
// Nowhere, with why, when nothing would take it. In auto it is File when the
// keyring does not open, and otherwise Keychain, which Set still has to prove.
func (s *Store) Takes() (Place, error) {
	if s.mode == modeFile {
		return File, nil
	}
	err := s.withKeyring(func(credentials.Store) error { return nil })
	if err == nil {
		return Keychain, nil
	}
	if s.mode == modeAuto && s.fileFallback {
		if errors.Is(err, credentials.ErrKeyringUnavailable) {
			return File, nil
		}
		return Nowhere, fmt.Errorf("no place takes a sign-in: %w", err)
	}
	return Nowhere, fmt.Errorf("no place takes a sign-in: %w", err)
}
