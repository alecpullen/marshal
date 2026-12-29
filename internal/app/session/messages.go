package session

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"marshal/internal/db"
	"marshal/internal/llm/schema"
)

// Role identifies the sender of a message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// ContentType describes the rendering format of a message's Content field.
type ContentType string

const (
	ContentTypePlain      ContentType = "plain"
	ContentTypeMarkdown   ContentType = "markdown"
	ContentTypeCode       ContentType = "code"
	ContentTypePlan       ContentType = "plan"
	ContentTypeDiff       ContentType = "diff"
	ContentTypeToolResult ContentType = "tool_result"
	ContentTypeSkill      ContentType = "skill"
	// ContentTypeSkillBody marks a message carrying a loaded skill's
	// reference body. It exists so the body reaches the model and persists
	// with the session, but it is not rendered in the transcript — the
	// compact ContentTypeSkill tag is the user-facing trace of the load.
	ContentTypeSkillBody ContentType = "skill_body"
	// ContentTypeNarration marks the prose a model emitted alongside its
	// tool calls — what it says it is about to do, as distinct from the
	// final answer and from its private reasoning. Stored non-final, which
	// is what keeps it out of history replay (internal/agent/history.go)
	// while still rendering and persisting with the session.
	ContentTypeNarration ContentType = "narration"
	// ContentTypeCompaction marks the point where the transcript was
	// compacted. It renders as a compact one-line marker (like
	// ContentTypeSkill) so a long session shows where context was
	// handed off rather than appearing to silently forget.
	//
	// Stored under RoleSystem, which is what keeps it out of the model's
	// context: buildHistoryMessages (internal/agent/history.go:59) switches
	// only on RoleUser and RoleAssistant, so system-role messages never
	// replay. The marker is for the user, not the model — the model already
	// gets the digest, which history.go injects separately as
	// "Previous generation summary: ...". This is the same separation
	// ContentTypeNarration achieves by storing non-final.
	ContentTypeCompaction ContentType = "compaction"
	// ContentTypeReflection marks ML-01's advisory Reflection entry. It is
	// stored under RoleSystem, which is what keeps it out of history replay
	// (buildHistoryMessages, internal/agent/history.go:47-95, switches on
	// RoleUser and RoleAssistant only) and out of turn boundaries (a turn is a
	// RoleUser prompt).
	ContentTypeReflection ContentType = "reflection"
	// ContentTypeSubagentReport marks a background subagent's completion
	// report, persisted under RoleUser so buildHistoryMessages replays it
	// and it survives restart. It renders nothing: the user already gets a
	// RoleSystem notice from the same completion path, and rendering the
	// RoleUser copy put a turn separator and a ❯ prompt in the transcript
	// for something the user never typed.
	//
	// Same split as ContentTypeSkillBody: reaches the model, invisible to
	// the reader.
	ContentTypeSubagentReport ContentType = "subagent_report"
	// ContentTypeSubagentNotice marks the one-line "✓ subagent N completed"
	// system notice. The transcript shows the subagent's card and a
	// completion marker instead, so viewmodel drops it; plain-text exports
	// still carry it.
	ContentTypeSubagentNotice ContentType = "subagent_notice"
	// ContentTypeWatchReport marks a background watch's completion report,
	// persisted under RoleUser so buildHistoryMessages replays it and it
	// survives restart. Restart durability applies to drained reports and
	// turn-end-persisted residuals only: a report is written to the
	// transcript at drain time (or at turn-end residual handling), not at
	// push, so a fire that is never drained and never reaches a turn end
	// (e.g. process exit) is not persisted. It renders nothing: the user
	// already gets a RoleSystem notice from the same completion path, and
	// rendering the RoleUser copy put a turn separator and a ❯ prompt in
	// the transcript for something the user never typed.
	//
	// Same split as ContentTypeSkillBody: reaches the model, invisible to
	// the reader.
	ContentTypeWatchReport ContentType = "watch_report"
	// ContentTypeSteering marks a user-typed mid-turn steering message,
	// persisted under RoleUser at the runner's loop-top drain so
	// buildHistoryMessages replays it and it survives restart. Content is
	// the enveloped wire form ("[user steering, mid-turn]: ...") so restart
	// replay matches the live turn byte-for-byte.
	//
	// Unlike ContentTypeSubagentReport/ContentTypeWatchReport (which render
	// nothing — the user never typed them), steering renders as a compact
	// dim one-line marker in the transcript: the user DID type it, so an
	// honest transcript shows it, but visually distinct from a real ❯
	// prompt. It is excluded from turn boundaries (isUserTurn, /rewind,
	// timeline) for the same reason reports are: it is not a turn.
	ContentTypeSteering ContentType = "steering"
	// ContentTypeSkillAuto records the skills the ranker auto-loaded at the
	// start of one turn. Content is the newline-separated skill names.
	//
	// Legacy: the ranker no longer auto-loads skills (skill hints were
	// removed in the context-diet Tier 1 work). This content type is
	// retained so old session transcripts still render correctly. No new
	// messages with this type are produced.
	//
	// Distinct from ContentTypeSkill, which is the tag an explicit
	// skill.load tool call still posts.
	ContentTypeSkillAuto ContentType = "skill_auto"
	// ContentTypeHarnessNotice marks a system message about the harness itself:
	// a snapshot that could not be taken, a restart. It is drawn as any system
	// notice is. It is not part of what the agent did, so it does not end the
	// agent's step.
	ContentTypeHarnessNotice ContentType = "harness_notice"
)

