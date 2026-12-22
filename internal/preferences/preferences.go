// Package preferences is the host-local personal working-preference ledger: one SQLite
// file, separate from every project database, project memory and project suggestion. It
// holds a pending proposal, an active preference and a text-free forgotten tombstone.
package preferences

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// State is one record's lifecycle state.
type State string

const (
	// StatePending is a reviewable proposal. Never in a prompt snapshot.
	StatePending State = "pending"
	// StateActive is a confirmed host-local preference: the only state the prompt
	// snapshot reads.
	StateActive State = "active"
	// StateDismissed is a resolved proposal the person refused.
	StateDismissed State = "dismissed"
	// StateCovered is a resolved proposal an exact active preference covers.
	StateCovered State = "covered"
	// StateForgotten is a text-free tombstone: it blocks an identical automatic
	// proposal and keeps no wording.
	StateForgotten State = "forgotten"
)

// Origin records how a record came to exist.
type Origin string

const (
	// OriginReflection is a candidate inferred by one explicit /reflect.
	OriginReflection Origin = "reflection"
	// OriginProjectSuggestion is a proposal converted from an ML-02 project
	// suggestion's reviewed lesson.
	OriginProjectSuggestion Origin = "project-suggestion"
	// OriginManual is a preference the person authored directly.
	OriginManual Origin = "manual"
)

// Citation is one cited source turn. Accessible is the agent side's recheck
// result, never persisted as part of a preference's wording.
type Citation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// SourceRef is the minimal provenance a source keeps, and all a forgotten
// tombstone keeps.
type SourceRef struct {
	Origin       Origin `json:"origin"`
	ProjectID    int64  `json:"projectId,omitempty"`
	SessionID    string `json:"sessionId,omitempty"`
	Generation   string `json:"generation,omitempty"`
	ReflectionID string `json:"reflectionId,omitempty"` // Reflection message row id, base 10
	CandidateIdx int    `json:"candidateIndex,omitempty"`
	SuggestionID int64  `json:"suggestionId,omitempty"`
}

// Source is a record's immutable provenance. Rationale is untrusted display
// text: never edited, never rendered into a prompt.
type Source struct {
	SourceRef
	Rationale string     `json:"rationale,omitempty"`
	Citations []Citation `json:"citations,omitempty"`
}

// Record is one ledger row. A forgotten tombstone has StateForgotten, empty
// Text, OriginalText and Rationale, and Sources reduced to SourceRefs.
type Record struct {
	ID           string     `json:"id"`
	State        State      `json:"state"`
	Origin       Origin     `json:"origin"`
	Text         string     `json:"text"`
	OriginalText string     `json:"originalText,omitempty"`
	Rationale    string     `json:"rationale,omitempty"`
	Fingerprint  string     `json:"fingerprint"`
	Revision     int64      `json:"revision"`
	Sources      []Source   `json:"sources,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	ResolvedAt   *time.Time `json:"resolvedAt,omitempty"`
}

// Errors: a failed mutation leaves the previous durable state unchanged.
var (
	ErrNotFound   = errors.New("preferences: no such preference")
	ErrStale      = errors.New("preferences: stale revision")
	ErrEmptyText  = errors.New("preferences: preference text is empty")
	ErrSourceGone = errors.New("preferences: every cited source turn is unavailable")
	ErrWrongState = errors.New("preferences: record state does not allow this")
)

// Normalize returns the exact-match form of text: lowercase, internal whitespace
// runs collapsed to one space, leading and trailing whitespace trimmed. Punctuation
// is significant.
func Normalize(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(text)), " ")
}

// Fingerprint is hex sha256 over Normalize(text) as UTF-8.
func Fingerprint(text string) string {
	sum := sha256.Sum256([]byte(Normalize(text)))
	return hex.EncodeToString(sum[:])
}

// OpenInput opens the ledger at path.
type OpenInput struct {
	Path string
	// Now is the clock for created/updated stamps. Nil means time.Now.
	Now func() time.Time
}

// Store is the host-local preference ledger over one SQLite file. It is the
// single writer: every mutation runs in one transaction, and uniqueness of active
// text and of the idempotency tuple is enforced by the schema.
type Store struct {
	db     *sql.DB
	hostID string
	now    func() time.Time
}

// ProposeInput is one validated candidate, or one converted suggestion.
type ProposeInput struct {
	// Text is the candidate's proposed wording.
	Text string
	// Source is the immutable provenance (origin, ids, rationale, citations).
	Source Source
}

// ApproveInput is one approval. Text is the reviewed wording ("" keeps the
// stored Text). SourceAvailable is the agent side's recheck of the cited turns;
// false refuses an inferred proposal with ErrSourceGone.
type ApproveInput struct {
	ID              string
	Revision        int64
	Text            string
	SourceAvailable bool
}

// Ledger is what the session's preference operations need. *Store satisfies it;
// a stub satisfies it in tests.
type Ledger interface {
	HostID() string
	List(ctx context.Context) ([]Record, error)
	Active(ctx context.Context) ([]Record, error)
	Propose(ctx context.Context, in ProposeInput) (Record, bool, error)
	ProposalFor(ctx context.Context, projectID int64, sessionID, reflectionID string, candidateIdx int) (Record, bool, error)
	CreateManual(ctx context.Context, text string) (Record, bool, error)
	Edit(ctx context.Context, id string, revision int64, text string) (Record, error)
	Approve(ctx context.Context, in ApproveInput) (Record, bool, error)
	Dismiss(ctx context.Context, id string, revision int64) (Record, error)
	Forget(ctx context.Context, id string, revision int64) (Record, error)
	Convert(ctx context.Context, projectID, suggestionID int64, lesson string) (Record, bool, error)
}
