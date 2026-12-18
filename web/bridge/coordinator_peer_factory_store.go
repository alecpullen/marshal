package bridge

// coordinator_peer_factory_store.go is the worker host's durable receipts for
// the factory family of the peer interface (multi-host factory design H4).
//
// It is a store beside the coordinator peer store and follows the same rules:
// one JSON document under the daemon's state directory, written atomically
// through a fsynced temporary file renamed into place, 0600 inside a 0700
// directory. The document is private for the same reason the peer store is: a
// readable file must not yield the work one home started on this host.
//
// Each receipt is keyed by (origin, item, effect) and carries the fingerprint
// of the request's payload. A receipt is written before the operation has any
// side effect, so a repeated or reconciled request reads the receipt the first
// one wrote rather than running the operation a second time, and a changed
// payload under one key is a conflict. A document this build cannot read is
// unavailable, never empty: an empty receipt set would let a retried request
// run the operation twice.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

const (
	// coordinatorPeerFactoryStateSubpath is where the factory family keeps its
	// receipts, beside the coordinator peer store under the state directory.
	coordinatorPeerFactoryStateSubpath = "coordinator/peers-factory/v1"
	coordinatorPeerFactoryDocumentName = "factory.json"
	coordinatorPeerFactoryVersion      = 1
	// coordinatorPeerFactoryDocumentLimit bounds the document this build will
	// read and is the bound a mutation is refused at.
	coordinatorPeerFactoryDocumentLimit = 4 << 20
	coordinatorPeerFactoryIDLimit       = coordinatorPeerIDLimit
	coordinatorPeerFactoryFileMode      = coordinatorPeerFileMode
	coordinatorPeerFactoryDirMode       = coordinatorPeerDirMode
)

// coordinatorPeerFactoryReceiptRecord is one receipt as the host holds it: the
// answer, and the fingerprint of the payload it answers.
type coordinatorPeerFactoryReceiptRecord struct {
	Receipt     contract.CoordinatorPeerFactoryReceipt `json:"receipt"`
	Fingerprint string                                 `json:"fingerprint"`
	// PriorState is the state the receipt stood in before a revocation marked
	// it revoked, so a finished operation and one a revocation stopped stay
	// distinguishable on disk.
	PriorState string `json:"priorState,omitempty"`
}

// coordinatorPeerFactoryDocument is the store's file.
type coordinatorPeerFactoryDocument struct {
	Version  int                                   `json:"version"`
	Receipts []coordinatorPeerFactoryReceiptRecord `json:"receipts,omitempty"`
}

// coordinatorPeerFactoryStore owns the factory family's receipts on disk. Every
// mutation is serialized under one mutex and is durable before it is observable
// in memory.
type coordinatorPeerFactoryStore struct {
	dir  string
	path string
	now  func() time.Time

	mu       sync.Mutex
	receipts map[string]coordinatorPeerFactoryReceiptRecord
	closed   bool
}

// openCoordinatorPeerFactoryStore opens or creates the store in dir. A missing
// directory and document are an empty store; a document this build cannot read
// is unavailable at every later call, never silently replaced.
func openCoordinatorPeerFactoryStore(dir string, now func() time.Time) (*coordinatorPeerFactoryStore, error) {
	if now == nil {
		now = time.Now
	}
	s := &coordinatorPeerFactoryStore{
		dir:      dir,
		path:     filepath.Join(dir, coordinatorPeerFactoryDocumentName),
		now:      now,
		receipts: map[string]coordinatorPeerFactoryReceiptRecord{},
	}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read coordinator factory receipts: %v", ErrCoordinatorUnavailable, err)
	}
	if len(data) > coordinatorPeerFactoryDocumentLimit {
		return nil, fmt.Errorf("%w: coordinator factory document exceeds %d bytes", ErrCoordinatorUnavailable, coordinatorPeerFactoryDocumentLimit)
	}
	var doc coordinatorPeerFactoryDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: decode coordinator factory receipts: %v", ErrCoordinatorUnavailable, err)
	}
	if doc.Version > coordinatorPeerFactoryVersion {
		return nil, fmt.Errorf("%w: coordinator factory document version %d is newer than %d", ErrCoordinatorUnavailable, doc.Version, coordinatorPeerFactoryVersion)
	}
	if doc.Version < 1 {
		return s, nil
	}
	for _, rec := range doc.Receipts {
		key, err := coordinatorPeerFactoryKey(rec.Receipt.Origin, rec.Receipt.ItemID, rec.Receipt.EffectID, rec.Receipt.Operation)
		if err != nil {
			return nil, fmt.Errorf("%w: coordinator factory receipt with no identity", ErrCoordinatorUnavailable)
		}
		if _, dup := s.receipts[key]; dup {
			return nil, fmt.Errorf("%w: coordinator factory receipt %s appears twice", ErrCoordinatorUnavailable, key)
		}
		s.receipts[key] = rec
	}
	return s, nil
}

