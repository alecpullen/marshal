package recall

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	PageSize             = 10
	ChunkSize            = 5
	SnippetMax           = 500
	QuoteMax             = 8 * 1024
	QuoteTruncatedMarker = "[quote truncated at 8 KiB]"
)

var (
	ErrSourceUnavailable = errors.New("recall: the source is no longer available")
	ErrNoRoom            = errors.New("recall: the draft has no room for a quote")
	ErrEmptyQuery        = errors.New("recall: the query is empty")
)

// Turn is one corpus turn before ranking.
type Turn struct {
	SessionID     string
	GenerationID  string
	GenerationSeq int
	TurnSeq       int
	MessageID     int64
	Role          string
	Content       string
	CreatedAt     time.Time
	Live          bool

	// score is the occurrence count Rank computed; Cursor reads it so a
	// page's cursor carries the score it was ranked with.
	score int
}

// FindPhrase finds the first case-insensitive occurrence of phrase in content
// and counts all occurrences. ok is false when phrase does not occur (or is
// empty).
func FindPhrase(content, phrase string) (start, end, count int, ok bool) {
	if phrase == "" {
		return 0, 0, 0, false
	}
	c := []rune(content)
	p := []rune(phrase)
	lc := make([]rune, len(c))
	for i, r := range c {
		lc[i] = unicode.ToLower(r)
	}
	lp := make([]rune, len(p))
	for i, r := range p {
		lp[i] = unicode.ToLower(r)
	}
	first := -1
	for i := 0; i+len(lp) <= len(lc); {
		if runesEqual(lc[i:i+len(lp)], lp) {
			if first == -1 {
				first = i
				end = i + len(lp)
			}
			count++
			i += len(lp)
			continue
		}
		i++
	}
	if first == -1 {
		return 0, 0, 0, false
	}
	return first, end, count, true
}

func runesEqual(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Snippet returns up to SnippetMax runes of content around the first match,
// with OmittedBefore/OmittedAfter set when it cut text from either side.
func Snippet(content, phrase string) (snippetParts, bool) {
	start, end, _, ok := FindPhrase(content, phrase)
	if !ok {
		return snippetParts{}, false
	}
	runes := []rune(content)
	winStart := start - SnippetMax/2
	if winStart < 0 {
		winStart = 0
	}
	winEnd := winStart + SnippetMax
	if winEnd > len(runes) {
		winEnd = len(runes)
	}
	if start > winEnd {
		start = winEnd
	}
	if end > winEnd {
		end = winEnd
	}
	return snippetParts{
		Before:        string(runes[winStart:start]),
		Match:         string(runes[start:end]),
		After:         string(runes[end:winEnd]),
		OmittedBefore: winStart > 0,
		OmittedAfter:  winEnd < len(runes),
	}, true
}

// snippetParts is Snippet's return: the text before, the matched phrase and the
// text after, each ready to be encoded as acpwire.RecallSnippet.
type snippetParts struct {
	Before, Match, After        string
	OmittedBefore, OmittedAfter bool
}

// Score is the number of case-insensitive occurrences of phrase in content.
func Score(content, phrase string) int {
	_, _, count, ok := FindPhrase(content, phrase)
	if !ok {
		return 0
	}
	return count
}

// Rank orders turns by Score descending, then CreatedAt newest first, then
// SessionID, GenerationSeq, TurnSeq and MessageID ascending.
func Rank(turns []Turn, phrase string) []Turn {
	out := make([]Turn, len(turns))
	copy(out, turns)
	for i := range out {
		out[i].score = Score(out[i].Content, phrase)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return rankBefore(out[i], out[j])
	})
	return out
}

func rankBefore(a, b Turn) bool {
	if a.score != b.score {
		return a.score > b.score
	}
	at, bt := a.CreatedAt.UTC(), b.CreatedAt.UTC()
	if !at.Equal(bt) {
		return at.After(bt)
	}
	return identityBefore(a, b)
}

