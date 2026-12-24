package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
)

// The backlog API is the Studio's ranked list of work that is not a plan yet:
// add, read, edit, move, delete and start, all scoped to a registered project.
// It sits on the same /api mux as the factory and working-draft routes a start
// reaches, so the existing authentication covers it and there is no second auth
// path to get wrong.
//
// Nothing the browser sends is trusted as an identity. A by-ID route reads the
// entry first and takes the project from it, never from a query or body, and a
// start creates its draft in the entry's own project.
//
// The store is its own journal with its own ownership lock, opened beside the
// working drafts (workingDraftSetup): an unreadable backlog cannot make drafts
// or items unreadable. A store that cannot be opened is not omitted — the routes
// stay registered and answer 503, so a client sees an unavailable store rather
// than a missing feature.

const (
	// backlogStateSubpath is where the store lives, beside the factory journal's
	// and the working drafts' own state.
	backlogStateSubpath = "factory/backlog/v1"
	// backlogEnvelopeLimit bounds one backlog request body. An entry is small
	// (64 KiB of notes), so the factory's 2 MiB request limit is generous.
	backlogEnvelopeLimit = factoryRequestLimit
)

// errBacklogInput is a request this API refuses before it reaches the store:
// malformed JSON, an unknown field, trailing bytes or a missing value.
var errBacklogInput = errors.New("invalid backlog request")

// errBacklogTooLarge is a body past backlogEnvelopeLimit. It is separate from
// errBacklogInput because the status differs (413).
var errBacklogTooLarge = errors.New("backlog request body too large")

