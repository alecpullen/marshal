package bridge

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	factoryRequestLimit = 2 << 20
	factoryImportLimit  = 1 << 20
	factoryRecordLimit  = 16 << 20
)

var (
	ErrFactoryConflict    = errors.New("factory conflict")
	ErrFactoryLocked      = errors.New("factory store already owned; confirm previous bridge stopped before removing owner.lock")
	ErrFactoryCorrupt     = errors.New("factory journal corrupt")
	ErrFactoryUnavailable = errors.New("factory store unavailable")
	ErrFactoryNotFound    = errors.New("factory item not found")
)

type factoryPayload struct {
	Format      uint64      `json:"format"`
	Sequence    uint64      `json:"sequence"`
	RequestID   string      `json:"requestId"`
	ItemID      string      `json:"itemId"`
	CommandHash string      `json:"commandHash"`
	Item        FactoryItem `json:"item"`
}
type factoryRecord struct {
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// factoryRequestEntry is what the request index keeps for one journalled
// request: the identity a retry is checked against, and where the record that
// request wrote is.
//
// The journal already holds every record; the index holds no item, only where
// one is, so a store with thousands of requests costs a few hundred bytes each
// in memory instead of a copy of the item the request produced. A retried
// request reads its one record back (readRecordAt). The entry carries the
// version the request produced as well, so the record it reads is checked to be
// the one the index described.
type factoryRequestEntry struct {
	ItemID      string
	CommandHash string
	Version     uint64
	Offset      int64
	Length      int64
}

// FactoryStore is the factory's journal and the state it serves: the items the
// journal holds, and a small index of the requests that wrote it.
//
// The journal keeps every record — an item's each version, whole — because a
// record is what the store replays and what a retried request is answered from.
// Memory deliberately does not follow it: `items` holds each item's latest
// version, and `requests` holds one factoryRequestEntry per request id — where
// that request's record is, not the item it carries — so a retried request
// reads its own record back and a store of thousands of records costs the size
// of the items it serves. Compaction, which bounds the file itself, is a
// separate change.
type FactoryStore struct {
	mu          sync.Mutex
	dir         string
	file        *os.File
	lock        *os.File
	lockPath    string
	items       map[string]FactoryItem
	requests    map[string]factoryRequestEntry
	seq         uint64
	unavailable bool
	closed      bool
	// size is the journal's length after the last append that was written and
	// synced, or after replay: the only length the in-memory state describes.
	size int64
	// attempt is the record the last failed append tried to write, kept so a
	// partial tail can be recognised as that record's own bytes before it is cut.
	attempt []byte
	write   func([]byte) (int, error)
	sync    func() error
}

func factoryCopy[T any](v T) T      { b, _ := json.Marshal(v); var c T; _ = json.Unmarshal(b, &c); return c }
func factoryDigest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// factoryScopedRequestID namespaces a client-supplied request identity. The
// journal keys replay by request ID, so two clients naming one ID must be two
// operations; what the client sent survives only in provenance.
func factoryScopedRequestID(clientID, requestID string) string {
	h := sha256.Sum256([]byte(clientID + "\x00" + requestID))
	return "mcp:" + hex.EncodeToString(h[:])
}
func factoryPlanHash(plan, spec string) string {
	var b bytes.Buffer
	for _, s := range []string{plan, spec} {
		_ = binary.Write(&b, binary.BigEndian, uint64(len(s)))
		b.WriteString(s)
	}
	return factoryDigest(b.Bytes())
}

// factoryDigestPattern is the shape of one SHA-256 hex digest. A selected
// file's hashes are checked against it because ContentSHA256 names a blob: a
// value that is not a digest is a path, and a path must never reach the store.
var factoryDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// factorySnapshotFileLimit matches the capture limit: an approval that selects
// more files than a capture can hold is refused rather than half-applied.
const factorySnapshotFileLimit = 100

// factoryApprovalHash binds one approval to exactly what was approved: the
// plan and specification bytes and, when the approval carries one, the
// reviewed selection's own digest.
//
// An approval without a snapshot keeps the digest it has always had, so every
// journal written before snapshots existed still validates and replays byte
// for byte. A snapshot-bearing approval uses an explicitly versioned digest,
// which is what keeps the two forms from ever being mistaken for each other.
func factoryApprovalHash(plan, spec string, snap *EditSnapshot) string {
	if snap == nil {
		return FactoryPlanHash(plan, spec)
	}
	// The field order here is the digest's definition, not an accident: a
	// verifier hashes this exact JSON.
	canonical, _ := json.Marshal(struct {
		Version            int    `json:"version"`
		Plan               string `json:"plan"`
		Spec               string `json:"spec"`
		EditSnapshotSHA256 string `json:"editSnapshotSha256"`
	}{Version: 2, Plan: plan, Spec: spec, EditSnapshotSHA256: snap.SHA256})
	return factoryDigest(canonical)
}

// factoryCloneSnapshot returns a snapshot that shares no backing array with s.
// A draft, an approval and a request body routinely hold the same snapshot in
// one process, and none of them may mutate another's selection.
func factoryCloneSnapshot(s *EditSnapshot) *EditSnapshot {
	if s == nil {
		return nil
	}
	out := &EditSnapshot{BaseCommit: s.BaseCommit, SHA256: s.SHA256}
	if s.Files != nil {
		out.Files = append([]SelectedFile(nil), s.Files...)
	}
	return out
}

// factoryValidateSnapshot refuses a selection a seed could not apply exactly.
// Every rule here is one the seed depends on: a base commit it can resolve, a
// blob name that is a digest, a path that stays inside the repository, and an
// operation whose hashes say what it must verify before writing.
//
// Each refusal is a factoryRefusal whose field is the selection's own JSON path
// — editSnapshot.files[2].path — so a create or replace refused here answers
// with a reason and the field the caller has to change, exactly as the rest of
// the create path does.
func factoryValidateSnapshot(s *EditSnapshot) error {
	if s == nil {
		return nil
	}
	if !plannerCommitPattern.MatchString(s.BaseCommit) {
		return factoryInputRefusal("editSnapshot.baseCommit", "edit snapshot base commit is not a commit id")
	}
	if !factoryDigestPattern.MatchString(s.SHA256) {
		return factoryInputRefusal("editSnapshot.sha256", "edit snapshot digest is not a SHA-256")
	}
	// The recorded digest must describe this selection. A client that supplies
	// its own EditSnapshot is not trusted to have hashed what it sent, and the
	// approval digest binds this string, not the file list behind it.
	if digest, err := plannerSnapshotDigest(*s); err != nil {
		// The encoder's own text is not a sentence this bridge wrote, so the
		// reason says only what failed and the cause goes to the log.
		slog.Default().Warn("webbridge: factory edit snapshot digest unavailable", "err", err)
		return factoryInputRefusal("editSnapshot.sha256", "edit snapshot digest unavailable")
	} else if digest != s.SHA256 {
		return factoryInputRefusal("editSnapshot.sha256", "edit snapshot does not match its recorded digest")
	}
	if len(s.Files) > factorySnapshotFileLimit {
		return factoryInputRefusal("editSnapshot.files",
			fmt.Sprintf("an edit snapshot holds at most %d files", factorySnapshotFileLimit))
	}
	seen := make(map[string]bool, len(s.Files))
	// field names one value of the selection the caller sent, so a refusal
	// points at the file it is about rather than at the selection as a whole.
	field := func(at int, name string) string {
		return fmt.Sprintf("editSnapshot.files[%d].%s", at, name)
	}
	for at, file := range s.Files {
		if problem := factorySnapshotPathProblem(file.Path); problem != "" {
			return factoryInputRefusal(field(at, "path"), fmt.Sprintf("selected path %q %s", file.Path, problem))
		}
		if seen[file.Path] {
			return factoryInputRefusal(field(at, "path"), fmt.Sprintf("selected path %q appears twice", file.Path))
		}
		seen[file.Path] = true
		switch file.Operation {
		case plannerFileCreate:
			if file.BaseSHA256 != "" {
				return factoryInputRefusal(field(at, "baseSha256"), fmt.Sprintf("create of %q carries a base hash", file.Path))
			}
			if !factoryDigestPattern.MatchString(file.ContentSHA256) {
				return factoryInputRefusal(field(at, "contentSha256"), fmt.Sprintf("create of %q has no content hash", file.Path))
			}
		case plannerFileModify:
			if !factoryDigestPattern.MatchString(file.BaseSHA256) {
				return factoryInputRefusal(field(at, "baseSha256"), fmt.Sprintf("modify of %q needs both hashes", file.Path))
			}
			if !factoryDigestPattern.MatchString(file.ContentSHA256) {
				return factoryInputRefusal(field(at, "contentSha256"), fmt.Sprintf("modify of %q needs both hashes", file.Path))
			}
		case plannerFileDelete:
			if !factoryDigestPattern.MatchString(file.BaseSHA256) {
				return factoryInputRefusal(field(at, "baseSha256"), fmt.Sprintf("delete of %q has no base hash", file.Path))
			}
			if file.ContentSHA256 != "" {
				return factoryInputRefusal(field(at, "contentSha256"), fmt.Sprintf("delete of %q carries a content hash", file.Path))
			}
		default:
			return factoryInputRefusal(field(at, "operation"),
				fmt.Sprintf("selected path %q has operation %q, not create, modify or delete", file.Path, file.Operation))
		}
	}
	// A selection that nests one path inside another cannot be applied in any
	// order: the seed would write the parent as a file and then fail to make a
	// directory of it, leaving a half-applied checkout.
	for at, file := range s.Files {
		for parent := path.Dir(file.Path); parent != "."; parent = path.Dir(parent) {
			if seen[parent] {
				return factoryInputRefusal(field(at, "path"),
					fmt.Sprintf("selected path %q is inside selected path %q", file.Path, parent))
			}
		}
	}
	return nil
}

// factorySnapshotPathProblem explains why a selected path is not one a seed
// may touch, or returns "" when it is. A path is repository-relative and names
// no element of the repository's own metadata: writing through ".git" would
// change the repository rather than the work.
func factorySnapshotPathProblem(p string) string {
	switch {
	case p == "":
		return "is empty"
	case strings.HasPrefix(p, "/"):
		return "is absolute"
	case strings.ContainsRune(p, '\\'):
		return "is not a slash path"
	case strings.HasPrefix(p, ":"):
		// git reads a leading ':' as pathspec magic even after "--", so this
		// path would stage a different file than the one selected.
		return "names git pathspec magic"
	}
	for _, part := range strings.Split(p, "/") {
		switch part {
		case "":
			return "has an empty element"
		case ".", "..":
			return "is not a clean relative path"
		case ".git":
			return "names repository metadata"
		}
	}
	return ""
}
func factoryCanonical(b []byte) ([]byte, error) {
	if len(b) > factoryRequestLimit {
		return nil, fmt.Errorf("request exceeds 2 MiB")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if e := d.Decode(&v); e != nil {
		return nil, e
	}
	var extra any
	if e := d.Decode(&extra); e != io.EOF {
		return nil, fmt.Errorf("trailing command data")
	}
	return json.Marshal(v)
}
func OpenFactoryStore(dir string) (*FactoryStore, error) {
	if e := os.MkdirAll(dir, 0700); e != nil {
		return nil, e
	}
	p := filepath.Join(dir, "owner.lock")
	l, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if os.IsExist(e) {
		return nil, ErrFactoryLocked
	}
	if e != nil {
		return nil, e
	}
	s := &FactoryStore{dir: dir, lock: l, lockPath: p, items: map[string]FactoryItem{}, requests: map[string]factoryRequestEntry{}}
	fail := func(e error) (*FactoryStore, error) { s.Close(); return nil, e }
	token := make([]byte, 32)
	if _, e = rand.Read(token); e != nil {
		return fail(e)
	}
	if _, e = l.Write(token); e != nil {
		return fail(e)
	}
	if e = l.Sync(); e != nil {
		return fail(e)
	}
	s.file, e = os.OpenFile(filepath.Join(dir, "journal.jsonl"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return fail(e)
	}
	if e = s.replay(); e != nil {
		return fail(e)
	}
	if s.size, e = s.file.Seek(0, io.SeekEnd); e != nil {
		return fail(e)
	}
	// Persist the journal directory entry before acknowledging any mutation.
	d, err := os.Open(dir)
	if err != nil {
		return fail(err)
	}
	err = d.Sync()
	closeErr := d.Close()
	if err != nil {
		return fail(err)
	}
	if closeErr != nil {
		return fail(closeErr)
	}
	s.write = s.file.Write
	s.sync = s.file.Sync
	return s, nil
}

// refused reports whether the store cannot take a write now. A store that
// failed an append is unavailable only until the journal is shown to be as the
// last good append left it; the caller holds s.mu.
func (s *FactoryStore) refused() bool {
	if s.closed {
		return true
	}
	if s.unavailable && s.recover() != nil {
		return true
	}
	return s.unavailable
}

// recover clears a failed append when the journal can be made to match the
// state in memory, and otherwise leaves the store unavailable.
//
// A failed append may have left nothing, a partial record, or a whole record
// whose sync failed; none of them was acknowledged, so none may stay. The file
// must be the one the store opened, no shorter than the last good append, and
// anything beyond that length must be a prefix of the record that failed. Only
// then is the tail cut back to the last good length and the cut made durable.
// Anything else — a replaced file, a shorter one, bytes the store did not
// write — is not something to repair, and the store stays unavailable.
func (s *FactoryStore) recover() error {
	if s.file == nil {
		return ErrFactoryUnavailable
	}
	open, e := s.file.Stat()
	if e != nil {
		return e
	}
	named, e := os.Stat(filepath.Join(s.dir, "journal.jsonl"))
	if e != nil {
		return e
	}
	if !os.SameFile(open, named) || open.Size() < s.size {
		return ErrFactoryCorrupt
	}
	if tail := open.Size() - s.size; tail > 0 {
		if tail > int64(len(s.attempt)) {
			return ErrFactoryCorrupt
		}
		got := make([]byte, tail)
		if _, e := s.file.ReadAt(got, s.size); e != nil {
			return e
		}
		if !bytes.Equal(got, s.attempt[:tail]) {
			return ErrFactoryCorrupt
		}
		if e := s.file.Truncate(s.size); e != nil {
			return e
		}
		if e := s.sync(); e != nil {
			return e
		}
	}
	if _, e := s.file.Seek(s.size, io.SeekStart); e != nil {
		return e
	}
	s.unavailable, s.attempt = false, nil
	return nil
}

func (s *FactoryStore) replay() error {
	// Read bounded records, so a corrupt or hostile journal cannot allocate without limit.
	var line []byte
	buf := make([]byte, 32<<10)
	var offset int64
	for {
		n, e := s.file.Read(buf)
		for _, c := range buf[:n] {
			line = append(line, c)
			if len(line) > factoryRecordLimit {
				return ErrFactoryCorrupt
			}
			if c != '\n' {
				continue
			}
			if e := s.replayRecord(line[:len(line)-1], offset, int64(len(line))); e != nil {
				return e
			}
			offset += int64(len(line))
			line = nil
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
	}
	if len(line) > 0 {
		if e := s.file.Truncate(offset); e != nil {
			return e
		}
		return s.file.Sync()
	}
	return nil
}
func (s *FactoryStore) replayRecord(line []byte, offset, length int64) error {
	var r factoryRecord
	var p factoryPayload
	if json.Unmarshal(line, &r) != nil || factoryDigest(r.Payload) != r.Checksum || json.Unmarshal(r.Payload, &p) != nil {
		return ErrFactoryCorrupt
	}
	canonical, e := json.Marshal(p)
	if e != nil || !bytes.Equal(canonical, r.Payload) || p.Format != 1 || p.Sequence != s.seq+1 || p.RequestID == "" || p.ItemID != p.Item.ID || p.ItemID == "" {
		return ErrFactoryCorrupt
	}
	if _, ok := s.requests[p.RequestID]; ok {
		return ErrFactoryCorrupt
	}
	old := s.items[p.ItemID]
	factoryBoundCheckLogs(&p.Item)
	if p.Item.Version != old.Version+1 || validateFactoryItem(p.Item) != nil {
		return ErrFactoryCorrupt
	}
	s.items[p.ItemID] = p.Item
	// The request's own record stays where it is; the index keeps only where.
	s.requests[p.RequestID] = factoryRequestEntry{ItemID: p.ItemID, CommandHash: p.CommandHash, Version: p.Item.Version, Offset: offset, Length: length}
	s.seq = p.Sequence
	return nil
}

// readRecordAt reads the one journal record that starts at offset and is
// length bytes long, trailing newline included, with a positioned read.
//
// A positioned read leaves the file's own offset — the append position —
// alone, so answering a retry cannot disturb a write. The bytes are checked
// exactly as replay checks a record it read in sequence: an unreadable or
// altered record is the store's corruption error, not a miss, because the
// index says the record is there.
func (s *FactoryStore) readRecordAt(offset, length int64) (factoryPayload, error) {
	if s.file == nil || offset < 0 || length < 2 || length > factoryRecordLimit {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	line := make([]byte, length)
	if _, e := s.file.ReadAt(line, offset); e != nil {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	if line[length-1] != '\n' {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	var r factoryRecord
	var p factoryPayload
	if json.Unmarshal(line[:length-1], &r) != nil || factoryDigest(r.Payload) != r.Checksum || json.Unmarshal(r.Payload, &p) != nil {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	canonical, e := json.Marshal(p)
	if e != nil || !bytes.Equal(canonical, r.Payload) || p.Format != 1 || p.RequestID == "" || p.ItemID != p.Item.ID || p.ItemID == "" {
		return factoryPayload{}, ErrFactoryCorrupt
	}
	return p, nil
}

// itemForEntry answers the item an index entry names by reading the entry's one
// record, and checks that the record is the one the entry described. It is a
// copy, as every read of the store's state is, because the caller may keep it.
func (s *FactoryStore) itemForEntry(entry factoryRequestEntry) (FactoryItem, error) {
	p, e := s.readRecordAt(entry.Offset, entry.Length)
	if e != nil {
		return FactoryItem{}, e
	}
	if p.ItemID != entry.ItemID || p.CommandHash != entry.CommandHash || p.Item.Version != entry.Version {
		return FactoryItem{}, ErrFactoryCorrupt
	}
	return factoryCopy(p.Item), nil
}
func (s *FactoryStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	var e error
	if s.file != nil {
		e = s.file.Close()
	}
	if s.lock != nil {
		a, ae := s.lock.Stat()
		b, be := os.Stat(s.lockPath)
		if ae == nil && be == nil && os.SameFile(a, b) {
			if x := os.Remove(s.lockPath); e == nil {
				e = x
			}
		}
		if x := s.lock.Close(); e == nil {
			e = x
		}
	}
	return e
}
func (s *FactoryStore) Get(id string) (FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.items[id]
	if !ok {
		return FactoryItem{}, ErrFactoryNotFound
	}
	return factoryCopy(i), nil
}

// GetWithJournal answers one item together with every item the journal holds,
// as copies, read under one lock.
//
// A reader that must count the item's submission needs both, and reading them
// in two calls would let the count describe a journal the item had already
// left. One lock, one copy of each, so the two always agree.
func (s *FactoryStore) GetWithJournal(id string) (FactoryItem, []FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	found, ok := s.items[id]
	if !ok {
		return FactoryItem{}, nil, ErrFactoryNotFound
	}
	all := make([]FactoryItem, 0, len(s.items))
	for _, stored := range s.items {
		all = append(all, factoryCopy(stored))
	}
	return factoryCopy(found), all, nil
}
func (s *FactoryStore) List() []FactoryItem {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]FactoryItem, 0, len(s.items))
	for _, i := range s.items {
		out = append(out, factoryCopy(i))
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out
}

// factoryHostSettingsFile holds a host's factory settings beside the journal.
// They are the host's, not a work item's history, so they are not journalled:
// the file is the record, replaced whole and read with an ETag.
const factoryHostSettingsFile = "host-settings.json"

// factoryDefaultHostSettings is what a host that never wrote its settings runs:
// one lane, which is what the factory did before lanes existed.
var factoryDefaultHostSettings = FactoryHostSettings{Lanes: 1}

// factoryHostSettingsPath is the settings file's path in this store's
// directory.
func (s *FactoryStore) factoryHostSettingsPath() string {
	return filepath.Join(s.dir, factoryHostSettingsFile)
}

// HostSettings reads the host's factory settings and the ETag naming exactly
// the bytes it read. A missing file is the default, and its ETag is the digest
// of the default's own bytes, so a client that has never written a setting
// holds a tag it can condition a first write on.
func (s *FactoryStore) HostSettings() (FactoryHostSettings, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hostSettings()
}

// hostSettings is HostSettings under the store's lock.
func (s *FactoryStore) hostSettings() (FactoryHostSettings, string, error) {
	raw, e := os.ReadFile(s.factoryHostSettingsPath())
	if os.IsNotExist(e) {
		// The default is marshalled once, so the tag a reader gets before the
		// first write is the tag the default's own bytes hash to.
		b, me := json.Marshal(factoryDefaultHostSettings)
		if me != nil {
			return FactoryHostSettings{}, "", me
		}
		return factoryDefaultHostSettings, factoryDigest(b), nil
	}
	if e != nil {
		return FactoryHostSettings{}, "", e
	}
	var v FactoryHostSettings
	if e := json.Unmarshal(raw, &v); e != nil {
		return FactoryHostSettings{}, "", fmt.Errorf("%w: host settings: %v", ErrFactoryCorrupt, e)
	}
	if v.Lanes < 1 {
		// The store never writes one of these, so a file that holds one was
		// edited by hand into a value the factory cannot run.
		return FactoryHostSettings{}, "", fmt.Errorf("%w: host settings lanes %d", ErrFactoryCorrupt, v.Lanes)
	}
	return v, factoryDigest(raw), nil
}

// PutHostSettings stores the host's factory settings, refusing a stale ifMatch
// and a lane count below one. An empty ifMatch is the unconditional write the
// bridge's other settings writes allow, and it is the only way to write a host
// that has never had a setting.
//
// The new file is written beside the old one and renamed onto it, so a reader
// sees one complete value or the other and never a half-written file. The
// returned tag names the bytes just written, never a later read.
func (s *FactoryStore) PutHostSettings(v FactoryHostSettings, ifMatch string) (FactoryHostSettings, string, error) {
	if v.Lanes < 1 {
		return FactoryHostSettings{}, "", fmt.Errorf("%w: host settings need at least one lane", errFactoryInput)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryHostSettings{}, "", ErrFactoryUnavailable
	}
	_, current, e := s.hostSettings()
	if e != nil {
		return FactoryHostSettings{}, "", e
	}
	if ifMatch != "" && ifMatch != current {
		return FactoryHostSettings{}, current, ErrFactoryConflict
	}
	raw, e := json.Marshal(v)
	if e != nil {
		return FactoryHostSettings{}, "", e
	}
	if e := factoryWriteFileAtomic(s.factoryHostSettingsPath(), raw); e != nil {
		return FactoryHostSettings{}, "", e
	}
	return v, factoryDigest(raw), nil
}

// factoryWriteFileAtomic replaces path with raw by writing a temporary file in
// the same directory, syncing it, and renaming it into place, so a reader or a
// crash sees the old content or the new and never a partial file.
func factoryWriteFileAtomic(path string, raw []byte) error {
	dir, name := filepath.Split(path)
	tmp, e := os.CreateTemp(dir, name+".tmp*")
	if e != nil {
		return e
	}
	tmpName := tmp.Name()
	fail := func(e error) error { tmp.Close(); os.Remove(tmpName); return e }
	if _, e := tmp.Write(raw); e != nil {
		return fail(e)
	}
	if e := tmp.Sync(); e != nil {
		return fail(e)
	}
	if e := tmp.Close(); e != nil {
		os.Remove(tmpName)
		return e
	}
	if e := os.Rename(tmpName, path); e != nil {
		os.Remove(tmpName)
		return e
	}
	// Persist the directory entry before acknowledging the write, as the
	// journal's own append does.
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	err := d.Sync()
	if closeErr := d.Close(); err == nil {
		err = closeErr
	}
	return err
}

func factoryNormalize(r *FactoryCreate) error {
	// The required fields are refused one at a time, in the order a reader
	// expects them, so the answer names the field that is missing instead of
	// listing every field that is not.
	for _, required := range []struct{ value, field, reason string }{
		{r.RequestID, "requestId", "requestId required"},
		{r.Title, "title", "title required"},
		{r.Plan, "plan", "plan required"},
		{r.Config.RepoID, "config.repoId", "repository required"},
	} {
		if strings.TrimSpace(required.value) == "" {
			return factoryInputRefusal(required.field, required.reason)
		}
	}
	if len(r.Plan)+len(r.Spec) > factoryImportLimit {
		return factoryInputRefusal("plan", "plan and spec together exceed 1 MiB")
	}
	// The snapshot is copied before it is checked, so the caller's value and
	// the normalized one never share a selection even when nothing changes.
	r.EditSnapshot = factoryCloneSnapshot(r.EditSnapshot)
	if err := factoryValidateSnapshot(r.EditSnapshot); err != nil {
		return err
	}
	c := &r.Config
	if c.Native && c.Workspace != "" {
		return factoryInputRefusal("config.workspace", "native and workspace are mutually exclusive")
	}
	if c.HostID == "" {
		c.HostID = "local"
	}
	if c.HostID != "local" {
		return factoryInputRefusal("config.hostId", "factory requires local host")
	}
	// The limits are refused one at a time, so the answer names the limit the
	// request set below zero rather than a fixed first one of the three.
	for _, limit := range []struct {
		value int
		field string
	}{
		{c.MaxRounds, "config.maxRounds"},
		{c.CIPollSeconds, "config.ciPollSeconds"},
		{c.CIWaitSeconds, "config.ciWaitSeconds"},
	} {
		if limit.value < 0 {
			return factoryInputRefusal(limit.field, "limits must be positive")
		}
	}
	if c.MaxRounds == 0 {
		c.MaxRounds = 5
	}
	if c.CIPollSeconds == 0 {
		c.CIPollSeconds = 15
	}
	if c.CIWaitSeconds == 0 {
		c.CIWaitSeconds = 1800
	}
	for _, k := range c.ExpectedChecks {
		if k.Name == "" || (k.Kind != "check_run" && k.Kind != "commit_status") || (k.Kind == "check_run" && k.AppID <= 0) || (k.Kind == "commit_status" && k.AppID != 0) {
			return factoryInputRefusal("config.expectedChecks", "invalid check identity")
		}
	}
	// The edges are normalized here, where a draft is made, so a sorted and
	// de-duplicated list is what the journal stores. Whether an edge may exist
	// at all is a question about the journal's other items, which only the
	// store can answer under its own lock: factoryCheckEdges does that.
	r.Needs = factoryEdges(r.Needs)
	r.NotAlongside = factoryEdges(r.NotAlongside)
	return nil
}

// factoryBoundCheckLogs brings every stored check log to valid UTF-8 within
// checkLogLimit. CheckLog already returns such a tail, so this changes nothing
// for a log written now. It exists for the two places a log can be otherwise:
// an item that carries one a caller built by hand, and a record an earlier
// build journalled after the store's JSON copy had grown a byte-cut log past
// the limit (each invalid byte became a three-byte U+FFFD). Bounding the tail
// repairs that item where it stands; the validator still refuses a log that
// is over the limit once this has run.
func factoryBoundCheckLogs(i *FactoryItem) {
	for n := range i.Rounds {
		ci := i.Rounds[n].CI
		if ci == nil {
			continue
		}
		for k := range ci.Checks {
			if len(ci.Checks[k].LogTail) > 0 {
				ci.Checks[k].LogTail = tailString(ci.Checks[k].LogTail, checkLogLimit)
			}
		}
	}
}

func validateFactoryItem(i FactoryItem) error {
	switch i.State {
	case "draft", "queued", "preparing", "implementing", "checking", "reviewing", "repairing", "needs_input", "stopping", "stopped", "recovering", "ready", "closed", "discarded":
	default:
		return fmt.Errorf("invalid state")
	}
	r := i.Draft
	if e := factoryNormalize(&r); e != nil {
		return e
	}
	unsettled := 0
	for _, e := range i.Effects {
		switch e.Status {
		case "prepared", "dispatched", "uncertain":
			unsettled++
		case "completed":
		default:
			return fmt.Errorf("invalid effect status")
		}
	}
	if unsettled > 1 {
		return fmt.Errorf("multiple unsettled effects")
	}
	for n, a := range i.Approvals {
		if a.Revision != uint64(n+1) || strings.TrimSpace(a.Plan) == "" {
			return fmt.Errorf("invalid approval revision/plan")
		}
		ar := FactoryCreate{RequestID: "approval", Title: i.Title, Plan: a.Plan, Spec: a.Spec, Config: a.Config, EditSnapshot: a.EditSnapshot}
		if e := factoryNormalize(&ar); e != nil {
			return e
		}
		if len(a.Config.ExpectedChecks) == 0 && !a.Config.NoRequiredCIAcknowledged {
			return fmt.Errorf("expected checks or explicit no-required-CI acknowledgement required")
		}
		if len(a.Plan)+len(a.Spec) > factoryImportLimit || a.PlanHash != factoryApprovalHash(a.Plan, a.Spec, a.EditSnapshot) {
			return fmt.Errorf("invalid approval")
		}
		// A frozen subagent cap is validated, never clamped, so a stored value
		// outside the enforceable range is corruption rather than a setting.
		// Zero stays legal: an approval journalled before subagent settings
		// existed carries the zero value and keeps replaying unchanged.
		for _, role := range []FactorySubagentSettings{a.ImplementerSubagents, a.ReviewerSubagents} {
			if role.Concurrency != 0 && !factorySubagentConcurrencySupported(role.Concurrency) {
				return fmt.Errorf("invalid approval subagent concurrency")
			}
		}
	}
	for _, r := range i.Rounds {
		if r.CI != nil {
			for _, c := range r.CI.Checks {
				if len(c.LogTail) > checkLogLimit {
					return fmt.Errorf("check log exceeds limit")
				}
			}
		}
	}
	unresolved := 0
	seenProposals := make(map[string]bool, len(i.Proposals))
	for _, p := range i.Proposals {
		if e := validateFactoryRevisionProposal(p); e != nil {
			return e
		}
		if seenProposals[p.ID] {
			return fmt.Errorf("duplicate proposal id")
		}
		seenProposals[p.ID] = true
		// A proposal's base names the approval it was written against, and both
		// sides are immutable, so the binding is checkable here as well as by the
		// controller. A record naming an approval that does not exist, or a hash
		// that is not that approval's, is corrupt rather than merely stale.
		if p.BaseRevision > uint64(len(i.Approvals)) {
			return fmt.Errorf("proposal names an approval that does not exist")
		}
		if i.Approvals[p.BaseRevision-1].PlanHash != p.BaseHash {
			return fmt.Errorf("proposal base hash does not match its approval")
		}
		if factoryRevisionUnresolved(p.Status) {
			unresolved++
		}
	}
	if unresolved > 1 {
		return fmt.Errorf("multiple unresolved proposals")
	}
	return validateFactoryCompletion(i)
}

// factoryCompletionStates are the values FactoryCompletion.Status accepts.
// The empty status is not here because it is not stored: it is the same "open"
// a missing record is, and an item that carries one is read as open rather
// than rewritten.
var factoryCompletionStates = map[string]bool{"open": true, "complete": true}

var factoryCompletionStopStates = map[string]bool{"requested": true, "stopped": true, "failed": true, "unknown": true}

var factoryAssessmentStates = map[string]bool{"pending": true, "available": true, "failed": true, "unavailable": true}

var factoryLinkOrigins = map[string]bool{"factory": true, "user": true}

var factoryMergeBatchStates = map[string]bool{"active": true, "stopped": true, "complete": true}

var factoryMergeStepStates = map[string]bool{"unattempted": true, "prepared": true, "dispatched": true, "confirmed": true, "failed": true, "uncertain": true}

// validateFactoryCompletion checks the business completion record the journal
// stores. It is absent on every item journalled before completion existed, so
// a nil record validates, and so does a record whose status is empty: both are
// open, and neither is rewritten to say so.
//
// What is checked is the evidence a surface switches on — the statuses, the
// stop state, the merge batch and its steps, and the origin of every PR link —
// plus the record identities, which are the keys a later reopen or merge batch
// names. A value no surface can render is corrupt rather than merely
// unfamiliar.
func validateFactoryCompletion(i FactoryItem) error {
	c := i.Completion
	if c == nil {
		return nil
	}
	if c.Status != "" && !factoryCompletionStates[c.Status] {
		return fmt.Errorf("invalid completion status")
	}
	if c.StopState != "" && !factoryCompletionStopStates[c.StopState] {
		return fmt.Errorf("invalid completion stop state")
	}
	if e := validateFactoryAssessment(c.Assessment); e != nil {
		return e
	}
	if e := validateFactoryPRLinks(c.Links); e != nil {
		return e
	}
	seen := make(map[string]bool, len(c.Records))
	for _, r := range c.Records {
		if strings.TrimSpace(r.ID) == "" || r.At.IsZero() || strings.TrimSpace(r.Actor) == "" {
			return fmt.Errorf("invalid completion record identity")
		}
		if seen[r.ID] {
			return fmt.Errorf("duplicate completion record id")
		}
		seen[r.ID] = true
		if e := validateFactoryRunChoice(r.RunChoice); e != nil {
			return e
		}
		if e := validateFactoryAssessment(r.Assessment); e != nil {
			return e
		}
		if e := validateFactoryPRLinks(r.Links); e != nil {
			return e
		}
	}
	b := c.Batch
	if b == nil {
		return nil
	}
	if strings.TrimSpace(b.ID) == "" || strings.TrimSpace(b.RequestID) == "" || !factoryMergeBatchStates[b.State] {
		return fmt.Errorf("invalid merge batch")
	}
	if e := validateFactoryRunChoice(b.RunChoice); e != nil {
		return e
	}
	// A batch is the reviewed, ordered set the user authorized: one entry per
	// pull request, not two attempts at the same one.
	seenSteps := make(map[string]bool, len(b.Steps))
	for _, s := range b.Steps {
		if !factoryMergeStepStates[s.State] {
			return fmt.Errorf("invalid merge step state")
		}
		// A step names the reviewed pull request a merge is sent for, so a
		// step without that identity — or with a strategy no forge applies —
		// is corrupt rather than merely unfamiliar: no surface could render it
		// and no batch could drive it.
		if strings.TrimSpace(s.RepoID) == "" || s.Number <= 0 || strings.TrimSpace(s.NodeID) == "" || strings.TrimSpace(s.HeadSHA) == "" || strings.TrimSpace(s.BaseRef) == "" {
			return fmt.Errorf("invalid merge step identity")
		}
		key := s.RepoID + "\x00" + s.NodeID
		if seenSteps[key] {
			return fmt.Errorf("duplicate merge step")
		}
		seenSteps[key] = true
		if !factoryMergeStrategies[s.Strategy] {
			return fmt.Errorf("invalid merge step strategy")
		}
	}
	return nil
}

// validateFactoryRunChoice checks the decision a completion or a merge batch
// records about the run that follows it.
func validateFactoryRunChoice(choice string) error {
	if choice != "" && choice != "continue" && choice != "request_stop" {
		return fmt.Errorf("invalid completion run choice")
	}
	return nil
}

// validateFactoryAssessment checks one piece of completion evidence. Its status
// is what a surface renders in place of the summary, so it is required.
func validateFactoryAssessment(a *FactoryAssessment) error {
	if a == nil {
		return nil
	}
	if !factoryAssessmentStates[a.Status] {
		return fmt.Errorf("invalid completion assessment status")
	}
	return nil
}

// validateFactoryPRLinks checks the pull requests a completion or an
// assessment is about. The origin is optional, because a link observed before
// it recorded who opened the PR still names a real PR, and the empty origin
// says exactly that.
//
// The identity is not optional. A link without a repository or node ID is one
// no command can observe again — link_pr would append a second, correct entry
// beside it and leave the broken one stale for ever — so it is corrupt rather
// than merely unfamiliar, and so is a second entry for the same identity.
func validateFactoryPRLinks(links []FactoryPRLink) error {
	seen := make(map[string]bool, len(links))
	for _, l := range links {
		if l.Origin != "" && !factoryLinkOrigins[l.Origin] {
			return fmt.Errorf("invalid pr link origin")
		}
		if strings.TrimSpace(l.RepoID) == "" || strings.TrimSpace(l.PR.NodeID) == "" || l.PR.Number <= 0 || l.ObservedAt.IsZero() {
			return fmt.Errorf("invalid pr link identity")
		}
		key := l.RepoID + "\x00" + l.PR.NodeID
		if seen[key] {
			return fmt.Errorf("duplicate pr link identity")
		}
		seen[key] = true
	}
	return nil
}

// validateFactoryRevisionProposal checks one proposal as the journal stores it.
// A proposal's candidate, base and authorship are immutable content; its state
// moves, and a state that names an attempt must name one.
func validateFactoryRevisionProposal(p FactoryRevisionProposal) error {
	if strings.TrimSpace(p.ID) == "" || p.Version == 0 || p.BaseRevision == 0 || strings.TrimSpace(p.BaseHash) == "" {
		return fmt.Errorf("invalid proposal identity")
	}
	if strings.TrimSpace(p.Plan) == "" || len(p.Plan)+len(p.Spec) > factoryImportLimit || p.CandidateHash != factoryPlanHash(p.Plan, p.Spec) {
		return fmt.Errorf("invalid proposal content")
	}
	if !factoryRevisionProposalStates[p.Status] || !factoryRevisionAssessmentStates[p.AssessmentState] {
		return fmt.Errorf("invalid proposal state")
	}
	if p.CreatedAt.IsZero() || p.UpdatedAt.IsZero() || p.UpdatedAt.Before(p.CreatedAt) {
		return fmt.Errorf("invalid proposal timestamp")
	}
	if (p.AssessmentState == "pending" || p.AssessmentState == "assessing") && strings.TrimSpace(p.AssessmentAttemptID) == "" {
		return fmt.Errorf("invalid proposal assessment attempt")
	}
	if a := p.Assessment; a != nil {
		if !factoryRevisionClassifications[a.Classification] || !factoryRevisionRoutings[a.Recommendation] || !factoryRevisionStrategies[a.Strategy] || strings.TrimSpace(a.AssessorID) == "" || a.CandidateHash != p.CandidateHash || a.BaseRevision != p.BaseRevision {
			return fmt.Errorf("invalid proposal assessment")
		}
	}
	if d := p.Delivery; d != nil {
		if !factoryRevisionStrategies[d.Strategy] || !factoryRevisionDeliveryStates[d.State] || d.CandidateHash != p.CandidateHash {
			return fmt.Errorf("invalid proposal delivery")
		}
	}
	if p.Routing != "" && !factoryRevisionRoutings[p.Routing] {
		return fmt.Errorf("invalid proposal routing")
	}
	if p.PauseState != "" && !factoryRevisionPauseStates[p.PauseState] {
		return fmt.Errorf("invalid proposal pause state")
	}
	return nil
}

// factoryRevisionCarryOver checks one stored proposal against the update that
// carried it forward. Everything but its state, assessment, authority and
// delivery is journal history, and its version moves at most one step per
// mutation, so a caller writing from a stale read conflicts.
func factoryRevisionCarryOver(a, b FactoryRevisionProposal) error {
	if a.ID != b.ID || a.BaseRevision != b.BaseRevision || a.BaseHash != b.BaseHash || a.Plan != b.Plan || a.Spec != b.Spec || a.CandidateHash != b.CandidateHash || a.CreatedBy != b.CreatedBy || a.AutoAssess != b.AutoAssess || !a.CreatedAt.Equal(b.CreatedAt) {
		return fmt.Errorf("immutable proposal content")
	}
	if b.Version < a.Version || b.Version > a.Version+1 {
		return fmt.Errorf("invalid proposal version")
	}
	// A state that moved has to say so in the version. Without this, two item
	// versions could carry the same proposal version with different states, and
	// the ProposalVersion guard would admit a command written from the older
	// read: the promise in FactoryRevisionProposal's comment would rest on
	// caller discipline instead of on the layer that makes it.
	if !bytes.Equal(factoryRevisionState(a), factoryRevisionState(b)) && b.Version != a.Version+1 {
		return fmt.Errorf("proposal state moved without a version step")
	}
	return nil
}

// factoryRevisionState projects the fields a mutation may move, so the store
// can tell a proposal carried forward unchanged from one that advanced.
// Everything absent here is immutable history, checked by factoryRevisionCarryOver.
func factoryRevisionState(p FactoryRevisionProposal) []byte {
	b, _ := json.Marshal(struct {
		Status              string                     `json:"status"`
		AssessmentState     string                     `json:"assessmentState"`
		AssessmentAttemptID string                     `json:"assessmentAttemptId"`
		Assessment          *FactoryRevisionAssessment `json:"assessment"`
		AuthorizedBy        string                     `json:"authorizedBy"`
		Authority           string                     `json:"authority"`
		Routing             string                     `json:"routing"`
		PauseState          string                     `json:"pauseState"`
		PauseRequestID      string                     `json:"pauseRequestId"`
		Delivery            *FactoryRevisionDelivery   `json:"delivery"`
		FollowUpRequestID   string                     `json:"followUpRequestId"`
		FollowUpItemID      string                     `json:"followUpItemId"`
		UpdatedAt           time.Time                  `json:"updatedAt"`
	}{p.Status, p.AssessmentState, p.AssessmentAttemptID, p.Assessment, p.AuthorizedBy,
		p.Authority, p.Routing, p.PauseState, p.PauseRequestID, p.Delivery,
		p.FollowUpRequestID, p.FollowUpItemID, p.UpdatedAt})
	return b
}

// factoryStaleError is the refusal of a command made against a version the item
// has moved past. It is a conflict that says what the person's screen can act
// on — the version the item is at now — and a caller can tell it from a rule's
// refusal, which a stale version never is.
type factoryStaleError struct{ current, expected uint64 }

func (e *factoryStaleError) Error() string {
	return fmt.Sprintf("%s: the item moved on: it is at version %d, and the command was made against version %d", ErrFactoryConflict.Error(), e.current, e.expected)
}

func (e *factoryStaleError) Is(target error) bool { return target == ErrFactoryConflict }

// replayRequest resolves a request's journal identity before anything is
// written, and answers what the request already produced. The caller holds the
// store's lock.
//
// A conflict is decided from the index alone: a request id reused for another
// item or another command is refused without reading the record, because the
// entry already says so. Only a request that is genuinely being retried reads
// its record back.
func (s *FactoryStore) replayRequest(request, id, hash string) (FactoryItem, bool, error) {
	entry, ok := s.requests[request]
	if !ok {
		return FactoryItem{}, false, nil
	}
	if entry.ItemID != id && id != "" || entry.CommandHash != hash {
		return FactoryItem{}, true, fmt.Errorf("%w: the request id was already used for a different command", ErrFactoryConflict)
	}
	i, e := s.itemForEntry(entry)
	if e != nil {
		return FactoryItem{}, true, e
	}
	return i, true, nil
}

// ItemForRequest returns the item a journaled request produced, so a durable
// intent whose association was lost can be reconciled with the record the same
// request already created instead of creating a second one. It reads that one
// record, under the store's lock, as a retry does.
//
// A record the index names but cannot read answers false: there is no item to
// reconcile with, and the failure is logged. A caller that goes on to create an
// item under that same request id is refused there by replayRequest, which
// reports the corruption, so a second item cannot be made under it.
func (s *FactoryStore) ItemForRequest(request string) (FactoryItem, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(request) == "" {
		return FactoryItem{}, false
	}
	entry, ok := s.requests[request]
	if !ok {
		return FactoryItem{}, false
	}
	i, e := s.itemForEntry(entry)
	if e != nil {
		slog.Default().Error("webbridge: factory request record unreadable", "request", request, "item", entry.ItemID, "err", e)
		return FactoryItem{}, false
	}
	return i, true
}

// Create stores a handoff whose replay identity and content are both the
// request it received.
func (s *FactoryStore) Create(req FactoryCreate, now time.Time) (FactoryItem, error) {
	return s.CreateResolved(req, req, now)
}

// CreateResolved stores a handoff whose replay identity is the operator's
// request but whose content is the resolved configuration.
//
// The two are kept apart on purpose: a client retrying an unchanged create
// after the project's defaults moved on must receive the original work item,
// so the identity is hashed over what the operator sent, never over the
// resolved result.
func (s *FactoryStore) CreateResolved(req, resolved FactoryCreate, now time.Time) (FactoryItem, error) {
	return s.createResolved(req, resolved, nil, now)
}

// CreateAuthorized stores a handoff an authenticated MCP client proposed,
// journaling its provenance in the same append that creates the item: there is
// no second audit write that could succeed behind a failed create, or fail
// behind a successful one.
//
// It performs local validation and the append only. The caller holds the
// policy lock and has already resolved, normalized and preflighted the
// candidate, and a request that already committed replays its original item
// before resolved is read at all.
func (s *FactoryStore) CreateAuthorized(req, resolved FactoryCreate, p factoryPrincipal, now time.Time) (FactoryItem, error) {
	return s.createResolved(req, resolved, &p, now)
}

func (s *FactoryStore) createResolved(req, resolved FactoryCreate, p *factoryPrincipal, now time.Time) (FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	raw, e := json.Marshal(req)
	if e != nil {
		return FactoryItem{}, e
	}
	canonical, e := factoryCanonical(raw)
	if e != nil {
		return FactoryItem{}, e
	}
	hash := factoryDigest(append([]byte("create:"), canonical...))
	if i, ok, e := s.replayRequest(req.RequestID, "", hash); ok {
		return i, e
	}
	if e = factoryNormalize(&resolved); e != nil {
		return FactoryItem{}, e
	}
	idBytes := make([]byte, 16)
	if _, e = rand.Read(idBytes); e != nil {
		return FactoryItem{}, e
	}
	id := hex.EncodeToString(idBytes)
	now = now.UTC()
	// The journal keeps the request-only source fields out of the draft: what a
	// draft holds is the text they named and the record of where it came from.
	draft := factoryStoredDraft(resolved)
	i := FactoryItem{ID: id, Title: resolved.Title, State: "draft", Version: 1, Draft: draft, RepoID: resolved.Config.RepoID, ProjectRoot: resolved.Config.ProjectRoot, HostID: resolved.Config.HostID, Branch: "marshal/factory/" + id, CreatedAt: now, UpdatedAt: now}
	// A draft's edges are checked against the journal under the lock that
	// admits it, so a create cannot name an item that does not exist, one in
	// another repository, or one that would close a cycle — and it copies them
	// onto the item, which is what the scheduler reads.
	view, _ := s.factoryViews()
	if e = factoryCheckEdges(view, i, resolved.Needs, resolved.NotAlongside); e != nil {
		return FactoryItem{}, e
	}
	i.Needs, i.NotAlongside = factoryEdges(resolved.Needs), factoryEdges(resolved.NotAlongside)
	// The backlog entry that started this work is copied onto the item, as the
	// edges are: the field is what a client reads the link from, and an item
	// journalled before it existed replays with none (queue spec §2.1).
	i.BacklogEntryID = resolved.BacklogEntryID
	if p != nil {
		// The attribution rides the append that creates the item, so a create
		// that committed is never missing its provenance and a create that
		// failed leaves nothing behind.
		i.History = append(i.History, p.event("create", "draft created", "", now))
	}
	return s.append(req.RequestID, hash, i)
}

// Update runs mutate under the store mutex. The callback must not perform I/O or reenter the store.
func (s *FactoryStore) Update(id, requestID string, expectedVersion uint64, command json.RawMessage, mutate func(*FactoryItem) error, now time.Time) (FactoryItem, error) {
	return s.update(id, requestID, expectedVersion, command, func(i *FactoryItem, _ factoryItemView, _ factoryItems) error {
		if mutate == nil {
			return fmt.Errorf("mutation required")
		}
		return mutate(i)
	}, now)
}

// UpdateWithView is Update for a mutation that must see the journal's other
// items: a rule that spans two items — an edge, a need, where the queue ends —
// cannot be checked against the item alone, and checking it outside this lock
// would race the write it is about.
//
// The view answers one item by id and the items answer every one of them, both
// read from the map this store already holds the lock over and both copies, so
// a mutation can neither reach the store's own values nor the journal's. The
// items are read when the mutation asks for them, so an update that asks
// nothing pays nothing.
//
// The callback must not perform I/O or reenter the store.
func (s *FactoryStore) UpdateWithView(id, requestID string, expectedVersion uint64, command json.RawMessage, mutate func(*FactoryItem, factoryItemView, factoryItems) error, now time.Time) (FactoryItem, error) {
	return s.update(id, requestID, expectedVersion, command, mutate, now)
}

// factoryViews answers the journal's items as one locked mutation sees them: the
// view answers one item by id and the items answer every one, both copies, both
// read from the map this store already holds the lock over. It is called with
// s.mu held — by update, and by a create that checks a draft's edges before it
// appends. The items are read when the mutation asks for them, so an update that
// asks nothing pays nothing.
func (s *FactoryStore) factoryViews() (factoryItemView, factoryItems) {
	view := func(id string) (FactoryItem, bool) {
		found, ok := s.items[id]
		if !ok {
			return FactoryItem{}, false
		}
		return factoryCopy(found), true
	}
	items := func() []FactoryItem {
		all := make([]FactoryItem, 0, len(s.items))
		for _, found := range s.items {
			all = append(all, factoryCopy(found))
		}
		return all
	}
	return view, items
}

// update is the body Update and UpdateWithView share. Its mutate is never nil
// and sees the journal as it stands under the lock, before this item's own
// mutation is applied.
func (s *FactoryStore) update(id, requestID string, expectedVersion uint64, command json.RawMessage, mutate func(*FactoryItem, factoryItemView, factoryItems) error, now time.Time) (FactoryItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused() {
		return FactoryItem{}, ErrFactoryUnavailable
	}
	if strings.TrimSpace(requestID) == "" {
		return FactoryItem{}, fmt.Errorf("requestId required")
	}
	b, e := factoryCanonical(command)
	if e != nil {
		return FactoryItem{}, e
	}
	identity, _ := json.Marshal(struct {
		ID      string
		Version uint64
		Command json.RawMessage
	}{id, expectedVersion, b})
	hash := factoryDigest(identity)
	if i, ok, e := s.replayRequest(requestID, id, hash); ok {
		return i, e
	}
	old, ok := s.items[id]
	if !ok {
		return FactoryItem{}, ErrFactoryNotFound
	}
	if old.Version != expectedVersion {
		return FactoryItem{}, &factoryStaleError{current: old.Version, expected: expectedVersion}
	}
	i := factoryCopy(old)
	if mutate == nil {
		return FactoryItem{}, fmt.Errorf("mutation required")
	}
	// The view and the items read the map under the lock already held, so the
	// mutation sees one journal: the same state its own item was copied from.
	view, items := s.factoryViews()
	if e = mutate(&i, view, items); e != nil {
		return FactoryItem{}, e
	}
	if i.ID != old.ID || i.Version != old.Version {
		return FactoryItem{}, fmt.Errorf("immutable identity/version")
	}
	// Published approval and allowance history is append-only.
	if len(i.Approvals) < len(old.Approvals) || len(i.Grants) < len(old.Grants) {
		return FactoryItem{}, fmt.Errorf("immutable approval/grant history")
	}
	for n := range old.Approvals {
		a, _ := json.Marshal(i.Approvals[n])
		b, _ := json.Marshal(old.Approvals[n])
		if !bytes.Equal(a, b) {
			return FactoryItem{}, fmt.Errorf("immutable approval history")
		}
	}
	for n := range old.Grants {
		a, _ := json.Marshal(i.Grants[n])
		b, _ := json.Marshal(old.Grants[n])
		if !bytes.Equal(a, b) {
			return FactoryItem{}, fmt.Errorf("immutable grant history")
		}
	}
	// Proposed revisions are journal history too: a stored proposal is
	// carried forward, never rewritten, and only its state moves.
	if len(i.Proposals) < len(old.Proposals) {
		return FactoryItem{}, fmt.Errorf("immutable proposal history")
	}
	for n := range old.Proposals {
		if e := factoryRevisionCarryOver(old.Proposals[n], i.Proposals[n]); e != nil {
			return FactoryItem{}, e
		}
	}
	i.Version++
	i.UpdatedAt = now.UTC()
	factoryBoundCheckLogs(&i)
	if e = validateFactoryItem(i); e != nil {
		return FactoryItem{}, e
	}
	return s.append(requestID, hash, i)
}

// factoryReplaceIdentity is the journal's replay identity for a draft
// replacement: the version it was made against, the request as the client sent
// it — sources and all, before they were read and before the candidate was
// normalised — and the authority it was admitted under.
type factoryReplaceIdentity struct {
	Kind      string        `json:"kind"`
	Version   uint64        `json:"expectedVersion"`
	Candidate FactoryCreate `json:"candidate"`
	ClientID  string        `json:"clientId"`
	ProjectID string        `json:"projectId"`
	Action    string        `json:"action"`
	Authority string        `json:"authority,omitempty"`
}

// ReplaceDraft replaces an unapproved draft's content in one journal append.
//
// The state, the identity and the version are checked here, under the store
// lock, so a draft that was approved between the caller's read and this commit
// is refused rather than overwritten: an approval is a frozen snapshot and
// stays one. Only the title, the plan, the spec and the configuration move;
// every earlier event, approval, grant, round, effect and every immutable
// identity field is carried over untouched, and the replacement's attribution
// is part of the same append.
//
// req is the request as the client sent it and resolved is the same request
// with its sources read and its configuration resolved. The identity is hashed
// over req, exactly as a create's is: a replacement that named a source is
// replayed by what it sent, so a repeat after the branch moved is answered with
// the item the first call made instead of a conflict (spec 4 D3).
func (s *FactoryStore) ReplaceDraft(id, requestID string, expectedVersion uint64, req, resolved FactoryCreate, p factoryPrincipal, now time.Time) (FactoryItem, error) {
	// The request names the journal's request identity, so two clients that
	// sent one request ID are two operations, and the version the caller read
	// is part of what is hashed.
	sent := req
	sent.RequestID = requestID
	c := resolved
	c.RequestID = requestID
	// The identity is hashed before the candidate is normalised, exactly as a
	// create's is: a request that already committed is answered by what it sent,
	// so a retry is replayed without the text a source would have to be read
	// again for (spec 4 D3).
	command, e := json.Marshal(factoryReplaceIdentity{
		Kind: "replace", Version: expectedVersion, Candidate: sent,
		ClientID: p.ClientID, ProjectID: p.ProjectID, Action: p.Action, Authority: p.Authority,
	})
	if e != nil {
		return FactoryItem{}, e
	}
	return s.UpdateWithView(id, requestID, expectedVersion, command, func(i *FactoryItem, view factoryItemView, _ factoryItems) error {
		// The candidate is normalised here, inside the append that writes it and
		// never on a replay, so a repeat whose request named a source does not
		// need that source's text at all.
		if e := factoryNormalize(&c); e != nil {
			return e
		}
		// The request-only source fields stay out of the journal, exactly as a
		// create's do: the replacement stores the text and the record of where
		// it came from.
		draft := factoryStoredDraft(c)
		if i.State != "draft" {
			return fmt.Errorf("%w: the item is %s, and only a draft can be edited", ErrFactoryConflict, i.State)
		}
		// What the work item is about, and which project and repository it
		// belongs to, cannot move: an edit replaces the content of one draft.
		if c.Config.RepoID != i.RepoID || c.Config.ProjectRoot != i.ProjectRoot || c.Config.HostID != i.HostID {
			return fmt.Errorf("%w: an edit cannot move a draft to another host, project or repository", ErrFactoryConflict)
		}
		// The replacement states the draft's edges, so they are checked against
		// the journal in the same append that writes them, and copied onto the
		// item: the item's fields are what the scheduler reads.
		if e := factoryCheckEdges(view, *i, c.Needs, c.NotAlongside); e != nil {
			return e
		}
		// The item's title and its draft's title are one field reported
		// twice, so a replacement moves both: a stale Draft.Title would be
		// projected beside the new title and read as a contradiction.
		i.Title = draft.Title
		i.Draft.Title = draft.Title
		i.Draft.Plan = draft.Plan
		i.Draft.Spec = draft.Spec
		// The record of where the text came from moves with the text: a
		// replacement that read nothing carries none, so a stale record can
		// never sit beside text it does not describe.
		i.Draft.PlanFrom = draft.PlanFrom
		i.Draft.SpecFrom = draft.SpecFrom
		i.Draft.Config = draft.Config
		i.Draft.Needs = factoryEdges(draft.Needs)
		i.Draft.NotAlongside = factoryEdges(draft.NotAlongside)
		i.Needs, i.NotAlongside = factoryEdges(draft.Needs), factoryEdges(draft.NotAlongside)
		i.History = append(i.History, p.event("replace", "draft replaced", "", now))
		return nil
	}, now)
}
func (s *FactoryStore) append(request, hash string, i FactoryItem) (FactoryItem, error) {
	// The journal holds exactly what the store will hold: a log bounded here
	// is the same after the copy below, so replay never meets one it refuses.
	factoryBoundCheckLogs(&i)
	p := factoryPayload{1, s.seq + 1, request, i.ID, hash, i}
	payload, e := json.Marshal(p)
	if e != nil {
		return FactoryItem{}, e
	}
	line, e := json.Marshal(factoryRecord{payload, factoryDigest(payload)})
	if e != nil {
		return FactoryItem{}, e
	}
	line = append(line, '\n')
	if len(line) > factoryRecordLimit {
		return FactoryItem{}, fmt.Errorf("journal record exceeds 16 MiB")
	}
	// A record is written where the journal ends, so its offset is the store's
	// length before the write: the index records that, not the item.
	at := s.size
	n, e := s.write(line)
	if e == nil && n != len(line) {
		e = io.ErrShortWrite
	}
	if e == nil {
		e = s.sync()
	}
	if e != nil {
		s.unavailable = true
		s.attempt = line
		return FactoryItem{}, fmt.Errorf("%w: %v", ErrFactoryUnavailable, e)
	}
	s.size += int64(len(line))
	s.seq = p.Sequence
	s.items[i.ID] = factoryCopy(i)
	s.requests[request] = factoryRequestEntry{ItemID: p.ItemID, CommandHash: p.CommandHash, Version: p.Item.Version, Offset: at, Length: int64(len(line))}
	return factoryCopy(i), nil
}