func identityBefore(a, b Turn) bool {
	if a.SessionID != b.SessionID {
		return a.SessionID < b.SessionID
	}
	if a.GenerationSeq != b.GenerationSeq {
		return a.GenerationSeq < b.GenerationSeq
	}
	if a.TurnSeq != b.TurnSeq {
		return a.TurnSeq < b.TurnSeq
	}
	if a.MessageID != b.MessageID {
		return a.MessageID < b.MessageID
	}
	return false
}

// Dedupe collapses live and archived copies of one turn. Within a session and
// role, turns of both corpora are grouped by content and ordered oldest first;
// the k-th live and the k-th archived copy of the same content are one turn,
// kept with the archived identity (Live=false). Distinct turns are never merged.
func Dedupe(live, archived []Turn) []Turn {
	type groupKey struct {
		session, role, content string
	}
	group := func(turns []Turn) map[groupKey][]Turn {
		groups := map[groupKey][]Turn{}
		for _, t := range turns {
			k := groupKey{t.SessionID, t.Role, t.Content}
			groups[k] = append(groups[k], t)
		}
		for _, list := range groups {
			sort.SliceStable(list, func(i, j int) bool {
				return list[i].CreatedAt.UTC().Before(list[j].CreatedAt.UTC())
			})
		}
		return groups
	}
	liveGroups := group(live)
	archivedGroups := group(archived)

	out := make([]Turn, 0, len(live)+len(archived))
	for k, list := range liveGroups {
		paired := len(archivedGroups[k])
		for i := paired; i < len(list); i++ {
			out = append(out, list[i])
		}
	}
	for _, list := range archivedGroups {
		out = append(out, list...)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		at, bt := a.CreatedAt.UTC(), b.CreatedAt.UTC()
		if !at.Equal(bt) {
			return at.Before(bt)
		}
		if a.Live != b.Live {
			return !a.Live
		}
		return identityBefore(a, b)
	})
	return out
}

// cursorState is Cursor's opaque payload: the position after a ranked page.
type cursorState struct {
	Score         int    `json:"score"`
	CreatedAt     int64  `json:"createdAt"`
	SessionID     string `json:"sessionId"`
	GenerationID  string `json:"generationId,omitempty"`
	GenerationSeq int    `json:"generationSeq,omitempty"`
	TurnSeq       int    `json:"turnSeq"`
	MessageID     int64  `json:"messageId,omitempty"`
	Live          bool   `json:"live,omitempty"`
}

