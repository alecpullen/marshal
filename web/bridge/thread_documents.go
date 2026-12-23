package bridge

// thread_documents.go is a thread's spec and plans. They live in the thread's
// own folder under documents/<id>/: v<n>.md holds each version's text and
// document.json its list entry. Every save is a new version; a removal takes
// the document off the list and leaves its versions on disk (T22).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

const (
	threadDocumentLimit     = 512 << 10 // one document, as the planner's plan limit
	threadDocumentTitleMax  = 200       // bytes
	threadDocumentsDirName  = "documents"
	threadDocumentEntryName = "document.json"
)

var (
	errThreadDocument        = errors.New("bridge: invalid thread document")
	errThreadDocumentUnknown = errors.New("bridge: unknown thread document")
	errThreadDocumentStale   = errors.New("bridge: the document changed since it was read")
)

// threadDocumentEntry is what document.json holds: the list entry plus whether
// the document was taken off the list.
type threadDocumentEntry struct {
	contract.ThreadDocument
	Removed bool `json:"removed,omitempty"`
}

func (s *threadStore) documentsRoot(threadID string) string {
	return filepath.Join(s.dir, threadID, threadDocumentsDirName)
}

func (s *threadStore) documentDir(threadID, docID string) string {
	return filepath.Join(s.documentsRoot(threadID), docID)
}