// harnessNoticeOpenings are the fixed first words of the stored notices about
// the harness. A message persisted before ContentTypeHarnessNotice existed is
// plain, so its text is what identifies it.
var harnessNoticeOpenings = []string{
	"Pre-write snapshot unavailable in ",
	"Pre-write snapshot not recorded for ",
	"Turn-start snapshot unavailable in ",
	"Turn-start snapshot not recorded for ",
	"Snapshot maintenance unavailable in ",
	"Restarting on ",
	"A new marshal build could not start (",
}

// IsHarnessNotice reports whether m is a notice about the harness. It is true
// for ContentTypeHarnessNotice, and for a plain system message stored before
// that type existed whose text opens as such a notice does. Nil answers false.
func IsHarnessNotice(m *Message) bool {
	if m == nil || m.Role != RoleSystem {
		return false
	}
	if m.ContentType == ContentTypeHarnessNotice {
		return true
	}
	if m.ContentType != "" && m.ContentType != ContentTypePlain {
		return false
	}
	for _, opening := range harnessNoticeOpenings {
		if strings.HasPrefix(m.Content, opening) {
			return true
		}
	}
	return false
}

// Message is a single turn in the session transcript. Messages form an
// append-only tree: each message has a ParentID (0 for the root), and the
// active branch is the path from root to leafID.
type Message struct {
	ID       int64
	ParentID int64
	// DBID is the persisted SQLite row id for this message. It is non-zero
	// for messages that were written to (or loaded from) the database and
	// zero for transient in-memory-only messages.
	DBID          int64
	Role          Role
	Content       string
	ContentType   ContentType
	Reasoning     string
	ThinkDuration time.Duration
	CreatedAt     time.Time
	Final         bool
	Salvaged      bool
	SalvageReason string
	// ToolCallCount is how many real tool calls the runner executed during
	// the turn that produced this message. In-memory only (not persisted
	// to SQLite) — it survives across session/prompt calls within a live
	// process but resets to 0 after a session/load replay from disk.
	ToolCallCount int
	// Usage is a human-readable per-turn token-usage line (e.g. "12k
	// prompt + 3k completion tokens") recorded on final assistant messages
	// when the provider reported usage. In-memory only, like
	// ToolCallCount — it feeds the session export's .usage block.
	Usage string
	// StepID is the step that produced the message. Set only for narration
	// (ContentTypeNarration); 0 for everything else.
	StepID StepID
	// Images are the images this message carried, replayed like its text.
	Images []schema.ImageRef
	// ReflectionJSON is the message's validated ReflectionCandidate, when
	// ContentType is ContentTypeReflection. Empty for every other message.
	ReflectionJSON string
}

// ReflectionLesson is one cited advisory lesson from an explicit reflection.
// Turns are stable turn references supplied in the evidence snapshot.
type ReflectionLesson struct {
	Lesson    string   `json:"lesson"`
	Rationale string   `json:"rationale"`
	Turns     []string `json:"turns"`
}