// Cursor encodes the position after the last turn of page in ranked; After
// returns the turns strictly after that cursor, in the same order.
func Cursor(ranked []Turn, page []Turn) string {
	if len(page) == 0 {
		return ""
	}
	last := page[len(page)-1]
	score := last.score
	for _, t := range ranked {
		if sameIdentity(t, last) {
			score = t.score
			break
		}
	}
	raw, err := json.Marshal(cursorState{
		Score:         score,
		CreatedAt:     last.CreatedAt.UTC().UnixNano(),
		SessionID:     last.SessionID,
		GenerationID:  last.GenerationID,
		GenerationSeq: last.GenerationSeq,
		TurnSeq:       last.TurnSeq,
		MessageID:     last.MessageID,
		Live:          last.Live,
	})
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// After returns the turns strictly after cursor in the ranked order; an
// unparseable cursor returns the whole ranked list.
func After(ranked []Turn, cursor string) []Turn {
	if cursor == "" {
		return ranked
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return ranked
	}
	var st cursorState
	if err := json.Unmarshal(raw, &st); err != nil {
		return ranked
	}
	for i, t := range ranked {
		if t.SessionID == st.SessionID &&
			t.GenerationID == st.GenerationID &&
			t.GenerationSeq == st.GenerationSeq &&
			t.TurnSeq == st.TurnSeq &&
			t.MessageID == st.MessageID &&
			t.Live == st.Live {
			return ranked[i+1:]
		}
	}
	// The cursor's turn is no longer ranked: fall back to the rank ordering
	// itself, so the remaining hits stay strictly after the cursor.
	out := make([]Turn, 0, len(ranked))
	for _, t := range ranked {
		if rankedAfter(t, st) {
			out = append(out, t)
		}
	}
	return out
}

func sameIdentity(a, b Turn) bool {
	return a.SessionID == b.SessionID &&
		a.GenerationID == b.GenerationID &&
		a.GenerationSeq == b.GenerationSeq &&
		a.TurnSeq == b.TurnSeq &&
		a.MessageID == b.MessageID &&
		a.Live == b.Live
}

func rankedAfter(t Turn, st cursorState) bool {
	if t.score != st.Score {
		return t.score < st.Score
	}
	at := t.CreatedAt.UTC().UnixNano()
	if at != st.CreatedAt {
		return at < st.CreatedAt
	}
	cur := Turn{
		SessionID:     st.SessionID,
		GenerationID:  st.GenerationID,
		GenerationSeq: st.GenerationSeq,
		TurnSeq:       st.TurnSeq,
		MessageID:     st.MessageID,
		Live:          st.Live,
	}
	return identityBefore(cur, t)
}

// Citation is the visible citation line for a quoted turn.
func Citation(t Turn) string {
	if t.Live {
		return fmt.Sprintf("[session %s · live turn %d · %s]", t.SessionID, t.MessageID, t.Role)
	}
	return fmt.Sprintf("[session %s · generation %d · turn %d · %s]", t.SessionID, t.GenerationSeq, t.TurnSeq, t.Role)
}

// Quote appends selected turns to existingDraft after a blank line, each with
// its Citation line. At most QuoteMax bytes of turn text are quoted (citations
// excluded); the crossing turn is cut at a rune boundary with
// QuoteTruncatedMarker, and omitted counts the selected turns left out.
// ErrNoRoom is returned when existingDraft leaves no room for any turn text;
// ErrSourceUnavailable is returned when a selected turn has blank content.
func Quote(selected []Turn, existingDraft string) (text string, truncated bool, omitted int, err error) {
	for _, t := range selected {
		if strings.TrimSpace(t.Content) == "" {
			return "", false, 0, ErrSourceUnavailable
		}
	}
	if len(selected) == 0 {
		return existingDraft, false, 0, nil
	}
	separator := ""
	if existingDraft != "" {
		separator = "\n\n"
	}
	budget := QuoteMax - len(existingDraft) - len(separator)
	if budget <= 0 {
		return "", false, 0, ErrNoRoom
	}

	var b strings.Builder
	b.WriteString(existingDraft)
	b.WriteString(separator)
	used := 0
	blocks := 0
	for i, t := range selected {
		rest := budget - used
		if len(t.Content) <= rest {
			if blocks > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString(Citation(t))
			b.WriteString("\n")
			b.WriteString(t.Content)
			used += len(t.Content)
			blocks++
			continue
		}
		if blocks > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(Citation(t))
		b.WriteString("\n")
		b.WriteString(truncateRunes(t.Content, rest))
		b.WriteString("\n")
		b.WriteString(QuoteTruncatedMarker)
		omitted = len(selected) - i - 1
		if omitted > 0 {
			fmt.Fprintf(&b, " (%d turns omitted)", omitted)
		}
		truncated = true
		break
	}
	return b.String(), truncated, omitted, nil
}

// truncateRunes returns at most maxBytes bytes of s, cut at a rune boundary.
func truncateRunes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		n = i
	}
	// n is the start of the last rune beginning within maxBytes; include it
	// only when the whole rune fits.
	_, size := firstRune(s[n:])
	if n+size <= maxBytes {
		return s[:n+size]
	}
	return s[:n]
}

func firstRune(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}