// Close is idempotent. The store holds no open file, so this only marks it
// unreadable; what is already durable stays on disk.
func (s *coordinatorPeerFactoryStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return nil
}

func (s *coordinatorPeerFactoryStore) writable() error {
	if s == nil || s.closed {
		return ErrCoordinatorUnavailable
	}
	return nil
}

// coordinatorPeerFactoryKey is one factory operation's key: the origin instance,
// the home's item identity, the home's effect identity and the operation. The
// origin is part of the key on purpose: two homes may reuse one item ID and one
// effect ID, and each of them is a different operation on this host, with its
// own receipt and its own worker. The operation is named too, so a bundle
// uploaded for one effect is not the receipt of that effect's spawn.
func coordinatorPeerFactoryKey(origin, itemID, effectID, operation string) (string, error) {
	origin = strings.TrimSpace(origin)
	itemID = strings.TrimSpace(itemID)
	effectID = strings.TrimSpace(effectID)
	operation = strings.TrimSpace(operation)
	for _, field := range []string{origin, itemID, effectID} {
		if !validCoordinatorRequestID(field) || len(field) > coordinatorPeerFactoryIDLimit {
			return "", fmt.Errorf("%w: a factory operation needs an origin, an item and an effect identity", ErrCoordinatorInput)
		}
	}
	if operation == "" {
		return "", fmt.Errorf("%w: a factory operation names its operation", ErrCoordinatorInput)
	}
	return strings.Join([]string{origin, itemID, effectID, operation}, "\x00"), nil
}

// coordinatorPeerFactoryFingerprint is the canonical identity of one factory
// operation's content. The key is (origin, item, effect); this is what that key
// must have been used for, so a request that reuses it with different content
// is refused rather than silently accepted as the first one.
func coordinatorPeerFactoryFingerprint(req contract.CoordinatorPeerFactoryRequest) string {
	payload, _ := json.Marshal(struct {
		ProjectID string          `json:"projectId"`
		Operation string          `json:"operation"`
		ItemID    string          `json:"itemId"`
		EffectID  string          `json:"effectId,omitempty"`
		Item      json.RawMessage `json:"item,omitempty"`
		Payload   json.RawMessage `json:"payload,omitempty"`
	}{req.ProjectID, req.Operation, req.ItemID, req.EffectID, req.Item, req.Payload})
	return coordinatorDigestBytes(payload)
}

// Receipt returns one factory receipt as the store holds it.
func (s *coordinatorPeerFactoryStore) Receipt(origin, itemID, effectID, operation string) (coordinatorPeerFactoryReceiptRecord, bool, error) {
	key, err := coordinatorPeerFactoryKey(origin, itemID, effectID, operation)
	if err != nil {
		return coordinatorPeerFactoryReceiptRecord{}, false, err
	}
	if s == nil {
		return coordinatorPeerFactoryReceiptRecord{}, false, ErrCoordinatorUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return coordinatorPeerFactoryReceiptRecord{}, false, ErrCoordinatorUnavailable
	}
	rec, held := s.receipts[key]
	return rec, held, nil
}