// ReflectionPreference is the ML-03 tentative preference candidate: the same
// citation rules with a preference instead of a lesson.
type ReflectionPreference struct {
	Preference string   `json:"preference"`
	Rationale  string   `json:"rationale"`
	Turns      []string `json:"turns"`
}

// ReflectionCandidate is the validated structured data persisted beside the
// display entry so ML-02 and ML-03 can consume it after reconnect without
// another model call.
type ReflectionCandidate struct {
	Generation  string                 `json:"generation"`
	FirstTurn   string                 `json:"firstTurn"`
	LastTurn    string                 `json:"lastTurn"`
	Clipped     bool                   `json:"clipped"`
	Omitted     bool                   `json:"omitted"`
	Lessons     []ReflectionLesson     `json:"lessons"`
	Preferences []ReflectionPreference `json:"preferences,omitempty"`
}

// loadFromDB reconstructs the in-memory message tree for the current
// session from the persisted rows. It is called once from New when
// persistence is enabled.
//
// Concurrency: takes s.mu for the entire load. Idempotency: refuses to
// run if the in-memory tree is already populated, so calling New twice
// on the same State (e.g. accidental double-init) is a no-op rather than
// a duplicate-load.
func (s *State) loadFromDB() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.msgByID) > 0 {
		// Already loaded (or messages were added in-memory). Avoid
		// clobbering live state.
		return
	}

	leafDBID, err := s.db.GetLeafMessageID(s.sessionID)
	if err != nil {
		s.logger.Error("loadFromDB: get leaf", "error", err, "session_id", s.sessionID)
		s.loadErr = err
		return
	}

	var idMap map[int64]int64 // DB message id -> in-memory id, valid only during this load
	if leafDBID != 0 {
		dbMessages, err := s.db.MessagesOnBranch(s.sessionID, leafDBID)
		if err != nil {
			s.logger.Error("loadFromDB: messages on branch", "error", err, "session_id", s.sessionID, "leaf", leafDBID)
			s.loadErr = err
			return
		}
		if len(dbMessages) > 0 {
			// Walk root -> leaf (MessagesOnBranch returns chronological order).
			// Allocate a stable in-memory id per loaded row starting at nextMsgID,
			// and record parent / child relations using the in-memory ids so the
			// tree mirror is internally consistent.
			for _, dm := range dbMessages {
				imID := s.nextMsgID
				s.nextMsgID++

				// Find this row's in-memory parent id: it was the in-memory id
				// we allocated for dm.ParentID, which equals imID-1 only for
				// a linear branch. Look it up via a dbID->imID translation
				// table built on the fly (cheap for cold-start sizes).
				var imParent int64
				if dm.ParentID > 0 {
					imParent = s.dbIDToImID[dm.ParentID]
				}

				thinkDur := time.Duration(0)
				if dm.ThinkDurationMs > 0 {
					thinkDur = time.Duration(dm.ThinkDurationMs) * time.Millisecond
				}
				msg := Message{
					ID:             imID,
					ParentID:       imParent,
					DBID:           dm.ID,
					Role:           Role(dm.Role),
					Content:        dm.Content,
					ContentType:    ContentType(dm.ContentType),
					Reasoning:      dm.Reasoning,
					ThinkDuration:  thinkDur,
					CreatedAt:      dm.CreatedAt,
					Final:          dm.Final,
					StepID:         dm.StepSeq,
					ReflectionJSON: dm.ReflectionJSON,
				}
				if dm.ImagesJSON != "" {
					var images []schema.ImageRef
					if err := json.Unmarshal([]byte(dm.ImagesJSON), &images); err != nil {
						s.logger.Error("loadFromDB: parse message images", "error", err, "session_id", s.sessionID, "message_id", dm.ID)
					} else {
						msg.Images = images
					}
				}
				s.parentOf[imID] = imParent
				if imParent != 0 {
					s.childrenOf[imParent] = append(s.childrenOf[imParent], imID)
				}
				s.dbIDToImID[dm.ID] = imID
				// Stash on the msgByID map so rebuildActiveBranch can find it.
				// We don't append to s.messages here — that is the job of
				// rebuildActiveBranch (single source of truth for ordering).
				//
				// The map holds values, not pointers. appendMessage used to store
				// &s.messages[len-1], an interior pointer that any reallocating append
				// orphaned and that rebuildActiveBranch invalidated wholesale by
				// assigning a fresh slice. It read correctly only because Message is
				// never mutated in place, while pinning every superseded backing array
				// against collection.
				s.msgByID[imID] = msg
			}

			// The last row in dbMessages is the leaf; record both its in-memory
			// id and its DB id so the next AddMessage picks up the right parent.
			leaf := dbMessages[len(dbMessages)-1]
			imLeaf := s.dbIDToImID[leaf.ID]
			s.leafID = imLeaf
			s.leafDBID = leaf.ID
			s.rebuildActiveBranch()
			// The translation map is only needed while loading; drop it so the
			// session doesn't carry a stale dual-id mapping for its lifetime.
			idMap = s.dbIDToImID
			s.dbIDToImID = nil
		}
	}
	s.loadStepsLocked(idMap)
	s.loadHookTurnsLocked()
	s.loadJobExitsLocked()

	// Restore todos from session_state so a resumed session continues the
	// list it had — without this, the first todo.write after resume
	// full-replaces a list the model can no longer see.
	if todos, err := s.db.LoadTodos(s.sessionID); err == nil {
		s.todos = todos
	} else {
		s.logger.Warn("failed to load todos", "error", err)
	}

	// Restore the messages a person sent that no model request had carried
	// when the previous process ended, so the next turn reads them in order.
	// Each gets a fresh id: the old process's ids mean nothing here.
	if waiting, err := s.db.LoadSteeringQueue(s.sessionID); err != nil {
		s.logger.Warn("failed to load waiting messages", "error", err)
	} else {
		for _, text := range waiting {
			s.steeringQueue = append(s.steeringQueue, SteeringMessage{ID: rand.Text(), Text: text})
		}
	}
}

