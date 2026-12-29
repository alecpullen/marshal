package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"marshal/internal/db"
)

// ErrHookTurnUnavailable reports that a hook turn record is absent, belongs to
// another branch or session, or was stored malformed. Callers must not treat
// it as an empty or clean checkpoint.
var ErrHookTurnUnavailable = errors.New("hook turn unavailable")

// HookTurnView is the public, immutable projection of one turn's hook state.
// Evidence and Activity are public v1 records; Blocked carries the blocked
// completion view (with the draft) for a blocked turn. Each is a deep copy:
// mutating a returned view cannot change stored state.
type HookTurnView struct {
	Evidence json.RawMessage
	Activity json.RawMessage
	Blocked  json.RawMessage
}

type hookTurnRecord struct {
	turn        db.HookTurn
	view        HookTurnView
	unavailable bool
}

// hookPublicRecord is the v1 public shape this session layer reads to project
// a stored turn into a HookTurnView. The agent owns the exact schema; this
// layer only validates enough to detect malformed records rather than silently
// accepting them.
type hookPublicRecord struct {
	Version  int             `json:"version"`
	Phase    string          `json:"phase"`
	Evidence json.RawMessage `json:"evidence"`
	Activity json.RawMessage `json:"activity"`
	Blocked  json.RawMessage `json:"blocked"`
}

// TurnIDForUserMessage is the stable turn identity bound to the originating
// user message's database id. It never derives from transient list offsets.
func TurnIDForUserMessage(userMsgID int64) string {
	return "turn-" + strconv.FormatInt(userMsgID, 10)
}

func (s *State) bindingID(m Message) int64 {
	if m.DBID > 0 {
		return m.DBID
	}
	return m.ID
}

// LatestHookTurnAnchor returns the stable turn id and user-message binding id
// of the most recent real user prompt on the active branch. It is the anchor a
// runner records checkpoints against.
func (s *State) LatestHookTurnAnchor() (turnID string, userMsgID int64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.messages) - 1; i >= 0; i-- {
		m := s.messages[i]
		if m.Role != RoleUser {
			continue
		}
		switch m.ContentType {
		case "", ContentTypePlain, ContentTypeMarkdown:
		default:
			continue
		}
		id := s.bindingID(m)
		if id <= 0 {
			continue
		}
		return TurnIDForUserMessage(id), id, true
	}
	return "", 0, false
}

// BranchTipID returns the durable id of the active branch tip, falling back to
// the in-memory id in a memory-only session. It is used to detect a moved leaf
// between a blocked completion and its retry.
func (s *State) BranchTipID() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leafDBID > 0 {
		return s.leafDBID
	}
	return s.leafID
}

func copyRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	out := make(json.RawMessage, len(raw))
	copy(out, raw)
	return out
}

func unavailableView() HookTurnView {
	return HookTurnView{
		Evidence: json.RawMessage(`{"version":1,"unavailable":true}`),
		Activity: json.RawMessage(`{"version":1,"unavailable":true}`),
		Blocked:  json.RawMessage(`{"unavailable":true,"canRetry":false}`),
	}
}

// parseHookPublic validates a stored public record and projects it into a view.
// A record whose version or shape is not v1 is malformed, never a clean turn.
func parseHookPublic(raw json.RawMessage) (HookTurnView, hookPublicRecord, error) {
	var rec hookPublicRecord
	if len(raw) == 0 || !json.Valid(raw) {
		return HookTurnView{}, rec, errors.New("public record is not valid JSON")
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return HookTurnView{}, rec, fmt.Errorf("decode public record: %w", err)
	}
	if rec.Version != 1 {
		return HookTurnView{}, rec, fmt.Errorf("unsupported public record version %d", rec.Version)
	}
	view := HookTurnView{}
	if len(rec.Evidence) > 0 {
		if !json.Valid(rec.Evidence) {
			return HookTurnView{}, rec, errors.New("malformed evidence")
		}
		view.Evidence = copyRaw(rec.Evidence)
	}
	if len(rec.Activity) > 0 {
		if !json.Valid(rec.Activity) {
			return HookTurnView{}, rec, errors.New("malformed activity")
		}
		view.Activity = copyRaw(rec.Activity)
	}
	if len(rec.Blocked) > 0 {
		if !json.Valid(rec.Blocked) {
			return HookTurnView{}, rec, errors.New("malformed blocked view")
		}
		view.Blocked = copyRaw(rec.Blocked)
	}
	return view, rec, nil
}

