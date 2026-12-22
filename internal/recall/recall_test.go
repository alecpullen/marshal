package recall

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func testTurn(session, content string, at time.Time) Turn {
	return Turn{
		SessionID: session,
		Role:      "user",
		Content:   content,
		CreatedAt: at,
		Live:      true,
	}
}

func TestFindPhraseLiteral(t *testing.T) {
	content := "We saw the Daemon Reconnect happen today. A daemon, AND later, a reconnect."
	start, end, count, ok := FindPhrase(content, "daemon reconnect")
	if !ok {
		t.Fatal("expected phrase match")
	}
	if count != 1 {
		t.Errorf("count = %d, want 1", count)
	}
	if got := string([]rune(content)[start:end]); got != "Daemon Reconnect" {
		t.Errorf("matched text = %q, want %q", got, "Daemon Reconnect")
	}
	if _, _, _, ok := FindPhrase(content, "daemon AND reconnect"); ok {
		t.Errorf("literal phrase should not match daemon AND reconnect")
	}
	if _, _, _, ok := FindPhrase(content, "daemon restart"); ok {
		t.Errorf("non-adjacent phrase should not match")
	}
	if _, _, _, ok := FindPhrase(content, ""); ok {
		t.Errorf("empty phrase should not match")
	}
}

func TestRankScoreThenNewest(t *testing.T) {
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	two := testTurn("s1", "phrase phrase", base.Add(1*time.Minute))
	oneOld := testTurn("s1", "one phrase", base)
	oneNew := testTurn("s2", "one phrase", base.Add(2*time.Minute))

	ranked := Rank([]Turn{oneOld, oneNew, two}, "phrase")
	if len(ranked) != 3 {
		t.Fatalf("ranked len = %d, want 3", len(ranked))
	}
	if ranked[0].Content != two.Content {
		t.Errorf("ranked[0] = %q, want two-occurrence turn", ranked[0].Content)
	}
	if ranked[1].SessionID != "s2" || ranked[2].SessionID != "s1" {
		t.Errorf("equal scores should order newest first: got %q then %q", ranked[1].SessionID, ranked[2].SessionID)
	}

	// Identity tiebreak: equal score and equal time, SessionID ascending.
	a := testTurn("a", "phrase", base)
	b := testTurn("b", "phrase", base)
	ranked = Rank([]Turn{b, a}, "phrase")
	if ranked[0].SessionID != "a" || ranked[1].SessionID != "b" {
		t.Errorf("identity tiebreak failed: %q then %q", ranked[0].SessionID, ranked[1].SessionID)
	}
}

func TestSnippetBoundedAndMarked(t *testing.T) {
	// Match at the end of a 2000-rune turn: OmittedBefore.
	long := strings.Repeat("x", 1990) + " needle"
	parts, ok := Snippet(long, "needle")
	if !ok {
		t.Fatal("expected snippet match")
	}
	total := len([]rune(parts.Before + parts.Match + parts.After))
	if total > SnippetMax {
		t.Errorf("snippet runes = %d, want <= %d", total, SnippetMax)
	}
	if !parts.OmittedBefore || parts.OmittedAfter {
		t.Errorf("end match flags = before:%v after:%v, want before:true after:false", parts.OmittedBefore, parts.OmittedAfter)
	}

	// Match at the start: OmittedAfter.
	atStart := "needle " + strings.Repeat("x", 1990)
	parts, ok = Snippet(atStart, "needle")
	if !ok {
		t.Fatal("expected snippet match")
	}
	if parts.OmittedBefore || !parts.OmittedAfter {
		t.Errorf("start match flags = before:%v after:%v, want before:false after:true", parts.OmittedBefore, parts.OmittedAfter)
	}

	// Short turn: neither side omitted.
	parts, ok = Snippet("a needle b", "needle")
	if !ok {
		t.Fatal("expected snippet match")
	}
	if parts.OmittedBefore || parts.OmittedAfter {
		t.Errorf("short snippet flags = before:%v after:%v, want both false", parts.OmittedBefore, parts.OmittedAfter)
	}
	if parts.Before != "a " || parts.Match != "needle" || parts.After != " b" {
		t.Errorf("short snippet parts = %+v", parts)
	}
}