// backlogVersionBody is the body of the two actions that carry no content: a
// delete and a start. Both name the request, so a lost response is replayed, and
// the version the caller saw, so a stale one is refused.
type backlogVersionBody struct {
	RequestID       string `json:"requestId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}

// backlogSetup opens the backlog store beside the working drafts, under the
// fleet's state directory, and registers its routes. workingDraftSetup calls it:
// the two stores share that directory and a daemon that serves one serves both.
//
// A store that cannot be opened leaves the routes registered and answering 503.
// The store lives as long as the routes do — the server, and so the daemon's
// process — because a start reads and writes the working drafts through it, and
// every mutation is synced to its journal before it is acknowledged.
func (s *Server) backlogSetup(f *Fleet, drafts *WorkingDraftStore) {
	store, err := OpenBacklogStore(filepath.Join(f.stateDir, backlogStateSubpath), nil)
	if err != nil {
		s.backlogRoutes(nil, drafts)
		return
	}
	s.backlogRoutes(store, drafts)
	// The entries follow their work from here on: the factory controller's item
	// observer corrects a started entry whenever its item moves, and this first
	// pass repairs whatever moved while no bridge was running (decisions 1 and
	// 5). A failed pass is not propagated: an entry left behind is repaired by
	// the next item change or the next start, which is what reconciling means.
	follow := newBacklogReconciler(store, drafts, f.backlogItem, f.backlogItems, nil)
	f.setBacklog(store, follow)
	if err := follow.Reconcile(); err != nil {
		// The pass has three jobs now — adopt, follow and file — and a filing
		// refusal is the one a person cannot otherwise see: it leaves no entry
		// to notice the absence of, so it is logged rather than dropped
		// (design §5). The next item change or the next start retries it.
		slog.Default().Warn("webbridge: reconcile the backlog at start-up", "err", err)
	}
}

// backlogRoutes registers spec §7.1's backlog routes. store is nil when it could
// not be opened, which the handlers report as unavailable; drafts is the working
// draft store a start makes its draft in, and nil when that store is unavailable
// too.
func (s *Server) backlogRoutes(store *BacklogStore, drafts *WorkingDraftStore) {
	s.mux.HandleFunc("GET /api/factory/backlog", func(w http.ResponseWriter, r *http.Request) {
		s.backlogList(w, r, store)
	})
	s.mux.HandleFunc("POST /api/factory/backlog", func(w http.ResponseWriter, r *http.Request) {
		s.backlogCreate(w, r, store)
	})
	// Review notes are literal paths beside the entry routes, so they win over
	// {id} and a note's id can never be mistaken for the word "notes".
	s.mux.HandleFunc("GET /api/factory/backlog/notes", func(w http.ResponseWriter, r *http.Request) {
		s.backlogNotesList(w, r, store)
	})
	s.mux.HandleFunc("POST /api/factory/backlog/notes/close", func(w http.ResponseWriter, r *http.Request) {
		s.backlogNotesClose(w, r, store)
	})
	s.mux.HandleFunc("POST /api/factory/backlog/notes/keep", func(w http.ResponseWriter, r *http.Request) {
		s.backlogNotesKeep(w, r, store)
	})
	s.mux.HandleFunc("GET /api/factory/backlog/check", func(w http.ResponseWriter, r *http.Request) {
		s.backlogCheckStatus(w, r, store)
	})
	s.mux.HandleFunc("GET /api/factory/backlog/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.backlogGet(w, r, store)
	})
	s.mux.HandleFunc("PUT /api/factory/backlog/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.backlogUpdate(w, r, store)
	})
	s.mux.HandleFunc("DELETE /api/factory/backlog/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.backlogDelete(w, r, store)
	})
	s.mux.HandleFunc("POST /api/factory/backlog/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		s.backlogStart(w, r, store, drafts)
	})
}

// backlogWriteError maps a backlog error onto the statuses the client
// distinguishes, as the working drafts' routes map theirs: validation, not
// found, conflict (a stale version or a used request id), unavailable, and a
// body past the envelope limit. A conflict carries the entry as stored now, when
// the caller can still see it.
func backlogWriteError(w http.ResponseWriter, err error, entry *BacklogEntry) {
	status, code := http.StatusBadRequest, "invalid_input"
	switch {
	case errors.Is(err, ErrFactoryNotFound):
		status, code = http.StatusNotFound, "not_found"
	case errors.Is(err, ErrFactoryConflict), errors.Is(err, ErrWorkingDraftConflict):
		status, code = http.StatusConflict, "conflict"
	case errors.Is(err, ErrFactoryUnavailable),
		errors.Is(err, ErrFactoryLocked),
		errors.Is(err, ErrFactoryCorrupt),
		errors.Is(err, ErrWorkingDraftUnavailable):
		status, code = http.StatusServiceUnavailable, "unavailable"
	case errors.Is(err, errBacklogTooLarge):
		status, code = http.StatusRequestEntityTooLarge, "too_large"
	}
	body := map[string]any{"error": err.Error(), "code": code}
	if entry != nil {
		body["entry"] = *entry
	}
	writeJSON(w, status, body)
}

// backlogDecode reads one request body strictly: unknown fields and trailing
// JSON are refused, and an oversized body is a 413 rather than a validation
// error. It mirrors the working drafts' decoder.
func backlogDecode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, backlogEnvelopeLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			backlogWriteError(w, fmt.Errorf("%w: body exceeds 2 MiB", errBacklogTooLarge), nil)
			return false
		}
		backlogWriteError(w, fmt.Errorf("%w: malformed JSON", errBacklogInput), nil)
		return false
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		backlogWriteError(w, fmt.Errorf("%w: trailing JSON", errBacklogInput), nil)
		return false
	}
	return true
}

// backlogScope refuses a project root the fleet does not have registered,
// through the working drafts' own check: one project lookup, so both stores
// refuse exactly the same roots.
func (s *Server) backlogScope(root string) error {
	err := s.workingDraftScope(root)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrWorkingDraftNotFound):
		return fmt.Errorf("%w: project is not registered", ErrFactoryNotFound)
	default:
		return fmt.Errorf("%w: no project scope", ErrFactoryUnavailable)
	}
}

// backlogLoad reads one entry and requires its stored project to be registered.
// The entry's own root is the only scope a by-ID route uses.
func (s *Server) backlogLoad(w http.ResponseWriter, store *BacklogStore, id string) (BacklogEntry, bool) {
	entry, err := store.Get(id)
	if err != nil {
		backlogWriteError(w, err, nil)
		return BacklogEntry{}, false
	}
	if err := s.backlogScope(entry.ProjectRoot); err != nil {
		backlogWriteError(w, err, nil)
		return BacklogEntry{}, false
	}
	return entry, true
}

// backlogCurrent is the entry a 409 body may carry: the stored state, or nil
// when it cannot be read or its project is no longer registered.
func (s *Server) backlogCurrent(store *BacklogStore, id string) *BacklogEntry {
	if store == nil {
		return nil
	}
	entry, err := store.Get(id)
	if err != nil || s.backlogScope(entry.ProjectRoot) != nil {
		return nil
	}
	return &entry
}

// backlogCreate stores a new entry for a registered project. The source is the
// person's: the HTTP surface is the Studio's, and a client's source is recorded
// only by the MCP tools that serve one.
func (s *Server) backlogCreate(w http.ResponseWriter, r *http.Request, store *BacklogStore) {
	if store == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	var body BacklogEntryCreate
	if !backlogDecode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.ProjectRoot) == "" {
		backlogWriteError(w, fmt.Errorf("%w: projectRoot required", errBacklogInput), nil)
		return
	}
	if err := s.backlogScope(body.ProjectRoot); err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	entry, err := store.Create(body, BacklogSource{Kind: backlogSourcePerson})
	if err != nil {
		// A create has no entry to show: the stored one may belong to another
		// project, and a reused request ID names no entry the caller may see.
		backlogWriteError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"entry": entry})
}

// backlogList returns one registered project's entries in rank order, without
// tombstones. Its optional kind picks the list: written (the backlog a person
// wrote), notes (the review notes the factory filed), or all (the default, so
// an older client sees what it did).
func (s *Server) backlogList(w http.ResponseWriter, r *http.Request, store *BacklogStore) {
	if store == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	root := strings.TrimSpace(r.URL.Query().Get("project"))
	if root == "" {
		backlogWriteError(w, fmt.Errorf("%w: project required", errBacklogInput), nil)
		return
	}
	if err := s.backlogScope(root); err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	switch kind {
	case "", "all":
		kind = "all"
	case "written", "notes":
	default:
		backlogWriteError(w, fmt.Errorf("%w: kind %q is not one of written, notes, all", errBacklogInput, kind), nil)
		return
	}
	entries, err := store.List(root)
	if err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	if kind != "all" {
		filtered := make([]BacklogEntry, 0, len(entries))
		for _, entry := range entries {
			if (kind == "notes") == backlogIsNote(entry) {
				filtered = append(filtered, entry)
			}
		}
		entries = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

// backlogNotesList answers one page of a registered project's review notes,
// grouped by area of the code. The parameters are project, area, severity, q,
// state, after, limit, path (one file), collapse (1 makes notes that say the
// same about a file one row) and group (file keeps each file's rows together);
// an absent state means open.
func (s *Server) backlogNotesList(w http.ResponseWriter, r *http.Request, store *BacklogStore) {
	if store == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	query := r.URL.Query()
	root := strings.TrimSpace(query.Get("project"))
	if root == "" {
		backlogWriteError(w, fmt.Errorf("%w: project required", errBacklogInput), nil)
		return
	}
	if err := s.backlogScope(root); err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	q := backlogNotesQuery{
		Area:     strings.TrimSpace(query.Get("area")),
		Severity: strings.TrimSpace(query.Get("severity")),
		Text:     query.Get("q"),
		State:    strings.TrimSpace(query.Get("state")),
		After:    strings.TrimSpace(query.Get("after")),
		Path:     query.Get("path"),
		Collapse: query.Get("collapse") == "1",
		ByFile:   query.Get("group") == "file",
	}
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			backlogWriteError(w, fmt.Errorf("%w: limit %q is not a number", errBacklogInput, raw), nil)
			return
		}
		// An explicit limit must be in range: zero is not the absent sentinel
		// here, so it is refused rather than read as the default page.
		if limit < 1 || limit > backlogNotesMaxLimit {
			backlogWriteError(w, fmt.Errorf("%w: limit %d is not between 1 and %d", errBacklogInput, limit, backlogNotesMaxLimit), nil)
			return
		}
		q.Limit = limit
	}
	entries, err := store.List(root)
	if err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	page, err := backlogNotesPage(entries, q)
	if err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// backlogNotesClose drops up to 500 open review notes of one registered
// project for one reason. Each update's request ID is the body's, a colon and
// the entry's id, so a repeat replays what it already closed and finishes what
// a failure left.
func (s *Server) backlogNotesClose(w http.ResponseWriter, r *http.Request, store *BacklogStore) {
	if store == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	var body BacklogNotesClose
	if !backlogDecode(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.RequestID) == "" {
		backlogWriteError(w, fmt.Errorf("%w: requestId required", errBacklogInput), nil)
		return
	}
	root := strings.TrimSpace(body.ProjectRoot)
	if root == "" {
		backlogWriteError(w, fmt.Errorf("%w: projectRoot required", errBacklogInput), nil)
		return
	}
	if err := s.backlogScope(root); err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	if len(body.IDs) > backlogNotesCloseLimit {
		backlogWriteError(w, fmt.Errorf("%w: at most %d notes may be closed at once", errBacklogInput, backlogNotesCloseLimit), nil)
		return
	}
	reason := strings.TrimSpace(body.Reason)
	answer := BacklogNotesClosed{Closed: []string{}, Skipped: []string{}}
	for _, id := range body.IDs {
		closed, err := s.backlogNoteClose(store, root, body.RequestID, reason, id)
		if err != nil {
			backlogWriteError(w, err, nil)
			return
		}
		if closed {
			answer.Closed = append(answer.Closed, id)
		} else {
			answer.Skipped = append(answer.Skipped, id)
		}
	}
	writeJSON(w, http.StatusOK, answer)
}

// backlogNotesKeep marks the check's suggestions on up to 500 open review notes
// refused and leaves the notes open. A refused suggestion is not made again.
// It takes the close route's body and answer, without a reason. Unlike close,
// nothing is journalled under the request ID: keeping a note is idempotent
// because a suggestion already judged refused is simply skipped on a repeat.
func (s *Server) backlogNotesKeep(w http.ResponseWriter, r *http.Request, store *BacklogStore) {
	if store == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	var body BacklogNotesClose
	if !backlogDecode(w, r, &body) {
		return
	}
	root := strings.TrimSpace(body.ProjectRoot)
	if root == "" {
		backlogWriteError(w, fmt.Errorf("%w: projectRoot required", errBacklogInput), nil)
		return
	}
	if err := s.backlogScope(root); err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	if len(body.IDs) > backlogNotesCloseLimit {
		backlogWriteError(w, fmt.Errorf("%w: at most %d notes may be kept at once", errBacklogInput, backlogNotesCloseLimit), nil)
		return
	}
	answer := BacklogNotesClosed{Closed: []string{}, Skipped: []string{}}
	for _, id := range body.IDs {
		kept, err := s.backlogNoteKeep(store, root, id)
		if err != nil {
			backlogWriteError(w, err, nil)
			return
		}
		if kept {
			answer.Closed = append(answer.Closed, id)
		} else {
			answer.Skipped = append(answer.Skipped, id)
		}
	}
	writeJSON(w, http.StatusOK, answer)
}

// backlogNoteKeep refuses one open review note's suggestion, if it has one, and
// reports whether it did.
func (s *Server) backlogNoteKeep(store *BacklogStore, root, id string) (bool, error) {
	entry, err := store.Get(id)
	if err != nil {
		if errors.Is(err, ErrFactoryNotFound) {
			return false, nil
		}
		return false, err
	}
	if entry.ProjectRoot != root || !backlogIsNote(entry) || entry.State != backlogOpen {
		return false, nil
	}
	if entry.Check == nil || entry.Check.Judged != "" ||
		entry.Check.Answer == backlogCheckAnswerStill || entry.Check.Answer == backlogCheckAnswerUnsure {
		return false, nil
	}
	check := *entry.Check
	check.Judged = backlogCheckJudgedRefused
	_, err = store.RecordCheck(id, entry.Version, check, false)
	if errors.Is(err, ErrFactoryConflict) {
		// The entry moved since it was read: try once more against what it is
		// now.
		fresh, e := store.Get(id)
		if e != nil {
			if errors.Is(e, ErrFactoryNotFound) {
				return false, nil
			}
			return false, e
		}
		if fresh.ProjectRoot != root || !backlogIsNote(fresh) || fresh.State != backlogOpen ||
			fresh.Check == nil || fresh.Check.Judged != "" ||
			fresh.Check.Answer == backlogCheckAnswerStill || fresh.Check.Answer == backlogCheckAnswerUnsure {
			return false, nil
		}
		check = *fresh.Check
		check.Judged = backlogCheckJudgedRefused
		if _, err = store.RecordCheck(id, fresh.Version, check, false); err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// backlogNoteClose drops one review note for one close request's reason. It
// reports whether the note is now dropped: false when the id is missing, in
// another project, not a review note or not open — except that a note this same
// request already closed counts as closed. A stale version is read again once.
func (s *Server) backlogNoteClose(store *BacklogStore, root, requestID, reason, id string) (bool, error) {
	entry, err := store.Get(id)
	if err != nil {
		if errors.Is(err, ErrFactoryNotFound) {
			return false, nil
		}
		return false, err
	}
	if entry.ProjectRoot != root || !backlogIsNote(entry) {
		return false, nil
	}
	reqID := requestID + ":" + id
	if entry.State != backlogOpen {
		// A repeat of the same request closed it already; anything else left the
		// note alone.
		return store.requestedFor(reqID, id), nil
	}
	update := BacklogEntryUpdate{RequestID: reqID, ExpectedVersion: entry.Version, State: backlogDropped, Note: &reason}
	dropped, err := store.Update(id, update)
	if errors.Is(err, ErrFactoryConflict) {
		// The entry moved since it was read: read it again once and close it if
		// it is still an open note this request may close.
		fresh, e := store.Get(id)
		if e != nil {
			if errors.Is(e, ErrFactoryNotFound) {
				return false, nil
			}
			return false, e
		}
		if fresh.ProjectRoot != root || !backlogIsNote(fresh) {
			return false, nil
		}
		if fresh.State != backlogOpen {
			return store.requestedFor(reqID, id), nil
		}
		update.ExpectedVersion = fresh.Version
		dropped, err = store.Update(id, update)
		if errors.Is(err, ErrFactoryConflict) {
			return false, nil
		}
	}
	if err != nil {
		return false, err
	}
	return dropped.State == backlogDropped, nil
}

// backlogGet returns one entry's current state, including a deleted tombstone so
// a client can compare its own copy with the recorded deletion.
func (s *Server) backlogGet(w http.ResponseWriter, r *http.Request, store *BacklogStore) {
	if store == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	entry, ok := s.backlogLoad(w, store, r.PathValue("id"))
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
}

// backlogUpdate conditionally applies one edit: the fields given, the state
// change (open or dropped only), and a move beside a neighbour.
func (s *Server) backlogUpdate(w http.ResponseWriter, r *http.Request, store *BacklogStore) {
	if store == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	id := r.PathValue("id")
	var body BacklogEntryUpdate
	if !backlogDecode(w, r, &body) {
		return
	}
	if _, ok := s.backlogLoad(w, store, id); !ok {
		return
	}
	entry, err := store.Update(id, body)
	if err != nil {
		backlogWriteError(w, err, s.backlogCurrent(store, id))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
}

// backlogDelete records a tombstone for one entry.
func (s *Server) backlogDelete(w http.ResponseWriter, r *http.Request, store *BacklogStore) {
	if store == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	id := r.PathValue("id")
	var body backlogVersionBody
	if !backlogDecode(w, r, &body) {
		return
	}
	if _, ok := s.backlogLoad(w, store, id); !ok {
		return
	}
	entry, err := store.Delete(id, body.RequestID, body.ExpectedVersion)
	if err != nil {
		backlogWriteError(w, err, s.backlogCurrent(store, id))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": entry})
}

// backlogStart starts one open entry: it creates the working draft the entry
// becomes, records the start with that draft's id, and answers both.
//
// The draft's request ID is derived from the start request's, so the two records
// share one identity: a start whose response was lost is replayed by creating the
// same draft again — the draft store replays it too — and re-recording the start,
// which writes neither a second draft nor a second start record.
func (s *Server) backlogStart(w http.ResponseWriter, r *http.Request, store *BacklogStore, drafts *WorkingDraftStore) {
	if store == nil || drafts == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	id := r.PathValue("id")
	var body backlogVersionBody
	if !backlogDecode(w, r, &body) {
		return
	}
	entry, ok := s.backlogLoad(w, store, id)
	if !ok {
		return
	}
	// An entry that is no longer open can only be a replay of a start this API
	// already recorded, which is answered with the draft that record names.
	// Anything else — a second start, a dropped entry, one started from an MCP
	// draft — is refused here, before a draft is made, so a start that cannot be
	// recorded leaves no draft behind.
	if entry.State != backlogOpen {
		if entry.Started == nil || entry.Started.DraftID == "" {
			backlogWriteError(w, fmt.Errorf("%w: entry is %s, and only an open entry can be started", ErrFactoryConflict, entry.State), &entry)
			return
		}
		started, err := store.Start(id, body.RequestID, body.ExpectedVersion, BacklogStart{DraftID: entry.Started.DraftID})
		if err != nil {
			backlogWriteError(w, err, s.backlogCurrent(store, id))
			return
		}
		draft, err := drafts.Get(entry.Started.DraftID)
		if err != nil {
			backlogWriteError(w, err, nil)
			return
		}
		// The existing draft this replay re-attaches carries the entry's
		// priority too, so a draft started before priorities existed — or one
		// whose entry was reprioritised since — hands off at the entry's tier
		// without the person having to pick it again. A draft that left editing
		// is skipped inside, so a save that fails here is a real conflict or
		// outage and is answered as one: the start is already recorded, and a
		// retry replays it and tries the draft again.
		recorded, err := backlogRecordDraftPriority(drafts, draft, entry.Priority)
		if err != nil {
			backlogWriteError(w, err, &started)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"entry": started, "draft": recorded})
		return
	}
	// A stale version is refused before the draft exists, so a start that cannot
	// be recorded leaves nothing behind. Start makes the same check under its own
	// lock; this one only keeps a refused start from writing a draft first.
	if entry.Version != body.ExpectedVersion {
		backlogWriteError(w, fmt.Errorf("%w: expected version %d, have %d", ErrFactoryConflict, body.ExpectedVersion, entry.Version), &entry)
		return
	}
	draft, err := drafts.Create(entry.ProjectRoot, backlogDraftRequestID(body.RequestID), backlogDraftContent(entry))
	if err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	started, err := store.Start(id, body.RequestID, body.ExpectedVersion, BacklogStart{DraftID: draft.ID})
	if err != nil {
		backlogWriteError(w, err, s.backlogCurrent(store, id))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": started, "draft": draft})
}

// backlogItems answers every factory item, for the reconciler's adoption pass:
// an item that names an entry still open is the link a start that failed after
// its item was written leaves behind, and only a listing of the journal finds
// it. A fleet with no controller knows no items.
func (f *Fleet) backlogItems() []FactoryItem {
	if f == nil || f.factory == nil {
		return nil
	}
	return f.factory.Items()
}

// backlogDraftRequestID derives the working draft's request ID from its start's,
// so one start has one identity across both stores.
func backlogDraftRequestID(requestID string) string {
	return "backlog-start:" + requestID
}

// backlogRecordDraftPriority records the entry's priority on an existing editing
// draft when it differs, and answers the draft it reached. A draft that is gone
// from editing — converting or converted — is left alone: the priority is the
// hand-off's to author then, not the start replay's.
func backlogRecordDraftPriority(drafts *WorkingDraftStore, draft WorkingDraft, priority string) (WorkingDraft, error) {
	if drafts == nil || draft.State != workingDraftEditing || draft.Content.Priority == priority {
		return draft, nil
	}
	content := draft.Content
	content.Priority = priority
	return drafts.Save(draft.ID, "backlog-priority:"+draft.ID+":"+priority, draft.Version, content)
}

// backlogDraftContent is the draft a start makes: the entry's title and, as its
// plan, its notes followed by its links as a list, so the draft begins as the
// entry did and the person plans on from there. It carries the entry's id, so
// the conversion puts it on the item and the entry follows its work
// (backlog_reconcile.go).
func backlogDraftContent(entry BacklogEntry) WorkingDraftContent {
	return WorkingDraftContent{
		Title: entry.Title, Plan: backlogDraftPlan(entry), BacklogEntryID: entry.ID,
		Priority: entry.Priority,
	}
}

// backlogDraftPlan renders an entry's notes followed by its links, one per line,
// each naming its kind, reference and title.
func backlogDraftPlan(entry BacklogEntry) string {
	lines := make([]string, 0, len(entry.Links)+2)
	if notes := strings.TrimSpace(entry.Notes); notes != "" {
		lines = append(lines, notes)
	}
	if len(entry.Links) > 0 {
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, "Links:")
		for _, link := range entry.Links {
			line := "- " + link.Kind + " " + link.Ref
			if title := strings.TrimSpace(link.Title); title != "" {
				line += " — " + title
			}
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}
