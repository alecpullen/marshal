package trust

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
)

// hooksFileVersion is the schema version of hooks.json. A file written by a
// newer Marshal carries a higher version and is refused rather than rewritten.
const hooksFileVersion = 1

// hooksFileName is the host-owned file holding permanent hook decisions,
// reviews and personal overrides. It lives beside trust.json in the data
// directory.
const hooksFileName = "hooks.json"

var (
	// ErrHookKeyRoot reports a HookKey whose root is not the canonical
	// project root the operation was given.
	ErrHookKeyRoot = errors.New("trust: hook key root does not match the canonical project root")
	// ErrHookKeyEmpty reports a HookKey missing its source or id.
	ErrHookKeyEmpty = errors.New("trust: hook key requires a source and an id")
	// ErrHookSessionClosed reports a decision attempted after a HookSession
	// closed. Closing a session ends every session-only grant it held.
	ErrHookSessionClosed = errors.New("trust: hook session is closed")
)

// HookKey identifies one hook decision within the executing user and project
// context. Root is the canonical project root.
type HookKey struct {
	Root   string `json:"root"`
	Source string `json:"source"`
	ID     string `json:"id"`
}

// HookReview is the reviewable definition a decision was made about. It
// records the versioned execution fingerprint, the definition as shown, the
// resolved direct script path and its content digest. It never carries
// script bytes.
type HookReview struct {
	Fingerprint string `json:"fingerprint,omitempty"`
	Definition  string `json:"definition,omitempty"`
	Script      string `json:"script,omitempty"`
	Digest      string `json:"digest,omitempty"`
	Approved    bool   `json:"approved"`
}

// HookRecord is one host-side hook decision: a review and/or a personal
// override of enablement. A nil field clears that part of the record.
type HookRecord struct {
	Key     HookKey     `json:"key"`
	Review  *HookReview `json:"review,omitempty"`
	Enabled *bool       `json:"enabled,omitempty"`
}

type hooksFile struct {
	Version int          `json:"version"`
	Records []HookRecord `json:"records"`
}

func hooksPath(dataDir string) string {
	return filepath.Join(dataDir, hooksFileName)
}

func (s *Store) hooksPath() string {
	return hooksPath(s.DataDir())
}

func validHookKey(k HookKey) error {
	if k.Source == "" || k.ID == "" {
		return ErrHookKeyEmpty
	}
	return nil
}

// loadHooksFile reads the hooks decision file. A missing file is an empty
// store. A malformed file or one written by a newer version is an error, so
// callers never overwrite data they do not understand.
func loadHooksFile(path string) (hooksFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return hooksFile{Version: hooksFileVersion}, nil
		}
		return hooksFile{}, fmt.Errorf("read hooks decisions: %w", err)
	}
	var file hooksFile
	if err := json.Unmarshal(data, &file); err != nil {
		return hooksFile{}, fmt.Errorf("parse hooks decisions: %w", err)
	}
	if file.Version == 0 {
		return hooksFile{}, errors.New("parse hooks decisions: missing version")
	}
	if file.Version > hooksFileVersion {
		return hooksFile{}, fmt.Errorf("hooks decisions version %d is newer than supported version %d", file.Version, hooksFileVersion)
	}
	if file.Version != hooksFileVersion {
		return hooksFile{}, fmt.Errorf("unsupported hooks decisions version %d", file.Version)
	}
	if file.Records == nil {
		file.Records = []HookRecord{}
	}
	return file, nil
}