// loadStepsLocked restores the session's steps and the tool-call rows that
// belong to steps on the active branch, so a resumed transcript shows the same
// tool rows it had before exit. idMap translates DB message ids to the
// in-memory ids allocated by loadFromDB. Rows with no step (written before
// steps existed) are not restored, as before. Callers must hold s.mu.
func (s *State) loadStepsLocked(idMap map[int64]int64) {
	rows, err := s.db.GetSteps(s.sessionID)
	if err != nil {
		s.logger.Warn("failed to load steps", "error", err, "session_id", s.sessionID)
		return
	}
	for _, r := range rows {
		if r.Seq >= s.nextStepSeq {
			s.nextStepSeq = r.Seq + 1
		}
		// Only the active branch's messages are loaded, so a step whose turn
		// message is not among them belongs to a branch that is not in memory
		// (a rewound turn). Dropping it keeps its tool rows hidden too; a step
		// with no turn message at all (TurnMessageID 0) is kept.
		if r.TurnMessageID > 0 && idMap[r.TurnMessageID] == 0 {
			continue
		}
		s.steps = append(s.steps, Step{
			ID:        r.Seq,
			TurnMsgID: idMap[r.TurnMessageID],
			Actor:     Actor{Role: r.ActorRole, Label: r.ActorLabel, Model: r.Model, Provider: r.Provider},
			TodoID:    r.TodoID,
			StartedAt: r.StartedAt,
			EndedAt:   r.EndedAt,
		})
	}
	if len(rows) == 0 {
		return
	}
	calls, err := s.db.GetToolCalls(s.sessionID)
	if err != nil {
		s.logger.Warn("failed to load tool calls", "error", err, "session_id", s.sessionID)
		return
	}
	visible := s.stepVisibility(s.branchIDsLocked())
	known := make(map[StepID]bool, len(s.steps))
	for _, st := range s.steps {
		known[st.ID] = true
	}
	for _, c := range calls {
		// A call whose step was dropped above belongs to a rewound branch.
		if c.StepID > 0 && known[c.StepID] && visible(c.StepID) {
			// Appended directly, not via LogToolCall: a restored row must not
			// be persisted again or counted in this turn's ledger.
			s.auditLog = append(s.auditLog, c)
		}
	}
}

func (s *State) persistenceEnabled() bool {
	return s.db != nil && s.sessionID != "" && s.logger != nil
}