// validThreadDocumentID reports whether id is a safe single folder name.
func validThreadDocumentID(id string) bool {
	if id == "" || id == "." || id == ".." || len(id) > 128 {
		return false
	}
	if strings.ContainsAny(id, `/\`) {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// readDocumentEntryLocked reads one document's entry. A missing entry is
// errThreadDocumentUnknown.
func (s *threadStore) readDocumentEntryLocked(threadID, docID string) (threadDocumentEntry, error) {
	path := filepath.Join(s.documentDir(threadID, docID), threadDocumentEntryName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return threadDocumentEntry{}, errThreadDocumentUnknown
	}
	if err != nil {
		return threadDocumentEntry{}, fmt.Errorf("%w: read thread document: %v", ErrCoordinatorUnavailable, err)
	}
	var entry threadDocumentEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return threadDocumentEntry{}, fmt.Errorf("%w: decode thread document: %v", ErrCoordinatorUnavailable, err)
	}
	return entry, nil
}

// SaveDocument stores a new document (id "") or a new version of one. expected is the
// version the caller last read, 0 for a new document.
func (s *threadStore) SaveDocument(threadID, id string, kind contract.ThreadDocumentKind, title, text string, order, expected int) (contract.ThreadDocument, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[threadID]; !ok {
		return contract.ThreadDocument{}, errThreadNotFound
	}
	fail := func(format string, args ...any) (contract.ThreadDocument, error) {
		return contract.ThreadDocument{}, fmt.Errorf("%w: %s", errThreadDocument, fmt.Sprintf(format, args...))
	}
	if kind != contract.ThreadSpec && kind != contract.ThreadPlan {
		return fail("unknown kind %q", kind)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return fail("title is required")
	}
	if len(title) > threadDocumentTitleMax {
		return fail("title is longer than %d bytes", threadDocumentTitleMax)
	}
	if strings.TrimSpace(text) == "" {
		return fail("text is required")
	}
	if len(text) > threadDocumentLimit {
		return fail("text is longer than %d bytes", threadDocumentLimit)
	}
	if !utf8.ValidString(text) {
		return fail("text is not UTF-8")
	}
	if kind == contract.ThreadPlan && order < 1 {
		return fail("a plan needs an order of 1 or more")
	}
	if kind == contract.ThreadSpec {
		order = 0
	}

	existing, err := s.readDocumentsLocked(threadID)
	if err != nil {
		return contract.ThreadDocument{}, err
	}
	var current *threadDocumentEntry
	if id == "" {
		if expected != 0 {
			return contract.ThreadDocument{}, errThreadDocumentStale
		}
		if kind == contract.ThreadSpec {
			for i := range existing {
				if !existing[i].Removed && existing[i].Kind == contract.ThreadSpec {
					return fail("the thread already has a spec")
				}
			}
		}
	} else {
		if !validThreadDocumentID(id) {
			return contract.ThreadDocument{}, errThreadDocumentUnknown
		}
		for i := range existing {
			if existing[i].ID == id {
				if existing[i].Removed {
					return contract.ThreadDocument{}, errThreadDocumentUnknown
				}
				current = &existing[i]
				break
			}
		}
		if current == nil {
			return contract.ThreadDocument{}, errThreadDocumentUnknown
		}
		if expected != current.Version {
			return contract.ThreadDocument{}, errThreadDocumentStale
		}
		if kind == contract.ThreadSpec {
			for i := range existing {
				if existing[i].ID != id && !existing[i].Removed && existing[i].Kind == contract.ThreadSpec {
					return fail("the thread already has a spec")
				}
			}
		}
	}
	if kind == contract.ThreadPlan {
		for i := range existing {
			if existing[i].Removed || existing[i].Kind != contract.ThreadPlan || existing[i].ID == id {
				continue
			}
			if existing[i].Order == order {
				return fail("another plan already has order %d", order)
			}
		}
	}

	if id == "" {
		newID, idErr := coordinatorRandomID()
		if idErr != nil {
			return contract.ThreadDocument{}, idErr
		}
		id = newID
	}
	version := 1
	if current != nil {
		version = current.Version + 1
	}
	sum := sha256.Sum256([]byte(text))
	doc := contract.ThreadDocument{
		ID:      id,
		Kind:    kind,
		Title:   title,
		Order:   order,
		Version: version,
		Bytes:   len(text),
		SHA256:  hex.EncodeToString(sum[:]),
		SavedAt: s.now().UTC(),
	}
	if current != nil {
		doc.ItemID = current.ItemID
	}
	dir := s.documentDir(threadID, id)
	if err := os.MkdirAll(dir, coordinatorDirMode); err != nil {
		return contract.ThreadDocument{}, fmt.Errorf("%w: create thread document directory: %v", ErrCoordinatorUnavailable, err)
	}
	// Write the text first, then the entry: a crash between leaves a text no
	// entry names, and the next save of that version replaces it.
	textPath := filepath.Join(dir, fmt.Sprintf("v%d.md", version))
	if err := coordinatorWriteAtomic(textPath, []byte(text)); err != nil {
		return contract.ThreadDocument{}, err
	}
	entry := threadDocumentEntry{ThreadDocument: doc}
	data, err := json.Marshal(entry)
	if err != nil {
		return contract.ThreadDocument{}, fmt.Errorf("%w: encode thread document: %v", ErrCoordinatorUnavailable, err)
	}
	if err := coordinatorWriteAtomic(filepath.Join(dir, threadDocumentEntryName), data); err != nil {
		return contract.ThreadDocument{}, err
	}
	return doc, nil
}

// readDocumentsLocked reads every document entry of a thread, removed ones
// included.
func (s *threadStore) readDocumentsLocked(threadID string) ([]threadDocumentEntry, error) {
	root := s.documentsRoot(threadID)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []threadDocumentEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: read thread documents: %v", ErrCoordinatorUnavailable, err)
	}
	out := make([]threadDocumentEntry, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		path := filepath.Join(root, entry.Name(), threadDocumentEntryName)
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%w: read thread document: %v", ErrCoordinatorUnavailable, err)
		}
		var doc threadDocumentEntry
		if err := json.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("%w: decode thread document: %v", ErrCoordinatorUnavailable, err)
		}
		out = append(out, doc)
	}
	return out, nil
}

// Documents returns the thread's visible documents: the spec, then the plans
// in build order.
func (s *threadStore) Documents(threadID string) ([]contract.ThreadDocument, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[threadID]; !ok {
		return nil, errThreadNotFound
	}
	entries, err := s.readDocumentsLocked(threadID)
	if err != nil {
		return nil, err
	}
	out := make([]contract.ThreadDocument, 0, len(entries))
	for _, entry := range entries {
		if entry.Removed {
			continue
		}
		out = append(out, entry.ThreadDocument)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Kind == contract.ThreadSpec) != (out[j].Kind == contract.ThreadSpec) {
			return out[i].Kind == contract.ThreadSpec
		}
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Document reads one version; 0 is the newest.
func (s *threadStore) Document(threadID, id string, version int) (contract.ThreadDocument, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[threadID]; !ok {
		return contract.ThreadDocument{}, "", errThreadNotFound
	}
	if !validThreadDocumentID(id) {
		return contract.ThreadDocument{}, "", errThreadDocumentUnknown
	}
	entry, err := s.readDocumentEntryLocked(threadID, id)
	if err != nil {
		return contract.ThreadDocument{}, "", err
	}
	if version == 0 {
		version = entry.Version
	}
	if version < 1 || version > entry.Version {
		return contract.ThreadDocument{}, "", errThreadDocumentUnknown
	}
	textPath := filepath.Join(s.documentDir(threadID, id), fmt.Sprintf("v%d.md", version))
	data, err := os.ReadFile(textPath)
	if errors.Is(err, os.ErrNotExist) {
		return contract.ThreadDocument{}, "", errThreadDocumentUnknown
	}
	if err != nil {
		return contract.ThreadDocument{}, "", fmt.Errorf("%w: read thread document text: %v", ErrCoordinatorUnavailable, err)
	}
	doc := entry.ThreadDocument
	if version != doc.Version {
		sum := sha256.Sum256(data)
		doc.Version = version
		doc.Bytes = len(data)
		doc.SHA256 = hex.EncodeToString(sum[:])
	}
	return doc, string(data), nil
}

// RemoveDocument takes a document off the list. Its versions stay on disk.
func (s *threadStore) RemoveDocument(threadID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[threadID]; !ok {
		return errThreadNotFound
	}
	if !validThreadDocumentID(id) {
		return errThreadDocumentUnknown
	}
	entry, err := s.readDocumentEntryLocked(threadID, id)
	if err != nil {
		return err
	}
	if entry.Removed {
		return nil
	}
	entry.Removed = true
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("%w: encode thread document: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(filepath.Join(s.documentDir(threadID, id), threadDocumentEntryName), data)
}

// threadDocumentsList is GET /api/threads/{id}/documents.
func (s *Server) threadDocumentsList(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	docs, err := svc.store.Documents(r.PathValue("id"))
	if err != nil {
		writeThreadError(w, err)
		return
	}
	if docs == nil {
		docs = []contract.ThreadDocument{}
	}
	out := contract.ThreadDocuments{Documents: docs}
	if card := s.threadReadyViewFromStore(svc, r.PathValue("id")); card != nil {
		state := card.State
		out.Ready = &state
	}
	writeJSON(w, http.StatusOK, out)
}

// threadReadyViewFromStore answers the card's state for a thread id without
// needing its record.
func (s *Server) threadReadyViewFromStore(svc *threadService, threadID string) *contract.ThreadReady {
	rec, err := svc.store.Get(threadID)
	if err != nil {
		return nil
	}
	return s.threadReadyView(rec)
}

// threadDocumentGet is GET /api/threads/{id}/documents/{document}, with
// ?version= for an earlier version.
func (s *Server) threadDocumentGet(w http.ResponseWriter, r *http.Request) {
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	version := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("version")); raw != "" {
		parsed, perr := strconv.Atoi(raw)
		if perr != nil || parsed < 0 {
			writeThreadError(w, fmt.Errorf("%w: version must be a number", errThreadDocument))
			return
		}
		version = parsed
	}
	doc, text, err := svc.store.Document(r.PathValue("id"), r.PathValue("document"), version)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, contract.ThreadDocumentText{Document: doc, Text: text})
}