func saveHooksFile(path string, file hooksFile) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	file.Version = hooksFileVersion
	sort.Slice(file.Records, func(i, j int) bool {
		a, b := file.Records[i].Key, file.Records[j].Key
		if a.Root != b.Root {
			return a.Root < b.Root
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.ID < b.ID
	})
	if file.Records == nil {
		file.Records = []HookRecord{}
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, hooksFileName+".tmp-*")
	if err != nil {
		return fmt.Errorf("create hooks decisions temp file: %w", err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("secure hooks decisions temp file: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("write hooks decisions: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("sync hooks decisions: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close hooks decisions: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace hooks decisions: %w", err)
	}
	committed = true
	return nil
}

// Hooks returns the permanent hook decisions recorded for root. The root is
// canonicalized the same way project trust is, so a symlinked checkout reads
// and writes one identity. Records for other roots are not returned.
func (s *Store) Hooks(root string) ([]HookRecord, error) {
	canonical := Canonicalize(root)
	path := s.hooksPath()
	unlock, err := lockFile(path + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	file, err := loadHooksFile(path)
	if err != nil {
		return nil, err
	}
	var out []HookRecord
	for _, rec := range file.Records {
		if rec.Key.Root != canonical {
			continue
		}
		out = append(out, copyHookRecord(rec))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Key.Source != out[j].Key.Source {
			return out[i].Key.Source < out[j].Key.Source
		}
		return out[i].Key.ID < out[j].Key.ID
	})
	return out, nil
}

// SaveHooks replaces the supplied complete records for root in one locked
// read-modify-write. Unsupplied records are untouched. A record with both
// Review and Enabled nil removes the stored entry (clearing it).
func (s *Store) SaveHooks(root string, changes []HookRecord) error {
	canonical := Canonicalize(root)
	for _, change := range changes {
		if err := validHookKey(change.Key); err != nil {
			return err
		}
		if change.Key.Root == "" {
			return ErrHookKeyRoot
		}
		if Canonicalize(change.Key.Root) != canonical {
			return ErrHookKeyRoot
		}
	}
	path := s.hooksPath()
	unlock, err := lockFile(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	file, err := loadHooksFile(path)
	if err != nil {
		return err
	}

	type keyID struct{ source, id string }
	replacements := make(map[keyID]HookRecord, len(changes))
	var clears []keyID
	for _, change := range changes {
		key := change.Key
		key.Root = canonical
		clean := copyHookRecord(HookRecord{Key: key, Review: change.Review, Enabled: change.Enabled})
		if clean.Review == nil && clean.Enabled == nil {
			clears = append(clears, keyID{key.Source, key.ID})
			continue
		}
		replacements[keyID{key.Source, key.ID}] = clean
	}

	merged := make([]HookRecord, 0, len(file.Records)+len(replacements))
	for _, rec := range file.Records {
		if rec.Key.Root == canonical {
			id := keyID{rec.Key.Source, rec.Key.ID}
			if _, replaced := replacements[id]; replaced {
				continue
			}
			skip := false
			for _, c := range clears {
				if c == id {
					skip = true
					break
				}
			}
			if skip {
				continue
			}
		}
		merged = append(merged, rec)
	}
	for _, rec := range replacements {
		merged = append(merged, rec)
	}
	file.Records = merged
	return saveHooksFile(path, file)
}

func copyHookRecord(rec HookRecord) HookRecord {
	out := HookRecord{Key: rec.Key}
	if rec.Review != nil {
		r := *rec.Review
		out.Review = &r
	}
	if rec.Enabled != nil {
		v := *rec.Enabled
		out.Enabled = &v
	}
	return out
}

// HookSession holds session-only hook decisions shared by the views and child
// agents of one host session. It never writes to disk, and closing it ends
// every decision it held so no grant outlives the session.
type HookSession struct {
	mu      sync.RWMutex
	reviews map[HookKey]HookReview
	closed  bool
}

// NewHookSession returns an empty, open session decision set.
func NewHookSession() *HookSession {
	return &HookSession{reviews: map[HookKey]HookReview{}}
}

// Lookup returns the session decision recorded for k. A closed session holds
// no decisions.
func (s *HookSession) Lookup(k HookKey) (HookReview, bool) {
	if s == nil {
		return HookReview{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return HookReview{}, false
	}
	r, ok := s.reviews[k]
	return r, ok
}

// Decide records a batch of session-only decisions atomically. It refuses a
// closed session, and validates every key before applying any of them.
func (s *HookSession) Decide(batch map[HookKey]HookReview) error {
	if s == nil {
		return ErrHookSessionClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrHookSessionClosed
	}
	for k := range batch {
		if err := validHookKey(k); err != nil {
			return err
		}
	}
	if s.reviews == nil {
		s.reviews = map[HookKey]HookReview{}
	}
	for k, review := range batch {
		s.reviews[k] = review
	}
	return nil
}

// Close permanently clears the session's decisions. Later lookups find
// nothing and later decisions are refused.
func (s *HookSession) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.reviews = nil
}
