package reflection

import (
	"encoding/json"
	"strconv"
	"time"
	"unicode/utf8"

	"marshal/internal/app/session"
)

const (
	// MaxTurns is the fixed eight-turn evidence window ceiling.
	MaxTurns = 8
	// MaxEvidenceBytes is the fixed 8 KiB budget for the serialized evidence
	// block, turn labels and outcome labels included.
	MaxEvidenceBytes = 8192
	// MaxOutputTokens is the fixed output-token request ceiling.
	MaxOutputTokens = 1024
	// MaxResponseBytes is the fixed response-text cap, enforced whatever the
	// adapter did with MaxOutputTokens.
	MaxResponseBytes = 8192
	// MaxLessons is the fixed lesson ceiling: at most three, no preferences
	// counted against it.
	MaxLessons = 3
	// Deadline is the fixed model-inference deadline.
	Deadline = 60 * time.Second
)

// TurnRef is one selected completed conversational turn: its stable reference
// within the session, its textual user message, its completed final assistant
// answer, and the structured outcomes recorded against the turn.
type TurnRef struct {
	Ref      string
	User     string
	Answer   string
	Outcomes []Outcome // recorded verification outcomes only
}

// Outcome is one recorded test verdict with the tool call that recorded it. A
// claim in the assistant's prose is absent here and stays a claim.
type Outcome struct {
	Tool    string
	Summary string
	Passed  bool
}

// Evidence is the bounded review input. Generation, FirstTurn and LastTurn are
// the actual range supplied; Clipped records text clipped for the budget and
// Omitted records turns inside the selected window omitted for it.
type Evidence struct {
	Generation string
	FirstTurn  string
	LastTurn   string
	Turns      []TurnRef
	Clipped    bool
	Omitted    bool
}

// Snapshot selects at most MaxTurns most recent completed conversational turns
// of the active branch of the active generation, newest first, fills
// MaxEvidenceBytes newest first and clips only on valid UTF-8 boundaries. It
// never selects a turn without a completed, non-salvaged final assistant
// answer, never selects a prior generation or another branch, and never selects
// a ContentTypeReflection entry, a steering message, a background report or a
// synthetic notice.
//
// outcomes maps a turn's final assistant message ID to the verification
// outcomes recorded against that turn.
func Snapshot(messages []session.Message, generation string, outcomes map[int64][]Outcome) Evidence {
	msgs := activeBranch(messages)
	cands := make([]TurnRef, 0, MaxTurns)
	var pending *session.Message
	for i := len(msgs) - 1; i >= 0 && len(cands) < MaxTurns; i-- {
		m := msgs[i]
		// The generation boundary is carried by the compaction marker on
		// the active branch; older messages belong to a prior generation.
		if m.Role == session.RoleSystem && m.ContentType == session.ContentTypeCompaction {
			break
		}
		if skipEvidenceMessage(m) {
			continue
		}
		if m.Role == session.RoleUser && isTurnBoundary(m) {
			if pending != nil {
				t := TurnRef{
					Ref:    strconv.FormatInt(m.ID, 10),
					User:   m.Content,
					Answer: pending.Content,
				}
				if outs := outcomes[pending.ID]; len(outs) > 0 {
					t.Outcomes = append([]Outcome(nil), outs...)
				}
				cands = append(cands, t)
				pending = nil
			}
			continue
		}
		if m.Role == session.RoleAssistant && m.Final && !m.Salvaged && m.Content != "" {
			if pending == nil {
				answer := m
				pending = &answer
			}
		}
	}
	if len(cands) == 0 {
		return Evidence{Generation: generation}
	}
	return applyBudget(generation, cands)
}