// BeginReceipt persists one factory receipt before its operation has any side
// effect, and reports whether this call created it.
//
// A key that already has a receipt is the same operation: the same fingerprint
// answers the receipt the first request wrote — the same state and the same
// result — and a different one is a conflict, because the key would then name
// two different operations.
func (s *coordinatorPeerFactoryStore) BeginReceipt(rec coordinatorPeerFactoryReceiptRecord, fingerprint string) (coordinatorPeerFactoryReceiptRecord, bool, error) {
	key, err := coordinatorPeerFactoryKey(rec.Receipt.Origin, rec.Receipt.ItemID, rec.Receipt.EffectID, rec.Receipt.Operation)
	if err != nil {
		return coordinatorPeerFactoryReceiptRecord{}, false, err
	}
	if s == nil {
		return coordinatorPeerFactoryReceiptRecord{}, false, ErrCoordinatorUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return coordinatorPeerFactoryReceiptRecord{}, false, err
	}
	if existing, held := s.receipts[key]; held {
		if existing.Fingerprint != fingerprint {
			return existing, false, ErrCoordinatorConflict
		}
		return existing, false, nil
	}
	rec.Fingerprint = fingerprint
	if err := s.persistLocked(func(doc *coordinatorPeerFactoryDocument) bool {
		doc.Receipts = append(doc.Receipts, rec)
		return true
	}); err != nil {
		return coordinatorPeerFactoryReceiptRecord{}, false, err
	}
	s.receipts[key] = rec
	return rec, true, nil
}

// UpdateReceipt applies mutate to one factory receipt and writes it atomically.
// mutate reports whether it changed anything, so an observation that learned
// nothing new costs no disk write.
func (s *coordinatorPeerFactoryStore) UpdateReceipt(origin, itemID, effectID, operation string, mutate func(*coordinatorPeerFactoryReceiptRecord) bool) (coordinatorPeerFactoryReceiptRecord, error) {
	key, err := coordinatorPeerFactoryKey(origin, itemID, effectID, operation)
	if err != nil {
		return coordinatorPeerFactoryReceiptRecord{}, err
	}
	if s == nil {
		return coordinatorPeerFactoryReceiptRecord{}, ErrCoordinatorUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return coordinatorPeerFactoryReceiptRecord{}, err
	}
	rec, held := s.receipts[key]
	if !held {
		return coordinatorPeerFactoryReceiptRecord{}, ErrCoordinatorNotFound
	}
	previous := rec
	if mutate != nil && !mutate(&rec) {
		return previous, nil
	}
	rec.Receipt.UpdatedAt = s.now().UTC()
	if err := s.persistLocked(func(doc *coordinatorPeerFactoryDocument) bool {
		for n := range doc.Receipts {
			if sameFactoryReceipt(doc.Receipts[n].Receipt, origin, itemID, effectID, operation) {
				doc.Receipts[n] = rec
				return true
			}
		}
		doc.Receipts = append(doc.Receipts, rec)
		return true
	}); err != nil {
		return previous, err
	}
	s.receipts[key] = rec
	return rec, nil
}

// sameFactoryReceipt reports whether one stored receipt is the key's.
func sameFactoryReceipt(rec contract.CoordinatorPeerFactoryReceipt, origin, itemID, effectID, operation string) bool {
	return rec.Origin == origin && rec.ItemID == itemID && rec.EffectID == effectID && rec.Operation == operation
}

