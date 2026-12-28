package bridge

// What Marshal said (docs/marshal-page P7, P9): the watch keeps the words of
// each update it sent and of its answer to the person's newest message, so the
// Factory watch box reads no transcript to show them. Only the words are kept:
// the turn itself stays in the conversation.

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

// The bounds the contract states for the two texts the watch keeps.
const (
	marshalUpdateTextLimit = 240
	marshalReplyTextLimit  = 600
)

// marshalTurnTextWait bounds the read of what the turn that just ended said.
var marshalTurnTextWait = 10 * time.Second

var (
	marshalLinkRE   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	marshalBoldRE   = regexp.MustCompile(`\*\*([^*]+)\*\*|__([^_]+)__`)
	marshalInlineRE = regexp.MustCompile("`([^`]*)`")
	marshalListRE   = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+`)
	marshalHeadRE   = regexp.MustCompile(`^\s*#{1,6}\s+`)
)

// marshalPlainText is a message as a small box shows it: its paragraphs joined
// by a space, without Markdown's marks for bold, code, headings, list items and
// links (a link keeps its words), cut at a word with "…" past limit characters.
// A fenced code block becomes nothing, so the box never shows half of one.
func marshalPlainText(message string, limit int) string {
	if limit <= 0 {
		return ""
	}
	text := strings.ReplaceAll(message, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	lines := strings.Split(text, "\n")
	kept := make([]string, 0, len(lines))
	fenced := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		kept = append(kept, marshalStripLineMarks(line))
	}

	paragraphs := make([]string, 0)
	current := make([]string, 0)
	flush := func() {
		if len(current) == 0 {
			return
		}
		chunk := marshalPlainParagraph(strings.Join(current, " "))
		if chunk != "" {
			paragraphs = append(paragraphs, chunk)
		}
		current = current[:0]
	}
	for _, line := range kept {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		current = append(current, line)
	}
	flush()

	plain := strings.Join(strings.Fields(strings.Join(paragraphs, " ")), " ")
	return marshalCutAtWord(plain, limit)
}

// marshalStripLineMarks removes what marks a whole line as a heading or a list
// item, leaving the line's words.
func marshalStripLineMarks(line string) string {
	line = marshalHeadRE.ReplaceAllString(line, "")
	line = marshalListRE.ReplaceAllString(line, "")
	return line
}

// marshalPlainParagraph removes inline Markdown from one paragraph. An inline
// code span is kept as it was, so marks inside it are not read as formatting.
func marshalPlainParagraph(p string) string {
	var codes []string
	p = marshalInlineRE.ReplaceAllStringFunc(p, func(m string) string {
		inner := strings.TrimSuffix(strings.TrimPrefix(m, "`"), "`")
		codes = append(codes, inner)
		return "\x00" + strconv.Itoa(len(codes)-1) + "\x00"
	})
	p = marshalLinkRE.ReplaceAllString(p, "$1")
	p = marshalBoldRE.ReplaceAllStringFunc(p, func(m string) string {
		if strings.HasPrefix(m, "**") {
			return strings.TrimSuffix(strings.TrimPrefix(m, "**"), "**")
		}
		return strings.TrimSuffix(strings.TrimPrefix(m, "__"), "__")
	})
	for n, code := range codes {
		p = strings.ReplaceAll(p, "\x00"+strconv.Itoa(n)+"\x00", code)
	}
	return p
}

// marshalCutAtWord cuts a plain text past limit runes at the last whole word
// before the limit, and marks the cut with "…". A text with no space before the
// limit is cut at the limit, always on a rune boundary.
func marshalCutAtWord(s string, limit int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	runes := []rune(s)
	cut := runes[:limit]
	n := len(cut)
	for n > 0 && cut[n-1] != ' ' {
		n--
	}
	if n > 0 {
		cut = cut[:n-1]
	}
	return strings.TrimSpace(string(cut)) + "…"
}

// marshalTurnBefore notes the turn the session finished last before a dispatch
// starts, so its words are kept only if the dispatch finished a different turn.
// ok is false when the last turn cannot be read: an unread start cannot tell a
// stale turn from the dispatch's own.
func marshalTurnBefore(ctx context.Context, reg *Registry, sessionID string) (string, bool) {
	if reg == nil || strings.TrimSpace(sessionID) == "" {
		return "", false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, marshalTurnTextWait)
	defer cancel()
	state, err := reg.Turn(ctx, sessionID)
	if err != nil {
		return "", false
	}
	if state.Last == nil {
		return "", true
	}
	return state.Last.TurnID, true
}

// marshalTurnText reads what the turn that just ended said, "" when it cannot
// be read within ten seconds, when the turn did not end normally, or when the
// session's last finished turn is still the one beforeTurnID named (a dispatch
// that failed before the agent ran a turn leaves the previous turn in Last).
func marshalTurnText(ctx context.Context, reg *Registry, sessionID, beforeTurnID string) string {
	if reg == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, marshalTurnTextWait)
	defer cancel()
	state, err := reg.Turn(ctx, sessionID)
	if err != nil || state.Last == nil {
		return ""
	}
	if state.Last.TurnID == beforeTurnID {
		return ""
	}
	if state.Last.StopReason != "end_turn" {
		return ""
	}
	return state.Last.FinalMessage
}

// marshalKeepUpdateText stores the words of update id. An update that is gone,
// or an empty text, writes nothing; a stored text answers a visible change, so
// clients read the watch again.
func (s *Server) marshalKeepUpdateText(store *marshalWatchStore, id, text string) {
	id = strings.TrimSpace(id)
	if store == nil || id == "" {
		return
	}
	plain := marshalPlainText(text, marshalUpdateTextLimit)
	if plain == "" {
		return
	}
	_, _ = store.WatcherApply(func(w *marshalWatcherEdit) (bool, bool) {
		for n := range w.Watching.Updates {
			if w.Watching.Updates[n].ID != id {
				continue
			}
			if w.Watching.Updates[n].Text == plain {
				return false, false
			}
			w.Watching.Updates[n].Text = plain
			return true, true
		}
		return false, false
	})
}

// marshalReplyDispatch wraps the dispatch of a person's message to Factory
// watch, so its answer is kept when the turn ends. It answers dispatch itself
// for any other session, for a nil dispatch and for an empty request id.
func (s *Server) marshalReplyDispatch(reg *Registry, sessionID, requestID string, dispatch func()) func() {
	if dispatch == nil || strings.TrimSpace(requestID) == "" {
		return dispatch
	}
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return dispatch
	}
	conversation, ok := s.coordinatorPrimaryConversation(svc)
	if !ok || conversation.Session != strings.TrimSpace(sessionID) {
		return dispatch
	}
	return func() {
		before, ok := marshalTurnBefore(context.Background(), reg, sessionID)
		dispatch()
		if !ok {
			return
		}
		text := marshalTurnText(context.Background(), reg, sessionID, before)
		plain := marshalPlainText(text, marshalReplyTextLimit)
		if plain == "" {
			return
		}
		store, err := s.marshalWatchAvailable()
		if err != nil {
			return
		}
		now := s.coordinatorNow().UTC()
		_, _ = store.WatcherApply(func(w *marshalWatcherEdit) (bool, bool) {
			if w.Watching.Reply != nil && w.Watching.Reply.RequestID == requestID && w.Watching.Reply.Text == plain {
				return false, false
			}
			w.Watching.Reply = &contract.MarshalReply{RequestID: requestID, Text: plain, At: now}
			return true, true
		})
	}
}