// appendMessage is the shared body for AddMessage / AddMessageFinal /
// AddMessageSalvaged. It persists first (best effort) and then inserts the
// message into the in-memory tree exactly once, with its final id, so no
// transient id is ever published to event subscribers or re-keyed later.
// s.mu is held across the DB write: appends are per-session serialized
// anyway, and holding it closes the race where a concurrent Rewind /
// SwitchBranch could orphan a stashed pointer mid-promotion.
func (s *State) appendMessage(role Role, content string, contentType ContentType, final bool, salvaged bool, salvageReason string, toolCallCount int, usage string, images []schema.ImageRef) {
	s.appendMessageStepped(role, content, contentType, final, salvaged, salvageReason, toolCallCount, usage, 0, images)
}

// appendMessageStepped is appendMessage plus the step the message belongs to
// (0 = none).
func (s *State) appendMessageStepped(role Role, content string, contentType ContentType, final bool, salvaged bool, salvageReason string, toolCallCount int, usage string, stepID StepID, images []schema.ImageRef) {
	s.mu.Lock()
	reasoning := s.inProgress.Reasoning
	var thinkDuration time.Duration
	if reasoning != "" {
		thinkDuration = s.clockNow().Sub(s.inProgress.StartedAt)
		if thinkDuration <= 0 {
			thinkDuration = time.Millisecond
		}
	}
	s.inProgress = InProgressMessage{}

	parent := s.leafID
	createdAt := s.clockNow()

	var id int64
	var dbID int64
	persisted := false
	if s.persistenceEnabled() {
		imagesJSON := ""
		if len(images) > 0 {
			encoded, err := json.Marshal(images)
			if err != nil {
				s.logger.Error("marshal message images failed", "error", err, "session_id", s.sessionID, "role", role)
			} else {
				imagesJSON = string(encoded)
			}
		}
		var err error
		dbID, err = s.db.SaveMessageWithImages(s.sessionID, string(role), content, string(contentType), createdAt, reasoning, thinkDuration, final, s.leafDBID, stepID, imagesJSON)
		if err != nil {
			s.logger.Error("save message failed", "error", err, "session_id", s.sessionID, "role", role)
		} else {
			id = dbID
			s.leafDBID = dbID
			persisted = true
			// Keep the persisted branch tip current so restarts reconstruct
			// the transcript correctly (B-01).
			if err := s.db.SetBranchLeaf(s.sessionID, dbID); err != nil {
				s.logger.Error("set branch leaf failed", "error", err, "session_id", s.sessionID, "leaf", dbID)
			}
		}
	}
	if !persisted {
		// In-memory mode (or DB write failed): fall back to the transient
		// counter. The message still lands in the tree, it just isn't
		// persisted — same degrade semantics as before.
		id = s.nextMsgID
	}
	// In-memory IDs must stay strictly above every ID already issued, because
	// msgByID/parentOf/childrenOf are keyed by them. A persisted message takes
	// its id from SQLite, and a rowid can land at or below the transient
	// counter: a failed insert does not consume a rowid, so the next successful
	// insert can return an id this counter has already handed to an unpersisted
	// message. Keeping the in-memory id above the counter (and DBID as the real
	// row reference) is what stops that collision — and the self-loop
	// parentOf[id] == id it would create when the colliding message is the leaf.
	if id < s.nextMsgID {
		id = s.nextMsgID
	}
	s.nextMsgID = id + 1

	// Task 3/A1: flush the per-turn tool audit ledger into SQLite when
	// this message is an assistant final turn. Best-effort: log and
	// continue on failure so a write error never breaks the turn. The
	// in-memory buffer is always cleared at the message boundary so the
	// next turn starts fresh — persistence only happens when a DB is
	// attached.
	if role == RoleAssistant && final && len(s.toolAuditThisTurn) > 0 {
		if persisted && dbID != 0 {
			pendingEntries := append([]db.ToolAuditEntry(nil), s.toolAuditThisTurn...)
			if err := s.db.SaveTurnToolAudit(s.sessionID, dbID, pendingEntries); err != nil {
				s.logger.Warn("save turn tool audit failed", "error", err, "session_id", s.sessionID, "message_db_id", dbID)
			}
		}
		s.toolAuditThisTurn = nil
	}

	msg := Message{
		ID:            id,
		ParentID:      parent,
		DBID:          dbID,
		Role:          role,
		Content:       content,
		ContentType:   contentType,
		Reasoning:     reasoning,
		ThinkDuration: thinkDuration,
		CreatedAt:     createdAt,
		Final:         final,
		Salvaged:      salvaged,
		SalvageReason: salvageReason,
		ToolCallCount: toolCallCount,
		Usage:         usage,
		StepID:        stepID,
		Images:        images,
	}
	s.messages = append(s.messages, msg)
	s.parentOf[id] = parent
	if parent != 0 {
		s.childrenOf[parent] = append(s.childrenOf[parent], id)
	}
	s.msgByID[id] = msg
	s.leafID = id
	published := msg
	s.mu.Unlock()

	s.publishEvent(EventMessageAdded, Event{Message: &published})
}