// activeBranchBindingLocked reports whether userMsgID anchors a message on the
// currently selected branch. Caller holds s.mu.
func (s *State) activeBranchBindingLocked(userMsgID int64) bool {
	if userMsgID <= 0 {
		return false
	}
	for _, m := range s.messages {
		if s.bindingID(m) == userMsgID {
			return true
		}
	}
	return false
}

// ownedUserMessageLocked reports whether userMsgID names a user message this
// state owns. Caller holds s.mu.
func (s *State) ownedUserMessageLocked(userMsgID int64) bool {
	if userMsgID <= 0 {
		return false
	}
	for _, m := range s.msgByID {
		if m.Role != RoleUser {
			continue
		}
		if s.bindingID(m) == userMsgID {
			return true
		}
	}
	return false
}

// HookTurns returns deep copies of the public hook views for the selected
// branch, keyed by stable turn id. A turn from another branch or session, or a
// malformed record, is never silently returned as clean. The map is empty when
// no turn has a record.
func (s *State) HookTurns() map[string]HookTurnView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]HookTurnView)
	for turnID, rec := range s.hookTurns {
		if rec == nil {
			continue
		}
		if !s.activeBranchBindingLocked(rec.turn.UserMessageID) {
			continue
		}
		if rec.unavailable {
			out[turnID] = unavailableView()
			continue
		}
		out[turnID] = HookTurnView{
			Evidence: copyRaw(rec.view.Evidence),
			Activity: copyRaw(rec.view.Activity),
			Blocked:  copyRaw(rec.view.Blocked),
		}
	}
	return out
}

// StoreHookTurn persists and then records one turn's public view and private
// recovery state. Memory is updated only after the revision check and, when
// persistence is enabled, a successful durable save. Revision 0 creates; a
// positive revision must match the stored revision exactly (compare-and-swap).
func (s *State) StoreHookTurn(t db.HookTurn, view HookTurnView) (int64, error) {
	if t.TurnID == "" {
		return 0, errors.New("hook turn: turn id is empty")
	}
	if t.UserMessageID <= 0 {
		return 0, fmt.Errorf("hook turn %s: user message id %d is not positive", t.TurnID, t.UserMessageID)
	}
	if t.Revision < 0 {
		return 0, fmt.Errorf("hook turn %s: revision %d is negative", t.TurnID, t.Revision)
	}
	if len(t.Public) == 0 || !json.Valid(t.Public) {
		return 0, fmt.Errorf("hook turn %s: public record is not valid JSON", t.TurnID)
	}
	if len(t.Recovery) > 0 && !json.Valid(t.Recovery) {
		return 0, fmt.Errorf("hook turn %s: recovery state is not valid JSON", t.TurnID)
	}
	if _, _, err := parseHookPublic(t.Public); err != nil {
		return 0, fmt.Errorf("hook turn %s: %w", t.TurnID, err)
	}

	s.mu.Lock()
	persist := s.persistenceEnabled()
	if t.SessionID == "" {
		t.SessionID = s.sessionID
	}
	if persist {
		if t.SessionID != s.sessionID {
			s.mu.Unlock()
			return 0, fmt.Errorf("hook turn %s: session %q is not this session %q", t.TurnID, t.SessionID, s.sessionID)
		}
	} else if t.SessionID == "" {
		t.SessionID = s.sessionID
	}
	if !s.ownedUserMessageLocked(t.UserMessageID) {
		s.mu.Unlock()
		return 0, fmt.Errorf("hook turn %s: user message %d is not owned by this session", t.TurnID, t.UserMessageID)
	}
	existing := s.hookTurns[t.TurnID]
	if t.Revision == 0 {
		if existing != nil {
			s.mu.Unlock()
			return 0, db.ErrHookRevision
		}
	} else {
		if existing == nil || existing.turn.Revision != t.Revision || existing.turn.UserMessageID != t.UserMessageID {
			s.mu.Unlock()
			return 0, db.ErrHookRevision
		}
	}

	committed := t.Revision + 1
	if persist {
		rev, err := s.db.SaveHookTurn(t)
		if err != nil {
			s.mu.Unlock()
			return 0, err
		}
		committed = rev
	}
	if s.hookTurns == nil {
		s.hookTurns = make(map[string]*hookTurnRecord)
	}
	stored := db.HookTurn{
		SessionID:     t.SessionID,
		TurnID:        t.TurnID,
		UserMessageID: t.UserMessageID,
		Revision:      committed,
		Public:        copyRaw(t.Public),
		Recovery:      copyRaw(t.Recovery),
	}
	s.hookTurns[t.TurnID] = &hookTurnRecord{
		turn: stored,
		view: HookTurnView{
			Evidence: copyRaw(view.Evidence),
			Activity: copyRaw(view.Activity),
			Blocked:  copyRaw(view.Blocked),
		},
	}
	s.mu.Unlock()
	s.publishEvent(EventTranscriptChanged, Event{})
	return committed, nil
}