// activeBranch follows parent links from the supplied leaf back to the root and
// keeps only messages on that chain. It leaves flat slices (no intra-slice
// parent links) untouched so lightweight fixtures still work.
func activeBranch(messages []session.Message) []session.Message {
	if len(messages) <= 1 {
		return messages
	}
	byID := make(map[int64]session.Message, len(messages))
	for _, m := range messages {
		byID[m.ID] = m
	}
	leaf := messages[len(messages)-1]
	chain := make(map[int64]bool, len(messages))
	cur := leaf
	for {
		if chain[cur.ID] {
			break
		}
		chain[cur.ID] = true
		if cur.ParentID == 0 {
			break
		}
		next, ok := byID[cur.ParentID]
		if !ok {
			break
		}
		cur = next
	}
	if len(chain) <= 1 || len(chain) == len(messages) {
		return messages
	}
	out := make([]session.Message, 0, len(chain))
	for _, m := range messages {
		if chain[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

func skipEvidenceMessage(m session.Message) bool {
	switch m.ContentType {
	case session.ContentTypeReflection,
		session.ContentTypeNarration,
		session.ContentTypeSubagentNotice,
		session.ContentTypeSkill,
		session.ContentTypeSkillBody:
		return true
	}
	return false
}

func isTurnBoundary(m session.Message) bool {
	if m.Role != session.RoleUser {
		return false
	}
	switch m.ContentType {
	case "", session.ContentTypePlain, session.ContentTypeMarkdown:
		return true
	}
	return false
}

func applyBudget(generation string, cands []TurnRef) Evidence {
	full := buildEvidence(generation, cands, false, false)
	if evidenceSize(full) <= MaxEvidenceBytes {
		return full
	}
	whole := 0
	for n := len(cands); n >= 1; n-- {
		ev := buildEvidence(generation, cands[:n], false, n < len(cands))
		if evidenceSize(ev) <= MaxEvidenceBytes {
			whole = n
			break
		}
	}
	// Try to clip the next older turn into the remaining budget.
	if whole < len(cands) {
		omitted := whole+1 < len(cands)
		if clipped, ok := clipTurn(generation, cands[:whole], cands[whole], omitted); ok {
			return buildEvidence(generation, append(append([]TurnRef(nil), cands[:whole]...), clipped), true, omitted)
		}
	}
	// Drop the whole candidate and every older one.
	return buildEvidence(generation, cands[:whole], false, true)
}

// buildEvidence orders the newest-first turns chronologically and records the
// actual supplied range.
func buildEvidence(generation string, newestFirst []TurnRef, clipped, omitted bool) Evidence {
	turns := make([]TurnRef, len(newestFirst))
	for i := range newestFirst {
		turns[len(newestFirst)-1-i] = newestFirst[i]
	}
	ev := Evidence{
		Generation: generation,
		Turns:      turns,
		Clipped:    clipped,
		Omitted:    omitted,
	}
	if len(turns) > 0 {
		ev.FirstTurn = turns[0].Ref
		ev.LastTurn = turns[len(turns)-1].Ref
	}
	return ev
}

func evidenceSize(ev Evidence) int {
	raw, err := json.Marshal(ev)
	if err != nil {
		return MaxEvidenceBytes + 1
	}
	return len(raw)
}

func evidenceFits(generation string, newestFirst []TurnRef, clipped, omitted bool) bool {
	return evidenceSize(buildEvidence(generation, newestFirst, clipped, omitted)) <= MaxEvidenceBytes
}

// clipTurn tries to keep as much of t's text as fits in the remaining budget
// on valid UTF-8 boundaries.
func clipTurn(generation string, base []TurnRef, t TurnRef, omitted bool) (TurnRef, bool) {
	probe := append(append([]TurnRef(nil), base...), TurnRef{Ref: t.Ref, Outcomes: t.Outcomes})
	if !evidenceFits(generation, probe, true, omitted) {
		return TurnRef{}, false
	}
	// Keep the shorter field whole while clipping the longer one first.
	clipUser := len(t.User) >= len(t.Answer)
	var field string
	var assign func(*TurnRef, string)
	if clipUser {
		field = t.User
		assign = func(tr *TurnRef, s string) { tr.User = s }
	} else {
		field = t.Answer
		assign = func(tr *TurnRef, s string) { tr.Answer = s }
	}
	fits := func(cand TurnRef) bool {
		probe := append(append([]TurnRef(nil), base...), cand)
		return evidenceFits(generation, probe, true, omitted)
	}

	withoutField := t
	assign(&withoutField, "")
	if fits(withoutField) {
		prefix := maxPrefix(field, func(p string) bool {
			cand := t
			assign(&cand, p)
			return fits(cand)
		})
		out := t
		assign(&out, prefix)
		if out.User == "" && out.Answer == "" {
			return TurnRef{}, false
		}
		return out, true
	}

	// Keeping the shorter field whole does not fit either. Try clipping the
	// longer field with the other one empty, and if that yields nothing, try
	// the other field.
	empty := t
	empty.User = ""
	empty.Answer = ""
	if !fits(empty) {
		return TurnRef{}, false
	}
	prefix := maxPrefix(field, func(p string) bool {
		cand := empty
		assign(&cand, p)
		return fits(cand)
	})
	if prefix != "" {
		cand := empty
		assign(&cand, prefix)
		return cand, true
	}
	var otherField string
	var otherAssign func(*TurnRef, string)
	if clipUser {
		// User is the longer field; the other field is Answer.
		otherField = t.Answer
		otherAssign = func(tr *TurnRef, s string) { tr.Answer = s }
	} else {
		// Answer is the longer field; the other field is User.
		otherField = t.User
		otherAssign = func(tr *TurnRef, s string) { tr.User = s }
	}
	prefix = maxPrefix(otherField, func(p string) bool {
		cand := empty
		otherAssign(&cand, p)
		return fits(cand)
	})
	if prefix == "" {
		return TurnRef{}, false
	}
	cand := empty
	otherAssign(&cand, prefix)
	return cand, true
}

func maxPrefix(s string, fits func(string) bool) string {
	lo, hi := 0, len(s)
	best := ""
	for lo <= hi {
		mid := (lo + hi) / 2
		prefix := truncateUTF8(s, mid)
		if fits(prefix) {
			best = prefix
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best
}

// truncateUTF8 returns at most n bytes of s, ending on a valid UTF-8 boundary.
func truncateUTF8(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) > n {
		s = s[:n]
	}
	for len(s) > 0 && !utf8.ValidString(s) {
		_, size := utf8.DecodeLastRuneInString(s)
		if size <= 0 {
			break
		}
		s = s[:len(s)-size]
	}
	return s
}