// AddReflection commits the Reflection entry and the session's branch tip
// together and then inserts the message into the in-memory transcript. Any
// persistence failure returns the error and leaves no durable row, no visible
// entry and no changed branch tip — unlike appendMessage it does not
// log-and-continue. It dispatches EventMessageAdded on success.
func (s *State) AddReflection(content string, candidate ReflectionCandidate) (Message, error) {
	raw, err := json.Marshal(candidate)
	if err != nil {
		return Message{}, fmt.Errorf("marshal reflection candidate: %w", err)
	}
	s.mu.Lock()
	if !s.persistenceEnabled() {
		s.mu.Unlock()
		return Message{}, fmt.Errorf("reflection needs persistent session transcripts")
	}
	parent := s.leafID
	createdAt := s.clockNow()
	dbID, err := s.db.SaveReflectionMessage(s.sessionID, content, createdAt, s.leafDBID, string(raw))
	if err != nil {
		s.mu.Unlock()
		return Message{}, err
	}
	s.leafDBID = dbID
	id := dbID
	if id < s.nextMsgID {
		id = s.nextMsgID
	}
	s.nextMsgID = id + 1
	msg := Message{
		ID:             id,
		ParentID:       parent,
		DBID:           dbID,
		Role:           RoleSystem,
		Content:        content,
		ContentType:    ContentTypeReflection,
		CreatedAt:      createdAt,
		Final:          false,
		ReflectionJSON: string(raw),
	}
	s.messages = append(s.messages, msg)
	s.parentOf[id] = parent
	if parent != 0 {
		s.childrenOf[parent] = append(s.childrenOf[parent], id)
	}
	s.msgByID[id] = msg
	s.leafID = id
	published := msg
	s.mu.Unlock()

	s.publishEvent(EventMessageAdded, Event{Message: &published})
	return msg, nil
}

// citationMessageIDsLocked resolves each validated citation reference against
// the current in-memory transcript, mapping the original citation key to the
// cited submitted user message's durable row id. Unknown references and
// transient (unpersisted) messages contribute nothing. s.mu must be held.
func (s *State) citationMessageIDsLocked(turns []string) map[string]int64 {
	var out map[string]int64
	for _, turn := range turns {
		ref := strings.TrimSpace(turn)
		ref = strings.TrimPrefix(ref, "Turns ")
		n, err := strconv.ParseInt(ref, 10, 64)
		if err != nil || n <= 0 {
			continue
		}
		m, ok := s.msgByID[n]
		if !ok || m.Role != RoleUser || m.DBID <= 0 {
			continue
		}
		switch m.ContentType {
		case "", ContentTypePlain, ContentTypeMarkdown:
		default:
			continue
		}
		if out == nil {
			out = make(map[string]int64, len(turns))
		}
		out[turn] = m.DBID
	}
	return out
}