func TestDedupePairsLiveAndArchive(t *testing.T) {
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	live := Turn{
		SessionID: "s1", Role: "user", Content: "same words",
		CreatedAt: base, Live: true, MessageID: 7, TurnSeq: 1,
	}
	archived := Turn{
		SessionID: "s1", Role: "user", Content: "same words",
		CreatedAt: base, GenerationID: "g1", GenerationSeq: 2, TurnSeq: 4,
	}
	got := Dedupe([]Turn{live}, []Turn{archived})
	if len(got) != 1 {
		t.Fatalf("dedupe len = %d, want 1", len(got))
	}
	if got[0].Live || got[0].GenerationID != "g1" {
		t.Errorf("dedupe kept %+v, want archived identity", got[0])
	}

	// Same content repeated twice in both corpora yields two entries.
	liveTwo := []Turn{
		{SessionID: "s1", Role: "user", Content: "twice", CreatedAt: base, Live: true, MessageID: 1},
		{SessionID: "s1", Role: "user", Content: "twice", CreatedAt: base.Add(time.Minute), Live: true, MessageID: 2},
	}
	archivedTwo := []Turn{
		{SessionID: "s1", Role: "user", Content: "twice", CreatedAt: base, GenerationID: "g1", GenerationSeq: 1, TurnSeq: 1},
		{SessionID: "s1", Role: "user", Content: "twice", CreatedAt: base.Add(time.Minute), GenerationID: "g1", GenerationSeq: 1, TurnSeq: 3},
	}
	got = Dedupe(liveTwo, archivedTwo)
	if len(got) != 2 {
		t.Fatalf("repeated content dedupe len = %d, want 2", len(got))
	}
	for _, turn := range got {
		if turn.Live {
			t.Errorf("repeated content kept live identity: %+v", turn)
		}
	}

	// Order-permuted input yields the same output.
	permuted := Dedupe([]Turn{liveTwo[1], liveTwo[0]}, []Turn{archivedTwo[1], archivedTwo[0]})
	if !reflect.DeepEqual(got, permuted) {
		t.Errorf("permuted dedupe differs:\n got %+v\nwant %+v", permuted, got)
	}
}

func TestCursorPaginationStable(t *testing.T) {
	base := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	var turns []Turn
	for i := 0; i < 25; i++ {
		turns = append(turns, Turn{
			SessionID: "s1", Role: "user", Content: "one phrase here",
			CreatedAt:    base.Add(time.Duration(i) * time.Minute),
			GenerationID: "g1", GenerationSeq: 1, TurnSeq: i,
		})
	}
	ranked := Rank(turns, "phrase")
	seen := map[int]bool{}
	var firstPage []Turn
	var cursor string
	rest := ranked
	for pageNo := 0; len(rest) > 0; pageNo++ {
		page := rest
		if len(page) > PageSize {
			page = page[:PageSize]
		}
		if pageNo == 0 {
			firstPage = page
		}
		for _, turn := range page {
			if seen[turn.TurnSeq] {
				t.Errorf("turn %d appeared twice", turn.TurnSeq)
			}
			seen[turn.TurnSeq] = true
		}
		cursor = Cursor(ranked, page)
		rest = After(ranked, cursor)
	}
	if len(seen) != 25 {
		t.Fatalf("pagination covered %d hits, want 25", len(seen))
	}

	// Insert a newer hit after page 1: the cursor must not repeat or skip
	// a page-1 hit.
	newer := Turn{
		SessionID: "s1", Role: "user", Content: "one phrase here",
		CreatedAt:    base.Add(100 * time.Minute),
		GenerationID: "g1", GenerationSeq: 1, TurnSeq: 99,
	}
	newRanked := Rank(append(turns, newer), "phrase")
	afterNewer := After(newRanked, Cursor(ranked, firstPage))
	inPageOne := map[int]bool{}
	for _, t := range firstPage {
		inPageOne[t.TurnSeq] = true
	}
	for _, turn := range afterNewer {
		if inPageOne[turn.TurnSeq] {
			t.Errorf("page-1 hit %d repeated after inserting a newer hit", turn.TurnSeq)
		}
	}
	if len(afterNewer) != 15 {
		t.Errorf("remaining hits after page 1 = %d, want 15", len(afterNewer))
	}
}