// RestoreHookTurn returns one owned private checkpoint. A turn from another
// branch, a malformed record, or one with no private state answers an error.
func (s *State) RestoreHookTurn(turnID string) (db.HookTurn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.hookTurns[turnID]
	if rec == nil {
		return db.HookTurn{}, fmt.Errorf("%w: %s has no record", ErrHookTurnUnavailable, turnID)
	}
	if rec.unavailable {
		return db.HookTurn{}, fmt.Errorf("%w: %s is malformed", ErrHookTurnUnavailable, turnID)
	}
	if !s.activeBranchBindingLocked(rec.turn.UserMessageID) {
		return db.HookTurn{}, fmt.Errorf("%w: %s is not on the selected branch", ErrHookTurnUnavailable, turnID)
	}
	if len(rec.turn.Recovery) == 0 {
		return db.HookTurn{}, fmt.Errorf("%w: %s has no private checkpoint", ErrHookTurnUnavailable, turnID)
	}
	out := rec.turn
	out.Public = copyRaw(rec.turn.Public)
	out.Recovery = copyRaw(rec.turn.Recovery)
	return out, nil
}

// pruneHookTurnsLocked drops records whose anchor is no longer on the selected
// branch. Caller holds s.mu.
func (s *State) pruneHookTurnsLocked() {
	for turnID, rec := range s.hookTurns {
		if rec == nil || !s.activeBranchBindingLocked(rec.turn.UserMessageID) {
			delete(s.hookTurns, turnID)
		}
	}
}

// loadHookTurnsLocked reloads public history for the selected branch from the
// database and fetches private recovery state only for owned active records.
// Malformed records are retained as unavailable so the view can signal the
// fault instead of silently treating them as clean. Caller holds s.mu.
func (s *State) loadHookTurnsLocked() {
	if !s.persistenceEnabled() {
		return
	}
	history, err := s.db.HookHistory(s.sessionID)
	if err != nil {
		s.logger.Warn("failed to load hook turn history", "error", err, "session_id", s.sessionID)
		return
	}
	if s.hookTurns == nil {
		s.hookTurns = make(map[string]*hookTurnRecord)
	}
	for _, rec := range history {
		if !s.activeBranchBindingLocked(rec.UserMessageID) {
			continue
		}
		view, public, err := parseHookPublic(rec.Public)
		if err != nil {
			s.hookTurns[rec.TurnID] = &hookTurnRecord{
				turn:        rec,
				view:        unavailableView(),
				unavailable: true,
			}
			continue
		}
		stored := rec
		stored.Public = copyRaw(rec.Public)
		if len(public.Blocked) > 0 || public.Phase == "blocked" {
			full, ferr := s.db.HookTurn(s.sessionID, rec.TurnID)
			if ferr != nil {
				// A blocked turn whose private checkpoint cannot be read must
				// stay visibly unavailable: never a clean acceptance.
				s.hookTurns[rec.TurnID] = &hookTurnRecord{
					turn:        stored,
					view:        unavailableView(),
					unavailable: true,
				}
				continue
			}
			stored.Recovery = copyRaw(full.Recovery)
			if len(stored.Recovery) > 0 && !json.Valid(stored.Recovery) {
				s.hookTurns[rec.TurnID] = &hookTurnRecord{
					turn:        stored,
					view:        unavailableView(),
					unavailable: true,
				}
				continue
			}
		}
		s.hookTurns[rec.TurnID] = &hookTurnRecord{turn: stored, view: view}
	}
}

// refreshHookTurnsLocked rebuilds the branch-scoped record set after a branch
// change. Caller holds s.mu.
func (s *State) refreshHookTurnsLocked() {
	s.pruneHookTurnsLocked()
	s.loadHookTurnsLocked()
}