// AddReflectionQueued commits the Reflection entry exactly as AddReflection does
// and, when candidate carries project lessons, queues them as project suggestions
// in the SAME project-database transaction through db.SaveReflectionCommit: the
// message row, the branch tip and every suggestion insert/update commit together
// or not at all. A candidate with no lesson calls ML-01's SaveReflectionMessage
// path and returns no outcome. On any error nothing is appended, no id is
// advanced, no event is published and no outcome is reported. workspace is the
// session's workspace name for the shared-scope suppression check.
func (s *State) AddReflectionQueued(content string, candidate ReflectionCandidate, projectID int64, workspace string) (Message, []db.QueueOutcome, error) {
	raw, err := json.Marshal(candidate)
	if err != nil {
		return Message{}, nil, fmt.Errorf("marshal reflection candidate: %w", err)
	}
	s.mu.Lock()
	if !s.persistenceEnabled() {
		s.mu.Unlock()
		return Message{}, nil, fmt.Errorf("reflection needs persistent session transcripts")
	}
	parent := s.leafID
	createdAt := s.clockNow()

	var (
		dbID     int64
		outcomes []db.QueueOutcome
	)
	if len(candidate.Lessons) == 0 {
		dbID, err = s.db.SaveReflectionMessage(s.sessionID, content, createdAt, s.leafDBID, string(raw))
	} else {
		queue := make([]db.SuggestionQueue, 0, len(candidate.Lessons))
		for _, l := range candidate.Lessons {
			queue = append(queue, db.SuggestionQueue{
				ProjectID: projectID,
				Lesson:    l.Lesson,
				Kind:      "fact",
				Source: db.SuggestionSource{
					SessionID:  s.sessionID,
					Generation: candidate.Generation,
					Rationale:  l.Rationale,
					Turns:      l.Turns,
					MessageIDs: s.citationMessageIDsLocked(l.Turns),
				},
			})
		}
		dbID, outcomes, err = s.db.SaveReflectionCommit(db.ReflectionCommit{
			SessionID:      s.sessionID,
			Content:        content,
			CreatedAt:      createdAt,
			ParentID:       s.leafDBID,
			ReflectionJSON: string(raw),
			ProjectID:      projectID,
			Workspace:      workspace,
			Queue:          queue,
		})
	}
	if err != nil {
		s.mu.Unlock()
		return Message{}, nil, err
	}
	s.leafDBID = dbID
	id := dbID
	if id < s.nextMsgID {
		id = s.nextMsgID
	}
	s.nextMsgID = id + 1
	msg := Message{
		ID:             id,
		ParentID:       parent,
		DBID:           dbID,
		Role:           RoleSystem,
		Content:        content,
		ContentType:    ContentTypeReflection,
		CreatedAt:      createdAt,
		Final:          false,
		ReflectionJSON: string(raw),
	}
	s.messages = append(s.messages, msg)
	s.parentOf[id] = parent
	if parent != 0 {
		s.childrenOf[parent] = append(s.childrenOf[parent], id)
	}
	s.msgByID[id] = msg
	s.leafID = id
	published := msg
	s.mu.Unlock()

	s.publishEvent(EventMessageAdded, Event{Message: &published})
	return msg, outcomes, nil
}

func (s *State) AddMessage(role Role, content string, contentType ContentType) {
	s.appendMessage(role, content, contentType, false, false, "", 0, "", nil)
}

// AddMessageWithImages is AddMessage plus the message's images. Every other
// AddMessage* keeps its signature and passes no images.
func (s *State) AddMessageWithImages(role Role, content string, contentType ContentType, images []schema.ImageRef) {
	s.appendMessageStepped(role, content, contentType, false, false, "", 0, "", 0, images)
}

func (s *State) AddMessageFinal(role Role, content string, contentType ContentType) {
	s.appendMessage(role, content, contentType, true, false, "", 0, "", nil)
}

// AddMessageFinalWithToolCount is AddMessageFinal plus a record of how many
// real tool calls the runner executed during the turn, so a later turn's
// history replay can distinguish a verified completion from a prose-only one.
func (s *State) AddMessageFinalWithToolCount(role Role, content string, contentType ContentType, toolCallCount int) {
	s.appendMessage(role, content, contentType, true, false, "", toolCallCount, "", nil)
}

// AddMessageFinalWithUsage is AddMessageFinalWithToolCount plus a
// human-readable per-turn token-usage line for the session export.
func (s *State) AddMessageFinalWithUsage(role Role, content string, contentType ContentType, toolCallCount int, usage string) {
	s.appendMessage(role, content, contentType, true, false, "", toolCallCount, usage, nil)
}

func (s *State) AddMessageSalvaged(role Role, content string, contentType ContentType, reason string) {
	s.appendMessage(role, content, contentType, true, true, reason, 0, "", nil)
}

func (s *State) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()

	messages := make([]Message, len(s.messages))
	copy(messages, s.messages)
	return messages
}