// Revoke marks every receipt one origin holds for one project revoked, and
// reports them. The origin's workers for that project are stopped by the caller;
// revoking a grant is what the receipts say revoked (design H4, decision 5).
func (s *coordinatorPeerFactoryStore) Revoke(origin, projectID string) ([]coordinatorPeerFactoryReceiptRecord, error) {
	origin = strings.TrimSpace(origin)
	projectID = strings.TrimSpace(projectID)
	if s == nil {
		return nil, ErrCoordinatorUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return nil, err
	}
	now := s.now().UTC()
	var revoked []coordinatorPeerFactoryReceiptRecord
	changed := map[string]coordinatorPeerFactoryReceiptRecord{}
	for key, rec := range s.receipts {
		if rec.Receipt.Origin != origin || rec.Receipt.ProjectID != projectID || rec.Receipt.Revoked {
			continue
		}
		// The state the receipt stood in is kept beside Revoked, so a
		// finished operation stays distinguishable from one a revocation
		// stopped.
		if rec.PriorState == "" {
			rec.PriorState = rec.Receipt.State
		}
		rec.Receipt.Revoked = true
		rec.Receipt.State = contract.CoordinatorPeerFactoryRevoked
		rec.Receipt.UpdatedAt = now
		changed[key] = rec
		revoked = append(revoked, rec)
	}
	if len(revoked) == 0 {
		return nil, nil
	}
	if err := s.persistLocked(func(doc *coordinatorPeerFactoryDocument) bool {
		// The document written carries the mutated records, not the ones the
		// store held before: the copies above are the ones that are durable.
		for n := range doc.Receipts {
			rec := doc.Receipts[n].Receipt
			if !sameFactoryProject(rec, origin, projectID) {
				continue
			}
			key, err := coordinatorPeerFactoryKey(rec.Origin, rec.ItemID, rec.EffectID, rec.Operation)
			if err != nil {
				continue
			}
			if updated, ok := changed[key]; ok {
				doc.Receipts[n] = updated
			}
		}
		return true
	}); err != nil {
		return nil, err
	}
	for key, rec := range changed {
		s.receipts[key] = rec
	}
	sort.Slice(revoked, func(i, j int) bool {
		if revoked[i].Receipt.ItemID != revoked[j].Receipt.ItemID {
			return revoked[i].Receipt.ItemID < revoked[j].Receipt.ItemID
		}
		return revoked[i].Receipt.EffectID < revoked[j].Receipt.EffectID
	})
	return revoked, nil
}

// Items answers the item IDs one origin holds receipts for in one project, so a
// revocation sweep is scoped by the grant's project: a worker this host started
// has its receipt written before the spawn's side effect, so the receipt names
// the project its item belongs to even when the receipt never recorded the
// worker itself.
func (s *coordinatorPeerFactoryStore) Items(origin, projectID string) map[string]bool {
	origin, projectID = strings.TrimSpace(origin), strings.TrimSpace(projectID)
	items := map[string]bool{}
	if s == nil {
		return items
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return items
	}
	for _, rec := range s.receipts {
		if rec.Receipt.Origin == origin && rec.Receipt.ProjectID == projectID {
			items[rec.Receipt.ItemID] = true
		}
	}
	return items
}

// sameFactoryProject reports whether one stored receipt belongs to a project's
// origin.
func sameFactoryProject(rec contract.CoordinatorPeerFactoryReceipt, origin, projectID string) bool {
	return rec.Origin == origin && rec.ProjectID == projectID
}

// persistLocked writes the document with mutate applied, atomically.
func (s *coordinatorPeerFactoryStore) persistLocked(mutate func(doc *coordinatorPeerFactoryDocument) bool) error {
	doc := coordinatorPeerFactoryDocument{
		Version:  coordinatorPeerFactoryVersion,
		Receipts: make([]coordinatorPeerFactoryReceiptRecord, 0, len(s.receipts)+1),
	}
	for _, rec := range s.receipts {
		doc.Receipts = append(doc.Receipts, rec)
	}
	sort.Slice(doc.Receipts, func(i, j int) bool {
		a, b := doc.Receipts[i].Receipt, doc.Receipts[j].Receipt
		return a.Origin+"\x00"+a.ItemID+"\x00"+a.EffectID+"\x00"+a.Operation < b.Origin+"\x00"+b.ItemID+"\x00"+b.EffectID+"\x00"+b.Operation
	})
	if !mutate(&doc) {
		return nil
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("%w: encode coordinator factory receipts: %v", ErrCoordinatorUnavailable, err)
	}
	if len(data) > coordinatorPeerFactoryDocumentLimit {
		// Refuse the mutation rather than write a document this build could no
		// longer read: the store keeps serving what it has.
		return ErrCoordinatorTooLarge
	}
	if err := os.MkdirAll(s.dir, coordinatorPeerFactoryDirMode); err != nil {
		return fmt.Errorf("%w: create coordinator factory directory: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(s.path, data)
}