func TestQuoteAppendsAndCites(t *testing.T) {
	first := Turn{
		SessionID: "s1", Role: "user", Content: "first selected",
		GenerationID: "g1", GenerationSeq: 2, TurnSeq: 3,
		CreatedAt: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
	}
	second := Turn{
		SessionID: "s2", Role: "assistant", Content: "second selected",
		MessageID: 9, Live: true,
		CreatedAt: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC),
	}
	text, truncated, omitted, err := Quote([]Turn{first, second}, "existing draft")
	if err != nil {
		t.Fatalf("Quote: %v", err)
	}
	if truncated || omitted != 0 {
		t.Errorf("unexpected truncation: truncated=%v omitted=%d", truncated, omitted)
	}
	if !strings.HasPrefix(text, "existing draft") {
		t.Errorf("existing draft not preserved: %q", text)
	}
	c1 := Citation(first)
	c2 := Citation(second)
	if !strings.Contains(text, c1) || !strings.Contains(text, c2) {
		t.Errorf("citations missing: %q", text)
	}
	if strings.Index(text, c1) > strings.Index(text, c2) {
		t.Errorf("selection order not preserved: %q", text)
	}
	if strings.Index(text, c2) > strings.Index(text, "second selected") {
		t.Errorf("citation should precede its turn: %q", text)
	}
}

func TestQuoteCapTruncatesVisibly(t *testing.T) {
	big := Turn{
		SessionID: "s1", Role: "user", Content: strings.Repeat("é", QuoteMax),
		GenerationID: "g1", GenerationSeq: 1, TurnSeq: 1,
	}
	small := Turn{
		SessionID: "s1", Role: "user", Content: "small",
		GenerationID: "g1", GenerationSeq: 1, TurnSeq: 2,
	}
	later := Turn{
		SessionID: "s1", Role: "user", Content: "later selection",
		GenerationID: "g1", GenerationSeq: 1, TurnSeq: 3,
	}
	text, truncated, omitted, err := Quote([]Turn{big, later}, "")
	if err != nil {
		t.Fatalf("Quote: %v", err)
	}
	if !truncated {
		t.Fatalf("expected truncation")
	}
	if omitted != 1 {
		t.Errorf("omitted = %d, want 1", omitted)
	}
	if !strings.Contains(text, QuoteTruncatedMarker) {
		t.Errorf("marker missing: %q", text)
	}
	// The cut content must be at a rune boundary: no partial UTF-8 rune.
	for i := 0; i < len(text); i++ {
		if text[i]&0x80 == 0x80 {
			continue
		}
	}
	if strings.ContainsRune(text, '\uFFFD') {
		t.Errorf("truncation split a rune")
	}
	if !strings.Contains(text, "(1 turns omitted)") {
		t.Errorf("omitted selections not named: %q", text)
	}

	// Citations do not count against the cap: two turns whose text is
	// exactly QuoteMax bytes fit whole.
	a := Turn{SessionID: "s1", Role: "user", Content: strings.Repeat("a", 4000), GenerationID: "g1", TurnSeq: 1}
	b := Turn{SessionID: "s1", Role: "user", Content: strings.Repeat("b", QuoteMax-4000), GenerationID: "g1", TurnSeq: 2}
	text, truncated, omitted, err = Quote([]Turn{a, b}, "")
	if err != nil {
		t.Fatalf("Quote at cap: %v", err)
	}
	if truncated || omitted != 0 {
		t.Errorf("turns within cap were truncated: truncated=%v omitted=%d", truncated, omitted)
	}
	if len(text) <= QuoteMax {
		t.Errorf("citations should exceed QuoteMax in text, got %d bytes", len(text))
	}

	// A full 8 KiB draft leaves no room for turn text.
	_, _, _, err = Quote([]Turn{small}, strings.Repeat("x", QuoteMax))
	if err != ErrNoRoom {
		t.Errorf("Quote on full draft err = %v, want ErrNoRoom", err)
	}
}