// LatestNarrationLine returns the first line of the most recent narration
// message, or "" when the session has none. Used to seed the activity label
// for a new model call with what the agent last said it was doing, before
// any thinking text has streamed.
func (s *State) LatestNarrationLine() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.messages) - 1; i >= 0; i-- {
		m := s.messages[i]
		if m.ContentType != ContentTypeNarration {
			continue
		}
		line, _, _ := strings.Cut(m.Content, "\n")
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// rebuildActiveBranch reassembles s.messages as the path root -> leafID
// using the in-memory parent/child maps. Caller must hold s.mu.
func (s *State) rebuildActiveBranch() {
	if s.leafID == 0 {
		s.messages = nil
		return
	}
	var path []int64
	for cur := s.leafID; cur != 0; cur = s.parentOf[cur] {
		path = append(path, cur)
	}
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	msgs := make([]Message, 0, len(path))
	for _, id := range path {
		if m, ok := s.msgByID[id]; ok {
			msgs = append(msgs, m)
		}
	}
	s.messages = msgs
}

// Rewind moves the active leaf to the parent of the message identified by
// turnMsgID (i.e. just before that turn), so the next AddMessage starts a
// new branch. Returns the new leaf id. Does NOT restore files — the caller
// (/rewind) does that via Snapshotter.
//
// A rewind to before the first turn sets the leaf to 0, which SetBranchLeaf
// persists as an explicitly emptied root rather than as "never recorded"
// (AUD-09), so the rewind survives a reload.
func (s *State) Rewind(turnMsgID int64) int64 {
	s.mu.Lock()
	parent, ok := s.parentOf[turnMsgID]
	if !ok {
		leaf := s.leafID
		s.mu.Unlock()
		return leaf
	}
	s.leafID = parent
	s.leafDBID = 0
	if parent != 0 {
		if m, ok := s.msgByID[parent]; ok {
			s.leafDBID = m.DBID
		}
	}
	s.rebuildActiveBranch()
	s.refreshHookTurnsLocked()
	if s.persistenceEnabled() {
		if err := s.db.SetBranchLeaf(s.sessionID, s.leafDBID); err != nil {
			s.logger.Error("set branch leaf failed", "error", err, "session_id", s.sessionID, "leaf", s.leafDBID)
		}
	}
	s.mu.Unlock()
	s.publishEvent(EventTranscriptChanged, Event{})
	return parent
}

// Branches returns the in-memory branch tips (messages with no children),
// sorted ascending by id.
func (s *State) Branches() []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var leaves []int64
	for id := range s.msgByID {
		if len(s.childrenOf[id]) == 0 {
			leaves = append(leaves, id)
		}
	}
	sort.Slice(leaves, func(i, j int) bool { return leaves[i] < leaves[j] })
	return leaves
}

// SwitchBranch sets the active leaf to leafID and rebuilds the
// active-branch view (s.messages) to match.
func (s *State) SwitchBranch(leafID int64) {
	s.mu.Lock()
	s.leafID = leafID
	var leafDBID int64
	if m, ok := s.msgByID[leafID]; ok {
		leafDBID = m.DBID
	}
	s.leafDBID = leafDBID
	s.rebuildActiveBranch()
	s.refreshHookTurnsLocked()
	s.mu.Unlock()

	if s.persistenceEnabled() {
		if err := s.db.SetBranchLeaf(s.sessionID, leafDBID); err != nil {
			s.logger.Error("set branch leaf failed", "error", err, "session_id", s.sessionID, "leaf", leafDBID)
		}
	}
	s.publishEvent(EventTranscriptChanged, Event{})
}

// LeafID returns the active-branch leaf id.
func (s *State) LeafID() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leafID
}

// ClearMessages removes all messages from the transcript and returns the
// count of messages that were cleared. The branch tree is intentionally NOT
// reset: leafID, the parent/child maps, and nextMsgID all survive, so the
// next message forks a new branch off the old leaf and Branches() still
// reports the old tips — this is what lets /new keep rewind history.
//
// Memory trade-off: the maps grow monotonically across /new calls within
// a single session. For long-running sessions with many /new resets, these
// maps hold metadata for every message ever added. This is bounded by the
// session lifetime and is acceptable given that a session restart clears
// everything. If this becomes a concern, a separate ResetBranches method
// could be added for callers that don't need rewind history.
//
// It does not affect the audit log, pending approvals, backups, or context
// pack.
func (s *State) ClearMessages() int {
	s.mu.Lock()
	count := len(s.messages)
	s.messages = nil
	s.mu.Unlock()
	s.publishEvent(EventTranscriptChanged, Event{})
	return count
}
